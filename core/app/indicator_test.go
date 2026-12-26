package app

import (
	"encoding/json"
	"testing"
)

func TestNativeReceiptRejectsStaleMissingAndDuplicate(t *testing.T) {
	var v visibleReceipt
	if _, ok := v.accept("visible:8"); ok {
		t.Fatal("unsolicited visible")
	}
	if v.begin("8") || !v.begin(json.Number("8")) || v.begin(json.Number("9")) {
		t.Fatal("unbound or overlapping notice")
	}
	if gen, ok := v.accept("visible:8"); !ok || gen != "8" {
		t.Fatal("exact acknowledgement lost")
	}
	for _, bad := range []string{"visible", "visible:8", "visible:09", "visible:10", "", "ready"} {
		if !v.begin(json.Number("9")) {
			t.Fatal("start")
		}
		if _, ok := v.accept(bad); ok {
			t.Fatal("accepted", bad)
		}
		if _, ok := v.accept("visible:9"); ok {
			t.Fatal("late receipt resurrected notice")
		}
	}
}
