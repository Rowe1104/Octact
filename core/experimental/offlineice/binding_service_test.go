//go:build octact_native && octact_ice_lab

package offlineice

import (
	"encoding/binary"
	"hash/crc32"
	"net"
	"net/netip"
	"testing"
)

// Independent minimal STUN implementation, using only the standard library.
// Validate the exact Binding request profile. Reply with just XOR-MAPPED-ADDRESS
// derived from the actual datagram source. No signing key or peer information.
func bindingReply(req []byte, src addr) []byte {
	be := binary.BigEndian
	if len(req) != 28 || be.Uint32(req) != 0x00010008 || be.Uint32(req[4:]) != 0x2112a442 ||
		be.Uint32(req[20:]) != 0x80280004 || be.Uint32(req[24:]) != crc32.ChecksumIEEE(req[:20])^0x5354554e {
		return nil
	}
	ip := src.Addr().AsSlice()
	raw := make([]byte, 28+len(ip))
	be.PutUint16(raw, 0x0101)
	be.PutUint16(raw[2:], uint16(len(raw)-20))
	copy(raw[4:20], req[4:20])
	be.PutUint16(raw[20:], 0x0020)
	be.PutUint16(raw[22:], uint16(4+len(ip)))
	raw[25] = 1
	if src.Addr().Is6() {
		raw[25] = 2
	}
	be.PutUint16(raw[26:], src.Port()^0x2112)
	for i, b := range ip {
		raw[28+i] = b ^ req[4+i]
	}
	return raw
}

func labSocket(t *testing.T, ip netip.Addr) *net.UDPConn {
	t.Helper()
	if !fixtureIP(ip) {
		t.Fatal("loopback only")
	}
	c, err := net.ListenUDP(family(ip), udp(netip.AddrPortFrom(ip, 0)))
	if err != nil {
		t.Fatal("fixture bind")
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func validPair(t *testing.T, ip netip.Addr, pair [2]addr) {
	t.Helper()
	if !fixtureIP(ip) || pair[0] == pair[1] {
		t.Fatal("invalid pair")
	}
	for _, a := range pair {
		if a.Addr() != ip || a.Port() == 0 {
			t.Fatal("invalid source")
		}
	}
}

func serveBinding(t *testing.T, m medium, ip netip.Addr, mode string) {
	c := labSocket(t, ip)
	server := endpoint(c.LocalAddr())
	m.put("server", server)
	// Fixture ACL only. No unsolicited replies to other local processes.
	var allowed [2]addr
	m.get("sources", &allowed)
	validPair(t, ip, allowed)
	if c.SetDeadline(m.deadline) != nil {
		t.Fatal("service deadline")
	}
	var seen [2]bool
	for range probeCount(mode) {
		var buf [29]byte
		n, src, err := c.ReadFromUDPAddrPort(buf[:])
		if err != nil {
			t.Fatal("missing binding")
		}
		i := 0
		if src != allowed[0] {
			i = 1
		}
		reply := bindingReply(buf[:n], src)
		if src != allowed[i] || seen[i] {
			t.Fatal("source")
		}
		if reply == nil {
			t.Fatal("unexpected binding request")
		}
		seen[i] = true
		if mode == "wrongtx" {
			reply[8] ^= 1
		}
		if mode != "timeout" {
			if _, err = c.WriteToUDPAddrPort(reply, src); err != nil {
				t.Fatal("binding response")
			}
		}
	}
	m.wait("stop-server")
	c.Close()
	checkReleased(t, server)
}
