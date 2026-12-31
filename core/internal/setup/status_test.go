package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestStatusSetupExplicitOrca(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OCTACT_SETUP_HOME", home)
	t.Setenv("OCTACT_ORCA_MCP_CONFIG", "")
	t.Setenv("CODEX_HOME", "ignored")
	put(t, filepath.Join(home, ".orca", "mcp.json"), "do not guess")
	m, err := CurrentStatus()
	if err != nil {
		t.Fatal(err)
	}
	if c := m.List(); len(c) != 1 || c[0].ID != "orca" || c[0].Detected || c[0].Error == "" {
		t.Fatal("guessed a config")
	}
	req := Request{"orca", true, true}
	if _, err = m.Change(req, false); err != ErrParams {
		t.Fatal("missing explicit config", err)
	}
	t.Setenv("OCTACT_ORCA_MCP_CONFIG", filepath.Join(t.TempDir(), "outside.json"))
	if _, err = CurrentStatus(); err != ErrParams {
		t.Fatal("escaped setup home")
	}
	file := filepath.Join(home, "夹具 🐙", "mcp.json")
	t.Setenv("OCTACT_ORCA_MCP_CONFIG", file)
	m, err = CurrentStatus()
	if err != nil {
		t.Fatal(err)
	}
	// Exercise JSON escaping even when the native path separator is '/'.
	m.InstanceDir = filepath.Join(home, `节点 α\实验 & QA`)
	status := m.Status("unused")
	if status["mcp_http_url"] != "" || status["mcp_toml_snippet"] != "" || len(status["tools"].([]map[string]any)) != 2 || len(status["resources"].([]map[string]any)) != 2 || len(status["prompts"].([]map[string]any)) != 1 {
		t.Fatal("wrong status inventory")
	}
	statusGuide := m.guides()[0].Content
	initial := `{"mcpServers":{"keep":{"args":["中文"]}},"other":9007199254740993}`
	put(t, file, initial)
	dir := filepath.Join(home, ".agents", "skills")
	guide := filepath.Join(dir, "octact-lan-status", "SKILL.md")
	legacy := filepath.Join(dir, legacySkill, "SKILL.md")
	put(t, legacy, "keep")
	if _, err = m.Change(Request{"all", true, true}, false); err != ErrParams {
		t.Fatal("unexpected all")
	}
	change := func(remove bool) Result {
		t.Helper()
		r, err := m.Change(req, remove)
		if err != nil || len(r.Results) != 1 {
			t.Fatal("setup result", err)
		}
		return r.Results[0]
	}
	if r := change(false); r.Error != "" || r.SkillsWritten != 1 || get(t, r.Backup) != initial {
		t.Fatal(r)
	}
	after := get(t, file)
	var installed struct {
		Servers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
		Other int64 `json:"other"`
	}
	if err := json.Unmarshal([]byte(after), &installed); err != nil {
		t.Fatal(err)
	}
	entry := installed.Servers["octact"]
	if entry.Command != m.Binary || !slices.Equal(entry.Args, []string{"mcp", "--instance-dir", m.InstanceDir}) {
		t.Fatal("wrong installed command or arguments")
	}
	if installed.Other != 9007199254740993 || !slices.Equal(installed.Servers["keep"].Args, []string{"中文"}) {
		t.Fatal("unrelated settings changed")
	}
	if get(t, guide) != statusGuide {
		t.Fatal("wrong installed skill")
	}
	if c := m.List()[0]; !c.MCPInstalled || !c.SkillsInstalled || c.Error != "" || c.SkillsDir != dir {
		t.Fatal(c)
	}
	if r := change(false); r.Error != "" || r.SkillsWritten != 0 || r.Backup != "" || get(t, file) != after {
		t.Fatal("not idempotent")
	}
	edited := strings.Replace(after, `"command":`, `"custom": 42, "command":`, 1)
	put(t, file, edited)
	if r := change(true); r.Error != "ERR_MCP_CONFLICT" || get(t, file) != edited || get(t, guide) != statusGuide {
		t.Fatal("edited entry overwritten")
	}
	put(t, file, after)
	if r := change(true); r.Error != "" || !strings.Contains(get(t, file), "中文") || !json.Valid([]byte(get(t, file))) || get(t, legacy) != "keep" {
		t.Fatal("bad removal")
	}
	if _, err = os.Stat(guide); !os.IsNotExist(err) {
		t.Fatal("managed skill survived")
	}
	if r := change(false); r.Error != "" {
		t.Fatal(r)
	}
	put(t, guide, "用户修改")
	for _, remove := range []bool{false, true} {
		if r := change(remove); r.Error == "" || get(t, guide) != "用户修改" {
			t.Fatal("lost edited skill")
		}
	}
	if c := m.List()[0]; c.MCPInstalled || c.SkillsInstalled {
		t.Fatal("incorrect readback")
	}
}
