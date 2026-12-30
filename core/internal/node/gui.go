package node

import (
	"context"
	"encoding/json"
	"image"
	"slices"
	"strconv"
	"strings"
	"time"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

func (e *Engine) desktop() (ports.Desktop, error) {
	if e.native.Desktop() == "headless" {
		return nil, protocol.ErrHeadless
	}
	host, ok := e.native.(ports.GUIHost)
	if !ok {
		return nil, protocol.ErrHeadless
	}
	e.guiOnce.Do(func() {
		e.gui = host.GUI(e.ctx)
	})
	if e.gui == nil {
		return nil, protocol.ErrUnavailable
	}
	return e.gui, nil
}

func (e *Engine) resolveWindow(ctx context.Context, d ports.Desktop, selector string) (ports.Window, error) {
	sess, gerr := d.Session(ctx)
	if gerr != "" {
		return ports.Window{}, gerr
	}
	wins, gerr := d.Windows(ctx, sess.Generation)
	if gerr != "" {
		return ports.Window{}, gerr
	}
	if len(wins) == 0 {
		return ports.Window{}, ports.GUIError("ERR_WINDOW_NOT_FOUND")
	}
	if selector == "" {
		for _, w := range wins {
			if !w.Minimized && w.Foreground {
				return w, nil
			}
		}
		return ports.Window{}, ports.GUIError("ERR_WINDOW_NOT_FOUND")
	}
	for _, w := range wins {
		if w.ID == selector {
			return w, nil
		}
	}
	if _, err := strconv.ParseUint(selector, 10, 64); err == nil || strings.TrimSpace(selector) == "" || strings.Contains(selector, "-/") {
		return ports.Window{}, ports.GUIError("ERR_WINDOW_NOT_FOUND")
	}
	var match *ports.Window
	needle := strings.ToLower(selector)
	for _, w := range wins {
		if strings.Contains(strings.ToLower(w.Title), needle) {
			if match != nil {
				return ports.Window{}, ports.GUIError("ERR_WINDOW_AMBIGUOUS")
			}
			match = &w
		}
	}
	if match != nil {
		return *match, nil
	}
	return ports.Window{}, ports.GUIError("ERR_WINDOW_NOT_FOUND")
}

func windowPayload(w ports.Window) result {
	return result{
		"id":              w.ID,
		"foreground":      w.Foreground,
		"client_physical": w.Client,
		"pid":             w.PID,
		"title":           w.Title,
		"minimized":       w.Minimized,
		"elevated":        w.Elevated,
		"bounds":          w.Logical,
		"physical":        w.Physical,
		"scale":           w.Scale,
	}
}

func (e *Engine) handleGUIWindows(ctx context.Context, data json.RawMessage) (any, error) {
	var req struct {
		Host string `json:"host"`
	}
	if err := decodeStrict(data, &req); err != nil {
		return nil, err
	}
	d, err := e.desktop()
	if err != nil {
		return nil, err
	}
	sess, gerr := d.Session(ctx)
	if gerr != "" {
		return nil, gerr
	}
	wins, gerr := d.Windows(ctx, sess.Generation)
	if gerr != "" {
		return nil, gerr
	}
	out := make([]result, 0, len(wins))
	for _, w := range wins {
		out = append(out, windowPayload(w))
	}
	_, hasDisplayCapture := d.(ports.DisplayCapturer)
	return result{"displays": sess.Displays, "windows": out, "display_capture": hasDisplayCapture, "backend": e.native.Desktop()}, nil
}

// Keep missing option defaults distinct from explicit empty/zero values.
// Direct v2 and authenticated peer RPCs bypass MCP schema validation.
func readObservation(data json.RawMessage, req any, keys ...string) error {
	obj, err := protocol.ParseObject(data)
	if err != nil || decodeStrict(data, req) != nil {
		return protocol.ErrParams
	}
	for k, v := range obj {
		if !slices.Contains(keys, k) || v == nil || v == "" || v == json.Number("0") || v == json.Number("-0") {
			return protocol.ErrParams
		}
	}
	return nil
}

func (e *Engine) handleGUISnapshot(ctx context.Context, data json.RawMessage) (any, error) {
	var req struct {
		Host   string `json:"host"`
		Window string `json:"window"`
		SnapshotOptions
	}
	if readObservation(data, &req, "host", "window", "query", "max_elements", "since") != nil || req.MaxElements < 0 || req.MaxElements > snapshotLimit {
		return nil, protocol.ErrParams
	}
	req.SnapshotOptions.scope = snapshotScope(ctx)
	d, err := e.desktop()
	if err != nil {
		return nil, err
	}
	w, err := e.resolveWindow(ctx, d, req.Window)
	if err != nil {
		return nil, err
	}
	elems, gerr := d.Controls(ctx, w)
	if gerr != "" {
		return nil, gerr
	}
	return e.snapshotResult(w, elems, req.SnapshotOptions)
}

func elementPayload(el ports.Element) result {
	item := result{
		"ref":     el.ID,
		"parent":  el.Parent,
		"role":    el.Role,
		"name":    el.Name,
		"enabled": el.Enabled,
		"bounds":  el.Bounds,
		"focused": el.Focused,
	}
	if el.Actions != nil {
		item["actions"] = el.Actions
	}
	if el.AutomationID != "" {
		item["automation_id"] = el.AutomationID
	}
	if el.State != "" {
		item["state"] = el.State
	}
	if el.Value != nil {
		item["value"] = *el.Value
	}
	return item
}

// Poll only on the target node. Pin a resolved control window and reject
// ambiguous titles instead of switching to the next similar application.
func (e *Engine) handleGUIWait(ctx context.Context, data json.RawMessage) (any, error) {
	req, ok := protocol.ParseGUIWait(data)
	if !ok {
		return nil, protocol.ErrParams
	}
	if req.ForegroundCheck != "" && e.native.Desktop() != "windows" {
		return nil, protocol.ErrUnavailable
	}
	d, err := e.desktop()
	if err != nil {
		return nil, err
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(parent, time.Duration(req.Timeout)*time.Millisecond)
	defer cancel()
	if req.ForegroundCheck != "" {
		observer, ok := d.(ports.ForegroundObserver)
		scope := snapshotScope(ctx)
		if !ok || scope == "" {
			return nil, protocol.ErrUnavailable
		}
		w, idle, code := observer.WaitForeground(ctx, scope, req.ForegroundCheck, req.Window, req.PID)
		if ctx.Err() != nil {
			return nil, waitError(ctx)
		}
		if code != "" {
			return nil, code
		}
		if w.ID != req.Window || w.PID != req.PID || w.Client.Width <= 0 || w.Client.Height <= 0 || w.Scale <= 0 {
			return nil, ports.GUIError("ERR_ELEMENT_STALE")
		}
		if !w.Foreground || w.Minimized {
			return nil, ports.GUIError("ERR_WINDOW_NOT_FOCUSED")
		}
		if idle < 5000 {
			return nil, protocol.ErrBusy
		}
		return result{"window": windowPayload(w), "focus_within": true, "idle_ms": idle, "foreground_ready": true, "activation_outcome": "unknown"}, nil
	}
	var w ports.Window
	needle := strings.ToLower(req.Text + req.Enabled + req.Title)
	// Only a completed, unsuccessful observation followed by the target's
	// own timeout is evidence of a filter miss. Never infer this on the client.
	missed := false
	waitFailure := func() error {
		err := waitError(ctx)
		if !missed || err != protocol.ErrTimeout || parent.Err() != nil {
			return err
		}
		if req.PID != 0 {
			return ports.WithGUIReason(err, "wait_pid_timeout")
		}
		return ports.WithGUIReason(err, "wait_timeout")
	}
	for {
		if ctx.Err() != nil {
			return nil, waitFailure()
		}
		var matched []result
		var code ports.GUIError
		if req.Title != "" {
			w, code = matchingWindow(ctx, d, req.PID, needle)
		} else {
			// Resolve a title only once. Refresh metadata by ID on subsequent
			// polls, without following a replacement window or a new session.
			selector := req.Window
			if w.ID != "" {
				selector = w.ID
			}
			current, err := e.resolveWindow(ctx, d, selector)
			if ctx.Err() != nil {
				return nil, waitFailure()
			}
			if err != nil {
				return nil, err
			}
			if current.ID == "" || (req.PID != 0 && current.PID != req.PID) ||
				(w.ID != "" && (current.ID != w.ID || current.PID != w.PID || current.Session != w.Session)) {
				return nil, ports.GUIError("ERR_WINDOW_NOT_FOUND")
			}
			w = current
			var items []ports.Element
			items, code = d.Controls(ctx, w)
			for _, el := range items {
				if req.Enabled != "" && !el.Enabled {
					continue
				}
				if strings.Contains(strings.ToLower(el.Name), needle) || el.Value != nil && strings.Contains(strings.ToLower(*el.Value), needle) {
					matched = append(matched, elementPayload(el))
				}
			}
		}
		if ctx.Err() != nil {
			return nil, waitFailure()
		}
		if code != "" {
			return nil, code
		}
		if req.Title != "" && w.ID != "" {
			return result{"window": windowPayload(w)}, nil
		}
		if len(matched) > 0 {
			return result{"window": windowPayload(w), "elements": matched}, nil
		}
		missed = true
		select {
		case <-ctx.Done():
			return nil, waitFailure()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func waitError(ctx context.Context) error {
	if ctx.Err() == context.DeadlineExceeded {
		return protocol.ErrTimeout
	}
	return protocol.ErrCancelled
}

func matchingWindow(ctx context.Context, d ports.Desktop, pid int, title string) (ports.Window, ports.GUIError) {
	var match ports.Window
	session, code := d.Session(ctx)
	if code != "" {
		return match, code
	}
	wins, code := d.Windows(ctx, session.Generation)
	if code != "" {
		return match, code
	}
	for _, w := range wins {
		if (pid == 0 || pid == w.PID) && strings.Contains(strings.ToLower(w.Title), title) {
			if match.ID != "" {
				return ports.Window{}, "ERR_WINDOW_AMBIGUOUS"
			}
			match = w
		}
	}
	return match, ""
}

func (e *Engine) handleGUICapture(ctx context.Context, data json.RawMessage) (any, error) {
	var req struct {
		Host    string `json:"host"`
		Window  string `json:"window"`
		Display string `json:"display"`
		CaptureOptions
	}
	if readObservation(data, &req, "host", "window", "display", "max_edge", "format", "quality") != nil ||
		req.Window != "" && req.Display != "" || req.MaxEdge < 0 || req.MaxEdge > 16384 ||
		req.Format != "" && req.Format != "png" && req.Format != "jpeg" ||
		req.Quality < 0 || req.Quality > 100 || req.Quality != 0 && req.Format != "jpeg" {
		return nil, protocol.ErrParams
	}
	d, err := e.desktop()
	if err != nil {
		return nil, err
	}
	out := result{"mime": "image/png"}
	var im image.Image
	var gerr ports.GUIError
	if req.Display != "" {
		dc, ok := d.(ports.DisplayCapturer)
		if !ok {
			return nil, protocol.ErrUnavailable
		}
		sess, code := d.Session(ctx)
		if code != "" {
			return nil, code
		}
		for _, display := range sess.Displays {
			if display.ID == req.Display {
				im, gerr = dc.CaptureDisplay(ctx, sess, display)
				out["display"] = display
				break
			}
		}
		if out["display"] == nil {
			return nil, ports.GUIError("ERR_DISPLAY_NOT_FOUND")
		}
	} else {
		w, err := e.resolveWindow(ctx, d, req.Window)
		if err != nil {
			return nil, err
		}
		im, gerr = d.Capture(ctx, w)
		out["window"] = windowPayload(w)
	}
	if gerr != "" {
		return nil, gerr
	}
	if im == nil || im.Bounds().Empty() {
		return nil, ports.GUIError("ERR_CAPTURE_INVALID")
	}
	return captureResult(im, out, req.CaptureOptions)
}

func (e *Engine) handleGUIAct(ctx context.Context, data json.RawMessage) (response any, err error) {
	req, ok := protocol.ParseGUIAction(data)
	if !ok {
		return nil, protocol.ErrParams
	}
	report := ports.ActionReport{Delivery: "unknown", Verification: "unverified", Method: "helper"}
	if req.Action == "type_text" {
		// Core validation is always pre-dispatch. Once Act is entered, only
		// the provider can attest to whether it sent input.
		report.InputReason = "input_check_failed"
		defer func() {
			if report.InputReason == "" {
				report.InputReason = "input_unknown"
			}
			err = ports.WithGUIReason(err, report.InputReason)
		}()
	}
	if req.Action == "activate" {
		report.ActivationStage = "target"
		defer func() {
			if ctx.Err() != nil || snapshotScope(ctx) == "" {
				report.ForegroundCheck = ""
			}
			err = ports.WithActivationCheck(err, report.ActivationStage, report.ForegroundCheck)
		}()
	}
	d, err := e.desktop()
	if err != nil {
		return nil, err
	}
	w, err := e.resolveWindow(ctx, d, req.Window)
	if err != nil {
		return nil, err
	}
	if req.PID != 0 && req.PID != w.PID {
		return nil, ports.GUIError("ERR_WINDOW_NOT_FOUND")
	}
	act := ports.Action{Action: req.Action, Ref: req.Ref, Modifiers: req.Modifiers, Report: &report}
	if req.Action == "activate" {
		act.ObservationScope = snapshotScope(ctx)
	}
	if req.Text != nil {
		act.Text = *req.Text
	}
	if req.Delta != nil {
		act.Delta = *req.Delta
	}
	if req.X != nil {
		act.Point = ports.Point{X: *req.X, Y: *req.Y}
	}
	for i := 0; i < len(req.Path); i += 2 {
		act.Path = append(act.Path, ports.Point{X: req.Path[i], Y: req.Path[i+1]})
	}
	if len(req.Keys) > 0 {
		act.Key = req.Keys[len(req.Keys)-1]
	}
	if req.Ref != "" {
		read := d.Controls
		if input, ok := d.(ports.InputControlReader); ok {
			read = input.InputControls
		}
		elems, code := read(ctx, w)
		if code != "" {
			return nil, code
		}
		for i := range elems {
			if elems[i].ID == req.Ref {
				if act.Target != nil {
					report.InputReason = "ref_stale"
					return nil, ports.GUIError("ERR_ELEMENT_STALE")
				}
				if !elems[i].Enabled {
					if !elems[i].EnabledUnknown {
						report.InputReason = "not_writable"
					}
					return nil, ports.GUIError("ERR_ELEMENT_STALE")
				}
				act.Target = &elems[i]
			}
		}
		if act.Target == nil {
			report.InputReason = "ref_stale"
			return nil, ports.GUIError("ERR_ELEMENT_STALE")
		}
	}
	report.InputReason = ""
	if err := d.Act(ctx, w, act); err != nil {
		return nil, ports.WithPointerReason(err, report.PointerReason)
	}
	out := result{"ok": true, "delivery": report.Delivery, "method": report.Method, "verification": report.Verification, "verified": report.Verification == "verified"}
	if report.Activated != nil && req.Action == "activate" {
		out["window"] = windowPayload(*report.Activated)
		out["focus_within"] = true
	}
	if report.PointerPathObserved {
		out["pointer_path_observed"] = true
	}
	return out, nil
}
