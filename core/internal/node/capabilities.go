package node

import (
	"net/http"
	"time"

	"octact/core/internal/statusdiag"
	"octact/core/internal/transport"
)

const (
	featureHeader   = "X-Octact-Features"
	legacyFeatures  = "direct-1 blocks-1"
	transportHeader = "X-Octact-Transport"
	transferHeader  = "X-Octact-Transfer-Caps"
)

// Keep the v2 legacy value exact. A TCP-only peer can advertise blocks
// without inviting a UDP upgrade. Neither header grants dialing authority.
func advertiseCapabilities(h http.Header, policy transport.Policy) {
	if policy.Allows(direct) {
		h.Set(featureHeader, legacyFeatures)
	} else if policy.Allows(lan) {
		h.Set(transportHeader, "tcp-1")
		h.Set(transferHeader, "blocks-1")
	}
}

func exactHeader(h http.Header, name, value string) bool {
	v := h.Values(name)
	return len(v) == 1 && v[0] == value
}

type peerCapabilities struct {
	upgrade, blocks, sync bool
}

// Call only after verifying the status body against the pinned identity.
func statusCapabilities(h http.Header, policy transport.Policy) peerCapabilities {
	legacy := exactHeader(h, featureHeader, legacyFeatures)
	tcp := exactHeader(h, transportHeader, "tcp-1") && exactHeader(h, transferHeader, "blocks-1")
	return peerCapabilities{
		upgrade: legacy && policy.Allows(direct),
		blocks:  legacy || tcp,
		sync:    (legacy || tcp) && exactHeader(h, syncHeader, "1"),
	}
}

// Report one terminal result per attempted status path. Only closed-set
// labels, a path number and elapsed microseconds reach the diagnostic sink.
type pathOutcome uint8

const (
	pathFailed pathOutcome = iota
	pathVerified
	pathRejected
)

func observeStatus(t *statusdiag.Trace, p peerPath, start time.Time, outcome pathOutcome) {
	if t == nil {
		return
	}
	switch outcome {
	case pathVerified:
		t.Value("path_verified", int64(p))
	case pathRejected:
		t.Value("path_auth", int64(p))
	default:
		t.Value("path_failed", int64(p))
	}
	t.Value("path_elapsed_us", time.Since(start).Microseconds())
}
