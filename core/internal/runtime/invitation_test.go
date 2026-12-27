package runtime

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
	"time"

	"octact/core/internal/latch"
	"octact/core/internal/transport"
)

func TestStoppedShareHasNoListenAddress(t *testing.T) {
	d := &daemon{stop: new(latch.Latch)}
	ctx, cancel := context.WithCancel(t.Context())
	d.view.Store(&snapshot{sharing: &share{mode: "cross"}, ctx: ctx})
	cancel()
	status := d.inspect()
	if status["enabled"] != false || status["listen"] != nil {
		t.Fatal("withdrawn listener must be disabled and nullable")
	}
}

func TestDesktopTicket(t *testing.T) {
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	der, _ := x509.MarshalPKIXPublicKey(pub)
	fp := sha256.Sum256(der)
	enc := base64.RawURLEncoding.EncodeToString
	var token [32]byte
	rand.Read(token[:])
	now := time.Unix(1800000000, 0)
	for _, mode := range []string{"cross", "lan"} {
		offer := ticket{mode: mode, until: now.Add(5 * time.Minute)}
		endpoints := []string{"192.168.1.20:50344", "[fd01::3]:50567"}
		if mode == "cross" {
			endpoints = []string{transport.OverlayAddress}
			rand.Read(offer.seed[:])
		}
		q := url.Values{"fp": {enc(fp[:])}, "tok": {enc(token[:])}, "ep": endpoints, "v": {"1"}, "scopes": {"readonly"}}
		uri := invitationPrefix + q.Encode()
		signed := offer.seal(uri, key)
		got, e := readTicket(signed, now)
		if e != nil || got.pin != q.Get("fp") || got.seed != offer.seed || got.uri != uri || got.mode != mode {
			t.Fatalf("%s round trip %v", mode, e)
		}
		if _, e := readTicket(signed, offer.until); e == nil {
			t.Fatal("expired")
		}
		for _, change := range []string{"&cmd=evil", "&node=tcp://untrusted.invalid", "&mode=lan", "&ep=127.0.0.1:8080", "&sig=fake"} {
			if _, e := readTicket(signed+change, now); e == nil {
				t.Fatal("additional field accepted")
			}
		}
		for _, field := range []string{"exp", "pub", "mode", "tok", "ep", "sig"} {
			if _, e := readTicket(strings.Replace(signed, field+"=", field+"=x", 1), now); e == nil {
				t.Fatal("modified", field)
			}
		}
		q["ep"] = []string{"127.0.0.1:22"}
		if _, e := readTicket(offer.seal(invitationPrefix+q.Encode(), key), now); e == nil {
			t.Fatal("signed host-service destination")
		}
		q["ep"] = endpoints
		q.Set("fp", enc(token[:]))
		if _, e := readTicket(offer.seal(invitationPrefix+q.Encode(), key), now); e == nil {
			t.Fatal("wrong signing key")
		}
		if _, e := readTicket(signed+"\uFFFD中文#&", now); e == nil {
			t.Fatal("invalid suffix")
		}
	}
}

func TestSingleSetupAndCancellation(t *testing.T) {
	d := new(daemon)
	ctx, p, e := d.beginNetwork(context.Background(), "joining")
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = d.beginNetwork(ctx, "joining"); e != syncBusy {
		t.Fatal("concurrent setup")
	}
	d.endNetwork(p)
	if ctx.Err() == nil || d.connecting.Load() != nil {
		t.Fatal("did not release setup")
	}
	if _, e = d.DialOverlay(ctx, "test", "pin", transport.OverlayAddress); e == nil {
		t.Fatal("missing overlay")
	}
}
