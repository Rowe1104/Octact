//go:build octact_native && octact_ice_lab

package offlineice

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"net"
	"time"

	"github.com/pion/stun/v4"

	"octact/core/internal/config"
)

func (f *fieldRun) observe(ctx context.Context) (addr, error) {
	if !f.binding.Available() {
		return addr{}, errDenied
	}
	if err := ctx.Err(); err != nil {
		return addr{}, err
	}
	if !f.opts.service.IsValid() {
		return addr{}, nil
	}
	s := f.s
	line, err := f.line(ctx, "observe")
	if err != nil {
		return addr{}, err
	}
	service, err := f.binding.Permit(s.bound.String(), f.opts.service.String())
	if err := ctx.Err(); err != nil {
		return addr{}, err
	}
	if line != "observe" || err != nil || !service.Available() || endpoint(s.LocalAddr()) != s.bound {
		return addr{}, errDenied
	}
	if err := ctx.Err(); err != nil {
		return addr{}, err
	}
	s.policy.Until = time.Now().Add(time.Minute).Unix()
	if s.policy.validWindow(time.Now()) != nil {
		return addr{}, errDenied
	}
	a, _, err := s.probe(ctx, f.opts.service, func(raw []byte, tx [stun.TransactionIDSize]byte, _ approval) (addr, string, error) {
		mapped, err := parseXOR(raw, tx)
		return mapped, "", err
	})
	if err != nil {
		return addr{}, err
	}
	if _, err := fieldAddress(a.String(), f.opts.loopback); err != nil ||
		a.Addr().BitLen() != s.bound.Addr().BitLen() || a == f.opts.service || !service.Available() {
		return addr{}, errDenied
	}
	if err := ctx.Err(); err != nil {
		return addr{}, err
	}
	_, err = fmt.Fprintln(f.out, "observed", a)
	return a, err
}

func (f *fieldRun) authorizePath(ctx context.Context, cancel context.CancelFunc, observed addr) error {
	line, err := f.line(ctx, "allow <own-published> <peer-published>")
	if err != nil {
		return err
	}
	s := f.s
	p := &s.policy
	p.Local, p.Remote, err = f.opts.authorize(line, observed)
	if err != nil {
		return err
	}
	pair, err := f.binding.Permit(p.Local.String(), p.Remote.String())
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	f.pair = pair
	s.permit = func() bool {
		defer f.trace.checked(time.Now())
		if f.beforeCheck != nil {
			f.beforeCheck()
		}
		if ctx.Err() != nil || s.window.Load().err() != nil {
			return false
		}
		if endpoint(s.LocalAddr()) != s.bound || !pair.Available() {
			cancel()
			return false
		}
		return ctx.Err() == nil && time.Now().Unix() < p.Until
	}
	// Use the same single-owner UDPMux even when Binding is off.
	s.observing.Store(true)
	return nil
}

// The issuer alone chooses the common expiry. The reader checks it before
// gathering, and both sides enforce it again on every packet.
func (f *fieldRun) exchange(ctx context.Context) (context.Context, error) {
	s, p := f.s, &f.s.policy
	var offer, answer []byte
	var request fieldCard
	var err error
	if p.Offerer {
		p.Until = time.Now().Add(time.Minute).Unix()
	} else {
		offer, err = f.read(ctx, "offer")
		if err != nil {
			return ctx, err
		}
		request, err = f.keys.open("offer", offer)
		if err != nil || request.Previous != "" {
			return ctx, errDenied
		}
		p.Until = request.Until
		i, err := config.ParseQUICInvite(request.Invite, p.Self, time.Now())
		if err != nil || i.Issuer != p.Peer || i.UDP != p.Remote.String() || i.PeerUDP != p.Local.String() || i.Expires < p.Until {
			return ctx, errDenied
		}
		f.invite = request.Invite
	}
	if err = s.valid(time.Now()); err != nil {
		return ctx, err
	}
	ctx, f.end = context.WithDeadline(ctx, time.Unix(p.Until, 0))
	f.console.ctx = ctx
	r, err := gather(ctx, s, nil, "")
	if err != nil {
		return ctx, err
	}
	f.path, r.standard = r, f.keys.cardIdentity
	local, err := r.exchange(request.ICE)
	if err != nil {
		return ctx, err
	}
	if p.Offerer {
		code, err := f.issue()
		if err != nil {
			return ctx, err
		}
		offer, err = f.keys.seal("offer", fieldCard{Until: p.Until, ICE: local, Invite: code})
		if err != nil {
			return ctx, err
		}
		if err = s.valid(time.Now()); err != nil {
			return ctx, err
		}
		if err = f.send("offer", offer); err != nil {
			return ctx, err
		}
		answer, err = f.read(ctx, "answer")
		if err != nil {
			return ctx, err
		}
		reply, err := f.keys.open("answer", answer)
		if err != nil || reply.Until != p.Until || reply.Invite != "" || reply.Previous != digest(offer) {
			return ctx, errDenied
		}
		if _, err = r.receive(reply.ICE, local); err != nil {
			return ctx, err
		}
		f.answer = reply.ICE
		f.transcript = digest(answer)
		return ctx, f.send("accepted", ed25519.Sign(f.keys.key, fieldInput("accepted", []byte(f.transcript))))
	}
	answer, err = f.keys.seal("answer", fieldCard{Until: p.Until, ICE: local, Previous: digest(offer)})
	if err != nil {
		return ctx, err
	}
	if err = s.valid(time.Now()); err != nil {
		return ctx, err
	}
	if err = f.send("answer", answer); err != nil {
		return ctx, err
	}
	f.transcript = digest(answer)
	return ctx, f.confirm(ctx, "accepted")
}

func (f *fieldRun) confirm(ctx context.Context, kind string) error {
	sig, err := f.read(ctx, kind)
	if err != nil {
		return err
	}
	if !ed25519.Verify(f.keys.peer, fieldInput(kind, []byte(f.transcript)), sig) {
		return errDenied
	}
	return nil
}

func (f *fieldRun) nominate(ctx context.Context) (net.PacketConn, error) {
	line, err := f.line(ctx, "start")
	if err != nil {
		return nil, err
	}
	if line != "start" || !f.startedChecks.IsZero() {
		return nil, errDenied
	}
	// Both budgets start at the confirmed input, including the first
	// blocking source check. An earlier caller or card expiry always wins.
	f.startedChecks = time.Now()
	f.mark("ice", "start")
	f.pairUntil = f.startedChecks.Add(12 * time.Second)
	if end := time.Unix(f.s.policy.Until, 0); end.Before(f.pairUntil) {
		f.pairUntil = end
	}
	if end, ok := ctx.Deadline(); ok && end.Before(f.pairUntil) {
		f.pairUntil = end
	}
	iceUntil := f.startedChecks.Add(7 * time.Second)
	if f.pairUntil.Before(iceUntil) {
		iceUntil = f.pairUntil
	}
	check, cancel := context.WithDeadline(ctx, iceUntil)
	defer cancel()
	window := &packetWindow{check, iceUntil}
	f.s.window.Store(window)
	if err := f.s.valid(time.Now()); err != nil {
		return nil, err
	}
	pc, err := f.path.connect(check, f.answer)
	if expired := window.err(); expired != nil {
		return nil, expired
	}
	if err != nil {
		return nil, err
	}
	f.s.window.Store(&packetWindow{ctx, f.pairUntil})
	return pc, nil
}
