package node

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"strings"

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
		return nil, protocol.ErrHeadless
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
			if !w.Minimized && w.Title != "" {
				return w, nil
			}
		}
		return wins[0], nil
	}
	for _, w := range wins {
		if w.ID == selector {
			return w, nil
		}
	}
	needle := strings.ToLower(selector)
	for _, w := range wins {
		if strings.Contains(strings.ToLower(w.Title), needle) {
			return w, nil
		}
	}
	return ports.Window{}, ports.GUIError("ERR_WINDOW_NOT_FOUND")
}

func windowPayload(w ports.Window) result {
	return result{
		"id":        w.ID,
		"pid":       w.PID,
		"title":     w.Title,
		"minimized": w.Minimized,
		"elevated":  w.Elevated,
		"bounds":    w.Logical,
		"physical":  w.Physical,
		"scale":     w.Scale,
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
	return result{"displays": sess.Displays, "windows": out}, nil
}

func (e *Engine) handleGUISnapshot(ctx context.Context, data json.RawMessage) (any, error) {
	var req struct {
		Host   string `json:"host"`
		Window string `json:"window"`
	}
	if err := decodeStrict(data, &req); err != nil {
		return nil, err
	}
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
	out := make([]result, 0, len(elems))
	for _, el := range elems {
		out = append(out, result{
			"ref":     el.ID,
			"parent":  el.Parent,
			"role":    el.Role,
			"name":    el.Name,
			"enabled": el.Enabled,
			"bounds":  el.Bounds,
		})
	}
	return result{"window": windowPayload(w), "elements": out}, nil
}

func (e *Engine) handleGUICapture(ctx context.Context, data json.RawMessage) (any, error) {
	var req struct {
		Host   string `json:"host"`
		Window string `json:"window"`
	}
	if err := decodeStrict(data, &req); err != nil {
		return nil, err
	}
	d, err := e.desktop()
	if err != nil {
		return nil, err
	}
	w, err := e.resolveWindow(ctx, d, req.Window)
	if err != nil {
		return nil, err
	}
	im, gerr := d.Capture(ctx, w)
	if gerr != "" {
		return nil, gerr
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		return nil, protocol.ErrIO
	}
	b := im.Bounds()
	return result{
		"window":      windowPayload(w),
		"mime":        "image/png",
		"width":       b.Dx(),
		"height":      b.Dy(),
		"data_base64": base64.StdEncoding.EncodeToString(buf.Bytes()),
	}, nil
}

func (e *Engine) handleGUIAct(ctx context.Context, data json.RawMessage) (any, error) {
	var req struct {
		Host   string   `json:"host"`
		Window string   `json:"window"`
		Action string   `json:"action"`
		Ref    string   `json:"ref"`
		X      *float64 `json:"x"`
		Y      *float64 `json:"y"`
		Text   string   `json:"text"`
		Keys   []string `json:"keys"`
		Delta  int      `json:"delta"`
	}
	if err := decodeStrict(data, &req); err != nil || req.Action == "" {
		return nil, protocol.ErrParams
	}
	d, err := e.desktop()
	if err != nil {
		return nil, err
	}
	w, err := e.resolveWindow(ctx, d, req.Window)
	if err != nil {
		return nil, err
	}
	act := ports.Action{
		Action: req.Action,
		Ref:    req.Ref,
		Text:   req.Text,
		Delta:  req.Delta,
	}
	if req.X != nil && req.Y != nil {
		act.Point = ports.Point{X: *req.X, Y: *req.Y}
	}
	if len(req.Keys) > 0 {
		act.Key = req.Keys[len(req.Keys)-1]
		if len(req.Keys) > 1 {
			act.Modifiers = req.Keys[:len(req.Keys)-1]
		}
	}
	if req.Ref != "" {
		elems, gerr := d.Controls(ctx, w)
		if gerr != "" {
			return nil, gerr
		}
		for i := range elems {
			if elems[i].ID == req.Ref {
				act.Target = &elems[i]
				break
			}
		}
		if act.Target == nil {
			return nil, ports.GUIError("ERR_ELEMENT_STALE")
		}
	}
	if err := d.Act(ctx, w, act); err != nil {
		return nil, err
	}
	return result{"ok": true}, nil
}
