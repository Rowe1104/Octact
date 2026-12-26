package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Host interface {
	Native
	Target() (string, string)
	ReadSecretLine(context.Context, string) ([]byte, error)
}
type dialog interface{ UpdateDialog(string, bool) bool }

type command struct {
	Host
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
	if e != nil || !os.SameFile(st, now) {
		lock.Close()
		return nil, errConflict
	}
	return lock, nil
}

// Guard is held for the full lifetime of a portable daemon or client.
// Development trees and system packages need no writable lock file.
func Guard(n Native) (io.Closer, error) {
	image, e := os.Executable()
	if e != nil {
		return nil, errConflict
	}
	dir := filepath.Dir(image)
	if _, e := os.Lstat(filepath.Join(dir, pending)); !os.IsNotExist(e) {
		return nil, errInterrupted
	}
	if _, e := os.Lstat(filepath.Join(dir, manifest)); os.IsNotExist(e) {
		return nil, nil
	}
	f, err := lockImage(n, image, false)
	if err != nil {
		return nil, err
	}
	if _, err = os.Lstat(filepath.Join(dir, pending)); !os.IsNotExist(err) {
		f.Close()
		return nil, errInterrupted
	}
	return f, nil
}

func Run(ctx context.Context, h Host, current string, args []string, out, diag io.Writer) int {
	if len(args) == 0 {
		return usage(diag)
	}
	image, e := os.Executable()
	if e != nil {
		return 50
	}
	system, arch := h.Target()
	c := command{Host: h, client: github(), current: current, system: system, arch: arch, image: image}
	c.started, e = os.Lstat(image)
	if e != nil {
		return 50
	}
	defer c.client.CloseIdleConnections()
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
			if !d.UpdateDialog("当前版本 "+current+"\n连接 GitHub 检查 Octact 正式版？", true) {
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
		report(e.Error())
		return 50
	}
	return 0
}

func usage(w io.Writer) int {
	fmt.Fprintln(w, "usage: octact update check | apply | rollback <backup-id> | recover | dialog (Windows)")
	return 2
}

var errCancelled = errors.New("ERR_CANCELLED · 需要本机交互确认，未安装")

const warning = "请先暂停并退出此目录的所有实例。替换程序和离线资源，保留旧版备份，不自动启动。"

func (c command) execute(ctx context.Context, op, id string) error {
	var r release
	var e error
	if op == "check" || op == "apply" {
		r, e = check(ctx, c.client)
		if e != nil {
			return e
		}
		summary := "当前版本 " + c.current + " · GitHub 正式版 " + r.Tag + "\n" + notes(r.Body)
		if c.current == "dev" {
			c.show(summary + "\n开发构建仅支持检查。")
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
			c.show(summary + "\n已是最新版本")
			return nil
		}
		if op == "check" {
			c.show(summary + "\n可运行 octact update apply 安装")
			return nil
		}
		if !c.confirm(summary+"\n\n"+warning+"\n确认下载并安装 "+r.Tag+"？", r.Tag) {
			return errCancelled
		}
	}
	if !tagPattern.MatchString(c.current) || filepath.Base(c.image) != program(c.system) {
		return errConflict
	}
	dir := filepath.Dir(c.image)
	// In the narrow window between moving the old executable and publishing
	// the new one, the user can explicitly invoke the saved image to recover.
	if filepath.Base(dir) == "old" && strings.HasPrefix(filepath.Base(filepath.Dir(dir)), ".octact-") {
		if op != "recover" {
			return errConflict
		}
		dir = filepath.Dir(filepath.Dir(dir))
	}
	if real, e := filepath.EvalSymlinks(dir); e != nil || !strings.EqualFold(real, dir) {
		return errConflict
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return errConflict
	}
	defer root.Close()
	s := store{root, c.Host, program(c.system)}
	if op == "recover" {
		mark, e := lockImage(c.Host, filepath.Join(dir, pending), true)
		if e != nil {
			return e
		}
		defer mark.Close()
		rec, e := s.record(pending)
		if e != nil || c.current != rec.from && c.current != rec.to {
			return errConflict
		}
		if !c.confirm("恢复未完成的安装至 "+rec.from+"？", rec.from) {
			return errCancelled
		}
		if e = s.restore(rec); e != nil {
			return e
		}
		c.show("已恢复 " + rec.from)
		return nil
	}
	lock, e := lockImage(c.Host, c.image, true)
	if e != nil {
		return e
	}
	defer lock.Close()
	// A parallel installation may have finished during the network request
	// or while the user was reading the release notes.
	now, e := lock.Stat()
	if e != nil || !os.SameFile(c.started, now) {
		return errConflict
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
	rec, e := s.prepare(c.current, tag, next)
	if e != nil {
		return e
	}
	staged := filepath.Join(dir, rec.prefix(), "next", s.exe)
	if !c.probeStaged(ctx, s, rec, staged, tag) {
		return errInvalid
	}
	if e = s.commit(ctx, rec); e != nil {
		return e
	}
	message := "已安装 " + tag + " · 请复查后手动启动"
	if op == "apply" {
		message += "\n回滚命令  octact update rollback " + rec.id
	}
	c.show(message)
	return nil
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
