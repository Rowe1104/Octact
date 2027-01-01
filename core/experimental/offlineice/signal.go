//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"regexp"
	"time"

	"octact/core/internal/config"
)

type addr = netip.AddrPort

var loop = netip.MustParseAddr("127.0.0.1")
var (
	errDenied         = errors.New("ERR_AUTH")
	errUnknownMapping = errors.New("ERR_NODE_UNREACHABLE mapping_required")
	errMissingCard    = errors.New("ERR_NODE_UNREACHABLE signaling_required")
	errBlocked        = errors.New("ERR_NODE_UNREACHABLE udp_unconfirmed")
	errCancelled      = errors.New("ERR_CANCELLED")
)

// Approval is supplied privately, independently of either card. The harness
// chooses a fresh round for every process pair, including same-port restarts.
type approval struct {
	Self, Peer, Round string
	Local, Remote     addr // empty at setup when gathering via the observer
	Offerer           bool
	Until             int64
}

func (p approval) valid(now time.Time) error {
	if !fixtureIP(p.Local.Addr()) || p.Remote.Addr() != p.Local.Addr() || p.Local.Port() == 0 || p.Remote.Port() == 0 || p.Local == p.Remote {
		return errUnknownMapping
	}
	return p.validWindow(now)
}

func fixtureIP(ip netip.Addr) bool { return ip == loop || ip == netip.IPv6Loopback() }

func (p approval) validWindow(now time.Time) error {
	if !config.ValidFingerprint(p.Self) || !config.ValidFingerprint(p.Peer) || p.Self == p.Peer ||
		!config.ValidFingerprint(p.Round) || p.Until <= now.Unix() || p.Until > now.Add(time.Minute).Unix() {
		return errDenied
	}
	return nil
}

// This fixed schema denotes one UDP candidate per side. No SDP extensions, names,
// related addresses, or alternative destinations are imported from a card.
type card struct {
	Kind, Round, From, To      string
	Candidate, Target          addr
	Until                      int64
	Ufrag, Password, OfferHash string
	Proof                      string `json:",omitempty"`
}

func encode(c card) []byte { b, _ := json.Marshal(c); return b }

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (p approval) outgoing(u, pwd string, offer []byte) card {
	c := card{"offer-1", p.Round, p.Self, p.Peer, p.Local, p.Remote, p.Until, u, pwd, "", ""}
	if !p.Offerer {
		c.Kind = "answer-1"
		c.OfferHash = digest(offer)
	}
	return c
}

var letters = regexp.MustCompile("^[a-zA-Z]+$")

func (p approval) accept(raw, offer []byte, now time.Time) (card, error) {
	return p.acceptFrom(raw, offer, now, nil)
}

func (p approval) acceptFrom(raw, offer []byte, now time.Time, source *observer) (card, error) {
	if err := p.valid(now); err != nil {
		return card{}, err
	}
	return p.matchCard(raw, offer, source)
}

// Both paths validate their own endpoint policy before comparing the complete card.
func (p approval) matchCard(raw, offer []byte, source *observer) (card, error) {
	if len(raw) == 0 {
		return card{}, errMissingCard
	}
	var c card
	if len(raw) > 1024 || json.Unmarshal(raw, &c) != nil || !bytes.Equal(raw, encode(c)) ||
		len(c.Ufrag) != 16 || len(c.Password) != 32 || !letters.MatchString(c.Ufrag) || !letters.MatchString(c.Password) ||
		p.Offerer != (len(offer) > 0) {
		return card{}, errDenied
	}
	other := approval{p.Peer, p.Self, p.Round, p.Remote, p.Local, !p.Offerer, p.Until}
	want := other.outgoing(c.Ufrag, c.Password, offer)
	if source != nil {
		if !source.verify(other, c.Candidate, c.Proof) {
			return card{}, errDenied
		}
		want.observed(c.Proof)
	}
	if c != want {
		return card{}, errDenied
	}
	return c, nil
}

// Keep both approved endpoints in the card. The receipt is an additional
// constraint specific to this fixture, never authority to change either port.
func (c *card) observed(proof string) {
	c.Proof = proof
	if c.Kind == "offer-1" {
		c.Kind = "offer-2"
	} else {
		c.Kind = "answer-2"
	}
}
