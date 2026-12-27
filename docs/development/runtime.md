# v1 用户态实例

同一二进制提供 Daemon、CLI 与 stdio MCP。首次运行使用所有者独占的空目录，后续命令指定同一路径。Windows 使用用户 DPAPI。Linux 与 macOS 管理员须预置独立的 32 字节随机二进制密钥文件，权限 0600，通过 `OCTACT_KEY_FILE` 传绝对路径。单独存放密钥目录，远离数据根、安装目录和实例树，不把密钥内容放入环境变量。UDS 路径过长时选用短的私有目录。

```text
octact version
octact daemon --instance-dir E:\Private\node-b --name bench-b
octact inspect --instance-dir E:\Private\node-b --json
octact status --instance-dir E:\Private\node-b --target local --json
octact mcp --instance-dir E:\Private\node-b
```

Daemon 在前台运行，后续命令另开终端执行。未指定目录时使用系统用户配置目录的 Octact/default。普通客户端可通过单实例锁自动拉起，急停只连已运行的 stop 端点。初装生成 policy.yaml、身份、请求库、审计链和锁存文件。异常退出按暂停启动。策略损坏时仅有 inspect、pause 和 policy check/apply，修复后仍需审核并执行 resume。

<a id="stop-daemon"></a>

## 停止前台实例

在启动该实例的终端按 Ctrl+C。Windows 请使用能传递控制事件的独立控制台，等 PowerShell 提示符返回，立即检查 `$LASTEXITCODE` 为 0。检查同一解压目录下该实例的 Daemon 及其子进程已退出。不要用 `status` 判断是否停机，普通客户端可能重新拉起实例。

若没有退出，先在另一终端对同一实例执行 `octact pause --instance-dir <实例绝对路径>`，替换路径占位符并确认暂停结果。暂停只阻断受控访问。用任务管理器的“详细信息”核对映像路径、命令行中的实例目录和 PID，回到原前台控制台取消文本选区后再按 Ctrl+C。仍无法确认停止时，保持入站关闭，停止升级或移动文件，交由本机管理员处理。不要向其他控制台发送事件或按名称结束进程。

<a id="stop-storage"></a>

## Windows 实例卷急停验收

程序解压目录存放可执行文件和桌面资源，`--instance-dir` 指向的私有目录存放身份、策略和审计。急停写穿的是实例卷上的 `pause.audit`。优先将实例放在低延迟的独立存储上，避开大文件复制、构建等持续占用的卷。单次同步写就可能超过 100 ms，硬盘类型或空闲时的平均值都不能保证达标。

开启入站前请在目标机器、目标卷和实际部署条件下测试。按[构建指南](build.md)准备与程序同一提交的源码、Go 工具链和隔离构建缓存。只在测试子进程环境中将 `TEMP`、`TMP`、`TMPDIR` 指向实例所在卷全新的私有测试目录。不要使用真实实例目录。确认测试目录没有重解析点，核对实际生成的 `stoptest/pause.audit` 位于目标卷。

Go 1.27 的 `t.TempDir()` 优先使用进程环境中的 `GOTMPDIR`。若编译临时目录在另一卷，请在专用测试会话中把 `GOENV` 指向独立配置文件，仅写入一行 `GOTMPDIR=编译临时目录的绝对路径`（替换实际路径，UTF-8 无 BOM、LF）。从该会话移除环境变量 `GOTMPDIR`，用 `go env GOTMPDIR` 检查编译目录。测试运行时则使用系统临时目录。不要修改全局环境。

1. 在空闲时运行 `go test -count=5 -v -run '^TestGUIStop$' ./platform/windows`，再在代表日常并发读写的负载下运行同一命令。仅使用获授权的隔离测试会话和测试数据。每轮应同时有 `busy=false` 和 `busy=true`，后者在测试内额外并发查询状态。
2. 保留完整日志，逐条检查 `stop ack`（确认）、`rejection observed`（后续调用被拒绝）与 `pause.audit durable`（写穿回执完成）。三项从同次点击起分别计时，每项都须小于 100 ms。锁存和确认可以先于落盘，不能用前两项推断写入成功。
3. 任一样本超时、缺失或测试报错，保持入站关闭。排查存储争用或更换实例卷后完整重测，保留原失败记录。测试使用隔离桌面消息，现场仍需验收原生提示、实际点击与权限。不要关闭写穿、跳过审计或放宽时限。

## 入站与信任

- 默认关闭入站。Windows 桌面可在启动时加 `--indicator`，启动同会话独立原生提示进程，经映像摘要、继承管道凭据和 stop 自检，每次派发前等待可见确认。失联闭锁。尚待现场实拍、锁屏和混合 DPI 验收。macOS 与 Linux 的原生提示由[桌面包](../desktop.md)启动，独立核心包不携带该组件。
- 纯终端服务器须由管理员启动时显式加 `--headless`。检测有图形会话时拒绝启用。Linux 检查显示环境、X11 套接字与 systemd 会话。Unix 敏感复核需要 Daemon 的控制终端。
- 访问按[本机配对演练](../architecture/local-admin.md)进行。邀请只写控制终端，配对无回显输入。双方通过独立渠道核对完整指纹。用 `daemon --advertise IP:PORT` 追加至多三个已验证私网候选地址，可重复传参。候选地址加入邀请，不增加监听。仅 TCP 不可达时尝试下一个候选，身份失败终止，断链不重放请求。
- 当前以本机用户账号为信任边界。MCP 只连 api。禁止把同账号的任意程序当作隔离主体。Windows 客户端核对同 SID、服务 PID 与当前映像文件身份，开发版未签名。多用户部署仍需独立服务身份、签名及安装 ACL 验收。

## 业务与复验

本构建接线 node.status、node.doctor、node.request_status、exec.run、sync.manifest、sync.apply、log.tail，以及[接口表](../architecture/interfaces.md)列出的 process、pty、tunnel 的 11 个方法和 gui 的 6 个方法。状态新增可选 version 与 listening。doctor 可达时返回 tcp=ok，解码保留历史 reachable。旧闭合 Schema 不能直接校验新字段，联调使用同版。未传探测地址返回 skipped，越权返回 ERR_TARGET_DENIED。

出站须放行 outbound_targets 和本机 local_scopes。被控端另查逐设备授权与 inbound_max_scopes。源目录须满足控制端读根，目标须满足被控端读写根，暂存目录与目标同卷。源中发现保护项时上传整体拒绝。写请求返回 request_id，失联后按[接口表](../architecture/interfaces.md)回查。执行还要求独立低权身份与可信程序 ACL。拥有本机密钥的用户进程不能直接承担该身份。三个用户启动器均未配置生产执行助手，未提供隔离 Executor 时即使策略放行也返回 ERR_UNAVAILABLE。

Windows 集成测试使用独立临时目录、真实 Named Pipe、回环 mTLS、Yamux 与 Windows Job。仅测试编译单元注入测试终端、复核、无图形会话和仅允许运行固定测试入口的执行器。将生产程序构建到临时目录以外的独立 bin 目录，设置 `OCTACT_E2E_BINARY` 为其绝对路径，执行以下命令额外验证生产 Daemon 与 MCP 进程。

```text
go test -count=1 -v -run TestRuntime ./platform/windows ./core/internal/transport
```

回环结果仅代表本机。其他系统原生运行、桌面提示、生产执行身份、私网多机矩阵与实际外部 MCP 客户端需另验。GUI 需要独立的[桌面助手](../architecture/gui-helper.md)，可设置 OCTACT_GUI_BIN 指向生产程序后运行 TestGUIIsolated。

## 长会话与管理边界

`version` 列出路由能力。生产启动器的 `Host.Isolated()` 仍返回空，独立执行助手须同时实现 `ports.Executor` 和需要的 `ports.Processes`、`ports.Terminals`。缺少隔离时启动程序和 PTY 均拒绝，不能以 Daemon 身份执行。Windows 测试只运行固定测试子入口，验证真实 Job、ConPTY 与双节点传输。桌面受控提示覆盖活跃租约，同一设备可在可见期间继续调用，其他设备须等该区间结束。原生界面仍需实拍验收。

控制端必须显式将 tunnel 加入 local_scopes 并批准具体 allowed_destinations，被控端另需相应入站授权和目的白名单。共享账号机器默认不要授予该权限。每个会话单独核对附着流，关闭先停本地监听。MCP 仅使用 api，独占持久连接，退出撤销其资源。常用命令见 [SKILL](../cli/SKILL.md)。

`audit search` 只走 admin。时间为 UTC 的 Z 格式，精确到毫秒，起含止不含。每页最多 100 个脱敏事件，按时间和序号倒序。分页带原过滤项和 `--cursor`。快照只容许新增检索自身的审计尾部，其他追加、保留边界变化或游标不匹配须丢弃游标重新查询。`--export ABS` 现场确认后从本页起导出至末页，目标须为同卷写根内全新文件，格式为 UTF-8 JSONL。

## 本机集成适配器

只修改当前用户已存在的受支持配置。默认使用用户主目录，隔离测试可显式设置 `OCTACT_INTEGRATION_HOME` 指向绝对测试根，路径无效时直接失败。配置上限 8 MiB，接受无版本字段的下表结构或显式配置格式 1，拒绝未知格式、重复键和损坏文件。此处核验配置结构，未检测客户端安装包版本，也未启动第三方客户端。其他布局须单独验收。

| 客户端 | 主目录相对位置 | 节点 |
| --- | --- | --- |
| [Claude Code](https://code.claude.com/docs/en/mcp) | .claude.json | mcpServers.octact |
| [Codex](https://developers.openai.com/codex/mcp) | .codex/config.toml | mcp_servers.octact |
| [Cursor](https://cursor.com/guides/coding-agent-mcp) | .cursor/mcp.json | mcpServers.octact |
| [Antigravity](https://antigravity.google/docs/build-mcp-servers/) | .gemini/config/mcp_config.json | mcpServers.octact |
| [Windsurf](https://grafana.com/docs/grafana/latest/ai-tools/mcp/clients/windsurf/) | .codeium/windsurf/mcp_config.json | mcpServers.octact |

在已审核主目录下预置仅所有者可访问的 `.octact` 和 `.octact/integrations.json`。例如只允许 Codex 的管理配置为 `{"version":1,"clients":{"codex":true}}`。此文件由本机管理员配置，当前以账号为信任边界。预览不创建文件。应用和撤回只在本机进程执行，需系统确认，JSON 输出不替代确认。写入当前程序绝对路径和固定参数 mcp。缓存归属、原始文件摘要、原权限及变更片段到同目录下的客户端归属文件，留置锁文件以串行化修改。只新增原先不存在的值，已有同值不接管。撤回检测到同名编辑时保留用户值并返回 ERR_REQUEST_CONFLICT。若无法确认回滚完整，返回 ERR_ROLLBACK，保留证据由本机处置。

打包清单的只读检查命令为 `python packaging/validate.py`。Windows、macOS 与 Linux 模板分别见 [MSI](../../packaging/windows/README.md)、[DMG](../../packaging/darwin/README.md) 和 [DEB/RPM](../../packaging/linux/README.md)。
