package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"octact/skills"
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

func TestDesktopComputerUseV040(t *testing.T) {
	const name = "octact-computer-use"
	// Exact skills/octact-computer-use/SKILL.md from the v0.4.0 tag.
	original := get(t, filepath.Join("testdata", "computer-use-v0.4.0.txt"))
	if managedPrevious("octact-setup", []byte(original)) {
		t.Fatal("accepted the old guide under a different name")
	}
	for _, op := range []string{"upgrade", "remove", "retry", "edited", "shared"} {
		t.Run(op, func(t *testing.T) {
			m := sandbox(t)
			m.RequireDetected = true
			m.Home = filepath.Join(m.Home, "工作区 & β")
			index := 2 // Codex
			if op == "shared" {
				index = 0 // Orca shares its skills with Antigravity.
			}
			c := m.List()[index]
			apply := func(req Request, remove bool, want string) Result {
				t.Helper()
				res, err := m.Change(req, remove)
				if err != nil || len(res.Results) != 1 || res.Results[0].Error != want {
					t.Fatalf("remove=%v want=%q result=%+v err=%v", remove, want, res, err)
				}
				return res.Results[0]
			}
			if op == "shared" {
				put(t, c.ConfigPath, "{}")
				put(t, m.List()[4].ConfigPath, "{}")
				apply(Request{Agent: "antigravity", InstallMCP: true}, false, "")
			} else {
				put(t, c.ConfigPath, "model='demo'\n")
			}
			// A failed uninstall may already have removed MCP and all other guides.
			if op != "retry" {
				apply(Request{c.ID, true, true}, false, "")
			}
			config := get(t, c.ConfigPath)
			path := filepath.Join(c.SkillsDir, name, "SKILL.md")
			notes := filepath.Join(filepath.Dir(path), "个人笔记")
			put(t, notes, "keep")
			put(t, path, original)
			req := Request{Agent: c.ID, InstallSkills: true}
			switch op {
			case "upgrade":
				for _, want := range []int{1, 0} {
					r := apply(req, false, "")
					if r.SkillsWritten != want || !m.List()[index].SkillsInstalled || get(t, path+".bak") != original || get(t, c.ConfigPath) != config {
						t.Fatal(r)
					}
				}
			case "edited":
				edited := original + "个人修改 & β"
				put(t, path, edited)
				apply(req, false, "ERR_SETUP_IO")
				if get(t, c.ConfigPath) != config || get(t, path) != edited {
					t.Fatal("overwrote user changes")
				}
				apply(req, true, "ERR_SETUP_IO")
				if after := m.List()[index]; after.MCPInstalled || after.CanRemoveSkills || get(t, path) != edited {
					t.Fatal(after)
				}
			default:
				if op == "retry" && !m.List()[index].CanRemoveSkills {
					t.Fatal("no cleanup action for the last managed guide")
				}
				if op == "shared" {
					apply(req, true, "")
					if get(t, path) != original || m.List()[index].CanRemoveSkills {
						t.Fatal("shared guide still in use")
					}
					index, req.Agent = 4, "antigravity"
				}
				for range 2 {
					apply(req, true, "")
					if after := m.List()[index]; after.MCPInstalled || after.CanRemoveSkills || exists(path) {
						t.Fatal(after)
					}
				}
			}
			if get(t, notes) != "keep" {
				t.Fatal("lost adjacent file")
			}
		})
	}
}

func TestDesktopRetryPartialSkillRemoval(t *testing.T) {
	m := sandbox(t)
	m.RequireDetected = true
	c := m.List()[2]
	put(t, c.ConfigPath, "[mcp_servers.keep]\ncommand='other'\n")
	apply := func(req Request, remove bool, want string) {
		t.Helper()
		res, err := m.Change(req, remove)
		if err != nil || len(res.Results) != 1 || res.Results[0].Error != want {
			t.Fatalf("remove=%v want=%q result=%+v err=%v", remove, want, res, err)
		}
	}
	apply(Request{c.ID, true, true}, false, "")
	all := skills.All()
	path := func(i int) string { return filepath.Join(c.SkillsDir, all[i].Name, "SKILL.md") }
	// Make the second file unreadable even when tests run with privileges.
	if err := os.Remove(path(1)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path(1), 0700); err != nil {
		t.Fatal(err)
	}
	req := Request{Agent: c.ID}
	apply(req, true, "ERR_SETUP_IO")
	if after := m.List()[2]; after.MCPInstalled || after.SkillsInstalled || !after.CanRemoveSkills || exists(path(0)) {
		t.Fatal(after)
	}
	if err := os.Remove(path(1)); err != nil {
		t.Fatal(err)
	}
	put(t, path(1), all[1].Content)
	before := get(t, c.ConfigPath)
	if !strings.Contains(before, "keep") {
		t.Fatal("unrelated MCP removed")
	}
	apply(Request{c.ID, false, true}, false, "ERR_MCP_CONFLICT")
	apply(req, true, "")
	if after := m.List()[2]; after.MCPInstalled || after.SkillsInstalled || after.CanRemoveSkills || get(t, c.ConfigPath) != before {
		t.Fatal(after)
	}
	for i := range all {
		if exists(path(i)) {
			t.Fatal("residual", i)
		}
	}
}

func TestOrcaWritesDoNotChangeAntigravityDetection(t *testing.T) {
	for _, tc := range []string{"absent", "empty-shared-parent", "dedicated-directory", "configured-file"} {
		t.Run(tc, func(t *testing.T) {
			m := sandbox(t)
			m.RequireDetected = true
			put(t, m.List()[0].ConfigPath, "{}")
			ag := m.List()[4]
			switch tc {
			case "empty-shared-parent":
				if err := os.MkdirAll(filepath.Dir(ag.ConfigPath), 0700); err != nil {
					t.Fatal(err)
				}
			case "dedicated-directory":
				if err := os.MkdirAll(filepath.Join(m.Home, ".gemini", "antigravity"), 0700); err != nil {
					t.Fatal(err)
				}
			case "configured-file":
				put(t, ag.ConfigPath, "{}")
			}
			before := m.List()[4]
			want := tc == "dedicated-directory" || tc == "configured-file"
			if before.Detected != want {
				t.Fatal(before)
			}
			install := func(id string) {
				t.Helper()
				res, err := m.Change(Request{id, true, true}, false)
				if err != nil || res.Results[0].Error != "" {
					t.Fatal(res, err)
				}
			}
			install("orca")
			after := m.List()[4]
			if after.Detected != want || after.ConfigPath != before.ConfigPath || after.CanRemoveSkills {
				t.Fatal(before, after)
			}
			if want {
				install("antigravity")
				if !m.List()[4].MCPInstalled {
					t.Fatal("second client not configured")
				}
				if res, err := m.Change(Request{Agent: "orca"}, true); err != nil || res.Results[0].Error != "" || m.List()[0].CanRemoveSkills || !m.List()[4].SkillsInstalled {
					t.Fatal(res, err)
				}
			}
		})
	}
}
