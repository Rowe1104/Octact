package policy

import (
	"crypto/sha256"
	"encoding/json"
	"regexp"
	"slices"
)

// Snapshot exposes immutable configuration and command matching only. A retained
// snapshot can be inspected after failure but cannot be used to bypass a lock.
type Snapshot struct {
	document map[string]any
	config   config
	denied   []*regexp.Regexp
}

// ReadPaths returns detached copies for provisioning a matching path guard.
func (s *Snapshot) ReadPaths() (roots, globs []string) {
	return slices.Clone(s.config.FS.Read), slices.Clone(s.config.FS.Globs)
}

// Execution returns the configured limits and the command policy decision.
// Runtime must separately verify isolation and the native file identity.
func (s *Snapshot) Execution(program, text string, shell bool) (seconds, bytes int, allowed bool) {
	c := s.config.Exec
	if !slices.Contains(c.Programs, program) || shell && !c.Shell {
		return
	}
	for _, re := range s.denied {
		if re.MatchString(text) {
			return
		}
	}
	return c.Timeout, c.Output, true
}

func (s *Snapshot) GUI() (edge, quality, blockMS int) {
	c := s.config.GUI
	return min(1280, c.Edge), c.Quality, c.BlockMS
}

type config struct {
	Version int
	Server  struct {
		Enabled bool
		Listen  string
		Private bool `json:"private_networks_only"`
		Public  bool `json:"allow_public"`
	}
	Default []string `json:"default_scopes"`
	Inbound []string `json:"inbound_max_scopes"`
	Local   []string `json:"local_scopes"`
	Targets []string `json:"outbound_targets"`
	FS      struct {
		Read  []string `json:"allowed_read_roots"`
		Write []string `json:"allowed_write_roots"`
		Globs []string `json:"protected_globs"`
	}
	Exec struct {
		Programs []string `json:"allowed_programs"`
		Patterns []string `json:"denied_patterns"`
		Shell    bool     `json:"allow_shell"`
		PTY      bool     `json:"allow_pty"`
		Timeout  int      `json:"timeout_max_sec"`
		Output   int      `json:"max_output_bytes"`
	}
	GUI struct {
		Input   bool `json:"allow_input"`
		Edge    int  `json:"max_screenshot_edge"`
		Quality int  `json:"default_jpeg_quality"`
		BlockMS int  `json:"block_when_local_user_active_ms"`
	}
	Doctor struct {
		Endpoints []string `json:"allowed_endpoints"`
	}
	Tunnel struct {
		Destinations []string `json:"allowed_destinations"`
	}
	Audit struct {
		Enabled bool
		Days    int `json:"retain_days"`
		Bytes   int `json:"rotate_bytes"`
		Files   int `json:"max_files"`
	}
}

// Summary returns only the local workbench's read-only projections.
func (s *Snapshot) Summary() map[string]any {
	c := s.config
	return map[string]any{"targets": c.Targets, "maximum": c.Inbound, "read": c.FS.Read, "write": c.FS.Write, "protected": c.FS.Globs, "programs": c.Exec.Programs}
}

// ResourceDigest excludes unrelated route and audit settings.
func (s *Snapshot) ResourceDigest() [32]byte {
	b, _ := json.Marshal([]any{s.config.FS, s.config.Exec, s.config.Tunnel})
	return sha256.Sum256(b)
}
