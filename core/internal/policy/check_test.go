package policy

import (
	"bytes"
	"strings"
	"sync"
	"testing"

	"octact/core/internal/protocol"
)

func TestPrecheck(t *testing.T) {
	raw := strings.NewReplacer(
		"enabled: false", "enabled: true",
		"inbound_max_scopes: [readonly]", "inbound_max_scopes: [readonly, sync]",
		"local_scopes: [readonly]", "local_scopes: [readonly, exec, tunnel, gui.inspect, gui.input]",
		"allow_input: false", "allow_input: true",
		"outbound_targets: []", "outbound_targets: [bench-b]",
		"allowed_endpoints: []", "allowed_endpoints: ['[fd00::1]:80']",
		"allowed_destinations: []", "allowed_destinations: ['10.0.0.1:80']",
	).Replace(example(t))
	var store Store
	if err := store.Apply([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	ro := []string{"readonly"}
	all := []string{"readonly", "sync", "exec", "gui.inspect", "gui.input", "tunnel"}
	local := Authority{Generation: 1, Direction: Local, LocalACL: all}
	remote := Authority{Generation: 1, Direction: Inbound, InboundGrant: all}
	out := Authority{Generation: 1, Direction: Outbound, LocalACL: ro, BoundAlias: "bench-b"}
	status := Call{Method: "node.status"}
	toB := Call{Method: "node.status", Alias: "bench-b"}
	for i, tc := range []struct {
		a    Authority
		call Call
		want error
	}{
		{local, status, nil}, {remote, status, nil}, {out, toB, nil},
		{Authority{Generation: 1, Direction: Local, InboundGrant: all}, status, ErrScope},
		{Authority{Generation: 1, Direction: Inbound, LocalACL: all}, status, ErrScope},
		{Authority{Generation: 1, Direction: Inbound}, status, ErrScope},
		{Authority{Generation: 1, Direction: Outbound, LocalACL: ro}, toB, ErrTarget},
		{Authority{Generation: 1, Direction: Outbound, BoundAlias: "bench-b"}, toB, ErrScope},
		{Authority{Generation: 1, Direction: Outbound, BoundAlias: "x", LocalACL: ro}, Call{Method: "node.status", Alias: "x"}, ErrTarget},
		{Authority{Generation: 1, Direction: Local, LocalACL: ro}, Call{Method: "exec.run"}, ErrScope},
		{Authority{Generation: 1, Direction: Inbound, InboundGrant: ro}, Call{Method: "sync.apply"}, ErrScope},
		{Authority{Generation: 1, Direction: Local, LocalACL: []string{"readonly", "gui.input"}}, status, ErrScope},
		{Authority{Generation: 1, Direction: Local, LocalACL: []string{"readonly", "other"}}, status, ErrScope},
		{local, toB, ErrTarget}, {remote, toB, ErrScope}, {out, status, ErrTarget},
		{local, Call{Method: "node.doctor"}, nil},
		{remote, Call{Method: "node.doctor", Endpoint: "[fd00::1]:80"}, nil},
		{local, Call{Method: "node.doctor", Endpoint: "[fd00:0::1]:80"}, ErrTarget},
		{local, Call{Method: "node.doctor", Endpoint: "10.0.0.1:80"}, ErrTarget},
		{local, Call{Method: "tunnel.open", Endpoint: "[fd00::1]:80"}, ErrTarget},
		{local, Call{Method: "tunnel.open", Endpoint: "10.0.0.1:80"}, ErrUnavailable},
		{local, Call{Method: "exec.run"}, ErrUnavailable}, {remote, Call{Method: "exec.run"}, ErrScope},
		{local, Call{Method: "sync.apply"}, ErrScope}, {remote, Call{Method: "sync.apply"}, ErrUnavailable},
		{local, Call{Method: "gui.act"}, ErrUnavailable}, {remote, Call{Method: "gui.act"}, ErrScope},
		{local, Call{Method: "node.request_status"}, ErrUnavailable},
		{local, Call{Method: "pair.complete"}, ErrUnavailable}, {local, Call{Method: "resume"}, ErrUnavailable},
		{local, Call{Method: "unknown"}, ErrUnavailable}, {local, Call{Method: "node.status", Endpoint: "x"}, protocol.ErrParams},
	} {
		if got := store.Precheck(tc.a, tc.call); got != tc.want {
			t.Errorf("case %d %s: got %v want %v", i, tc.call.Method, got, tc.want)
		}
	}
}

func TestReload(t *testing.T) {
	var store Store
	raw := []byte(example(t))
	a := Authority{Direction: Local, LocalACL: []string{"readonly"}, Generation: 1}
	status := Call{Method: "node.status"}
	check := func(want error) {
		t.Helper()
		if got := store.Precheck(a, status); got != want {
			t.Fatalf("got %v want %v", got, want)
		}
	}
	check(ErrPaused)
	if err := store.Apply(raw); err != nil {
		t.Fatal(err)
	}
	clear(raw)
	check(nil)
	if err := store.Precheck(Authority{Generation: 1, Direction: Inbound, InboundGrant: a.LocalACL}, status); err != ErrScope {
		t.Fatal(err)
	}
	raw = []byte(example(t))
	if err := store.Apply(bytes.Replace(raw, []byte("local_scopes: [readonly]"), []byte("local_scopes: []"), 1)); err != nil {
		t.Fatal(err)
	}
	check(ErrRevoked)
	a.Generation = 2
	check(ErrScope)
	if err := store.Apply(nil); err == nil {
		t.Fatal("accepted missing policy")
	}
	check(ErrPaused)
	if st := store.Inspect(); st.Valid || !st.Paused || st.Generation != 3 || st.Listen != "127.0.0.1:7680" {
		t.Fatal(st)
	}
	if err := store.Apply(raw); err != nil {
		t.Fatal(err)
	}
	a.Generation = 4
	check(ErrPaused)
	if st := store.Inspect(); !st.Valid || !st.Paused || st.Generation != 4 {
		t.Fatal(st)
	}
}

func TestConcurrentSnapshots(t *testing.T) {
	var store Store
	raw := []byte(example(t))
	other := bytes.Replace(raw, []byte("enabled: false\n  listen: \"127.0.0.1:7680\""), []byte("enabled: true\n  listen: \"10.0.0.1:80\""), 1)
	if err := store.Apply(raw); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, data := range [][]byte{raw, other} {
		wg.Go(func() {
			for range 30 {
				if err := store.Apply(data); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	for range 4 {
		wg.Go(func() {
			var gen uint64
			for range 1000 {
				st := store.Inspect()
				if st.Generation < gen || !st.Valid || st.Enabled != (st.Listen == "10.0.0.1:80") {
					t.Error(st)
					return
				}
				gen = st.Generation
				a := Authority{Direction: Local, LocalACL: []string{"readonly"}, Generation: gen}
				err := store.Precheck(a, Call{Method: "node.status"})
				if (st.Paused && err != ErrPaused) || (err != nil && err != ErrPaused && err != ErrRevoked) {
					t.Error(err)
					return
				}
			}
		})
	}
	store.Pause()
	wg.Wait()
	if st := store.Inspect(); !st.Paused || st.Generation != 62 {
		t.Fatal(st)
	}
	if err := store.Precheck(Authority{}, Call{}); err != ErrPaused {
		t.Fatal(err)
	}
}
