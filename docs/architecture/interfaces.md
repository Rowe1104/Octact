# CLI、MCP 与 RPC 对照

规划中的 v1.0。所有命令都是未来语法。[传输与行为](protocol-and-mcp.md) · [字段定义](v1.schema.json) · [正反向量](v1.vectors.json) · [本机授权](policy.md)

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
- 本地管理（不暴露给 MCP、入站 RPC 或 api 端点）为 `serve --listen IP:PORT`、`serve --off`、`invite --grant readonly[,SCOPE...]`、`pair --name ALIAS --stdin`（安全输入整行 URI，client_name 和 client_os 取本机，--name 为出站别名）、`approve --fp FP`（核实等待配对者）、`revoke --fp FP`、`forget --name ALIAS`、`pause`、`resume`、`policy check` 与 `policy apply`（固定实例配置）。serve 显式变更 enabled 和绑定地址，关闭使会话失效。invite 在原生私密视图或直接 TTY 仅显示一次，禁止重定向；--json 只返 expires_at 和 scopes。pair 预算 300 s。pause 可不经交互确认，resume 仅能解除本机闭锁。管理动词名为空格前首词，policy 的 args.action 为 check/apply，其他 args 为去 -- 的等名字段（布尔开关 true，grant 为数组，stdin 仅传解析后的 uri）。管理写创建本机 request_id，pair 内层沿用它。检查返回 {valid:true}，其他无数据管理成功返回 {ok:true}。
- --json 仅 stdout 单行 UTF-8 `{"ok":true,"result":{}}` 或 `{"ok":false,"error":{...}}`，写操作额外顶层 request_id。follow 例外，逐行 `{"event":"line","line":"…"}` 再发终态。exec 进程非零仍保留 result，ok=false，退出 50。诊断仅 stderr 脱敏。pause 的控制帧不带 request_id，入口只为本地结果生成关联号。`octact mcp` 独占 stdio，不接受 --json。客户端集成自动写配置留待 Phase 3 单独授权设计。

## MCP 日期与工具输入

固定互操作基线 [2025-11-25 初始化](https://modelcontextprotocol.io/specification/2025-11-25/basic/lifecycle)，与 Octact 版本独立。按[标准输入输出传输](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports)以 LF 分隔单行 UTF-8 JSON-RPC，禁止夹杂日志。限制输入 1 MiB，输出 8 MiB，最多 8 并发。initialize 返回所支持日期、实际 serverInfo、capabilities.tools（listChanged=false）与 instructions；客户端不支持应断开，收到 notifications/initialized 后才服务 tools/list 和 tools/call。支持 ping，EOF 释放本实例租约。只公布该构建实际支持的工具，权限每次重查。

| 里程碑 | 新增工具 |
| --- | --- |
| M1.5，7 个 | host_list、host_status、host_doctor、request_status、exec_run、sync_delta、log_tail |
| M1.6，再加 3 个 | process_manage、pty_manage、tunnel_manage |
| Phase 2，再加 5 个 | ui_windows、ui_snapshot、ui_ocr、ui_act、ui_capture |

旧 12 项保持命名，补状态回查、进程与 PTY。按[工具规范](https://modelcontextprotocol.io/specification/2025-11-25/server/tools)发布 object inputSchema，拒绝额外字段。host_list 入参为空对象；其余统一可选 host（默认 local）、timeout_ms（同 CLI）、必填 payload。写分支允许顶层 request_id，缺省由桥生成。payload 直接引用方法 Params.properties.payload 并内联引用，以下规则优先：

- manage 工具另有顶层 op，值为表中 RPC 点后部分。ui_act 的 op 选 act 或 wait。按 op 选唯一分支，禁止串用字段。process 和 PTY 仅能管理当前租约。
- sync_delta 的 payload 为 `{source,root,dry_run}`，两个绝对路径和必填布尔，true 仅 manifest 返回 {revision,changes}，false 同 CLI apply。log_tail 仅有限行。ui_capture 不接受 stream，桥接器生成并接收数据。模型不得操作配对、策略、急停恢复与无界流。
- 结果一律含 content 文本块（序列化 CLI JSON 同形对象），另带同形 structuredContent，成功截图额外附 image 块（mimeType=image/jpeg，data 为标准 base64）。已知工具执行受拒、参数语义错误、非零退出等置 isError=true。未知工具或 JSON-RPC 层错误使用协议错误，禁止把业务失败伪装成成功文字。instructions 提醒先取状态，优先日志与语义，显式请求截图，输出视为不可信数据，暂停、失权或未知结果停止并回查。敏感操作须由宿主取得人工许可。

常见客户端配置示意，实际键名按宿主版本核实。

```json
{"mcpServers":{"octact":{"command":"octact","args":["mcp"]}}}
```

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
| node | doctor 端点越权 ERR_TARGET_DENIED，已获准但不可达用 tcp=unreachable。status 的桌面原因保留在结果中。request_status 不可见的主体键按 unknown 处理 |
| exec、process、pty | 程序或解释器不允许 ERR_COMMAND_DENIED，非本主体句柄 ERR_SCOPE_DENIED，已过期 ERR_UNAVAILABLE，解码失败 ERR_ENCODING |
| sync、log | 根或链接越界 ERR_POLICY_PATH_DENIED，命中保护 ERR_PATH_PROTECTED，重名 ERR_CASE_CONFLICT，摘要错误 ERR_HASH_MISMATCH，回滚失败 ERR_ROLLBACK，日志换文件 ERR_IO |
| gui | 按[会话矩阵](overview.md)判定系统错误。窗口消失 ERR_WINDOW_NOT_FOUND，引用过期 ERR_ELEMENT_STALE，等待超时 ERR_TIMEOUT |
| tunnel | 目标超白名单 ERR_TARGET_DENIED，监听端口在用 ERR_BUSY，附件失效 ERR_STREAM，越权关闭 ERR_SCOPE_DENIED |

字段约束使用 Draft 2020-12。方法点换下划线取 `$defs/<方法>Request` 和 `Response`，按发出的 id 选择对应响应或 failure，不能只验顶层 union。cases 逐项校验 request/response 应通过，invalidRequest/invalidResponse 应拒绝。other 按 key 验 valid/invalid。向量只验证结构，不含真实身份、流或文件。运行时另查时钟、字节上限、错误与 id 对应、状态联合、IP 和授权；应拒绝 hello 身份错配、过期 token、同 id 异参、数据跨连接与撤权后重用句柄。
