package protocol

import (
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

// GUIHint is supplemental. Keep the first CLI line and MCP text item equal
// to the original error code, including when talking to an older node.
func GUIHint(err error) string {
	if detail, ok := err.(interface {
		GUIFeedback() (string, string, string)
	}); ok {
		reason, status, guidance := detail.GUIFeedback()
		return strings.TrimSpace(reason+" "+status) + " — " + guidance
	}
	return ""
}

// GUIAction is shared by MCP and direct RPC validation. A path contains
// alternating normalized client coordinates, never desktop pixels.
type GUIAction struct {
	Host      string    `json:"host"`
	Window    string    `json:"window"`
	PID       int       `json:"pid"`
	Action    string    `json:"action"`
	Ref       string    `json:"ref"`
	X         *float64  `json:"x"`
	Y         *float64  `json:"y"`
	Path      []float64 `json:"path"`
	Keys      []string  `json:"keys"`
	Modifiers []string  `json:"modifiers"`
	Text      *string   `json:"text"`
	Delta     *int      `json:"delta"`
}

func ParseGUIAction(data []byte) (GUIAction, bool) {
	var a GUIAction
	obj, err := ParseObject(data)
	if err != nil || json.Unmarshal(data, &a) != nil || strings.TrimSpace(a.Window) == "" || a.PID < 0 || a.PID > 4294967295 {
		return a, false
	}
	for k, v := range obj {
		if v == nil || !slices.Contains([]string{"host", "window", "pid", "action", "ref", "x", "y", "path", "keys", "modifiers", "text", "delta"}, k) {
			return a, false
		}
	}
	if obj["ref"] != nil && a.Ref == "" || obj["pid"] != nil && a.PID == 0 {
		return a, false
	}
	if (a.X == nil) != (a.Y == nil) || a.X != nil && (*a.X < 0 || *a.X > 1 || *a.Y < 0 || *a.Y > 1 || a.Ref != "") {
		return a, false
	}
	point := a.X != nil
	if (a.Action == "drag") != (a.Path != nil) || (a.Action == "scroll") != (a.Delta != nil) || (a.Action == "type_text" || a.Action == "set_value") != (a.Text != nil) || (a.Action == "hotkey" || a.Action == "press_key") != (a.Keys != nil) {
		return a, false
	}
	if a.Text != nil && (len(*a.Text) > 16384 || strings.ContainsRune(*a.Text, 0)) {
		return a, false
	}
	if a.Modifiers != nil && (!point && a.Action != "drag" || len(a.Modifiers) == 0) {
		return a, false
	}
	switch a.Action {
	case "activate":
		id, err := strconv.ParseUint(a.Window, 10, 64)
		if err != nil || id == 0 || strconv.FormatUint(id, 10) != a.Window || a.PID == 0 || point || a.Ref != "" {
			return a, false
		}
	case "click":
		if !point && a.Ref == "" {
			return a, false
		}
	case "double_click", "right_click", "middle_click":
		if !point {
			return a, false
		}
	case "scroll":
		if !point || *a.Delta == 0 || *a.Delta < -2147483648 || *a.Delta > 2147483647 {
			return a, false
		}
	case "drag":
		if point || a.Ref != "" || len(a.Path) < 4 || len(a.Path) > 256 || len(a.Path)%2 != 0 {
			return a, false
		}
		for i, v := range a.Path {
			if v < 0 || v > 1 || obj["path"].([]any)[i] == nil {
				return a, false
			}
		}
	case "set_value", "focus", "invoke", "select", "expand", "collapse", "toggle", "scroll_into_view":
		if a.Ref == "" {
			return a, false
		}
	case "type_text":
		if point || *a.Text == "" {
			return a, false
		}
	case "hotkey", "press_key":
		if point || a.Ref != "" || len(a.Keys) == 0 || len(a.Keys) > 5 {
			return a, false
		}
		if len(a.Keys) == 1 && strings.Contains(a.Keys[0], "+") {
			a.Keys = strings.Split(a.Keys[0], "+")
		}
		if (a.Action == "hotkey") != (len(a.Keys) > 1) || a.Keys[len(a.Keys)-1] == "" {
			return a, false
		}
		a.Modifiers = a.Keys[:len(a.Keys)-1]
	default:
		return a, false
	}
	seen := map[string]bool{}
	for i, v := range a.Modifiers {
		m := map[string]string{"ctrl": "Ctrl", "cmdorctrl": "Ctrl", "control": "Ctrl", "alt": "Alt", "shift": "Shift", "meta": "Meta"}[strings.ToLower(v)]
		if m == "" || seen[m] {
			return a, false
		}
		seen[m] = true
		a.Modifiers[i] = m
	}
	return a, true
}

type GUIWait struct {
	Host            string `json:"host"`
	Window          string `json:"window"`
	PID             int    `json:"pid"`
	Text            string `json:"text"`
	Enabled         string `json:"enabled"`
	Title           string `json:"window_title"`
	Timeout         int    `json:"timeout_ms"`
	ForegroundCheck string `json:"foreground_check"`
}

func ParseGUIWait(data []byte) (GUIWait, bool) {
	var a GUIWait
	fields, err := ParseObject(data)
	if err != nil || json.Unmarshal(data, &a) != nil {
		return a, false
	}
	for k, v := range fields {
		if v == nil || !slices.Contains([]string{"host", "window", "pid", "text", "enabled", "window_title", "timeout_ms", "foreground_check"}, k) {
			return a, false
		}
		if str, ok := v.(string); ok && strings.TrimSpace(str) == "" {
			return a, false
		}
	}
	if fields["timeout_ms"] == nil {
		a.Timeout = 5000
	}
	if a.Timeout < 1 || a.Timeout > 30000 || a.PID < 0 || a.PID > 4294967295 || fields["pid"] != nil && a.PID == 0 {
		return a, false
	}
	if a.ForegroundCheck != "" {
		id, err := strconv.ParseUint(a.Window, 10, 64)
		if err != nil || id == 0 || strconv.FormatUint(id, 10) != a.Window || a.PID == 0 ||
			len(a.ForegroundCheck) != 32 || a.Title != "" || a.Text != "" || a.Enabled != "" {
			return a, false
		}
		_, err = hex.DecodeString(a.ForegroundCheck)
		return a, err == nil
	}
	if a.Title != "" {
		return a, a.Window == "" && a.Text == "" && a.Enabled == ""
	}
	return a, a.Window != "" && ((a.Enabled != "") != (a.Text != ""))
}
