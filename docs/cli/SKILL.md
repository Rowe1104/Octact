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

1. 用 `octact setup --list` 核对检测结果、配置文件和技能目录。支持 `orca`、`claude-code`、`codex`、`cursor`、`antigravity`。找不到 Orca 配置时，可用 `OCTACT_ORCA_MCP_CONFIG` 指向实际配置的绝对路径。
2. 运行 `octact setup --agent cursor`，按需替换 ID。检查每项的错误和配置备份路径。`--agent all` 面向已检测到的客户端。`octact setup --prompt` 输出接入提示。
3. 重载客户端，调用 `hosts_list` 并核对别名。只要 Skill 文件时用 `octact setup --skills-dir ./exported-skills`。
4. 撤回指定接入用 `octact setup --remove cursor`，核对保留的用户配置与自定义技能，再重载。共享目录可能影响多个客户端。

也可把下列 stdio 条目合入支持该格式的客户端配置，将绝对路径改为实际位置。保留既有服务器条目。

```json
{"mcpServers":{"octact":{"command":"/opt/Octact/octact","args":["mcp"]}}}
```

Windows 示例使用 CLI 的绝对路径。已有旧版接入时，先备份客户端配置，再核对并更新 command。

```json
{"mcpServers":{"octact":{"command":"D:\\Apps\\Octact\\octact-cli.exe","args":["mcp"]}}}
```

更多示例见[本机 API 和 MCP](../architecture/protocol-and-mcp.md)。
