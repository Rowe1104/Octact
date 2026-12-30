# Octact CLI 操作参考

这里是命令示例。客户端可安装的五份标准 Skill 随程序内置。示例假设 `octact` 在 PATH 中，Windows 请改用 `.\octact-cli.exe`。

## 连接和验证

目标机打开桌面或在前台运行 `octact serve`，另开终端运行 `octact hosts code`。控制机也保持节点运行。经可信渠道取得连接码，避免在参数和历史中留下秘密。

```sh
octact hosts add - --alias build-linux
```

粘贴连接码后结束输入（Linux 用 Ctrl+D，Windows 用 Ctrl+Z 后回车）。再执行下列命令。

```sh
octact hosts list
octact status build-linux
octact exec --host build-linux hostname
octact audit --host build-linux --limit 10
```

`octact hosts rm build-linux` 只删除本机保存的记录。要使旧凭据失效，在签发机执行 `octact reset-token`，再向仍受信任的控制端分发新码。

## 接入和撤回

标准 stdio MCP 可单独使用，Skills 是控制端的可选操作指南。只接入 MCP 时，按客户端格式合入下方 JSON 或 TOML 片段，保留其他服务器和自定义字段。也可在「MCP & Skills → 快速接入」复制当前实例的配置。重载客户端后调用 `hosts_list` 核对别名。

1. 用 `octact setup --list` 核对检测结果、配置文件和技能目录。支持 `orca`、`claude-code`、`codex`、`cursor`、`antigravity`。找不到 Orca 配置时，可用 `OCTACT_ORCA_MCP_CONFIG` 指向实际配置的绝对路径。
2. 一键安装默认合装 MCP 和 Skills。需要两者时，运行 `octact setup --agent cursor`，按需替换 ID。检查每项的错误和配置备份路径。`--agent all` 会尝试所有支持的客户端，仅在用户明确要求全部接入时使用。`octact setup --prompt` 输出接入提示。
3. 重载客户端，调用 `hosts_list` 并核对别名。只要 Skill 文件时用 `octact setup --skills-dir ./exported-skills`。
4. 撤回指定接入用 `octact setup --remove cursor`，核对保留的用户配置与自定义技能，再重载。共享目录可能影响多个客户端。

只配置 MCP 的示例如下。按客户端选择一种格式，将命令改为已安装程序的绝对路径。

```json
{"mcpServers":{"octact":{"command":"/usr/lib/octact-desktop/octact","args":["mcp"]}}}
```

Codex 使用 TOML。Linux CLI 的 deb 使用 `/usr/bin/octact`。静态版填实际绝对路径，例如 `/home/alice/.local/bin/octact` 或 `/usr/local/bin/octact`，自定义前缀时填该目录下的 `bin/octact`。

```toml
[mcp_servers.octact]
command = "/usr/lib/octact-desktop/octact"
args = ["mcp"]
```

Windows 示例使用 CLI 的绝对路径。已有旧版接入时，先备份客户端配置，再核对并更新 command。

```json
{"mcpServers":{"octact":{"command":"D:\\Apps\\Octact\\octact-cli.exe","args":["mcp"]}}}
```

更多示例见[本机 API 和 MCP](../architecture/protocol-and-mcp.md)。
