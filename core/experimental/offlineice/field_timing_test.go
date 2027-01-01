//go:build octact_native && octact_ice_lab

package offlineice

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/stun/v4"
)

// Drop the entire response flight, including retransmissions, while retaining
// ICE consent checks. Only a later QUIC v1 Initial opens the recovery path.
type replyLoss struct {
	*net.UDPConn
	blocked, observed atomic.Bool
	allowRecovery     bool
	mark              func(string, string)
}

func (c *replyLoss) WriteTo(b []byte, to net.Addr) (int, error) {
	if c.blocked.Load() && !stun.IsMessage(b) {
		if c.observed.CompareAndSwap(false, true) {
			c.mark("fixture", "dropped")
		}
		return len(b), nil
	}
	return c.UDPConn.WriteTo(b, to)
}

func (c *replyLoss) ReadFrom(b []byte) (int, net.Addr, error) {
	n, from, err := c.UDPConn.ReadFrom(b)
	if err == nil && c.allowRecovery && c.observed.Load() && n >= 1200 &&
		b[0]&0xf0 == 0xc0 && string(b[1:5]) == "\x00\x00\x00\x01" && c.blocked.CompareAndSwap(true, false) {
		c.mark("fixture", "new_initial")
	}
	return n, from, err
}

// Only called by TestFieldChild after requiring an exact loopback pair. No
// command option, environment switch or delay in the standalone program.
func timingFixture(mode string, cancel context.CancelFunc) func(*fieldRun) {
	return func(f *fieldRun) {
		// Arm one blocking validation only after the full handoff. Both
		// processes must independently fail before ICE or any local redemption.
		switch mode {
		case "slow8", "slow12", "cancel-check":
			orig := f.mark
			var pending atomic.Bool
			f.mark = func(op, step string) {
				orig(op, step)
				if op == "ice" && step == "start" {
					pending.Store(true)
				}
			}
			f.beforeCheck = func() {
				if !pending.Swap(false) {
					return
				}
				switch mode {
				case "slow8":
					time.Sleep(8 * time.Second)
				case "slow12":
					time.Sleep(12200 * time.Millisecond)
				case "cancel-check":
					cancel()
				}
				orig("fixture", "snapshot_returned")
			}
			return
		}
		if !f.opts.issuer {
			return
		}
		switch mode {
		case "write-accepted":
			c := f.fieldChannel.(*fieldIO)
			c.out = failAccepted{c.out}
		case "drop-reply", "drop-all":
			orig := f.mark
			loss := &replyLoss{UDPConn: f.s.PacketConn.(*net.UDPConn), allowRecovery: mode == "drop-reply", mark: orig}
			f.s.PacketConn = loss
			f.mark = func(op, step string) {
				orig(op, step)
				if step == "grant_persisted" {
					loss.blocked.Store(true)
				}
			}
		case "interrupt":
			orig := f.mark
			f.mark = func(op, step string) {
				orig(op, step)
				if step == "grant_persisted" {
					cancel()
					time.Sleep(150 * time.Millisecond)
					orig("fixture", "release")
				}
			}
		case "permit60":
			f.beforeCheck = func() { time.Sleep(60 * time.Millisecond) }
		case "permit6":
			f.beforeCheck = func() { time.Sleep(6 * time.Millisecond) }
		case "late":
			orig := f.mark
			f.mark = func(op, step string) {
				orig(op, step)
				if step == "grant_persisted" {
					time.Sleep(5250 * time.Millisecond)
					orig("fixture", "release")
				}
			}
		}
	}
}

func timingPeers(t *testing.T, ip netip.Addr, mode string) (*fieldProcess, *fieldProcess) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 24*time.Second)
	t.Cleanup(cancel)
	one, two := labSocket(t, ip), labSocket(t, ip)
	x, y := endpoint(one.LocalAddr()), endpoint(two.LocalAddr())
	need(t, one.Close())
	need(t, two.Close())
	t.Cleanup(func() { checkReleased(t, x); checkReleased(t, y) })
	b := launchField(t, ctx, "issue", mode, x, addr{})
	a := launchField(t, ctx, "read", mode, y, addr{})
	for _, pair := range [][2]*fieldProcess{{b, a}, {a, b}} {
		pair[1].send(t, pair[0].take(t, "pin")+"\r\n"+pair[0].take(t, "identity"))
	}
	a.send(t, fmt.Sprint("allow ", y, " ", x))
	b.send(t, fmt.Sprint("allow ", x, " ", y))
	offer := b.take(t, "offer")
	if mode == "handoff" {
		time.Sleep(600 * time.Millisecond)
	}
	a.send(t, offer)
	b.send(t, a.take(t, "answer"))
	a.send(t, b.take(t, "accepted"))
	b.send(t, "start")
	a.send(t, "start")
	return a, b
}

// Log only enumerated phase points and numeric counters. Never dump stdout,
// child errors, identities, endpoints or invitation payloads on failure.
func dumpTiming(t *testing.T, role string, p *fieldProcess) {
	t.Helper()
	for _, l := range strings.Split(p.log.String(), "\n") {
		if strings.HasPrefix(l, "timing_us=") || strings.HasPrefix(l, "permit_calls=") {
			t.Log(role, l)
		}
	}
}

func TestFieldTiming(t *testing.T) {
	for _, ip := range []netip.Addr{loop, netip.IPv6Loopback()} {
		for _, mode := range []string{"clean", "handoff", "permit6", "permit60", "late", "drop-reply", "drop-all", "interrupt", "no-receipt"} {
			t.Run(family(ip)+"/"+mode, func(t *testing.T) {
				a, b := timingPeers(t, ip, mode)
				line, err := a.out.ReadString('\n')
				got := err == nil && strings.HasPrefix(line, "receipt ")
				if got && mode != "no-receipt" {
					if mode == "handoff" {
						time.Sleep(400 * time.Millisecond)
					}
					b.send(t, strings.TrimSuffix(line, "\n"))
				} else {
					// Let the pending, delayed response finish before ending the
					// independent receipt handoff. Never resubmit a request.
					time.Sleep(650 * time.Millisecond)
					b.in.Close()
				}
				left, right := a.finish(t, got), b.finish(t, got && mode != "no-receipt")
				dumpTiming(t, "read", a)
				dumpTiming(t, "issue", b)
				t.Logf("mode=%s read=%s issue=%s release=2", mode, left["result"], right["result"])
				request, issuer := a.log.String(), b.log.String()
				count := func(log, op, step string) int { return strings.Count(log, "op="+op+" step="+step+"\n") }
				if strings.Count(issuer, "step=grant_persisted\n") != 1 ||
					count(request, "invite_redeem", "request_written") != 1 ||
					count(issuer, "invite_redeem", "request_received") != 1 ||
					count(issuer, "invite_revoke", "done")+count(issuer, "invite_revoke", "offline_done")+count(issuer, "invite_revoke", "already_absent") != 1 ||
					left["timing_overflow"] != "false" || right["timing_overflow"] != "false" {
					t.Fatal("expected one redemption, one retirement and a complete trace")
				}
				switch mode {
				case "drop-all", "interrupt":
					if got || left["result"] != "ERR_OUTCOME_UNKNOWN" ||
						count(request, "invite_recover", "local_begin") != 1 || count(request, "invite_status", "local_begin") != 0 {
						t.Fatal("uncertain grant did not fail closed")
					}
				case "drop-reply", "late":
					if !got || count(request, "invite_recover", "receipt_verified") != 1 ||
						count(issuer, "invite_recover", "receipt_found") != 1 || count(request, "invite_redeem", "outcome_unknown") != 1 {
						t.Fatal("expected an authenticated lookup, never a second redemption")
					}
				case "no-receipt":
					if !got || count(issuer, "handoff", "receipt_missing_or_invalid") != 1 {
						t.Fatal("lost receipt not reported")
					}
				default:
					if !got || count(request, "invite_recover", "local_begin") != 0 {
						t.Fatal("expected direct delivery")
					}
				}
				if strings.HasPrefix(mode, "drop-") && count(issuer, "fixture", "dropped") != 1 {
					t.Fatal("missing packet loss")
				}
			})
		}
	}
}

func TestFieldStartDeadline(t *testing.T) {
	for _, mode := range []string{"slow8", "slow12", "cancel-check"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			a, b := timingPeers(t, netip.IPv6Loopback(), mode)
			left, right := a.finish(t, false), b.finish(t, false)
			want := "ERR_TIMEOUT"
			if mode == "cancel-check" {
				want = "ERR_CANCELLED"
			}
			for i, child := range []*fieldProcess{a, b} {
				stats := []map[string]string{left, right}[i]
				log := child.log.String()
				if stats["stage"] != "ice" || stats["result"] != want || stats["sent"] != "0" || stats["checks"] != "0" || stats["data"] != "0" ||
					!strings.Contains(log, "step=snapshot_returned") || strings.Contains(log, "op=invite_redeem") || strings.Contains(log, "op=invite_recover") || strings.Contains(log, "op=node") {
					t.Fatal("late ICE check or invitation")
				}
			}
			if strings.Count(b.log.String(), "op=invite_revoke step=offline_done") != 1 {
				t.Fatal("issued invitation not retired")
			}
			t.Logf("result=%s sent=0 checks=0 redeem=0 offline_revoke=1 cleanup=2", want)
		})
	}
}
