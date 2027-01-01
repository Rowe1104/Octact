//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"octact/core/internal/transport"
	"octact/core/ports"
)

// Simulate two unrelated networks over actual loopback sockets. Neither
// a candidate nor a mapped IP ever reaches the operating system as a target.
type fieldLink struct {
	*net.UDPConn
	bound, remote, wire addr
}

func (l *fieldLink) LocalAddr() net.Addr { return udp(l.bound) }

func (l *fieldLink) WriteTo(b []byte, to net.Addr) (int, error) {
	if endpoint(to) != l.remote || !fixtureIP(l.wire.Addr()) {
		return 0, errDenied
	}
	return l.UDPConn.WriteToUDPAddrPort(b, l.wire)
}

func (l *fieldLink) ReadFrom(b []byte) (int, net.Addr, error) {
	n, src, err := l.UDPConn.ReadFromUDPAddrPort(b)
	if err != nil {
		return 0, nil, err
	}
	if src != l.wire {
		return 0, nil, errDenied
	}
	return n, udp(l.remote), nil
}

func TestFieldRoutedICE(t *testing.T) {
	for _, tc := range []struct {
		name             string
		delay            time.Duration
		bound, published [2]string
	}{
		{"global6", 0, [2]string{"[2600:fe01::1]:3010", "[2600:fe02::1]:3020"}, [2]string{"[2600:fe01::1]:3010", "[2600:fe02::1]:3020"}},
		{"translated4", 0, [2]string{"10.21.1.10:3010", "10.42.1.10:3020"}, [2]string{"172.22.1.1:4500", "172.23.1.1:4600"}},
		{"translated6", 0, [2]string{"[fd00:1::1]:3010", "[fd00:2::1]:3020"}, [2]string{"[fd00:3::1]:4500", "[fd00:4::1]:4600"}},
		{"between", 8 * time.Second, [2]string{"[fd00:1::1]:3010", "[fd00:2::1]:3020"}, [2]string{"[fd00:3::1]:4500", "[fd00:4::1]:4600"}},
		{"beyond", 12200 * time.Millisecond, [2]string{"[fd00:1::1]:3010", "[fd00:2::1]:3020"}, [2]string{"[fd00:3::1]:4500", "[fd00:4::1]:4600"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			ip := loop
			if netip.MustParseAddrPort(tc.bound[0]).Addr().Is6() {
				ip = netip.IPv6Loopback()
			}
			wires := [2]*net.UDPConn{labSocket(t, ip), labSocket(t, ip)}
			v := [2]instance{fresh(t), fresh(t)}
			var paths [2]*round
			var runs [2]*fieldRun
			var slow [2]atomic.Bool
			until := time.Now().Add(time.Minute).Unix()
			for i := range paths {
				f, err := parseField([]string{[]string{"issue", "read"}[i], "routed", tc.bound[i]})
				need(t, err)
				local, remote, err := f.authorize("allow "+tc.published[i]+" "+tc.published[1-i], addr{})
				need(t, err)
				p := approval{v[i].id, v[1-i].id, digest([]byte(tc.name)), local, remote, i == 0, until}
				link := &fieldLink{wires[i], f.bind, remote, endpoint(wires[1-i].LocalAddr())}
				bits := 64
				if ip.Is4() {
					bits = 24
				}
				binding, err := transport.PinFieldBinding(f.bind, func() ([]ports.FieldLink, error) {
					if slow[i].Swap(false) {
						time.Sleep(tc.delay)
					}
					return []ports.FieldLink{{Index: 3, Prefix: netip.PrefixFrom(f.bind.Addr(), bits), Active: true}}, nil
				})
				need(t, err)
				pair, err := binding.Permit(local.String(), remote.String())
				need(t, err)
				s := &socket{PacketConn: link, bound: f.bind, policy: p, permit: pair.Available}
				run := &fieldRun{s: s, pair: pair, fieldChannel: fieldIO{bufio.NewReader(strings.NewReader("start\n")), io.Discard, io.Discard}}
				run.mark = run.trace.record
				runs[i] = run
				s.observing.Store(true)
				r, err := gather(ctx, s, nil, "")
				need(t, err)
				defer r.Close()
				r.standard, err = pinnedCards(p, fixtureCertificate(t, v[i]), fixtureCertificate(t, v[1-i]).Certificate[0])
				need(t, err)
				paths[i] = r
			}
			offer, err := paths[0].exchange(nil)
			need(t, err)
			answer, err := paths[1].exchange(offer)
			need(t, err)
			type result struct {
				pc  net.PacketConn
				err error
			}
			// Arm only after the cards have been exchanged. Both snapshots
			// eventually return the original, still-valid interface.
			begin := time.Now()
			for i := range paths {
				runs[i].path = paths[i]
				runs[i].trace.start = begin
				slow[i].Store(true)
			}
			runs[0].answer = answer
			started := make(chan result, 1)
			go func() {
				pc, err := runs[1].nominate(ctx)
				started <- result{pc, err}
			}()
			b, err := runs[0].nominate(ctx)
			a := <-started
			for i, run := range runs {
				if slow[i].Load() || run.startedChecks.Before(begin) || run.pairUntil.Sub(run.startedChecks) != 12*time.Second ||
					len(run.trace.events) == 0 || run.trace.events[0].step != "start" || run.trace.events[0].at > time.Second {
					t.Fatal("late or missing budget origin")
				}
			}
			if tc.delay != 0 {
				if err != context.DeadlineExceeded || a.err != context.DeadlineExceeded || a.pc != nil || b != nil {
					t.Fatal("late nomination")
				}
				for _, run := range runs {
					if run.s.sent.Load() != 0 || run.s.checks.Load() != 0 || run.s.active.Load() {
						t.Fatal("late ICE traffic")
					}
				}
				t.Logf("delay_ms=%d origin_ms=%d elapsed_ms=%d sent=0 checks=0", tc.delay.Milliseconds(), runs[1].startedChecks.Sub(begin).Milliseconds(), time.Since(begin).Milliseconds())
				return
			}
			need(t, err)
			need(t, a.err)
			data := []byte("单对端 + 50%")
			_, err = b.WriteTo(data, a.pc.LocalAddr())
			need(t, err)
			need(t, a.pc.SetReadDeadline(time.Now().Add(time.Second)))
			var buf [64]byte
			n, from, err := a.pc.ReadFrom(buf[:])
			if err != nil || endpoint(from) != endpoint(b.LocalAddr()) || !bytes.Equal(buf[:n], data) {
				t.Fatal("published pair did not carry a datagram")
			}
			for _, r := range paths {
				st := r.s.stats()
				if !st.Bound || st.Overlap+st.Rejected+st.Probes != 0 || st.Checks == 0 {
					t.Fatal("bad socket accounting")
				}
			}
		})
	}
}

// No network delegate. An accidental write will reach this counter.
type fieldTrap struct {
	net.PacketConn
	bound  addr
	writes int
}

func (c *fieldTrap) LocalAddr() net.Addr                   { return udp(c.bound) }
func (c *fieldTrap) WriteTo([]byte, net.Addr) (int, error) { c.writes++; return 0, errDenied }

func TestFieldDriftNoSend(t *testing.T) {
	for _, observed := range []bool{false, true} {
		opts, err := parseField([]string{"read", "routed", "10.4.1.2:2001"})
		need(t, err)
		trap := &fieldTrap{bound: opts.bind}
		index := 3
		binding, err := transport.PinFieldBinding(opts.bind, func() ([]ports.FieldLink, error) {
			return []ports.FieldLink{{Index: index, Prefix: netip.MustParsePrefix("10.4.1.2/24"), Active: true}}, nil
		})
		need(t, err)
		var mapped addr
		if observed {
			opts.service = netip.MustParseAddrPort("10.4.1.3:3001")
			service, err := binding.Permit(opts.bind.String(), opts.service.String())
			need(t, err)
			if !service.Available() {
				t.Fatal("service")
			}
			mapped = netip.MustParseAddrPort("10.4.2.2:2002")
		}
		line := "allow 10.4.2.2:2002 10.4.1.4:4001\n"
		s := &socket{PacketConn: trap, bound: opts.bind}
		f := fieldRun{binding: binding, opts: opts, s: s, fieldChannel: fieldIO{bufio.NewReader(strings.NewReader(line)), io.Discard, io.Discard}}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		need(t, f.authorizePath(ctx, cancel, mapped))
		s.policy.Until = time.Now().Add(time.Minute).Unix()
		s.active.Store(true)
		for _, indexNow := range []int{4, 3} {
			index = indexNow
			if _, err = s.WriteTo([]byte("synthetic"), udp(s.policy.Remote)); err == nil || trap.writes != 0 || f.pair.Available() {
				t.Fatal("sent after drift")
			}
		}
	}
}

func TestFieldShorterDeadlines(t *testing.T) {
	for _, mode := range []string{"parent", "card", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			until := time.Now().Add(time.Minute).Unix()
			want, _ := ctx.Deadline()
			if mode == "card" {
				until = time.Now().Unix()
				want = time.Unix(until, 0)
			}
			if mode == "parent" {
				var stop context.CancelFunc
				ctx, stop = context.WithTimeout(ctx, 30*time.Millisecond)
				defer stop()
				want, _ = ctx.Deadline()
			}
			p := approval{Local: netip.AddrPortFrom(loop, 3100), Remote: netip.AddrPortFrom(loop, 3101), Until: until}
			trap := &fieldTrap{bound: p.Local}
			s := &socket{PacketConn: trap, bound: p.Local, policy: p, permit: func() bool {
				if mode == "cancel" {
					cancel()
				}
				<-ctx.Done()
				return true
			}}
			run := fieldRun{s: s, fieldChannel: fieldIO{bufio.NewReader(strings.NewReader("start\n")), io.Discard, io.Discard}, mark: func(string, string) {}}
			expect := context.DeadlineExceeded
			if mode == "cancel" {
				expect = context.Canceled
			}
			if _, err := run.nominate(ctx); err != expect || !run.pairUntil.Equal(want) || !s.window.Load().until.Equal(want) || trap.writes != 0 {
				t.Fatal("shorter limit not enforced")
			}
		})
	}
}

func TestFieldPacketDeadline(t *testing.T) {
	for _, mode := range []string{"timeout", "cancel", "phase-change"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
			defer cancel()
			p := approval{Local: netip.AddrPortFrom(loop, 3100), Remote: netip.AddrPortFrom(loop, 3101), Until: time.Now().Add(time.Minute).Unix()}
			trap := &fieldTrap{bound: p.Local}
			s := &socket{PacketConn: trap, bound: p.Local, policy: p}
			s.active.Store(true)
			s.window.Store(&packetWindow{ctx, time.Now().Add(time.Minute)})
			s.permit = func() bool {
				if mode == "cancel" {
					cancel()
				}
				<-ctx.Done()
				if mode == "phase-change" {
					s.window.Store(&packetWindow{t.Context(), time.Now().Add(time.Minute)})
				}
				return true
			}
			if _, err := s.WriteTo([]byte("synthetic"), udp(p.Remote)); err != net.ErrClosed || trap.writes != 0 {
				t.Fatal("late write")
			}
		})
	}
}
