package node

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/statusdiag"
	"octact/core/internal/transport"
)

// These headers are scoped to an already pinned mesh connection. They do
// not change the connection code, persist candidates, or disclose secrets
// to the public resolver. Older nodes simply ignore the optional header.
const linkHeader = "X-Octact-Link"

type inlineOffer struct {
	set *transport.CandidateSet
	q   offer
	a   answer
}

func linkEncode(v any) string {
	data, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(data)
}
func linkDecode(s string, v any) bool {
	if s == "" || len(s) > 2048 {
		return false
	}
	data, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil && json.Unmarshal(data, v) == nil
}
func isControlPath(path string) bool {
	return path == "/v2/status" || strings.HasPrefix(path, "/v2/rpc/")
}
func (pc *peerClient) offerLinks(req *http.Request) *inlineOffer {
	pc.mu.Lock()
	busy := pc.connecting || time.Now().Before(pc.retryDirect) || pc.session != nil && pc.session.conn.Context().Err() == nil
	pc.mu.Unlock()
	if busy {
		return nil
	}
	e := pc.engine
	set := transport.PrivateLinks()
	q := offer{Caller: e.store.Settings().NodeID, Target: pc.host.NodeID, Candidates: set.Addresses(), Duplex: e.direct != nil}
	req.Header = req.Header.Clone()
	req.Header.Set(linkHeader, linkEncode(q))
	return &inlineOffer{set: set, q: q}
}

func (pc *peerClient) acceptLinks(link *inlineOffer, h http.Header) {
	if linkDecode(h.Get(linkHeader), &link.a) && link.set.Matches(link.a.Candidates) {
		pc.upgrade(mesh, netip.Addr{}, netip.Addr{}, link)
	} else {
		link.set.Close()
		pc.tryDirect(mesh, netip.Addr{}, netip.Addr{})
	}
}

func (e *Engine) answerLinks(w http.ResponseWriter, r *http.Request) {
	conn, ok := r.Context().Value(peerConnKey{}).(*tls.Conn)
	if !ok || !transport.IsMesh(conn.NetConn()) || e.direct == nil || !e.store.Settings().EasyTierEnabled {
		return
	}
	id := r.Header.Get("X-Octact-Peer")
	if !config.ValidFingerprint(id) {
		return
	}
	// A control request can reach us even if our own initial dial failed.
	// Only retry a previously paired, locally cached peer. This path uses
	// its own pinned TLS and credentials, never the incoming bearer.
	if r.Header.Get(linkHeader) == "" {
		e.retryInbound(id)
		return
	}
	var q offer
	if !linkDecode(r.Header.Get(linkHeader), &q) || q.Caller != r.Header.Get("X-Octact-Peer") || !config.ValidFingerprint(q.Caller) || q.Target != e.store.Settings().NodeID || q.LAN || q.Wide || len(q.Candidates) > 3 {
		return
	}
	w.Header().Set(featureHeader, legacyFeatures)
	select {
	case e.directSlots <- struct{}{}:
	default:
		return
	}
	gen := e.generation.Load()
	set := transport.PrivateLinks()
	if !set.Matches(q.Candidates) {
		set.Close()
		<-e.directSlots
		e.retryInbound(id)
		return
	}
	a := answer{Key: make([]byte, 32), Candidates: set.Addresses()}
	rand.Read(a.Key)
	w.Header().Set(linkHeader, linkEncode(a))
	e.serveCandidate(set, q, a, netip.Addr{}, gen)
}

func (e *Engine) retryInbound(id string) {
	h, ok := e.store.Find(id)
	if !ok || h.NodeID != id {
		return
	}
	e.mu.Lock()
	pc := e.cache[id]
	e.mu.Unlock()
	if pc != nil && pc.host == h && pc.pools[mesh] != nil {
		pc.tryDirect(mesh, netip.Addr{}, netip.Addr{})
	}
}

const meshPrimeBudget = 12 * time.Second

func (e *Engine) primeHost(h config.Host) {
	if e.networkPort() == nil {
		return
	}
	// The store assigns AddedAt when inserting. Use that exact record so
	// subsequent lookups share the same pool, including reverse promotion.
	current, ok := e.store.Find(h.NodeID)
	if !ok {
		return
	}
	pc := e.getPeerClient(current)
	if pc.pools[lan] != nil {
		go func() {
			ctx, stop := context.WithTimeout(pc.dialCtx, transport.LANDialTimeout)
			defer stop()
			ctx, t := statusdiag.Begin(ctx, "preflight")
			_, _, _ = e.remoteStatus(ctx, current)
			t.Mark("preflight_done")
		}()
	}
	if e.mesh == nil || pc.pools[mesh] == nil {
		return
	}
	go func() {
		ctx, stop := context.WithTimeout(pc.dialCtx, meshPrimeBudget)
		defer stop()
		e.mesh.Prime(ctx, current)
	}()
}

// A new file may briefly wait for an in-progress promotion. This never
// delays established control traffic or switches a request after dispatch.
func (pc *peerClient) waitUpgrade(ctx context.Context) {
	pc.mu.Lock()
	done := pc.upgrading
	base := pc.paths[lan].usage[statusProbe].cost
	pc.mu.Unlock()
	if done == nil {
		return
	}
	budget := 1800 * time.Millisecond
	if base > 0 {
		budget = min(budget, max(250*time.Millisecond, 8*base))
	}
	timer := time.NewTimer(budget)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-done:
	case <-timer.C:
	}
}
