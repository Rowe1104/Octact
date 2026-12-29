package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

type blockClient struct {
	e    *Engine
	h    config.Host
	id   string
	flow traffic
	rate int
}

func (b blockClient) request(ctx context.Context, method, op string, body []byte, hash string, z bool) (*http.Response, peerPath, error) {
	req, err := http.NewRequestWithContext(ctx, method, "https://"+b.h.LANAddr+blockPath+op, bytes.NewReader(body))
	if err != nil {
		return nil, lan, protocol.ErrParams
	}
	req.Header.Set("Authorization", "Bearer "+b.h.Token)
	req.Header.Set("X-Octact-Peer", b.e.store.Settings().NodeID)
	req.Header.Set(transferID, b.id)
	if b.rate > 0 {
		req.Header.Set(paceHeader, strconv.Itoa(b.rate))
		if len(body) > 8192 {
			req.Body = io.NopCloser(&pacedReader{ctx: ctx, src: bytes.NewReader(body), rate: b.rate})
			req.GetBody = nil
		}
	}
	if hash != "" {
		req.Header.Set(blockSum, hash)
	}
	if z {
		req.Header.Set("X-Octact-Codec", "deflate")
	}
	flow := b.flow
	if op == "status" || method == "DELETE" {
		flow = control
	}
	return b.e.getPeerClient(b.h).roundTrip(req, flow)
}

func (b blockClient) state(ctx context.Context) (blockState, error) {
	var st blockState
	r, _, err := b.request(ctx, "GET", "status", nil, "", false)
	if err != nil {
		return st, err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 || json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&st) != nil || st.ID != b.id {
		return st, protocol.ErrIO
	}
	return st, nil
}

func (b blockClient) part(ctx context.Context, i int, plan filePlan, f *os.File, dst *blockFile) (peerPath, error) {
	method := "GET"
	var data []byte
	var z bool
	var sum string
	if b.flow == upload {
		raw, err := readBlock(f, plan, i)
		if err != nil {
			return lan, err
		}
		method = "PUT"
		sum = blockHash(raw)
		data, z = encodeBlock(raw)
	}
	res, p, err := b.request(ctx, method, "part?i="+strconv.Itoa(i), data, sum, z)
	if err != nil {
		return p, err
	}
	defer res.Body.Close()
	if b.flow == upload {
		if res.StatusCode != 204 {
			return p, protocol.ErrIO
		}
		return p, nil
	}
	if res.StatusCode != 200 {
		return p, protocol.ErrIO
	}
	raw, err := decodeBlock(res.Body, res.Header.Get("X-Octact-Codec") == "deflate", res.Header.Get(blockSum))
	if err != nil {
		return p, err
	}
	return p, dst.write(i, raw)
}

// A failed part is recoverable only after asking the same authenticated
// recipient which writes were acknowledged. The commit is never repeated.
func (b blockClient) copy(ctx context.Context, watch *transferWatch, plan filePlan, f *os.File, dst *blockFile) (peerPath, error) {
	type outcome struct {
		i       int
		p       peerPath
		err     error
		elapsed time.Duration
	}
	ctx, cancel := context.WithCancel(ctx)
	var group sync.WaitGroup
	defer func() { cancel(); group.Wait() }()
	results := make(chan outcome, 4)
	var path peerPath
	window, inflight, next := 2, 0, 0
	maxWindow := 4
	if plan.Chunk == 64<<10 {
		maxWindow = 2
	}
	var retry []int
	failures := make(map[int]int)
	for next < plan.count() || inflight > 0 || len(retry) > 0 {
		for inflight < window && (len(retry) > 0 || next < plan.count()) {
			i := next
			if len(retry) > 0 {
				i = retry[0]
				retry = retry[1:]
			} else {
				next++
			}
			inflight++
			group.Go(func() {
				start := time.Now()
				pc := b.e.getPeerClient(b.h)
				permit, err := pc.acquirePiece(ctx, b.id, b.flow)
				if err != nil {
					results <- outcome{i, lan, protocol.ErrCancelled, 0}
					return
				}
				trial, stop := context.WithTimeout(ctx, 17*time.Second)
				defer stop()
				client := b
				client.rate = permit.rate
				p, err := client.part(trial, i, plan, f, dst)
				pc.budget.release(permit, p, int(plan.chunk()), err == nil)
				if err == nil {
					watch.last.Store(int64(time.Since(watch.since)))
				}
				results <- outcome{i, p, err, time.Since(start)}
			})
		}
		var result outcome
		select {
		case <-ctx.Done():
			return path, protocol.ErrCancelled
		case result = <-results:
			inflight--
		}
		if result.err == nil {
			path = result.p
			if result.elapsed < 2*time.Second {
				window = min(maxWindow, window+1)
			} else if result.elapsed > 8*time.Second {
				window = max(1, window-1)
			}
			continue
		}
		if errors.Is(result.err, errAuth) {
			return path, errAuth
		}
		if ctx.Err() != nil {
			return path, protocol.ErrCancelled
		}
		if failures[result.i] >= 2 {
			return path, protocol.ErrIO
		}
		failures[result.i]++
		window = 1
		st, err := b.state(ctx)
		if errors.Is(err, errAuth) {
			return path, errAuth
		}
		if err != nil || st.Committed || st.Plan != plan {
			return path, protocol.ErrIO
		}
		if b.flow == upload {
			if len(st.Seen) != plan.count() {
				return path, protocol.ErrIO
			}
			if st.Seen[result.i] {
				continue
			}
		}
		retry = append(retry, result.i)
	}
	return path, nil
}

func (e *Engine) blockTransfer(ctx context.Context, h config.Host, flow traffic, src, dest string, watch *transferWatch) (stats transferStats, mode string, used bool, result error) {
	pc := e.getPeerClient(h)
	pc.mu.Lock()
	cold := pc.session == nil || pc.session.conn.Context().Err() != nil
	probe := cold && !pc.connecting && !time.Now().Before(pc.retryDirect) && e.networkPort() != nil
	pc.mu.Unlock()
	if !pc.blocks.Load() || probe {
		if _, _, err := e.remoteStatus(ctx, h); errors.Is(err, errAuth) {
			return stats, "", true, err
		}
	}
	if !pc.blocks.Load() {
		return stats, "", false, nil
	}
	if pc.delta.Load() {
		return e.syncTransfer(ctx, h, flow, src, dest, watch)
	}
	if flow == upload {
		if st, e := os.Stat(src); e != nil || st.IsDir() {
			return stats, "", false, nil
		}
	}
	pc.waitUpgrade(ctx)
	client := blockClient{e: e, h: h, flow: flow}
	q := openBlocks{Path: dest, Download: flow == download}
	paths := pc.order(flow, time.Now())
	slow := len(paths) > 0 && paths[0] == mesh
	if len(paths) > 0 && paths[0] == direct {
		pc.mu.Lock()
		if pc.session != nil {
			slow = addrIP(pc.session.conn.RemoteAddr()).IsPrivate()
		}
		pc.mu.Unlock()
	}
	if slow {
		q.Plan.Chunk = 64 << 10
	}
	var file *os.File
	var err error
	if q.Download {
		q.Path = src
	} else {
		file, q.Plan, err = planSource(ctx, src)
		if slow {
			q.Plan.Chunk = 64 << 10
		}
		if err != nil {
			return stats, "", true, err
		}
		defer file.Close()
	}
	start := time.Now()
	raw, _ := json.Marshal(q)
	res, _, err := client.request(ctx, "POST", "open", raw, "", false)
	if err != nil {
		return stats, "", true, err
	}
	var st blockState
	data, err := io.ReadAll(io.LimitReader(res.Body, 65536))
	res.Body.Close()
	if res.StatusCode == 204 || res.StatusCode == 404 {
		return stats, "", false, nil
	}
	if err != nil || res.StatusCode != 200 || json.Unmarshal(data, &st) != nil || st.ID == "" || !st.Plan.valid() || !q.Download && q.Plan != st.Plan {
		return stats, "", true, protocol.ErrIO
	}
	client.id = st.ID
	abort := true
	defer func() {
		if abort {
			clean, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if resp, _, _ := client.request(clean, "DELETE", "abort", nil, "", false); resp != nil {
				resp.Body.Close()
			}
		}
	}()
	var dst *blockFile
	if q.Download {
		dst, err = createBlockFile(ctx, dest, st.Plan)
		if err != nil {
			return stats, "", true, err
		}
		defer func() {
			if dst.close() != nil {
				result = protocol.ErrIO
			}
		}()
	}
	path, err := client.copy(ctx, watch, st.Plan, file, dst)
	if err != nil {
		return stats, "", true, err
	}
	watch.last.Store(-1)
	finish, cancel := context.WithTimeout(ctx, transferIdle)
	defer cancel()
	abort = false
	reply, _, err := client.request(finish, "POST", "commit", nil, "", false)
	if reply != nil {
		reply.Body.Close()
	}
	if err != nil {
		if errors.Is(err, errAuth) {
			return stats, "", true, err
		}
		check, stateErr := client.state(finish)
		if stateErr != nil || !check.Committed || check.Plan != st.Plan {
			return stats, "", true, protocol.ErrOutcomeUnknown
		}
	} else if reply.StatusCode != 204 {
		return stats, "", true, protocol.ErrIO
	}
	if dst != nil {
		if err = dst.commit(ctx); err != nil {
			return stats, "", true, err
		}
	}
	pc.success(path, flow, time.Since(start), st.Plan.Size)
	return transferStats{Files: 1, Bytes: st.Plan.Size}, path.String(), true, nil
}
