package node

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"octact/core/internal/protocol"
	"octact/core/ports"
)

const (
	defaultExecTimeout = 60
	maxExecTimeout     = 3600
	maxExecOutputBytes = 512 << 10
	// Retain enough lookahead per stream to verify a split UTF-8 rune.
	maxExecCaptureBytes = maxExecOutputBytes + utf8.UTFMax - 1
	maxPTYBufferBytes   = 256 << 10
)

func (e *Engine) handleExec(ctx context.Context, data json.RawMessage) (any, error) {
	var req struct {
		Host       string            `json:"host"`
		Command    string            `json:"command"`
		Argv       []string          `json:"argv"`
		Cwd        string            `json:"cwd"`
		Env        map[string]string `json:"env"`
		TimeoutSec int               `json:"timeout_sec"`
	}
	if err := decodeStrict(data, &req); err != nil {
		return nil, err
	}
	if req.Command == "" && len(req.Argv) == 0 || req.Command != "" && len(req.Argv) > 0 {
		return nil, protocol.ErrParams
	}
	timeout := req.TimeoutSec
	if timeout <= 0 {
		timeout = defaultExecTimeout
	}
	if timeout > maxExecTimeout {
		timeout = maxExecTimeout
	}
	execCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	start := time.Now()
	res, err := e.native.Exec(execCtx, ports.ExecRequest{
		Command: req.Command,
		Argv:    req.Argv,
		Cwd:     req.Cwd,
		Env:     req.Env,
		MaxOut:  maxExecCaptureBytes,
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "ERR_") {
			return nil, err
		}
		return nil, protocol.Code("ERR_EXEC_FAILED")
	}
	stdout, outTruncated := decodeExecOutput(res.Stdout, res.Truncated)
	stderr, errTruncated := decodeExecOutput(res.Stderr, res.Truncated)
	return result{
		"exit_code":   res.ExitCode,
		"stdout":      stdout,
		"stderr":      stderr,
		"timed_out":   res.TimedOut,
		"truncated":   res.Truncated || outTruncated || errTruncated,
		"duration_ms": time.Since(start).Milliseconds(),
	}, nil
}

func decodeExecOutput(raw []byte, truncated bool) (string, bool) {
	if len(raw) <= maxExecOutputBytes {
		return protocol.DecodeConsole(raw), false
	}
	// Only trim a confirmed split rune in otherwise clean UTF-8. Passing a
	// partial rune to DecodeConsole can make the entire stream look like GB18030.
	end := maxExecOutputBytes
	start := end
	for start > end-(utf8.UTFMax-1) && !utf8.RuneStart(raw[start]) {
		start--
	}
	if start < end {
		r, size := utf8.DecodeRune(raw[start:])
		mayContinue := truncated && len(raw) == maxExecCaptureBytes
		if start+size > end && r != utf8.RuneError &&
			validExecUTF8Tail(raw[start+size:], mayContinue) &&
			utf8.Valid(raw[:start]) && !bytes.ContainsRune(raw[:start], utf8.RuneError) {
			end = start
		}
	}
	return protocol.DecodeConsole(raw[:end]), true
}

// Later bytes can disprove UTF-8 even when the split rune is valid. Only a
// clipped capture can end in an incomplete (but still possible) next rune.
func validExecUTF8Tail(tail []byte, mayContinue bool) bool {
	for len(tail) > 0 {
		if !utf8.FullRune(tail) {
			return mayContinue
		}
		r, size := utf8.DecodeRune(tail)
		if r == utf8.RuneError {
			return false
		}
		tail = tail[size:]
	}
	return true
}

// Background process management

type managedProc struct {
	id        string
	command   string
	cwd       string
	startedAt time.Time
	proc      ports.ManagedProcess
	mu        sync.Mutex
	exited    bool
}

func newManagedProc(id, command, cwd string, proc ports.ManagedProcess) *managedProc {
	mp := &managedProc{
		id:        id,
		command:   command,
		cwd:       cwd,
		startedAt: time.Now().UTC(),
		proc:      proc,
	}
	go func() {
		<-proc.Done()
		mp.mu.Lock()
		mp.exited = true
		mp.mu.Unlock()
	}()
	return mp
}

func (mp *managedProc) running() bool {
	mp.mu.Lock()
	defer mp.mu.Unlock()
	if mp.exited {
		return false
	}
	if !mp.proc.Running() {
		mp.exited = true
		return false
	}
	return true
}

func (mp *managedProc) killIfRunning(force bool) error {
	mp.mu.Lock()
	defer mp.mu.Unlock()
	if mp.exited || !mp.proc.Running() {
		mp.exited = true
		return nil
	}
	err := mp.proc.Kill(force)
	if err == nil {
		mp.exited = true
	}
	return err
}

func (e *Engine) handleProcessStart(ctx context.Context, data json.RawMessage) (any, error) {
	var req struct {
		Host string `json:"host"`
		ports.ProcessRequest
	}
	if err := decodeStrict(data, &req); err != nil {
		return nil, err
	}
	// encoding/json otherwise accepts null as false and case-insensitive field names.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, protocol.ErrParams
	}
	for key, value := range fields {
		if strings.EqualFold(key, "foreground") && (key != "foreground" || string(value) == "null") ||
			strings.EqualFold(key, "visible") && (key != "visible" || string(value) == "null") ||
			req.Visible && strings.EqualFold(key, "command") {
			return nil, protocol.ErrParams
		}
	}
	if fields["foreground"] != nil {
		if _, err := protocol.ParseObject(data); err != nil {
			return nil, protocol.ErrParams
		}
	}
	if req.Foreground {
		// Only the exact, explicit opt-in may cross the foreground boundary.
		if !req.Visible || req.Host != "local" || fields["host"] == nil {
			return nil, protocol.ErrParams
		}
		for key := range fields {
			switch key {
			case "host", "argv", "cwd", "env", "visible", "foreground":
			default:
				return nil, protocol.ErrParams
			}
		}
	}
	if (req.Command == "") == (len(req.Argv) == 0) || (req.Visible && (fields["argv"] == nil || len(req.Argv) == 0 || req.Argv[0] == "")) {
		return nil, protocol.ErrParams
	}
	e.mu.Lock()
	if e.closing {
		e.mu.Unlock()
		return nil, protocol.ErrUnavailable
	}
	e.mu.Unlock()
	if req.Visible {
		d, err := e.desktop()
		if err != nil {
			return nil, err
		}
		if _, code := d.Session(ctx); code != "" {
			return nil, code
		}
		if ctx.Err() != nil {
			return nil, protocol.ErrCancelled
		}
	}
	proc, err := e.native.StartProcess(req.ProcessRequest)
	if err != nil {
		if strings.HasPrefix(err.Error(), "ERR_") {
			return nil, err
		}
		return nil, protocol.Code("ERR_PROCESS_START")
	}
	label := req.Command
	if label == "" {
		label = strings.Join(req.Argv, " ")
	}
	id := "proc_" + rand.Text()
	mp := newManagedProc(id, label, req.Cwd, proc)
	e.mu.Lock()
	if e.closing {
		e.mu.Unlock()
		_ = mp.killIfRunning(true)
		return nil, protocol.ErrUnavailable
	}
	e.procs[id] = mp
	e.mu.Unlock()
	out := result{
		"process_id":    id,
		"pid":           proc.PID(),
		"launch_status": "process_created",
		"started_at":    mp.startedAt.Format(time.RFC3339),
	}
	if req.Visible {
		out["visible_requested"] = true
		request := "已请求显示，未请求前台。"
		if req.Foreground {
			out["foreground_requested"] = true
			request = "已请求显示和前台。"
		}
		out["guidance"] = "仅确认已创建启动进程。" + request + "未验证窗口显示、置前或目标导航。请用 gui_windows 跨 PID 对比启动前后的窗口和标题，再核对实际窗口、标题和地址，勿盲目重启。"
	}
	return out, nil
}

func (e *Engine) handleProcessList(data json.RawMessage) (any, error) {
	var req struct {
		Host          string `json:"host"`
		Filter        string `json:"filter"`
		IncludeSystem *bool  `json:"include_system"`
	}
	if err := decodeStrict(data, &req); err != nil {
		return nil, err
	}
	needle := strings.ToLower(req.Filter)
	e.mu.Lock()
	managed := make([]result, 0, len(e.procs))
	for _, mp := range e.procs {
		if needle != "" && !strings.Contains(strings.ToLower(mp.id), needle) && !strings.Contains(strings.ToLower(mp.command), needle) && strconv.Itoa(mp.proc.PID()) != req.Filter {
			continue
		}
		code, exited := mp.proc.ExitCode()
		item := result{
			"process_id": mp.id,
			"pid":        mp.proc.PID(),
			"command":    mp.command,
			"cwd":        mp.cwd,
			"running":    mp.running(),
			"started_at": mp.startedAt.Format(time.RFC3339),
			"output":     protocol.DecodeConsole(mp.proc.Output()),
		}
		if exited {
			item["exit_code"] = code
		}
		managed = append(managed, item)
	}
	e.mu.Unlock()

	includeSystem := req.Filter != ""
	if req.IncludeSystem != nil {
		includeSystem = *req.IncludeSystem
	}
	var sysProcs []ports.OSProcess
	if includeSystem {
		var err error
		sysProcs, err = e.native.ListOSProcesses(req.Filter)
		if err != nil {
			if strings.HasPrefix(err.Error(), "ERR_") {
				return nil, err
			}
			return nil, protocol.ErrIO
		}
	} else {
		sysProcs = []ports.OSProcess{}
	}
	return result{"managed": managed, "system": sysProcs}, nil
}

type flexID string

func (f *flexID) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flexID(s)
		return nil
	}
	var n int64
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*f = flexID(strconv.FormatInt(n, 10))
	return nil
}

func (e *Engine) handleProcessKill(data json.RawMessage) (any, error) {
	var req struct {
		Host    string `json:"host"`
		PidOrID flexID `json:"pid_or_id"`
		Force   bool   `json:"force"`
	}
	if err := decodeStrict(data, &req); err != nil || req.PidOrID == "" {
		return nil, protocol.ErrParams
	}
	key := string(req.PidOrID)
	e.mu.Lock()
	mp, ok := e.procs[key]
	if !ok {
		if pid, err := strconv.Atoi(key); err == nil {
			for _, candidate := range e.procs {
				if candidate.proc.PID() == pid && candidate.running() {
					mp = candidate
					ok = true
					break
				}
			}
		}
	}
	e.mu.Unlock()
	if ok {
		if err := mp.killIfRunning(req.Force); err != nil {
			return nil, protocol.Code("ERR_PROCESS_KILL")
		}
		return result{"ok": true, "process_id": mp.id, "pid": mp.proc.PID()}, nil
	}
	pid, err := strconv.Atoi(key)
	if err != nil || pid <= 0 {
		return nil, protocol.ErrNotFound
	}
	if err := e.native.KillOSProcess(pid, req.Force); err != nil {
		return nil, protocol.Code("ERR_PROCESS_KILL")
	}
	return result{"ok": true, "pid": pid}, nil
}

// Interactive PTY management

type managedPTY struct {
	id      string
	sess    ports.PTYSession
	mu      sync.Mutex
	buf     []byte
	pending []byte
	closed  bool
	notify  chan struct{}
	once    sync.Once
}

func newManagedPTY(id string, sess ports.PTYSession) *managedPTY {
	m := &managedPTY{
		id:     id,
		sess:   sess,
		notify: make(chan struct{}, 1),
	}
	go m.pump()
	return m
}

func (m *managedPTY) signal() {
	select {
	case m.notify <- struct{}{}:
	default:
	}
}

func (m *managedPTY) pump() {
	tmp := make([]byte, 8192)
	for {
		n, err := m.sess.Read(tmp)
		if n > 0 {
			m.mu.Lock()
			m.buf = append(m.buf, tmp[:n]...)
			if len(m.buf) > maxPTYBufferBytes {
				m.buf = m.buf[len(m.buf)-maxPTYBufferBytes:]
				m.pending = nil
			}
			m.mu.Unlock()
			m.signal()
		}
		if err != nil {
			m.mu.Lock()
			m.closed = true
			m.mu.Unlock()
			m.signal()
			return
		}
	}
}

func isIncompleteUTF8Prefix(tail []byte) bool {
	switch len(tail) {
	case 1:
		b0 := tail[0]
		return b0 >= 0xC2 && b0 <= 0xF4
	case 2:
		b0, b1 := tail[0], tail[1]
		switch {
		case b0 == 0xE0:
			return b1 >= 0xA0 && b1 <= 0xBF
		case b0 == 0xED:
			return b1 >= 0x80 && b1 <= 0x9F
		case (b0 >= 0xE1 && b0 <= 0xEC) || (b0 >= 0xEE && b0 <= 0xEF):
			return b1 >= 0x80 && b1 <= 0xBF
		case b0 == 0xF0:
			return b1 >= 0x90 && b1 <= 0xBF
		case b0 >= 0xF1 && b0 <= 0xF3:
			return b1 >= 0x80 && b1 <= 0xBF
		case b0 == 0xF4:
			return b1 >= 0x80 && b1 <= 0x8F
		}
	case 3:
		b0, b1, b2 := tail[0], tail[1], tail[2]
		if b2 < 0x80 || b2 > 0xBF {
			return false
		}
		switch {
		case b0 == 0xF0:
			return b1 >= 0x90 && b1 <= 0xBF
		case b0 >= 0xF1 && b0 <= 0xF3:
			return b1 >= 0x80 && b1 <= 0xBF
		case b0 == 0xF4:
			return b1 >= 0x80 && b1 <= 0x8F
		}
	}
	return false
}

func splitTrailingIncompleteUTF8(raw []byte) (complete, remainder []byte) {
	n := len(raw)
	if n == 0 || raw[n-1] < 0x80 {
		return raw, nil
	}
	limit := max(0, n-3)
	for start := n - 1; start >= limit; start-- {
		if raw[start]&0xC0 == 0x80 {
			continue
		}
		tail := raw[start:]
		if isIncompleteUTF8Prefix(tail) && utf8.Valid(raw[:start]) {
			return raw[:start], tail
		}
		break
	}
	return raw, nil
}

func (m *managedPTY) drain() (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var raw []byte
	if len(m.pending) > 0 {
		raw = append(m.pending, m.buf...)
		m.pending = nil
	} else {
		raw = m.buf
	}
	m.buf = nil
	if !m.closed {
		var rem []byte
		raw, rem = splitTrailingIncompleteUTF8(raw)
		if len(rem) > 0 {
			m.pending = append([]byte(nil), rem...)
		}
	}
	return protocol.DecodeConsole(raw), m.closed
}

func (m *managedPTY) running() bool {
	select {
	case <-m.sess.Done():
		return false
	default:
		return true
	}
}

func (m *managedPTY) close() {
	m.once.Do(func() {
		_ = m.sess.Close()
		m.mu.Lock()
		m.closed = true
		m.mu.Unlock()
		m.signal()
	})
}

func (e *Engine) handlePTYOpen(data json.RawMessage) (any, error) {
	var req struct {
		Host    string   `json:"host"`
		Command string   `json:"command"`
		Argv    []string `json:"argv"`
		Cwd     string   `json:"cwd"`
		Rows    int      `json:"rows"`
		Cols    int      `json:"cols"`
	}
	if err := decodeStrict(data, &req); err != nil {
		return nil, err
	}
	rows, cols := req.Rows, req.Cols
	if rows <= 0 {
		rows = 24
	}
	if cols <= 0 {
		cols = 80
	}
	if rows > 500 || cols > 500 {
		return nil, protocol.ErrParams
	}
	e.mu.Lock()
	if e.closing {
		e.mu.Unlock()
		return nil, protocol.ErrUnavailable
	}
	e.mu.Unlock()
	sess, err := e.native.OpenPTY(ports.PTYRequest{
		Command: req.Command,
		Argv:    req.Argv,
		Cwd:     req.Cwd,
		Rows:    rows,
		Cols:    cols,
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "ERR_") {
			return nil, err
		}
		return nil, protocol.Code("ERR_PTY_OPEN")
	}
	id := "pty_" + rand.Text()
	e.mu.Lock()
	if e.closing {
		e.mu.Unlock()
		_ = sess.Close()
		return nil, protocol.ErrUnavailable
	}
	mp := newManagedPTY(id, sess)
	e.ptys[id] = mp
	e.mu.Unlock()
	return result{"pty_id": id, "pid": sess.PID(), "rows": rows, "cols": cols}, nil
}

func (e *Engine) handlePTYIO(ctx context.Context, data json.RawMessage) (any, error) {
	var req struct {
		Host   string         `json:"host"`
		PTYID  string         `json:"pty_id"`
		Input  string         `json:"input"`
		WaitMS int            `json:"wait_ms"`
		Resize *ports.PTYSize `json:"resize"`
	}
	if err := decodeStrict(data, &req); err != nil || req.PTYID == "" {
		return nil, protocol.ErrParams
	}
	e.mu.Lock()
	mp, ok := e.ptys[req.PTYID]
	e.mu.Unlock()
	if !ok {
		return nil, protocol.ErrNotFound
	}
	if req.Resize != nil {
		if req.Resize.Rows <= 0 || req.Resize.Cols <= 0 || req.Resize.Rows > 500 || req.Resize.Cols > 500 {
			return nil, protocol.ErrParams
		}
		if err := mp.sess.Resize(*req.Resize); err != nil {
			return nil, protocol.ErrIO
		}
	}
	if req.Input != "" {
		if _, err := mp.sess.Write([]byte(req.Input)); err != nil {
			return nil, protocol.ErrIO
		}
	}
	waitMS := req.WaitMS
	if waitMS < 0 {
		waitMS = 0
	}
	if waitMS == 0 && req.Input != "" {
		waitMS = 200
	}
	if waitMS > 30000 {
		waitMS = 30000
	}
	if waitMS > 0 {
		deadline := time.NewTimer(time.Duration(waitMS) * time.Millisecond)
		defer deadline.Stop()
		gotData := false
		for {
			mp.mu.Lock()
			hasBuf := len(mp.buf) > 0
			closed := mp.closed
			mp.mu.Unlock()
			if closed {
				break
			}
			if hasBuf && gotData {
				break
			}
			if hasBuf {
				gotData = true
				// Brief settle window to coalesce bursty terminal output.
				select {
				case <-ctx.Done():
					goto doneWait
				case <-deadline.C:
					goto doneWait
				case <-time.After(40 * time.Millisecond):
					goto doneWait
				}
			}
			select {
			case <-ctx.Done():
				goto doneWait
			case <-deadline.C:
				goto doneWait
			case <-mp.notify:
			}
		}
	}
doneWait:
	out, closed := mp.drain()
	return result{
		"pty_id":  mp.id,
		"output":  out,
		"running": mp.running(),
		"closed":  closed,
	}, nil
}

func (e *Engine) handlePTYClose(data json.RawMessage) (any, error) {
	var req struct {
		Host  string `json:"host"`
		PTYID string `json:"pty_id"`
	}
	if err := decodeStrict(data, &req); err != nil || req.PTYID == "" {
		return nil, protocol.ErrParams
	}
	e.mu.Lock()
	mp, ok := e.ptys[req.PTYID]
	if ok {
		delete(e.ptys, req.PTYID)
	}
	e.mu.Unlock()
	if !ok {
		return nil, protocol.ErrNotFound
	}
	mp.close()
	return result{"ok": true}, nil
}
