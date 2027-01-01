package transport

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"octact/core/ports"
)

var fakeRange = netip.MustParsePrefix("198.18.0.0/15")
var sharedRange = netip.MustParsePrefix("100.64.0.0/10")

// Only compiled-in public infrastructure is eligible for external resolution.
// In particular, hosts_add, workspace addresses and custom relay names never
// enter the DoH branch.
func trustedPublic(host string) bool {
	switch host {
	case "225284.xyz", "dreamlife.indevs.in", "stun.miwifi.com", "stun.cloudflare.com", "stun.chat.bilibili.com":
		return true
	}
	return false
}

func publicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !fakeRange.Contains(ip) && !sharedRange.Contains(ip) && (!ip.Is4() || ip.As4()[0] != 0)
}

// ResolvePublic has no system resolver fallback, no redirects and no proxy.
// Each answer is scoped to this attempt. No cache survives a network change.
func ResolvePublic(ctx context.Context, n ports.Network, host string, v6 bool) ([]netip.Addr, error) {
	if BuildPolicy != Legacy || n == nil || !trustedPublic(host) {
		return nil, net.ErrClosed
	}
	typ := dnsmessage.TypeA
	if v6 {
		typ = dnsmessage.TypeAAAA
	}
	q := dnsmessage.Question{Name: dnsmessage.MustNewName(host + "."), Class: dnsmessage.ClassINET, Type: typ}
	msg := dnsmessage.Message{Header: dnsmessage.Header{RecursionDesired: true}, Questions: []dnsmessage.Question{q}}
	body, err := msg.Pack()
	if err != nil {
		return nil, err
	}
	for _, server := range []struct{ name, addr string }{{"dns.alidns.com", "223.5.5.5:443"}, {"doh.pub", "119.29.29.29:443"}} {
		if ctx.Err() != nil {
			break
		}
		tr := &http.Transport{TLSClientConfig: &tls.Config{ServerName: server.name, MinVersion: tls.VersionTLS12}, DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16384, DialContext: func(c context.Context, _, _ string) (net.Conn, error) {
			return n.DialPhysical(c, netip.MustParseAddrPort(server.addr))
		}}
		trial, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
		req, _ := http.NewRequestWithContext(trial, "POST", "https://"+server.name+"/dns-query", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/dns-message")
		req.Header.Set("Accept", "application/dns-message")
		res, e := tr.RoundTrip(req)
		var result []netip.Addr
		if e == nil {
			data, readErr := io.ReadAll(io.LimitReader(res.Body, 65536))
			res.Body.Close()
			if readErr == nil && len(data) < 65536 && res.StatusCode == http.StatusOK {
				result = publicAnswers(data, q)
			}
		}
		cancel()
		tr.CloseIdleConnections()
		if len(result) > 0 {
			return result, nil
		}
	}
	return nil, net.ErrClosed
}

func publicAnswers(data []byte, q dnsmessage.Question) (out []netip.Addr) {
	var m dnsmessage.Message
	if m.Unpack(data) != nil || !m.Response || m.Truncated || m.RCode != 0 || m.ID != 0 || len(m.Questions) != 1 || m.Questions[0] != q {
		return
	}
	name := q.Name
	for range 8 {
		next := name
		for _, r := range m.Answers {
			if r.Header.Name != name || r.Header.Class != dnsmessage.ClassINET {
				continue
			}
			var ip netip.Addr
			switch v := r.Body.(type) {
			case *dnsmessage.CNAMEResource:
				next = v.CNAME
			case *dnsmessage.AResource:
				if q.Type == dnsmessage.TypeA {
					ip = netip.AddrFrom4(v.A)
				}
			case *dnsmessage.AAAAResource:
				if q.Type == dnsmessage.TypeAAAA {
					ip = netip.AddrFrom16(v.AAAA)
				}
			}
			if publicAddress(ip) && !ip.Is4In6() {
				out = append(out, ip)
			}
		}
		if len(out) > 0 || next == name {
			return
		}
		name = next
	}
	return
}

type tcpAttempt func(context.Context) (net.Conn, error)

// Race only bare relay TCP connections. Nothing from Octact or EasyTier is
// written to either socket until its ownership transfers to the caller.
func raceTCP(ctx context.Context, first, second tcpAttempt) (net.Conn, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		c   net.Conn
		err error
	}
	ch := make(chan result)
	run := func(fn tcpAttempt) {
		c, err := fn(ctx)
		select {
		case ch <- result{c, err}:
		case <-ctx.Done():
			if c != nil {
				c.Close()
			}
		}
	}
	go run(first)
	timer := time.NewTimer(180 * time.Millisecond)
	defer timer.Stop()
	var failures []error
	for len(failures) < 2 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			if second != nil {
				go run(second)
				second = nil
			}
		case r := <-ch:
			if ctx.Err() != nil {
				if r.c != nil {
					r.c.Close()
				}
				return nil, ctx.Err()
			}
			if r.err == nil {
				return r.c, nil
			}
			if r.c != nil {
				r.c.Close()
			}
			failures = append(failures, r.err)
			if second != nil {
				go run(second)
				second = nil
			}
		}
	}
	return nil, errors.Join(failures...)
}
