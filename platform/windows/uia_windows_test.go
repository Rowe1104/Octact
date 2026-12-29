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
			got := root.pattern(spec, c)
			if got != typed {
				t.Fatalf("%s cached=%t: wrong interface", spec.name, c)
			}
			got.release()
			bad := spec
			bad.iid.Data1++
			if root.pattern(bad, c) != nil {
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
	o.table[28] = syscall.NewCallback(func(_ *automation, out *int32) uintptr { *out = 1; return 0 })
	o.table[35] = syscall.NewCallback(func(_ *automation, out *int32) uintptr { *out = 0; return 0 })
	o.table[38] = o.table[35]
	for _, tc := range []struct {
		name  string
		want  ports.GUIError
		sends int
	}{
		{"same receiver", "", 1},
		{"other field", staleGUI, 0},
		{"read only", staleGUI, 0},
		{"cancelled", "ERR_CANCELLED", 0},
		{"held key", "ERR_BUSY", 0},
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
				return len(batch)
			}
			a := ports.Action{Action: "type_text", Ref: "A", Text: "中文🧭", Report: &ports.ActionReport{}}
			a.Target = &ports.Element{ID: a.Ref, Value: new(string), Actions: []string{"set_value"}}
			code := o.typeText(a, gate, ready, send)
			if code != tc.want || sent != tc.sends || released != 1 {
				t.Fatalf("code=%q sent=%d released=%d", code, sent, released)
			}
		})
	}
}
