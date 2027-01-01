# Octact CLI 操作参考

Apple Silicon 实验版请直接查看 [Darwin arm64 实验接入](#darwin-arm64-实验接入)。以下完整命令示例适用于 Windows 和 Linux。客户端可安装的五份标准 Skill 随程序内置。示例假设 `octact` 在 PATH 中，Windows 请改用 `.\octact-cli.exe`。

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

仅隔离实验构建提供 [双端 TCP 与 QUIC 只读邀请](../development/build.md#双机最小复验)。`invite-id` 仅在停服时读取或初始化本机身份，`serve --invite-tcp` 或 `serve --invite-quic` 须指定对应传输的两端数字地址、端口和对端指纹。QUIC 使用固定 UDP 源端口和独立的 v3 卡片，不能与 TCP 混用或自动回退。邀请操作只由本机 CLI 通过标准输入完成。不要把邀请交给 MCP、Skills、`hosts add` 或独立 stdio。

## 接入和撤回

标准 stdio MCP 可单独使用，Skills 是控制端的可选操作指南。只接入 MCP 时，按客户端格式合入下方 JSON 或 TOML 片段，保留其他服务器和自定义字段。也可在「连接 AI → 高级配置」复制当前实例的配置。重载客户端后调用 `hosts_list` 核对别名。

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

## Darwin arm64 实验接入

先按[构建指南](../development/build.md#darwin-arm64-实验-cli)启动和配对。[只读 stdio](../architecture/protocol-and-mcp.md#darwin-arm64-只读-stdio) 仅提供 `hosts_list` 和 `host_status`。在客户端核对可执行文件绝对路径与 `setup --prompt` 给出的参数。不要把运行令牌或连接码写入客户端配置。

本机 Orca 的 `orca skills install --help` 说明共享目录为 `~/.agents/skills`。`orca mcp list --help` 说明如何列出服务器，未给出用户可写的配置文件路径。下例仅演示在隔离目录中合并兼容 `mcpServers` 的 JSON 与安装一份 [octact-lan-status](../../skills/experimental/octact-lan-status/SKILL.md)。实际客户端是否读取配置与指南须单独验证。

```sh
(
  set -eu
  lab=$(mktemp -d)
  lab=$(cd "$lab" && pwd -P)
  export HOME="$lab" OCTACT_SETUP_HOME="$lab" OCTACT_HOME="$lab/instance"
  export OCTACT_ORCA_MCP_CONFIG="$lab/orca-test.json"
  printf '%s\n' '{"mcpServers":{}}' > "$OCTACT_ORCA_MCP_CONFIG"
  octact setup --list
  octact setup --agent orca
  octact setup --list
  octact setup --remove orca
  octact setup --list
)
```

仅支持 `orca`。安装和撤回须显式指定规范绝对路径。使用 `OCTACT_SETUP_HOME` 时，配置路径须在该目录下，Skills 也以该目录为根。单独导出用 `octact setup --skills-dir <目录>`。配置备份应按敏感文件保护。修改过的同名条目会阻止覆盖与撤回。自改指南保留并报告错误，MCP 条目可能已经移除，须回读确认。检查后清理示例临时目录。

### 主控单文件传输

仅限 Apple Silicon 实验版主控与已配对、支持 v2 文件流的节点。先用 `octact status lab` 核实身份，将完整的 `node_id` 保存到 shell 变量 `id`。停止原前台节点。准备独立的本机收发目录，使用无符号链接的规范绝对路径，当前用户所有，权限 0700，无扩展 ACL。勿使用主目录、实例目录或其上下级目录。仅将要上传的普通文件放入此目录，权限 0600、单硬链接、无扩展 ACL。传输时不要改动文件。

以下命令假定已设置本机私网 IPv4 变量 `ip`，远端为 Linux。回环测试省略 `--listen`。每个授权项都可重复指定，上传最后一项为远端目录，下载最后一项为新建的本机文件名。

```sh
octact serve --listen "$ip:7680" --file-dir "$HOME/OctactExchange" \
  --upload "$id" 样本.bin /srv/inbox \
  --download "$id" /srv/out/report.txt 报告.txt
```

在使用同一实例的另一终端运行获准操作，或用 `octact mcp --files` 启动一次显式授权的 stdio 会话。MCP 工具名为 `fs_transfer`，参数同下。默认 setup 不配置文件权限。

```sh
printf '%s\n' '{"from_host":"local","from_path":"样本.bin","to_host":"lab","to_path":"/srv/inbox"}' | octact v2 fs_transfer -
printf '%s\n' '{"from_host":"lab","from_path":"/srv/out/report.txt","to_host":"local","to_path":"报告.txt"}' | octact v2 fs_transfer -
```

本机只接受单个非隐藏文件名。下载以排他重命名发布，已有目标保持原样。远端可使用 POSIX 或带盘符的绝对路径，须由目标机维护者确认实际路径与权限，避免符号链接或重解析点。现有 v2 PUT 会创建缺失目录，且不支持原子排他新建。主控在授权目录内生成随机的 `octact-….bin` 文件名，调用者不能指定已有文件名。请以成功结果的 `to_path` 为准，核对字节数和 SHA-256。结果不明时先在目标目录核实，勿自动重放。停服即撤销本次授权。详见[协议与限制](../architecture/protocol-and-mcp.md#darwin-arm64-主控文件传输)。

### 主控命令调用

仅在目标维护者明确授权后使用。先用 `octact status lab` 核对已配对的 Windows 或 Linux 节点，将完整的 `node_id` 存入 `id`。授权允许持有本机运行令牌的客户端以目标端节点进程的权限执行任意命令，无逐条审批或目录限制。不要将此权限交给不可信客户端。

停止原前台节点并单独启动命令模式。示例中的 `ip` 为本机私网 IPv4，回环实验省略 `--listen`。多个目标逐个重复 `--allow-exec <完整节点 ID>`。不能同时使用文件模式。

```sh
octact serve --listen "$ip:7680" --allow-exec "$id"
```

在同一实例的另一终端用标准输入提交 JSON。以下只读示例适用于 Linux，使用已核实的节点 ID。

```sh
printf '{"host":"%s","argv":["hostname"],"timeout_sec":10}\n' "$id" | octact v2 exec -
```

也可用 `octact mcp --exec` 显式启动 stdio 会话。确认 `tools/list` 包含 `exec`，逐次核对用户授权与目标。不要传入秘密。检查退出码、超时和截断标记。取消、超时、断连或回执丢失后先用 `octact audit --action exec` 和目标端记录核实，切勿自动重发。停服即撤销授权。详见[参数与错误](../architecture/protocol-and-mcp.md#darwin-arm64-主控命令调用)。

## 跨进程浏览器示例

先核实实际安装路径、授权和桌面空闲。下例假定已获前台操作授权，`lab` 是主机别名。每行给出工具名和参数，按观察结果逐步执行，勿整段重放。CLI 可用 `.\octact-cli.exe v2 <工具名> -` 从标准输入读取该行的 UTF-8 JSON 对象。

1. 对比启动前后所有 PID 的窗口、标题变化及已有窗口。路径与 URL 是两个独立参数。`810` 代表示例启动 PID，替换成返回值。

```text
gui_windows {"host":"lab"}
process_start {"host":"lab","argv":["C:\\Program Files (x86)\\Microsoft\\Edge\\Application\\msedge.exe","https://github.com/Rowe1104/Octact"],"visible":true,"foreground":true}
gui_wait {"host":"lab","pid":810,"window_title":"Edge"}
gui_windows {"host":"lab"}
```

2. PID 等待超时只说明条件未确认。浏览器可能沿用其他 PID。示例中，实际核实的窗口为 `42`、PID 为 `720`。用现场值替换，查地址栏值和窗口标题。目标已达即停止，归属不明或多个候选就报告阻塞，勿重启或输入。

```text
gui_snapshot {"host":"lab","window":"42"}
```

3. 仅在仍需导航且允许修改该窗口时，确认窗口 PID、地址栏身份、enabled 和 actions 中的 set_value。把 `uia-address` 换成新 ref。覆盖后重新读值，`verified=true` 只确认写值。失败或结果不明时先检查状态。

```text
gui_act {"host":"lab","window":"42","pid":720,"action":"set_value","ref":"uia-address","text":"https://github.com/Rowe1104/Octact"}
gui_snapshot {"host":"lab","window":"42"}
```

4. 仅在确认同一窗口仍在前台、地址正确、焦点确在地址栏且无弹窗时按一次 Enter。焦点不明就停。最终复查实际地址和页面标题，证据不足报告未验证。

```text
gui_act {"host":"lab","window":"42","pid":720,"action":"press_key","keys":["Enter"]}
gui_snapshot {"host":"lab","window":"42"}
```
