// Package audit provides a lightweight, human-readable JSONL/CSV audit journal.
// Request payloads, tokens, mesh secrets, and connection codes are never logged,
// and write failures emit diagnostics without blocking business operations.
package audit

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"octact/core/internal/statusdiag"
)

// Direction identifies the trust boundary of an audited event.
type Direction string

const (
	DirectionLocal    Direction = "local"
	DirectionInbound  Direction = "inbound"
	DirectionOutbound Direction = "outbound"
)

// Event contains only sanitized operation metadata. Request and response payloads are never logged.
type Event struct {
	TS        time.Time `json:"ts"`
	ID        string    `json:"id"`
	Direction Direction `json:"direction"`
	Source    string    `json:"source"`
	Host      string    `json:"host"`
	Action    string    `json:"action"`
	Summary   string    `json:"summary"`
	Duration  int64     `json:"duration_ms"`
	Status    string    `json:"status"`
	ErrorCode string    `json:"error_code"`
}

type Filter struct {
	OnlyFailures bool      `json:"only_failures"`
	HideProbes   bool      `json:"hide_probes"`
	Host         string    `json:"host"`
	Direction    Direction `json:"direction"`
	Action       string    `json:"action"`
	Since        time.Time `json:"since"`
	Until        time.Time `json:"until"`
	Query        string    `json:"query"`
	Limit        int       `json:"limit"`
}

type Journal struct {
	mu     sync.Mutex
	dir    string
	now    func() time.Time
	rotate int64
	day    string
	diag   io.Writer
}

func NewJournal(dir string) *Journal {
	return &Journal{dir: filepath.Join(dir, "audit"), now: time.Now, rotate: 10 << 20, diag: os.Stderr}
}

var journalName = regexp.MustCompile(`^audit-(\d{4}-\d\d-\d\d)(?:\.\d{20})?\.jsonl$`)
var codeName = regexp.MustCompile("^ERR_[A-Z_]{1,32}$")
var hostID = regexp.MustCompile("^[a-f0-9]{64}$")

var summaries = map[string]string{
	"host_status":        "查看主机状态",
	"hosts_list":         "列出主机",
	"hosts_add":          "添加或更新主机",
	"hosts_delete":       "删除主机",
	"connection_code":    "生成连接码",
	"reset_token":        "重置访问令牌",
	"hosts_update":       "更新主机记录",
	"mesh_credentials":   "查看组网凭据",
	"settings":           "读取设置",
	"settings_update":    "更新设置",
	"audit_query":        "查询审计记录",
	"audit_export":       "导出审计记录",
	"integration_status": "查看集成状态",
	"setup_apply":        "安装客户端接入",
	"setup_remove":       "移除客户端接入",
	"mcp":                "调用 MCP",
	"shutdown":           "关闭节点",
	"exec":               "执行命令",
	"fs_list":            "列出目录",
	"fs_read":            "读取文件",
	"fs_write":           "写入文件",
	"fs_transfer":        "跨机文件传输",
	"log_tail":           "查看日志尾部",
	"process_list":       "列出进程",
	"process_start":      "启动后台进程",
	"process_kill":       "终止进程",
	"pty_open":           "打开交互终端",
	"pty_io":             "终端交互读写",
	"pty_close":          "关闭交互终端",
	"tunnel_open":        "建立端口转发",
	"tunnel_list":        "列出端口转发",
	"tunnel_close":       "关闭端口转发",
	"gui_windows":        "枚举桌面窗口",
	"gui_snapshot":       "获取窗口控件树",
	"gui_ocr":            "离线识别窗口文字",
	"gui_capture":        "截取图形画面",
	"gui_wait":           "等待图形界面条件",
	"gui_act":            "执行桌面交互",
}

func (j *Journal) Record(direction Direction, source, host, action string, elapsed time.Duration, code string) {
	j.RecordTimed(nil, direction, source, host, action, elapsed, code)
}

func (j *Journal) RecordTimed(t *statusdiag.Trace, direction Direction, source, host, action string, elapsed time.Duration, code string) {
	t.Mark("audit_wait")
	j.mu.Lock()
	t.Mark("audit_locked")
	defer j.mu.Unlock()
	// Accept enumerated metadata and public certificate fingerprints only.
	if direction != DirectionLocal && direction != DirectionInbound && direction != DirectionOutbound {
		direction = DirectionLocal
	}
	if source != "cli" && source != "ui" && source != "mcp" && !(strings.HasPrefix(source, "remote:") && hostID.MatchString(strings.TrimPrefix(source, "remote:"))) {
		source = "remote:unknown"
	}
	if host != "local" && !hostID.MatchString(host) {
		host = "unknown"
	}
	summary, ok := summaries[action]
	if !ok {
		action = "unknown"
		summary = "未知操作"
	}
	var id [16]byte
	rand.Read(id[:])
	event := Event{
		TS:        j.now().UTC(),
		ID:        hex.EncodeToString(id[:]),
		Direction: direction,
		Source:    source,
		Host:      host,
		Action:    action,
		Summary:   summary,
		Duration:  elapsed.Milliseconds(),
		Status:    "ok",
	}
	if code != "" {
		event.Status = "error"
		if !codeName.MatchString(code) {
			code = "ERR_INTERNAL"
		}
		event.ErrorCode = code
	}
	t.Mark("append")
	err := j.append(event)
	t.Result("appended", err)
	if err != nil {
		fmt.Fprintln(j.diag, "Octact: audit write failed")
	}
}

func (j *Journal) append(event Event) error {
	if err := os.MkdirAll(j.dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(j.dir)
	if err != nil || !info.IsDir() {
		return os.ErrPermission
	}
	date := event.TS.Format(time.DateOnly)
	if date != j.day {
		files, e := os.ReadDir(j.dir)
		if e != nil {
			return e
		}
		cutoff := event.TS.AddDate(0, 0, -29).Format(time.DateOnly)
		for _, file := range files {
			m := journalName.FindStringSubmatch(file.Name())
			if m != nil && m[1] < cutoff && file.Type().IsRegular() {
				if e = os.Remove(filepath.Join(j.dir, file.Name())); e != nil {
					fmt.Fprintln(j.diag, "Octact: audit retention failed")
				}
			}
		}
		j.day = date
	}
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	path := filepath.Join(j.dir, "audit-"+date+".jsonl")
	st, err := os.Lstat(path)
	if err == nil {
		if !st.Mode().IsRegular() {
			return os.ErrPermission
		}
		if st.Size()+int64(len(data)+1) > j.rotate {
			base := strings.TrimSuffix(path, ".jsonl")
			for n := event.TS.UnixNano(); ; n++ {
				target := fmt.Sprintf("%s.%020d.jsonl", base, n)
				if _, err = os.Lstat(target); errors.Is(err, os.ErrNotExist) {
					if e := os.Rename(path, target); e != nil {
						return e
					}
					break
				} else if err != nil {
					return err
				}
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, e := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(append(data, '\n'))
	return errors.Join(e, f.Close())
}

func (j *Journal) Query(q Filter) ([]Event, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if q.Limit == 0 {
		q.Limit = 100
	}
	if q.Limit < 1 || q.Limit > 2000 || !q.Until.IsZero() && q.Since.After(q.Until) {
		return nil, errors.New("ERR_INVALID_FILTER")
	}
	out := []Event{}
	info, err := os.Lstat(j.dir)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil || !info.IsDir() {
		return nil, os.ErrPermission
	}
	files, err := os.ReadDir(j.dir)
	if err != nil {
		return nil, err
	}
	// Reverse lexical order puts the current file before the numbered rotations.
	slices.Reverse(files)
	needle := strings.ToLower(q.Query)
	for _, file := range files {
		if !journalName.MatchString(file.Name()) || !file.Type().IsRegular() {
			continue
		}
		f, e := os.Open(filepath.Join(j.dir, file.Name()))
		if e != nil {
			return nil, e
		}
		scan := bufio.NewScanner(f)
		buf := make([]Event, q.Limit-len(out))
		n := 0
		for scan.Scan() {
			var r Event
			if json.Unmarshal(scan.Bytes(), &r) != nil {
				f.Close()
				return nil, errors.New("ERR_AUDIT_CORRUPT")
			}
			if q.OnlyFailures && r.Status == "ok" || q.HideProbes && (r.Action == "host_status" || r.Action == "hosts_list") {
				continue
			}
			if q.Host != "" && q.Host != r.Host || q.Direction != "" && q.Direction != r.Direction || q.Action != "" && q.Action != r.Action || r.TS.Before(q.Since) || !q.Until.IsZero() && r.TS.After(q.Until) || needle != "" && !strings.Contains(strings.ToLower(scan.Text()), needle) {
				continue
			}
			buf[n%len(buf)] = r
			n++
		}
		if e = errors.Join(scan.Err(), f.Close()); e != nil {
			return nil, e
		}
		for k := 0; k < min(n, len(buf)); k++ {
			out = append(out, buf[(n-1-k)%len(buf)])
		}
		if len(out) == q.Limit {
			break
		}
	}
	return out, nil
}

func (j *Journal) Export(q Filter, format string) (string, error) {
	events, e := j.Query(q)
	if e != nil {
		return "", e
	}
	var b bytes.Buffer
	switch format {
	case "jsonl":
		enc := json.NewEncoder(&b)
		for _, r := range events {
			if e = enc.Encode(r); e != nil {
				return "", e
			}
		}
	case "csv":
		w := csv.NewWriter(&b)
		_ = w.Write([]string{"ts", "id", "direction", "source", "host", "action", "summary", "duration_ms", "status", "error_code"})
		for _, r := range events {
			row := []string{r.TS.Format(time.RFC3339Nano), r.ID, string(r.Direction), r.Source, r.Host, r.Action, r.Summary, strconv.FormatInt(r.Duration, 10), r.Status, r.ErrorCode}
			for i, value := range row {
				if value != "" && strings.ContainsAny(value[:1], "=+-@\t\r") {
					row[i] = "'" + value
				}
			}
			if e = w.Write(row); e != nil {
				return "", e
			}
		}
		w.Flush()
		if e = w.Error(); e != nil {
			return "", e
		}
	default:
		return "", errors.New("ERR_INVALID_FORMAT")
	}
	return b.String(), nil
}
