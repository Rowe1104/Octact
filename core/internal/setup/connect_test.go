package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopOnlyChangesDetectedSafeTargets(t *testing.T) {
	m := sandbox(t)
	m.RequireDetected = true
	for _, tc := range []struct {
		id   string
		idx  int
		bad  string
		code string
	}{
		{"cursor", 3, `{"mcpServers":{"octact":{"command":"other","args":["mcp"]}}}`, "ERR_MCP_CONFLICT"},
		{"cursor", 3, `{"mcpServers":{"octact":{"command":1,"command":2}}}`, "ERR_MCP_CONFLICT"},
		{"codex", 2, "[mcp_servers.octact]\ncommand='other'\nargs=['mcp']", "ERR_MCP_CONFLICT"},
		{"codex", 2, "[broken", "ERR_INVALID_CONFIG"},
		{"cursor", 3, `{"mcpServers":true}`, "ERR_INVALID_CONFIG"},
	} {
		c := m.List()[tc.idx]
		put(t, c.ConfigPath, tc.bad)
		if got := m.List()[tc.idx].Error; got != tc.code {
			t.Fatal(got)
		}
		for _, remove := range []bool{false, true} {
			r, err := m.Change(Request{tc.id, true, true}, remove)
			if err != nil || r.Results[0].Error != tc.code || get(t, c.ConfigPath) != tc.bad || exists(c.ConfigPath+".bak") || exists(c.SkillsDir) {
				t.Fatal(r, err)
			}
		}
	}
	if r, err := m.Change(Request{"claude-code", true, true}, false); err != nil || r.Results[0].Error != "ERR_NOT_DETECTED" || exists(m.List()[1].ConfigPath) {
		t.Fatal(r, err)
	}
}

func TestDesktopSharedSkillsAndConcurrentRequests(t *testing.T) {
	m := sandbox(t)
	m.RequireDetected = true
	m.InstanceDir = filepath.Join(m.Home, "工作区 & β")
	if !strings.Contains(m.Prompt(), "OCTACT_HOME="+m.InstanceDir) {
		t.Fatal(m.Prompt())
	}
	c := m.List()[0]
	put(t, c.ConfigPath, "{}")
	done := make(chan Response, 2)
	for range 2 {
		go func() { r, _ := m.Change(Request{"orca", true, true}, false); done <- r }()
	}
	total := 0
	for range 2 {
		r := <-done
		if len(r.Results) != 1 || r.Results[0].Error != "" {
			t.Fatal(r)
		}
		total += r.Results[0].SkillsWritten
	}
	if total != 5 || m.List()[4].Detected || exists(c.ConfigPath+".1.bak") {
		t.Fatal(total, m.List())
	}
	other := m.List()[4]
	put(t, other.ConfigPath, "{")
	if r, err := m.Change(Request{Agent: "orca"}, true); err != nil || r.Results[0].Error != "" || !m.List()[4].SkillsInstalled || get(t, other.ConfigPath) != "{" {
		t.Fatal(r, err)
	}
	if err := os.Remove(other.ConfigPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(c.ConfigPath); err != nil {
		t.Fatal(err)
	}
	if r, err := m.Change(Request{"orca", false, true}, false); err != nil || r.Results[0].Error == "" || exists(c.ConfigPath) {
		t.Fatal(r, err)
	}
}

func TestDiagnosticLineOnly(t *testing.T) {
	m := sandbox(t)
	for index, bad := range map[int]string{2: "other='ok'\n[broken", 3: "{\n\"private\":true,\n}"} {
		c := m.List()[index]
		put(t, c.ConfigPath, bad)
		got := m.List()[index]
		if got.Error != "ERR_INVALID_CONFIG" || got.ErrorLine < 2 {
			t.Fatal(got)
		}
	}
}
