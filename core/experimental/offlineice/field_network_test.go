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
		bound, published [2]string
	}{
		{"global6", [2]string{"[2600:fe01::1]:3010", "[2600:fe02::1]:3020"}, [2]string{"[2600:fe01::1]:3010", "[2600:fe02::1]:3020"}},
		{"translated4", [2]string{"10.21.1.10:3010", "10.42.1.10:3020"}, [2]string{"172.22.1.1:4500", "172.23.1.1:4600"}},
		{"translated6", [2]string{"[fd00:1::1]:3010", "[fd00:2::1]:3020"}, [2]string{"[fd00:3::1]:4500", "[fd00:4::1]:4600"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			ip := loop
			if netip.MustParseAddrPort(tc.bound[0]).Addr().Is6() {
				ip = netip.IPv6Loopback()
			}
			wires := [2]*net.UDPConn{labSocket(t, ip), labSocket(t, ip)}
			v := [2]instance{fresh(t), fresh(t)}
			var paths [2]*round
			until := time.Now().Add(time.Minute).Unix()
			for i := range paths {
				f, err := parseField([]string{[]string{"issue", "read"}[i], "routed", tc.bound[i]})
				need(t, err)
				local, remote, err := f.authorize("allow "+tc.published[i]+" "+tc.published[1-i], addr{})
				need(t, err)
				p := approval{v[i].id, v[1-i].id, digest([]byte(tc.name)), local, remote, i == 0, until}
				link := &fieldLink{wires[i], f.bind, remote, endpoint(wires[1-i].LocalAddr())}
				s := &socket{PacketConn: link, bound: f.bind, policy: p, permit: func() bool { return ctx.Err() == nil }}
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
			started := make(chan result, 1)
			go func() {
				pc, err := paths[1].connect(ctx, nil)
				started <- result{pc, err}
			}()
			b, err := paths[0].connect(ctx, answer)
			a := <-started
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
		f := fieldRun{binding: binding, opts: opts, s: s, fieldIO: fieldIO{bufio.NewReader(strings.NewReader(line)), io.Discard, io.Discard}}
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
