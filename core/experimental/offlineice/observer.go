//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"net/netip"
	"time"

	"github.com/pion/stun/v4"
)

// This test-only observer signs a mapping for comparison with a separate
// port reservation. It cannot authorize ICE traffic or identify a peer.
type observer struct {
	Enabled bool
	Front   addr
	Key     ed25519.PublicKey
}

// Comprehension-optional attribute for this isolated fixture. The private
// key lives only in the observer. No identity or credential in the request.
const receiptAttr stun.AttrType = 0xc001

func receipt(p approval, candidate addr, tx []byte) []byte {
	return fmt.Appendf(nil, "octact-lab-v2/%s/%s/%s/%t/%d/%s/%x", p.Round, p.Self, p.Peer, p.Offerer, p.Until, candidate, tx)
}

func (o observer) verify(p approval, candidate addr, proof string) bool {
	if !o.Enabled || len(o.Key) != ed25519.PublicKeySize || !fixtureIP(o.Front.Addr()) || o.Front.Port() == 0 ||
		candidate.Addr() != o.Front.Addr() || candidate.Port() == 0 || candidate == o.Front {
		return false
	}
	b, err := base64.RawStdEncoding.Strict().DecodeString(proof)
	return err == nil && len(b) == stun.TransactionIDSize+ed25519.SignatureSize &&
		base64.RawStdEncoding.EncodeToString(b) == proof &&
		ed25519.Verify(o.Key, receipt(p, candidate, b[:stun.TransactionIDSize]), b[stun.TransactionIDSize:])
}

func (o observer) parse(raw []byte, tx [stun.TransactionIDSize]byte, p approval) (addr, string, error) {
	m := &stun.Message{Raw: raw}
	var mapped stun.XORMappedAddress
	if !stun.IsMessage(raw) || m.Decode() != nil || m.Type != stun.BindingSuccess || m.TransactionID != tx ||
		mapped.GetFrom(m) != nil {
		return addr{}, "", errDenied
	}
	sig, err := m.Get(receiptAttr)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return addr{}, "", errDenied
	}
	// Byte equality enforces one full-length XOR address, one receipt and
	// a valid final fingerprint. Reject extra/truncated attributes and tails.
	canonical, err := stun.Build(stun.BindingSuccess, stun.NewTransactionIDSetter(tx), mapped,
		stun.RawAttribute{Type: receiptAttr, Value: sig}, stun.Fingerprint)
	ip, ok := netip.AddrFromSlice(mapped.IP)
	candidate := netip.AddrPortFrom(ip, uint16(mapped.Port))
	proof := base64.RawStdEncoding.EncodeToString(append(tx[:], sig...))
	if err != nil || !ok || !bytes.Equal(raw, canonical.Raw) || !o.verify(p, candidate, proof) {
		return addr{}, "", errDenied
	}
	return candidate, proof, nil
}

// One synchronous Binding, no background refresh or fallback. Release the
// reader and clear both deadlines before handing this socket to ICE.
func (s *socket) observe(ctx context.Context, o observer) (candidate addr, proof string, err error) {
	p := s.policy
	if !o.Enabled {
		return addr{}, "", errUnknownMapping
	}
	if len(o.Key) != ed25519.PublicKeySize || p.Local != (addr{}) || p.Remote != (addr{}) {
		return addr{}, "", errDenied
	}
	return s.binding(ctx, o.Front, o.parse)
}

type parseBinding func([]byte, [stun.TransactionIDSize]byte, approval) (addr, string, error)

func (s *socket) binding(ctx context.Context, front addr, parse parseBinding) (candidate addr, proof string, err error) {
	if !fixtureIP(s.bound.Addr()) || endpoint(s.LocalAddr()) != s.bound || s.bound.Port() == 0 ||
		front.Addr() != s.bound.Addr() || front.Port() == 0 || front == s.bound {
		return addr{}, "", errDenied
	}
	return s.probe(ctx, front, parse)
}

// The caller checks either the loopback fixture or the explicit service
// permission. Neither mode can derive a peer destination from the reply.
func (s *socket) probe(ctx context.Context, front addr, parse parseBinding) (candidate addr, proof string, err error) {
	p := s.policy
	if p.validWindow(time.Now()) != nil || s.boundOnce.Load() || s.closed.Load() || !s.observing.CompareAndSwap(false, true) {
		return addr{}, "", errDenied
	}
	if !s.reading.CompareAndSwap(false, true) {
		s.overlaps.Add(1)
		return addr{}, "", errDenied
	}
	defer s.reading.Store(false)
	deadline := time.Now().Add(500 * time.Millisecond)
	if until := time.Unix(p.Until, 0); until.Before(deadline) {
		deadline = until
	}
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if s.SetDeadline(deadline) != nil {
		return addr{}, "", errBlocked
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { s.SetDeadline(time.Now()); close(done) })
	defer func() {
		if !stop() {
			<-done
		}
		if s.SetDeadline(time.Time{}) != nil {
			err = errBlocked
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
	}()
	req, e := stun.Build(stun.BindingRequest, stun.TransactionID, stun.Fingerprint)
	if e != nil || ctx.Err() != nil || !time.Now().Before(deadline) {
		return addr{}, "", errBlocked
	}
	if n, e := s.PacketConn.WriteTo(req.Raw, udp(front)); e != nil || n != len(req.Raw) {
		return addr{}, "", errBlocked
	}
	s.probes.Store(1)
	for {
		n, from, e := s.PacketConn.ReadFrom(s.buf[:])
		if e != nil || !time.Now().Before(deadline) {
			return addr{}, "", errBlocked
		}
		if endpoint(from) != front {
			s.filtered.Add(1)
			continue
		}
		candidate, proof, err = parse(s.buf[:n], req.TransactionID, p)
		if err != nil || candidate == s.bound || p.validWindow(time.Now()) != nil {
			return addr{}, "", errDenied
		}
		return candidate, proof, nil
	}
}
