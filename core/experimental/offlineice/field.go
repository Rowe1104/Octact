//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"octact/core/internal/audit"
	"octact/core/internal/config"
	"octact/core/internal/protocol"
	"octact/core/internal/transport"
	"octact/core/ports"
)

// The command supplies only private state and counters. The restricted
// endpoint never dispatches general host operations.
type fieldHost struct {
	ports.Host
	sys      ports.FieldPlatform
	loopback bool
}

func (h fieldHost) Lock(path string) (io.Closer, error) { return h.sys.Lock(path) }
func (h fieldHost) Replace(tmp, path string) error      { return h.sys.Replace(tmp, path) }
func (h fieldHost) CheckFile(path string) error         { return h.sys.Private(path, false) }
func (h fieldHost) Secure(dir string) error             { return h.sys.Private(dir, true) }
func (fieldHost) Desktop() string                       { return "headless" }
func (fieldHost) Target() (string, string)              { return runtime.GOOS, runtime.GOARCH }
func (h fieldHost) Overview(dir string) (uint64, uint64, uint64, uint64, error) {
	if h.loopback {
		return 1024, 512, 4096, 2048, nil
	}
	return h.sys.Overview(dir)
}

type fieldRun struct {
	fieldChannel
	console            *fieldConsole
	summary            strings.Builder
	binding            *transport.FieldBinding
	pair               *transport.InviteUDP
	opts               fieldOptions
	dir                string
	fs                 fieldHost
	s                  *socket
	path               *round
	keys               *fieldKeys
	end                context.CancelFunc
	invite, transcript string
	answer             []byte
	stage              string
	trace              fieldTrace
	mark               func(string, string)
	beforeCheck        func()
	startedChecks      time.Time
	pairUntil          time.Time
	issuedID           string
	revoked, recovered bool
	stopPending        bool
}

func fieldResult(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, protocol.ErrOutcomeUnknown):
		// A concurrent stop or cleanup failure cannot resolve a submitted POST.
		return protocol.ErrOutcomeUnknown.Error()
	case errors.Is(err, context.Canceled):
		return "ERR_CANCELLED"
	case errors.Is(err, context.DeadlineExceeded):
		return "ERR_TIMEOUT"
	case errors.Is(err, errDenied):
		return protocol.ErrAuth.Error()
	case errors.Is(err, errMissingCard):
		return "ERR_NODE_UNREACHABLE signaling_required"
	case errors.Is(err, errBlocked):
		return "ERR_NODE_UNREACHABLE udp_unconfirmed"
	}
	switch protocol.Code(err.Error()) {
	case protocol.ErrAuth, protocol.ErrOutcomeUnknown, protocol.ErrUnreachable, protocol.ErrParse,
		protocol.ErrNotFound, protocol.ErrTimeout, protocol.ErrCancelled, protocol.ErrEncoding:
		return err.Error()
	}
	return "ERR_IO"
}

// FieldStatus owns the standard streams for a single foreground exchange.
// Do not concurrently access these handles. No port retries, subprocesses,
// shared scratch, system changes or fallback transport.
func FieldStatus(parent context.Context, sys ports.FieldPlatform, args []string, in, out, stderr *os.File) (code int) {
	return fieldStatus(parent, sys, args, in, out, stderr, nil, nil)
}

func fieldStatus(parent context.Context, sys ports.FieldPlatform, args []string, in, out, stderr *os.File, channel func(*fieldConsole, *approval) fieldChannel, prepare func(*fieldRun)) (code int) {
	// Only prompts are live. Buffer the bounded summaries and flush once,
	// after retirement, socket close and private directory cleanup, even when
	// the parent was cancelled. Failure of this final write is never success.
	var f fieldRun
	log := &f.summary
	defer func() {
		final, stop := context.WithTimeout(context.Background(), 250*time.Millisecond)
		defer stop()
		if n, err := sys.WriteOutput(final, stderr, []byte(log.String())); err != nil || n != log.Len() {
			code = 3
		}
	}()
	opts, err := parseField(args)
	if err != nil {
		fmt.Fprintln(log, "p3status <issue|read> <loopback|routed> <local-IP:port> [--binding <service-IP:port>]")
		return 2
	}
	dir, err := sys.Scratch()
	if err != nil {
		fmt.Fprintln(log, "STOP private scratch unavailable")
		return 2
	}
	f.opts, f.dir, f.stage = opts, dir, "bind"
	defer func() {
		if f.stopPending {
			fmt.Fprintln(log, "STOP engine shutdown and private cleanup unconfirmed")
			code = 3
			return
		}
		// Refuse an untrusted entry instead of following redirects.
		check := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return sys.Private(path, d.IsDir())
		})
		if check != nil || os.RemoveAll(dir) != nil {
			fmt.Fprintln(log, "STOP private scratch cleanup incomplete")
			code = 3
		} else if _, err := fmt.Fprintln(log, "cleanup=removed"); err != nil {
			code = 3
		}
	}()
	if sys.Private(dir, true) != nil {
		return 2
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	f.console = &fieldConsole{ctx: ctx, sys: sys, in: in}
	f.fs = fieldHost{sys: sys, loopback: opts.loopback}
	f.binding, err = transport.PinFieldBinding(opts.bind, sys.Snapshot())
	if err != nil {
		fmt.Fprintln(log, "STOP source")
		return 1
	}
	conn, err := net.ListenUDP(family(opts.bind.Addr()), udp(opts.bind))
	if err != nil {
		fmt.Fprintln(log, "STOP bind")
		return 1
	}
	f.s = &socket{PacketConn: conn, bound: opts.bind}
	f.s.policy.Offerer = opts.issuer
	if channel == nil {
		f.fieldChannel = &fieldIO{bufio.NewReaderSize(f.console, 1024), fieldOutput{f.console, out, 2 * time.Second}, fieldOutput{f.console, stderr, 500 * time.Millisecond}}
	} else {
		f.fieldChannel = channel(f.console, &f.s.policy)
	}
	begin := time.Now()
	f.trace.start = begin
	f.mark = f.trace.record
	if prepare != nil && opts.loopback {
		prepare(&f)
	}
	err = f.run(ctx, cancel)
	if f.end != nil {
		f.end()
	}
	if f.path != nil {
		err = errors.Join(err, f.path.Close())
	}
	err = errors.Join(err, f.s.Close())
	f.mark("path", "closed")
	retireFailed := false
	if f.issuedID != "" && !f.revoked && !f.stopPending {
		if retireErr := f.retireOffline(); retireErr != nil {
			retireFailed = true
			f.mark("invite_revoke", "unconfirmed")
			err = errors.Join(err, protocol.ErrOutcomeUnknown, retireErr)
		}
	}
	if f.trace.report(log) != nil {
		return 3
	}
	st := f.s.stats()
	if st.Overlap+st.Rejected != 0 || !st.Closed || err == nil && (!st.Bound || st.Checks == 0 || st.Data == 0) {
		err = errors.Join(err, protocol.ErrIO)
	}
	if parent.Err() != nil && !retireFailed && !errors.Is(err, protocol.ErrOutcomeUnknown) {
		err = parent.Err()
	}
	if _, writeErr := fmt.Fprintf(log, "source=cli role=%s peer=%.12s family=%s stage=%s result=%s elapsed_ms=%d probes=%d sent=%d checks=%d data=%d filtered=%d rejected=%d overlaps=%d closed=%t\n",
		args[0], f.s.policy.Peer, family(opts.bind.Addr()), f.stage, fieldResult(err), time.Since(begin).Milliseconds(),
		st.Probes, st.Sent, st.Checks, st.Data, st.Filtered, st.Rejected, st.Overlap, st.Closed); writeErr != nil {
		return 3
	}
	if retireFailed {
		fmt.Fprintln(log, "STOP retirement=unconfirmed")
		return 3
	}
	if parent.Err() == context.Canceled {
		return 130
	}
	if err != nil {
		return 1
	}
	return 0
}

func (f *fieldRun) initialize() (tls.Certificate, error) {
	store, err := config.Open(f.fs, f.dir)
	if err != nil {
		return tls.Certificate{}, err
	}
	if !store.Fresh() {
		return tls.Certificate{}, errors.Join(errDenied, store.Close())
	}
	f.s.policy.Self = store.Settings().NodeID
	err = store.Update(func(cfg *config.Settings) {
		cfg.Name = "Octact 只读实验 + 50%"
		cfg.ListenAddr = "127.0.0.1:0"
		cfg.EasyTierEnabled = false
		cfg.RelayPeers = nil
	})
	return store.Certificate(), errors.Join(err, store.Close())
}

func (f *fieldRun) issue() (code string, err error) {
	store, err := config.Open(f.fs, f.dir)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	p := f.s.policy
	if store.Settings().NodeID != p.Self {
		return "", errDenied
	}
	pairs, err := store.OpenQUICPairings()
	if err != nil {
		return "", err
	}
	defer pairs.Close()
	i, err := pairs.IssueAt(p.Peer, config.InviteAddresses{UDP: p.Local.String(), PeerUDP: p.Remote.String()})
	if err != nil {
		return "", err
	}
	f.issuedID = i.ID
	return i.Code(), nil
}

// Cancellation can tear down the loopback API before the issuer can use it.
// Only after shutdown, inspect the original store and retire this exact epoch
// if it still exists. Never reissue an ambiguous local mutation unconditionally.
func (f *fieldRun) retireOffline() (err error) {
	store, err := config.Open(f.fs, f.dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	p := f.s.policy
	if store.Fresh() || store.Settings().NodeID != p.Self {
		return errDenied
	}
	pairs, err := store.OpenQUICPairings()
	if err != nil {
		return err
	}
	defer pairs.Close()
	active, err := pairs.RetireFieldInvite(p.Peer, f.issuedID, config.InviteAddresses{UDP: p.Local.String(), PeerUDP: p.Remote.String()})
	if err != nil {
		return err
	}
	if !active {
		f.mark("invite_revoke", "already_absent")
		return nil
	}
	f.mark("invite_revoke", "offline_done")
	return nil
}

func (f *fieldRun) run(ctx context.Context, cancel context.CancelFunc) error {
	if endpoint(f.s.LocalAddr()) != f.s.bound || !f.binding.Available() {
		return errDenied
	}
	f.stage = "identity"
	f.mark("identity", "begin")
	cert, err := f.initialize()
	if err != nil {
		return err
	}
	f.keys, err = f.identify(ctx, &f.s.policy, cert)
	if err != nil {
		return err
	}
	f.stage = "binding"
	f.mark("identity", "verified")
	observed, err := f.observe(ctx)
	if err != nil {
		return err
	}
	f.stage = "approval"
	if err = f.authorizePath(ctx, cancel, observed); err != nil {
		return err
	}
	f.stage = "cards"
	f.mark("cards", "begin")
	ctx, err = f.exchange(ctx)
	if err != nil {
		return err
	}
	f.stage = "ice"
	f.mark("cards", "verified")
	pc, err := f.nominate(ctx)
	if err != nil {
		return err
	}
	f.stage = "quic"
	f.mark("ice", "nominated")
	if err = f.status(ctx, pc); err != nil {
		return err
	}
	f.stage = "audit"
	if err = f.audit(); err != nil {
		return err
	}
	f.stage = "complete"
	return ctx.Err()
}

// Confirm actual local and peer actions after shutdown. No response bodies,
// invitations, local API tokens or complete endpoint lists enter the report.
func (f *fieldRun) audit() error {
	events, err := audit.NewJournal(f.dir).Query(audit.Filter{})
	if err != nil {
		return err
	}
	direction := audit.DirectionOutbound
	if f.opts.issuer {
		direction = audit.DirectionInbound
	}
	var attempts, redeem, recovered, status, retired int
	for _, e := range events {
		if e.Direction == direction && e.Action == "invite_redeem" {
			attempts++
		}
		if e.Status != "ok" {
			continue
		}
		if e.Direction == direction {
			if e.Action == "invite_redeem" {
				redeem++
			}
			if e.Action == "invite_recover" {
				recovered++
			}
			if e.Action == "invite_status" {
				status++
			}
		}
		if e.Direction == audit.DirectionLocal && (f.opts.issuer && e.Action == "invite_revoke" || !f.opts.issuer && e.Action == "invite_forget") {
			retired++
		}
	}
	if attempts != 1 || redeem+recovered < 1 || recovered > 1 || status != 1 || retired != 1 ||
		!f.opts.issuer && f.recovered != (recovered == 1) {
		return protocol.ErrIO
	}
	_, err = fmt.Fprintf(&f.summary, "direction=%s transport=ice-quic tls=1.3 redeem=%d status=1 retired=1 attempts=%d recover=%d\n", direction, redeem, attempts, recovered)
	return err
}
