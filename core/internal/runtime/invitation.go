package runtime

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	p "octact/core/internal/protocol"
	"octact/core/internal/transport"
)

const invitationPrefix = "octact://pair?"
const signatureContext = "Octact desktop invitation v2\x00"

type ticket struct {
	mode, uri, pin string
	seed           [32]byte
	until          time.Time
}

// The signed envelope is only on the authenticated local reveal channel.
// Keep the existing single-use token and the TLS pair protocol unchanged.
func (t ticket) seal(uri string, key ed25519.PrivateKey) string {
	q, _ := url.ParseQuery(strings.TrimPrefix(uri, invitationPrefix))
	enc := base64.RawURLEncoding
	q.Set("v", "2")
	q.Set("mode", t.mode)
	q.Set("exp", strconv.FormatInt(t.until.Unix(), 10))
	q.Set("pub", enc.EncodeToString(key.Public().(ed25519.PublicKey)))
	if t.mode == "cross" {
		q.Set("seed", enc.EncodeToString(t.seed[:]))
	}
	q.Set("sig", enc.EncodeToString(ed25519.Sign(key, []byte(signatureContext+q.Encode()))))
	return invitationPrefix + q.Encode()
}

func readTicket(uri string, now time.Time) (ticket, error) {
	var t ticket
	raw, ok := strings.CutPrefix(uri, invitationPrefix)
	if !ok || len(uri) > 2048 {
		return t, auth
	}
	q, e := url.ParseQuery(raw)
	if e != nil {
		return t, auth
	}
	if q.Get("v") == "1" {
		pin, e := transport.InvitePin(uri)
		return ticket{mode: "manual", uri: uri, pin: pin}, e
	}
	if q.Get("v") != "2" || q.Encode() != raw || q.Get("scopes") != "readonly" {
		return t, auth
	}
	for k, values := range q {
		if k != "ep" && len(values) != 1 {
			return t, auth
		}
	}
	enc := base64.RawURLEncoding.Strict()
	pub, e := enc.DecodeString(q.Get("pub"))
	if e != nil || len(pub) != ed25519.PublicKeySize {
		return t, auth
	}
	sig, e := enc.DecodeString(q.Get("sig"))
	q.Del("sig")
	if e != nil || !ed25519.Verify(pub, []byte(signatureContext+q.Encode()), sig) {
		return t, auth
	}
	der, e := x509.MarshalPKIXPublicKey(ed25519.PublicKey(pub))
	digest := sha256.Sum256(der)
	if e != nil || enc.EncodeToString(digest[:]) != q.Get("fp") {
		return t, auth
	}
	secs, e := strconv.ParseInt(q.Get("exp"), 10, 64)
	t.until = time.Unix(secs, 0)
	if e != nil || !now.Before(t.until) || t.until.After(now.Add(5*time.Minute+30*time.Second)) {
		return t, p.Code("ERR_PAIR_EXPIRED")
	}
	t.mode = q.Get("mode")
	switch t.mode {
	case "cross":
		b, e := enc.DecodeString(q.Get("seed"))
		if e != nil || len(b) != 32 || !slices.Equal(q["ep"], []string{transport.OverlayAddress}) {
			return t, auth
		}
		copy(t.seed[:], b)
		q.Del("seed")
	case "lan":
		for _, ep := range q["ep"] {
			a, e := netip.ParseAddrPort(ep)
			if e != nil || !a.Addr().IsPrivate() || a.Port() < 1024 {
				return t, auth
			}
		}
	default:
		return t, auth
	}
	for _, k := range []string{"exp", "pub", "mode"} {
		q.Del(k)
	}
	q.Set("v", "1")
	t.uri = invitationPrefix + q.Encode()
	t.pin, e = transport.InvitePin(t.uri)
	return t, e
}
