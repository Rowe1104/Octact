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
	m.Binary = filepath.Join(m.Home, "程序 Files", "octact-cli.exe")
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

func TestInstanceDirPreservedInMCPConfigs(t *testing.T) {
	m := sandbox(t)
	m.InstanceDir = filepath.Join(m.Home, "custom-instance")

	status := m.Status("http://127.0.0.1:9999/v2/mcp")
	cmd := status["mcp_command"].([]string)
	if len(cmd) != 4 || cmd[0] != m.Binary || cmd[1] != "mcp" || cmd[2] != "--instance-dir" || cmd[3] != m.InstanceDir {
		t.Fatalf("unexpected mcp_command: %v", cmd)
	}
	if !strings.Contains(status["mcp_json_snippet"].(string), "--instance-dir") || !strings.Contains(status["mcp_toml_snippet"].(string), "--instance-dir") {
		t.Fatalf("snippets missing --instance-dir: json=%s toml=%s", status["mcp_json_snippet"], status["mcp_toml_snippet"])
	}

	// Install for both JSON (cursor) and TOML (codex).
	for _, idx := range []int{2, 3} {
		c := m.List()[idx]
		initial := "{}"
		if c.ID == "codex" {
			initial = ""
		}
		put(t, c.ConfigPath, initial)
		res, err := m.Change(Request{Agent: c.ID, InstallMCP: true}, false)
		if err != nil || len(res.Results) != 1 || res.Results[0].Error != "" || !res.Results[0].Installed {
			t.Fatalf("%s install failed: %+v %v", c.ID, res, err)
		}
		if !m.List()[idx].MCPInstalled {
			t.Fatalf("%s expected MCPInstalled=true for matching InstanceDir", c.ID)
		}
		if !strings.Contains(get(t, c.ConfigPath), "--instance-dir") {
			t.Fatalf("%s config missing --instance-dir: %s", c.ID, get(t, c.ConfigPath))
		}
		// A manager for the default instance or a different instance must NOT report this entry as installed.
		other := m
		other.InstanceDir = ""
		if other.List()[idx].MCPInstalled {
			t.Fatalf("%s default manager wrongly matched custom InstanceDir entry", c.ID)
		}
		other.InstanceDir = filepath.Join(m.Home, "other-instance")
		if other.List()[idx].MCPInstalled {
			t.Fatalf("%s different InstanceDir manager wrongly matched custom entry", c.ID)
		}
		// Removal restores clean state.
		if _, err := m.Change(Request{Agent: c.ID}, true); err != nil {
			t.Fatal(err)
		}
		if m.List()[idx].MCPInstalled {
			t.Fatalf("%s still installed after remove", c.ID)
		}
	}
}

func TestComputerUseMigration(t *testing.T) {
	const original = "---\nname: octact-gui-control\ndescription: 使用 Octact 枚举跨机窗口、定位控件、执行操作并核验截图。\n---\n\n" +
		"# 桌面语义操作\n\n" +
		"1. 通过 `host_status {\"host\":\"win\"}` 检查 has_display。无头 Linux 返回 ERR_HEADLESS_DISPLAY 时停止桌面操作，改用 `process_list {\"host\":\"linux\"}` 或命令诊断。锁屏或权限不足时报告原始错误。\n" +
		"2. 用 `gui_windows {\"host\":\"win\"}` 确认标题与进程，取实际窗口 ID 替换示例。用 `gui_snapshot {\"host\":\"win\",\"window\":\"42\"}` 按角色、名称和 enabled 选择唯一控件。\n" +
		"3. 优先用当前 ref 调用 `gui_act {\"host\":\"win\",\"window\":\"42\",\"action\":\"click\",\"ref\":\"save\"}`。遇到 ERR_ELEMENT_STALE 时重新获取控件树。仅在无法语义定位且确认坐标后才用 x 和 y。\n" +
		"4. 用 `gui_capture {\"host\":\"win\",\"window\":\"42\"}` 核验预期变化，必要时再查控件树。结果不明时先核实状态，避免重复点击。\n"
	if !managedLegacy([]byte(original)) {
		t.Fatal("legacy fixture drift")
	}
	for _, tc := range []string{"upgrade", "modified", "collision", "remove"} {
		t.Run(tc, func(t *testing.T) {
			m := sandbox(t)
			c := m.List()[2]
			old := filepath.Join(c.SkillsDir, legacySkill, "SKILL.md")
			dst := filepath.Join(c.SkillsDir, "octact-computer-use", "SKILL.md")
			put(t, old, original)
			extra := filepath.Join(filepath.Dir(old), "notes")
			put(t, extra, "keep")
			if tc == "modified" {
				put(t, old, original+"个人修改")
			}
			if tc == "collision" {
				put(t, dst, "mine")
			}
			for range 2 {
				r, err := m.Change(Request{Agent: "codex", InstallSkills: true}, tc == "remove")
				if err != nil || (r.Results[0].Error != "") != (tc == "collision") {
					t.Fatal(r, err)
				}
			}
			if tc == "collision" {
				if get(t, dst) != "mine" || get(t, old) != original {
					t.Fatal("collision overwritten")
				}
				return
			}
			if m.List()[2].SkillsInstalled != (tc != "remove") {
				t.Fatal("detection")
			}
			if tc == "modified" {
				if get(t, old) != original+"个人修改" {
					t.Fatal("lost edits")
				}
			} else if exists(old) {
				t.Fatal("old copy retained")
			}
			if get(t, extra) != "keep" {
				t.Fatal("lost adjacent file")
			}
			if _, err := m.Change(Request{Agent: "codex"}, true); err != nil || exists(dst) {
				t.Fatal(err)
			}
		})
	}
}

func TestPromptAndOptionalSkills(t *testing.T) {
	m := sandbox(t)
	m.InstanceDir = filepath.Join(m.Home, "图形 示例")
	m.Locale = "en-US"
	en := m.Prompt()
	encoded, _ := json.Marshal(m.args())
	for _, part := range []string{"Standard stdio MCP works standalone", "optional guides", "setup --list", "JSON or TOML", "Only run setup --agent <ID>", "hosts_list", m.Binary, string(encoded)} {
		if !strings.Contains(en, part) || strings.Count(en, "\n") != 4 {
			t.Fatal(en)
		}
	}
	m.Locale = "zh-CN"
	prompt := m.Prompt()
	args, _ := json.Marshal(m.args())
	for _, part := range []string{"标准 stdio MCP 可单独使用", "控制端可选指南", "JSON 或 TOML", "仅在用户要求同时安装 Skills", m.Binary, string(args)} {
		if !strings.Contains(prompt, part) {
			t.Fatalf("prompt is missing %q", part)
		}
	}
	if strings.Count(prompt, "\n") != 4 || strings.Contains(prompt, "ping=true") {
		t.Fatal(prompt)
	}
	for _, i := range []int{2, 3} {
		c := m.List()[i]
		var original string
		if c.ID == "codex" {
			original = "[mcp_servers.keep]\ncommand='other'\n" + m.toml() + "startup_timeout_sec=31\n# custom\n"
		} else {
			entry := m.entry()
			entry["env"] = map[string]string{"custom": "保留"}
			data, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"octact": entry, "keep": map[string]string{"command": "other"}}})
			original = string(data)
		}
		put(t, c.ConfigPath, original)
		if c = m.List()[i]; !c.MCPInstalled || c.SkillsInstalled {
			t.Fatal(c)
		}
		r, err := m.Change(Request{c.ID, true, true}, false)
		if err != nil || len(r.Results) != 1 || r.Results[0].Error != "" || r.Results[0].Backup != "" || r.Results[0].SkillsWritten != len(skills.All()) || get(t, c.ConfigPath) != original {
			t.Fatal(r, err)
		}
		if c = m.List()[i]; !c.MCPInstalled || !c.SkillsInstalled {
			t.Fatal(c)
		}
	}
}
