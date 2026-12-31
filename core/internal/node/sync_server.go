package node

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

const syncHeader = "X-Octact-Sync"
const paceHeader = "X-Octact-Pace"

type syncOpen struct {
	Source, Target string
	Download       bool
	Manifest       *manifest
}
type syncReply struct {
	ID        string
	Manifest  *manifest
	Have      []byte
	Resumed   int64
	Committed bool
}
type syncLink struct {
	plan    *syncPlan
	dst     *syncReceiver
	discard bool
}

// A bearer authorizes operations but is not proof of the caller's node ID.
// Negotiate persistent data only over streams with a matching TLS identity.
func verifiedCaller(r *http.Request) bool {
	id := r.Header.Get("X-Octact-Peer")
	if !config.ValidFingerprint(id) {
		return false
	}
	if stream, ok := r.Context().Value(peerConnKey{}).(*directStream); ok {
		return stream.peer == id
	}
	if r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		return false
	}
	return pinnedTLSConfig(id).VerifyConnection(*r.TLS) == nil
}
func (e *Engine) startSync(w http.ResponseWriter, r *http.Request) {
	if !verifiedCaller(r) {
		w.WriteHeader(401)
		return
	}
	var q syncOpen
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxManifest))
	if err != nil || decodeStrict(raw, &q) != nil || q.Source == "" || q.Target == "" || q.Download != (q.Manifest == nil) {
		w.WriteHeader(400)
		return
	}
	if q.Download {
		info, err := os.Lstat(q.Source)
		if err != nil {
			if os.IsNotExist(err) {
				w.WriteHeader(410)
			} else {
				w.WriteHeader(400)
			}
			return
		}
		if info.Mode().IsRegular() && (info.Size() < blockSize || info.Size() > maxSyncBytes) {
			w.WriteHeader(204)
			return
		}
	}
	s := &blockSession{id: rand.Text(), source: e.peerSource(r), started: time.Now(), expires: time.Now().Add(blockTTL), link: &syncLink{}}
	if !e.reserveBlock(s) {
		w.WriteHeader(429)
		return
	}
	defer s.mu.Unlock()
	s.endTransfer = e.inbound.startTransfer(r)
	s.verifiedPeer = r.Header.Get("X-Octact-Peer")
	z := syncReply{ID: s.id}
	link := s.link
	if q.Download {
		link.plan, err = scanSource(r.Context(), q.Source)
		if err == nil {
			z.Manifest = &link.plan.manifest
		}
	} else {
		link.plan, err = compilePlan(*q.Manifest)
		if err == nil {
			link.dst, err = e.receiver(r.Context(), link.plan, s.source, q.Source, q.Target)
			if err == nil {
				z.Have = link.dst.have
				z.Resumed = link.dst.resumed
			}
		}
	}
	if err != nil {
		_ = e.finishBlocks(s, err)
		if errors.Is(err, protocol.ErrLimit) {
			w.WriteHeader(413)
			return
		}
		if errors.Is(err, protocol.ErrBusy) {
			w.WriteHeader(429)
			return
		}
		w.WriteHeader(400)
		return
	}
	data, err := json.Marshal(z)
	if err != nil || len(data) > maxManifest {
		_ = e.finishBlocks(s, protocol.ErrLimit)
		w.WriteHeader(413)
		return
	}
	_, _ = w.Write(data)
}
func (e *Engine) reserveBlock(s *blockSession) bool {
	e.blocks.mu.Lock()
	defer e.blocks.mu.Unlock()
	if e.blocks.items == nil {
		e.blocks.items = make(map[string]*blockSession)
		e.blocks.slots = make(chan struct{}, 32)
	}
	if len(e.blocks.items) >= 512 || len(e.blocks.slots) == cap(e.blocks.slots) {
		return false
	}
	s.mu.Lock()
	e.activity.blocks.Add(1)
	e.blocks.slots <- struct{}{}
	e.blocks.items[s.id] = s
	return true
}

func (e *Engine) syncOp(w http.ResponseWriter, r *http.Request, s *blockSession, op string, data []byte) {
	if !verifiedCaller(r) {
		w.WriteHeader(401)
		return
	}
	link := s.link
	if op == "status" && r.Method == "GET" {
		reply := syncReply{ID: s.id, Committed: s.committed}
		if !s.done && link.dst != nil {
			reply.Have = link.dst.have
		}
		_ = json.NewEncoder(w).Encode(reply)
		return
	}
	if s.done {
		w.WriteHeader(409)
		return
	}
	s.expires = time.Now().Add(blockTTL)
	switch {
	case op == "abort" && r.Method == "DELETE":
		link.discard = r.URL.Query().Get("discard") == "1"
		_ = e.finishBlocks(s, protocol.ErrCancelled)
		w.WriteHeader(204)
	case op == "commit" && r.Method == "POST":
		var err error
		if link.dst != nil {
			err = link.dst.publish(r.Context())
		}
		s.committed = err == nil
		if e.finishBlocks(s, err) != nil {
			if s.committed {
				w.WriteHeader(500)
			} else {
				w.WriteHeader(409)
			}
			return
		}
		w.WriteHeader(204)
	case op == "part":
		i, err := strconv.Atoi(r.URL.Query().Get("i"))
		if err != nil || i < 0 || i >= len(link.plan.pieces) {
			w.WriteHeader(400)
			return
		}
		if link.dst != nil && r.Method == "PUT" {
			if link.dst.accept(i, data) != nil {
				w.WriteHeader(400)
				return
			}
			w.WriteHeader(204)
			return
		}
		if link.dst == nil && r.Method == "GET" {
			raw, err := link.plan.read(i)
			if err != nil {
				w.WriteHeader(409)
				return
			}
			hash := link.plan.pieces[i].hash
			s.mu.Unlock()
			defer s.mu.Lock()
			wire, z := encodeBlock(raw)
			if z {
				w.Header().Set("X-Octact-Codec", "deflate")
			}
			w.Header().Set(blockSum, hash)
			w.Header().Set("Content-Length", strconv.Itoa(len(wire)))
			rate, _ := strconv.Atoi(r.Header.Get(paceHeader))
			rate = min(maxRate, max(minRate/4, rate))
			_, _ = io.Copy(w, &pacedReader{ctx: r.Context(), src: bytes.NewReader(wire), rate: rate})
			return
		}
		w.WriteHeader(400)
	default:
		w.WriteHeader(400)
	}
}
