package setup

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"octact/skills"
)

func sandbox(t *testing.T) Manager {
	t.Helper()
	t.Setenv("OCTACT_SETUP_HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "must-not-be-used")
	t.Setenv("OCTACT_ORCA_MCP_CONFIG", "must-not-be-used")
	t.Setenv("CLAUDE_CONFIG_DIR", "must-not-be-used")
	m, err := Current()
	if err != nil {
		t.Fatal(err)
	}
	m.Binary = filepath.Join(m.Home, "程序 Files", "octact.exe")
	return m
}

func put(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestClients(t *testing.T) {
	for i, id := range []string{"orca", "claude-code", "codex", "cursor", "antigravity"} {
		t.Run(id, func(t *testing.T) {
			m := sandbox(t)
			c := m.List()[i]
			if c.ID != id || c.Detected || c.MCPInstalled || c.SkillsInstalled || !strings.HasPrefix(c.ConfigPath, m.Home) || !strings.HasPrefix(c.SkillsDir, m.Home) {
				t.Fatal(c)
			}
			initial := `{"other":9007199254740993,"mcpServers":{"keep":{"command":"other"}}}`
			if id == "codex" {
				initial = "# keep comments\nmodel = 'other'\n[mcp_servers.keep]\ncommand='other'\n"
			}
			put(t, c.ConfigPath, initial)
			put(t, filepath.Join(c.SkillsDir, "octact-custom", "SKILL.md"), "mine")
			change := func(remove bool) Result {
				r, err := m.Change(Request{id, true, true}, remove)
				if err != nil || len(r.Results) != 1 || r.Results[0].Error != "" || r.Results[0].Installed == remove {
					t.Fatalf("%+v %v", r, err)
				}
				return r.Results[0]
			}
			first := change(false)
			if first.Backup != c.ConfigPath+".bak" || get(t, first.Backup) != initial || first.SkillsWritten != 5 {
				t.Fatal(first)
			}
			c = m.List()[i]
			if !c.Detected || !c.MCPInstalled || !c.SkillsInstalled {
				t.Fatal(c)
			}
			for _, s := range skills.All() {
				if get(t, filepath.Join(c.SkillsDir, s.Name, "SKILL.md")) != s.Content {
					t.Fatal(s.Name)
				}
			}
			before := get(t, c.ConfigPath)
			if again := change(false); again.Backup != "" || again.SkillsWritten != 0 || get(t, c.ConfigPath) != before {
				t.Fatal(again)
			}
			change(true)
			change(true)
			c = m.List()[i]
			if c.MCPInstalled || c.SkillsInstalled || get(t, first.Backup) != initial || get(t, filepath.Join(c.SkillsDir, "octact-custom", "SKILL.md")) != "mine" {
				t.Fatal(c)
			}
			for _, s := range skills.All() {
				if exists(filepath.Join(c.SkillsDir, s.Name)) {
					t.Error(s.Name)
				}
			}
			after := get(t, c.ConfigPath)
			if id == "codex" {
				if after != initial {
					t.Fatal(after)
				}
			} else if !json.Valid([]byte(after)) || !strings.Contains(after, "9007199254740993") || !strings.Contains(after, "keep") || strings.Contains(after, "octact") {
				t.Fatal(after)
			}
		})
	}
}

func TestSetupSafety(t *testing.T) {
	m := sandbox(t)
	if s := m.List()[0].Error; !strings.Contains(s, ".orca/mcp.json") && !strings.Contains(s, ".orca/") {
		t.Fatal(s)
	}
	for _, req := range []Request{{Agent: "bad", InstallSkills: true}, {Agent: "codex"}} {
		if _, err := m.Change(req, false); err == nil {
			t.Error(req)
		}
	}
	path := m.List()[3].ConfigPath
	for _, bad := range []string{`{"mcpServers":false}`, `{"mcpServers":{},"mcpServers":{}}`, "invalid", ""} {
		put(t, path, bad)
		r, err := m.Change(Request{"cursor", true, true}, false)
		if err != nil || r.Results[0].Error == "" || get(t, path) != bad || exists(path+".bak") {
			t.Fatal(r, err)
		}
	}
	legacy := filepath.Join(m.Home, ".gemini", "antigravity", "mcp_config.json")
	put(t, legacy, "{}")
	if m.List()[4].ConfigPath != legacy {
		t.Fatal("legacy path")
	}
	r, err := m.Change(Request{"antigravity", true, false}, false)
	if err != nil || !r.Results[0].Installed || m.List()[4].SkillsInstalled {
		t.Fatal(r, err)
	}
	dir := filepath.Join(m.Home, "export")
	if n, err := Export(dir); n != 5 || err != nil {
		t.Fatal(n, err)
	}
	if n, err := Export(dir); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	if _, _, err := m.patchTOML([]byte("[broken"), false); err == nil {
		t.Error("invalid TOML accepted")
	}
}

func TestAllAndSymlink(t *testing.T) {
	m := sandbox(t)
	for _, c := range m.clients() {
		data := "{}"
		if c.ID == "codex" {
			data = ""
		}
		put(t, c.ConfigPath, data)
	}
	r, err := m.Change(Request{"all", true, true}, false)
	if err != nil || len(r.Results) != 5 {
		t.Fatal(r, err)
	}
	for _, c := range m.List() {
		if !c.MCPInstalled || !c.SkillsInstalled {
			t.Fatalf("%+v %+v", c, r)
		}
	}
	if result, err := m.Change(Request{Agent: "orca"}, true); err != nil || result.Results[0].Error != "" || !m.List()[4].SkillsInstalled {
		t.Fatal("lost shared skills", result, err)
	}
	if _, err = m.Change(Request{Agent: "all"}, true); err != nil {
		t.Fatal(err)
	}
	for _, c := range m.List() {
		if c.MCPInstalled || c.SkillsInstalled {
			t.Fatal(c)
		}
	}
	target := filepath.Join(m.Home, "other")
	put(t, target, "{}")
	link := filepath.Join(m.Home, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Log("symlink not available", err)
		return
	}
	if _, err := read(link); err == nil || !bytes.Equal([]byte(get(t, target)), []byte("{}")) {
		t.Fatal("followed link")
	}
}

func TestPreserveLocalEdits(t *testing.T) {
	m := sandbox(t)
	c := m.List()[3]
	put(t, c.ConfigPath, `{"mcpServers":{"another":{}}}`)
	put(t, c.ConfigPath+".bak", "existing backup")
	changed, err := m.Change(Request{"cursor", true, true}, false)
	if err != nil || changed.Results[0].Backup != c.ConfigPath+".1.bak" {
		t.Fatal(changed, err)
	}
	path := filepath.Join(c.SkillsDir, "octact-remote-ops", "SKILL.md")
	put(t, path, "local edits")
	removed, err := m.Change(Request{Agent: "cursor"}, true)
	if err != nil || removed.Results[0].Error == "" || get(t, path) != "local edits" || get(t, c.ConfigPath+".bak") != "existing backup" || m.List()[3].MCPInstalled {
		t.Fatal(removed, err)
	}
}
