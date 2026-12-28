package transport

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"octact/core/ports"
)

// CandidateSet owns the actual sockets which created the mappings. It is
// single-use. A successful check transfers exactly one socket to QUIC.
type CandidateSet struct{ entries []mappedSocket }

type mappedSocket struct {
	conn  *net.UDPConn
	addrs []netip.AddrPort
}

func (s *CandidateSet) Close() {
	for _, v := range s.entries {
		v.conn.Close()
	}
	s.entries = nil
}

func (s *CandidateSet) Addresses() (out []netip.AddrPort) {
	for _, v := range s.entries {
		out = append(out, v.addrs...)
	}
	return
}

// LAN candidates are restricted to the IP already authenticated by TLS.
// A mesh's virtual addresses are never used as physical destinations.
func Gather(ctx context.Context, n ports.Network, local netip.Addr, wide bool) *CandidateSet {
	set := new(CandidateSet)
	if local.IsValid() && !fakeRange.Contains(local) && !local.IsUnspecified() && local.Zone() == "" {
		if c, e := net.ListenUDP("udp", net.UDPAddrFromAddrPort(netip.AddrPortFrom(local, 0))); e == nil {
			set.entries = append(set.entries, mappedSocket{c, []netip.AddrPort{c.LocalAddr().(*net.UDPAddr).AddrPort()}})
		}
	}
	if !wide {
		return set
	}
	ctx, cancel := context.WithTimeout(ctx, 2400*time.Millisecond)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, family := range []string{"udp6", "udp4"} {
		// Try two extra source ports on the bound IPv4 path. They can only
		// send to authenticated candidates, never a random range at a CGNAT IP.
		for slot, bound := range []bool{true, false, true, true} {
			if family == "udp6" && slot >= 2 {
				continue
			}
			if bound && n == nil {
				continue
			}
			wg.Go(func() {
				v6 := family == "udp6"
				if v6 && !globalV6() {
					return
				}
				if slot > 0 && n != nil {
					select {
					case <-ctx.Done():
						return
					case <-time.After(time.Duration(slot) * 180 * time.Millisecond):
					}
				}
				var c *net.UDPConn
				var err error
				if bound {
					probe := netip.MustParseAddr("223.5.5.5")
					if v6 {
						probe = netip.MustParseAddr("2606:4700:4700::1111")
					}
					c, err = n.ListenPhysical(ctx, probe, 0)
				} else {
					c, err = net.ListenUDP(family, nil)
				}
				if err != nil {
					return
				}
				v := mappedSocket{conn: c}
				stop := context.AfterFunc(ctx, func() { c.SetReadDeadline(time.Now()) })
				hosts := []string{"stun.chat.bilibili.com", "stun.miwifi.com", "stun.cloudflare.com"}
				if v6 {
					hosts = []string{"stun.cloudflare.com"}
					ap := c.LocalAddr().(*net.UDPAddr).AddrPort()
					if publicAddress(ap.Addr()) {
						v.addrs = append(v.addrs, ap)
					}
				}
				for _, host := range hosts {
					if ctx.Err() != nil || len(v.addrs) >= 2 {
						break
					}
					var ips []netip.Addr
					if bound {
						ips, _ = ResolvePublic(ctx, n, host, v6)
					} else {
						ips, _ = net.DefaultResolver.LookupNetIP(ctx, "ip"+family[3:], host)
					}
					for _, ip := range ips {
						ip = ip.Unmap()
						if !publicAddress(ip) || ip.Is6() != v6 {
							continue
						}
						ap := stunBinding(ctx, c, netip.AddrPortFrom(ip, 3478))
						if ap.IsValid() && !slices.Contains(v.addrs, ap) {
							v.addrs = append(v.addrs, ap)
						}
						break
					}
					if len(v.addrs) > 0 {
						break
					}
				}
				if !stop() || len(v.addrs) == 0 {
					c.Close()
					return
				}
				c.SetReadDeadline(time.Time{})
				mu.Lock()
				set.entries = append(set.entries, v)
				mu.Unlock()
			})
		}
	}
	wg.Wait()
	return set
}

func globalV6() bool {
	addrs, _ := net.InterfaceAddrs()
	for _, addr := range addrs {
		p, e := netip.ParsePrefix(addr.String())
		if e == nil && p.Addr().Is6() && !p.Addr().Is4In6() && publicAddress(p.Addr()) {
			return true
		}
	}
	return false
}

func stunBinding(ctx context.Context, c *net.UDPConn, dst netip.AddrPort) netip.AddrPort {
	var req [20]byte
	req[1] = 1
	binary.BigEndian.PutUint32(req[4:], 0x2112a442)
	rand.Read(req[8:])
	end := time.Now().Add(450 * time.Millisecond)
	if d, ok := ctx.Deadline(); ok && d.Before(end) {
		end = d
	}
	c.SetReadDeadline(end)
	if _, e := c.WriteToUDPAddrPort(req[:], dst); e == nil {
		var data [2048]byte
		for ctx.Err() == nil {
			n, from, e := c.ReadFromUDPAddrPort(data[:])
			if e != nil {
				break
			}
			if from != dst {
				continue
			}
			if a := mappedAddress(data[:n], req[4:]); a.IsValid() && a.Addr().Is4() == dst.Addr().Is4() {
				return a
			}
		}
	}
	return netip.AddrPort{}
}

func mappedAddress(packet, cookie []byte) netip.AddrPort {
	var zero netip.AddrPort
	be := binary.BigEndian
	if len(packet) < 20 || len(cookie) != 16 || be.Uint16(packet) != 0x101 || int(be.Uint16(packet[2:])) != len(packet)-20 || !bytes.Equal(packet[4:20], cookie) {
		return zero
	}
	for b := packet[20:]; len(b) >= 4; {
		typ, n := be.Uint16(b), int(be.Uint16(b[2:]))
		next := 4 + (n+3)&^3
		if next > len(b) {
			return zero
		}
		if (typ == 32 || typ == 1) && ((n == 8 && b[5] == 1) || (n == 20 && b[5] == 2)) {
			port := be.Uint16(b[6:])
			raw := slices.Clone(b[8 : 4+n])
			if typ == 32 {
				port ^= 0x2112
				for i := range raw {
					raw[i] ^= cookie[i]
				}
			}
			ip, ok := netip.AddrFromSlice(raw)
			if ok && publicAddress(ip) && !ip.Is4In6() && port >= 1024 {
				return netip.AddrPortFrom(ip, port)
			}
		}
		b = b[next:]
	}
	return zero
}

func allowedCandidate(a netip.AddrPort, lan netip.Addr) bool {
	ip := a.Addr()
	return a.Port() >= 1024 && ip.IsValid() && !ip.Is4In6() && ip.Zone() == "" && !fakeRange.Contains(ip) && (ip == lan || publicAddress(ip))
}

type CheckedSocket struct {
	Conn *net.UDPConn
	Peer netip.AddrPort
}

// Only send fixed-size authenticated probes to signaled endpoints. Never
// infer ownership of other ports just because a carrier shares a public IP.
func (s *CandidateSet) Check(ctx context.Context, peer []netip.AddrPort, lan netip.Addr, key []byte, client bool) (CheckedSocket, error) {
	defer s.Close()
	if len(peer) == 0 || len(peer) > 10 || len(key) != 32 {
		return CheckedSocket{}, net.ErrClosed
	}
	tag := func(b byte) []byte { h := hmac.New(sha256.New, key); h.Write([]byte{b}); return h.Sum(nil) }
	send, want := tag(1), tag(2)
	if !client {
		send, want = want, send
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ch := make(chan CheckedSocket)
	var wg sync.WaitGroup
	for _, v := range s.entries {
		wg.Go(func() {
			c := v.conn
			var dst []netip.AddrPort
			for _, a := range peer {
				if allowedCandidate(a, lan) && a.Addr().Is4() == v.addrs[0].Addr().Is4() {
					dst = append(dst, a)
				}
			}
			if len(dst) == 0 {
				return
			}
			var buf [64]byte
			replies := 0
			for i := 0; i < 12 && ctx.Err() == nil; i++ {
				// Keep per-socket transmission bounded even for a full offer.
				for j := range min(2, len(dst)) {
					_, _ = c.WriteToUDPAddrPort(send, dst[(i*2+j)%len(dst)])
				}
				c.SetReadDeadline(time.Now().Add(180 * time.Millisecond))
				for ctx.Err() == nil {
					n, from, e := c.ReadFromUDPAddrPort(buf[:])
					if e != nil {
						break
					}
					if !allowedCandidate(from, lan) {
						continue
					}
					if client {
						if !hmac.Equal(buf[:n], want) {
							continue
						}
					} else {
						if replies < 12 && hmac.Equal(buf[:n], want) {
							replies++
							c.WriteToUDPAddrPort(send, from)
							continue
						}
						if !hmac.Equal(buf[:n], tag(3)) {
							continue
						}
					}
					c.SetDeadline(time.Time{})
					select {
					case ch <- CheckedSocket{c, from}:
					case <-ctx.Done():
					}
					return
				}
			}
		})
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case win := <-ch:
		cancel()
		<-done
		if client {
			for range 3 {
				win.Conn.WriteToUDPAddrPort(tag(3), win.Peer)
			}
		}
		s.entries = slices.DeleteFunc(s.entries, func(v mappedSocket) bool { return v.conn == win.Conn })
		return win, nil
	case <-done:
		return CheckedSocket{}, net.ErrClosed
	case <-ctx.Done():
		<-done
		return CheckedSocket{}, ctx.Err()
	}
}
