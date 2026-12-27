package transport

import (
	"context"
	"net"
	"net/netip"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

type fakeLAN struct{}

func (fakeLAN) LANPhysical(i int, _ string) bool    { return i == 8 }
func (fakeLAN) LANDirect(i int, ip netip.Addr) bool { return i == 8 && ip.String() == "192.168.2.9" }

type localOnly int

func (index localOnly) LANPhysical(i int, _ string) bool { return i == int(index) }
func (localOnly) LANDirect(_ int, _ netip.Addr) bool     { return false }

func TestLocalLANNoResolver(t *testing.T) {
	index, _ := strconv.Atoi(os.Getenv("OCTACT_TEST_LAN_INDEX"))
	if index <= 0 {
		t.Skip("set OCTACT_TEST_LAN_INDEX to an approved test interface")
	}
	old := net.DefaultResolver
	var calls atomic.Int32
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) { calls.Add(1); return nil, net.ErrClosed }}
	defer func() { net.DefaultResolver = old }()
	// Exercise source selection without sending any packets, including
	// when there are no available private addresses on a build host.
	tested := false
	links := lanPrefixes(localOnly(index))
	for _, l := range links {
		ip := l.Addr()
		if _, ok := lanSource(localOnly(index), ip); !ok {
			continue
		}
		listener, e := net.ListenTCP("tcp", net.TCPAddrFromAddrPort(netip.AddrPortFrom(ip, 0)))
		if e != nil {
			continue
		}
		defer listener.Close()
		if e = listener.SetDeadline(time.Now().Add(2 * time.Second)); e != nil {
			t.Fatal(e)
		}
		dial := net.Dialer{LocalAddr: &net.TCPAddr{IP: ip.AsSlice()}, Timeout: time.Second}
		c, e := dial.DialContext(t.Context(), "tcp", listener.Addr().String())
		if e != nil {
			t.Fatal("self dial")
		}
		defer c.Close()
		server, e := (&lanListener{listener, localOnly(index)}).Accept()
		if e != nil {
			t.Fatal("self accept")
		}
		server.Close()
		tested = true
		t.Log("local private TCP connection, no packet sent to external targets")
		break
	}
	if !tested {
		t.Fatal("no testable on-link source")
	}
	if calls.Load() != 0 {
		t.Fatal("unexpected DNS request")
	}
	t.Log("Go resolver calls", calls.Load())
}

func TestPhysicalLAN(t *testing.T) {
	host := fakeLAN{}
	iface := net.Interface{Flags: net.FlagBroadcast | net.FlagUp, HardwareAddr: make([]byte, 6)}
	for i := 1; i <= 8; i++ {
		iface.Index = i
		iface.Name = "Ethernet"
		if physical(host, iface) != (i == 8) {
			t.Fatal("virtual interface admitted or physical skipped")
		}
	}
	for _, name := range []string{"EasyTier", "VPN", "vEthernet", "VMware", "utun0", "wireguard", "Tailscale"} {
		iface.Name = name
		if physical(host, iface) {
			t.Fatal(name)
		}
	}
	links := []lanLink{{netip.MustParsePrefix("192.168.2.8/24"), 8}, {netip.MustParsePrefix("10.0.0.3/24"), 9}}
	local := links[0].Addr()
	if !validPath(host, links, local, netip.MustParseAddr("192.168.2.9")) {
		t.Fatal("direct rejected")
	}
	for _, ip := range []string{"192.168.2.22", "10.0.0.7", "192.168.3.1", "127.0.0.1"} {
		if validPath(host, links, local, netip.MustParseAddr(ip)) {
			t.Fatal("wrong subnet or route", ip)
		}
	}
}

func TestOnLinkCandidates(t *testing.T) {
	prefixes := []netip.Prefix{netip.MustParsePrefix("192.168.2.32/24"), netip.MustParsePrefix("10.0.7.11/24"), netip.MustParsePrefix("fd11::5/64")}
	for _, s := range []string{"192.168.2.5", "10.0.7.55", "fd11::1"} {
		if !onLink(netip.MustParseAddr(s), prefixes) {
			t.Error(s)
		}
	}
	for _, s := range []string{"192.168.2.0", "192.168.2.255", "192.168.4.6", "fd12::1", "127.0.0.1", "10.0.3.1", "169.254.169.254", "8.8.8.8"} {
		if onLink(netip.MustParseAddr(s), prefixes) {
			t.Error(s)
		}
	}
}
