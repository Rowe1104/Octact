package node

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"octact/core/internal/audit"
	"octact/core/internal/config"
	"octact/core/internal/protocol"
)

const (
	maxFSListEntries = 5000
	defaultFSReadMax = 256 << 10
	maxFSReadMax     = 4 << 20
	maxLogTailScan   = 4 << 20
)

type fsEntry struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	IsDir   bool      `json:"is_dir"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mod_time"`
	Mode    string    `json:"mode"`
}

func (e *Engine) handleFSList(data json.RawMessage) (any, error) {
	var req struct {
		Host      string `json:"host"`
		Path      string `json:"path"`
		Recursive bool   `json:"recursive"`
		MaxDepth  int    `json:"max_depth"`
	}
	if err := decodeStrict(data, &req); err != nil || req.Path == "" {
		return nil, protocol.ErrParams
	}
	target := filepath.Clean(req.Path)
	info, err := os.Stat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, protocol.ErrNotFound
		}
		return nil, protocol.ErrIO
	}
	if !info.IsDir() {
		return result{
			"path": target,
			"entries": []fsEntry{{
				Name:    info.Name(),
				Path:    target,
				IsDir:   false,
				Size:    info.Size(),
				ModTime: info.ModTime().UTC(),
				Mode:    info.Mode().String(),
			}},
			"truncated": false,
		}, nil
	}
	maxDepth := req.MaxDepth
	if req.Recursive && maxDepth <= 0 {
		maxDepth = 3
	}
	if !req.Recursive {
		maxDepth = 1
	}
	entries := []fsEntry{}
	truncated := false
	var walk func(dir string, depth int) error
	walk = func(dir string, depth int) error {
		items, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, item := range items {
			if len(entries) >= maxFSListEntries {
				truncated = true
				return nil
			}
			full := filepath.Join(dir, item.Name())
			st, err := item.Info()
			if err != nil {
				continue
			}
			entries = append(entries, fsEntry{
				Name:    item.Name(),
				Path:    full,
				IsDir:   item.IsDir(),
				Size:    st.Size(),
				ModTime: st.ModTime().UTC(),
				Mode:    st.Mode().String(),
			})
			if item.IsDir() && depth < maxDepth && (st.Mode()&os.ModeSymlink) == 0 {
				if err := walk(full, depth+1); err != nil {
					return err
				}
				if truncated {
					return nil
				}
			}
		}
		return nil
	}
	if err := walk(target, 1); err != nil {
		return nil, protocol.ErrIO
	}
	return result{"path": target, "entries": entries, "truncated": truncated}, nil
}

func (e *Engine) handleFSRead(data json.RawMessage) (any, error) {
	var req struct {
		Host      string `json:"host"`
		Path      string `json:"path"`
		StartLine int    `json:"start_line"`
		EndLine   int    `json:"end_line"`
		Offset    int64  `json:"offset"`
		Limit     int    `json:"limit"`
	}
	if err := decodeStrict(data, &req); err != nil || req.Path == "" || req.Offset < 0 || req.StartLine < 0 || req.EndLine < 0 {
		return nil, protocol.ErrParams
	}
	if req.EndLine > 0 && req.StartLine > req.EndLine {
		return nil, protocol.ErrParams
	}
	target := filepath.Clean(req.Path)
	f, err := os.Open(target)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, protocol.ErrNotFound
		}
		return nil, protocol.ErrIO
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return nil, protocol.ErrParams
	}
	limit := req.Limit
	if limit <= 0 {
		limit = defaultFSReadMax
	}
	if limit > maxFSReadMax {
		limit = maxFSReadMax
	}

	// Line-range mode.
	if req.StartLine > 0 || req.EndLine > 0 {
		startLine := max(1, req.StartLine)
		raw, err := io.ReadAll(io.LimitReader(f, maxFSReadMax+1))
		if err != nil {
			return nil, protocol.ErrIO
		}
		truncated := len(raw) > maxFSReadMax
		if truncated {
			raw = raw[:maxFSReadMax]
		}
		text := protocol.DecodeConsole(raw)
		allLines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
		total := len(allLines)
		endLine := req.EndLine
		if endLine <= 0 || endLine > total {
			endLine = total
		}
		var out strings.Builder
		actualEnd := startLine - 1
		hasLine := false
		for i := startLine; i <= endLine && i <= total; i++ {
			line := allLines[i-1]
			sep := 0
			if hasLine {
				sep = 1
			}
			if out.Len()+len(line)+sep > limit {
				truncated = true
				break
			}
			if hasLine {
				out.WriteByte('\n')
			}
			out.WriteString(line)
			hasLine = true
			actualEnd = i
		}
		return result{
			"path":        target,
			"content":     out.String(),
			"size":        info.Size(),
			"total_lines": total,
			"start_line":  startLine,
			"end_line":    actualEnd,
			"truncated":   truncated,
		}, nil
	}

	// Byte-range mode.
	if req.Offset > 0 {
		if _, err := f.Seek(req.Offset, io.SeekStart); err != nil {
			return nil, protocol.ErrIO
		}
	}
	buf, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, protocol.ErrIO
	}
	truncated := len(buf) > limit
	if truncated {
		buf = buf[:limit]
	}
	return result{
		"path":      target,
		"content":   protocol.DecodeConsole(buf),
		"size":      info.Size(),
		"offset":    req.Offset,
		"truncated": truncated,
	}, nil
}

func (e *Engine) handleFSWrite(data json.RawMessage) (any, error) {
	var req struct {
		Host    string `json:"host"`
		Path    string `json:"path"`
		Content string `json:"content"`
		Mode    string `json:"mode"`
		Mkdir   bool   `json:"mkdir"`
	}
	if err := decodeStrict(data, &req); err != nil || req.Path == "" {
		return nil, protocol.ErrParams
	}
	mode := req.Mode
	if mode == "" {
		mode = "overwrite"
	}
	if mode != "overwrite" && mode != "append" {
		return nil, protocol.ErrParams
	}
	target := filepath.Clean(req.Path)
	if req.Mkdir {
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return nil, protocol.ErrIO
		}
	}
	raw := []byte(req.Content)
	if mode == "append" {
		f, err := os.OpenFile(target, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			return nil, protocol.ErrIO
		}
		n, err := f.Write(raw)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return nil, protocol.ErrIO
		}
		return result{"path": target, "bytes_written": n, "mode": mode}, nil
	}
	perm := fs.FileMode(0o644)
	if st, statErr := os.Stat(target); statErr == nil && st.Mode().IsRegular() {
		perm = safeFileMode(int64(st.Mode().Perm()))
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".octact-write-*")
	if err != nil {
		return nil, protocol.ErrIO
	}
	tmpName := tmp.Name()
	n, err := tmp.Write(raw)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = chmodFile(tmpName, perm)
	}
	if err != nil {
		_ = os.Remove(tmpName)
		return nil, protocol.ErrIO
	}
	if err := e.native.Replace(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return nil, protocol.ErrIO
	}
	return result{"path": target, "bytes_written": n, "mode": mode}, nil
}

func detectBOM(header []byte) (encoding string, bomLen int) {
	switch {
	case len(header) >= 3 && header[0] == 0xef && header[1] == 0xbb && header[2] == 0xbf:
		return "utf8", 3
	case len(header) >= 2 && header[0] == 0xff && header[1] == 0xfe:
		return "utf16le", 2
	case len(header) >= 2 && header[0] == 0xfe && header[1] == 0xff:
		return "utf16be", 2
	default:
		return "", 0
	}
}

func decodeUTF16Lossless(raw []byte, littleEndian, dropLeadingLowSurrogate bool) string {
	if len(raw)%2 != 0 {
		raw = raw[:len(raw)-1]
	}
	if len(raw) == 0 {
		return ""
	}
	readU16 := func(b []byte) uint16 {
		if littleEndian {
			return binary.LittleEndian.Uint16(b)
		}
		return binary.BigEndian.Uint16(b)
	}
	if dropLeadingLowSurrogate && len(raw) >= 2 {
		if u := readU16(raw[:2]); u >= 0xDC00 && u <= 0xDFFF {
			raw = raw[2:]
		}
	}
	if len(raw) == 0 {
		return ""
	}
	encName := "utf16be"
	if littleEndian {
		encName = "utf16le"
	}
	if dec, err := protocol.NewTextDecoder(encName); err == nil {
		if out, err := dec.Push(raw, true); err == nil {
			return string(out)
		}
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i+1 < len(raw); i += 2 {
		u := readU16(raw[i : i+2])
		if u >= 0xD800 && u <= 0xDBFF {
			if i+3 < len(raw) {
				u2 := readU16(raw[i+2 : i+4])
				if u2 >= 0xDC00 && u2 <= 0xDFFF {
					b.WriteRune(utf16.DecodeRune(rune(u), rune(u2)))
					i += 2
					continue
				}
			}
			fmt.Fprintf(&b, `\u%04x`, u)
			continue
		}
		if u >= 0xDC00 && u <= 0xDFFF {
			fmt.Fprintf(&b, `\u%04x`, u)
			continue
		}
		b.WriteRune(rune(u))
	}
	return b.String()
}

func (e *Engine) handleLogTail(data json.RawMessage) (any, error) {
	var req struct {
		Host    string `json:"host"`
		Path    string `json:"path"`
		Lines   int    `json:"lines"`
		Pattern string `json:"pattern"`
		Regex   bool   `json:"regex"`
	}
	if err := decodeStrict(data, &req); err != nil || req.Path == "" {
		return nil, protocol.ErrParams
	}
	limit := req.Lines
	if limit <= 0 {
		limit = 100
	}
	if limit > 5000 {
		limit = 5000
	}
	var re *regexp.Regexp
	if req.Pattern != "" && req.Regex {
		var err error
		re, err = regexp.Compile(req.Pattern)
		if err != nil {
			return nil, protocol.ErrParams
		}
	}
	target := filepath.Clean(req.Path)
	f, err := os.Open(target)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, protocol.ErrNotFound
		}
		return nil, protocol.ErrIO
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return nil, protocol.ErrParams
	}
	var head [3]byte
	hn, _ := io.ReadFull(f, head[:])
	encName, bomLen := detectBOM(head[:hn])

	truncated := false
	offset := int64(bomLen)
	if info.Size() > maxLogTailScan {
		offset = info.Size() - maxLogTailScan
		if offset < int64(bomLen) {
			offset = int64(bomLen)
		}
		if encName == "utf16le" || encName == "utf16be" {
			if (offset-int64(bomLen))%2 != 0 {
				offset++
			}
		}
		truncated = true
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, protocol.ErrIO
	}

	ring := make([]string, limit)
	count := 0
	pushLine := func(line string) {
		if req.Pattern != "" {
			if re != nil {
				if !re.MatchString(line) {
					return
				}
			} else if !strings.Contains(line, req.Pattern) {
				return
			}
		}
		ring[count%limit] = line
		count++
	}

	if encName == "utf16le" || encName == "utf16be" {
		raw, err := io.ReadAll(io.LimitReader(f, maxLogTailScan))
		if err != nil {
			return nil, protocol.ErrIO
		}
		text := decodeUTF16Lossless(raw, encName == "utf16le", truncated)
		text = strings.ReplaceAll(text, "\r\n", "\n")
		if truncated {
			if idx := strings.IndexByte(text, '\n'); idx >= 0 {
				text = text[idx+1:]
			} else {
				text = ""
			}
		}
		text = strings.TrimSuffix(text, "\n")
		if text != "" {
			for _, line := range strings.Split(text, "\n") {
				pushLine(line)
			}
		}
	} else {
		scan := bufio.NewScanner(f)
		scan.Buffer(make([]byte, 64<<10), 1<<20)
		if truncated {
			// Discard partial first line after seek.
			scan.Scan()
		}
		for scan.Scan() {
			rawLine := bytes.TrimSuffix(scan.Bytes(), []byte{'\r'})
			pushLine(protocol.DecodeConsole(rawLine))
		}
		if err := scan.Err(); err != nil {
			return nil, protocol.ErrIO
		}
	}
	out := make([]string, 0, min(count, limit))
	start := 0
	if count > limit {
		start = count - limit
	}
	for i := start; i < count; i++ {
		out = append(out, ring[i%limit])
	}
	return result{"path": target, "lines": out, "matched": count, "truncated": truncated}, nil
}

// Streaming tar helpers for fs_transfer (supports single file & recursive directory).

const tarCompleteMarker = "/.octact-transfer-complete"

var (
	chmodFile    = os.Chmod
	evalSymlinks = filepath.EvalSymlinks
)

type transferStats struct {
	Sync  *syncStats `json:"-"`
	Files int        `json:"files"`
	Bytes int64      `json:"bytes"`
	IsDir bool       `json:"is_dir"`
}

func safeFileMode(hdrMode int64) fs.FileMode {
	mode := fs.FileMode(hdrMode) & 0o777
	if mode == 0 {
		return 0o644
	}
	return mode
}

func safeDirMode(hdrMode int64) fs.FileMode {
	mode := fs.FileMode(hdrMode) & 0o777
	if mode == 0 {
		return 0o755
	}
	return mode | 0o700
}

const transferDigest = "OCTACT.sha256"

func writeTarCompleteMarker(tw *tar.Writer, digest []byte) error {
	var pax map[string]string
	if len(digest) > 0 {
		pax = map[string]string{transferDigest: hex.EncodeToString(digest)}
	}
	return tw.WriteHeader(&tar.Header{
		PAXRecords: pax,
		Name:       tarCompleteMarker,
		Mode:       0o644,
		Size:       0,
		Typeflag:   tar.TypeReg,
	})
}

func isTarCompleteMarker(hdr *tar.Header) bool {
	return hdr != nil && hdr.Name == tarCompleteMarker && hdr.Typeflag == tar.TypeReg && hdr.Size == 0
}

func writeTarSource(srcPath string, w io.Writer) (transferStats, error) {
	srcPath = filepath.Clean(srcPath)
	info, err := os.Stat(srcPath)
	if err != nil {
		if os.IsNotExist(err) {
			return transferStats{}, protocol.ErrNotFound
		}
		return transferStats{}, protocol.ErrIO
	}
	tw := tar.NewWriter(w)
	digest := sha256.New()
	stats := transferStats{IsDir: info.IsDir()}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return stats, protocol.ErrIO
		}
		f, err := os.Open(srcPath)
		if err != nil {
			return stats, protocol.ErrIO
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			_ = f.Close()
			return stats, protocol.ErrIO
		}
		hdr.Name = filepath.Base(srcPath)
		if err := tw.WriteHeader(hdr); err != nil {
			_ = f.Close()
			return stats, protocol.ErrIO
		}
		n, err := io.Copy(io.MultiWriter(tw, digest), f)
		if closeErr := f.Close(); err != nil || closeErr != nil || n != hdr.Size {
			return stats, protocol.ErrIO
		}
		stats.Files = 1
		stats.Bytes = n
		if err := writeTarCompleteMarker(tw, digest.Sum(nil)); err != nil {
			return stats, protocol.ErrIO
		}
		if err := tw.Close(); err != nil {
			return stats, protocol.ErrIO
		}
		return stats, nil
	}
	walkRoot := srcPath
	if resolved, err := evalSymlinks(srcPath); err == nil {
		walkRoot = resolved
	}
	err = filepath.WalkDir(walkRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(walkRoot, p)
		if err != nil || rel == "." {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		if !st.IsDir() && !st.Mode().IsRegular() {
			return protocol.ErrIO
		}
		hdr, err := tar.FileInfoHeader(st, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		if d.IsDir() {
			hdr.Name += "/"
			return tw.WriteHeader(hdr)
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		if err := tw.WriteHeader(hdr); err != nil {
			_ = f.Close()
			return err
		}
		n, err := io.Copy(io.MultiWriter(tw, digest), f)
		if closeErr := f.Close(); err != nil || closeErr != nil || n != hdr.Size {
			return err
		}
		stats.Files++
		stats.Bytes += n
		return nil
	})
	if err != nil {
		return stats, protocol.ErrIO
	}
	if err := writeTarCompleteMarker(tw, digest.Sum(nil)); err != nil {
		return stats, protocol.ErrIO
	}
	if err := tw.Close(); err != nil {
		return stats, protocol.ErrIO
	}
	return stats, nil
}

func safeRelPath(name string) (string, error) {
	cleaned := filepath.Clean(filepath.FromSlash(name))
	if cleaned == "." || cleaned == "" || filepath.IsAbs(cleaned) || strings.HasPrefix(cleaned, "..") || strings.Contains(cleaned, string(filepath.Separator)+".."+string(filepath.Separator)) {
		return "", protocol.ErrParams
	}
	return cleaned, nil
}

func validateLocalTransferTarget(srcPath, dstPath string, srcInfo fs.FileInfo) error {
	srcClean := filepath.Clean(srcPath)
	dstClean := filepath.Clean(dstPath)
	if !srcInfo.IsDir() {
		if dstInfo, err := os.Stat(dstClean); err == nil {
			if dstInfo.IsDir() {
				actualDst := filepath.Join(dstClean, filepath.Base(srcClean))
				if targetInfo, err := os.Stat(actualDst); err == nil && os.SameFile(srcInfo, targetInfo) {
					return protocol.ErrParams
				}
			} else if os.SameFile(srcInfo, dstInfo) {
				return protocol.ErrParams
			}
		}
		return nil
	}
	absDst, err := filepath.Abs(dstClean)
	if err != nil {
		return protocol.ErrParams
	}
	// Find the deepest existing ancestor of dstPath, resolve any symlinks in it,
	// and check every ancestor of that real path against srcInfo.
	existing := absDst
	for {
		if _, err := os.Stat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return nil
		}
		existing = parent
	}
	cur := existing
	if resolved, err := evalSymlinks(existing); err == nil {
		cur = resolved
	}
	for {
		if st, err := os.Stat(cur); err == nil && os.SameFile(srcInfo, st) {
			return protocol.ErrParams
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return nil
}

// Closing admission under the engine lock makes Wait safe during shutdown.
func (e *Engine) beginTransfer() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closing {
		return false
	}
	e.transfers.Add(1)
	return true
}

func (e *Engine) handleStreamFS(w http.ResponseWriter, r *http.Request) {
	if !e.beginTransfer() {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer e.transfers.Done()
	start := time.Now()
	source := e.peerSource(r)
	code := ""
	defer func() {
		e.log.Record(audit.DirectionInbound, source, "local", "fs_transfer", time.Since(start), code)
		if code == "" {
			e.incomingSuccess(r, "fs_transfer", nil)
		}
	}()
	p := r.URL.Query().Get("path")
	if p == "" {
		code = "ERR_INVALID_PARAMS"
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	defer e.inbound.startTransfer(r)()
	controller := http.NewResponseController(w)
	parent := r.Context()
	if r.Method == "GET" {
		// A peer can half-close the request while still reading the response.
		// net/http cancels the request context then, but a blocked Write may
		// outlive it. Keep the idle deadline armed until the handler returns.
		parent = context.WithoutCancel(parent)
	}
	ctx, watch := watchTransfer(parent, transferIdle, func() {
		// Closing a context alone cannot interrupt a server-side body Read.
		if r.Method == "GET" {
			_ = controller.SetWriteDeadline(time.Now())
			// A pending TLS write may outlive the deadline on Windows.
			// Only abort this expired HTTP/1 response, never the shared mesh.
			if c, ok := parent.Value(peerConnKey{}).(io.Closer); ok && r.ProtoMajor == 1 {
				_ = c.Close()
			}
		} else {
			_ = controller.SetReadDeadline(time.Now())
		}
	})
	defer watch.stop()
	if r.Method == "GET" {
		info, err := os.Stat(filepath.Clean(p))
		if err != nil {
			if os.IsNotExist(err) {
				code = "ERR_NOT_FOUND"
				w.WriteHeader(http.StatusNotFound)
			} else {
				code = "ERR_IO"
				w.WriteHeader(http.StatusBadRequest)
			}
			return
		}
		kind := "file"
		if info.IsDir() {
			kind = "dir"
		}
		w.Header().Set("Content-Type", "application/x-tar")
		w.Header().Set("X-Octact-Transfer-Kind", kind)
		w.WriteHeader(http.StatusOK)
		if _, err := writeTarSource(p, watchedWriter{w, watch}); err != nil {
			code = err.Error()
			if context.Cause(ctx) == protocol.ErrTimeout {
				code = protocol.ErrTimeout.Error()
			}
		}
		return
	}
	// PUT /v2/stream/fs?path=...&kind=file|dir
	isDir := r.URL.Query().Get("kind") == "dir"
	stats, err := receiveTar(ctx, p, isDir, watchedBody{r.Body, watch})
	if err != nil && context.Cause(ctx) == protocol.ErrTimeout {
		err = protocol.ErrTimeout
		w.Header().Set("Connection", "close")
	}
	if err != nil {
		code = err.Error()
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error_code": code})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(stats)
}

func (e *Engine) openRemoteFSReader(ctx context.Context, h config.Host, remotePath string, mode *string) (*downloadSample, bool, error) {
	pc := e.getPeerClient(h)
	u := "https://" + h.LANAddr + "/v2/stream/fs?path=" + url.QueryEscape(remotePath)
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, false, errOffline
	}
	req.Header.Set("Authorization", "Bearer "+h.Token)
	setPeerHeaders(req, e.store.Settings())
	start := time.Now()
	res, path, err := pc.roundTrip(req, download)
	if errors.Is(err, errAuth) {
		return nil, false, errAuth
	}
	if err != nil {
		return nil, false, errOffline
	}
	if res.StatusCode == http.StatusUnauthorized {
		res.Body.Close()
		return nil, false, errAuth
	}
	if res.StatusCode == http.StatusNotFound {
		res.Body.Close()
		return nil, false, protocol.ErrNotFound
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, false, protocol.ErrIO
	}
	if e.files != nil && res.Header.Get("X-Octact-Transfer-Kind") != "file" {
		res.Body.Close()
		return nil, false, protocol.ErrParams
	}
	*mode = path.String()
	return &downloadSample{ReadCloser: res.Body, pc: pc, path: path, start: start, ctx: ctx}, res.Header.Get("X-Octact-Transfer-Kind") == "dir", nil
}

func (e *Engine) pushRemoteFSStream(ctx context.Context, h config.Host, remotePath string, isDir bool, body io.Reader, mode *string) (transferStats, error) {
	pc := e.getPeerClient(h)
	kind := "file"
	if isDir {
		kind = "dir"
	}
	u := "https://" + h.LANAddr + "/v2/stream/fs?path=" + url.QueryEscape(remotePath) + "&kind=" + kind
	req, err := http.NewRequestWithContext(ctx, "PUT", u, body)
	if err != nil {
		return transferStats{}, errOffline
	}
	req.Header.Set("Content-Type", "application/x-tar")
	req.Header.Set("Authorization", "Bearer "+h.Token)
	setPeerHeaders(req, e.store.Settings())
	start := time.Now()
	res, path, err := pc.roundTrip(req, upload)
	if errors.Is(err, errAuth) {
		return transferStats{}, errAuth
	}
	if err != nil {
		return transferStats{}, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return transferStats{}, errAuth
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 16384))
	if err != nil {
		pc.failed(path, upload, false)
		return transferStats{}, protocol.ErrOutcomeUnknown
	}
	if res.StatusCode != http.StatusOK {
		var errBody struct {
			Code string `json:"error_code"`
		}
		if json.Unmarshal(data, &errBody) == nil && strings.HasPrefix(errBody.Code, "ERR_") {
			if errBody.Code == protocol.ErrTimeout.Error() {
				pc.failed(path, upload, false)
				return transferStats{}, protocol.ErrTimeout
			}
			return transferStats{}, errors.New(errBody.Code)
		}
		return transferStats{}, protocol.ErrIO
	}
	var stats transferStats
	if e.files != nil {
		receipt, err := protocol.ParseObject(data)
		if err != nil || len(receipt) != 3 || receipt["bytes"] == nil || receipt["is_dir"] != false || receipt["files"] != json.Number("1") {
			return transferStats{}, protocol.ErrOutcomeUnknown
		}
	}
	if json.Unmarshal(data, &stats) != nil || stats.Bytes < 0 || stats.Files < 0 || stats.IsDir != isDir || !isDir && stats.Files != 1 {
		pc.failed(path, upload, false)
		return transferStats{}, protocol.ErrOutcomeUnknown
	}
	*mode = path.String()
	pc.success(path, upload, time.Since(start), stats.Bytes)
	return stats, nil
}

// writeTarSource normalizes both source and pipe errors to ERR_IO. Remember
// a downstream close separately so it cannot hide a dial or TLS failure.
type uploadPipe struct {
	*io.PipeWriter
	broken bool
}

func (p *uploadPipe) Write(b []byte) (int, error) {
	n, err := p.PipeWriter.Write(b)
	if err != nil {
		p.broken = true
	}
	return n, err
}

func (e *Engine) handleFSTransfer(ctx context.Context, data json.RawMessage) (resultValue any, targetID string, resultErr error) {
	if !e.beginTransfer() {
		return nil, "", protocol.ErrCancelled
	}
	defer e.transfers.Done()
	if e.ctx != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		detach := context.AfterFunc(e.ctx, cancel)
		defer detach()
	}
	if e.files != nil {
		return e.transferLANFile(ctx, data)
	}
	var req struct {
		FromHost string `json:"from_host"`
		FromPath string `json:"from_path"`
		ToHost   string `json:"to_host"`
		ToPath   string `json:"to_path"`
	}
	if err := decodeStrict(data, &req); err != nil || req.FromPath == "" || req.ToPath == "" {
		return nil, "", protocol.ErrParams
	}
	srcHost, srcLocal, err := e.resolveHost(req.FromHost)
	if err != nil {
		return nil, "", err
	}
	dstHost, dstLocal, err := e.resolveHost(req.ToHost)
	if err != nil {
		return nil, "", err
	}
	auditHost := ""
	if !dstLocal {
		auditHost = dstHost.NodeID
	} else if !srcLocal {
		auditHost = srcHost.NodeID
	}

	var stats transferStats
	var fromMode, toMode string
	var watch *transferWatch
	if !srcLocal || !dstLocal {
		ctx, watch = watchTransfer(ctx, transferIdle, nil)
		defer func() {
			watch.stop()
			if resultErr != nil && context.Cause(ctx) == protocol.ErrTimeout {
				resultErr = protocol.ErrTimeout
			}
		}()
	}
	switch {
	case srcLocal && dstLocal:
		info, err := os.Stat(filepath.Clean(req.FromPath))
		if err != nil {
			if os.IsNotExist(err) {
				return nil, auditHost, protocol.ErrNotFound
			}
			return nil, auditHost, protocol.ErrIO
		}
		if err := validateLocalTransferTarget(req.FromPath, req.ToPath, info); err != nil {
			return nil, auditHost, err
		}
		pr, pw := io.Pipe()
		writeDone := make(chan error, 1)
		go func() {
			_, werr := writeTarSource(req.FromPath, pw)
			_ = pw.CloseWithError(werr)
			writeDone <- werr
		}()
		stats, err = receiveTar(ctx, req.ToPath, info.IsDir(), pr)
		_ = pr.Close()
		writeErr := <-writeDone
		if err != nil {
			return nil, auditHost, err
		}
		if writeErr != nil {
			return nil, auditHost, writeErr
		}

	case srcLocal && !dstLocal:
		info, err := os.Stat(filepath.Clean(req.FromPath))
		if err != nil {
			if os.IsNotExist(err) {
				return nil, auditHost, protocol.ErrNotFound
			}
			return nil, auditHost, protocol.ErrIO
		}
		if info.IsDir() || info.Mode().IsRegular() && info.Size() >= blockSize && info.Size() <= blockSize*maxBlocks {
			var used bool
			stats, toMode, used, err = e.blockTransfer(ctx, dstHost, upload, req.FromPath, req.ToPath, watch)
			if used {
				if err != nil {
					return nil, auditHost, err
				}
				break
			}
		}
		pr, pw := io.Pipe()
		writeDone := make(chan error, 1)
		go func() {
			out := uploadPipe{PipeWriter: pw}
			_, sourceErr := writeTarSource(req.FromPath, &out)
			if out.broken {
				sourceErr = nil
			}
			_ = pw.CloseWithError(sourceErr)
			writeDone <- sourceErr
		}()
		stats, err = e.pushRemoteFSStream(ctx, dstHost, req.ToPath, info.IsDir(), watchedBody{pr, watch}, &toMode)
		_ = pr.Close()
		if writeErr := <-writeDone; writeErr != nil {
			return nil, auditHost, writeErr
		}
		if err != nil {
			return nil, auditHost, err
		}

	case !srcLocal && dstLocal:
		var used bool
		stats, fromMode, used, err = e.blockTransfer(ctx, srcHost, download, req.FromPath, req.ToPath, watch)
		if used {
			if err != nil {
				return nil, auditHost, err
			}
			break
		}
		rc, isDir, err := e.openRemoteFSReader(ctx, srcHost, req.FromPath, &fromMode)
		if err != nil {
			return nil, auditHost, err
		}
		stats, err = receiveTar(ctx, req.ToPath, isDir, watchedBody{rc, watch})
		_ = rc.Close()
		if err != nil {
			return nil, auditHost, err
		}
		rc.accepted(stats.Bytes)

	case !srcLocal && !dstLocal:
		if srcHost.NodeID == dstHost.NodeID && filepath.Clean(req.FromPath) == filepath.Clean(req.ToPath) {
			return nil, auditHost, protocol.ErrParams
		}
		// Pure streaming relay: Remote A -> local pipe -> Remote B without full-file buffering.
		rc, isDir, err := e.openRemoteFSReader(ctx, srcHost, req.FromPath, &fromMode)
		if err != nil {
			return nil, auditHost, err
		}
		stats, err = e.pushRemoteFSStream(ctx, dstHost, req.ToPath, isDir, watchedBody{rc, watch}, &toMode)
		_ = rc.Close()
		if err != nil {
			return nil, auditHost, err
		}
		rc.accepted(stats.Bytes)
	}

	fromLabel := req.FromHost
	if fromLabel == "" {
		fromLabel = "local"
	}
	toLabel := req.ToHost
	if toLabel == "" {
		toLabel = "local"
	}
	if fromMode == "" {
		fromMode = "local"
	}
	if toMode == "" {
		toMode = "local"
	}
	reply := result{
		"from_connection": fromMode,
		"to_connection":   toMode,
		"from_host":       fromLabel,
		"from_path":       req.FromPath,
		"to_host":         toLabel,
		"to_path":         req.ToPath,
		"files":           stats.Files,
		"bytes":           stats.Bytes,
		"is_dir":          stats.IsDir,
	}
	if stats.Sync != nil {
		reply["transfer_protocol"] = "sync-1"
		reply["transferred_bytes"] = stats.Sync.Sent
		reply["reused_bytes"] = stats.Bytes - stats.Sync.Sent
		reply["resumed_bytes"] = stats.Sync.Resumed
		reply["payload_bytes"] = stats.Sync.Payload
	} else {
		reply["transfer_protocol"] = "legacy"
	}
	return reply, auditHost, nil
}
