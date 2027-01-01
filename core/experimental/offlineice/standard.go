//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"net/netip"
	"time"

	"github.com/pion/stun/v4"

	"octact/core/internal/config"
)

// Separate entry point. The private fixture must already have approved both
// published ports and pinned both identities. STUN can only veto this pair.
type standardBinding struct {
	Enabled bool
	Front   addr
}

func prepareStandard(ctx context.Context, s *socket, service standardBinding, own tls.Certificate, peerDER []byte) (*round, error) {
	if !service.Enabled {
		return nil, errUnknownMapping
	}
	p := s.policy
	if err := p.valid(time.Now()); err != nil {
		return nil, err
	}
	if p.Local.Addr() != s.bound.Addr() || p.Local == s.bound || p.Remote == s.bound ||
		service.Front == p.Local || service.Front == p.Remote {
		return nil, errDenied
	}
	id, err := pinnedCards(p, own, peerDER)
	if err != nil {
		return nil, err
	}
	hint, _, err := s.binding(ctx, service.Front, parseStandard)
	if err != nil {
		return nil, err
	}
	if hint != p.Local {
		return nil, errDenied
	}
	r, err := gather(ctx, s, nil, "")
	if err != nil {
		return nil, err
	}
	r.standard = id
	return r, nil
}

// Accept a single complete XOR-MAPPED-ADDRESS, with or without a final
// FINGERPRINT. This intentionally narrow profile excludes the signed receipt.
func parseStandard(raw []byte, tx [stun.TransactionIDSize]byte, _ approval) (addr, string, error) {
	a, err := parseXOR(raw, tx)
	if err != nil || !fixtureIP(a.Addr()) {
		return addr{}, "", errDenied
	}
	return a, "", nil
}

func parseXOR(raw []byte, tx [stun.TransactionIDSize]byte) (addr, error) {
	m := &stun.Message{Raw: raw}
	var mapped stun.XORMappedAddress
	if !stun.IsMessage(raw) || m.Decode() != nil || m.Type != stun.BindingSuccess || m.TransactionID != tx ||
		mapped.GetFrom(m) != nil {
		return addr{}, errDenied
	}
	fields := []stun.Setter{stun.BindingSuccess, stun.NewTransactionIDSetter(tx), mapped}
	if m.Contains(stun.AttrFingerprint) {
		fields = append(fields, stun.Fingerprint)
	}
	canonical, err := stun.Build(fields...)
	ip, ok := netip.AddrFromSlice(mapped.IP)
	if err != nil || !ok || mapped.Port == 0 || !bytes.Equal(raw, canonical.Raw) {
		return addr{}, errDenied
	}
	return netip.AddrPortFrom(ip, uint16(mapped.Port)), nil
}

type cardIdentity struct {
	key  ed25519.PrivateKey
	peer ed25519.PublicKey
}

func pinnedLeaf(der []byte, pin string) (ed25519.PublicKey, error) {
	leaf, err := x509.ParseCertificate(der)
	if err != nil || !config.MatchesPeer(tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}}, pin) {
		return nil, errDenied
	}
	key, ok := leaf.PublicKey.(ed25519.PublicKey)
	if !ok {
		return nil, errDenied
	}
	return key, nil
}

func pinnedCards(p approval, own tls.Certificate, peerDER []byte) (*cardIdentity, error) {
	key, ok := own.PrivateKey.(ed25519.PrivateKey)
	if !ok || len(key) != ed25519.PrivateKeySize || len(own.Certificate) != 1 {
		return nil, errDenied
	}
	local, err := pinnedLeaf(own.Certificate[0], p.Self)
	if err != nil || !local.Equal(key.Public()) {
		return nil, errDenied
	}
	peer, err := pinnedLeaf(peerDER, p.Peer)
	if err != nil || local.Equal(peer) {
		return nil, errDenied
	}
	return &cardIdentity{key, peer}, nil
}

// Fixed signature prefix leaves the exact canonical payload intact. The
// answer also commits to the complete signed offer, including its signature.
func signatureInput(raw []byte) []byte {
	return append([]byte("octact-lab/standard-binding/card-v1\x00"), raw...)
}

func (id *cardIdentity) sign(raw []byte) []byte {
	return append(ed25519.Sign(id.key, signatureInput(raw)), raw...)
}

func (id *cardIdentity) accept(p approval, raw, offer []byte, now time.Time) (card, error) {
	if err := p.valid(now); err != nil {
		return card{}, err
	}
	return id.verifyCard(p, raw, offer, now)
}

func (id *cardIdentity) verifyCard(p approval, raw, offer []byte, now time.Time) (card, error) {
	if len(raw) == 0 {
		return card{}, errMissingCard
	}
	if len(raw) <= ed25519.SignatureSize || len(raw) > 1024+ed25519.SignatureSize {
		return card{}, errDenied
	}
	body := raw[ed25519.SignatureSize:]
	if !ed25519.Verify(id.peer, signatureInput(body), raw[:ed25519.SignatureSize]) {
		return card{}, errDenied
	}
	if p.validWindow(now) != nil {
		return card{}, errDenied
	}
	return p.matchCard(body, offer, nil)
}
