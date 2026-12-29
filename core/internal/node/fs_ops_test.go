package node

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"octact/core/internal/config"
	"octact/core/internal/localapi"
	"octact/core/internal/protocol"
	"octact/core/ports"
)

func TestFSTransferPropagatesMidStreamSourceError(t *testing.T) {
	// Part 1: extractTarDest must reject archives closed cleanly without the completion marker.
	t.Run("missing_completion_marker_rejected", func(t *testing.T) {
		var dirBuf bytes.Buffer
		tw := tar.NewWriter(&dirBuf)
		payload := []byte("partial-content")
		if err := tw.WriteHeader(&tar.Header{Name: "a.txt", Mode: 0o644, Size: int64(len(payload)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(payload); err != nil {
			t.Fatal(err)
		}
		// Explicitly close tar writer WITHOUT writing tarCompleteMarker.
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := extractTarDest(filepath.Join(t.TempDir(), "dst-dir"), true, bytes.NewReader(dirBuf.Bytes())); err != protocol.ErrIO {
			t.Fatalf("expected ERR_IO for dir tar missing completion marker, got %v", err)
		}
		if _, err := extractTarDest(filepath.Join(t.TempDir(), "dst-file.txt"), false, bytes.NewReader(dirBuf.Bytes())); err != protocol.ErrIO {
			t.Fatalf("expected ERR_IO for single-file tar missing completion marker, got %v", err)
		}
	})

	// Part 2: End-to-end local and cross-host HTTP GET/PUT transfers fail when directory walk hits a Unix socket.
	t.Run("unix_socket_aborts_local_and_http_transfers", func(t *testing.T) {
		_, ctrlAPI, _ := launch(t)
		_, apiA, _ := launch(t)
		_, apiB, _ := launch(t)

		codeA := callJSON(t, apiA, "connection_code", map[string]any{})["code"].(string)
		codeB := callJSON(t, apiB, "connection_code", map[string]any{})["code"].(string)
		callJSON(t, ctrlAPI, "hosts_add", map[string]any{"code": codeA, "alias": "alpha"})
		callJSON(t, ctrlAPI, "hosts_add", map[string]any{"code": codeB, "alias": "beta"})

		// Keep socket path short (<108 bytes UNIX_PATH_MAX on both Linux and Windows).
		srcDir, err := os.MkdirTemp("", "octfs*")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(srcDir) })
		if err := os.WriteFile(filepath.Join(srcDir, "00-first.txt"), []byte("before-error"), 0o644); err != nil {
			t.Fatal(err)
		}
		sockPath := filepath.Join(srcDir, "z.sock")
		ln, err := net.Listen("unix", sockPath)
		if err != nil {
			t.Fatalf("failed to create unix socket for regression test: %v", err)
		}
		defer ln.Close()

		// Listen can succeed even when the filesystem exposes only a regular
		// placeholder. Verify the walk will encounter a socket after the file.
		st, err := os.Lstat(sockPath)
		if err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(srcDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 2 || entries[0].Name() != "00-first.txt" || entries[1].Name() != "z.sock" {
			t.Fatalf("unexpected source fixture entries: %v", entries)
		}
		listed, err := entries[1].Info()
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode()&os.ModeSocket == 0 || listed.Mode()&os.ModeSocket == 0 {
			t.Fatalf("invalid unix socket fixture %q: Lstat=%v, directory entry=%v", sockPath, st.Mode(), listed.Mode())
		}

		cases := []struct {
			name     string
			fromHost string
			toHost   string
		}{
			{"local_to_local", "local", "local"},
			{"remote_to_local_get", "alpha", "local"},
			{"local_to_remote_put", "local", "beta"},
			{"remote_to_remote_relay", "alpha", "beta"},
		}
		for _, tc := range cases {
			dstDir := filepath.Join(t.TempDir(), tc.name)
			raw, _ := json.Marshal(map[string]any{
				"from_host": tc.fromHost,
				"from_path": srcDir,
				"to_host":   tc.toHost,
				"to_path":   dstDir,
			})
			if _, err := ctrlAPI.Call(t.Context(), "cli", "fs_transfer", raw); err == nil || err.Error() != "ERR_IO" {
				t.Fatalf("%s: expected ERR_IO when source walk hits unix socket, got %v", tc.name, err)
			}
			// The sender can fail before the remote HTTP handler has unwound.
			deadline := time.Now().Add(2 * time.Second)
			for {
				entries, err := os.ReadDir(dstDir)
				if os.IsNotExist(err) || err == nil && len(entries) == 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("%s exposed incomplete transfer: %v %v", tc.name, entries, err)
				}
				time.Sleep(10 * time.Millisecond)
			}
		}

		// Removing the socket makes directory transfer succeed cleanly across all paths.
		ln.Close()
		_ = os.Remove(sockPath)
		okDst := filepath.Join(t.TempDir(), "ok-dir")
		res := callJSON(t, ctrlAPI, "fs_transfer", map[string]any{
			"from_host": "alpha",
			"from_path": srcDir,
			"to_host":   "beta",
			"to_path":   okDst,
		})
		if int(res["files"].(float64)) != 1 || res["is_dir"] != true {
			t.Fatalf("unexpected clean dir transfer result: %v", res)
		}
		got, err := os.ReadFile(filepath.Join(okDst, "00-first.txt"))
		if err != nil || string(got) != "before-error" {
			t.Fatalf("unexpected transferred file content: %q (%v)", string(got), err)
		}
	})
}

func TestFSTransferRejectsSelfOverwriteAndNesting(t *testing.T) {
	_, api, _ := launch(t)
	root := t.TempDir()

	// Single file cases.
	srcFile := filepath.Join(root, "important.txt")
	wantContent := "do-not-truncate-中文数据"
	if err := os.WriteFile(srcFile, []byte(wantContent), 0o644); err != nil {
		t.Fatal(err)
	}
	hardLink := filepath.Join(root, "hardlink.txt")
	if err := os.Link(srcFile, hardLink); err != nil {
		t.Fatalf("create hardlink: %v", err)
	}

	rejectCases := []struct {
		name string
		from string
		to   string
	}{
		{"same_file_exact", srcFile, srcFile},
		{"file_into_parent_dir", srcFile, root},
		{"same_inode_hardlink", srcFile, hardLink},
	}
	for _, tc := range rejectCases {
		raw, _ := json.Marshal(map[string]any{
			"from_host": "local",
			"from_path": tc.from,
			"to_host":   "local",
			"to_path":   tc.to,
		})
		if _, err := api.Call(t.Context(), "cli", "fs_transfer", raw); err == nil || err.Error() != "ERR_INVALID_PARAMS" {
			t.Fatalf("%s: expected ERR_INVALID_PARAMS, got %v", tc.name, err)
		}
		got, err := os.ReadFile(srcFile)
		if err != nil || string(got) != wantContent {
			t.Fatalf("%s corrupted source file: got %q (%v)", tc.name, string(got), err)
		}
	}

	// Directory self and nested subdirectory cases.
	srcDir := filepath.Join(root, "tree")
	existingSub := filepath.Join(srcDir, "sub")
	if err := os.MkdirAll(existingSub, 0o755); err != nil {
		t.Fatal(err)
	}
	dirFile := filepath.Join(srcDir, "keep.txt")
	if err := os.WriteFile(dirFile, []byte(wantContent), 0o644); err != nil {
		t.Fatal(err)
	}
	dirCases := []struct {
		name string
		to   string
	}{
		{"same_dir", srcDir},
		{"existing_subdir", existingSub},
		{"nonexistent_nested_subdir", filepath.Join(srcDir, "new", "nested")},
	}
	// Real OS symlink case (always active on Linux and Developer-Mode/elevated Windows).
	linkToSub := filepath.Join(root, "link-to-sub")
	if err := os.Symlink(existingSub, linkToSub); err == nil {
		dirCases = append(dirCases, struct {
			name string
			to   string
		}{"symlinked_subdir_ancestor", filepath.Join(linkToSub, "copy")})
	} else if runtime.GOOS != "windows" {
		t.Fatalf("create symlink to subdir: %v", err)
	}
	for _, tc := range dirCases {
		raw, _ := json.Marshal(map[string]any{
			"from_host": "local",
			"from_path": srcDir,
			"to_host":   "local",
			"to_path":   tc.to,
		})
		if _, err := api.Call(t.Context(), "cli", "fs_transfer", raw); err == nil || err.Error() != "ERR_INVALID_PARAMS" {
			t.Fatalf("%s: expected ERR_INVALID_PARAMS, got %v", tc.name, err)
		}
		got, err := os.ReadFile(dirFile)
		if err != nil || string(got) != wantContent {
			t.Fatalf("%s corrupted directory file: got %q (%v)", tc.name, string(got), err)
		}
	}

	// Deterministic cross-platform verification of symlinked-ancestor resolution even on unprivileged Windows.
	aliasDir := filepath.Join(root, "external-alias")
	if err := os.MkdirAll(aliasDir, 0o755); err != nil {
		t.Fatal(err)
	}
	origEval := evalSymlinks
	evalSymlinks = func(p string) (string, error) {
		if filepath.Clean(p) == filepath.Clean(aliasDir) {
			return existingSub, nil
		}
		return origEval(p)
	}
	srcInfo, err := os.Stat(srcDir)
	if err != nil {
		evalSymlinks = origEval
		t.Fatal(err)
	}
	err = validateLocalTransferTarget(srcDir, filepath.Join(aliasDir, "copy"), srcInfo)
	evalSymlinks = origEval
	if err != protocol.ErrParams {
		t.Fatalf("symlinked ancestor targeting src subdir: expected ERR_INVALID_PARAMS, got %v", err)
	}

	// Sibling directory sharing a string prefix must still be allowed.
	siblingDst := filepath.Join(root, "tree-copy")
	res := callJSON(t, api, "fs_transfer", map[string]any{
		"from_host": "local",
		"from_path": srcDir,
		"to_host":   "local",
		"to_path":   siblingDst,
	})
	if int(res["files"].(float64)) != 1 {
		t.Fatalf("sibling dir copy failed: %v", res)
	}
	got, err := os.ReadFile(filepath.Join(siblingDst, "keep.txt"))
	if err != nil || string(got) != wantContent {
		t.Fatalf("sibling dir file mismatch: %q (%v)", string(got), err)
	}
}

func TestFSTransferPreservesSafeFilePermissions(t *testing.T) {
	// Verify safeFileMode strips special bits and falls back on 0.
	for _, tc := range []struct {
		in   int64
		want fs.FileMode
	}{
		{0o755, 0o755},
		{0o600, 0o600},
		{0o400, 0o400},
		{0o4755, 0o755},
		{0o2640, 0o640},
		{0o1777, 0o777},
		{0, 0o644},
	} {
		if got := safeFileMode(tc.in); got != tc.want {
			t.Fatalf("safeFileMode(%#o) = %#o, want %#o", tc.in, got, tc.want)
		}
	}

	// Directory extraction with executable+setuid, private 0600, and read-only 0400 files.
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	entries := []struct {
		name string
		mode int64
		body string
	}{
		{"bin/run.sh", 0o4755, "#!/bin/sh\necho hi\n"},
		{"secret.key", 0o600, "private-key"},
		{"readonly.txt", 0o400, "immutable"},
	}
	for _, e := range entries {
		if err := tw.WriteHeader(&tar.Header{
			Name:     e.name,
			Mode:     e.mode,
			Size:     int64(len(e.body)),
			Typeflag: tar.TypeReg,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeTarCompleteMarker(tw, nil); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	dstDir := filepath.Join(t.TempDir(), "out")
	t.Cleanup(func() {
		_ = os.Chmod(filepath.Join(dstDir, "readonly.txt"), 0o644)
	})
	stats, err := extractTarDest(dstDir, true, bytes.NewReader(buf.Bytes()))
	if err != nil || stats.Files != 3 {
		t.Fatalf("extractTarDest dir failed: stats=%+v err=%v", stats, err)
	}

	wantModes := map[string]fs.FileMode{
		filepath.Join(dstDir, "bin", "run.sh"): 0o755,
		filepath.Join(dstDir, "secret.key"):    0o600,
		filepath.Join(dstDir, "readonly.txt"):  0o400,
	}
	for path, want := range wantModes {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" {
			if st.Mode().Perm() != want {
				t.Fatalf("os.Stat(%s).Mode().Perm() = %#o, want %#o", path, st.Mode().Perm(), want)
			}
			if st.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
				t.Fatalf("special bits leaked on %s: %v", path, st.Mode())
			}
		} else {
			wantWritable := want&0o200 != 0
			gotWritable := st.Mode()&0o200 != 0
			if gotWritable != wantWritable {
				t.Fatalf("windows writable bit for %s = %v, want %v", path, gotWritable, wantWritable)
			}
		}
	}

	// Single-file extraction also preserves 0o755 (stripping special bits).
	var singleBuf bytes.Buffer
	stw := tar.NewWriter(&singleBuf)
	scriptBody := "#!/bin/sh\n"
	if err := stw.WriteHeader(&tar.Header{Name: "tool.sh", Mode: 0o2755, Size: int64(len(scriptBody)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := stw.Write([]byte(scriptBody)); err != nil {
		t.Fatal(err)
	}
	if err := writeTarCompleteMarker(stw, nil); err != nil {
		t.Fatal(err)
	}
	if err := stw.Close(); err != nil {
		t.Fatal(err)
	}
	singleDst := filepath.Join(t.TempDir(), "tool.sh")
	if _, err := extractTarDest(singleDst, false, bytes.NewReader(singleBuf.Bytes())); err != nil {
		t.Fatalf("single-file extractTarDest failed: %v", err)
	}
	if st, err := os.Stat(singleDst); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0755 || st.Mode().Perm()&0200 == 0 {
		t.Fatalf("single-file executable permissions: %v, %v", st, err)
	}
}

func TestPTYPreservesSplitMultibyteUTF8AcrossReads(t *testing.T) {
	// Part 1: Split "中" (e4 b8 ad) right between e4 b8 and ad across two drain() calls.
	fp := newFakePTY(6001)
	mp := newManagedPTY("pty_utf8", fp)
	defer mp.close()

	writeAndWait := func(chunk []byte) {
		t.Helper()
		if _, err := fp.Write(chunk); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			mp.mu.Lock()
			n := len(mp.buf)
			mp.mu.Unlock()
			if n >= len(chunk) {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for chunk %x", chunk)
	}

	// Write "prefix" + first 2 bytes of '中' (0xe4, 0xb8).
	writeAndWait([]byte("prefix\xe4\xb8"))
	out1, closed1 := mp.drain()
	if closed1 || out1 != "prefix" {
		t.Fatalf("first drain expected %q (closed=false), got %q (closed=%v)", "prefix", out1, closed1)
	}
	// Write final byte of '中' (0xad) + "文🚀" split after 3 bytes of '🚀' (0xf0, 0x9f, 0x9a).
	writeAndWait([]byte("\xad\xe6\x96\x87\xf0\x9f\x9a"))
	out2, closed2 := mp.drain()
	if closed2 || out2 != "中文" {
		t.Fatalf("second drain expected %q, got %q (closed=%v)", "中文", out2, closed2)
	}
	// Write final byte of '🚀' (0x80) + "end".
	writeAndWait([]byte("\x80end"))
	out3, closed3 := mp.drain()
	if closed3 || out3 != "🚀end" {
		t.Fatalf("third drain expected %q, got %q (closed=%v)", "🚀end", out3, closed3)
	}
	if combined := out1 + out2 + out3; combined != "prefix中文🚀end" {
		t.Fatalf("combined output mismatch: %q", combined)
	}

	// Part 2: Byte-by-byte streaming of mixed ASCII, 2-byte, 3-byte Chinese, and 4-byte emoji.
	want := "Hello é 中文你好世界 🚀🎉!"
	fp2 := newFakePTY(6002)
	mp2 := newManagedPTY("pty_byte_by_byte", fp2)
	defer mp2.close()
	var got strings.Builder
	for _, b := range []byte(want) {
		if _, err := fp2.Write([]byte{b}); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			mp2.mu.Lock()
			ready := len(mp2.buf) > 0
			mp2.mu.Unlock()
			if ready {
				break
			}
			time.Sleep(2 * time.Millisecond)
		}
		chunk, _ := mp2.drain()
		if strings.ContainsRune(chunk, utf8.RuneError) || strings.Contains(chunk, `\x`) {
			t.Fatalf("corrupted chunk during byte-by-byte UTF-8: %q", chunk)
		}
		got.WriteString(chunk)
	}
	if got.String() != want {
		t.Fatalf("byte-by-byte UTF-8 mismatch: got %q, want %q", got.String(), want)
	}

	// Part 3: Complete GB18030 chunk ("中文" = d6 d0 ce c4) must not be falsely split.
	fp3 := newFakePTY(6003)
	mp3 := newManagedPTY("pty_gb18030", fp3)
	defer mp3.close()
	gbBytes := []byte{0xD6, 0xD0, 0xCE, 0xC4}
	if _, err := fp3.Write(gbBytes); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mp3.mu.Lock()
		ready := len(mp3.buf) == len(gbBytes)
		mp3.mu.Unlock()
		if ready {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	gbOut, _ := mp3.drain()
	if gbOut != "中文" {
		t.Fatalf("GB18030 chunk mismatch: got %q, want %q", gbOut, "中文")
	}

	// Part 4: EOF flushes any genuinely truncated trailing bytes cleanly without hanging.
	fp4 := newFakePTY(6004)
	mp4 := newManagedPTY("pty_eof", fp4)
	if _, err := fp4.Write([]byte("tail\xe4\xb8")); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mp4.mu.Lock()
		ready := len(mp4.buf) == 6
		mp4.mu.Unlock()
		if ready {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	first, closed := mp4.drain()
	if first != "tail" || closed {
		t.Fatalf("expected 'tail' before EOF, got %q closed=%v", first, closed)
	}
	_ = fp4.Close()
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mp4.mu.Lock()
		c := mp4.closed
		mp4.mu.Unlock()
		if c {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	flushed, closed := mp4.drain()
	if !closed || flushed == "" || strings.ContainsRune(flushed, utf8.RuneError) {
		t.Fatalf("EOF flush unexpected: flushed=%q closed=%v", flushed, closed)
	}
}

type trackedManagedProc struct {
	pid       int
	done      chan struct{}
	running   atomic.Bool
	exitCode  atomic.Int32
	killCount atomic.Int32
	once      sync.Once
}

func newTrackedManagedProc(pid int) *trackedManagedProc {
	p := &trackedManagedProc{pid: pid, done: make(chan struct{})}
	p.running.Store(true)
	return p
}

func (p *trackedManagedProc) finish(code int) {
	p.once.Do(func() {
		p.exitCode.Store(int32(code))
		p.running.Store(false)
		close(p.done)
	})
}

func (p *trackedManagedProc) PID() int              { return p.pid }
func (p *trackedManagedProc) Running() bool         { return p.running.Load() }
func (p *trackedManagedProc) ExitCode() (int, bool) { return int(p.exitCode.Load()), !p.running.Load() }
func (p *trackedManagedProc) Output() []byte        { return nil }
func (p *trackedManagedProc) Done() <-chan struct{} { return p.done }
func (p *trackedManagedProc) Kill(_ bool) error {
	p.killCount.Add(1)
	p.finish(137)
	return nil
}

type procTrackHost struct {
	fixture
	mu        sync.Mutex
	procs     []*trackedManagedProc
	osKills   []int
	nextIndex int
}

func (h *procTrackHost) StartProcess(ports.ProcessRequest) (ports.ManagedProcess, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.procs[h.nextIndex]
	h.nextIndex++
	return p, nil
}

func (h *procTrackHost) KillOSProcess(pid int, _ bool) error {
	h.mu.Lock()
	h.osKills = append(h.osKills, pid)
	h.mu.Unlock()
	return nil
}

func TestNodeManagedProcessDoesNotKillAfterExit(t *testing.T) {
	exitedProc := newTrackedManagedProc(9101)
	runningProc := newTrackedManagedProc(9102)
	host := &procTrackHost{procs: []*trackedManagedProc{exitedProc, runningProc}}

	d := t.TempDir()
	store, err := config.Open(host, d)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Settings) {
		c.ListenAddr = "127.0.0.1:0"
		c.EasyTierEnabled = false
	}); err != nil {
		t.Fatal(err)
	}
	store.Close()

	e := New(host, d, "test")
	ctx, cancel := context.WithCancel(t.Context())
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	client, err := localapi.Client(host, d)
	if err != nil {
		cancel()
		t.Fatal(err)
	}

	res1 := callJSON(t, client, "process_start", map[string]any{"command": "short-job"})
	id1 := res1["process_id"].(string)
	callJSON(t, client, "process_start", map[string]any{"command": "long-job"})

	// First process exits naturally.
	exitedProc.finish(0)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		e.mu.Lock()
		mp := e.procs[id1]
		e.mu.Unlock()
		if !mp.running() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Killing exited process by managed ID must NOT invoke proc.Kill().
	callJSON(t, client, "process_kill", map[string]any{"pid_or_id": id1, "force": true})
	if exitedProc.killCount.Load() != 0 {
		t.Fatalf("expected 0 Kill calls on exited managed process, got %d", exitedProc.killCount.Load())
	}

	// Killing by reused PID must NOT match the exited managed process.
	callJSON(t, client, "process_kill", map[string]any{"pid_or_id": strconv.Itoa(exitedProc.PID()), "force": false})
	if exitedProc.killCount.Load() != 0 {
		t.Fatalf("expected 0 Kill calls on exited managed process via PID lookup, got %d", exitedProc.killCount.Load())
	}

	// Stopping engine closes all resources: must kill runningProc once and never kill exitedProc.
	cancel()
	stopCtx, stopCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer stopCancel()
	if err := e.Stop(stopCtx); err != nil {
		t.Fatal(err)
	}
	if exitedProc.killCount.Load() != 0 {
		t.Fatalf("closeAllResources signaled exited process %d times", exitedProc.killCount.Load())
	}
	if runningProc.killCount.Load() != 1 {
		t.Fatalf("closeAllResources expected 1 Kill on running process, got %d", runningProc.killCount.Load())
	}
}

func TestFSWritePreservesExistingPermissions(t *testing.T) {
	_, api, _ := launch(t)
	dir := t.TempDir()

	origChmod := chmodFile
	var mu sync.Mutex
	var recorded []fs.FileMode
	chmodFile = func(name string, mode fs.FileMode) error {
		mu.Lock()
		recorded = append(recorded, mode)
		mu.Unlock()
		return origChmod(name, mode)
	}
	t.Cleanup(func() { chmodFile = origChmod })

	// Overwriting an existing file preserves its permission bits.
	target := filepath.Join(dir, "run.sh")
	if err := os.WriteFile(target, []byte("#!/bin/sh\necho old\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o755); err != nil {
		t.Fatal(err)
	}
	beforeStat, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	wantMode := safeFileMode(int64(beforeStat.Mode().Perm()))

	callJSON(t, api, "fs_write", map[string]any{
		"path":    target,
		"content": "#!/bin/sh\necho new\n",
		"mode":    "overwrite",
	})
	mu.Lock()
	if len(recorded) != 1 || recorded[0] != wantMode {
		mu.Unlock()
		t.Fatalf("overwrite chmod modes = %v, want [%#o]", recorded, wantMode)
	}
	mu.Unlock()
	if runtime.GOOS != "windows" {
		st, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o755 {
			t.Fatalf("overwritten script lost permissions: got %#o, want 0755", st.Mode().Perm())
		}
	}

	// Creating a brand-new file via overwrite defaults to 0644 instead of 0600.
	fresh := filepath.Join(dir, "fresh.conf")
	callJSON(t, api, "fs_write", map[string]any{
		"path":    fresh,
		"content": "hello=1\n",
		"mode":    "overwrite",
	})
	mu.Lock()
	if len(recorded) != 2 || recorded[1] != 0o644 {
		mu.Unlock()
		t.Fatalf("new file chmod modes = %v, want second=0644", recorded)
	}
	mu.Unlock()
}

type failingOSProcHost struct {
	fixture
	listErr error
}

func (h *failingOSProcHost) ListOSProcesses(string) ([]ports.OSProcess, error) {
	return nil, h.listErr
}

func TestProcessListPropagatesSystemEnumerationError(t *testing.T) {
	host := &failingOSProcHost{listErr: os.ErrPermission}
	d := t.TempDir()
	store, err := config.Open(host, d)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *config.Settings) {
		c.ListenAddr = "127.0.0.1:0"
		c.EasyTierEnabled = false
	}); err != nil {
		t.Fatal(err)
	}
	store.Close()

	e := New(host, d, "test")
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer stopCancel()
		_ = e.Stop(stopCtx)
	})
	client, err := localapi.Client(host, d)
	if err != nil {
		t.Fatal(err)
	}

	// Managed-only listing succeeds without invoking ListOSProcesses.
	res := callJSON(t, client, "process_list", map[string]any{"include_system": false})
	if len(res["system"].([]any)) != 0 {
		t.Fatalf("unexpected system list: %v", res)
	}

	// System process enumeration failure must be reported as ERR_IO, never faked as empty success.
	if _, err := client.Call(t.Context(), "cli", "process_list", json.RawMessage(`{"include_system":true}`)); err == nil || err.Error() != "ERR_IO" {
		t.Fatalf("expected ERR_IO when ListOSProcesses fails, got %v", err)
	}
	if _, err := client.Call(t.Context(), "cli", "process_list", json.RawMessage(`{"filter":"nginx"}`)); err == nil || err.Error() != "ERR_IO" {
		t.Fatalf("expected ERR_IO when filtered ListOSProcesses fails, got %v", err)
	}
}

func TestFSReadPreservesLeadingBlankLines(t *testing.T) {
	_, api, _ := launch(t)
	p := filepath.Join(t.TempDir(), "blank.txt")
	if err := os.WriteFile(p, []byte("\n\nhello\nworld\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		start, end int
		want       string
	}{
		{1, 3, "\n\nhello"},
		{2, 3, "\nhello"},
		{1, 2, "\n"},
		{3, 4, "hello\nworld"},
	} {
		res := callJSON(t, api, "fs_read", map[string]any{
			"path":       p,
			"start_line": tc.start,
			"end_line":   tc.end,
		})
		if got := res["content"].(string); got != tc.want {
			t.Fatalf("lines %d..%d: got %q, want %q", tc.start, tc.end, got, tc.want)
		}
	}
}

func encodeUTF16WithBOM(s string, littleEndian bool) []byte {
	units := utf16.Encode([]rune(s))
	out := make([]byte, 2+len(units)*2)
	if littleEndian {
		out[0], out[1] = 0xff, 0xfe
		for i, u := range units {
			binary.LittleEndian.PutUint16(out[2+i*2:], u)
		}
	} else {
		out[0], out[1] = 0xfe, 0xff
		for i, u := range units {
			binary.BigEndian.PutUint16(out[2+i*2:], u)
		}
	}
	return out
}

func TestLogTailDecodesUTF16BOMBeforeLineSplitting(t *testing.T) {
	_, api, _ := launch(t)
	dir := t.TempDir()

	// Part 1: UTF-16LE and UTF-16BE multiline logs with Chinese and regex matching.
	sample := "line1 正常\r\nline2 error-42 告警\r\nline3 done\r\n"
	for _, tc := range []struct {
		name string
		le   bool
	}{
		{"utf16le.log", true},
		{"utf16be.log", false},
	} {
		p := filepath.Join(dir, tc.name)
		if err := os.WriteFile(p, encodeUTF16WithBOM(sample, tc.le), 0o644); err != nil {
			t.Fatal(err)
		}
		res := callJSON(t, api, "log_tail", map[string]any{
			"path":    p,
			"lines":   10,
			"pattern": `error-\d+.*告警`,
			"regex":   true,
		})
		lines := res["lines"].([]any)
		if len(lines) != 1 || lines[0].(string) != "line2 error-42 告警" {
			t.Fatalf("%s: unexpected lines: %v", tc.name, res)
		}
		if strings.ContainsRune(lines[0].(string), utf8.RuneError) || strings.Contains(lines[0].(string), "\x00") {
			t.Fatalf("%s: corrupted line: %q", tc.name, lines[0].(string))
		}
	}

	// Part 2: Large UTF-16LE log (> 4 MiB maxLogTailScan) exercises aligned tail seek.
	bigPath := filepath.Join(dir, "big-utf16le.log")
	var sb strings.Builder
	// ~2.1M ASCII chars -> ~4.2 MiB UTF-16LE > 4 MiB maxLogTailScan.
	chunk := strings.Repeat("A", 1023) + "\n"
	for i := 0; i < 2200; i++ {
		sb.WriteString(chunk)
	}
	sb.WriteString("tail-marker 中文-99\r\n")
	if err := os.WriteFile(bigPath, encodeUTF16WithBOM(sb.String(), true), 0o644); err != nil {
		t.Fatal(err)
	}
	res := callJSON(t, api, "log_tail", map[string]any{
		"path":    bigPath,
		"lines":   5,
		"pattern": "中文-99",
	})
	lines := res["lines"].([]any)
	if res["truncated"] != true || len(lines) != 1 || lines[0].(string) != "tail-marker 中文-99" {
		t.Fatalf("large UTF-16LE log_tail mismatch: %v", res)
	}
}

func TestFSTransferResolvesSymlinkedSourceDirectory(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real-src")
	if err := os.MkdirAll(filepath.Join(realDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realDir, "sub", "hello.txt"), []byte("via-symlink-root"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Deterministic cross-platform check via evalSymlinks hook + real symlink when OS allows.
	linkPath := filepath.Join(root, "link-src")
	if err := os.Symlink(realDir, linkPath); err == nil {
		var buf bytes.Buffer
		stats, err := writeTarSource(linkPath, &buf)
		if err != nil || stats.Files != 1 {
			t.Fatalf("real symlink root writeTarSource: stats=%+v err=%v", stats, err)
		}
		dst := filepath.Join(root, "dst-real-symlink")
		extStats, err := extractTarDest(dst, true, bytes.NewReader(buf.Bytes()))
		if err != nil || extStats.Files != 1 {
			t.Fatalf("real symlink root extractTarDest: stats=%+v err=%v", extStats, err)
		}
		got, err := os.ReadFile(filepath.Join(dst, "sub", "hello.txt"))
		if err != nil || string(got) != "via-symlink-root" {
			t.Fatalf("real symlink root content mismatch: %q (%v)", string(got), err)
		}
	} else if runtime.GOOS != "windows" {
		t.Fatalf("os.Symlink failed: %v", err)
	}

	stubLink := filepath.Join(root, "stub-empty-dir")
	if err := os.MkdirAll(stubLink, 0o755); err != nil {
		t.Fatal(err)
	}
	origEval := evalSymlinks
	evalSymlinks = func(p string) (string, error) {
		if filepath.Clean(p) == filepath.Clean(stubLink) {
			return realDir, nil
		}
		return origEval(p)
	}
	var buf bytes.Buffer
	stats, err := writeTarSource(stubLink, &buf)
	evalSymlinks = origEval
	if err != nil || stats.Files != 1 {
		t.Fatalf("evalSymlinks root writeTarSource: stats=%+v err=%v", stats, err)
	}
}

type blockingCreateHost struct {
	fixture
	procEntered chan struct{}
	procRelease chan struct{}
	ptyEntered  chan struct{}
	ptyRelease  chan struct{}
	createdProc *trackedManagedProc
	createdPTY  *fakePTY
}

func (h *blockingCreateHost) StartProcess(ports.ProcessRequest) (ports.ManagedProcess, error) {
	close(h.procEntered)
	<-h.procRelease
	return h.createdProc, nil
}

func (h *blockingCreateHost) OpenPTY(ports.PTYRequest) (ports.PTYSession, error) {
	close(h.ptyEntered)
	<-h.ptyRelease
	return h.createdPTY, nil
}

func TestEngineClosingRejectsAndCleansUpConcurrentResourceRegistration(t *testing.T) {
	proc := newTrackedManagedProc(8801)
	pty := newFakePTY(8802)
	host := &blockingCreateHost{
		procEntered: make(chan struct{}),
		procRelease: make(chan struct{}),
		ptyEntered:  make(chan struct{}),
		ptyRelease:  make(chan struct{}),
		createdProc: proc,
		createdPTY:  pty,
	}

	e := New(host, t.TempDir(), "test")
	e.ctx = t.Context()

	procErrCh := make(chan error, 1)
	go func() {
		_, err := e.handleProcessStart(t.Context(), json.RawMessage(`{"command":"sleep 10"}`))
		procErrCh <- err
	}()
	ptyErrCh := make(chan error, 1)
	go func() {
		_, err := e.handlePTYOpen(json.RawMessage(`{}`))
		ptyErrCh <- err
	}()

	<-host.procEntered
	<-host.ptyEntered

	// Trigger shutdown cleanup while both creations are in flight.
	e.closeAllResources()
	close(host.procRelease)
	close(host.ptyRelease)

	if err := <-procErrCh; err != protocol.ErrUnavailable {
		t.Fatalf("expected ERR_UNAVAILABLE for racing process_start, got %v", err)
	}
	if err := <-ptyErrCh; err != protocol.ErrUnavailable {
		t.Fatalf("expected ERR_UNAVAILABLE for racing pty_open, got %v", err)
	}
	if proc.killCount.Load() != 1 || proc.Running() {
		t.Fatalf("racing process was not immediately killed: kills=%d running=%v", proc.killCount.Load(), proc.Running())
	}
	select {
	case <-pty.Done():
	default:
		t.Fatal("racing PTY was not immediately closed")
	}

	e.mu.Lock()
	procCount, ptyCount, tunCount := len(e.procs), len(e.ptys), len(e.tunnels)
	e.mu.Unlock()
	if procCount != 0 || ptyCount != 0 || tunCount != 0 {
		t.Fatalf("closed engine leaked resources: procs=%d ptys=%d tunnels=%d", procCount, ptyCount, tunCount)
	}

	// Subsequent calls after closing must immediately reject with ERR_UNAVAILABLE.
	if _, err := e.handleProcessStart(t.Context(), json.RawMessage(`{"command":"echo hi"}`)); err != protocol.ErrUnavailable {
		t.Fatalf("post-close process_start got %v", err)
	}
	if _, err := e.handlePTYOpen(json.RawMessage(`{}`)); err != protocol.ErrUnavailable {
		t.Fatalf("post-close pty_open got %v", err)
	}
	if _, _, err := e.handleTunnelOpen(t.Context(), json.RawMessage(`{"remote_addr":"127.0.0.1:80"}`)); err != protocol.ErrUnavailable {
		t.Fatalf("post-close tunnel_open got %v", err)
	}
}
