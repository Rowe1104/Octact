package node

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

const blockPath = "/v2/stream/fs-blocks/"
const transferID = "X-Octact-Transfer"
const blockSum = "X-Octact-SHA256"

type openBlocks struct {
	Path     string
	Download bool
	Plan     filePlan
}

type blockState struct {
	ID        string
	Plan      filePlan
	Seen      []bool
	Committed bool
}

type blockSession struct {
	mu               sync.Mutex
	id, source       string
	started, expires time.Time
	plan             filePlan
	link             *syncLink
	reader           *os.File
	writer           *blockFile
	done, committed  bool
	endTransfer      func()
	verifiedPeer     string
}

type blockTable struct {
	mu    sync.Mutex
	items map[string]*blockSession
	slots chan struct{}
}

func (e *Engine) finishBlocks(s *blockSession, err error) error {
	if s.done {
		return err
	}
	s.done = true
	defer e.activity.blocks.Add(-1)
	if s.endTransfer != nil {
		s.endTransfer()
		s.endTransfer = nil
	}
	<-e.blocks.slots
	s.expires = time.Now().Add(blockTTL)
	if l := s.link; l != nil && l.plan != nil {
		if l.plan.root != nil {
			l.plan.root.Close()
		}
		if l.dst != nil && l.dst.cache.release(s.committed || l.discard) != nil {
			err = protocol.ErrIO
		}
		l.plan = nil
		l.dst = nil
	}
	if s.reader != nil {
		if s.reader.Close() != nil {
			err = protocol.ErrIO
		}
		s.reader = nil
	}
	if s.writer != nil {
		if s.writer.close() != nil {
			err = protocol.ErrIO
		}
		s.writer = nil
	}
	code := ""
	if err != nil {
		code = err.Error()
	}
	if err == nil {
		e.succeeded(s.verifiedPeer, "fs_transfer", nil)
	}
	e.log.Record(audit.DirectionInbound, s.source, "local", "fs_transfer", time.Since(s.started), code)
	return err
}

func (e *Engine) expireBlocks(all bool) {
	e.blocks.mu.Lock()
	defer e.blocks.mu.Unlock()
	for id, s := range e.blocks.items {
		if !all && !s.mu.TryLock() {
			continue
		}
		if all {
			s.mu.Lock()
		}
		if all || time.Now().After(s.expires) {
			delete(e.blocks.items, id)
			_ = e.finishBlocks(s, protocol.ErrCancelled)
		}
		s.mu.Unlock()
	}
}

func (e *Engine) reapBlocks(ctx context.Context) {
	_, _ = e.claim(ctx, "", 0)
	gc := time.NewTicker(time.Hour)
	defer gc.Stop()
	timer := time.NewTicker(15 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-gc.C:
			_, _ = e.claim(ctx, "", 0)
		case <-timer.C:
			e.expireBlocks(false)
		case <-ctx.Done():
			return
		}
	}
}

func (e *Engine) startBlocks(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 65536))
	var q openBlocks
	if err != nil || decodeStrict(raw, &q) != nil || q.Path == "" {
		w.WriteHeader(400)
		return
	}
	if q.Download {
		st, statErr := os.Stat(q.Path)
		if statErr == nil && (st.IsDir() || st.Size() < blockSize || st.Size() > blockSize*maxBlocks) {
			w.WriteHeader(204)
			return
		}
		if os.IsNotExist(statErr) {
			w.WriteHeader(204)
			return
		}
	}
	s := &blockSession{id: rand.Text(), source: e.peerSource(r), started: time.Now(), expires: time.Now().Add(blockTTL)}
	if !e.reserveBlock(s) {
		w.WriteHeader(429)
		return
	}
	defer s.mu.Unlock()
	s.endTransfer = e.inbound.startTransfer(r)
	if e.showWindow != nil && verifiedCaller(r) {
		s.verifiedPeer = r.Header.Get("X-Octact-Peer")
	}
	if q.Download {
		s.reader, s.plan, err = planSource(r.Context(), q.Path)
		if q.Plan.Chunk == 64<<10 {
			s.plan.Chunk = q.Plan.Chunk
		}
	} else {
		s.plan = q.Plan
		s.writer, err = createBlockFile(r.Context(), q.Path, q.Plan)
	}
	if err != nil {
		_ = e.finishBlocks(s, err)
		w.WriteHeader(400)
		return
	}
	_ = json.NewEncoder(w).Encode(blockState{ID: s.id, Plan: s.plan})
}

func (e *Engine) handleBlocks(w http.ResponseWriter, r *http.Request) {
	if !config.ValidFingerprint(r.Header.Get("X-Octact-Peer")) {
		w.WriteHeader(400)
		return
	}
	if !e.beginTransfer() {
		w.WriteHeader(503)
		return
	}
	defer e.transfers.Done()
	w.Header().Set("Cache-Control", "no-store")
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(transferIdle))
	_ = controller.SetWriteDeadline(time.Now().Add(transferIdle))
	op := strings.TrimPrefix(r.URL.Path, blockPath)
	if op == "sync" && r.Method == "POST" {
		e.startSync(w, r)
		return
	}
	if op == "open" && r.Method == "POST" {
		e.startBlocks(w, r)
		return
	}
	e.blocks.mu.Lock()
	s := e.blocks.items[r.Header.Get(transferID)]
	e.blocks.mu.Unlock()
	if s == nil || s.source != e.peerSource(r) {
		w.WriteHeader(404)
		return
	}
	i, idxErr := strconv.Atoi(r.URL.Query().Get("i"))
	var payload []byte
	if op == "part" && r.Method == "PUT" {
		if codec := r.Header.Get("X-Octact-Codec"); codec != "" && codec != "deflate" {
			w.WriteHeader(400)
			return
		}
		var err error
		payload, err = decodeBlock(r.Body, r.Header.Get("X-Octact-Codec") == "deflate", r.Header.Get(blockSum))
		if err != nil {
			w.WriteHeader(400)
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.link != nil {
		e.syncOp(w, r, s, op, payload)
		return
	}
	if op == "status" && r.Method == "GET" {
		state := blockState{ID: s.id, Plan: s.plan, Committed: s.committed}
		if s.writer != nil {
			state.Seen = s.writer.seen
		}
		_ = json.NewEncoder(w).Encode(state)
		return
	}
	if s.done {
		w.WriteHeader(409)
		return
	}
	s.expires = time.Now().Add(blockTTL)
	switch {
	case op == "abort" && r.Method == "DELETE":
		_ = e.finishBlocks(s, protocol.ErrCancelled)
		w.WriteHeader(204)
	case op == "commit" && r.Method == "POST":
		var err error
		if s.writer != nil {
			err = s.writer.commit(r.Context())
		}
		err = e.finishBlocks(s, err)
		if err != nil {
			w.WriteHeader(409)
			return
		}
		s.committed = true
		w.WriteHeader(204)
	case op == "part" && idxErr == nil && r.Method == "PUT" && s.writer != nil:
		if err := s.writer.write(i, payload); err != nil {
			w.WriteHeader(400)
			return
		}
		w.WriteHeader(204)
	case op == "part" && idxErr == nil && r.Method == "GET" && s.reader != nil:
		raw, err := readBlock(s.reader, s.plan, i)
		if err != nil {
			w.WriteHeader(400)
			return
		}
		// No session state is required once the immutable bytes are in memory.
		s.mu.Unlock()
		defer s.mu.Lock()
		w.Header().Set(blockSum, blockHash(raw))
		data, z := encodeBlock(raw)
		if z {
			w.Header().Set("X-Octact-Codec", "deflate")
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(data)
	default:
		w.WriteHeader(400)
	}
}
