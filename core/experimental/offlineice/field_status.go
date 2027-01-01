//go:build octact_native && octact_ice_lab

package offlineice

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"time"

	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/node"
	"octact/core/internal/protocol"
)

const fieldVersion = "p3-status-1"

// Permit buffer sizing only, never expose batch, ancillary or raw-socket I/O.
type fieldPackets struct {
	net.PacketConn
	s *socket
}

func (p fieldPackets) SetReadBuffer(n int) error  { return p.s.SetReadBuffer(min(n, 256<<10)) }
func (p fieldPackets) SetWriteBuffer(n int) error { return p.s.SetWriteBuffer(min(n, 256<<10)) }

// Use the existing restricted P2 server and authenticated loopback API. Neither
// side offers a general RPC dispatcher. Only the reader receives a P2 code.
func (f *fieldRun) status(ctx context.Context, pc net.PacketConn) (err error) {
	p := f.s.policy
	e, auditFailed := node.NewFieldEngine(f.fs, f.dir, fieldVersion)
	defer func() {
		if auditFailed() {
			fmt.Fprintln(&f.summary, "STOP audit write failed")
			err = errors.Join(err, protocol.ErrIO)
		}
	}()
	if err = e.StartFieldStatus(ctx, fieldPackets{pc, f.s}, f.pair, p.Self, p.Peer, p.Offerer, f.mark); err != nil {
		return err
	}
	defer func() {
		f.mark("node", "stop_begin")
		localapi.CloseIdleICELabConnections()
		done, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		err = errors.Join(err, e.Stop(done))
		select {
		case <-e.Done():
			f.mark("node", "stopped")
		default:
			f.stopPending = true
			f.mark("node", "stop_timeout")
		}
	}()
	rt, err := localapi.Client(f.fs, f.dir)
	if err != nil {
		return err
	}
	api, err := netip.ParseAddrPort(rt.Addr)
	if err != nil || api.Addr() != loop || api.Port() == 0 || rt.PID != os.Getpid() || rt.LANFiles || rt.LANExec {
		return errDenied
	}
	peer, _ := json.Marshal(map[string]string{"peer": p.Peer})
	f.mark("node", "ready")
	if p.Offerer {
		// A denied reverse query is local. Never issue a reciprocal grant.
		if _, err = rt.Call(ctx, "cli", "invite_status", peer); err == nil || err.Error() != protocol.ErrNotFound.Error() {
			return errDenied
		}
		if _, err = fmt.Fprintln(&f.summary, "reverse=ERR_NOT_FOUND"); err != nil {
			return err
		}
		f.stage = "receipt"
		f.mark("handoff", "waiting")
		ack := f.confirm(ctx, "receipt")
		if ack == nil {
			f.mark("handoff", "receipt_verified")
		} else {
			f.mark("handoff", "receipt_missing_or_invalid")
		}
		revokeCtx, end := context.WithTimeout(ctx, 2*time.Second)
		defer end()
		raw, revoke := rt.Call(revokeCtx, "cli", "invite_revoke", peer)
		if revoke == nil {
			if result, parseErr := protocol.ParseStrictJSON(raw, 2048); parseErr != nil || len(result) != 1 || result["ok"] != true {
				revoke = protocol.ErrOutcomeUnknown
			}
		}
		if revoke == nil {
			f.revoked = true
			f.mark("invite_revoke", "done")
		}
		return errors.Join(ack, revoke)
	}
	// Pairing starts at the coordinated ICE start, never at the beginning
	// of interactive input. A receipt query cannot extend that deadline.
	pair, stop := context.WithDeadline(ctx, f.startedChecks.Add(12*time.Second))
	err = f.redeem(pair, rt.Call)
	stop()
	if err != nil {
		return err
	}
	budget, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	f.stage = "status"
	f.mark("invite_status", "local_begin")
	raw, err := rt.Call(budget, "cli", "invite_status", peer)
	if err != nil {
		if budget.Err() == context.DeadlineExceeded {
			f.mark("invite_status", "budget_exhausted")
		}
		f.mark("invite_status", "local_failed")
		return err
	}
	var st protocol.PeerStatus
	if json.Unmarshal(raw, &st) != nil || st.NodeID != p.Peer || st.Name != "Octact 只读实验 + 50%" ||
		st.Version != fieldVersion || st.CPUs < 1 || st.Memory == 0 || st.Available > st.Memory ||
		st.Disk == 0 || st.Free > st.Disk || st.EasyTierEnabled || st.EasyTierConnected || st.MeshIP != "" {
		return errDenied
	}
	if f.opts.loopback && (st.Hostname != "fixture" || st.Shell != "synthetic" || st.Memory != 1024 || st.Disk != 4096) {
		return errDenied
	}
	f.mark("invite_status", "verified")
	forget, end := context.WithTimeout(ctx, 2*time.Second)
	defer end()
	if _, err = rt.Call(forget, "cli", "invite_forget", peer); err != nil {
		return err
	}
	f.mark("invite_forget", "done")
	f.stage = "receipt"
	if err := f.send("receipt", ed25519.Sign(f.keys.key, fieldInput("receipt", []byte(f.transcript)))); err != nil {
		return err
	}
	f.mark("handoff", "receipt_sent")
	return nil
}

// Never POST a second redemption. Only the original issuer, peer, ID, secret
// and UDP tuple can retrieve an already committed receipt on a fresh pinned
// QUIC connection. A failed lookup doesn't prove the first POST was lost.
func (f *fieldRun) redeem(ctx context.Context, call func(context.Context, string, string, json.RawMessage) (json.RawMessage, error)) error {
	p := f.s.policy
	i, err := config.ParseQUICInvite(f.invite, p.Self, time.Now())
	if err != nil || i.Issuer != p.Peer || i.UDP != p.Remote.String() || i.PeerUDP != p.Local.String() {
		return errDenied
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	f.stage = "redeem"
	f.mark("invite_redeem", "local_begin")
	card, _ := json.Marshal(map[string]string{"card": f.invite})
	raw, err := call(ctx, "cli", "invite_redeem", card)
	if err != nil {
		if err.Error() != protocol.ErrOutcomeUnknown.Error() {
			f.mark("invite_redeem", "local_failed")
			return err
		}
		f.mark("invite_redeem", "outcome_unknown")
		if ctx.Err() == context.DeadlineExceeded {
			f.mark("invite_redeem", "budget_exhausted")
		}
		if ctx.Err() != nil || time.Now().Unix() >= p.Until {
			return protocol.ErrOutcomeUnknown
		}
		f.stage = "recover"
		f.mark("invite_recover", "local_begin")
		raw, err = call(ctx, "cli", "invite_recover", card)
		if err != nil {
			f.mark("invite_recover", "local_failed")
			return protocol.ErrOutcomeUnknown
		}
		f.recovered = true
	}
	result, err := protocol.ParseStrictJSON(raw, 2048)
	if err != nil || len(result) != 2 || result["peer"] != i.Issuer || result["id"] != i.ID {
		f.mark("invite_"+f.stage, "mismatched_receipt")
		return protocol.ErrOutcomeUnknown
	}
	f.mark("invite_"+f.stage, "local_done")
	return nil
}
