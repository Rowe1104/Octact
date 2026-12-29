package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"octact/core/ports"
)

// Slots and property IDs follow UIAutomationClient.h. All COM objects,
// BSTRs and SAFEARRAYs stay on the calling MTA thread.
type automation struct{ table *[84]uintptr }

//go:uintptrescapes
func (o *automation) call(slot int, args ...uintptr) bool {
	hr, _, _ := syscall.SyscallN(o.table[slot], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return int32(hr) >= 0
}
func (o *automation) release() { o.call(2) }
func (o *automation) get(slot int, args ...uintptr) *automation {
	var result *automation
	if !o.call(slot, append(args, uintptr(unsafe.Pointer(&result)))...) {
		return nil
	}
	return result
}

var oleAuto = syscall.NewLazyDLL("oleaut32.dll")

const unavailableGUI ports.GUIError = "ERR_UNAVAILABLE"

func (o *automation) number(slot int) int32 {
	var v int32
	if !o.call(slot, uintptr(unsafe.Pointer(&v))) {
		return -1
	}
	return v
}

func (o *automation) text(slot int) (string, ports.GUIError) {
	var b *uint16
	if !o.call(slot, uintptr(unsafe.Pointer(&b))) {
		return "", unavailableGUI
	}
	if b == nil {
		return "", ""
	}
	defer oleAuto.NewProc("SysFreeString").Call(uintptr(unsafe.Pointer(b)))
	n, _, _ := oleAuto.NewProc("SysStringLen").Call(uintptr(unsafe.Pointer(b)))
	if n > 16384 {
		return "", "ERR_LIMIT"
	}
	v := syscall.UTF16ToString(unsafe.Slice(b, n))
	if strings.ContainsRune(v, '\ufffd') {
		return "", "ERR_ENCODING"
	}
	return v, ""
}

// Include UIA runtime identity in addition to presentation. A new control
// with the same name at the same position must not inherit an old ref.
func (o *automation) ref(w ports.Window, el ports.Element) string {
	var array unsafe.Pointer
	if !o.call(4, uintptr(unsafe.Pointer(&array))) || array == nil {
		return ""
	}
	defer oleAuto.NewProc("SafeArrayDestroy").Call(uintptr(array))
	var lo, hi int32
	for name, p := range map[string]*int32{"SafeArrayGetLBound": &lo, "SafeArrayGetUBound": &hi} {
		if hr, _, _ := oleAuto.NewProc(name).Call(uintptr(array), 1, uintptr(unsafe.Pointer(p))); hr != 0 {
			return ""
		}
	}
	n := int64(hi) - int64(lo) + 1
	if n < 1 || n > 256 {
		return ""
	}
	var ids *int32
	if hr, _, _ := oleAuto.NewProc("SafeArrayAccessData").Call(uintptr(array), uintptr(unsafe.Pointer(&ids))); hr != 0 {
		return ""
	}
	defer oleAuto.NewProc("SafeArrayUnaccessData").Call(uintptr(array))
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%s:%v:%q:%q:%s:%v", w.Session, w.PID, w.ID, unsafe.Slice(ids, n), el.Name, el.AutomationID, el.Role, el.Bounds)))
	return fmt.Sprintf("uia-%x", digest[:12])
}

var controlRoles = []string{"button", "calendar", "checkbox", "select", "input", "link", "image", "list_item", "list", "menu", "menu_bar", "menu_item", "progress", "radio", "scrollbar", "slider", "spinner", "status", "tab", "tab_item", "text", "toolbar", "tooltip", "tree", "tree_item", "custom", "group", "thumb", "data_grid", "data_item", "document", "split_button", "window", "pane", "header", "header_item", "table", "title_bar", "separator", "zoom", "app_bar"}
var patterns = []struct {
	name string
	id   uintptr
}{
	{"select", 10010}, {"toggle", 10015}, {"invoke", 10000}, {"expand", 10005}, {"scroll_into_view", 10017}, {"set_value", 10002},
}

func (o *automation) describe(w ports.Window, c winRect, parent string) (ports.Element, ports.GUIError) {
	el := ports.Element{Role: "unknown", Parent: parent, Enabled: o.number(60) == 1, Focused: o.number(58) == 1, Actions: []string{}}
	if role := o.number(53) - 50000; role >= 0 && int(role) < len(controlRoles) {
		el.Role = controlRoles[role]
	}
	var code ports.GUIError
	if el.Name, code = o.text(55); code != "" {
		return el, code
	}
	if el.AutomationID, code = o.text(61); code != "" {
		return el, code
	}
	var r winRect
	if o.call(75, uintptr(unsafe.Pointer(&r))) {
		el.Bounds = normalized(r, c)
	}
	el.ID = o.ref(w, el)
	if el.ID == "" {
		return el, staleGUI
	}
	if o.number(59) == 1 {
		el.Actions = append(el.Actions, "focus")
	}
	for _, spec := range patterns {
		pat := o.get(17, spec.id) // GetCachedPattern
		if pat == nil {
			continue
		}
		switch spec.name {
		case "set_value":
			value, e := pat.text(6)
			if e == "" {
				el.Value = &value
			} else if e != unavailableGUI {
				pat.release()
				return el, e
			}
			writable := pat.number(7) == 0
			if !writable {
				pat.release()
				continue
			}
		case "select":
			el.State = map[int32]string{0: "unselected", 1: "selected"}[pat.number(8)]
		case "toggle":
			el.State = map[int32]string{0: "off", 1: "on", 2: "indeterminate"}[pat.number(5)]
		case "expand":
			el.State = map[int32]string{0: "collapsed", 1: "expanded", 2: "partial", 3: "leaf"}[pat.number(6)]
			el.Actions = append(el.Actions, "collapse")
		}
		pat.release()
		el.Actions = append(el.Actions, spec.name)
	}
	return el, ""
}

// AutoSetFocus belongs to this IUIAutomation2 instance. Always verify the
// effective value before obtaining any element from the client.
func (o *automation) setAutoFocus(enabled bool) bool {
	var want uintptr
	if enabled {
		want = 1
	}
	var actual int32
	return o.call(59, want) && o.call(58, uintptr(unsafe.Pointer(&actual))) && (actual != 0) == enabled
}

// Caller owns the COM apartment and releases the returned interface.
func newAutomation(connection, transaction uintptr) (*automation, ports.GUIError) {
	cls := syscall.GUID{Data1: 0xe22ad333, Data2: 0xb25f, Data3: 0x460c, Data4: [8]byte{0x83, 0xd0, 0x05, 0x81, 0x10, 0x73, 0x95, 0xc9}}
	iid := syscall.GUID{Data1: 0x34723aff, Data2: 0xc9d, Data3: 0x49d0, Data4: [8]byte{0x98, 0x96, 0x7a, 0xb5, 0x2d, 0xf8, 0xcd, 0x8a}}
	var uia *automation
	hr, _, _ := ole32.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&uia)))
	if int32(hr) < 0 || uia == nil {
		return nil, unavailableGUI
	}
	// IUIAutomation2: avoid automatic focus and bound provider timeouts.
	if !uia.setAutoFocus(false) || !uia.call(61, connection) || !uia.call(63, transaction) {
		uia.release()
		return nil, unavailableGUI
	}
	return uia, ""
}

func automationTree(ctx context.Context, w ports.Window, a *ports.Action, gate func() ports.GUIError) ([]ports.Element, ports.GUIError) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h, e := targetWindow(w)
	if e != "" {
		return nil, e
	}
	c, ok := clientRect(h)
	if !ok {
		return nil, noWindow
	}
	hr, _, _ := ole32.NewProc("CoInitializeEx").Call(0, 0)
	if int32(hr) < 0 {
		return nil, unavailableGUI
	}
	defer ole32.NewProc("CoUninitialize").Call()
	uia, code := newAutomation(1500, 2500)
	if code != "" {
		return nil, code
	}
	defer uia.release()
	cache := uia.get(20)
	if cache == nil {
		return nil, unavailableGUI
	}
	defer cache.release()
	if !cache.call(7, 7) {
		return nil, unavailableGUI
	} // TreeScope_Subtree
	for _, id := range []uintptr{30001, 30002, 30003, 30005, 30008, 30009, 30010, 30011, 30019, 30022, 30045, 30046, 30070, 30079, 30086} {
		if !cache.call(3, id) {
			return nil, unavailableGUI
		}
	}
	for _, p := range patterns {
		if !cache.call(4, p.id) {
			return nil, unavailableGUI
		}
	}
	root := uia.get(10, h, uintptr(unsafe.Pointer(cache))) // ElementFromHandleBuildCache
	if root == nil {
		return nil, unavailableGUI
	}
	defer root.release()
	var out []ports.Element
	totalText := 0
	var target *automation
	defer func() {
		if target != nil {
			target.release()
		}
	}()
	var walk func(*automation, string, int) ports.GUIError
	visited := 0
	walk = func(o *automation, parent string, depth int) ports.GUIError {
		visited++
		if visited > 8192 || depth > 64 {
			return "ERR_LIMIT"
		}
		if ctx.Err() != nil {
			return "ERR_CANCELLED"
		}
		if o.number(67) != 0 || o.number(52) != int32(w.PID) {
			return ""
		}
		if o.number(70) == 0 {
			el, code := o.describe(w, c, parent)
			if code != "" {
				return code
			}
			if a != nil && el.ID == a.Ref {
				if target != nil || !el.Enabled {
					return staleGUI
				}
				target = o
				target.call(1)
				a.Target = &el
			}
			totalText += len(el.Name) + len(el.AutomationID)
			if el.Value != nil {
				totalText += len(*el.Value)
			}
			if totalText > 2<<20 {
				return "ERR_LIMIT"
			}
			out = append(out, el)
			parent = el.ID
		}
		children := o.get(19)
		if children == nil {
			return ""
		}
		defer children.release()
		count := children.number(3)
		if count < 0 {
			return staleGUI
		}
		for i := int32(0); i < count; i++ {
			child := children.get(4, uintptr(i))
			if child == nil {
				return staleGUI
			}
			code := walk(child, parent, depth+1)
			child.release()
			if code != "" {
				return code
			}
		}
		return ""
	}
	if e = walk(root, "", 0); e != "" {
		return nil, e
	}
	if a != nil {
		if target == nil {
			return nil, staleGUI
		}
		return nil, target.act(*a, gate)
	}
	return out, ""
}

func (o *automation) act(a ports.Action, gate func() ports.GUIError) ports.GUIError {
	el := a.Target
	if o.number(28) != 1 || o.number(35) != 0 || o.number(38) != 0 {
		return staleGUI
	}
	if a.Action == "type_text" {
		if o.number(26) != 1 || el.Value == nil || !slices.Contains(el.Actions, "set_value") {
			return staleGUI
		}
		return ""
	}
	method := a.Action
	if method == "click" {
		for _, candidate := range []string{"select", "toggle", "invoke"} {
			if slices.Contains(el.Actions, candidate) {
				method = candidate
				break
			}
		}
	}
	if !slices.Contains(el.Actions, method) {
		return unavailableGUI
	}
	a.Report.Method = "uia." + method
	if method == "focus" {
		if e := gate(); e != "" {
			return e
		}
		if !o.call(3) {
			return "ERR_OUTCOME_UNKNOWN"
		}
		if o.number(26) == 1 {
			a.Report.Verification = "verified"
			if el.Focused {
				a.Report.Verification = "unchanged"
			}
		}
		return ""
	}
	for _, spec := range patterns {
		if spec.name != method && !(method == "collapse" && spec.name == "expand") {
			continue
		}
		pat := o.get(16, spec.id)
		if pat == nil {
			return staleGUI
		}
		defer pat.release()
		if e := gate(); e != "" {
			return e
		}
		if method == "set_value" {
			value, err := syscall.UTF16PtrFromString(a.Text)
			if err != nil {
				return "ERR_ENCODING"
			}
			if !pat.call(3, uintptr(unsafe.Pointer(value))) {
				return "ERR_OUTCOME_UNKNOWN"
			}
			if got, code := pat.text(4); code == "" {
				switch {
				case el.Value != nil && got == *el.Value:
					a.Report.Verification = "unchanged"
				case got == a.Text:
					a.Report.Verification = "verified"
				default:
					a.Report.Verification = "mismatch"
				}
			}
			return ""
		}
		slot := 3
		if method == "collapse" {
			slot = 4
		}
		if !pat.call(slot) {
			return "ERR_OUTCOME_UNKNOWN"
		}
		// Only report verification when a pattern exposes its postcondition.
		if method == "toggle" {
			state := map[int32]string{0: "off", 1: "on", 2: "indeterminate"}[pat.number(4)]
			if state != "" && el.State != "" {
				if state == el.State {
					a.Report.Verification = "unchanged"
				} else {
					a.Report.Verification = "verified"
				}
			}
		}
		if method == "expand" || method == "collapse" {
			state := map[int32]string{0: "collapsed", 1: "expanded", 2: "partial", 3: "leaf"}[pat.number(5)]
			if state != "" && state == el.State {
				a.Report.Verification = "unchanged"
			} else if method == "expand" && state == "expanded" || method == "collapse" && state == "collapsed" {
				a.Report.Verification = "verified"
			}
		}
		if method == "select" && pat.number(6) == 1 {
			a.Report.Verification = "verified"
			if el.State == "selected" {
				a.Report.Verification = "unchanged"
			}
		}
		return ""
	}
	return unavailableGUI
}
