package app

import (
	p "octact/core/internal/protocol"
	"octact/core/internal/update"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type loginFixture struct {
	reads, opens, writes int
	bridgeUpdateHost
	enabled, failWrite, failOpen bool
	access                       error
	openedURL                    string
	onOpen                       func()
}

func (h *loginFixture) LoginEnabled() (bool, error) { h.reads++; return h.enabled, h.access }
func (h *loginFixture) SetLoginEnabled(on bool) error {
	if h.access != nil {
		return h.access
	}
	h.enabled = on
	return nil
}
func (h *loginFixture) Replace(a, b string) error {
	h.writes++
	if h.failWrite {
		return os.ErrPermission
	}
	return os.Rename(a, b)
}
func (h *loginFixture) OpenUpdateTarget(url string) error {
	h.opens++
	h.openedURL = url
	if h.onOpen != nil {
		h.onOpen()
	}
	if h.failOpen {
		return os.ErrInvalid
	}
	return nil
}

func preferenceFixture(t *testing.T, fresh bool) (*desktopPreferences, *loginFixture) {
	t.Helper()
	h := &loginFixture{}
	dir := filepath.Join(t.TempDir(), "偏好 & 🧭")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	m := update.NewManager(h, "dev", dir, nil)
	return newPreferences(h, dir, fresh, true, m, func() (string, uint64) { return "idle", 0 }), h
}

func TestPreferencesNoIdleLoginIO(t *testing.T) {
	d, h := preferenceFixture(t, true)
	v, err := d.action("window:preferences-status", nil)
	if err != nil {
		t.Fatal(err)
	}
	h.enabled = true
	for i := range 120 {
		if d.snapshot(time.Now().Add(time.Duration(i)*time.Second), false) != v {
			t.Fatal("background login I/O")
		}
	}
	if h.reads != 1 {
		t.Fatal(h.reads)
	}
	next, err := d.action("window:preferences-status", nil)
	if err != nil || !next.Autostart || next.Revision <= v.Revision || h.reads != 2 {
		t.Fatal(next, h.reads, err)
	}
}

func TestPreferencesMigrationAndReadback(t *testing.T) {
	for _, fresh := range []bool{false, true} {
		before := time.Now()
		d, h := preferenceFixture(t, fresh)
		if d.start.Before(before.Add(time.Minute)) || d.start.After(time.Now().Add(2*time.Minute)) {
			t.Fatal("jitter")
		}
		v, err := d.action("window:preferences-status", nil)
		if err != nil || v.Auto != fresh || v.AutoPrompt == fresh || v.Autostart || v.Access != "ok" {
			t.Fatal(v, err)
		}
		if _, err = d.action("window:set-auto-check", p.Object{"enabled": true, "listen_addr": "draft"}); err != p.ErrParams {
			t.Fatal(err)
		}
		w, err := d.action("window:set-autostart", p.Object{"enabled": true})
		if err != nil || !w.Autostart || w.Auto != fresh || w.Revision <= v.Revision {
			t.Fatal(w, err)
		}
		h.enabled = false
		h.access = os.ErrPermission
		w, err = d.action("window:preferences-status", nil)
		if err != nil || w.Access != "denied" || w.Autostart {
			t.Fatal(w, err)
		}
		if _, err = d.action("window:set-autostart", p.Object{"enabled": true}); err != p.Code("ERR_AUTOSTART") {
			t.Fatal(err)
		}
		w, err = d.action("window:set-auto-check", p.Object{"enabled": false})
		if err != nil || w.Auto || w.AutoPrompt {
			t.Fatal(w, err)
		}
		h.failWrite = true
		if _, err = d.action("window:set-auto-check", p.Object{"enabled": true}); err != errPreferences || d.saved.Auto {
			t.Fatal("write rollback", err)
		}
		h.failWrite = false
		d = newPreferences(h, filepath.Dir(d.path), false, false, d.updates, d.activity)
		w, err = d.action("window:preferences-status", nil)
		if err != nil || w.Auto || w.AutoPrompt || w.Access != "unsupported" {
			t.Fatal(w, err)
		}
		if _, err = d.action("window:set-autostart", p.Object{"enabled": true}); err != p.ErrUnavailable {
			t.Fatal(err)
		}
	}
}

func TestPreferencesClaim(t *testing.T) {
	d, h := preferenceFixture(t, false)
	d.saved.First = time.Now().Add(-73 * time.Hour).Unix()
	d.activity = func() (string, uint64) { return "unknown", 5 }
	claim := func(kind string) error { _, err := d.action("window:claim-prompt", p.Object{"kind": kind}); return err }
	if claim("auto_check") != p.ErrBusy {
		t.Fatal("unknown activity")
	}
	d.activity = func() (string, uint64) { return "busy", 5 }
	if claim("auto_check") != p.ErrBusy {
		t.Fatal("busy")
	}
	d.activity = func() (string, uint64) { return "idle", 5 }
	if claim("star") != p.ErrBusy {
		t.Fatal("priority")
	}
	for _, kind := range []string{"auto_check", "star"} {
		var wg sync.WaitGroup
		errs := make(chan error, 10)
		for range 10 {
			wg.Go(func() { errs <- claim(kind) })
		}
		wg.Wait()
		close(errs)
		wins := 0
		for err := range errs {
			if err == nil {
				wins++
			} else if err != p.ErrBusy {
				t.Fatal(err)
			}
		}
		if wins != 1 || claim("star") != p.ErrBusy {
			t.Fatal(wins)
		}
		d = newPreferences(h, filepath.Dir(d.path), false, true, d.updates, func() (string, uint64) { return "idle", 0 })
	}
	if claim("star") != p.ErrBusy {
		t.Fatal("repeated invitation")
	}
}

func TestPreferencesFixedGitHub(t *testing.T) {
	d, h := preferenceFixture(t, true)
	h.failOpen = true
	if _, err := d.action("window:open-github", p.Object{"url": "https://example.org"}); err != p.ErrParams || d.saved.StarDone {
		t.Fatal(err)
	}
	if _, err := d.action("window:open-github", nil); err != p.Code("ERR_UPDATE_OPEN") || !d.saved.StarDone || h.openedURL != "https://github.com/Rowe1104/Octact" {
		t.Fatal(err)
	}
	h.failOpen = false
	if _, err := d.action("window:open-github", nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.path, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	bad := newPreferences(h, filepath.Dir(d.path), true, true, d.updates, d.activity)
	if v, err := bad.action("window:preferences-status", nil); err != nil || v.StorageError != "ERR_PREFERENCES" || bad.saved.Auto {
		t.Fatal("corrupt state", err)
	}
}

func TestCorruptPreferencesIsolateActions(t *testing.T) {
	d, h := preferenceFixture(t, true)
	original, err := os.ReadFile(d.path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(d.path, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	d = newPreferences(h, filepath.Dir(d.path), false, true, d.updates, d.activity)
	status, err := d.action("window:preferences-status", nil)
	if err != nil || status.Activity != "idle" || status.Auto || status.AutoPrompt || status.StarPrompt {
		t.Fatalf("activity unavailable: %+v %v", status, err)
	}
	if err := d.sync(time.Now()); err != nil {
		t.Fatal("shutdown flush", err)
	}
	if _, err = d.action("window:set-auto-check", p.Object{"enabled": true}); err != errPreferences {
		t.Fatal(err)
	}
	if _, err = d.action("window:set-autostart", p.Object{"enabled": true}); err != nil || !h.enabled {
		t.Fatal(err)
	}
	if _, err = d.action("window:open-github", nil); err != nil || h.openedURL != githubPage {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(d.path); err != nil || string(raw) != "{broken" {
		t.Fatal("corrupt file overwritten")
	}
	if err = os.WriteFile(d.path, original, 0600); err != nil {
		t.Fatal(err)
	}
	status, err = d.action("window:preferences-status", nil)
	if err != nil || !status.Auto || !status.Autostart || !d.saved.StarDone {
		t.Fatal("repair not reloaded", status, err)
	}
}

func TestPreferencesDueAndSnooze(t *testing.T) {
	now := time.Unix(2000000000, 0)
	d, h := preferenceFixture(t, true)
	s := d.saved
	s.record(now, update.Status{State: "error", RateLimitReset: now.Add(time.Hour).Unix()})
	if s.due(now.Add(59*time.Minute)) || !s.due(now.Add(time.Hour)) {
		t.Fatal("rate limit")
	}
	s.record(now, update.Status{State: "error"})
	if s.due(now.Add(29*time.Minute)) || !s.due(now.Add(30*time.Minute)) {
		t.Fatal("backoff")
	}
	s.record(now, update.Status{State: "available"})
	if s.due(now.Add(23*time.Hour)) || !s.due(now.Add(24*time.Hour)) || s.Failures != 0 {
		t.Fatal("cadence")
	}
	s.Snoozed, s.Until = "v1.2.3", now.Add(24*time.Hour).Unix()
	if err := d.save(s); err != nil {
		t.Fatal(err)
	}
	d = newPreferences(h, filepath.Dir(d.path), false, true, d.updates, d.activity)
	prompt := func(version string, at time.Time) bool {
		v := preferences{Activity: "idle"}
		d.prompts(&v, update.Status{State: "available", Latest: version}, at)
		return v.UpdatePrompt
	}
	if prompt("v1.2.3", now) || !prompt("v1.2.4", now) || !prompt("v1.2.3", now.Add(24*time.Hour)) {
		t.Fatal("version suppression")
	}
	d.saved.Auto = false
	if prompt("v1.2.4", now) {
		t.Fatal("explicit opt-out")
	}
}
