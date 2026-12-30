package node

import (
	"testing"
	"time"
)

func TestUpdateAdmission(t *testing.T) {
	e := new(Engine)
	reserve := func() bool { idle, _ := e.ReserveUpdate(nil); return idle }
	if !e.admitRequest() || reserve() {
		t.Fatal("interrupting active request")
	}
	e.finishRequest()
	e.blocks.slots = make(chan struct{}, 1)
	e.blocks.slots <- struct{}{}
	if reserve() {
		t.Fatal("active block transfer")
	}
	<-e.blocks.slots
	if !reserve() || e.admitRequest() || reserve() {
		t.Fatal("admission not closed atomically")
	}
	e.ResumeAfterUpdateFailure()
	if !e.admitRequest() {
		t.Fatal("failed launch left the node blocked")
	}
	e.finishRequest()
}

func TestUpdateConsentIsBoundToPeerGeneration(t *testing.T) {
	e := new(Engine)
	now := time.Now().UTC()
	peer := &InboundPeer{PeerID: "test", ConnectedAt: now, ActiveConns: 1}
	e.inbound.peers = map[string]*InboundPeer{"test": peer}
	approved := map[string]bool{"test@" + now.Format(time.RFC3339Nano): true}
	if ok, changed := e.ReserveUpdate(nil); ok || !changed {
		t.Fatal("no consent")
	}
	if ok, changed := e.ReserveUpdate(approved); !ok || changed {
		t.Fatal("confirmation rejected")
	}
	e.ResumeAfterUpdateFailure()
	peer.ConnectedAt = now.Add(time.Second)
	if ok, changed := e.ReserveUpdate(approved); ok || !changed {
		t.Fatal("silently accepted new session")
	}
}
