package node

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"octact/core/internal/config"
	"octact/core/internal/protocol"
	"octact/core/internal/transport"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Both injected dials use real TLS and the same peer identity.
func adaptivePair(t *testing.T, lanHandler http.Handler) (*Engine, config.Host, *atomic.Int32) {
	t.Helper()
	e, _, _ := launch(t)
	remote, _, _ := launch(t)
	cfg := remote.store.Settings()
	h := config.Host{NodeID: cfg.NodeID, Token: cfg.Token, LANAddr: remote.addr, MeshIP: "10.79.67.9", MeshName: "test", MeshSecret: config.Secret()}
	if lanHandler != nil {
		srv := httptest.NewUnstartedServer(lanHandler)
		srv.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{remote.store.Certificate()}}
		srv.StartTLS()
		t.Cleanup(srv.Close)
		h.LANAddr = srv.Listener.Addr().String()
	}
	var calls atomic.Int32
	e.dialer = &transport.PeerDialer{LANDial: func(ctx context.Context, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	}, MeshDial: func(ctx context.Context, peer config.Host) (net.Conn, error) {
		calls.Add(1)
		return (&net.Dialer{}).DialContext(ctx, "tcp", remote.addr)
	}}
	return e, h, &calls
}

func TestAdaptiveIdentityFailureStopsSelection(t *testing.T) {
	for _, bad := range []string{"id", "key"} {
		t.Run(bad, func(t *testing.T) {
			e, h, meshDials := adaptivePair(t, nil)
			if bad == "id" {
				h.NodeID = config.NodeID([]byte("other"))
			} else {
				h.Token = config.Secret()
			}
			if _, _, err := e.remoteStatus(t.Context(), h); !errors.Is(err, errAuth) || meshDials.Load() != 0 {
				t.Fatalf("auth: %v alternate=%d", err, meshDials.Load())
			}
		})
	}
}

func TestAdaptiveNoReplayAfterReceiptLoss(t *testing.T) {
	var mutations atomic.Int32
	e, h, other := adaptivePair(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		mutations.Add(1)
		c, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			c.Close()
		}
	}))
	if _, err := e.callRemoteRPC(t.Context(), h, "fs_write", []byte("{}")); err != protocol.ErrOutcomeUnknown {
		t.Fatalf("unknown result: %v", err)
	}
	if mutations.Load() != 1 || other.Load() != 0 {
		t.Fatal("replayed RPC")
	}
}
func TestAdaptiveNoReplayUpload(t *testing.T) {
	var mutations atomic.Int32
	e, h, other := adaptivePair(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		mutations.Add(1)
		c, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			c.Close()
		}
	}))
	var mode string
	if _, err := e.pushRemoteFSStream(t.Context(), h, "ignored", false, strings.NewReader("payload"), &mode); err != protocol.ErrOutcomeUnknown {
		t.Fatalf("unknown result: %v", err)
	}
	if mutations.Load() != 1 || other.Load() != 0 {
		t.Fatal("replayed upload")
	}
}
func TestAdaptiveFastHandshakeStalledStatus(t *testing.T) {
	e, h, _ := adaptivePair(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	if st, path, err := e.remoteStatus(t.Context(), h); err != nil || path != "easytier" || st.connectionInfo != (connectionInfo{"unknown", "tcp"}) {
		t.Fatalf("response stall: %q %+v %v", path, st.connectionInfo, err)
	}
}
func TestAdaptiveDirectionAndRecovery(t *testing.T) {
	e, h, _ := adaptivePair(t, nil)
	pc := e.getPeerClient(h)
	now := time.Now()
	pc.success(lan, upload, 12*time.Second, 256<<10)
	pc.success(lan, control, 2*time.Millisecond, 0)
	if pc.order(upload, now)[0] != lan || pc.order(download, now)[0] != lan || pc.order(control, now)[0] != lan {
		t.Fatal("file quality leaked across classes")
	}
	pc.success(mesh, upload, time.Second, 256<<10)
	if pc.order(upload, now)[0] != mesh {
		t.Fatal("ignored throughput")
	}
	pc.failed(mesh, upload, false)
	if pc.order(upload, time.Now())[0] != lan {
		t.Fatal("did not cool stalled path")
	}
	pc.success(mesh, control, time.Millisecond, 0)
	if pc.order(upload, time.Now())[0] != lan {
		t.Fatal("ping masked stall")
	}
	if pc.order(upload, now.Add(time.Minute))[0] != lan {
		t.Fatal("status rehabilitated a stalled upload")
	}
	changed := h
	changed.Token = config.Secret()
	if e.getPeerClient(changed) == pc {
		t.Fatal("credential rotation reused old cache")
	}
}
func TestAdaptiveNetworkChangeKeepsActiveRead(t *testing.T) {
	finish := make(chan struct{})
	var once sync.Once
	e, h, _ := adaptivePair(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		http.NewResponseController(w).Flush()
		select {
		case <-finish:
			io.WriteString(w, "仍在传输 & 文本")
		case <-r.Context().Done():
		}
	}))
	defer once.Do(func() { close(finish) })
	label := "first"
	e.snapshot = func() string { return label }
	pc := e.getPeerClient(h)
	var mode string
	body, _, err := e.openRemoteFSReader(t.Context(), h, "test", &mode)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	label = "next"
	if e.getPeerClient(h) != pc {
		t.Fatal("missing debounce")
	}
	e.nextSample = time.Time{}
	if e.getPeerClient(h) == pc {
		t.Fatal("old cache survived new network")
	}
	once.Do(func() { close(finish) })
	b, err := io.ReadAll(body)
	if err != nil || string(b) != "仍在传输 & 文本" {
		t.Fatalf("active read: %q %v", b, err)
	}
}
func TestAdaptiveDialFailureAndUnsignalledRecovery(t *testing.T) {
	e, h, _ := adaptivePair(t, nil)
	original := e.dialer.LANDial
	e.dialer.LANDial = func(context.Context, string) (net.Conn, error) { return nil, net.ErrClosed }
	if _, mode, err := e.remoteStatus(t.Context(), h); err != nil || mode != "easytier" {
		t.Fatal(mode, err)
	}
	pc := e.getPeerClient(h)
	e.dialer.LANDial = original
	pc.mu.Lock()
	pc.paths[lan].connect.retry = time.Time{}
	pc.probeAfter = time.Time{}
	pc.mu.Unlock()
	if _, mode, err := e.remoteStatus(t.Context(), h); err != nil || mode != "lan" {
		t.Fatal(mode, err)
	}
	pc.closeIdle()
	e.dialer.LANDial = func(context.Context, string) (net.Conn, error) { return nil, net.ErrClosed }
	e.dialer.MeshDial = func(context.Context, config.Host) (net.Conn, error) { return nil, net.ErrClosed }
	if _, _, err := e.remoteStatus(t.Context(), h); err == nil {
		t.Fatal("both paths offline")
	}
}
func TestAdaptiveUploadBeforeTLSFallback(t *testing.T) {
	e, h, _ := adaptivePair(t, nil)
	e.dialer.LANDial = func(context.Context, string) (net.Conn, error) { return nil, net.ErrClosed }
	src := filepath.Join(t.TempDir(), "中文 & 源")
	target := src + ".out"
	if err := os.WriteFile(src, []byte("测试🙂"), 0600); err != nil {
		t.Fatal(err)
	}
	pr, pw := io.Pipe()
	go func() { _, err := writeTarSource(src, pw); pw.CloseWithError(err) }()
	defer pr.Close()
	var mode string
	_, err := e.pushRemoteFSStream(t.Context(), h, target, false, pr, &mode)
	b, readErr := os.ReadFile(target)
	if err != nil || readErr != nil || mode != "easytier" || string(b) != "测试🙂" {
		t.Fatal(err, readErr, mode)
	}
}

func TestAdaptiveConcurrentCooldownAndHostIsolation(t *testing.T) {
	e, h, _ := adaptivePair(t, nil)
	p := e.getPeerClient(h)
	second := h
	second.NodeID = config.NodeID([]byte("another"))
	q := e.getPeerClient(second)
	p.failed(lan, upload, false)
	if q.order(upload, time.Now())[0] != lan {
		t.Fatal("other host affected")
	}
	p.success(mesh, upload, time.Second, 256<<10)
	now := time.Now().Add(time.Minute)
	var recovered atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if p.order(upload, now)[0] == lan {
				recovered.Add(1)
			}
		})
	}
	wg.Wait()
	if got := recovered.Load(); got != 0 {
		t.Fatalf("concurrent trials=%d", got)
	}
	for range 10 {
		p.failed(lan, upload, false)
	}
	p.mu.Lock()
	delay := time.Until(p.paths[lan].usage[upload].retry)
	p.mu.Unlock()
	if delay > 32*time.Second || delay < 30*time.Second {
		t.Fatalf("backoff %s", delay)
	}
}

func TestAdaptiveBusinessErrorIsNotNetworkFailure(t *testing.T) {
	e, h, other := adaptivePair(t, nil)
	var path string
	if _, _, err := e.openRemoteFSReader(t.Context(), h, filepath.Join(t.TempDir(), "absent"), &path); err != protocol.ErrNotFound {
		t.Fatal(err)
	}
	if other.Load() != 0 || e.getPeerClient(h).order(download, time.Now())[0] != lan {
		t.Fatal("application failure influenced path")
	}
}

func TestAdaptiveSuccessAndJitter(t *testing.T) {
	e, h, _ := adaptivePair(t, nil)
	p := e.getPeerClient(h)
	p.success(lan, control, 100*time.Millisecond, 0)
	p.success(mesh, control, 91*time.Millisecond, 0)
	if p.order(control, time.Now())[0] != lan {
		t.Fatal("switched without meaningful improvement")
	}
	for range 4 {
		p.success(lan, control, 700*time.Millisecond, 0)
		p.success(lan, control, 25*time.Millisecond, 0)
	}
	if p.order(control, time.Now())[0] != mesh {
		t.Fatal("ignored jitter")
	}
	if p.order(upload, time.Now())[0] != lan {
		t.Fatal("control latency changed file preference")
	}
}

func TestAdaptiveStaleAuthRecordNotReused(t *testing.T) {
	e, h, other := adaptivePair(t, nil)
	if _, _, err := e.remoteStatus(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	h.Token = config.Secret()
	if _, _, err := e.remoteStatus(t.Context(), h); err != errAuth || other.Load() != 0 {
		t.Fatal("rotated token accepted or bypassed")
	}
}

func TestAdaptiveReviewT1Sequence(t *testing.T) {
	e, h, _ := adaptivePair(t, nil)
	p := e.getPeerClient(h)
	now := time.Now()
	for _, ms := range []int{16579, 14812, 23844, 43687} {
		n := int64(1 << 20)
		if ms == 43687 {
			n *= 4
		}
		p.success(lan, upload, time.Duration(ms)*time.Millisecond, n)
		if first := p.order(upload, now)[0]; first != lan {
			t.Errorf("T1 %d ms: unproven route %s", ms, first)
		}
		now = now.Add(time.Minute)
	}
	p.success(mesh, upload, 60*time.Second, 1<<20)
	if p.order(upload, now)[0] != lan {
		t.Error("slower alternate preferred")
	}
	for range 4 {
		p.failed(mesh, upload, false)
		p.success(mesh, control, time.Millisecond, 0)
		now = now.Add(time.Minute)
		if p.order(upload, now)[0] != lan {
			t.Error("failed upload preferred after status success")
		}
	}
	p.success(lan, control, 3*time.Second, 0)
	p.failed(mesh, control, false)
	if p.order(control, now.Add(time.Minute))[0] != lan {
		t.Error("RPC used as probe")
	}
}
func TestAdaptiveReviewExcludesCoolingFallback(t *testing.T) {
	e, h, _ := adaptivePair(t, nil)
	p := e.getPeerClient(h)
	p.failed(mesh, upload, false)
	if paths := p.order(upload, time.Now()); len(paths) != 1 || paths[0] != lan {
		t.Fatalf("cooled path returned: %v", paths)
	}
	p.failed(lan, upload, false)
	if got := p.order(upload, time.Now()); len(got) == 0 || got[0] != mesh {
		t.Fatal("all cooled routes must still admit a trial", got)
	}
}
func TestAdaptiveReviewMeshFirstStatus(t *testing.T) {
	e, h, calls := adaptivePair(t, nil)
	e.dialer.MeshDial = func(ctx context.Context, _ config.Host) (net.Conn, error) {
		calls.Add(1)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	p := e.getPeerClient(h)
	p.success(lan, statusProbe, 600*time.Millisecond, 0)
	p.success(mesh, statusProbe, 50*time.Millisecond, 0)
	p.probeAfter = time.Now().Add(time.Minute)
	_, path, err := e.remoteStatus(t.Context(), h)
	if path != "lan" || err != nil || calls.Load() != 1 {
		t.Fatalf("no TCP opportunity: %q %v mesh dials=%d", path, err, calls.Load())
	}
}
func TestAdaptiveReviewTruncatedArchive(t *testing.T) {
	e, h, _ := adaptivePair(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(make([]byte, 128<<10)) }))
	pc := e.getPeerClient(h)
	var mode string
	body, _, err := e.openRemoteFSReader(t.Context(), h, "src", &mode)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if _, err = io.ReadAll(body); err != nil {
		t.Fatal(err)
	}
	if pc.paths[lan].usage[download].cost > 0 {
		t.Fatal("HTTP EOF rewarded an invalid archive")
	}
}
func TestAdaptiveReviewReceiverTimeout(t *testing.T) {
	e, h, _ := adaptivePair(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, "{\"error_code\":\"ERR_TIMEOUT\"}")
	}))
	var mode string
	_, err := e.pushRemoteFSStream(t.Context(), h, "dst", false, strings.NewReader("body"), &mode)
	if err == nil || err.Error() != "ERR_TIMEOUT" {
		t.Fatal(err)
	}
	p := e.getPeerClient(h)
	if p.paths[lan].usage[upload].failures != 1 || p.order(download, time.Now())[0] != lan {
		t.Fatal("receiver stall not isolated to upload")
	}
}

func TestAdaptiveReviewProbeBudget(t *testing.T) {
	e, h, _ := adaptivePair(t, nil)
	pc := e.getPeerClient(h)
	pc.success(lan, statusProbe, 2*time.Second, 0)
	now := time.Now()
	var trials atomic.Int32
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			if pc.order(statusProbe, now)[0] == mesh {
				trials.Add(1)
			}
		})
	}
	wg.Wait()
	if trials.Load() != 1 {
		t.Fatalf("status trials=%d", trials.Load())
	}
	pc.failed(mesh, statusProbe, false)
	if pc.order(statusProbe, now.Add(5*time.Second))[0] != lan {
		t.Fatal("short cooldown overwrote probe budget")
	}
	if pc.order(statusProbe, now.Add(21*time.Second))[0] != mesh {
		t.Fatal("no read-only recovery check")
	}
}
func TestAdaptiveReviewRecoveryRequiresEvidence(t *testing.T) {
	e, h, _ := adaptivePair(t, nil)
	for _, flow := range []traffic{control, upload, download} {
		p := e.getPeerClient(h)
		p.success(lan, flow, time.Second, 256<<10)
		p.success(mesh, flow, 5*time.Second, 256<<10)
		p.failed(lan, flow, false)
		if got := p.order(flow, time.Now()); len(got) != 1 || got[0] != mesh {
			t.Fatalf("fallback %v", got)
		}
		p.success(mesh, flow, 6*time.Second, 256<<10)
		after := time.Now().Add(time.Minute)
		p.success(lan, statusProbe, time.Millisecond, 0)
		for range 5 {
			if got := p.order(flow, after); got[0] != mesh {
				t.Fatalf("status changed flow %d to %v", flow, got)
			}
		}
		p.paths[lan].usage[flow].retry = time.Time{}
		p.failed(mesh, flow, true)
		if got := p.order(flow, time.Now()); len(got) != 1 || got[0] != lan {
			t.Fatalf("no recovery after loss: %v", got)
		}
		p.success(lan, flow, time.Second, 256<<10)
		for range 10 {
			if got := p.order(flow, after); got[0] != lan {
				t.Fatalf("unstable flow %d: %v", flow, got)
			}
		}
		e.clearPeerPools()
	}
}
