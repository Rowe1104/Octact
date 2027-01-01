package node

import (
	"errors"
	"net/http"
	"testing"

	"octact/core/internal/transport"
)

func TestStatusCapabilities(t *testing.T) {
	for _, sender := range []transport.Policy{transport.Legacy, transport.NativeTCP} {
		h := make(http.Header)
		advertiseCapabilities(h, sender)
		h.Set(syncHeader, "1")
		if (h.Get(featureHeader) == "direct-1 blocks-1") != (sender == transport.Legacy) {
			t.Fatal("changed legacy offer")
		}
		for _, receiver := range []transport.Policy{transport.Legacy, transport.NativeTCP} {
			got := statusCapabilities(h, receiver)
			if !got.blocks || !got.sync || got.upgrade != (sender == transport.Legacy && receiver == transport.Legacy) {
				t.Fatal(sender, receiver, got)
			}
		}
	}
	for _, h := range []http.Header{
		{}, {featureHeader: {"direct-1 blocks-1 extra"}}, {featureHeader: {legacyFeatures, legacyFeatures}},
		{transportHeader: {"future"}, transferHeader: {"blocks-1"}}, {syncHeader: {"1"}},
	} {
		if statusCapabilities(h, transport.Legacy) != (peerCapabilities{}) {
			t.Fatal("accepted incomplete or ambiguous capability")
		}
	}
}

func TestStatusIdentityBeforeCapabilities(t *testing.T) {
	e, h, other := adaptivePair(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		advertiseCapabilities(w.Header(), transport.Legacy)
		w.Header().Set(syncHeader, "1")
		w.Write([]byte(`{"node_id":"other"}`))
	}))
	if _, _, err := e.remoteStatus(t.Context(), h); !errors.Is(err, errAuth) || other.Load() != 0 {
		t.Fatal("status identity failure retried", err)
	}
	pc := e.getPeerClient(h)
	if pc.blocks.Load() || pc.delta.Load() {
		t.Fatal("unverified capabilities cached")
	}
}
