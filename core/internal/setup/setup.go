// Package setup manages per-user MCP and skill installation without a registry.
package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"octact/core/internal/mcp"
)

type Manager struct {
	Home, Binary, InstanceDir string
	Locale                    string
	RequireDetected           bool // Desktop writes recheck detection under the setup lock.
	codex, claude, orca       string
	statusOnly                bool
}

type Client struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Detected        bool   `json:"detected"`
	MCPInstalled    bool   `json:"mcp_installed"`
	SkillsInstalled bool   `json:"skills_installed"`
	CanRemoveSkills bool   `json:"can_remove_skills,omitempty"`
	ConfigPath      string `json:"config_path"`
	SkillsDir       string `json:"skills_dir"`
	Error           string `json:"error,omitempty"`
	ErrorLine       int    `json:"error_line,omitempty"`
}
type Request struct {
	Agent         string `json:"agent"`
	InstallMCP    bool   `json:"install_mcp"`
	InstallSkills bool   `json:"install_skills"`
}
type Result struct {
	ID            string `json:"id"`
	Agent         string `json:"agent"`
	Installed     bool   `json:"installed"`
	Backup        string `json:"backup_path"`
	SkillsWritten int    `json:"skills_written"`
	Error         string `json:"error"`
}
type Response struct {
	Results []Result `json:"results"`
}

var lock sync.Mutex
var ErrParams = errors.New("ERR_INVALID_PARAMS")

// Current uses the running binary unless the host has a stable public entry.
func Current() (Manager, error)            { return CurrentFor(nil) }
func CurrentFor(host any) (Manager, error) { return currentFor(host, false) }

// CurrentStatus targets an explicit JSON file and a single read-only guide.
// The Orca CLI documents a shared skills directory, but no writable MCP path.
func CurrentStatus() (Manager, error) { return currentFor(nil, true) }

func currentFor(host any, statusOnly bool) (Manager, error) {
	bin, err := os.Executable()
	if err != nil {
		return Manager{}, err
	}
	if platform, ok := host.(interface{ ClientExecutable(string) string }); ok {
		bin = platform.ClientExecutable(bin)
	}
	m := Manager{Home: os.Getenv("OCTACT_SETUP_HOME"), Binary: bin, statusOnly: statusOnly}
	sandboxed := m.Home != ""
	if !sandboxed {
		m.Home, err = os.UserHomeDir()
		if err != nil {
			return Manager{}, err
		}
	}
	if statusOnly {
		m.orca = os.Getenv("OCTACT_ORCA_MCP_CONFIG")
		if m.orca != "" && filepath.Clean(m.orca) != m.orca {
			return Manager{}, ErrParams
		}
		if m.orca != "" && sandboxed {
			rel, err := filepath.Rel(m.Home, m.orca)
			if err != nil || !filepath.IsLocal(rel) {
				return Manager{}, ErrParams
			}
		}
	} else if !sandboxed {
		m.codex = os.Getenv("CODEX_HOME")
		m.claude = os.Getenv("CLAUDE_CONFIG_DIR")
		m.orca = os.Getenv("OCTACT_ORCA_MCP_CONFIG")
	}
	for _, path := range []string{m.Home, m.codex, m.claude, m.orca} {
		if path != "" && !filepath.IsAbs(path) {
			return Manager{}, ErrParams
		}
	}
	return m, nil
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

func (m Manager) clients() []Client {
	home := func(s string) string { return filepath.Join(m.Home, filepath.FromSlash(s)) }
	if m.statusOnly {
		c := Client{ID: "orca", Name: "Orca", ConfigPath: m.orca, SkillsDir: home(".agents/skills"), Detected: m.orca != "" && exists(m.orca)}
		if m.orca == "" {
			c.Error = "Set OCTACT_ORCA_MCP_CONFIG to an absolute JSON path."
		}
		return []Client{c}
	}
	codex := m.codex
	if codex == "" {
		codex = home(".codex")
	}
	claude, claudeJSON := m.claude, home(".claude.json")
	if claude == "" {
		claude = home(".claude")
	} else {
		claudeJSON = filepath.Join(claude, ".claude.json")
	}
	shared := home(".gemini/config/skills")
	ag := home(".gemini/config/mcp_config.json")
	legacy := home(".gemini/antigravity/mcp_config.json")
	// The shared parent can be created solely by Orca. Only the actual
	// MCP file or the dedicated legacy directory identifies Antigravity.
	if !exists(ag) && exists(filepath.Dir(legacy)) {
		ag = legacy
	}
	orca := m.orca
	if orca == "" {
		for _, path := range []string{".orca/mcp.json", ".orca/mcp_config.json", ".config/orca/mcp.json"} {
			if exists(home(path)) {
				orca = home(path)
				break
			}
		}
	}
	o := Client{ID: "orca", Name: "Orca", ConfigPath: orca, SkillsDir: shared, Detected: orca != "" || exists(home(".orca"))}
	if orca == "" {
		o.ConfigPath = home(".orca/mcp.json")
		if m.Locale == "en-US" {
			o.Error = "Orca MCP configuration not found. Checked ~/.orca/mcp.json, ~/.orca/mcp_config.json and ~/.config/orca/mcp.json. Set OCTACT_ORCA_MCP_CONFIG to an absolute path or import the JSON below in Orca’s MCP server settings."
		} else {
			o.Error = "未找到 Orca MCP 配置。已检查 ~/.orca/mcp.json、~/.orca/mcp_config.json 和 ~/.config/orca/mcp.json。请将 OCTACT_ORCA_MCP_CONFIG 设为配置文件绝对路径，或在 Orca 设置的 MCP 服务器中导入下方 JSON。"
		}
	}
	return []Client{o,
		{ID: "claude-code", Name: "Claude Code", ConfigPath: claudeJSON, SkillsDir: filepath.Join(claude, "skills"), Detected: exists(claudeJSON) || exists(claude)},
		{ID: "codex", Name: "Codex", ConfigPath: filepath.Join(codex, "config.toml"), SkillsDir: filepath.Join(codex, "skills"), Detected: exists(codex)},
		{ID: "cursor", Name: "Cursor", ConfigPath: home(".cursor/mcp.json"), SkillsDir: home(".cursor/skills"), Detected: exists(home(".cursor"))},
		{ID: "antigravity", Name: "Antigravity", ConfigPath: ag, SkillsDir: shared, Detected: exists(ag) || exists(filepath.Dir(legacy))},
	}
}

func (m Manager) List() []Client {
	lock.Lock()
	defer lock.Unlock()
	clients := m.clients()
	for i := range clients {
		c := &clients[i]
		if c.ConfigPath != "" {
			raw, _, installed, err := m.config(*c, false)
			if err != nil {
				c.Error = diagnostic(err)
				if errors.Is(err, errConfig) {
					c.ErrorLine = syntaxLine(c.ID, raw)
				}
			}
			c.MCPInstalled = installed
		}
		var legacy []byte
		var legacyErr error
		if !m.statusOnly {
			legacy, legacyErr = read(filepath.Join(c.SkillsDir, legacySkill, "SKILL.md"))
		}
		hasManaged := managedLegacy(legacy)
		c.SkillsInstalled = legacyErr == nil && !hasManaged
		for _, s := range m.guides() {
			data, err := read(filepath.Join(c.SkillsDir, s.Name, "SKILL.md"))
			current := err == nil && string(data) == s.Content
			c.SkillsInstalled = c.SkillsInstalled && current
			hasManaged = hasManaged || current || managedPrevious(s.Name, data)
		}
		// Even a partial uninstall can leave managed files to clean up.
		c.CanRemoveSkills = hasManaged && c.Detected && c.Error == "" && !c.MCPInstalled && !m.sharedInUse(*c)
	}
	return clients
}

func diagnostic(err error) string {
	if errors.Is(err, errConfig) || errors.Is(err, errConflict) {
		return err.Error()
	}
	if errors.Is(err, os.ErrPermission) {
		return "ERR_PERMISSION"
	}
	return "ERR_SETUP_IO"
}

func (m Manager) Prompt() string {
	args, _ := json.Marshal(m.args())
	if m.statusOnly {
		bin, _ := json.Marshal(m.Binary)
		return fmt.Sprintf("实验版只读 stdio，command 为 %s，args 为 %s。用 setup --list 核对 OCTACT_ORCA_MCP_CONFIG 显式指定的 JSON 路径与共享 Skills 目录。仅经授权执行 setup --agent orca。回读配置后，在客户端用 hosts_list 核验接入，勿输出凭据。", bin, args)
	}
	var env string
	if m.InstanceDir != "" {
		env = " OCTACT_HOME=" + m.InstanceDir
	}
	if m.Locale == "en-US" {
		if env != "" {
			env = " Set this environment variable for setup only:" + env + "."
		}
		return fmt.Sprintf("Connect Octact for the requested client and scope. Ask if unclear. Standard stdio MCP works standalone. Skills are optional guides for the controller.\nUsing the executable \"%s\", run setup --list to check clients and configuration paths.%s Stop on errors or conflicts. Do not print secrets.\nFor MCP only, merge the JSON or TOML snippet into the existing configuration. Use the path above for command and %s for args. Preserve all existing settings.\nOnly run setup --agent <ID> when Skills are also requested. Replace <ID> with the detected client ID. Check each result and backup, then run setup --list again.\nReload the client, call hosts_list to verify aliases, and report results or pending verification in English.", m.Binary, env, args)
	}
	if env != "" {
		env = " 仅为 setup 进程设置环境变量" + env + "。"
	}
	return fmt.Sprintf("按用户指定的客户端和范围接入 Octact，不明确时先询问。标准 stdio MCP 可单独使用，Skills 是控制端可选指南。\n使用可执行文件 \"%s\"，运行 setup --list 核对客户端和配置路径。%s遇到错误或冲突请停止，不输出秘密。\n只接入 MCP 时，按客户端格式合入 JSON 或 TOML，command 用上述路径，args 为 %s，保留已有配置。\n仅在用户要求同时安装 Skills 时运行 setup --agent <ID>，将 <ID> 替换为检测到的客户端 ID。逐项检查结果与备份，再运行 setup --list 复核。\n重载客户端后调用 hosts_list 核对别名，用中文汇总结果及待验证项。", m.Binary, env, args)
}

func (m Manager) Status(url string) map[string]any {
	tools, res, prompts := mcp.Catalog(m.statusOnly)
	toml := m.toml()
	if m.statusOnly {
		url, toml = "", ""
	}
	snippet, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{"octact": m.entry()}}, "", "  ")
	cmd := append([]string{m.Binary}, m.args()...)
	return map[string]any{"binary_path": m.Binary, "mcp_command": cmd, "mcp_http_url": url,
		"ai_install_prompt": m.Prompt(), "mcp_json_snippet": string(snippet), "mcp_toml_snippet": toml,
		"tools": tools, "resources": res, "prompts": prompts, "skills": m.guides(), "clients": m.List()}
}

func (m Manager) Change(req Request, remove bool) (Response, error) {
	lock.Lock()
	defer lock.Unlock()
	if !filepath.IsAbs(m.Home) || !filepath.IsAbs(m.Binary) || m.InstanceDir != "" && (!filepath.IsAbs(m.InstanceDir) || filepath.Clean(m.InstanceDir) != m.InstanceDir) || !remove && !req.InstallMCP && !req.InstallSkills {
		return Response{}, ErrParams
	}
	if m.statusOnly && (req.Agent != "orca" || m.orca == "") {
		return Response{}, ErrParams
	}
	var response Response
	for _, c := range m.clients() {
		if req.Agent != "all" && req.Agent != c.ID {
			continue
		}
		r := Result{ID: c.ID, Agent: c.ID}
		if err := m.change(c, req, remove, &r); err != nil {
			r.Error = err.Error()
			if m.RequireDetected {
				r.Error = diagnostic(err)
				if !c.Detected {
					r.Error = "ERR_NOT_DETECTED"
				}
			}
		} else {
			r.Installed = !remove
		}
		response.Results = append(response.Results, r)
	}
	if len(response.Results) == 0 {
		return Response{}, ErrParams
	}
	return response, nil
}

func (m Manager) change(c Client, req Request, remove bool, r *Result) error {
	var old, next []byte
	if m.RequireDetected && (!c.Detected || c.Error != "") {
		return errConfig
	}
	if remove || req.InstallMCP || m.RequireDetected {
		if c.Error != "" && !remove {
			return errors.New(c.Error)
		}
		var err error
		var installed bool
		old, next, installed, err = m.config(c, remove)
		// A missing MCP entry is valid on a cleanup retry. A conflicting
		// entry still fails in config before any file is touched.
		if err == nil && m.RequireDetected && !remove && !req.InstallMCP && !installed {
			return errConflict
		}
		if err != nil {
			return err
		}
	}
	if !remove && req.InstallSkills {
		if err := m.writeSkills(c.SkillsDir, false, r); err != nil {
			return err
		}
	}
	if next != nil {
		backup, err := replace(c.ConfigPath, old, next)
		r.Backup = backup
		if err != nil {
			return err
		}
	}
	if !remove {
		return nil
	}
	if m.sharedInUse(c) {
		return nil
	}
	return m.writeSkills(c.SkillsDir, true, r)
}

// Recheck the other clients before removal, even if the UI already
// inspected the directory. An unreadable peer configuration protects it.
func (m Manager) sharedInUse(c Client) bool {
	for _, other := range m.clients() {
		if other.ID == c.ID || other.SkillsDir != c.SkillsDir {
			continue
		}
		_, _, installed, err := m.config(other, false)
		// Leave shared guides alone when ownership cannot be established.
		if err != nil || installed || other.Detected && other.Error != "" {
			return true
		}
	}
	return false
}

func Export(dir string) (int, error)       { return Manager{}.export(dir) }
func ExportStatus(dir string) (int, error) { return Manager{statusOnly: true}.export(dir) }

func (m Manager) export(dir string) (int, error) {
	lock.Lock()
	defer lock.Unlock()
	if strings.TrimSpace(dir) == "" {
		return 0, ErrParams
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return 0, err
	}
	var r Result
	err = m.writeSkills(dir, false, &r)
	return r.SkillsWritten, err
}
