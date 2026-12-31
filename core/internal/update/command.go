package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"octact/core/ports"
)

type Host interface {
	Native
	Target() (string, string)
	ReadSecretLine(context.Context, string) ([]byte, error)
}
type dialog interface{ UpdateDialog(string, bool) bool }

type command struct {
	Host
	englishDialog                bool
	client                       *http.Client
	started                      os.FileInfo
	current, system, arch, image string
	confirm                      func(string, string) bool
	show                         func(string)
}

// Reject a changed file between lookup and lock acquisition.
func lockImage(n Native, image string, exclusive bool) (*os.File, error) {
	st, e := os.Lstat(image)
	if e != nil || !st.Mode().IsRegular() {
		return nil, errConflict
	}
	lock, e := n.UpdateLock(image, exclusive)
	if e != nil {
		return nil, errBusy
	}
	now, e := lock.Stat()
	published, statErr := os.Lstat(image)
	if e != nil || statErr != nil || !os.SameFile(st, now) || !os.SameFile(now, published) {
		lock.Close()
		return nil, errConflict
	}
	return lock, nil
}

// Guard pins the running image without creating a writable lock file.
func Guard(n Native) (io.Closer, error) {
	image, e := os.Executable()
	if e != nil {
		return nil, errConflict
	}
	return GuardImage(n, image)
}

// GuardImage takes the shared lock before inspecting any transaction state.
// The manifest can temporarily disappear and is never evidence of inactivity.
func GuardImage(n Native, image string) (io.Closer, error) {
	dir := filepath.Dir(image)
	if transactionDir(dir) {
		return nil, errInterrupted
	}
	f, err := lockImage(n, image, false)
	if err != nil {
		return nil, err
	}
	if marker, err := os.Lstat(filepath.Join(dir, pending)); !os.IsNotExist(err) {
		f.Close()
		if err == nil && marker.IsDir() {
			return nil, errInstalling
		}
		return nil, errInterrupted
	}
	return f, nil
}

func transactionDir(dir string) bool {
	parent := filepath.Base(filepath.Dir(dir))
	return (filepath.Base(dir) == "old" || filepath.Base(dir) == "next") && strings.HasPrefix(parent, ".octact-") && idPattern.MatchString(strings.TrimPrefix(parent, ".octact-"))
}

func Run(ctx context.Context, h Host, current string, args []string, out, diag io.Writer) int {
	return installerCommand(ctx, h, current, "cli", args, out, diag)
}

// Installation retains the legacy archive transaction for offline recovery tests.
// Installed programs use installerCommand and never enter this path.
type Installation struct {
	Host
	Image, Version string
}

func (l Installation) Run(ctx context.Context, client *http.Client, args []string, out, diag io.Writer) int {
	if len(args) == 0 {
		return usage(diag)
	}
	h, image, current := l.Host, l.Image, l.Version
	system, arch := h.Target()
	c := command{Host: h, client: client, current: current, system: system, arch: arch, image: image}
	var e error
	c.started, e = os.Lstat(image)
	if e != nil {
		return 50
	}
	c.show = func(text string) { fmt.Fprintln(out, text) }
	c.confirm = func(text, tag string) bool {
		b, e := h.ReadSecretLine(ctx, text+"\n输入 "+tag+" 确认（不回显），直接回车取消")
		return e == nil && strings.TrimSpace(string(b)) == tag
	}
	report := func(text string) { fmt.Fprintln(diag, text) }
	op := args[0]
	var id string
	if op == "rollback" && len(args) == 2 && idPattern.MatchString(args[1]) {
		id = args[1]
	} else if len(args) != 1 {
		return usage(diag)
	} else {
		switch op {
		case "check", "apply", "recover":
		case "dialog":
			d, ok := h.(dialog)
			if !ok {
				return usage(diag)
			}
			c.englishDialog = ports.SystemLocale(h) == "en-US"
			question := "当前版本 " + current + "\n连接 GitHub 检查 Octact 正式版？"
			if c.englishDialog {
				question = "Current version " + current + "\nCheck GitHub for the latest Octact release?"
			}
			if !d.UpdateDialog(question, true) {
				return 2
			}
			c.show = func(text string) { d.UpdateDialog(text, false) }
			report = c.show
			c.confirm = func(text, _ string) bool { return d.UpdateDialog(text, true) }
			op = "apply"
		default:
			return usage(diag)
		}
	}
	if e = c.execute(ctx, op, id); e != nil {
		if c.englishDialog {
			e = DialogError(e, "en-US")
		}
		report(e.Error())
		return 50
	}
	return 0
}

func usage(w io.Writer) int {
	fmt.Fprintln(w, "usage: "+program(runtime.GOOS)+" update check | apply | rollback <backup-id> | recover | dialog (Windows)")
	return 2
}

var errCancelled = errors.New("ERR_CANCELLED · 需要本机交互确认，未安装")
var errInstalling = errors.New("ERR_UPDATE_PENDING · 请在安装完成后重试。若安装已中断，请保留 .octact-pending 目录并恢复安装")

const warning = "请先暂停并退出此目录的所有实例。替换程序和离线资源，保留旧版备份，不自动启动。"

func (c command) text(zh, en string) string {
	if c.englishDialog {
		return en
	}
	return zh
}

// DialogError preserves machine-readable codes and any recovery identifier.
// CLI diagnostics retain their existing format.
func DialogError(err error, locale string) error {
	if locale != "en-US" || err == nil {
		return err
	}
	code, detail, _ := strings.Cut(err.Error(), " · ")
	msg := map[error]string{
		errBusy:        "Pause and exit all instances of this installation.",
		errConflict:    "Check the portable package, conflicting files and directory permissions.",
		errInterrupted: "Use the original portable version to recover the pending update.",
		errInstalling:  "Retry when Setup finishes. If interrupted, keep .octact-pending and restore the installation.",
		errRolledBack:  "Installation failed. The previous version was restored.",
		errCancelled:   "Installation requires local confirmation. Nothing was installed.",
		errInvalid:     "Could not verify the release source, version or integrity.",
		errOffline:     "Cannot reach GitHub.",
		errTimedOut:    "The request timed out or was cancelled.",
		errLimited:     "GitHub denied or rate-limited the request. Try again later.",
		errAbsent:      "No public release was found or the repository is inaccessible.",
		errProxy:       "The proxy is unreachable or incorrectly configured.",
		errHash:        "SHA-256 or file size verification failed.",
		errDisk:        "Cannot read or write the installer.",
		errLaunch:      "Could not launch the installer.",
		errCancel:      "Update cancelled.",
	}[err]
	if code == "ERR_UPDATE_UNCERTAIN" {
		msg = "Verify the current version and backup " + detail[strings.LastIndex(detail, " ")+1:]
	}
	if msg == "" {
		return err
	}
	return errors.New(code + " · " + msg)
}

func (c command) execute(ctx context.Context, op, id string) error {
	var r release
	var e error
	if op == "check" || op == "apply" {
		r, e = check(ctx, c.client)
		if e != nil {
			return e
		}
		summary := "当前版本 " + c.current + " · GitHub 正式版 " + r.Tag + "\n" + notes(r.Body)
		if c.englishDialog {
			summary = "Current version " + c.current + " · GitHub release " + r.Tag + "\n" + notes(r.Body)
		}
		if c.current == "dev" {
			c.show(summary + c.text("\n开发构建仅支持检查。", "\nDevelopment builds can only check for updates."))
			if op == "apply" {
				return errInvalid
			}
			return nil
		}
		cmp, e := compare(r.Tag, c.current)
		if e != nil || cmp < 0 {
			return errInvalid
		}
		if cmp == 0 {
			c.show(summary + c.text("\n已是最新版本", "\nOctact is up to date."))
			return nil
		}
		if op == "check" {
			c.show(summary + c.text("\n可运行 "+program(c.system)+" update apply 安装", "\nRun "+program(c.system)+" update apply to install."))
			return nil
		}
		question := c.text(warning+"\n确认下载并安装 "+r.Tag+"？",
			"Pause and exit all instances in this directory first. The program and offline resources will be replaced. A backup will be kept. Octact will not restart automatically.\nDownload and install "+r.Tag+"?")
		if !c.confirm(summary+"\n\n"+question, r.Tag) {
			return errCancelled
		}
	}
	if !tagPattern.MatchString(c.current) || filepath.Base(c.image) != program(c.system) {
		return errConflict
	}
	dir := filepath.Dir(c.image)
	// In the narrow window between moving the old executable and publishing
	// the new one, the user can explicitly invoke the saved image to recover.
	if transactionDir(dir) {
		if op != "recover" || filepath.Base(dir) != "old" {
			return errConflict
		}
		dir = filepath.Dir(filepath.Dir(dir))
	}
	if resolver, ok := c.Host.(interface{ UpdateDirectory(string) string }); ok {
		dir = resolver.UpdateDirectory(dir)
	}
	if real, e := filepath.EvalSymlinks(dir); e != nil || real != dir {
		return errConflict
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return errConflict
	}
	defer root.Close()
	s := store{root, c.Host, program(c.system)}
	if op == "recover" {
		rec, e := s.record(pending)
		if e != nil || c.current != rec.from && c.current != rec.to || transactionDir(filepath.Dir(c.image)) && filepath.Base(filepath.Dir(filepath.Dir(c.image))) != ".octact-"+rec.id {
			return errConflict
		}
		if !c.confirm("恢复未完成的安装至 "+rec.from+"？", rec.from) {
			return errCancelled
		}
		if e = s.recover(ctx, rec); e != nil {
			return e
		}
		c.show("已恢复 " + rec.from)
		return nil
	}
	if _, e = s.Lstat(pending); !os.IsNotExist(e) {
		return errInterrupted
	}
	var next files
	tag := r.Tag
	if op == "rollback" {
		next, tag, e = s.backup(id, c.current)
		if e != nil {
			return e
		}
		if !c.confirm("从 "+c.current+" 回滚到 "+tag+"？\n"+warning, tag) {
			return errCancelled
		}
	} else {
		data, e := fetch(ctx, c.client, r, c.system, c.arch)
		if e != nil {
			return e
		}
		next, e = unpack(data, c.system)
		if e != nil {
			return e
		}
	}
	if !target(next[s.exe], c.system, c.arch) {
		return errInvalid
	}
	backup, e := c.install(ctx, s, tag, id, next)
	if e != nil {
		return e
	}
	message := c.text("已安装 "+tag+" · 请复查后手动启动", "Installed "+tag+". Verify the installation before starting Octact manually.")
	if op == "apply" {
		message += c.text("\n回滚命令  ", "\nRoll back with  ") + program(c.system) + " update rollback " + backup
	}
	c.show(message)
	return nil
}

// No network access, prompts or result dialogs while holding an exclusive
// image lock. Recheck identity and the local manifest after the wait.
func (c command) install(ctx context.Context, s store, tag, id string, next files) (string, error) {
	if ctx.Err() != nil {
		return "", errTimedOut
	}
	lock, e := lockImage(c.Host, filepath.Join(s.Name(), s.exe), true)
	if e != nil {
		return "", e
	}
	defer lock.Close()
	now, e := lock.Stat()
	if e != nil || !os.SameFile(c.started, now) {
		return "", errConflict
	}
	if id != "" {
		r, e := s.record(".octact-backup-" + id)
		if e != nil || r.id != id || r.to != c.current || r.from != tag || s.verify("", r.after, nil) != nil {
			return "", errConflict
		}
	}
	rec, e := s.prepare(c.current, tag, next)
	if e != nil {
		return "", e
	}
	staged := filepath.Join(s.Name(), rec.prefix(), "next", s.exe)
	if !c.probeStaged(ctx, s, rec, staged, tag) {
		return "", errInvalid
	}
	published, e := lockImage(c.Host, staged, true)
	if e != nil {
		return "", e
	}
	defer published.Close()
	return rec.id, s.commit(ctx, rec)
}

func (c command) probeStaged(ctx context.Context, s store, r record, exe, tag string) bool {
	if host, ok := c.Host.(interface{ PinUpdateImage(string) (func(), error) }); ok {
		release, e := host.PinUpdateImage(exe)
		if e != nil {
			return false
		}
		defer release()
	}
	return s.match(r.prefix()+"next/"+s.exe, r.after[s.exe]) && probe(ctx, exe, tag, c.system, c.arch)
}

// Only run the authenticated, staged Octact image. No shell, user-supplied
// arguments, inherited credentials, daemon or network in the version path.
func probe(ctx context.Context, exe, tag, system, arch string) bool {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	rd, wr, e := os.Pipe()
	if e != nil {
		return false
	}
	defer rd.Close()
	p, e := os.StartProcess(exe, []string{exe, "version"}, &os.ProcAttr{Dir: filepath.Dir(exe), Env: []string{}, Files: []*os.File{nil, wr, nil}})
	wr.Close()
	if e != nil {
		return false
	}
	stop := context.AfterFunc(ctx, func() { _ = p.Kill(); _ = rd.Close() })
	defer stop()
	b, e := io.ReadAll(io.LimitReader(rd, 8193))
	if e != nil || len(b) > 8192 {
		_ = p.Kill()
	}
	state, waitErr := p.Wait()
	return e == nil && waitErr == nil && state.Success() && ctx.Err() == nil && len(b) <= 8192 && strings.HasPrefix(string(b), "Octact "+tag+" "+system+"/"+arch+" ") && strings.Contains(string(b), " modified=false ")
}
