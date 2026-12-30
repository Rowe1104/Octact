package node

import "testing"

func TestUpdateAdmission(t *testing.T) {
	e := new(Engine)
	if !e.admitRequest() || e.ReserveUpdate() {
		t.Fatal("interrupting active request")
	}
	e.finishRequest()
	e.blocks.slots = make(chan struct{}, 1)
	e.blocks.slots <- struct{}{}
	if e.ReserveUpdate() {
		t.Fatal("active block transfer")
	}
	<-e.blocks.slots
	if !e.ReserveUpdate() || e.admitRequest() || e.ReserveUpdate() {
		t.Fatal("admission not closed atomically")
	}
	e.ResumeAfterUpdateFailure()
	if !e.admitRequest() {
		t.Fatal("failed launch left the node blocked")
	}
	e.finishRequest()
}
