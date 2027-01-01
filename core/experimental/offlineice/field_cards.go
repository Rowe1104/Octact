//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hpke"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"octact/core/internal/config"
	"octact/core/ports"
)

const fieldScope = "octact/p3-field-1/peer-to-issuer-status"
const maxControl = 4096
const partSize = 640 // also fits terminals with a 1 KiB canonical input limit

var fieldKEM = hpke.DHKEM(ecdh.X25519())

// The channel only transports records and local decisions. Both front ends
// share all certificate, endpoint, transcript and lifetime checks.
type fieldChannel interface {
	show(string, string) error
	line(context.Context, string) (string, error)
	send(string, []byte) error
	read(context.Context, string) ([]byte, error)
}

func (c fieldIO) show(label, value string) error {
	_, err := fmt.Fprintln(c.out, label, value)
	return err
}

// stdout carries only the public identity, local observation and opaque cards.
// Keep the diagnostic stream separate, even when stdin is an interactive tty.
type fieldIO struct {
	in       *bufio.Reader
	out, log io.Writer
}

func (c fieldIO) line(ctx context.Context, want string) (string, error) {
	if _, err := fmt.Fprintln(c.log, "input="+want); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	b, err := c.in.ReadSlice('\n')
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", errMissingCard
	}
	line := strings.TrimSuffix(string(b[:len(b)-1]), "\r")
	if line == "" {
		return "", errMissingCard
	}
	return line, nil
}

// Accessed by the foreground exchange only. Tighten the console deadline
// when the issuer's shorter handoff window becomes known.
type fieldConsole struct {
	ctx context.Context
	sys ports.FieldPlatform
	in  *os.File
}

func (c *fieldConsole) Read(p []byte) (int, error) { return c.sys.ReadInput(c.ctx, c.in, p) }

type fieldOutput struct {
	console *fieldConsole
	file    *os.File
	limit   time.Duration
}

func (w fieldOutput) Write(p []byte) (int, error) {
	ctx, cancel := context.WithTimeout(w.console.ctx, w.limit)
	defer cancel()
	return w.console.sys.WriteOutput(ctx, w.file, p)
}

func (c fieldIO) send(kind string, b []byte) error {
	if len(b) == 0 || len(b) > maxControl {
		return errDenied
	}
	s := base64.StdEncoding.EncodeToString(b)
	for len(s) > partSize {
		if _, err := fmt.Fprintln(c.out, kind+"+", s[:partSize]); err != nil {
			return err
		}
		s = s[partSize:]
	}
	_, err := fmt.Fprintln(c.out, kind, s)
	return err
}

func (c fieldIO) read(ctx context.Context, kind string) ([]byte, error) {
	var data string
	for len(data) < base64.StdEncoding.EncodedLen(maxControl) {
		s, err := c.line(ctx, kind)
		if err != nil {
			return nil, err
		}
		k, text, ok := strings.Cut(s, " ")
		if !ok || len(text) == 0 || len(text) > partSize {
			return nil, errDenied
		}
		data += text
		if k == kind+"+" && len(text) == partSize {
			continue
		}
		raw, err := base64.StdEncoding.Strict().DecodeString(data)
		if k != kind || err != nil || len(raw) > maxControl || base64.StdEncoding.EncodeToString(raw) != data {
			return nil, errDenied
		}
		return raw, nil
	}
	return nil, errDenied
}

type fieldKeys struct {
	*cardIdentity
	private hpke.PrivateKey
	public  hpke.PublicKey
	round   string
}

type fieldHello struct {
	Issuer    bool
	Leaf, Box []byte
}

func fieldInput(kind string, raw []byte) []byte {
	return append([]byte(fieldScope+"\x00"+kind+"\x00"), raw...)
}

// A fresh, separately checked certificate signs the HPKE key and role. The two
// ordered identities fix the round before any endpoint can be proposed.
func (c *fieldRun) identify(ctx context.Context, p *approval, cert tls.Certificate) (*fieldKeys, error) {
	private, err := fieldKEM.GenerateKey()
	if err != nil {
		return nil, err
	}
	local, _ := json.Marshal(fieldHello{p.Offerer, cert.Certificate[0], private.PublicKey().Bytes()})
	signature := ed25519.Sign(cert.PrivateKey.(ed25519.PrivateKey), fieldInput("identity", local))
	if err = c.show("pin", p.Self); err != nil {
		return nil, err
	}
	if err = c.send("identity", append(signature, local...)); err != nil {
		return nil, err
	}
	s, err := c.line(ctx, "pin")
	if err != nil {
		return nil, err
	}
	pin, ok := strings.CutPrefix(s, "pin ")
	if !ok || !config.ValidFingerprint(pin) || pin == p.Self {
		return nil, errDenied
	}
	p.Peer = pin
	raw, err := c.read(ctx, "identity")
	if err != nil {
		return nil, err
	}
	const n = ed25519.SignatureSize
	var hello fieldHello
	if len(raw) <= n || !exact(raw[n:], &hello) || hello.Issuer == p.Offerer {
		return nil, errDenied
	}
	id, err := pinnedCards(*p, cert, hello.Leaf)
	if err != nil || !ed25519.Verify(id.peer, fieldInput("identity", raw[n:]), raw[:n]) {
		return nil, errDenied
	}
	public, err := fieldKEM.NewPublicKey(hello.Box)
	if err != nil {
		return nil, errDenied
	}
	a, b := digest(local), digest(raw[n:])
	if !p.Offerer {
		a, b = b, a
	}
	p.Round = digest(fieldInput("round", []byte(a+b)))
	return &fieldKeys{id, private, public, p.Round}, nil
}

// The inner signed ICE cards retain the standard lab schema. Also authenticate
// the P2 invitation and the complete preceding ciphertext, including its kind.
type fieldCard struct {
	Until            int64
	ICE              []byte
	Invite, Previous string
}

func (k *fieldKeys) seal(kind string, card fieldCard) ([]byte, error) {
	raw, _ := json.Marshal(card)
	sig := ed25519.Sign(k.key, fieldInput(kind, raw))
	return hpke.Seal(k.public, hpke.HKDFSHA256(), hpke.AES256GCM(),
		fieldInput(kind, []byte(k.round)), append(sig, raw...))
}

func (k *fieldKeys) open(kind string, sealed []byte) (fieldCard, error) {
	raw, err := hpke.Open(k.private, hpke.HKDFSHA256(), hpke.AES256GCM(),
		fieldInput(kind, []byte(k.round)), sealed)
	const n = ed25519.SignatureSize
	var card fieldCard
	if err != nil || len(raw) <= n || !ed25519.Verify(k.peer, fieldInput(kind, raw[n:]), raw[:n]) ||
		!exact(raw[n:], &card) {
		return fieldCard{}, errDenied
	}
	return card, nil
}

func exact(p []byte, v any) bool {
	if json.Unmarshal(p, v) != nil {
		return false
	}
	raw, err := json.Marshal(v)
	return err == nil && bytes.Equal(p, raw)
}
