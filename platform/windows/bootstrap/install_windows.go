package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

var errCommitted = errors.New("published; registration unavailable")

func checkSpace(available, payload uint64) error {
	// Allow for the pointer, uninstall data, and directory allocation.
	const reserve = 16 << 20
	if available < reserve || available-reserve < payload {
		return windows.ERROR_DISK_FULL
	}
	return nil
}

func (s store) stage(data []byte) (version, error) {
	var none version
	end := bytes.IndexByte(data, '\n') + 1
	if end == 0 {
		return none, invalid
	}
	m, v, e := s.decode(data[:end])
	if e != nil {
		return none, e
	}
	for name, hash := range m.Entries {
		if name != "setup-agent.exe" && name != "setup-gui.exe" {
			return none, invalid
		}
		exe, _ := os.Executable()
		payload, e := os.ReadFile(filepath.Join(filepath.Dir(exe), name))
		if e != nil || digest(payload) != hash {
			return none, invalid
		}
	}
	target := s.dir(v)
	if _, err := os.Lstat(target); os.IsNotExist(err) {
		var free uint64
		if err = windows.GetDiskFreeSpaceEx(wide(s.path("versions")), &free, nil, nil); err != nil {
			return none, err
		}
		if err = checkSpace(free, uint64(len(data))); err != nil {
			return none, err
		}
		tmp, err := os.MkdirTemp(s.path("versions"), ".stage-")
		if err != nil {
			return none, err
		}
		defer os.RemoveAll(tmp) // exclusively created and never named by a pointer
		if err = put(tmp, inventory, data[:end]); err != nil {
			return none, err
		}
		data = data[end:]
		for _, item := range m.Files {
			if int64(len(data)) < item.Size || digest(data[:item.Size]) != item.SHA256 {
				return none, invalid
			}
			if err = put(tmp, item.Path, data[:item.Size]); err != nil {
				return none, err
			}
			data = data[item.Size:]
		}
		if len(data) != 0 {
			return none, invalid
		}
		if err = windows.MoveFileEx(wide(tmp), wide(target), windows.MOVEFILE_WRITE_THROUGH); err != nil {
			return none, err
		}
	}
	held, e := s.verify(v)
	if e != nil {
		return none, e
	}
	defer held.close()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(target, "octact-cli.exe"), "version")
	cmd.Dir = target
	cmd.SysProcAttr = hidden()
	out, e := cmd.Output()
	if e != nil || !strings.HasPrefix(string(out), "Octact "+v.Tag+" windows/") {
		return none, invalid
	}
	s.log("staged " + v.Tag)
	return v, nil
}

func put(root, name string, data []byte) error {
	dst := filepath.Join(root, name)
	if e := os.MkdirAll(filepath.Dir(dst), 0700); e != nil {
		return e
	}
	f, e := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(data)
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	return closeErr
}

// current.dat is the only commit point. Other files are recoverable indexes.
// Never infer health from an installer exit, a stale marker or a version string.
func (s store) load() (selection, error) {
	a, e := s.read("current.dat")
	if e == nil {
		return a, nil
	}
	if e != invalid && !os.IsNotExist(e) {
		return selection{}, e
	}
	b, err := s.read("good.dat")
	if err != nil || b.Trial != "" || b.Failed {
		return selection{}, e
	}
	if err = s.publish(b); err != nil {
		return selection{}, err
	}
	s.reconcile(b)
	s.log("recovered pointer " + b.Current.Tag)
	return b, nil
}
func (s store) reconcile(a selection) {
	if a.Trial != "" {
		if valid(a.Previous) {
			if old, err := s.read("good.dat"); err != nil || old.Current != a.Previous || old.Trial != "" || !slices.Contains(old.Retired, a.Current) {
				if held, err := s.verify(a.Previous); err == nil {
					held.close()
					if s.write("good.dat", selection{Current: a.Previous, Retired: append(append([]version{}, a.Retired...), a.Current)}) != nil {
						s.log("backup repair pending")
					}
				}
			}
		}
		if st, err := s.read("pending.dat"); err != nil || st.Trial != a.Trial || st.Current != a.Current {
			if s.write("pending.dat", a) != nil {
				s.log("trial index repair pending")
			}
		}
	} else {
		if !a.Failed {
			if old, err := s.read("good.dat"); err != nil || old.Current != a.Current || old.Trial != "" {
				if s.write("good.dat", a) != nil {
					s.log("backup repair pending")
					return
				}
			}
		}
		if err := os.Remove(s.path("pending.dat")); err != nil && !os.IsNotExist(err) {
			s.log("trial cleanup pending")
		}
	}
	if s.syncRecord(a.Current) != nil {
		s.log("registration repair pending")
	}
}

func (s store) publish(a selection) error {
	held, e := s.verify(a.Current)
	if e != nil {
		return e
	}
	defer held.close()
	if e = s.write("current.dat", a); e != nil {
		return e
	}
	s.log("selected " + a.Current.Tag)
	return nil
}

// Called under switch.lock. A late timeout must not undo a confirmation
// by another launch, nor target a different process by PID or window name.
func (s store) expireDesktop(started selection) bool {
	if started.Trial == "" {
		return false
	}
	_ = s.failedTrial(started)
	now, e := s.read("current.dat")
	if e != nil {
		return false
	}
	return now.Current != started.Current || now.Failed || (now.Trial != "" && now.Trial != started.Trial)
}

// Only the exact trial that started the child may consume a failure.
func (s store) failedTrial(started selection) error {
	a, e := s.read("current.dat")
	if e != nil || started.Trial == "" || a.Trial != started.Trial || a.Current != started.Current {
		return invalid
	}
	if !valid(a.Previous) {
		a.Trial = ""
		a.Failed = true
		if e = s.write("current.dat", a); e != nil {
			return e
		}
		s.reconcile(a)
		s.log("startup failed; no confirmed fallback")
		return invalid
	}
	return s.rollback(a.Current.ID)
}
func (s store) rollback(id string) error {
	a, e := s.read("current.dat")
	if e != nil || a.Current.ID != id || !valid(a.Previous) {
		return invalid
	}
	a.Retired = append(a.Retired, a.Current)
	a.Current, a.Previous = a.Previous, version{}
	a.Trial = ""
	a.Failed = false
	if e = s.publish(a); e != nil {
		return e
	}
	s.reconcile(a)
	s.log("rolled back " + a.Current.Tag)
	return nil
}

func nextSelection(a selection, v version) selection {
	if a.Current == v && !a.Failed {
		return a
	}
	if a.Current != v {
		if valid(a.Current) && a.Trial == "" && !a.Failed {
			if valid(a.Previous) && a.Previous != v {
				a.Retired = append(a.Retired, a.Previous)
			}
			a.Previous = a.Current
		} else if valid(a.Current) {
			a.Retired = append(a.Retired, a.Current)
		}
	}
	if v == a.Previous {
		a.Previous = version{}
		a.Trial = ""
	} else {
		var token [32]byte
		rand.Read(token[:])
		a.Trial = digest(token[:])
	}
	a.Current = v
	a.Failed = false
	return a
}

// The installer's private copy supplies the hash from its compiled script.
// A staged tree alone never authorizes a launch.
func (s store) install(op, path, expected string) error {
	data, e := os.ReadFile(path)
	if e != nil || digest(data) != expected {
		return invalid
	}
	end := bytes.IndexByte(data, '\n') + 1
	if end == 0 {
		return invalid
	}
	manifest, v, e := s.decode(data[:end])
	if e != nil {
		return e
	}
	guard, e := s.lock(true)
	if e != nil {
		return e
	}
	defer guard.Close()
	if op == "journal" {
		return s.journal(v, manifest)
	}
	if op == "recover" {
		return s.recoverEntries(manifest, v)
	}
	if op == "abort" {
		staged, err := s.read("staged.dat")
		if err != nil || staged.Current != v {
			return invalid
		}
		if current, err := s.read("current.dat"); err == nil {
			if v != current.Current && v != current.Previous {
				if err := s.cleanup(v, true); err != nil {
					return err
				}
			}
			os.Remove(s.path("staged.dat"))
			s.log("staging canceled")
		}
		return nil
	}
	if op == "resume" {
		st, err := s.read("staged.dat")
		if err != nil || st.Current != v {
			return invalid
		}
		return nil
	}
	if op == "stage" {
		if exists(s.path("current.dat")) || exists(s.path("good.dat")) {
			a, err := s.load()
			if err != nil {
				return err
			}
			// Finish an interrupted retirement before restaging the same ID.
			if exists(s.path(cleanupName(v))) {
				prior, _ := s.read("staged.dat")
				if v == a.Current || v == a.Previous || (!slices.Contains(a.Retired, v) && prior.Current != v) {
					return invalid
				}
				if err := s.cleanup(v, true); err != nil {
					return err
				}
			}
		}
		if prior, err := s.read("staged.dat"); err == nil && prior.Current != v {
			current, err := s.read("current.dat")
			if err == nil && prior.Current != current.Current && prior.Current != current.Previous {
				if err := s.cleanup(prior.Current, true); err != nil {
					return err
				}
			}
		}
		staged := selection{Current: v}
		if !exists(s.path("current.dat")) && exists(filepath.Join(s.root, inventory)) {
			previous, err := s.importFlat()
			if err != nil && !errors.Is(err, errUntrusted) {
				return err
			}
			if err == nil {
				staged.Previous = previous
			} else {
				s.log("legacy layout unverified; no fallback")
			}
		}
		if e = s.write("staged.dat", staged); e != nil {
			return e
		}
		// The Inno mutex excludes a second installer. Readers keep launching
		// the current version during slow copies and the isolated version probe.
		guard.Close()
		if _, e = s.stage(data); e != nil {
			s.log("staging failed")
		}
		return e
	}
	if op != "commit" {
		return invalid
	}
	a, e := s.load()
	if e != nil && (!os.IsNotExist(e) || exists(s.path("good.dat"))) {
		return e
	}
	staged, err := s.read("staged.dat")
	if err != nil || staged.Current != v {
		return invalid
	}
	if !valid(a.Current) || exists(s.path("entries.dat")) {
		for i, name := range s.entries() {
			got, err := imageHash(filepath.Join(s.root, name))
			expected := manifest.Entries["setup-agent.exe"]
			if i == 1 {
				expected = manifest.Entries["setup-gui.exe"]
			}
			if err != nil || got != expected {
				return invalid
			}
		}
	}
	if !valid(a.Current) && valid(staged.Previous) {
		held, err := s.verify(staged.Previous)
		if err != nil {
			return err
		}
		held.close()
		a.Current = staged.Previous
	}
	before := a
	a = nextSelection(a, v)
	if e = s.publish(a); e != nil {
		if valid(before.Current) && s.syncRecord(before.Current) != nil {
			s.log("precommit registration recovery pending")
		}
		s.log("switch failed")
		return e
	}
	// Backups and pending are derived only after publication. If interrupted,
	// launch reconciles them from the authenticated committed selection.
	s.reconcile(a)
	if s.syncRecord(v) != nil {
		// The atomic switch already took effect. Never tell Setup to restore
		// the old launchers or label this a successful update.
		s.log("registry mismatch after commit")
		return errCommitted
	}
	os.Remove(s.path("staged.dat"))
	s.collect(a)
	return nil
}
func exists(p string) bool { _, err := os.Lstat(p); return !os.IsNotExist(err) }

func (s store) collect(a selection) {
	keep := []version{}
	seen := map[string]bool{a.Current.ID: true, a.Previous.ID: true}
	for _, v := range a.Retired {
		if seen[v.ID] {
			continue
		}
		seen[v.ID] = true
		if s.cleanup(v, true) != nil {
			keep = append(keep, v)
			s.log("deferred " + v.Tag)
		}
	}
	if len(keep) != len(a.Retired) {
		a.Retired = keep
		if s.write("current.dat", a) != nil {
			s.log("gc bookkeeping deferred")
		}
	}
}

// Only the uninstaller's copy in a temporary directory may invoke this path.
func (s store) uninstall() error {
	guard, e := s.lock(false)
	if e != nil {
		return e
	}
	defer guard.Close()
	a, e := s.load()
	if e != nil {
		// The helper may have exited after removing the last index and
		// before Inno removed its own files. No version may remain then.
		if os.IsNotExist(e) && !exists(s.path("good.dat")) {
			if entries, err := os.ReadDir(s.path("versions")); err == nil && len(entries) == 0 {
				return nil
			}
		}
		return e
	}
	versions := append([]version{}, a.Retired...)
	if st, err := s.read("staged.dat"); err == nil {
		versions = append(versions, st.Current, st.Previous)
	} else if !os.IsNotExist(err) {
		return err
	}
	// In a retry or downgrade, staged/retired can also name the live tree.
	versions = slices.DeleteFunc(versions, func(v version) bool { return v == a.Current || v == a.Previous })
	versions = append(versions, a.Previous, a.Current)
	for _, v := range versions {
		if valid(v) && s.cleanup(v, false) != nil {
			return invalid
		}
	}
	for _, v := range versions {
		if valid(v) && s.cleanup(v, true) != nil {
			return invalid
		}
	}
	for _, name := range []string{"entries.dat", "staged.dat", "pending.dat", "good.dat", "update.log", "current.dat"} {
		if err := os.Remove(s.path(name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func (s store) confirm(started selection) error {
	a, e := s.read("current.dat")
	if e != nil || a.Current != started.Current {
		return invalid
	}
	if a.Trial == "" && !a.Failed {
		return nil
	}
	if a.Trial != started.Trial {
		return invalid
	}
	a.Trial = ""
	a.Failed = false
	if e = s.write("current.dat", a); e != nil {
		return e
	}
	s.reconcile(a)
	s.log("confirmed " + a.Current.Tag)
	return nil
}
