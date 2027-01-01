package app

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"time"

	p "octact/core/internal/protocol"
	"octact/core/internal/update"
	"octact/core/ports"
)

const githubPage = "https://github.com/Rowe1104/Octact"
const errPreferences = p.Code("ERR_PREFERENCES")

type preferences struct {
	StorageError string `json:"storage_error,omitempty"`
	Revision     uint64 `json:"revision"`
	Autostart    bool   `json:"autostart"`
	Access       string `json:"autostart_access"`
	Auto         bool   `json:"auto_check"`
	Activity     string `json:"activity"`
	UpdatePrompt bool   `json:"update_prompt"`
	AutoPrompt   bool   `json:"auto_check_prompt"`
	StarPrompt   bool   `json:"star_prompt"`
}

// Separate from network configuration and never exposed via the local API.
type savedPreferences struct {
	First     int64  `json:"first_use"`
	Successes uint64 `json:"successes"`
	Auto      bool   `json:"auto_check"`
	Offer     bool   `json:"offer_auto_check"`
	StarDone  bool   `json:"star_done"`
	Snoozed   string `json:"snoozed_version,omitempty"`
	Until     int64  `json:"snoozed_until,omitempty"`
	Checked   int64  `json:"checked,omitempty"`
	Retry     int64  `json:"retry_after,omitempty"`
	Failures  int    `json:"failures,omitempty"`
}

type desktopPreferences struct {
	nativeOnly bool
	mu         sync.Mutex
	saved      savedPreferences
	// Only passive changes may be retried. Failed interactive writes roll back.
	pending           *savedPreferences
	retryWrite        time.Time
	opening           bool
	path              string
	host              ports.Host
	login             ports.LoginStartup
	updates           *update.Manager
	activity          func() (string, uint64)
	last              preferences
	recorded, counted uint64
	start             time.Time
	claimed           bool
	invalid           bool
	starOpened        bool
	changed           chan struct{}
}

func newPreferences(h ports.Host, dir string, fresh, standard bool, m *update.Manager, activity func() (string, uint64)) *desktopPreferences {
	now := time.Now()
	d := &desktopPreferences{path: filepath.Join(dir, "desktop-preferences.json"), host: h, updates: m, activity: activity,
		start: now.Add(time.Duration(60+rand.IntN(61)) * time.Second), changed: make(chan struct{}, 1)}
	if standard {
		d.login, _ = h.(ports.LoginStartup)
	}
	if _, err := os.Lstat(d.path); errors.Is(err, os.ErrNotExist) {
		initial := savedPreferences{First: now.Unix(), Auto: fresh, Offer: !fresh}
		if d.save(initial) != nil {
			d.pending = &initial
		}
	} else {
		d.reload()
	}
	return d
}

// Only explicit reads retry a damaged file. Never replace it with defaults.
func (d *desktopPreferences) reload() {
	d.invalid = true
	info, err := os.Lstat(d.path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 || d.host.CheckFile(d.path) != nil {
		return
	}
	b, err := os.ReadFile(d.path)
	if err != nil {
		return
	}
	var s savedPreferences
	if _, err := p.ParseStrictJSON(b, 4096); err != nil || json.Unmarshal(b, &s) != nil || s.First <= 0 || s.Failures < 0 || s.Failures > 7 || s.Successes > 5 || s.Auto && s.Offer {
		return
	}
	d.saved = s
	d.invalid = false
}

func (d *desktopPreferences) blocked() bool { return d.invalid || !d.retryWrite.IsZero() }

func (d *desktopPreferences) save(next savedPreferences) error {
	if d.invalid {
		return errPreferences
	}
	if next == d.saved && d.retryWrite.IsZero() {
		return nil
	}
	b, err := json.Marshal(next)
	if err != nil || ports.SaveState(d.host, d.path, b) != nil {
		if d.retryWrite.IsZero() {
			d.updates.DisableAutomatic()
			d.signal()
		}
		d.retryWrite = time.Now().Add(30 * time.Second)
		return errPreferences
	}
	d.retryWrite = time.Time{}
	d.saved = next
	return nil
}

func (s *savedPreferences) record(now time.Time, status update.Status) {
	s.Retry = status.RateLimitReset
	if status.State == "error" {
		s.Failures = min(7, s.Failures+1)
		s.Retry = max(s.Retry, now.Add(time.Minute*15<<(s.Failures-1)).Unix())
		return
	}
	s.Checked = now.Unix()
	s.Failures = 0
}

func (s savedPreferences) due(now time.Time) bool {
	return s.Auto && now.Unix() >= s.Retry && (s.Checked == 0 || now.Sub(time.Unix(s.Checked, 0)) >= 24*time.Hour)
}

// Stage each observation exactly once even during a storage outage.
// saved remains the last committed value. Only an explicit reread, the
// retry deadline or shutdown can retry a failed write.
func (d *desktopPreferences) sync(now time.Time) error {
	return d.flush(now, true)
}

func (d *desktopPreferences) flush(now time.Time, force bool) error {
	if d.invalid {
		return nil
	}
	_, success := d.activity()
	return d.observe(now, force, success, d.updates.LastCheck())
}

func (d *desktopPreferences) observe(now time.Time, force bool, success uint64, last update.Status) error {
	next := d.saved
	if d.pending != nil {
		next = *d.pending
	}
	if !next.StarDone && success > d.counted {
		next.Successes = min(5, next.Successes+(success-d.counted))
		d.counted = success
	}
	next.StarDone = next.StarDone || d.starOpened
	if last.Revision > d.recorded {
		next.record(now, last)
		d.recorded = last.Revision
	}
	if !force && now.Before(d.retryWrite) {
		d.pending = &next
		return errPreferences
	}
	if err := d.save(next); err != nil {
		d.pending = &next
		return err
	}
	d.pending = nil
	return nil
}

func (d *desktopPreferences) snapshot(now time.Time, refreshLogin bool) preferences {
	v := preferences{Revision: d.last.Revision, Access: "unsupported", Auto: d.saved.Auto}
	// Native login state may require several registry or filesystem reads.
	// Refresh on explicit reads (including focus/visibility changes) and writes,
	// never on unrelated background activity ticks.
	if !refreshLogin && d.last.Revision > 0 {
		v.Autostart, v.Access = d.last.Autostart, d.last.Access
	} else if d.login != nil {
		on, err := d.login.LoginEnabled()
		switch {
		case err == nil:
			v.Autostart, v.Access = on, "ok"
		case errors.Is(err, os.ErrPermission):
			v.Access = "denied"
		case errors.Is(err, errors.ErrUnsupported):
		default:
			v.Access = "unknown"
		}
	}
	v.Activity, _ = d.activity()
	if d.invalid {
		v.Auto = false
		v.StorageError = errPreferences.Error()
	} else if !d.retryWrite.IsZero() {
		v.Auto = false
		v.StorageError = "ERR_PREFERENCES_WRITE"
	} else {
		d.prompts(&v, d.updates.Status(), now)
	}
	if d.nativeOnly {
		v.Auto, v.AutoPrompt, v.UpdatePrompt = false, false, false
	}
	if v != d.last {
		v.Revision++
		d.last = v
	}
	return v
}

func (d *desktopPreferences) prompts(v *preferences, u update.Status, now time.Time) {
	s := d.saved
	if v.Activity == "idle" {
		switch u.State {
		case "available":
			v.UpdatePrompt = s.Auto && (s.Snoozed != u.Latest || now.Unix() >= s.Until)
		case "idle", "up_to_date", "ahead", "error":
			if !d.claimed && (u.Latest == "" || u.State != "error") {
				v.AutoPrompt = s.Offer
				v.StarPrompt = !s.Offer && !s.StarDone && s.Successes >= 5 && now.Sub(time.Unix(s.First, 0)) > 72*time.Hour
			}
		}
	}
}

func (d *desktopPreferences) signal() {
	select {
	case d.changed <- struct{}{}:
	default:
	}
}

func (d *desktopPreferences) action(url string, args p.Object) (preferences, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	if d.invalid && url == "window:preferences-status" && len(args) == 0 {
		d.reload()
	}
	// A failed flush must not suppress activity updates or native controls.
	_ = d.flush(now, url == "window:preferences-status" && len(args) == 0)
	if d.blocked() && url != "window:preferences-status" && url != "window:open-github" && url != "window:set-autostart" {
		return preferences{}, errPreferences
	}
	next := d.saved
	enabled, flag := args["enabled"].(bool)
	switch url {
	case "window:preferences-status":
		if len(args) != 0 {
			return preferences{}, p.ErrParams
		}
	case "window:set-autostart":
		if len(args) != 1 || !flag {
			return preferences{}, p.ErrParams
		}
		if d.login == nil {
			return preferences{}, p.ErrUnavailable
		}
		if err := d.login.SetLoginEnabled(enabled); err != nil {
			return preferences{}, p.Code("ERR_AUTOSTART")
		}
		if on, err := d.login.LoginEnabled(); err != nil || on != enabled {
			return preferences{}, p.Code("ERR_AUTOSTART")
		}
	case "window:set-auto-check":
		if d.nativeOnly {
			return preferences{}, p.ErrUnavailable
		}
		if len(args) != 1 || !flag {
			return preferences{}, p.ErrParams
		}
		next.Auto, next.Offer = enabled, false
	case "window:snooze-update":
		tag, _ := args["version"].(string)
		if len(args) != 1 || tag == "" {
			return preferences{}, p.ErrParams
		}
		u := d.updates.Status()
		if u.State != "available" || tag != u.Latest {
			return preferences{}, p.ErrBusy
		}
		next.Snoozed, next.Until = tag, now.Add(24*time.Hour).Unix()
	case "window:claim-prompt":
		kind, _ := args["kind"].(string)
		if len(args) != 1 || kind != "auto_check" && kind != "star" {
			return preferences{}, p.ErrParams
		}
		v := d.snapshot(now, false)
		if kind == "star" && v.StarPrompt {
			next.StarDone = true
		} else if kind == "auto_check" && v.AutoPrompt {
			next.Offer = false
		} else {
			return preferences{}, p.ErrBusy
		}
	case "window:open-github":
		if len(args) != 0 {
			return preferences{}, p.ErrParams
		}
		if d.opening {
			return preferences{}, p.ErrBusy
		}
		d.starOpened = true
		next.StarDone = true
	default:
		return preferences{}, p.ErrParams
	}
	if !d.blocked() {
		if err := d.save(next); err != nil && url != "window:open-github" {
			return preferences{}, err
		}
	}
	if url == "window:claim-prompt" {
		d.claimed = true
	}
	if url == "window:set-auto-check" && !next.Auto {
		d.updates.DisableAutomatic()
	}
	d.signal()
	if url == "window:open-github" {
		d.opening = true
		opener, ok := d.host.(ports.UpdateOpener)
		d.mu.Unlock()
		failed := !ok || opener.OpenUpdateTarget(githubPage) != nil
		d.mu.Lock()
		d.opening = false
		if failed {
			return preferences{}, p.Code("ERR_UPDATE_OPEN")
		}
	}
	return d.snapshot(now, url == "window:preferences-status" || url == "window:set-autostart"), nil
}

func (d *desktopPreferences) run(ctx context.Context, notify func(preferences)) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var sent uint64
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-d.changed:
		}
		d.mu.Lock()
		now := time.Now()
		if ctx.Err() != nil {
			d.mu.Unlock()
			continue
		}
		// A write fault is part of the snapshot; do not suppress notifications.
		_ = d.flush(now, false)
		if !d.nativeOnly && !d.blocked() && !now.Before(d.start) && d.saved.due(now) {
			_ = d.updates.Automatic(ctx, d.recorded)
		}
		v := d.snapshot(now, false)
		d.mu.Unlock()
		if v.Revision > sent {
			sent = v.Revision
			notify(v)
		}
	}
}

func preferenceAction(url string) bool {
	switch url {
	case "window:preferences-status", "window:set-autostart", "window:set-auto-check", "window:snooze-update", "window:claim-prompt", "window:open-github":
		return true
	}
	return false
}
