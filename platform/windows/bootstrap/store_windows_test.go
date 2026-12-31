package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func fixture(t *testing.T) (store, version) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "安装 # [x]")
	previousProduct := product
	product = "OctactUnitTestUnregistered"
	t.Cleanup(func() { product = previousProduct })
	s := store{root, "cli"}
	lock, err := s.lock(true)
	if err != nil {
		t.Fatal(err)
	}
	lock.Close()
	return s, fixtureVersion(t, s, "v1.2.3")
}
func fixtureVersion(t *testing.T, s store, tag string) version {
	t.Helper()
	body := []byte("payload" + tag)
	raw, err := json.Marshal(map[string]any{"OctactInstaller": "Octact cli " + tag + " " + runtime.GOARCH + " " + strings.Repeat("a", 40),
		"Files": []any{map[string]any{"Path": "octact-cli.exe", "SHA256": digest(body), "Size": len(body)}}})
	if err != nil {
		t.Fatal(err)
	}
	_, v, err := s.decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := put(s.dir(v), inventory, raw); err != nil {
		t.Fatal(err)
	}
	if err := put(s.dir(v), "octact-cli.exe", body); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestPointerIntegrityAndRollback(t *testing.T) {
	s, old := fixture(t)
	newer := fixtureVersion(t, s, "v2.1.0")
	if e := s.write("good.dat", selection{Current: old}); e != nil {
		t.Fatal(e)
	}
	if e := s.publish(selection{Current: newer, Previous: old}); e != nil {
		t.Fatal(e)
	}
	if _, e := (store{s.root, "desktop"}).read("current.dat"); e == nil {
		t.Fatal("cross-edition pointer")
	}
	if e := os.WriteFile(s.path("current.dat"), []byte("bad"), 0600); e != nil {
		t.Fatal(e)
	}
	a, e := s.load()
	if e != nil || a.Current != old {
		t.Fatal(a, e)
	}
	if e := os.WriteFile(filepath.Join(s.dir(newer), "octact-cli.exe"), []byte("altered"), 0600); e != nil {
		t.Fatal(e)
	}
	if s.publish(selection{Current: newer}) == nil {
		t.Fatal("accepted tampered core")
	}
	a, e = s.load()
	if e != nil || a.Current != old {
		t.Fatal("lost known good")
	}
	if e = s.write("current.dat", selection{Current: version{strings.Repeat("../", 20), "dev"}}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.read("current.dat"); e == nil {
		t.Fatal("accepted path")
	}
}

func TestPinnedCollection(t *testing.T) {
	s, old := fixture(t)
	current := fixtureVersion(t, s, "v2.0.0")
	previous := fixtureVersion(t, s, "v1.5.0")
	a := selection{Current: current, Previous: previous, Retired: []version{old, current, previous}}
	held, e := s.verify(old)
	if e != nil {
		t.Fatal(e)
	}
	s.collect(a)
	if !exists(s.dir(old)) {
		t.Fatal("removed active version")
	}
	held.close()
	s.collect(a)
	if exists(s.dir(old)) || !exists(s.dir(previous)) || !exists(s.dir(current)) {
		t.Fatal("collection boundary")
	}
}

func TestBootstrapChild(t *testing.T) {
	if os.Getenv("OCTACT_BOOT_TEST") != "yes" {
		return
	}
	var args []string
	for i, k := range os.Args {
		if k == "--" {
			args = os.Args[i+1:]
			break
		}
	}
	if len(args) != 3 || args[0] != "中文 & $ 空格" || args[1] != "" || args[2] != "a\"b\\" {
		os.Exit(89)
	}
	if os.Getenv("OCTACT_WAIT") == "yes" {
		time.Sleep(30 * time.Second)
	}
	os.Exit(37)
}
func TestExitAndJob(t *testing.T) {
	t.Setenv("OCTACT_BOOT_TEST", "yes")
	self, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	for _, wait := range []string{"no", "yes"} {
		t.Setenv("OCTACT_WAIT", wait)
		child, job, e := launchCLI(self, []string{"-test.run=^TestBootstrapChild$", "--", "中文 & $ 空格", "", "a\"b\\"})
		if e != nil {
			t.Fatal(e)
		}
		defer windows.CloseHandle(child)
		if wait == "yes" {
			windows.CloseHandle(job)
		} else {
			defer windows.CloseHandle(job)
		}
		w, e := windows.WaitForSingleObject(child, 5000)
		if w != 0 || e != nil {
			t.Fatal("orphan", w, e)
		}
		var exit uint32
		if e = windows.GetExitCodeProcess(child, &exit); e != nil || wait == "no" && exit != 37 {
			t.Fatal(exit, e)
		}
	}
}

func TestInterruptedEntryExchange(t *testing.T) {
	s, v := fixture(t)
	exe := filepath.Join(s.root, "octact-cli.exe")
	saved := filepath.Join(s.root, ".octact-pending", "0")
	if err := os.Mkdir(filepath.Dir(saved), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.journal(v, manifest{}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(exe, saved); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	m := manifest{Entries: map[string]string{"setup-agent.exe": digest([]byte("next"))}}
	if s.recoverEntries(m, v) == nil {
		t.Fatal("overwrote unknown entry")
	}
	if err := os.WriteFile(exe, []byte("next"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.recoverEntries(m, v); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(exe); string(got) != "old" || exists(saved) {
		t.Fatal("incomplete rollback")
	}
}

func TestRejectUnsafeMemberAndHardlink(t *testing.T) {
	s, v := fixture(t)
	raw, err := os.ReadFile(filepath.Join(s.dir(v), inventory))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../target", "/target", "a/../target", "C:/target", "foo:bar", "CON", "foo./bar"} {
		if _, _, e := s.decode([]byte(strings.Replace(string(raw), "octact-cli.exe", name, 1))); e == nil {
			t.Fatal("accepted", name)
		}
	}
	alias := filepath.Join(s.root, "outside")
	if err := os.Link(filepath.Join(s.dir(v), "octact-cli.exe"), alias); err != nil {
		t.Fatal(err)
	}
	if s.cleanup(v, false) == nil {
		t.Fatal("unexpected hardlink removal")
	}
	if !exists(alias) {
		t.Fatal("removed unrelated file")
	}
}

func TestDiskBudgetAndBadPack(t *testing.T) {
	for _, tc := range []struct {
		free, need uint64
		ok         bool
	}{{1, 1, false}, {1 << 20, 80 << 20, false}, {96 << 20, 80 << 20, true}} {
		if (checkSpace(tc.free, tc.need) == nil) != tc.ok {
			t.Fatal(tc)
		}
	}
	s, old := fixture(t)
	if err := s.publish(selection{Current: old}); err != nil {
		t.Fatal(err)
	}
	pack := filepath.Join(s.root, "bad.bin")
	if err := os.WriteFile(pack, []byte("not a verified payload"), 0600); err != nil {
		t.Fatal(err)
	}
	if s.install("stage", pack, strings.Repeat("a", 64)) == nil {
		t.Fatal("accepted altered payload")
	}
	a, err := s.load()
	if err != nil || a.Current != old {
		t.Fatal("changed selection", err)
	}
}

func TestConfirmedSelectionAndTwoIncompleteUpdates(t *testing.T) {
	s, base := fixture(t)
	second := fixtureVersion(t, s, "v1.2.4")
	third := fixtureVersion(t, s, "v1.2.5")
	publish := func(a selection) {
		t.Helper()
		if err := s.publish(a); err != nil {
			t.Fatal(err)
		}
	}
	first := nextSelection(selection{}, base)
	publish(first)
	s.reconcile(first)
	if exists(s.path("good.dat")) || !exists(s.path("pending.dat")) {
		t.Fatal("first launch was never confirmed")
	}
	if err := s.confirm(first); err != nil {
		t.Fatal(err)
	}
	if s.failedTrial(first) == nil {
		t.Fatal("late first failure")
	}
	a, _ := s.load()
	if a.Trial != "" || exists(s.path("pending.dat")) {
		t.Fatal("pending after confirmation")
	}
	trial2 := nextSelection(a, second)
	publish(trial2)
	// Simulate process death between publication and the derived indexes.
	recovered, e := s.load()
	if e != nil {
		t.Fatal(e)
	}
	s.reconcile(recovered)
	pending, e := s.read("pending.dat")
	if e != nil || pending.Trial != trial2.Trial {
		t.Fatal("lost trial")
	}
	trial3 := nextSelection(recovered, third)
	if trial3.Previous != base {
		t.Fatal("unconfirmed predecessor promoted")
	}
	publish(trial3)
	if s.failedTrial(trial2) == nil || s.confirm(trial2) == nil {
		t.Fatal("obsolete trial accepted")
	}
	if err := s.failedTrial(trial3); err != nil {
		t.Fatal(err)
	}
	a, e = s.load()
	if e != nil || a.Current != base || a.Trial != "" || exists(s.path("pending.dat")) {
		t.Fatal("failed rollback", e)
	}
	retry := nextSelection(a, third)
	publish(retry)
	if retry.Trial == trial3.Trial || s.failedTrial(trial3) == nil {
		t.Fatal("stale failure consumed retry")
	}
	if err := s.confirm(retry); err != nil {
		t.Fatal(err)
	}
	if s.failedTrial(retry) == nil {
		t.Fatal("late failure reverted confirmed version")
	}
	a, _ = s.load()
	if a.Current != third || a.Trial != "" || exists(s.path("pending.dat")) {
		t.Fatal("confirmation did not persist")
	}
}

func TestNoFallbackNeverMarksFailedFreshInstallGood(t *testing.T) {
	s, v := fixture(t)
	trial := nextSelection(selection{}, v)
	if e := s.publish(trial); e != nil {
		t.Fatal(e)
	}
	s.reconcile(trial)
	if s.failedTrial(trial) == nil {
		t.Fatal("no fallback")
	}
	failed, e := s.read("current.dat")
	if e != nil || !failed.Failed || exists(s.path("pending.dat")) || exists(s.path("good.dat")) {
		t.Fatal("false health")
	}
	if s.confirm(trial) == nil {
		t.Fatal("late confirmation")
	}
	retry := nextSelection(failed, v)
	if retry.Trial == "" || retry.Trial == trial.Trial || retry.Failed || valid(retry.Previous) {
		t.Fatal("bad retry")
	}
}

func TestTrialExpiryIsScopedToItsChild(t *testing.T) {
	s, base := fixture(t)
	candidate := fixtureVersion(t, s, "v1.3.0")
	trial := nextSelection(selection{Current: base}, candidate)
	if e := s.publish(trial); e != nil {
		t.Fatal(e)
	}
	if !s.expireDesktop(trial) {
		t.Fatal("late process not notified")
	}
	current, e := s.load()
	if e != nil || current.Current != base || current.Trial != "" || exists(s.path("pending.dat")) {
		t.Fatal("rollback incomplete", e)
	}
	if s.expireDesktop(current) {
		t.Fatal("ordinary launch revoked")
	}
	retry := nextSelection(current, candidate)
	if e = s.publish(retry); e != nil {
		t.Fatal(e)
	}
	if !s.expireDesktop(trial) {
		t.Fatal("old child still active")
	}
	if s.confirm(trial) == nil {
		t.Fatal("stale trial confirmed a retry")
	}
	if e = s.confirm(retry); e != nil {
		t.Fatal(e)
	}
	if s.expireDesktop(retry) || s.expireDesktop(trial) {
		t.Fatal("confirmed version revoked")
	}
	now, e := s.load()
	if e != nil || now.Current != candidate || now.Trial != "" {
		t.Fatal("late notification rolled back a confirmed version")
	}
}

func TestFlatTrustMatrix(t *testing.T) {
	if len(legacyStreams) != 12 {
		t.Fatal("unexpected flat migration set")
	}
	seen := map[string]bool{}
	for _, edition := range []string{"desktop", "cli"} {
		for _, arch := range []string{"amd64", "arm64"} {
			for _, tag := range []string{"v0.3.0", "v0.4.0", "v0.5.0"} {
				key := edition + " " + tag + " " + arch
				sum := legacyStreams[key]
				if !hexID.MatchString(sum) || seen[sum] {
					t.Fatal("missing or duplicate stream", key)
				}
				seen[sum] = true
			}
		}
	}
}

func TestMissingInstallParents(t *testing.T) {
	base := t.TempDir()
	s := store{filepath.Join(base, "新用户 甲", "Programs", "Octact"), "desktop"}
	if guard, err := s.lock(false); err == nil {
		guard.Close()
		t.Fatal("launch created directories")
	}
	if exists(filepath.Join(base, "新用户 甲")) {
		t.Fatal("launch changed disk")
	}
	guard, err := s.lock(true)
	if err != nil {
		t.Fatal(err)
	}
	guard.Close()
	if err := put(base, "file", []byte("keep")); err != nil {
		t.Fatal(err)
	}
	s.root = filepath.Join(base, "file", "child", "Octact")
	if guard, err = s.lock(true); err == nil {
		guard.Close()
		t.Fatal("accepted file as parent")
	}
}
func TestUnexpectedMemberDefersWholeTree(t *testing.T) {
	s, v := fixture(t)
	a := selection{Current: fixtureVersion(t, s, "v2.0.0"), Retired: []version{v}}
	if e := s.publish(a); e != nil {
		t.Fatal(e)
	}
	if err := put(s.dir(v), "extra", []byte("keep")); err != nil {
		t.Fatal(err)
	}
	s.collect(a)
	if held, e := s.verify(v); e != nil {
		t.Error("partial deletion before checking extra files", e)
	} else {
		held.close()
	}
	if err := os.Remove(filepath.Join(s.dir(v), "extra")); err != nil {
		t.Fatal(err)
	}
	s.collect(a)
	if exists(s.dir(v)) {
		t.Fatal("retry left retired version")
	}
}

func TestCleanupResumesOnlyAuthenticatedDeletion(t *testing.T) {
	s, v := fixture(t)
	current := fixtureVersion(t, s, "v2.0.0")
	previous := fixtureVersion(t, s, "v1.1.1")
	a := selection{Current: current, Previous: previous, Retired: []version{v}}
	if e := s.publish(a); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(s.dir(v), "octact-cli.exe")
	raw, err := s.inventoryBytes(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	s.collect(a)
	if !exists(s.dir(v)) || exists(s.path(cleanupName(v))) {
		t.Fatal("accepted missing file with no journal")
	}
	// Model the state after deletion of the first member, before INSTALL.json.
	if err := s.write(cleanupName(v), selection{Current: v, Cleanup: raw}); err != nil {
		t.Fatal(err)
	}
	if held, err := s.verify(v); err == nil {
		held.close()
		t.Fatal("launch accepted a partial tree")
	}
	remaining := filepath.Join(s.dir(v), inventory)
	if err := os.WriteFile(remaining, []byte("unknown"), 0600); err != nil {
		t.Fatal(err)
	}
	if s.uninstall() == nil {
		t.Fatal("accepted modified remainder")
	}
	for _, live := range []version{current, previous} {
		held, err := s.verify(live)
		if err != nil {
			t.Fatal(err)
		}
		held.close()
	}
	if err := os.WriteFile(remaining, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := put(s.dir(v), "extra", []byte("keep")); err != nil {
		t.Fatal(err)
	}
	s.collect(a)
	if !exists(remaining) {
		t.Fatal("deleted files with unknown member")
	}
	if err := os.Remove(filepath.Join(s.dir(v), "extra")); err != nil {
		t.Fatal(err)
	}
	held, err := pin(remaining, int64(len(raw)), v.ID)
	if err != nil {
		t.Fatal(err)
	}
	s.collect(a)
	held.Close()
	if !exists(remaining) {
		t.Fatal("removed locked file")
	}
	if err := os.Remove(remaining); err != nil {
		t.Fatal(err)
	}
	s.collect(a)
	if exists(s.dir(v)) || exists(s.path(cleanupName(v))) {
		t.Fatal("retry left empty tree or journal")
	}
	if err := s.uninstall(); err != nil {
		t.Fatal(err)
	}
	if err := s.uninstall(); err != nil {
		t.Fatal("retry after helper success", err)
	}
}
func TestCleanupJournalBoundToVersion(t *testing.T) {
	s, v := fixture(t)
	other := fixtureVersion(t, s, "v2.0.0")
	raw, err := s.inventoryBytes(other)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.write(cleanupName(v), selection{Current: v, Cleanup: raw}); err != nil {
		t.Fatal(err)
	}
	if s.cleanup(v, true) == nil {
		t.Fatal("accepted another manifest")
	}
	if err := os.WriteFile(s.path(cleanupName(v)), []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if s.cleanup(v, true) == nil {
		t.Fatal("accepted corrupted journal")
	}
	held, err := s.verify(v)
	if err != nil {
		t.Fatal(err)
	}
	held.close()
}

func TestDesktopLoginArgs(t *testing.T) {
	t.Setenv("OCTACT_HOME", "")
	dir := t.TempDir()
	if !desktopArgs([]string{"--autostart"}) || !desktopArgs([]string{"--instance-dir", dir}) || desktopArgs([]string{"--autostart", "--instance-dir", dir}) || desktopArgs([]string{"--instance-dir", "relative"}) {
		t.Fatal("launcher argument boundary")
	}
	t.Setenv("OCTACT_HOME", dir)
	if desktopArgs([]string{"--autostart"}) {
		t.Fatal("login cannot target a custom instance")
	}
}
