package app

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"testing/synctest"
	"time"

	p "octact/core/internal/protocol"
	"octact/core/internal/update"
)

func TestPreferencesWriteFailureIsolation(t *testing.T) {
	for _, pending := range []bool{true, false} {
		t.Run(map[bool]string{true: "count", false: "first-star"}[pending], func(t *testing.T) {
			d, h := preferenceFixture(t, true)
			var count uint64
			if pending {
				count = 2
			}
			d.activity = func() (string, uint64) { return "busy", count }
			before, err := os.ReadFile(d.path)
			if err != nil {
				t.Fatal(err)
			}
			h.failWrite = true
			status, err := d.action("window:preferences-status", nil)
			if err != nil || status.Activity != "busy" {
				t.Errorf("status=%+v err=%v", status, err)
			}
			status, err = d.action("window:set-autostart", p.Object{"enabled": true})
			if err != nil || !h.enabled || !status.Autostart {
				t.Errorf("login %v %+v", err, status)
			}
			status, err = d.action("window:open-github", nil)
			if err != nil || h.opens != 1 || h.openedURL != githubPage {
				t.Errorf("open count=%d err=%v", h.opens, err)
			}
			if status.StorageError != "ERR_PREFERENCES_WRITE" || status.Auto || status.StarPrompt || status.AutoPrompt || status.UpdatePrompt {
				t.Errorf("fault not visible %+v", status)
			}
			if _, err = d.action("window:set-auto-check", p.Object{"enabled": false}); err != errPreferences {
				t.Error(err)
			}
			if b, err := os.ReadFile(d.path); err != nil || string(b) != string(before) || d.saved.StarDone || d.saved.Successes != 0 {
				t.Fatal("reported uncommitted changes")
			}
			h.failWrite = false
			status, err = d.action("window:preferences-status", nil)
			if err != nil || !status.Auto || status.StorageError != "" || !status.Autostart {
				t.Fatal("failed recovery", status, err)
			}
			var disk savedPreferences
			b, err := os.ReadFile(d.path)
			if err != nil || json.Unmarshal(b, &disk) != nil || !disk.StarDone || disk.Successes != count {
				t.Fatalf("disk=%+v read=%v", disk, err)
			}
			if h.opens != 1 {
				t.Fatal("browser launched again during recovery")
			}
		})
	}
}

func TestPreferencesBackgroundWriteNotification(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d, h := preferenceFixture(t, false)
		h.failWrite = true
		state := "idle"
		var count uint64 = 2
		d.activity = func() (string, uint64) { return state, count }
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		events := make(chan preferences, 20)
		go d.run(ctx, func(v preferences) { events <- v })
		tick := func() preferences {
			t.Helper()
			d.signal()
			synctest.Wait()
			select {
			case v := <-events:
				return v
			default:
				t.Fatal("missing status during write failure")
				return preferences{}
			}
		}
		first := tick()
		if first.StorageError != "ERR_PREFERENCES_WRITE" || first.AutoPrompt || first.Activity != "idle" {
			t.Fatal(first)
		}
		d.mu.Lock()
		writes := h.writes
		state = "busy"
		count = 4
		d.mu.Unlock()
		next := tick()
		if next.Activity != "busy" || next.Revision <= first.Revision {
			t.Fatal(next)
		}
		time.Sleep(5 * time.Second)
		synctest.Wait()
		d.mu.Lock()
		after := h.writes
		h.failWrite = false
		d.mu.Unlock()
		if after != writes || len(events) != 0 {
			t.Fatal("busy retry or duplicate notification", after, writes, len(events))
		}
		time.Sleep(31 * time.Second)
		synctest.Wait()
		select {
		case v := <-events:
			if v.StorageError != "" || v.Revision <= next.Revision {
				t.Fatal(v)
			}
		default:
			t.Fatal("no recovery event")
		}
		d.mu.Lock()
		saved, attempts := d.saved, h.writes
		d.mu.Unlock()
		if saved.Successes != 4 || attempts != writes+1 {
			t.Fatal("wrong counter or retry", saved, attempts)
		}
	})
}

func TestPreferencesPendingCheckIsNotRecounted(t *testing.T) {
	d, h := preferenceFixture(t, true)
	now := time.Now()
	last := update.Status{Revision: 4, State: "error"}
	h.failWrite = true
	if d.observe(now, false, 2, last) != errPreferences {
		t.Fatal("no error")
	}
	writes := h.writes
	if d.saved.Failures != 0 || d.saved.Successes != 0 {
		t.Fatal("changed durable state")
	}
	for i := 1; i <= 10; i++ {
		if d.observe(now.Add(time.Duration(i)*time.Second), false, 3, last) != errPreferences {
			t.Fatal("reported successful save")
		}
	}
	if h.writes != writes {
		t.Fatal("retry storm")
	}
	status, err := d.action("window:open-github", nil)
	if err != nil || status.StorageError != "ERR_PREFERENCES_WRITE" || h.opens != 1 {
		t.Fatal(status, err)
	}
	h.failWrite = false
	if err := d.observe(now.Add(time.Minute), false, 3, last); err != nil {
		t.Fatal(err)
	}
	if d.saved.Failures != 1 || d.saved.Retry != now.Add(15*time.Minute).Unix() || d.saved.Successes != 3 || !d.saved.StarDone || h.opens != 1 {
		t.Fatal(d.saved, h.opens)
	}
	if err := d.observe(now.Add(2*time.Minute), false, 3, last); err != nil || h.writes != writes+1 {
		t.Fatal(err, h.writes)
	}
}
func TestPreferencesFirstWriteAndConcurrentOpen(t *testing.T) {
	h := &loginFixture{failWrite: true}
	m := update.NewManager(h, "dev", t.TempDir(), nil)
	d := newPreferences(h, t.TempDir(), true, true, m, func() (string, uint64) { return "idle", 0 })
	if d.invalid || d.saved.First != 0 {
		t.Fatal("treated failed creation as a readable file")
	}
	called, finish := make(chan struct{}), make(chan struct{})
	h.onOpen = func() { close(called); <-finish }
	result := make(chan error, 1)
	go func() { _, err := d.action("window:open-github", nil); result <- err }()
	select {
	case <-called:
	case err := <-result:
		t.Fatal(err)
	case <-time.After(3 * time.Second):
		t.Fatal("opener blocked")
	}
	_, err := d.action("window:open-github", nil)
	close(finish)
	if err != p.ErrBusy || <-result != nil || h.opens != 1 {
		t.Fatal(err, h.opens)
	}
	h.failWrite = false
	v, err := d.action("window:preferences-status", nil)
	if err != nil || !v.Auto || v.StorageError != "" || d.saved.First == 0 || !d.saved.StarDone || h.opens != 1 {
		t.Fatal(err, v, h.opens)
	}
}

func TestNativePreferencesSuppressAutomaticChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d, _ := preferenceFixture(t, true)
		d.nativeOnly = true
		before := d.updates.Status().Revision
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go d.run(ctx, func(preferences) {})
		time.Sleep(3 * time.Minute)
		synctest.Wait()
		cancel()
		synctest.Wait()
		if !d.saved.Auto || d.last.Auto || d.last.AutoPrompt || d.updates.Status().Revision != before {
			t.Fatal("native automatic check or saved preference change")
		}
		if _, err := d.action("window:set-auto-check", p.Object{"enabled": true}); err != p.ErrUnavailable {
			t.Fatal(err)
		}
	})
}
