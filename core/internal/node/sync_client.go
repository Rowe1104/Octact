package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

// Sent counts distinct source bytes required from the network. Payload counts
// encoded bodies attempted/received, including retries but excluding framing.
type syncStats struct{ Sent, Resumed, Payload int64 }

func readSync(res *http.Response) (syncReply, error) {
	defer res.Body.Close()
	var z syncReply
	if res.StatusCode == 429 {
		return z, protocol.ErrBusy
	}
	if res.StatusCode == 410 {
		return z, protocol.ErrNotFound
	}
	if res.StatusCode == 413 {
		return z, protocol.ErrLimit
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxManifest+1))
	if err != nil || len(raw) > maxManifest || res.StatusCode != 200 || decodeStrict(raw, &z) != nil || z.ID == "" || len(z.ID) > 128 {
		return z, protocol.ErrIO
	}
	return z, nil
}

func (b blockClient) query(ctx context.Context) (syncReply, error) {
	r, _, err := b.request(ctx, "GET", "status", nil, "", false)
	if err != nil {
		return syncReply{}, err
	}
	z, err := readSync(r)
	if err == nil && z.ID != b.id {
		return z, protocol.ErrIO
	}
	return z, err
}

type pieceResult struct {
	path     peerPath
	payload  int
	err      error
	terminal bool
}

func (b blockClient) exchangePiece(ctx context.Context, p *syncPlan, dst *syncReceiver, i int) (r pieceResult) {

	pc := b.e.getPeerClient(b.h)
	slot, err := pc.acquirePiece(ctx, b.id, b.flow)
	if err != nil {
		r.err = protocol.ErrCancelled
		return
	}
	defer func() { pc.budget.release(slot, r.path, r.payload, r.err == nil) }()
	b.rate = slot.rate
	trial, stop := context.WithTimeout(ctx, 17*time.Second)
	defer stop()
	method := "GET"
	var wire []byte
	var compressed bool
	x := p.pieces[i]
	if b.flow == upload {
		raw, e := p.read(i)
		if e != nil {
			r.terminal = true
			r.err = e
			return
		}
		method = "PUT"
		wire, compressed = encodeBlock(raw)
		r.payload = len(wire)
	}
	res, path, err := b.request(trial, method, "part?i="+strconv.Itoa(i), wire, x.hash, compressed)
	r.path = path
	if err != nil {
		r.err = err
		return
	}
	defer res.Body.Close()
	if b.flow == upload {
		if res.StatusCode != 204 {
			r.err = protocol.ErrIO
			r.terminal = true
		}
		return
	}
	codec := res.Header.Get("X-Octact-Codec")
	if res.StatusCode != 200 || res.Header.Get(blockSum) != x.hash || codec != "" && codec != "deflate" {
		r.err = protocol.ErrIO
		r.terminal = true
		return
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, pieceSize+1))
	r.payload = len(data)
	if err != nil || len(data) > pieceSize {
		r.err = protocol.ErrIO
		return
	}
	raw, err := decodeBlock(bytes.NewReader(data), codec == "deflate", x.hash)
	if err != nil {
		r.err = err
		return
	}
	if r.err = dst.accept(i, raw); r.err != nil {
		r.terminal = true
	}
	return
}

func (b blockClient) transferPieces(parent context.Context, p *syncPlan, dst *syncReceiver, have []byte, w *transferWatch, stats *syncStats, last *peerPath) error {
	if len(have) != len(p.pieces) || stats.Resumed < 0 || stats.Resumed > p.stats.Bytes {
		return protocol.ErrIO
	}
	// Workers only mutate their own piece. Stop and join them before abort,
	// cache release, or publication. The budget is shared across all workers.
	ctx, cancel := context.WithCancel(parent)
	var group sync.WaitGroup
	defer func() { cancel(); group.Wait() }()
	results := make(chan pieceResult, 4)
	next, pending := 0, 0
	for next < len(have) || pending > 0 {
		for next < len(have) && pending < 4 {
			i := next
			next++
			if have[i] == 1 {
				continue
			}
			if have[i] != 0 {
				return protocol.ErrIO
			}
			stats.Sent += int64(p.pieces[i].size)
			pending++
			group.Go(func() {
				var total int
				var r pieceResult
				for attempt := 0; attempt < 3; attempt++ {
					r = b.exchangePiece(ctx, p, dst, i)
					total += r.payload
					if r.err == nil || r.terminal || ctx.Err() != nil || errors.Is(r.err, errAuth) {
						break
					}
					// A failed PUT can already have been accepted. Only retry after
					// querying this exact transfer. Never re-open or retry publication.
					st, err := b.query(ctx)
					if err != nil {
						r.err = err
						break
					}
					if st.Committed {
						r.err = protocol.ErrOutcomeUnknown
						break
					}
					if b.flow == upload {
						if len(st.Have) != len(have) {
							r.err = protocol.ErrIO
							break
						}
						if st.Have[i] == 1 {
							r.err = nil
							break
						}
					}
				}
				r.payload = total
				results <- r
			})
		}
		if pending == 0 {
			break
		}
		select {
		case <-ctx.Done():
			return protocol.ErrCancelled
		case r := <-results:
			if ctx.Err() != nil {
				return protocol.ErrCancelled
			}
			pending--
			stats.Payload += int64(r.payload)
			if r.err != nil {
				return r.err
			}
			*last = r.path
			w.last.Store(int64(time.Since(w.since)))
		}
	}
	return nil
}

func (b blockClient) commitSync(ctx context.Context) error {
	res, _, err := b.request(ctx, "POST", "commit", nil, "", false)
	if res != nil {
		res.Body.Close()
		if res.StatusCode == 204 {
			return nil
		}
		if res.StatusCode == 409 {
			return protocol.ErrIO
		}
	}
	if errors.Is(err, errAuth) {
		return errAuth
	}
	z, err := b.query(ctx)
	if err != nil || !z.Committed {
		return protocol.ErrOutcomeUnknown
	}
	return nil
}
func (e *Engine) syncTransfer(ctx context.Context, h config.Host, flow traffic, src, dest string, w *transferWatch) (stats transferStats, mode string, used bool, err error) {
	used = true
	pc := e.getPeerClient(h)
	b := blockClient{e: e, h: h, flow: flow}
	q := syncOpen{Source: src, Target: dest, Download: flow == download}
	// Send only a scope digest for the local side of the operation.
	if q.Download {
		q.Target = blockHash([]byte(dest))
	} else {
		q.Source = blockHash([]byte(src))
	}
	var p *syncPlan
	if !q.Download {
		p, err = scanSource(ctx, src)
		if err != nil {
			return
		}
		defer p.root.Close()
		q.Manifest = &p.manifest
	}
	raw, err := json.Marshal(q)
	if err != nil || len(raw) > maxManifest {
		return stats, "", true, protocol.ErrLimit
	}
	// Hashing and the authenticated open can overlap QUIC promotion.
	start := time.Now()
	res, path, err := b.request(ctx, "POST", "sync", raw, "", false)
	if err != nil {
		return
	}
	if res.StatusCode == 204 && q.Download || res.StatusCode == 404 {
		res.Body.Close()
		if res.StatusCode == 404 {
			pc.delta.Store(false)
		}
		return stats, "", false, nil
	}
	z, err := readSync(res)
	if err != nil {
		return
	}
	b.id = z.ID
	abort := true
	var dst *syncReceiver
	defer func() {
		discard := errors.Is(context.Cause(ctx), protocol.ErrCancelled)
		if abort {
			clean, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			op := "abort"
			if discard {
				op += "?discard=1"
			}
			if r, _, _ := b.request(clean, "DELETE", op, nil, "", false); r != nil {
				r.Body.Close()
			}
		}
		if dst != nil && dst.cache.release(discard || err == nil) != nil && err == nil {
			err = protocol.ErrOutcomeUnknown
		}
	}()
	if q.Download {
		if z.Manifest == nil {
			return stats, "", true, protocol.ErrIO
		}
		p, err = compilePlan(*z.Manifest)
		if err != nil {
			return
		}
		dst, err = e.receiver(ctx, p, "remote:"+h.NodeID, src, dest)
		if err != nil {
			return
		}
		z.Have, z.Resumed = dst.have, dst.resumed
	}
	stats = p.stats
	stats.Sync = &syncStats{Resumed: z.Resumed}
	pc.waitUpgrade(ctx)
	w.last.Store(int64(time.Since(w.since)))
	if err = b.transferPieces(ctx, p, dst, z.Have, w, stats.Sync, &path); err != nil {
		return
	}
	w.last.Store(-1)
	finish, cancel := context.WithTimeout(ctx, transferIdle)
	defer cancel()
	abort = false
	if err = b.commitSync(finish); err != nil {
		return
	}
	if dst != nil {
		if err = dst.publish(ctx); err != nil {
			return
		}
	}
	mode = path.String()
	if stats.Sync.Sent > 0 {
		pc.success(path, flow, time.Since(start), stats.Sync.Sent)
	}
	return
}
