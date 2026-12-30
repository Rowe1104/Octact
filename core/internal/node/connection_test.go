package node

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"testing"
	"testing/synctest"
	"time"

	"octact/core/internal/config"
)

type routeFixture struct {
	fixture
	lookup func(netip.AddrPort, netip.AddrPort, bool) (netip.Prefix, netip.Addr)
}

func (f routeFixture) PhysicalRoute(l, r netip.AddrPort, udp bool) (netip.Prefix, netip.Addr) {
	return f.lookup(l, r, udp)
}

type tcpEndpoints struct {
	net.Conn
	local, remote netip.AddrPort
}

func (c tcpEndpoints) LocalAddr() net.Addr  { return net.TCPAddrFromAddrPort(c.local) }
func (c tcpEndpoints) RemoteAddr() net.Addr { return net.TCPAddrFromAddrPort(c.remote) }

func TestConnectionPhysicalRoute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct{ src, dst, prefix, hop, want string }{
			{"192.168.5.10", "192.168.5.11", "192.168.5.10/24", "0.0.0.0", "lan"},
			{"192.168.5.10", "8.8.8.8", "192.168.5.10/24", "192.168.5.1", "wan"},
			{"fd12::1", "fd12::2", "fd12::1/64", "::", "lan"},
			{"2606:4700::1", "2001:4860:4860::8888", "2606:4700::1/64", "fe80::1", "wan"},
			{"10.0.0.1", "10.0.0.2", "", "", "unknown"}, // virtual interface
			{"10.0.0.1", "10.0.0.2", "10.0.0.1/24", "10.0.0.3", "unknown"},
			{"10.0.0.1", "10.0.1.2", "10.0.0.1/24", "10.0.0.3", "unknown"},
			{"10.0.0.1", "8.8.8.8", "10.0.0.2/24", "10.0.0.3", "unknown"},
			{"10.0.0.1", "8.8.8.8", "10.0.0.1/24", "0.0.0.0", "unknown"},
			{"10.0.0.1", "8.8.8.8", "10.0.0.1/24", "10.1.0.1", "unknown"},
			{"10.0.0.1", "100.64.1.1", "10.0.0.1/24", "10.0.0.3", "unknown"},
			{"10.0.0.1", "198.18.1.1", "10.0.0.1/24", "10.0.0.3", "unknown"},
			{"10.0.0.1", "192.0.2.3", "10.0.0.1/24", "10.0.0.3", "unknown"},
			{"127.0.0.1", "127.0.0.2", "127.0.0.1/8", "0.0.0.0", "unknown"},
		} {
			local := netip.AddrPortFrom(netip.MustParseAddr(tc.src), 12345)
			remote := netip.AddrPortFrom(netip.MustParseAddr(tc.dst), 1234)
			e := New(routeFixture{lookup: func(l, r netip.AddrPort, udp bool) (netip.Prefix, netip.Addr) {
				if l != local || r != remote || udp {
					t.Error("wrong socket")
				}
				p, _ := netip.ParsePrefix(tc.prefix)
				h, _ := netip.ParseAddr(tc.hop)
				return p, h
			}}, "", "test")
			pc := &peerClient{engine: e, dialCtx: t.Context()}
			c := tls.Client(tcpEndpoints{nil, local, remote}, &tls.Config{})
			s := e.observeConnection(lan, c)
			synctest.Wait()
			if got := s.result(pc); got != (connectionInfo{tc.want, "tcp"}) {
				t.Errorf("%s: %+v", tc.dst, got)
			}
			if got := e.observeConnection(mesh, c).result(pc); got != (connectionInfo{"unknown", "tcp"}) {
				t.Fatal(got)
			}
		}
	})
}

func TestConnectionFreshness(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var wait time.Duration
		e, h, dial := statusFixture(t, func() { time.Sleep(wait) })
		local := netip.MustParseAddrPort("192.168.4.3:3456")
		remote := netip.MustParseAddrPort("192.168.4.4:6543")
		e.dialer.LANDial = func(ctx context.Context, _ string) (net.Conn, error) {
			c, err := dial(ctx, h)
			return tcpEndpoints{c, local, remote}, err
		}
		var slow bool
		e.native = routeFixture{lookup: func(l, r netip.AddrPort, udp bool) (netip.Prefix, netip.Addr) {
			if slow {
				time.Sleep(time.Second)
			}
			return netip.PrefixFrom(l.Addr(), 24), netip.IPv4Unspecified()
		}}
		check := func(want string) {
			t.Helper()
			start := time.Now()
			v, err := e.dispatch(t.Context(), "ui", "host_status", []byte(`{"host":"lab"}`))
			if err != nil {
				t.Fatal(err)
			}
			st := v.(Status)
			if raw, err := json.Marshal(st); err != nil || !bytes.Contains(raw, []byte(fmt.Sprintf(`"latency_ms":%d`, wait.Milliseconds()))) {
				t.Fatal("missing serialized latency")
			}
			if st.NetworkScope != want || st.TransportProtocol != "tcp" || st.Connection != "lan" ||
				st.Latency == nil || *st.Latency != wait.Milliseconds() || time.Since(start) != wait {
				t.Fatalf("scope=%s protocol=%s elapsed=%v", st.NetworkScope, st.TransportProtocol, time.Since(start))
			}
		}
		wait = 100 * time.Microsecond
		check("lan") // successful sub-millisecond probe still has a latency
		wait = time.Millisecond
		check("lan")
		wait = 3100 * time.Millisecond
		check("unknown") // expired during this response
		wait = time.Millisecond
		time.AfterFunc(wait/2, e.networkChanged)
		start := time.Now()
		st, _, err := e.remoteStatus(t.Context(), h)
		if err != nil || time.Since(start) != wait || st.connectionInfo != (connectionInfo{"unknown", "unknown"}) {
			t.Fatalf("network change: %+v %v", st.connectionInfo, err)
		}
		synctest.Wait() // The invalidated observation may still be finishing.
		slow = true
		check("unknown") // late route does not stall refresh
		time.Sleep(2 * time.Second)
		check("unknown") // late completion cannot populate a later probe
		time.Sleep(2 * time.Second)
	})
}

func TestConnectionStatusAPI(t *testing.T) {
	e, rt, _ := launch(t)
	for _, alias := range []string{"实验室", "offline"} {
		peer, _, _ := launch(t)
		h, err := e.store.AddCode(peer.store.Settings().Code(peer.addr), alias)
		if err != nil {
			t.Fatal(err)
		}
		if alias == "offline" {
			h.Token = config.Secret()
			if err := e.store.Put(h); err != nil {
				t.Fatal(err)
			}
		}
	}
	call := func(action, body string) json.RawMessage {
		t.Helper()
		raw, err := rt.Call(t.Context(), "ui", action, json.RawMessage(body))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	check := func(m map[string]any) {
		t.Helper()
		if m["network_scope"] != "unknown" || m["transport_protocol"] != "tcp" || m["connection"] != "lan" || m["latency_ms"] == nil {
			t.Fatal("missing live connection fields")
		}
	}
	var single map[string]any
	if err := json.Unmarshal(call("host_status", `{"host":"实验室"}`), &single); err != nil {
		t.Fatal(err)
	}
	check(single)
	for _, ping := range []bool{true, false} {
		var list []map[string]any
		if err := json.Unmarshal(call("hosts_list", fmt.Sprintf(`{"ping":%t}`, ping)), &list); err != nil || len(list) != 3 {
			t.Fatal(err)
		}
		for _, item := range list {
			if ping && item["alias"] == "实验室" {
				check(item)
				inner := item["status"].(map[string]any)
				if inner["network_scope"] != nil || inner["transport_protocol"] != nil || inner["connection"] != nil || inner["latency_ms"] != nil {
					t.Fatal("nested connection fields")
				}
			} else if item["network_scope"] != nil || item["transport_protocol"] != nil {
				t.Fatal("stale connection")
			}
			if ping && item["alias"] == "offline" && item["error_code"] != "ERR_AUTH" {
				t.Fatal("auth error changed")
			}
		}
	}
	if raw := call("host_status", `{"host":"local"}`); bytes.Contains(raw, []byte("transport_protocol")) {
		t.Fatal("local transport")
	}
}

func TestConnectionIgnoresPeerClaims(t *testing.T) {
	id := make(chan string, 1)
	e, h, _ := adaptivePair(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"node_id":%q,"connection":"quic","latency_ms":-1,"network_scope":"wan","transport_protocol":{"spoof":true}}`, <-id)
	}))
	h.Alias = "lab"
	if err := e.store.Put(h); err != nil {
		t.Fatal(err)
	}
	// The named MCP trace and the per-request connection sample must coexist.
	t.Setenv("OCTACT_TRACE_STATUS", "1")
	for _, source := range []string{"ui", "mcp"} {
		id <- h.NodeID
		v, err := e.dispatch(t.Context(), source, "host_status", []byte(`{"host":"lab"}`))
		if err != nil {
			t.Fatal(source, err)
		}
		st := v.(Status)
		if st.Connection != "lan" || st.Latency == nil || *st.Latency < 0 || st.connectionInfo != (connectionInfo{"unknown", "tcp"}) {
			t.Fatal(source, "peer controlled local observations")
		}
	}
}
