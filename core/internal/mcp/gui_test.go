package mcp

import (
	"encoding/json"
	"testing"

	p "octact/core/internal/protocol"
)

func TestGUIInputs(t *testing.T) {
	result, e := catalog()
	if e != nil {
		t.Fatal(e)
	}
	defs, e := p.Definitions()
	if e != nil {
		t.Fatal(e)
	}
	names := map[string]bool{"ui_windows": false, "ui_snapshot": false, "ui_ocr": false, "ui_capture": false, "ui_act": false}
	for _, item := range result["tools"].([]object) {
		name := item["name"].(string)
		if _, ok := names[name]; !ok {
			continue
		}
		names[name] = true
		if name == "ui_capture" || name == "ui_act" {
			got, _ := json.Marshal(item["inputSchema"])
			want, _ := json.Marshal(defs[name+"Input"])
			if string(got) != string(want) {
				t.Fatal("input schema drift", name)
			}
		}
	}
	for name, ok := range names {
		if !ok {
			t.Fatal(name)
		}
	}
	capture, _ := lookup("ui_capture")
	args := object{"payload": object{"window": "w"}}
	one, e := capture.parse(args)
	if e != nil {
		t.Fatal(e)
	}
	two, e := capture.parse(args)
	if e != nil || one.Payload["stream"] == two.Payload["stream"] {
		t.Fatal("stream not fresh")
	}
	for _, args := range []object{{"payload": object{"window": "w", "stream": "bad"}}, {"payload": object{"window": "w"}, "stream": "bad"}, {"payload": object{"window": "w"}, "request_id": uuid}} {
		if _, e := capture.parse(args); e == nil {
			t.Fatal("accepted forbidden parameter")
		}
	}
	a, _ := lookup("ui_act")
	wait := object{"condition": "gone", "query": "x"}
	if r, e := a.parse(object{"op": "wait", "payload": wait}); e != nil || r.Method != "gui.wait" || r.RequestID != "" {
		t.Fatal(r, e)
	}
	if r, e := a.parse(object{"op": "act", "payload": object{"window": "w", "action": "click", "ref": "e"}}); e != nil || r.Method != "gui.act" || !p.ValidUUIDv7(r.RequestID) {
		t.Fatal(r, e)
	}
	for _, args := range []object{{"op": "act", "payload": wait}, {"op": "wait", "payload": wait, "request_id": uuid}, {"payload": wait}, {"op": "wait", "payload": object{"condition": "gone", "query": "x", "window": "w"}}} {
		if _, e := a.parse(args); e == nil {
			t.Fatal(args)
		}
	}
}
