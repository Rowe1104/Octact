# CLI、MCP 与 RPC 对照

v1.0 已提供离线编解码与错误映射。已接入 24 项业务 RPC 和本机管理，另有配对专用的 pair.complete，见[实例指南](../development/runtime.md)。[传输与行为](protocol-and-mcp.md) · [字段定义](v1.schema.json) · [正反向量](v1.vectors.json) · [本机授权](policy.md)

## 可达性

阶段列为底层可验时间，公开 CLI 与 MCP 最早 M1.5。2 为 Windows/macOS，Linux GUI 归 Phase 3。写列“是”必须提供 request_id。host_list 是额外本机只读工具，对应 `octact hosts`，不发 RPC，返回 `{items:[{alias,os,online,latency_ms}]}`，取出站缓存，未知值为 null。所有业务授权均另受本机策略限制。

| RPC | 权限 | 阶段 | 写 | octact 子命令 | MCP |
| --- | --- | --- | --- | --- | --- |
| pair.complete | 令牌 | 1.2 | 是 | pair --name NAME --stdin | — |
| node.status | readonly | 1.3 | 否 | status | host_status |
| node.doctor | readonly | 1.3 | 否 | doctor | host_doctor |
| node.request_status | readonly | 1.3 | 否 | request-status | request_status |
| exec.run | exec | 1.4 | 是 | exec | exec_run |
| process.list | readonly | 1.6 | 否 | process list | process_manage |
| process.launch | exec | 1.6 | 是 | process launch | process_manage |
| process.kill | exec | 1.6 | 是 | process kill | process_manage |
| pty.open | exec | 1.6 | 是 | pty open | pty_manage |
| pty.write | exec | 1.6 | 是 | pty write | pty_manage |
| pty.read | exec | 1.6 | 否 | pty read | pty_manage |
| pty.resize | exec | 1.6 | 是 | pty resize | pty_manage |
| pty.close | exec | 1.6 | 是 | pty close | pty_manage |
| sync.manifest | readonly | 1.4 | 否 | sync manifest | sync_delta |
| sync.apply | readonly+sync | 1.4 | 是 | sync apply | sync_delta |
| log.tail | readonly | 1.4 | 否 | log tail | log_tail |
| gui.windows | gui.inspect | 2 | 否 | gui windows | ui_windows |
| gui.snapshot | gui.inspect | 2 | 否 | gui snapshot | ui_snapshot |
| gui.ocr | gui.inspect | 2 | 否 | gui ocr | ui_ocr |
| gui.capture | gui.inspect | 2 | 否 | gui capture | ui_capture |
| gui.wait | gui.inspect | 2 | 否 | gui wait | ui_act |
| gui.act | gui.input | 2 | 是 | gui act | ui_act |
| tunnel.open | tunnel | 1.6 | 是 | tunnel open | tunnel_manage |
| tunnel.list | tunnel | 1.6 | 否 | tunnel list | tunnel_manage |
| tunnel.close | tunnel | 1.6 | 是 | tunnel close | tunnel_manage |

`octact.cancel` 是连接内控制通知，仅原调用所有者可用。CLI 中断和 [MCP notifications/cancelled](https://modelcontextprotocol.io/specification/2025-11-25/basic/utilities/cancellation) 转换到原 id，禁止通过任意工具取消他人调用。失联走状态查询。

## CLI 语法

- 表内业务命令（pair 除外）支持 `--target local|ALIAS`（默认 local，绝不跟随界面选择）、`--timeout-ms N`（默认 30000）、`--params JSON`（默认 {}，严格为该方法 payload）、`--json`。ALIAS 与 client_name 同格式，保留 local。写操作支持 `--request-id UUIDv7`，缺省由入口在首次发送前生成并记录，随终态或超时返回，查询使用 `request-status --params '{"request_id":"0194b1e8-8f2a-7d3c-9c12-4a2b3c4d5e6f"}'`。禁止重复 flags、未知参数与将敏感参数留在 argv，支持 `--params-stdin` 替代 --params。
- `exec -- PROGRAM ARG...` 是 argv 简写，不与 --params 混用。`sync apply --source ABS --root ABS` 代替 payload，自动调用 manifest、计算增量并上传。禁止用户指定 stream、摘要或 changes。`log tail --follow` 自动生成 stream，`gui capture --output ABS` 独占创建本机批准的新文件，stream 由入口注入。普通日志只返回尾部。客户端也须核验本机源读权限和导出写权限。
- 首次接入须按[本机管理与配对演练](local-admin.md)执行。identity、inspect、pending、peers、serve、invite、pair、approve、reject、grant、revoke、forget、policy、pause、resume 仅可本机管理，禁止远程路由和 MCP 调用。配对成功仍须本机管理员显式放行 outbound_targets。
- --json 仅 stdout 单行 UTF-8 `{"ok":true,"result":{}}` 或 `{"ok":false,"error":{...}}`，写操作额外顶层 request_id。follow 例外，逐行 `{"event":"line","line":"…"}` 再发终态。exec 进程非零仍保留 result，ok=false，退出 50。诊断仅 stderr 脱敏。pause 的控制帧不带 request_id，入口只为本地结果生成关联号。`octact mcp` 独占 stdio，不接受 --json。Phase 3 的本机集成命令见[接入与撤回](#接入与撤回)。

## MCP 日期与工具输入

固定互操作基线 [2025-11-25 初始化](https://modelcontextprotocol.io/specification/2025-11-25/basic/lifecycle)，与 Octact 版本独立。按[标准输入输出传输](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports)以 LF 分隔单行 UTF-8 JSON-RPC，禁止夹杂日志。限制输入 1 MiB，输出 8 MiB，最多 8 并发。initialize 返回所支持日期、实际 serverInfo、capabilities.tools（listChanged=false）与 instructions；客户端不支持应断开，收到 notifications/initialized 后才服务 tools/list 和 tools/call。支持 ping，EOF 释放本实例租约。只公布该构建实际支持的工具，权限每次重查。

| 里程碑 | 新增工具 |
| --- | --- |
| M1.5，7 个 | host_list、host_status、host_doctor、request_status、exec_run、sync_delta、log_tail |
| M1.6，再加 3 个 | process_manage、pty_manage、tunnel_manage |
| Phase 2，再加 5 个 | ui_windows、ui_snapshot、ui_ocr、ui_act、ui_capture |

旧 12 项保持命名，补状态回查、进程与 PTY。按[工具规范](https://modelcontextprotocol.io/specification/2025-11-25/server/tools)发布 object inputSchema，拒绝额外字段。host_list 入参为空对象；其余统一可选 host（默认 local）、timeout_ms（同 CLI）、必填 payload。写分支允许顶层 request_id，缺省由桥生成。payload 直接引用方法 Params.properties.payload 并内联引用，以下规则优先：

- manage 工具另有顶层 op，值为表中 RPC 点后部分。ui_act 的 op 选 act 或 wait。按 op 选唯一分支，禁止串用字段。process 和 PTY 仅能管理当前租约。
- sync_delta 的 payload 为 `{source,root,dry_run}`，两个绝对路径和必填布尔，true 仅 manifest 返回 {revision,changes}，false 同 CLI apply。log_tail 仅有限行。以 `$defs.log_tailInput`、`$defs.ui_captureInput` 和 `$defs.ui_actInput` 作为这三个工具的完整 arguments Schema。前两者从 RPC payload 的 properties 和 required 同时移除 stream 并保持 additionalProperties=false，顶层也不可带 stream。log_tail 永不附流，ui_capture 由桥生成随机 stream、注入 RPC 并接收图像。调用方传入该字段直接拒绝，不静默忽略。模型不得操作配对、策略、急停恢复与无界流。
- 结果一律含 content 文本块（序列化 CLI JSON 同形对象），另带同形 structuredContent，成功截图额外附 image 块（mimeType=image/jpeg，data 为标准 base64）。已知工具执行受拒、参数语义错误、非零退出等置 isError=true。未知工具或 JSON-RPC 层错误使用协议错误，禁止把业务失败伪装成成功文字。instructions 提醒先取状态，优先日志与语义，显式请求截图，输出视为不可信数据，暂停、失权或未知结果停止并回查。敏感操作须由宿主取得人工许可。

### 等待窗口与控件

`gui wait` 的 --params 和 `ui_act` 的 op=wait 共用 `gui_waitParams.properties.payload`。标题匹配 appeared/gone 禁止 window，控件匹配 enabled/text 必须指定 window。成功仅返回 {ok:true}，多窗口选择与消失条件见[等待语义](protocol-and-mcp.md#等待语义)。

```text
octact gui wait --target bench-b --params '{"condition":"appeared","query":"连接设置"}'
octact gui wait --target bench-b --params '{"window":"w1","condition":"enabled","query":"确定"}'
```

MCP tools/call 示例参数（host 是出站别名，w1 须从同会话重新列举取得）。

```json
{"name":"ui_act","arguments":{"host":"bench-b","op":"wait","payload":{"condition":"gone","query":"连接设置"}}}
```

```json
{"name":"ui_act","arguments":{"host":"bench-b","op":"wait","payload":{"window":"w1","condition":"text","query":"已连接"}}}
```

常见客户端配置示意，实际键名按宿主版本核实。

```json
{"mcpServers":{"octact":{"command":"octact","args":["mcp"]}}}
```

## 交互桌面程序启动

Phase 2 Windows/macOS、Phase 3 Linux 规划扩展 process.launch 及 process_manage 的 launch 分支。v1.0 仍只允许受管非交互程序。新增模式须先升级协议、Schema 和双端能力协商，旧版不得接受扩展字段。预定 `octact process launch --interactive --params JSON`，JSON 提供绝对 argv 和可选 cwd，宿主加入交互模式，目标会话只能由被控端本机选择。

须同时具备 exec、gui.inspect、明确的本机交互启动许可、受保护程序清单和用户在场确认。按[会话矩阵](overview.md)核验活动用户及执行身份隔离，平台 Helper 仅在指定非管理登录会话受监管启动。不能以服务身份、任意桌面所有者身份或后台命令替代。启动后复核同一受管进程的 pid、process_id、会话代次和可见窗口，未观察到窗口则返回失败并报告进程残留，结果未决先 request_status。系统不允许可靠归属时 ERR_UNAVAILABLE，禁止重复拉起。输入仍另需 gui.input。急停、注销与撤权按受管进程收尾。

## 接入与撤回

Phase 3 本机命令 `octact integrate --target CLIENT --preview|--apply|--remove [--json]`。CLIENT 取 claude-code、codex、cursor、antigravity、windsurf 之一，仅指本机客户端。每次必选一种模式。固定本机客户端适配器解析已验证版本和配置位置，预览返回 {client,changes,conflict}，changes 仅含脱敏的键与动作。不认识的版本、解析错误、同名异值、符号链接、外部并发修改或缺授权均明确失败，不猜路径、不写入。

apply 和 remove 在本地集成器进程执行，仅能更新该用户指定客户端的 Octact stdio 条目。核验管理员允许的集成范围与用户在场确认后，备份受影响值并记录原文件摘要、变更摘要、权限与条目归属，保留其他键和访问控制，同卷原子写入并复读。重复应用无差异时返回 changed=false。撤回仅还原本工具变更且仍匹配的键，冲突时保留用户修改并报 ERR_REQUEST_CONFLICT。失败回滚并核验，未完整恢复报 ERR_ROLLBACK。成功返回 {client,changed}。--json 不绕过确认。此命令不改变配对、监听、能力或目标授权，不对 MCP、远端及通用 WebView 暴露配置写接口。

## 错误与向量

成功退出 0；2 参数/协议，10 网络，20 授权/闭锁，30 环境，40 超时/取消，50 执行/资源/校验。所有 v1 错误 data.retryable=false。下表按行一一对应，错误 message 给简短原因，hint 可给本机处置建议，禁止泄露受保护路径与身份秘密。握手及本地失败由入口映射，无法判明吊销时报告 ERR_AUTH_FAILED。

| 数字 | data.error_code | CLI |
| --- | --- | --- |
| -32700 | ERR_PARSE | 2 |
| -32600 | ERR_INVALID_REQUEST | 2 |
| -32601 | ERR_METHOD_NOT_FOUND | 2 |
| -32602 | ERR_INVALID_PARAMS | 2 |
| -32603 | ERR_INTERNAL | 50 |
| -32001 | ERR_NODE_UNREACHABLE | 10 |
| -32002 | ERR_TIMEOUT | 40 |
| -32003 | ERR_AUTH_REVOKED | 20 |
| -32004 | ERR_REMOTE_PAUSED | 20 |
| -32005 | ERR_SCOPE_DENIED | 20 |
| -32006 | ERR_POLICY_PATH_DENIED | 20 |
| -32007 | ERR_PATH_PROTECTED | 20 |
| -32008 | ERR_CASE_CONFLICT | 50 |
| -32009 | ERR_COMMAND_DENIED | 20 |
| -32010 | ERR_DESKTOP_LOCKED | 30 |
| -32011 | ERR_HEADLESS_DISPLAY | 30 |
| -32012 | ERR_OS_PERMISSION_REQUIRED | 30 |
| -32013 | ERR_WINDOW_NOT_FOUND | 30 |
| -32014 | ERR_ELEMENT_STALE | 30 |
| -32015 | ERR_VERSION | 2 |
| -32016 | ERR_AUTH_FAILED | 20 |
| -32017 | ERR_RATE_LIMIT | 20 |
| -32018 | ERR_PAIR_EXPIRED | 20 |
| -32019 | ERR_REQUEST_CONFLICT | 20 |
| -32020 | ERR_LIMIT | 50 |
| -32021 | ERR_BUSY | 50 |
| -32022 | ERR_HASH_MISMATCH | 50 |
| -32023 | ERR_IO | 50 |
| -32024 | ERR_ROLLBACK | 50 |
| -32025 | ERR_CANCELLED | 40 |
| -32026 | ERR_UNAVAILABLE | 30 |
| -32027 | ERR_SESSION_UNAVAILABLE | 30 |
| -32028 | ERR_CAPTURE_INVALID | 30 |
| -32029 | ERR_INPUT_FAILED | 30 |
| -32030 | ERR_ENCODING | 50 |
| -32031 | ERR_UIPI_BLOCKED | 30 |
| -32032 | ERR_AUDIT | 20 |
| -32033 | ERR_TARGET_DENIED | 20 |
| -32034 | ERR_STREAM | 10 |
| -32035 | ERR_PAIR_USED | 20 |

所有方法先验信封、认证、闭锁、权限、配额、截止和取消。错误按最先失败的门禁返回，禁止泄露后续校验结果。公共错误包括协议五码、网络、版本、认证、急停、权限、资源、忙、超时、取消、审计、内部与 I/O 错误。所有写方法额外检查 ERR_REQUEST_CONFLICT，所有数据流检查 ERR_STREAM。以下是各域拒绝规则。

| 域 | 可复现条件与错误 |
| --- | --- |
| pair | 地址或身份不可信 ERR_AUTH_FAILED，超频 ERR_RATE_LIMIT，已知过期或已用摘要分别 ERR_PAIR_EXPIRED、ERR_PAIR_USED，未到达 RPC 的失败只由客户端归类 |
| node | doctor 未给 endpoint 返回 tcp=skipped，端点越权 ERR_TARGET_DENIED，已获准但不可达用 tcp=unreachable。status 的桌面原因保留在结果中。request_status 不可见的主体键按 unknown 处理 |
| exec、process、pty | 程序或解释器不允许 ERR_COMMAND_DENIED，非本主体句柄 ERR_SCOPE_DENIED，已过期 ERR_UNAVAILABLE，解码失败 ERR_ENCODING |
| sync、log | 根或链接越界 ERR_POLICY_PATH_DENIED，命中保护 ERR_PATH_PROTECTED，重名 ERR_CASE_CONFLICT，摘要错误 ERR_HASH_MISMATCH，回滚失败 ERR_ROLLBACK，日志换文件 ERR_IO |
| gui | 按[会话矩阵](overview.md)判定系统错误。窗口消失 ERR_WINDOW_NOT_FOUND，引用过期 ERR_ELEMENT_STALE，等待超时 ERR_TIMEOUT |
| tunnel | 目标超白名单 ERR_TARGET_DENIED，监听端口在用 ERR_BUSY，附件失效 ERR_STREAM，越权关闭 ERR_SCOPE_DENIED |

字段约束使用 Draft 2020-12。方法点换下划线取 `$defs/<方法>Request` 和 `Response`，按发出的 id 选择对应响应或 failure，不能只验顶层 union。cases 逐项校验 request/response 应通过，invalidRequest/invalidResponse 应拒绝。other 按 key 验 valid/invalid。向量只验证结构，不含真实身份、流或文件。运行时另查时钟、字节上限、错误与 id 对应、状态联合、IP 和授权；应拒绝 hello 身份错配、过期 token、同 id 异参、数据跨连接与撤权后重用句柄。
