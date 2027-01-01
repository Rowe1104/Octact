package transport

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

func TestPathPolicy(t *testing.T) {
	for p := Path(-1); p <= PathCount; p++ {
		if NativeTCP.Allows(p) != (p == LAN) || Legacy.Allows(p) != (p >= LAN && p < PathCount) || Policy(255).Allows(p) {
			t.Fatal(p)
		}
	}
	if LAN.String() != "lan" || MeshPath.String() != "easytier" || QUIC.String() != "quic" || PathCount.String() != "unknown" {
		t.Fatal("unstable diagnostics")
	}
}

func TestNativeTCPRejectsImplicitTargets(t *testing.T) {
	d := NativePeerDialer("0.0.0.0:7680")
	for _, addr := range []string{"", "peer.invalid:7680", "0.0.0.0:7680", "10.0.0.1:0", "127.0.0.1:80", "[::1]:80", "[::ffff:127.0.0.1]:80", "[fe80::1%en0]:7680", "192.0.2.1:80", "198.18.0.1:80", "224.0.0.1:80", "255.255.255.255:80", "[2001:db8::1]:80"} {
		if _, err := d.DialPath(t.Context(), LAN, config.Host{LANAddr: addr}); !errors.Is(err, protocol.ErrUnreachable) {
			t.Errorf("accepted %q", addr)
		}
	}
}

func TestSinglePathDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	end, _ := ctx.Deadline()
	calls := 0
	d := PeerDialer{LANDial: func(trial context.Context, _ string) (net.Conn, error) {
		calls++
		if until, ok := trial.Deadline(); !ok || until.After(end) {
			t.Error("extended deadline")
		}
		return nil, net.ErrClosed
	}, MeshDial: func(context.Context, config.Host) (net.Conn, error) { t.Fatal("implicit fallback"); return nil, nil }}
	h := config.Host{LANAddr: "127.0.0.1:1"}
	if _, err := d.DialPath(ctx, LAN, h); !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
	cancel()
	if _, err := d.DialPath(ctx, LAN, h); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal(err, calls)
	}
}
