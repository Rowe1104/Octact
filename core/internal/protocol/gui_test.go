package protocol

import "testing"

func TestForegroundCheckParameters(t *testing.T) {
	const ref = `"foreground_check":"0123456789abcdef0123456789abcdef"`
	const pair = `"window":"42","pid":810`
	for _, in := range []string{pair + "," + ref, pair + "," + ref + `,"timeout_ms":6000,"host":"lab"`} {
		if _, ok := ParseGUIWait([]byte("{" + in + "}")); !ok {
			t.Error(in)
		}
	}
	for _, in := range []string{
		ref, ref + `,"window":"42"`, ref + `,"window":"Paint","pid":810`,
		ref + `,"window":"042","pid":810`, ref + `,"window":"0","pid":810`,
		ref + `,"window":"42","pid":0`, pair + `,"foreground_check":true`,
		pair + `,"foreground_check":"0123456789abcdef0123456789abcdez"`,
		pair + `,"foreground_check":"xx"`, pair + "," + ref + `,"text":"ok"`,
		pair + "," + ref + `,"window_title":"x"`, pair + "," + ref + `,"enabled":"x"`,
		pair + "," + ref + `,"timeout_ms":0`, pair + "," + ref + "," + ref,
	} {
		if _, ok := ParseGUIWait([]byte("{" + in + "}")); ok {
			t.Error(in)
		}
	}
}

func TestGUIParameters(t *testing.T) {
	for _, test := range []struct {
		fields string
		valid  bool
	}{
		{`"action":"click","x":0,"y":1,"modifiers":["ctrl","Shift"]`, true},
		{`"action":"scroll","x":0.1,"y":0.5,"delta":-120`, true},
		{`"action":"drag","path":[0,0,0.5,0.5,1,1]`, true},
		{`"action":"set_value","ref":"r","text":""`, true},
		{`"action":"type_text","ref":"r","text":"中文🧭 +"`, true},
		{`"action":"type_text","text":"中文🧭 +"`, true},
		{`"action":"type_text","ref":"","text":"abc"`, false},
		{`"action":"set_value","text":"abc"`, false},
		{`"action":"activate","pid":5`, true},
		{`"action":"activate"`, false},
		{`"action":"activate","pid":5,"ref":"a"`, false},
		{`"action":"activate","pid":5,"x":0,"y":0`, false},
		{`"action":"click"`, false},
		{`"action":"click","x":0,"y":1,"ref":"r"`, false},
		{`"action":"click","x":0,"y":1,"modifiers":["ctrl","control"]`, false},
		{`"action":"click","ref":"r","modifiers":["shift"]`, false},
		{`"action":"click","x":0,"y":1.01`, false},
		{`"action":"click","x":null,"y":0`, false},
		{`"action":"drag","path":[0,0,1]`, false},
		{`"action":"drag","path":[0,0,1,null]`, false},
		{`"action":"drag","path":[0,0,-1,0]`, false},
		{`"action":"drag","path":[0,0,1,0],"x":0,"y":0`, false},
		{`"action":"type_text","text":""`, false},
		{`"action":"set_value","ref":"r"`, false},
		{`"action":"hotkey","keys":["ctrl","shift","ctrl","x"]`, false},
		{`"action":"hotkey","keys":["shift"]`, false},
		{`"action":"press_key","keys":["ctrl+e"]`, false},
		{`"action":"right_click","ref":"r"`, false},
		{`"action":"scroll","delta":0,"x":0,"y":0`, false},
	} {
		if _, ok := ParseGUIAction([]byte(`{"window":"42",` + test.fields + "}")); ok != test.valid {
			t.Error(test.fields)
		}
	}
	for _, keys := range []string{`["ctrl","e"]`, `["ctrl+e"]`, `["CmdOrCtrl","e"]`} {
		a, ok := ParseGUIAction([]byte(`{"window":"42","action":"hotkey","keys":` + keys + "}"))
		if !ok || len(a.Keys) != 2 || a.Modifiers[0] != "Ctrl" || a.Keys[1] != "e" {
			t.Fatal(a)
		}
	}
	for _, args := range []string{`{}`, `{"window":"x","text":"a","enabled":"b"}`, `{"text":"a"}`, `{"window_title":"x","pid":0}`, `{"window_title":"x","timeout_ms":30001}`, `{"window_title":"x","timeout_ms":0}`} {
		if _, ok := ParseGUIWait([]byte(args)); ok {
			t.Error(args)
		}
	}
}
