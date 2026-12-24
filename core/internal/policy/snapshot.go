package policy

import "regexp"

// Snapshot has no exported mutable data or authorization methods. A retained
// snapshot can be inspected after failure but cannot be used to bypass a lock.
type Snapshot struct {
	config config
	denied []*regexp.Regexp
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
