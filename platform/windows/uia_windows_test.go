package main

import (
	"syscall"
	"testing"

	"octact/core/ports"
)

func TestAutomationPatternInterfaces(t *testing.T) {
	root := &automation{table: new([84]uintptr)}
	unknown := &automation{table: new([84]uintptr)}
	typed := &automation{table: new([84]uintptr)}
	untyped := syscall.NewCallback(func(_ *automation, _ uintptr, out **automation) uintptr {
		*out = unknown
		return 0
	})
	root.table[16], root.table[17] = untyped, untyped
	var requested patternSpec
	var cached bool
	for _, slot := range []int{14, 15} {
		root.table[slot] = syscall.NewCallback(func(_ *automation, id uintptr, iid *syscall.GUID, out **automation) uintptr {
			if cached != (slot == 15) || id != requested.id || iid == nil || *iid != requested.iid {
				return 0x80004002
			}
			*out = typed
			return 0
		})
	}
	var releases int
	typed.table[2] = syscall.NewCallback(func(_ *automation) uintptr { releases++; return 0 })
	for _, spec := range patterns {
		requested = spec
		for _, c := range []bool{true, false} {
			cached = c
			got, known := root.pattern(spec, c)
			if got != typed || !known {
				t.Fatalf("%s cached=%t: wrong interface", spec.name, c)
			}
			got.release()
			bad := spec
			bad.iid.Data1++
			if wrong, known := root.pattern(bad, c); wrong != nil || known {
				t.Fatal("accepted wrong IID")
			}
		}
	}
	if releases != 2*len(patterns) {
		t.Fatal(releases)
	}
}

func TestTypeTextRechecksOriginalReceiver(t *testing.T) {
	o := &automation{table: new([84]uintptr)}
	value := &automation{table: new([84]uintptr)}
	o.table[14] = syscall.NewCallback(func(_ *automation, id uintptr, iid *syscall.GUID, out **automation) uintptr {
		want := syscall.GUID{Data1: 0xa94cd8b1, Data2: 0x0844, Data3: 0x4cd6, Data4: [8]byte{0x9d, 0x2d, 0x64, 0x05, 0x37, 0xab, 0x39, 0xe9}}
		if id != 10002 || iid == nil || *iid != want {
			return 0x80004002
		}
		*out = value
		return 0
	})
	var focused, readonly int32
	var released int
	value.table[2] = syscall.NewCallback(func(_ *automation) uintptr { released++; return 0 })
	value.table[5] = syscall.NewCallback(func(_ *automation, out *int32) uintptr { *out = readonly; return 0 })
	o.table[26] = syscall.NewCallback(func(_ *automation, out *int32) uintptr { *out = focused; return 0 })
	o.table[20] = syscall.NewCallback(func(_ *automation, out *int32) uintptr { *out = 720; return 0 })
	o.table[28] = syscall.NewCallback(func(_ *automation, out *int32) uintptr { *out = 1; return 0 })
	o.table[35] = syscall.NewCallback(func(_ *automation, out *int32) uintptr { *out = 0; return 0 })
	o.table[38] = o.table[35]
	for _, tc := range []struct {
		name   string
		want   ports.GUIError
		sends  int
		reason string
	}{
		{"same receiver", "", 1, ""},
		{"other field", staleGUI, 0, "focus_changed"},
		{"read only", staleGUI, 0, "not_writable"},
		{"focus read failed", staleGUI, 0, "input_check_failed"},
		{"cancelled", "ERR_CANCELLED", 0, "input_check_failed"},
		{"held key", "ERR_BUSY", 0, "input_check_failed"},
		{"rejected", failedInput, 1, "input_rejected"},
		{"partial", "ERR_OUTCOME_UNKNOWN", 1, "input_unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			focused, readonly, released = 1, 0, 0
			sent := 0
			gate := func() ports.GUIError {
				if tc.name == "other field" {
					focused = 0
				}
				if tc.name == "read only" {
					readonly = 1
				}
				if tc.name == "focus read failed" {
					focused = -1
				}
				return ""
			}
			ready := func() ports.GUIError {
				if tc.name == "held key" {
					return "ERR_BUSY"
				}
				if tc.name == "cancelled" {
					return "ERR_CANCELLED"
				}
				return ""
			}
			send := func(batch []winInput) int {
				sent++
				switch tc.name {
				case "rejected":
					return 0
				case "partial":
					return 2 // One complete UTF-16 pair, no key remains down.
				}
				return len(batch)
			}
			a := ports.Action{Action: "type_text", Ref: "A", Text: "中文🧭", Report: &ports.ActionReport{}}
			a.Target = &ports.Element{ID: a.Ref, Value: new(string), Actions: []string{"set_value"}}
			code := o.typeText(720, a, gate, ready, send)
			if code != tc.want || sent != tc.sends || released != 1 || a.Report.InputReason != tc.reason {
				t.Fatalf("code=%q reason=%q sent=%d released=%d", code, a.Report.InputReason, sent, released)
			}
		})
	}
}

func TestTypeTextCachedCapability(t *testing.T) {
	// Exercise the cached property path and final live pattern lookup without
	// creating a desktop or sending input to Windows.
	o := &automation{table: new([84]uintptr)}
	value := &automation{table: new([84]uintptr)}
	const unsupported = 0x80040204 // UIA_E_NOTSUPPORTED
	const failed = 0x80004005      // E_FAIL
	var cachedHR, liveHR, textHR, readonlyHR uintptr
	var absent, readonly bool
	var releases int
	for _, slot := range []int{14, 15} {
		o.table[slot] = syscall.NewCallback(func(_ *automation, id uintptr, _ *syscall.GUID, out **automation) uintptr {
			if id != valuePattern.id {
				return unsupported
			}
			hr := liveHR
			if slot == 15 {
				hr = cachedHR
			}
			if hr == 0 && !absent {
				*out = value
			}
			return hr
		})
	}
	value.table[2] = syscall.NewCallback(func(_ *automation) uintptr { releases++; return 0 })
	value.table[6] = syscall.NewCallback(func(_ *automation, _ **uint16) uintptr { return textHR })
	value.table[7] = syscall.NewCallback(func(_ *automation, out *int32) uintptr {
		if readonly {
			*out = 1
		}
		return readonlyHR
	})
	o.table[26] = syscall.NewCallback(func(_ *automation, out *int32) uintptr { *out = 1; return 0 })
	o.table[20] = syscall.NewCallback(func(_ *automation, out *int32) uintptr { *out = 720; return 0 })
	o.table[28] = o.table[26]
	o.table[35] = syscall.NewCallback(func(_ *automation, out *int32) uintptr { *out = 0; return 0 })
	o.table[38], value.table[5] = o.table[35], o.table[35]
	for _, tc := range []struct {
		name                           string
		cached, live, text, capability uintptr
		absent, readonly               bool
		reason                         string
		releases                       int
	}{
		{name: "no ValuePattern", absent: true, reason: "not_writable"},
		{name: "unsupported", cached: unsupported, reason: "not_writable"},
		{name: "pattern lookup failed", cached: failed, reason: "input_check_failed"},
		{name: "read only without value", text: failed, readonly: true, reason: "not_writable", releases: 1},
		{name: "read only", readonly: true, reason: "not_writable", releases: 1},
		{name: "value read failed", text: failed, reason: "input_check_failed", releases: 1},
		{name: "capability read failed", capability: failed, reason: "input_check_failed", releases: 1},
		{name: "live unsupported", live: unsupported, reason: "not_writable", releases: 1},
		{name: "live lookup failed", live: failed, reason: "input_check_failed", releases: 1},
		{name: "writable empty value", releases: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cachedHR, liveHR, textHR, readonlyHR = tc.cached, tc.live, tc.text, tc.capability
			absent, readonly, releases = tc.absent, tc.readonly, 0
			el := ports.Element{ID: "field", Enabled: true, Focused: true}
			if code := o.describePatterns(&el); code != "" {
				t.Fatal(code)
			}
			sent := 0
			a := ports.Action{Action: "type_text", Text: "示例 + 🧭", Ref: el.ID, Target: &el, Report: &ports.ActionReport{}}
			gate := func() ports.GUIError { return "" }
			code := o.typeText(720, a, gate, gate, func(batch []winInput) int { sent++; return len(batch) })
			wantCode, wantSent := staleGUI, 0
			if tc.reason == "" {
				wantCode, wantSent = "", 1
			}
			if code != wantCode || a.Report.InputReason != tc.reason || sent != wantSent || releases != tc.releases {
				t.Fatalf("code=%s reason=%s sent=%d releases=%d", code, a.Report.InputReason, sent, releases)
			}
		})
	}
}

func TestTypeTextImplicitReceiver(t *testing.T) {
	field := ports.Element{ID: "address", Role: "input", Enabled: true, Focused: true, Actions: []string{"set_value"}, Value: new(string)}
	window := ports.Element{ID: "w", Role: "window", Focused: true}
	document := ports.Element{ID: "d", Role: "document", Focused: true}
	for _, tc := range []struct {
		name          string
		first, second []ports.Element
		reason        string
	}{
		{"none", nil, nil, "focus_missing"},
		{"ancestor first", []ports.Element{window, document, field}, nil, "focus_ambiguous"},
		{"field first", []ports.Element{field, document, window}, nil, "focus_ambiguous"},
		{"incomplete", []ports.Element{field, {FocusUnknown: true}}, nil, "input_check_failed"},
		{"new focus", []ports.Element{field}, []ports.Element{document}, "focus_changed"},
		{"lost focus", []ports.Element{field}, nil, "focus_missing"},
		{"new ambiguity", []ports.Element{field}, []ports.Element{field, window}, "focus_ambiguous"},
		{"unique", []ports.Element{field}, []ports.Element{field}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := ports.Action{Action: "type_text", Report: &ports.ActionReport{}}
			sends := 0
			code := withTextReceiver(&a, func() ([]ports.Element, ports.GUIError) { return tc.first, "" }, func() ports.GUIError {
				if code := focusedReceiver(tc.second, &a); code != "" {
					return code
				}
				sends++
				return ""
			})
			if tc.reason == "" {
				if code != "" || a.Target == nil || a.Target.ID != field.ID || a.Ref != "" || sends != 1 {
					t.Fatal(code, a)
				}
			} else if code != staleGUI || a.Report.InputReason != tc.reason || sends != 0 {
				t.Fatal(code, a.Report)
			}
		})
	}
}

func TestTypeTextPinnedReceiver(t *testing.T) {
	for _, target := range []*ports.Element{nil, {ID: "old"}, {ID: "current"}} {
		a := ports.Action{Action: "type_text", Ref: "current", Target: target, Report: &ports.ActionReport{}}
		sends := 0
		code := withTextReceiver(&a, func() ([]ports.Element, ports.GUIError) { t.Fatal("fell back to focus search"); return nil, "" }, func() ports.GUIError { sends++; return "" })
		if target == nil || target.ID != a.Ref {
			if code != staleGUI || sends != 0 || a.Report.InputReason != "ref_stale" {
				t.Fatal(code, sends, a.Report)
			}
		} else if code != "" || sends != 1 {
			t.Fatal(code, sends)
		}
	}
}
