package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"octact/core/ports"
)

// Status is a value snapshot. Installer paths are local-only and never
// accepted back as inputs from the renderer.
type Status struct {
	AutoChecking        bool   `json:"auto_checking,omitempty"`
	Revision            uint64 `json:"revision"`
	InstallerStarted    bool   `json:"installer_started"`
	State               string `json:"state"`
	Current             string `json:"current"`
	Latest              string `json:"latest,omitempty"`
	ReleaseNotes        string `json:"release_notes,omitempty"`
	AssetName           string `json:"asset_name,omitempty"`
	SHA256              string `json:"sha256,omitempty"`
	ImmutableUnverified bool   `json:"immutable_unverified"`
	RateLimitReset      int64  `json:"rate_limit_reset,omitempty"`
	DownloadedBytes     int64  `json:"downloaded_bytes"`
	TotalBytes          int64  `json:"total_bytes"`
	Percent             int    `json:"percent"`
	BytesPerSec         int64  `json:"bytes_per_sec"`
	Path                string `json:"path,omitempty"`
	Directory           string `json:"directory,omitempty"`
	Command             string `json:"command,omitempty"`
	ErrorCode           string `json:"error_code,omitempty"`
	Message             string `json:"message,omitempty"`
}

type Manager struct {
	mu         sync.Mutex
	status     Status
	cancel     context.CancelFunc
	done       chan struct{}
	closed     bool
	automatic  bool
	discarding bool
	previous   Status
	checked    Status
	reserve    func() (func(), bool)
	notify     func(Status)
	dir        string
	lookup     lookup
	launcher   ports.WindowsInstaller
}

func NewManager(host Host, current, updatesDir string, notify func(Status)) *Manager {
	system, arch := host.Target()
	launcher, _ := host.(ports.WindowsInstaller)
	return &Manager{status: Status{State: "idle", Current: current}, dir: updatesDir, notify: notify, launcher: launcher,
		lookup: lookup{client: githubFor(host), kind: "desktop", system: system, arch: arch}}
}

func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

// SetInstallGate guards immediate installs. InstallWhenIdle supplies its own
// atomic reservation and must not reserve twice.
func (m *Manager) SetInstallGate(reserve func() (func(), bool)) { m.reserve = reserve }

// LastCheck excludes cancelled automatic requests and all download events.
func (m *Manager) LastCheck() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.checked
}

func (m *Manager) Automatic(ctx context.Context, observed uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if observed != m.checked.Revision {
		return errBusy
	}
	return m.startLocked(ctx, "automatic", nil)
}

func (m *Manager) DisableAutomatic() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.automatic && m.cancel != nil {
		m.discarding = true
		m.cancel()
	}
}

// Each action accepts at most one job. Completion and throttled progress
// are delivered outside the lock. Use the desktop lifecycle as parent.
func (m *Manager) Check(ctx context.Context) error    { return m.start(ctx, "checking", nil) }
func (m *Manager) Download(ctx context.Context) error { return m.start(ctx, "downloading", nil) }
func (m *Manager) Install(ctx context.Context) error  { return m.start(ctx, "installing", nil) }

type admission struct {
	reserve func() (idle, consentChanged bool)
	release func()
}

// InstallWhenIdle owns one cancelable request until the node atomically
// closes admission. A changed peer set requires a new user decision.
func (m *Manager) InstallWhenIdle(ctx context.Context, reserve func() (bool, bool), release func()) error {
	return m.start(ctx, "waiting", &admission{reserve, release})
}
func (m *Manager) Cancel() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil && m.status.State != "installing" {
		if m.automatic {
			m.discarding = true
		}
		m.cancel()
	}
}

func (m *Manager) start(ctx context.Context, action string, gate *admission) error {
	m.mu.Lock()
	// An earlier job can still be notifying while another begins cancellation.
	// Re-read both the owner and its done channel after reacquiring the lock.
	for action == "checking" && m.discarding && !m.closed {
		done := m.done
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return errCancel
		case <-done:
		}
		m.mu.Lock()
	}
	if ctx.Err() != nil {
		m.mu.Unlock()
		return errCancel
	}
	if action == "checking" && !m.closed && m.automatic && m.cancel != nil {
		// Transfer ownership before notifying the UI. No second network job.
		m.automatic = false
		m.status.AutoChecking = false
		m.status.Revision++
		s := m.status
		m.mu.Unlock()
		m.emit(s)
		return nil
	}
	defer m.mu.Unlock()
	return m.startLocked(ctx, action, gate)
}

func (m *Manager) startLocked(ctx context.Context, action string, gate *admission) error {
	s := m.status
	if m.closed || m.cancel != nil || s.State == "installing" {
		return errBusy
	}
	if action == "automatic" {
		if s.State == "ready" {
			return errBusy
		}
		m.automatic = true
		m.previous = s
		action = "checking"
	}
	switch action {
	case "checking":
		s = Status{Current: s.Current, AutoChecking: m.automatic}
	case "downloading":
		if s.State != "available" {
			return errInvalid
		}
	case "installing", "waiting":
		s.ErrorCode = ""
		if s.State != "ready" || m.lookup.system != "windows" || m.launcher == nil {
			return errInvalid
		}
		if gate == nil && m.reserve != nil {
			release, ok := m.reserve()
			if !ok {
				return errBusy
			}
			gate = &admission{release: release}
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.done = make(chan struct{})
	s.Revision = m.status.Revision + 1
	s.State = action
	m.status = s
	go m.run(ctx, s, m.done, gate)
	return nil
}

func (m *Manager) emit(s Status) {
	if m.notify != nil {
		m.notify(s)
	}
}

func (m *Manager) run(ctx context.Context, s Status, done chan struct{}, gate *admission) {
	checking := s.State == "checking"
	query := m.lookup
	defer close(done)
	m.emit(s)
	var err error
	if s.State == "waiting" {
		for ctx.Err() == nil {
			idle, changed := gate.reserve()
			m.mu.Lock()
			if ctx.Err() != nil || changed {
				m.mu.Unlock()
				if idle {
					gate.release()
				}
				s.State = "ready"
				if changed && ctx.Err() == nil {
					s.ErrorCode = "ERR_UPDATE_PEERS"
				}
				break
			}
			if idle {
				s.State = "installing"
				s.Revision = m.status.Revision + 1
				m.status = s
				m.mu.Unlock()
				m.emit(s)
				break
			}
			m.mu.Unlock()
			select {
			case <-ctx.Done():
			case <-time.After(250 * time.Millisecond):
			}
		}
		if s.State == "waiting" {
			s.State = "ready"
		}
	}
	switch s.State {
	case "checking":
		s, err = query.check(ctx, s.Current, false)
	case "downloading":
		progress := func(n, total, speed int64) {
			s.DownloadedBytes = n
			s.TotalBytes = total
			s.BytesPerSec = speed
			if total > 0 {
				s.Percent = int(min(99, n*100/total))
			}
			m.mu.Lock()
			s.Revision = m.status.Revision + 1
			m.status = s
			m.mu.Unlock()
			m.emit(s)
		}
		var path string
		path, err = saveInstaller(ctx, m.lookup.client, m.dir, s, true, progress)
		if err == nil {
			var info os.FileInfo
			info, err = os.Stat(path)
			if err == nil {
				s.State = "ready"
				s.Path = path
				s.Directory = filepath.Dir(path)
				s.TotalBytes = info.Size()
				s.DownloadedBytes = s.TotalBytes
				s.Percent = 100
				if m.lookup.system == "linux" {
					s.Command = "sudo apt install ./" + s.AssetName
				}
				if s.ImmutableUnverified {
					s.Message = "已通过 SHA-256 校验，" + unverified
				}
			} else {
				err = errDisk
			}
		}
	case "installing":
		// Only InstallerStarted, not the initial installing notification,
		// is permission for the host to exit.
		err = m.launch(ctx, s)
		s.InstallerStarted = err == nil
		if err != nil && gate != nil {
			gate.release()
		}
	}
	m.lookup.client.CloseIdleConnections()
	s.BytesPerSec = 0
	if err != nil {
		var limited limitError
		if errors.As(err, &limited) {
			s.RateLimitReset = limited.reset
			err = errLimited
		}
		s.State = "error"
		s.ErrorCode, s.Message, _ = strings.Cut(err.Error(), " · ")
	}
	m.mu.Lock()
	discarded := m.automatic && ctx.Err() != nil
	if discarded {
		s = m.previous
	}
	m.automatic = false
	m.discarding = false
	m.cancel()
	m.cancel = nil
	s.Revision = m.status.Revision + 1
	if checking && !discarded {
		m.lookup = query
		m.checked = s
	}
	m.status = s
	m.mu.Unlock()
	m.emit(s)
}

func (m *Manager) launch(ctx context.Context, s Status) error {
	expected := desktopName(s.Latest, "windows", m.lookup.arch)
	if !tagPattern.MatchString(s.Latest) || s.AssetName != expected || !filepath.IsAbs(s.Path) || filepath.Base(s.Path) != expected {
		return errInvalid
	}
	if _, err := verifyFile(ctx, s.Path, s); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return errCancel
	}
	if err := m.launcher.LaunchWindowsInstaller(s.Path, s.SHA256); err != nil {
		if errors.Is(err, os.ErrInvalid) {
			return errHash
		}
		return errLaunch
	}
	return nil
}

// Close prevents new jobs and lets a cancelled download unlink its partial file.
func (m *Manager) Close(ctx context.Context) error {
	m.mu.Lock()
	m.closed = true
	if m.cancel != nil {
		m.cancel()
	}
	done := m.done
	m.mu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
