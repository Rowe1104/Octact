package main

import (
	"syscall"
	"testing"
	"unsafe"

	"octact/core/ports"
)

// Fake COM objects only. Use the production walker, RuntimeId hashing,
// pattern lookup and final input checks. No window or system input needed.
type cachedFixture struct {
	root, field, pane, other *automation
	failed                   *automation
	slot                     int
	secondFocus              bool
	filter                   int
	emptyArray               bool
	livePassword             bool
	liveForeign              bool
}

func newCachedFixture() *cachedFixture {
	object := func() *automation { return &automation{table: new([84]uintptr)} }
	f := &cachedFixture{root: object(), field: object(), pane: object(), other: object()}
	branch, subtree, empty, value := object(), object(), object(), object()
	const fail = 0x80004005
	release := syscall.NewCallback(func(*automation) uintptr { return 0 })
	zero := syscall.NewCallback(func(_ *automation, out *int32) uintptr { *out = 0; return 0 })
	nul := syscall.NewCallback(func(_ *automation, out **uint16) uintptr { *out = nil; return 0 })
	value.table[2], value.table[5], value.table[6], value.table[7] = release, zero, nul, zero
	// Give the real ref implementation a one-integer VT_I4 SAFEARRAY.
	ids := map[*automation]int32{f.root: 1, f.field: 2, f.pane: 3, f.other: 4}
	id := syscall.NewCallback(func(o *automation, out *uintptr) uintptr {
		arr, _, _ := oleAuto.NewProc("SafeArrayCreateVector").Call(3, 0, 1)
		if arr == 0 {
			return fail
		}
		var index int32
		n := ids[o]
		hr, _, _ := oleAuto.NewProc("SafeArrayPutElement").Call(arr, uintptr(unsafe.Pointer(&index)), uintptr(unsafe.Pointer(&n)))
		if hr != 0 {
			oleAuto.NewProc("SafeArrayDestroy").Call(arr)
			return fail
		}
		*out = arr
		return 0
	})
	pattern := syscall.NewCallback(func(o *automation, id uintptr, _ *syscall.GUID, out **automation) uintptr {
		if id == valuePattern.id && (o == f.field || o == f.other) {
			*out = value
		}
		return 0
	})
	property := func(slot int) uintptr {
		return syscall.NewCallback(func(o *automation, out *int32) uintptr {
			if f.failed == o && f.slot == slot {
				return fail
			}
			switch slot {
			case 20, 52:
				*out = 720
				if slot == 52 && f.filter == 52 && o == f.other || slot == 20 && f.liveForeign {
					*out = 721
				}
			case 67, 70:
				if f.filter == slot && o == f.other {
					*out = 1
				}
			case 35:
				if f.livePassword {
					*out = 1
				}
			case 26, 58:
				if o == f.field || o == f.other && f.secondFocus {
					*out = 1
				}
			case 28, 60:
				*out = 1
			}
			return 0
		})
	}
	children := syscall.NewCallback(func(o *automation, out **automation) uintptr {
		if f.failed == o && f.slot == 19 {
			return fail
		}
		switch o {
		case f.root:
			*out = branch
		case f.pane:
			*out = subtree
		default:
			if f.emptyArray {
				*out = empty
			} // otherwise S_OK with a null collection
		}
		return 0
	})
	rect := syscall.NewCallback(func(_ *automation, _ *winRect) uintptr { return 0 })
	for o := range ids {
		o.table[1], o.table[2], o.table[4] = release, release, id
		o.table[14], o.table[15], o.table[19] = pattern, pattern, children
		o.table[55], o.table[61], o.table[75] = nul, nul, rect
		o.table[53], o.table[59] = zero, zero
	}
	for _, slot := range []int{20, 26, 28, 35, 38, 52, 58, 60, 67, 70} {
		get := property(slot)
		for o := range ids {
			o.table[slot] = get
		}
	}
	for list, items := range map[*automation][]*automation{branch: {f.field, f.pane}, subtree: {f.other}, empty: nil} {
		list.table[2] = release
		list.table[3] = syscall.NewCallback(func(_ *automation, out *int32) uintptr { *out = int32(len(items)); return 0 })
		list.table[4] = syscall.NewCallback(func(_ *automation, i uintptr, out **automation) uintptr { *out = items[i]; return 0 })
	}
	return f
}

func TestCachedInputCompleteness(t *testing.T) {
	f := newCachedFixture()
	w := ports.Window{ID: "42", PID: 720}
	read := func() ([]ports.Element, ports.GUIError) {
		return f.root.walkCached(t.Context(), w, winRect{r: 100, b: 100}, true, nil, nil)
	}
	base, code := read()
	if code != "" || len(base) != 4 {
		t.Fatal(code, len(base))
	}
	for _, tc := range []struct {
		name                                 string
		slot, filter                         int
		first, pinned, field, multi, missing bool
		empty, partial, password, foreign    bool
		want                                 string
	}{
		{name: "single"},
		{name: "empty collection", empty: true},
		{name: "pinned multi", pinned: true, multi: true},
		{name: "pinned missing", pinned: true, missing: true, want: "ref_stale"},
		{name: "two", multi: true, want: "focus_ambiguous"},
		{name: "focus", slot: 58, want: "input_check_failed"},
		{name: "offscreen", slot: 70, want: "input_check_failed"},
		{name: "pid", slot: 52, want: "input_check_failed"},
		{name: "password", slot: 67, want: "input_check_failed"},
		{name: "children", slot: 19, want: "input_check_failed"},
		{name: "ref existing unreadable", slot: 70, pinned: true, field: true, want: "input_check_failed"},
		{name: "first unreadable", slot: 70, first: true, field: true, want: "input_check_failed"},
		{name: "first offscreen", slot: 70, first: true, want: "input_check_failed"},
		{name: "first incomplete", slot: 19, first: true, want: "input_check_failed"},
		{name: "first pid", slot: 52, first: true, want: "input_check_failed"},
		{name: "first password", slot: 67, first: true, want: "input_check_failed"},
		{name: "pinned incomplete after match", slot: 19, pinned: true, want: "input_check_failed"},
		{name: "leaf children read failed", slot: 19, field: true, want: "input_check_failed"},
		{name: "confirmed offscreen", filter: 70},
		{name: "confirmed foreign", filter: 52},
		{name: "confirmed password", filter: 67},
		{name: "live password", password: true, want: "input_check_failed"},
		{name: "live password read failed", slot: 35, field: true, want: "input_check_failed"},
		{name: "live offscreen read failed", slot: 38, field: true, want: "input_check_failed"},
		{name: "live pid read failed", slot: 20, field: true, want: "input_check_failed"},
		{name: "live foreign", foreign: true, want: "input_check_failed"},
		{name: "odd partial", partial: true, want: "input_unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.emptyArray, f.filter, f.livePassword, f.liveForeign = tc.empty, tc.filter, tc.password, tc.foreign
			f.slot = tc.slot
			phase := func(first bool) {
				f.failed = nil
				f.secondFocus = (!first && tc.multi) || tc.filter != 0
				if first != tc.first || tc.slot == 0 {
					return
				}
				f.failed = f.other
				if tc.field {
					f.failed = f.field
				} else {
					f.secondFocus = true
				}
				if tc.slot == 19 && !tc.field {
					f.failed = f.pane
				}
			}
			phase(true)
			a := ports.Action{Action: "type_text", Text: "abc", Report: &ports.ActionReport{InputReason: "input_check_failed"}}
			if tc.pinned {
				a.Target = &base[1]
				if tc.missing {
					a.Target = &ports.Element{ID: "gone"}
				}
				a.Ref = a.Target.ID
			}
			sent := 0
			gate := func() ports.GUIError { return "" }
			send := func(batch []winInput) int {
				sent++
				if tc.partial {
					if sent == 1 {
						return 1
					}
					if sent != 2 || len(batch) != 1 || batch[0].Y != 6 {
						t.Error("unexpected retry")
					}
					return 0
				}
				return len(batch)
			}
			got := withTextReceiver(&a, read, func() ports.GUIError {
				phase(false)
				_, e := f.root.walkCached(t.Context(), w, winRect{r: 100, b: 100}, true, &a, func(target *automation) ports.GUIError {
					return target.typeText(w.PID, a, gate, gate, send)
				})
				return e
			})
			t.Logf("code=%q reason=%q simulatedSends=%d", got, a.Report.InputReason, sent)
			wantCode, wantSent := staleGUI, 0
			if tc.want == "" {
				wantCode, wantSent = "", 1
			}
			if tc.partial {
				wantCode, wantSent = "ERR_OUTCOME_UNKNOWN", 2
			}
			if got != wantCode || a.Report.InputReason != tc.want || sent != wantSent {
				t.Fatalf("want %q %q %d", wantCode, tc.want, wantSent)
			}
		})
	}
}

func TestCachedSnapshotRemainsReadable(t *testing.T) {
	f := newCachedFixture()
	for _, slot := range []int{19, 52, 67, 70} {
		f.failed, f.slot = f.other, slot
		if slot == 19 {
			f.failed = f.pane
		}
		items, code := f.root.walkCached(t.Context(), ports.Window{ID: "42", PID: 720}, winRect{r: 100, b: 100}, false, nil, nil)
		if code != "" || len(items) != 3 || !items[1].Focused {
			t.Fatal(slot, code, len(items))
		}
	}
}
