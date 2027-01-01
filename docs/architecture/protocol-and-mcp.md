# v2 本机 API 与 MCP

下述完整目录适用于 Windows 和 Linux。Apple Silicon 源码实验版默认使用[只读 stdio 子集](#darwin-arm64-只读-stdio)，可单独启用[主控文件传输](#darwin-arm64-主控文件传输)或[主控命令调用](#darwin-arm64-主控命令调用)。

## 本机通道

本机接口使用 `POST http://127.0.0.1:<port>/v2/<action>`。地址、PID 和本次启动的令牌保存在用户目录的 `runtime.json`。发送 `Content-Type: application/json` 与 `Authorization: Bearer <运行令牌>`，Host 必须匹配，Origin 缺省或同源。禁止把运行令牌加入 URL、客户端共享配置或日志。此端口与节点对外 TLS 端口分开。

普通操作接受 JSON 对象，空参数用 `{}`。CLI 等价入口是 `octact v2 <action> [json|-]`，`-` 从标准输入读 JSON。例子使用 POSIX shell。Windows 将 `octact` 命令换成 `.\octact-cli.exe`，stdio 的 command 填该程序的绝对路径。

```sh
octact v2 hosts_list '{"ping":true}'
octact v2 host_status '{"host":"build-linux"}'
octact v2 log_tail '{"host":"build-linux","path":"/srv/app/run.log","lines":20}'
```

桌面实例二次启动通过私有端点 `POST /v2/window_show` 唤醒已有窗口。此端点在本机认证之外要求唯一的 `X-Octact-Source: ui` 和空对象参数，无头服务返回 `ERR_HEADLESS_DISPLAY`。CLI、MCP 和远端操作目录均不暴露此端点。设置的 `close_behavior` 可取 `tray`（默认）或 `exit`，运行态 `tray_supported` 只读。

工作台在启动和有效语言改变时，经已校验 nonce 和递增序号的窗口消息 `W` 发送 `locale:zh-CN` 或 `locale:en-US`。它只改变当前窗口的托盘和原生提示，不新增 HTTP 路径、CLI 或 MCP 操作。同步前，Windows 读取用户界面主语言（`0x04` 为中文），Linux 依次取 `LC_ALL`、`LC_MESSAGES`、`LANG`、`LANGUAGE` 中首个非空值（`zh` 开头为中文）。其他语言或未识别时使用英文。

`POST /v2/integration_status` 仍接受 `{}`，也可传 `{"locale":"zh-CN"}` 或 `{"locale":"en-US"}` 获取相应语言的 `ai_install_prompt`。其他值和多余字段返回 `ERR_INVALID_PARAMS`。未指定时按上述系统规则返回，与 `octact setup --prompt` 一致。请求只读，不会修改窗口语言、客户端配置或安装范围。JSON、TOML 片段和命令参数与语言无关。

## 32 个基础操作

表内名称直接拼到 `/v2/`。**工具列同时是全部 24 个扁平 MCP 工具**。管理列只供本机 CLI 或桌面调用。`host` 可选本机 `local`、已保存的别名或节点 ID。写操作前明确指定目标。

| 用途 | 工具 | 本机管理 | 关键参数与结果 |
| --- | --- | --- | --- |
| 主机 | `hosts_list`、`host_status` | `hosts_add`、`hosts_delete` | `ping` 探测状态。添加传 `code` 和可选 `alias`，删除指定 `host` |
| 身份 | — | `connection_code`、`reset_token` | 生成本机连接码或轮换访问密钥，结果勿转发给 AI |
| 设置与生命周期 | — | `settings`、`settings_update`、`integration_status`、`shutdown` | 查询或更新节点设置、查看客户端接入、退出节点 |
| 命令 | `exec` | — | 传 `command` 或 `argv`，可选 `cwd`、`env`、`timeout_sec`，检查退出码 |
| 文件 | `fs_list`、`fs_read`、`fs_write`、`fs_transfer` | — | `path`、行区间或字节范围、`content`。传输使用 `from_host/from_path` 和 `to_host/to_path`，成功结果的 `from_connection` 和 `to_connection` 表示各端路径（local、lan、quic 或 easytier） |
| 日志 | `log_tail` | — | `path`、`lines`、`pattern`、`regex` |
| 进程 | `process_list`、`process_start`、`process_kill` | — | 查询 `filter`、`include_system`，启动用命令或参数数组，结束前核对 `pid_or_id` |
| 交互终端 | `pty_open`、`pty_io`、`pty_close` | — | 记录 `pty_id`，用 `input`、行列尺寸、`wait_ms` 交互并显式关闭。已有认证状态探测可在 `X-Octact-PTY-Status` 中附带至多 64 个由逗号分隔的 `pty_数字` 标识。响应按顺序返回存活位串，1 表示运行，0 表示已退出或不存在。只复核已打开的远端终端，不消费输出。输出流关闭不等于进程退出。可见工作台刷新设置时，仅在有待复核终端且缺少近期探测时补查，每 10 秒至多启动一个主机探测，不并发补查。断连、旧端不支持或响应不完整时状态未知，禁止自动交接，待下次成功探测、明确关闭或移除主机后重新判断 |
| TCP 转发 | `tunnel_open`、`tunnel_list`、`tunnel_close` | — | 目标 `remote_addr`，本机回环 `local_port`，结束传 `tunnel_id` |
| 图形会话 | `gui_windows`、`gui_snapshot`、`gui_capture`、`gui_ocr`、`gui_act`、`gui_wait` | — | 先枚举 `window`，读取控件或图像，再按 `action` 操作并复查 |
| 审计 | `audit_query` | `audit_export` | 按主机、方向、动作和时间过滤，导出 `format` 取 `jsonl` 或 `csv` |

托管进程、终端和隧道分别返回 `process_id`、`pty_id` 和 `tunnel_id`。这些字符串只在创建资源的节点实例内有效，请原样传回。MCP 会话重新连接后，旧标识返回 `ERR_NOT_FOUND`，不要猜测新标识、改用可能复用的系统 PID 或重放操作。先重新核对目标和状态。

集成版另外提供 `/v2/setup_apply`（`agent`、`install_mcp`、`install_skills`）与 `/v2/setup_remove`（`agent`），以及 MCP 传输入口 `/v2/mcp`。合计 36 个通用路径。实际构建可用 `octact version` 查看登记项，MCP 参数以 `tools/list` 的 inputSchema 为准。

桌面另有两个本机鉴权入口，均要求显式的 UI 来源，不向 CLI、MCP 或远端提供。用户点击显示或复制时，`/v2/mesh_credentials` 以空对象取回网络名和同网密钥。常规 settings 仅提供密钥是否存在、默认中继、活动连接数和重启标记等非秘密信息。`/v2/hosts_update` 要求已有 node_id，并仅接受 alias 或同指纹的新 code 二者之一。两项操作都只审计动作与结果，不记录参数或响应。成功的 UI 本地 settings、integration_status、audit_query 读取不产生审计事件。桌面查询和导出均可传布尔值 only_failures、hide_probes，默认关闭。

## 原生 TCP 与 QUIC 实验的只读邀请

仅限 Windows 和 Linux 的 [octact_native 实验构建](../development/build.md#windows-与-linux-的原生-tcp-与-quic-实验构建)。默认构建、通配监听和 Darwin 受限入口均不提供邀请。自动验证仅覆盖本机回环及合成接口。[双机复验步骤](../development/build.md#双机最小复验)供后续隔离验收。

| 入口 | 受理的卡片 | 适用范围 |
| --- | --- | --- |
| 普通实验节点显式配置回环监听 | `octact://invite?v=1&` | 仅本机回环，卡片记录签发端 `tcp`。旧码路径仍按原权限独立工作 |
| 前台 `serve --invite-tcp <本机入口> <对端入口> <对端指纹>` | `octact://invite?v=2&` | 单个对端。卡片记录签发端 `tcp` 和接收端 `peer_tcp`。每次启动都须指定相互对应的参数，忽略已有监听偏好，不写回配置 |
| 前台 `serve --invite-quic <本机 UDP 入口> <对端 UDP 入口> <对端指纹>` | `octact://invite?v=3&` | 单个对端。卡片只记录签发端 `udp` 和接收端 `peer_udp`。双方分别指定固定的 UDP 地址和端口，不从 TCP 推断 |

双端入口各为一个规范的数字 IPv4 或方括号 IPv6 地址和非零端口。两端同族，回环只配回环，非回环地址必须不同。拒绝域名、通配、IPv4 映射地址、区域标识、链路本地、组播、共享地址、文档与基准网段等。非回环本机地址须唯一属于活动接口，检查已知前缀的 IPv4 网络地址、定向广播及对端是否也属于本机。显式选择已有私网或 ULA 路径时先确认操作范围。不会凭前缀认定同网，也不判断公网或私网路线是否可达。

TCP 专用进程只向所选目的 IP 和端口拨号，绑定本机 IP 和临时源端口，遵循系统路由。接收前检查连接实际到达的本机入口和对端源 IP。双方先在 TLS 1.3 握手核对固定指纹。接收端还在请求的唯一 `X-Octact-Peer-TCP` 头中声明自己的监听入口，签发端按启动参数与授权再次核对。该头不能覆盖套接字来源。

QUIC 专用进程不开 TCP 对端监听。一个精确绑定的 UDP 套接字仅由一个 `quic.Transport` 读取，监听和拨号共用同一端口。每个收发数据报都按实际本机入口、对端 IP 和端口过滤，连接建立后再次核对。拒绝 `X-Octact-Peer-TCP`、来源变化、端口映射和迁移。不提供可绕过过滤的批量收发和辅助数据接口。

非回环 UDP 在 Windows 上按接口和地址变更通知重新核对完整地址表，每包另行检查所选接口、源地址状态和前缀。注册失败即拒绝启动，接口索引或前缀变化时拒绝沿用原套接字。Linux 逐包复核接口表。签发、拨号、建连与返回状态前仍独立复核接口，返回状态前最后一次检查授权。回环不枚举外部网卡。

双方使用 QUIC v1 和专用 ALPN `octact/invite-quic-1`，要求地址验证 Retry、TLS 1.3 双向固定指纹，禁用会话恢复和 0-RTT。每次操作新建连接，只有服务端能在验完客户证书后打开一个双向流。客户端读到确认字节 `0x01` 才在该流内发送一条 HTTP/1 请求，不叠加 TLS。握手空闲上限 2 秒，连接空闲上限 5 秒，服务端接收连接后最多保留 12 秒。协议重传不触发业务重放。

两种专用进程入站最多 5 条连接，出站最多 3 个请求。无 DNS、代理、候选探测、端口顺延、UDP 升级或失败回退。即使持有旧节点密钥也无法从此监听器访问旧 RPC。专用进程的本机操作限 CLI 邀请、无目标的本机状态、审计查询与导出、重置密钥和停服。

以 A 读取 B 的状态为例。双方先通过可信渠道核对证书 SHA-256 指纹。签发端 B 必须事先指定 A 的指纹。入口为 `octact v2 <action> -`，JSON 只从标准输入读取。沿用本机运行令牌，客户端还发送唯一的 `X-Octact-Source: cli` 和 `X-Octact-Invite-API: 1`。后者用于识别支持该输入约定的客户端。六个操作均不开放给 MCP、桌面、独立 stdio 或远端 RPC。

| 执行端和操作 | 标准输入 | 结果与边界 |
| --- | --- | --- |
| B · `invite_issue` | `peer` 为 A 的完整指纹 | 输出仅含 `card` 的 JSON。签发成功立即废止 A → B 方向的旧邀请和旧授权，其他端点与反向不变 |
| A · `invite_redeem` | B 的签发输出 | 串行兑换一次。仅返回 `peer` 和本次授权的公开 `id` |
| A · `invite_recover` | 同一签发输出 | 回查已提交的授权，要求原证书、原邀请且在有效期内。不能消费待兑邀请，不续期 |
| A · `invite_status` | `peer` 为 B 的完整指纹 | 新建受认证连接，返回完整机器状态。无命令、文件、终端、隧道或升级权限 |
| B · `invite_revoke` | `peer` 为 A 的完整指纹 | 撤销 A → B 的当前邀请、回执与授权 |
| A · `invite_forget` | `peer` 为 B 的完整指纹 | 删除本机出站记录。撤销仍须在 B 执行 |

输入为恰含一项的 JSON 对象，例如 `{"peer":"<已核对的完整指纹>"}`。用可信私密管道把签发输出交给接收端，需回查时在受控内存中短暂保留。禁止把卡片放入命令参数、环境变量、日志或聊天。三种卡片的固定方向均为 `peer-to-issuer-status`。包含双端指纹、精确数字 TCP 或 UDP 端点、128 位随机 ID、Unix 秒过期时间和 256 位随机秘密。有效期最多五分钟，两端时钟须一致。拒绝非规范编码、重复或未知字段、超长、过期、自配及旧 `connect` 码。

节点间仅使用 `POST /v2/invite/redeem`、`POST /v2/invite/receipt` 和 `GET /v2/invite/status`。每次单独建立 TLS 1.3 连接，发送秘密前校验签发端指纹。签发端核对客户证书、指纹、授权 ID 和凭据，拒绝会话恢复。前两项用 `Octact-Invite-1`，后一项用独立随机凭据和 `Octact-Grant-1`。响应使用固定 v1 紧凑 JSON，拒绝不完整状态与错误身份。兑换与回查各最多 12 秒，状态最多 5 秒，服从更短截止。不跟随重定向，不回退到旧令牌、旧主机记录、其他地址或传输。

身份或授权冲突返回 `ERR_AUTH`。未找到本机出站记录返回 `ERR_NOT_FOUND`。同一客户端处理兑换、回查或删除出站记录时，并发修改返回 `ERR_BUSY`。输入上限为 2048 字节，拒绝无效 UTF-8 和替换字符。

写入或回执结果不明返回 `ERR_OUTCOME_UNKNOWN`，不要自动重放。兑换回执丢失时，A 只能用原卡执行 `invite_recover`，再用 `invite_status` 核对。回查不能重新兑换。卡片过期、签发输出丢失或仍无法确认时，由 B 撤销并确认后再重新签发。撤销或删除结果不明时，保留两端实例，重启后用同一身份和端口核对授权。无法连接不能证明已经撤销。专用进程重置密钥写入失败时也返回 `ERR_OUTCOME_UNKNOWN` 并停用当前邀请句柄。停服后用原参数重启，核对旧授权是否仍有效，再决定是否重新撤销。

回环单入口、双端 TCP 与双端 QUIC 分别使用私有 `pairings-v1.json`、`pairings-v2.json` 和 `pairings-v3.json`。即使地址和端口相同，三表互不导入、互不回退，各表每方向最多 256 个对端。专用进程仅启用启动时指定的指纹和端点组合。监听节点在实例锁内持有唯一写句柄，停服即停用。写入时先同步临时文件，再原子替换。若替换后目录同步失败，持锁回读可见快照，仍报告结果不明。回读失败或内容不符会停用旧句柄，须重启节点核实，防止后续写入恢复旧授权。

卡片原文不落盘，授权令牌依赖实例目录权限保护。授权在卡片过期后仍有效，直至重签、撤销或签发端重置节点访问密钥。回环单入口的签发端口或双端模式任一 IP、监听端口改变均须重新签发。重选原参数仍可使用未撤销的原授权。撤销只作用于本表指定方向。重置使所有旧入站授权和待兑邀请失效，保留出站记录。旧节点级访问权限另行管理。独立 stdio 仍只用原主机快照，不打开邀请表、不监听、不承接邀请。回退前先撤销实验授权，再停服替换程序，不恢复过期配置或旧授权表。

## 主机连接观测

`hosts_list {"ping":true}` 在每个成功的远端条目顶层返回以下字段，嵌套的 `status` 只含机器信息。`host_status {"host":"别名或节点 ID"}` 只探测点名的主机，成功时在原有机器信息顶层返回同样的字段。

| 字段 | 含义 |
| --- | --- |
| `connection` | 保留现有路径值。远端的 `lan` 表示直接拨号候选，`quic` 表示已验证的直连会话，`easytier` 表示虚拟网络路径。列表的本机行仍用 `local`。 |
| `latency_ms` | 从开始探测到读完并校验状态的总耗时，含期间的回退，取整数毫秒，0 有效。 |
| `network_scope` | `lan` 表示实际源地址属于物理接口，内核路由直达同一链路前缀内的对端。`wan` 表示该接口经网关到达前缀外的公网地址。其他情况用 `unknown`。 |
| `transport_protocol` | 本次成功请求使用的 Octact 传输协议，取 `tcp`、`quic` 或 `unknown`。EasyTier 上的虚拟 TCP 只说明应用连接，底层 P2P 或中继情况独立，网络范围为 `unknown`。 |

调用方从本次通过认证并校验节点身份的连接取样，不接受对端声明的路径和耗时。每次探测重新观测，后台升格要等新请求实际使用 QUIC 后才体现。路由检查只读本机，不发外部查询，刷新不等待。回环、虚拟接口、VPN、路由与源地址不符、证据迟到或过期时网络范围未知。切网或会话失效可能使两项均为 `unknown`。

新字段可缺省。旧版、本机、未探测和失败结果不保证有观测值。缺失时按未知处理，不沿用上次观测，不用路径名推断网络范围。失败继续使用原错误码。

## 按需打开 Windows 应用

1. 用同一 host 的 host_status 和 gui_windows 核对桌面、记录原窗口。仅在用户要求打开时调用 `process_start {"host":"win","argv":["mspaint.exe"],"visible":true}`。visible 是可选布尔值，默认 false。true 只允许直接 argv，Windows 请求 SW_SHOWNOACTIVATE，控制台仍隐藏。托管作业的生命周期不变，根进程退出会终止作业内子进程。exec 和 pty_open 不支持此参数。
2. 仅在用户明确要求打开后前台交互，且确认现场空闲时，改用 `process_start {"host":"win","argv":["mspaint.exe"],"visible":true,"foreground":true}`。两种启动方式只选一种。foreground 默认为 false，开启时必须显式传 host、visible=true 和直接 argv。目标端以 SW_SHOWNORMAL 请求应用正常显示并激活，不另行切换前台。控制端已解析的目标在节点间请求中记为 local，避免转发别名。目标端在启动和恢复挂起进程前检查交互桌面、前台和用户输入。最近 5 秒内有输入或检测到按住鼠标按钮或修饰键时返回 ERR_BUSY。此保护无法预知用户下一步，不能代替现场授权。
3. `launch_status=process_created` 只确认创建了托管进程。`process_id`、`pid` 和 `started_at` 属于启动进程。可见启动另有 `guidance`，`visible_requested=true`、`foreground_requested=true` 只确认相应请求。应用可能忽略显示要求、转交启动或复用窗口。可用 `gui_wait {"host":"win","pid":810,"window_title":"画图"}` 检查启动 PID，随后用 `gui_windows` 跨 PID 核对新增窗口、已有窗口标题变化和实际归属。核实地址和标题，目标已达就停止，无法确认归属时报告阻塞。见 [Edge 分步示例](../cli/SKILL.md#跨进程浏览器示例)。
4. 用户明确授权前台交互且现场空闲时，若唯一核实的窗口仍在后台或最小化，即使 foreground_requested=true，也可执行一次 `gui_act {"host":"win","window":"42","pid":810,"action":"activate"}`。已有窗口也须明确授权。激活只接受精确 ID 和 PID，不接收标题、ref 或输入。Windows 仅还原最小化窗口。首次及末次 SetForegroundWindow 即使返回零也要回查实际前台与焦点。零返回不提供权限结论。普通和贴靠窗口不改尺寸。
5. verified=true、focus_within=true 和返回的 window 只确认回读时前台及焦点归属。重新枚举并检查几何、DPI、遮挡，使用 `gui_wait {"host":"win","window":"42","pid":810,"text":"画布"}` 和新快照确认控件与焦点，重算坐标。ERR_BUSY、ERR_FOREGROUND_DENIED、ERR_FOREGROUND_CHANGED、ERR_WINDOW_NOT_FOCUSED、ERR_WINDOW_DISABLED（可能有模态框）、超时或任何不确定情况立即停止。ERR_WINDOW_NOT_FOCUSED 在 request 或 final_request 阶段表示未观察到前台切换，在 verify 阶段表示已观察到目标前台但焦点或客户区未通过复核。错误首项仍为原码，可选 activation_stage 在 MCP 第二条文本中指明 target、restore、request、window_pattern、final_request 或 verify。重申发出后遇到取消、过期、提供者失败、焦点不稳或现场变化，返回 ERR_OUTCOME_UNKNOWN，已发出的请求可能已改变前台或焦点。断开或取消后可能收不到响应，先只读核对当前状态。失败不重开、不重复激活、不输入，不向弹窗转投原动作。
6. 升级两端。旧节点拒绝未知参数（ERR_INVALID_PARAMS），不要删参数重发。无显示、会话不可用、锁屏、权限不足和不支持分别可见 ERR_HEADLESS_DISPLAY、ERR_SESSION_UNAVAILABLE、ERR_DESKTOP_LOCKED、ERR_OS_PERMISSION_REQUIRED 和 ERR_UNAVAILABLE。应用启动与激活是两次独立操作，等待或激活失败不会撤销启动。

### Windows 激活的时间和副作用

- 普通路径共用 1.5 秒预算，每段观察约 250 ms，每隔约 50 ms 复核。仅对最初已最大化且未最小化的窗口，在首次请求未切换、原前台身份、布局和空闲条件保持稳定时才进入 UIA 重申阶段。
- 重申阶段使用一次性 UIA 客户端，开启并回读 AutoSetFocus，核对 WindowPattern 和现场后只重申当前最大化状态一次。读树和其他语义动作使用关闭自动聚焦的独立客户端。同步调用期间继续只读检查。出现用户活动、第三方前台、弹窗、权限或会话变化时不再投递。只有提供者成功返回、仍未切换且检查持续通过，才允许末次标准请求。
- 进入重申阶段后，从恢复开始共用 3.5 秒预算，服从调用者更短截止。重申前剩余不足 2.6 秒时不调用 setter，返回 ERR_TIMEOUT。新版节点可通过可选的 X-Octact-Activation-Budget 请求头转交已知剩余时长，旧端忽略。传输有延迟，同步 COM 调用也可能在截止后才返回。取消不能撤销已发出的请求。

### 激活后的只读条件

仅 Windows 的 `gui_act activate` 在同步 UIA 重申已发出且正常返回、仅观测到一次新的最近输入时戳、目标已稳定进入全局前台且焦点归属正确、空闲未满 5 秒、其他保护均通过时，可在 `ERR_OUTCOME_UNKNOWN` 的 `window_pattern` 阶段附带一次性 `foreground_check`。原错误码、阶段和审计不变。它不标识输入来源。无引用时不得推测条件成立。取消、过期、失联、身份不明、检测到新的操作或其他保护失败时，不走此路径。

沿用同一来源和主机，调用一次 `gui_wait`，提供精确十进制 `window`、`pid` 和返回的 32 位十六进制 `foreground_check`。仅可另带 timeout_ms，不能混用文本或标题条件。引用由目标节点临时保存，15 秒后失效，新的图形动作也会作废旧引用。身份验证和只读复核不授予权限。Linux 返回 ERR_UNAVAILABLE，旧版可能拒绝参数，不自动降级重试。

复核不会申请前台、重发激活或输入。已在前台的同一窗口若尚未达到 5 秒空闲，则在本次调用内约每 50 ms 复核。若首次读取已经空闲，仍需取得连续稳定样本。窗口或焦点偏离、输入时戳再变、弹窗、菜单、捕获、会话、权限、几何、DPI 等异常均停止。成功返回最新 window、focus_within=true、idle_ms、foreground_ready=true 及 activation_outcome=unknown。就绪仅描述这次观察，不能替代原激活回执或下一次业务操作的授权和安全检查。

## GUI 参数和结果

### 读取失败原因

本机 API 和节点 RPC 保留 `error_code`。目标端可附带 `gui_reason`、`guidance`，输入失败还可带 `input_status`。CLI v2 保留非零退出码及 stderr 首行原码，说明在第二行。MCP tools/call 保留 isError 和首项原码，说明在第二项文本。接收端只按已知分类生成提示。旧端可能只有错误码，不能据此推断当时的焦点或是否已发送。审计只记错误码，不含控件、引用或输入正文。

| 返回值 | 含义及下一步 |
| --- | --- |
| `ERR_TIMEOUT` + `wait_pid_timeout` | 目标端实际等待期间没有匹配指定 PID 和条件，已有实例可能复用其他 PID。先跨 PID 比较窗口，勿盲目重启。 |
| `wait_timeout` | 未指定 PID 的条件等待超时。传输超时、窗口歧义、激活后的 foreground_check 复核不据此归因。 |
| `focus_ambiguous`、`focus_missing`、`focus_changed` | Windows type_text 省略 ref 时需两次观察到同一唯一聚焦目标。多个元素（含容器）报告聚焦、无聚焦或目标变化均停止，不选第一个，不自动切换输入方式。 |
| `ref_stale`、`not_writable`、`window_disabled` | 指定引用失效或不唯一、控件不可写、窗口最小化或禁用。先复查窗口和控件。 |
| `input_check_failed`、`input_rejected` | 未通过读取或输入前检查，或系统未接受按键。按首项错误码核查焦点、权限和状态。 |
| `not_sent` / `unknown` | 前者确认本次未发送按键。后者包括部分投递和回执不明，先核对结果，禁止自动重放。 |

重新 `gui_snapshot` 后，键入建议指定实际可编辑控件的最新 ref 并核实前台与焦点。覆盖字段可用 `set_value` 并回读。带 ref 仍会在发键前复核原控件、实时焦点和可写性。仅在明确授权且目标唯一时继续。

### 工具参数

仅配置 MCP 即可从 tools/list 发现图形操作。目标节点在本机执行，远端无需安装 Skill。详见[平台约束](gui-helper.md)和[调用示例](../../skills/octact-computer-use/SKILL.md)。没有新增节点管理权限。升级两端后再使用新参数。

- gui_windows 报告 backend、display_capture、displays 和 windows。window 使用 ID 或唯一标题子串，读取时缺省取前台窗口。gui_snapshot 返回 window 和 elements，引用绑定目标，内容可能随 UI 更新失效。query 按名称、角色、值或 automation_id 忽略大小写查子串并保留祖先，max_elements 限制为 1 到 10000。total 为过滤后的截断前计数，truncated 表示是否截断。
- 在相同来源、窗口、进程、会话和筛选条件下传上次 snapshot_id 到 since 可请求增量。节点内存只保留最近 16 份、最长 120 秒的引用和摘要。未经身份验证的来源不给游标。delta 为真时先移除 removed 和 elements 中涉及的旧引用，再按 positions 的零基下标依次插入完整 elements。delta 为假时整体替换，fallback 为真表示请求的基线不可用。
- gui_wait 在目标端只读等待。传 window 和 text 或 enabled（二选一，按名称或值忽略大小写匹配子串），或只用 window_title 等唯一弹窗。可限定 pid。timeout_ms 为 1 到 30000，默认 5000。成功返回 window，控件匹配另含 elements。未满足返回 ERR_TIMEOUT。系统调用自身可能延迟返回。
- gui_ocr 要求精确窗口 ID 和 PID，在目标端离线读字和定位。见 [gui_ocr](#gui_ocr)。
- gui_capture 接受 window 或 display，不能混用。MCP 返回图片和文本元数据，v2 以 data_base64 承载图片。保留 width、height、mime 和目标物理边界。format 默认 png，也支持 jpeg，只有后者可传 quality（1 到 100，默认 85）。max_edge 为 1 到 16384，只缩小不放大。scale_x 和 scale_y 表示对应轴图像像素与原始物理像素的比值，scale 是长边比值。窗口截图包括非客户区，操作坐标相对于 client_physical。
- gui_act 必须明确 window，建议同时传 pid。语义 click、invoke、toggle、select、expand、collapse、scroll_into_view、focus、set_value 使用 ref。set_value 和 type_text 使用 text，后者依赖已聚焦的可编辑字段，可用 ref 约束。文本最多 16384 个 UTF-8 字节。press_key 和 hotkey 使用 keys，修饰键在前，支持单字符串组合如 ["ctrl+e"]。
- 点位 click、double_click、right_click、middle_click 和 scroll 传 x、y，范围 0 到 1。scroll 加非零 delta。drag 传 path，按 x、y 交错给出 2 到 128 个点。点位和拖拽支持 modifiers 数组。Windows 对长路径插值，超过 512 个采样点拒绝。参数冲突返回 ERR_INVALID_PARAMS。
- Windows 坐标点击、双击、右键、中键、滚轮和拖拽先核验裁剪区、命中窗口与路径，再单独投递移动。确认实际物理落点并重新检查目标、前台和按键后才发送按钮、滚轮或修饰键。按下前因裁剪或未到位停止时分别返回 ERR_POINTER_CLIPPED 或 ERR_POINTER_MISMATCH。按下后异常会尝试释放本次按键并报告 ERR_OUTCOME_UNKNOWN。pointer_path_observed 为真只表示各采样点与按键状态通过回读，不证明画布改变，仍须另行回读像素或应用状态。禁止重放不明结果。
- gui_act 失败时 MCP 第一条文本仍为原错误码。若节点有可用的指针观测，第二条文本附固定分类和建议。stationary_timeout 表示 80 毫秒观测内采样停在起点，off_target 为偏位，late_sample 为确认读数已过期，position_changed 为复查时位置改变，unrepresentable 为绝对坐标无法精确表示该像素，button_changed 和 button_timeout 为按键状态不符或超时。移动可能在返回之后才生效。ERR_OUTCOME_UNKNOWN 不能排除动作已部分执行。先停止输入并核对目标，不自动重放。旧节点没有分类时按原错误处理。
- 在实际处理输入的隔离目标节点启动前设置 OCTACT_TRACE_POINTER=1，可在标准错误中读取本次拖拽的阶段、虚拟桌面几何是否变化、裁剪分类、已确认点数、按键投递、释放与错误类别。observation 区分停留原地超时、偏离目标、按钮状态异常、取消和读取失败。gap 仅为与目标最大轴向误差档，button 表示按钮状态与预期是否一致，wait_ms 是本次观测时长。不记录窗口标识、路径内容、实际光标坐标或其他应用内容。默认关闭。
- gui_act 的 ok 只代表投递。method 记录执行方式，delivery 表示前台、后台或未知。verification 取 verified、unchanged、mismatch、unverified，布尔 verified 只在确认指定属性时为真。没有通用的业务成功断言。审计只记录操作与错误，不记录文本、控件或截图。

### gui_ocr

`gui_ocr {"host":"lab","window":"42","pid":810,"region":[20,40,400,120],"language":"zh-CN","max_edge":320,"timeout_ms":10000}`。先用同一 host 的 gui_windows 核对身份，再用 gui_snapshot 查找自绘文字。快照缺字且已获像素读取授权时才调用。无显示或授权失败时停止。沿用 v2 本机认证及节点 RPC，旧工具目录无此项，旧目标可能返回 ERR_UNKNOWN_METHOD，不转投其他引擎。

- host 默认 local。window 必须精确匹配 ID，pid 必填。拒绝标题替代、整屏、文件、命令和任意引擎路径。language 默认 zh-CN（简中夹拉丁文字），可选 en-US。[安装要求](gui-helper.md#gui_ocr)。
- region 为与未缩放 gui_capture 窗口帧左上角相对的物理像素 [左,上,宽,高]，含非客户区，左上非负，宽高为正，右下边界不包含。省略即整窗。先裁剪，再按 max_edge（可选 1 到 4096）只缩小不放大。整窗最多 24 × 2²⁰ 像素，识别图最多 8 × 2²⁰ 像素、长边 4096，另受引擎上限约束。基础最多 4096 词，增强最多 512 个候选段，最多 64 KiB UTF-8 正文，超限 ERR_LIMIT，不截断冒充完整结果。
- 成功返回 engine、language（目标引擎所用语言）、window（省略标题）、region（x,y,width,height）、识别图 width、height、scale_x、scale_y、text、requested_language 和 granularity。基础模式 granularity=word，返回 words，旧端可能无粒度字段。text 按引擎顺序，以换行分行，连续汉字之间不加空格。分词不保证复原原始排版。空字符串及空数组表示未识别到文字。每词有从 1 开始的 line、text、相对识别图左上角的半开像素框 box（x,y,width,height）。仅引擎提供有效分数时带 confidence（0 到 100，非概率）。
- mode 仅对本次调用有效。先 gui_snapshot。基础能力未知或缺失时直接用 auto 或 enhanced，不要求补装 Tesseract 或语言包。已知可用时清晰短标签或状态选 `gui_ocr {"host":"lab","window":"42","pid":810,"mode":"basic","region":[20,40,400,120]}`。复杂软件调试、密集小字、日志表格、自绘、混排或弱对比直接选 `gui_ocr {"host":"lab","window":"42","pid":810,"mode":"enhanced","region":[20,40,400,120]}`。基础漏字或不可靠可在相同授权范围用增强复核。
- 省略即 auto。响应含 requested_mode、实际 mode、selection_reason。显式选择为 explicit，缺失或失败均返回原错误。auto 在 Windows 优先使用基础引擎（basic_available），仅在识别前发现缺少引擎或所需语言时选择内置增强（basic_unavailable）。Linux 桌面内置增强时直接使用它（bundled_default），避免依赖发行版语言数据。独立无增强包时只走基础能力。不会根据窗口面积推断复杂度，也不因结果为空、超时或识别失败重跑。旧端可能不支持 mode，拒绝时查版本，勿擅自换模式。
- 增强识别返回 engine=PP-OCRv6_small，granularity=segment，仅返回 segments 数组。language=multilingual，requested_language 仍回显请求值或默认值，不保证只识别该语种。每项的 line 是输出段从 1 开始的顺序号，不推断多个段是否属于同一印刷行。text、box 和可选 point 均只描述完整段。不得按字符数推算局部位置。空 segments 是未识别到文字，不能解释为界面为空。调用方不能指定模型文件或路径。增强失败保留错误，不切换到基础。
- confidence_kind=ctc_mean_0_100 表示 CTC 贪心去重并移除 blank 后的符号分数均值乘 100，低于 50 的段不输出。基础 Tesseract 用 tesseract_tsv_0_100，基础 Windows 无分数，分数不跨引擎比较。确认设备号、金额、I/1、O/0、下划线与小数点须查独立证据。即使只返回一个候选，也可能漏掉同名按钮。
- 设 R 为 window.physical，C 为 window.client_physical。scale_x = width / region.width。框中心换算为 `x = (R.x + region.x + (box.x + box.width/2)/scale_x - C.x)/C.width`，y 用独立的 scale_y 同理。保留负屏幕原点，不重复乘 DPI 或补半像素。仅整个词框或段框在有效客户区内才给 point（gui_act 的归一化 x,y）。例如找到唯一 Order 后，复读同区并核对窗口、前台、焦点、遮挡和几何。只有单独获准且确认命中控件才可操作，之后用新快照或同区识别复核。不自动执行文字或用框代替控件引用。
- timeout_ms 为 1 到 30000，默认 10000，覆盖目标端捕获与识别。ERR_TIMEOUT 或 ERR_CANCELLED 后同步系统调用可能晚返回，未释放时同节点其他 OCR 返回 ERR_BUSY。Windows 基础引擎取消只发一次请求，须确认 WinRT 已完成、已取消或失败才释放名额。取消失败、状态不可读或长时间运行时，单个工作线程退避到每秒检查一次，不另开任务。无法确认终态时该节点持续忙，退出节点才停止等待并拒绝新请求。无显示 ERR_HEADLESS_DISPLAY，锁屏或拒绝保留平台错误。窗口身份不符 ERR_WINDOW_NOT_FOUND，帧或几何失效 ERR_CAPTURE_INVALID，选区越界 ERR_INVALID_PARAMS，MCP 参数形状错误为 -32602。缺引擎或 Helper 返回 ERR_UNAVAILABLE，缺语言数据 ERR_OCR_LANGUAGE_MISSING。增强引擎在 OCR1 就绪后推理失败或管道中断返回 ERR_IO，丢弃该会话，不重试当前帧。解析和编码失败分别可返回 ERR_PARSE、ERR_ENCODING。

## 节点间传输协商

默认节点的认证状态响应通过 `X-Octact-Features` 声明 `direct-1 blocks-1`，另用可选响应头 `X-Octact-Sync: 1` 协商增量传输，旧客户端忽略新头。以下路径仅在节点间使用，不增加本机管理 API 或 MCP 工具。所有请求保留 Bearer 校验。客户端在发送访问密钥前验证节点指纹。独立 stdio 的文件任务最多使用 14 个并发槽位，另留 2 个槽位给控制调用。

- 接收端在 TLS 1.3 指纹、Bearer 和状态主体的 NodeID 校验通过后读取能力。除旧头精确值外，也识别配套的 `X-Octact-Transport: tcp-1` 与 `X-Octact-Transfer-Caps: blocks-1`。这组头仅表示支持分块，不触发 UDP 升级。缺失或不识别的能力按旧流式传输处理。点名时指纹、密钥或响应身份不符，立即返回 `ERR_AUTH`，不切换路径。
- [原生实验构建](../development/build.md#windows-与-linux-的原生-tcp-与-quic-实验构建)的普通 TCP 节点只声明上述 TCP 和分块组合，仍按原规则协商增量传输。实验端不声明 `direct-1`，不接受 `/v2/direct`。未识别新头的旧客户端可继续使用流式传输。
- 可选的 `OCTACT_TRACE_STATUS=1` 诊断用 `path_verified`、`path_auth`、`path_failed` 记录每次状态尝试结果，路径编号 0、1、2 分别为 TCP 池、EasyTier 池和 QUIC 池。`path_elapsed_us` 为该次尝试耗时。路径编号不代表物理网络范围，诊断不记录目标地址或凭据。
- EasyTier 上的已认证状态与 RPC 可通过可选 `X-Octact-Link` 头交换最多三个同网段私网候选，旧端忽略该头。候选只用于当次有界检查，反向使用连接必须另验本机已保存的指纹和密钥。
- `POST /v2/direct` 交换本次候选。短期 HMAC 校验绑定双方节点 ID，成功后原套接字承载双向证书校验的 QUIC 流。旧端无法协商时继续走原传输。
- `POST /v2/stream/fs-blocks/open` 创建单个文件的传输会话。后续同前缀的 `GET/PUT part` 传递编号块，`GET status` 查询确认位图和提交结果，`POST commit` 仅执行一次，`DELETE abort` 清理未发布文件。请求以随机传输 ID 和来源关联，确认记录仅在进程内短期有效。具体大小、压缩和超时见[多机连接](../easytier.md)。
- 增量模式只对持有访问密钥、且已用 TLS 证书证明来源指纹的请求宣告。TCP 的 TLS 1.3 握手允许旧客户端不出示证书。QUIC 复用已核验的对端身份。每次请求仍核对授权及会话归属。
- `POST /v2/stream/fs-blocks/sync` 交换文件或目录清单。上传时提交清单，接收方返回去重后已有块位图。下载时从对端取清单，本机比对。单块 64 KiB，尾块可更短。按首次出现的 SHA-256 排序编号，清单携带文件长度、权限、整文件和各块摘要。只请求缺失编号，复用 part、status、commit 和 abort。新旧端无法协商时，保留 blocks-1 与 tar。鉴权错误、清单拒绝、缓存配额不足均不会触发绕过保护的重发。提交回执不明只查询同一会话，无法核实返回 `ERR_OUTCOME_UNKNOWN`。
- 双端支持的单跳推拉使用 `transfer_protocol=sync-1`。成功结果中 `bytes` 是所有源文件逻辑字节数，`transferred_bytes` 是本轮需要的唯一原始块字节数，`reused_bytes` 是两者差额，含目标复用、同批重复与断点。其子集 `resumed_bytes` 为重新验证通过的持久块原始长度。`payload_bytes` 统计客户端尝试发送或实际读取的编码数据体（含重复尝试，不含清单和协议头），并非链路计费字节。零数据时路径取清单请求。其他路径标记 `legacy`，不提供复用量。参数不变。
- 本机 stdio 对在途的 `fs_transfer` 用临时请求标识转达 `notifications/cancelled`，只在本机已认证接口匹配当前请求。连接意外断开与进程退出不发送主动丢弃指令。无状态 HTTP 的单条通知没有跨请求取消能力。
- 新节点在 RPC 响应头 `X-Octact-Execution-Us` 中返回本次本地动作执行的微秒数。估计控制链路时扣除有效的执行耗时，缺失或越界时沿用实测总耗时。请求超时和审计仍以实际耗时为准。
- 同步普通文件时，即使摘要相同，执行位不同也按既有权限规则重新暂存并发布，可复用本地内容。执行位能否生效取决于目标文件系统。
- 传输期间的认证请求、会话状态和块摘要不提供本机管理权限。审计按整笔文件操作记录，不输出凭据、会话 ID 或正文。

## 文件传输完成条件

接收端先在各目标文件同目录暂存。分块协议要求全部块确认、原始文件长度和 SHA-256 一致，且预检时目标未变。使用 tar 时核对文件长度、归档完成标记、两个零块和传输结束后，逐文件原子替换。发送端在标记的 PAX 字段 OCTACT.sha256 中携带按顺序拼接的文件内容摘要。接收端校验该字段，兼容没有该字段的旧版标记。目录合并不是文件系统级的整体原子事务。覆盖多文件目录时需要同卷硬链接支持以便回滚，符号链接目标不予覆盖。请预留暂存空间，升级实际接收方才能获得保护。若提交后回执丢失，应先回读目的文件和摘要。

## MCP 传输与发现

- **stdio** 由客户端以绝对路径启动 `octact mcp`。标准输入输出承载逐行 JSON-RPC 2.0，诊断与协议输出分离。节点运行时复用本机 API。无节点时可在 stdio 会话中直接使用本机主机记录快照，不启动对外监听。优先使用 `octact setup` 配置。
- **本机认证 Streamable HTTP** 使用同一回环地址和运行令牌，向 `/v2/mcp` POST 单条 JSON-RPC 消息。按请求返回 JSON，通知返回 202。当前为无状态模式，不提供长驻 GET 事件流。重启后重新发现端口与令牌。
- 先 `initialize`、`notifications/initialized`，再 `tools/list` 和 `tools/call`。传 HTTP 协议版本头时要与协商的 MCP 版本一致。例子为初始化后的只读调用。

```json
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"hosts_list","arguments":{"ping":true}}}
```

只配置 Octact MCP 即可使用桌面工具。initialize 和 tools/list 提供操作指导，不要求本地安装 Skills。静态资源 `octact://computer-use` 提供 GUI 参数说明和只读示例。`prompts/get` 选择 `computer_use` 时提供字符串 `host`、`window` 和 `goal`。读取指南或生成提示词均不访问桌面。当前目录共 3 个静态资源、1 个资源模板和 4 个提示词。本机 integration_status 将模板计入 4 条资源记录。

用 `resources/list`、`resources/templates/list` 发现资源，`resources/read` 读取 `octact://hosts`、`octact://host/{alias}/info`（别名按 URL 路径段编码）和 `octact://audit/recent`（最近 50 条）。

用 `prompts/list` 和 `prompts/get` 获取操作提示。`multi_host_health_check` 用于巡检，`remote_debug_service` 需要 `host`、`service_or_log`，`cross_host_deploy` 需要 `from_host`、`to_host`、`artifact_path`、`target_path`。获取提示不会直接执行命令。

## Darwin arm64 只读 stdio

按[构建指南](../development/build.md#darwin-arm64-实验-cli)配对。客户端用可执行文件绝对路径启动 `octact mcp`，自定义实例可用 `mcp --instance-dir <规范绝对路径>`。每行一条 UTF-8 JSON-RPC 2.0，以 LF 结束。先发送 `initialize` 和 `notifications/initialized`。此入口不开放 HTTP MCP、客户端管理 API 或远端管理权限。

| 发现接口 | 可用条目与行为 |
| --- | --- |
| `tools/list` | `hosts_list` 默认不探测，`ping:true` 探测所有已保存主机。`host_status` 接受别名、节点 ID 或默认值 `local` |
| `resources/list` | `octact://hosts` 只列出记录与本机状态。未探测的远端不能判断为离线 |
| `resources/templates/list` | `octact://host/{alias}/info` 按单个 URL 路径段编码别名 |
| `prompts/list` | `multi_host_health_check` 无参数，只生成巡检提示 |

仅对授权目标发起查询。并发请求使用不同 ID，按 ID 匹配响应并核对 `node_id`。单个目标失效时，工具返回 `isError:true`，批量探测在对应条目报告 `error_code`。未知主机为 `ERR_UNKNOWN_HOST`，认证失败为 `ERR_AUTH`，不可达为 `ERR_NODE_UNREACHABLE`。无效工具、参数或提示返回 -32602，资源不可用返回 -32002。用 `notifications/cancelled` 和原 `requestId` 取消在途请求。

- 启动时探测到本机节点后，每次调用重新读取私有运行文件，经认证回环 API 查询。节点停服时调用失败，重启后下一次调用可重新发现端口和令牌。认证失败不会切换到独立会话。
- 独立会话只用启动时的身份与主机快照，不开监听。只使用保存的 `listen_addr` 中的本机 IPv4 作为源地址，新实例为 `127.0.0.1`。无有效本地接口、通配地址或公网地址均以 `ERR_INVALID_CONFIG` 退出。每次拨号复核回环隔离或同网段私网单播约束，忽略组网开关，不发现公网、升级 QUIC 或回退到其他链路。
- `serve --listen` 的临时覆盖不会留给独立会话。访问已授权的物理局域网时，先让节点以明确的本地私网 IPv4 启动，再启动 stdio。主机增删或更新配对后重启独立会话。仅删除本机记录无法撤销已加载的快照，立即撤权须在目标机重置访问密钥。

## Darwin arm64 主控文件传输

先按 [CLI 示例](../cli/SKILL.md#主控单文件传输)在前台节点指定专用目录和授权项。授权仅在该进程中有效，按已配对节点的完整指纹、方向、本机文件名、远端路径精确匹配。别名按当前主机记录解析。私有运行文件只增加 `lan_files:true` 能力标记，不保存目录和授权清单。远端入站仍只接受状态查询。

- 普通 `mcp` 和 setup 生成的配置保持只读。`mcp [--instance-dir <绝对路径>] --files` 绑定已启用传输的运行实例，经本机认证 API 调用。停服后没有快照回退，节点重启后须重启此会话。只增加 `fs_transfer`，资源和提示不变。CLI 用 `v2 fs_transfer -` 从标准输入读取同一参数对象。
- 必填 `from_host`、`from_path`、`to_host`、`to_path` 四个非空字符串。仅一端为 `local`。本机路径为单个文件名，远端为上传目录或下载文件的规范绝对路径。禁止目录传输、转发、覆盖选项和 `host` 简写。未授权返回 `ERR_UNAVAILABLE`，未配对返回 `ERR_UNKNOWN_HOST`，参数错误返回 `ERR_INVALID_PARAMS` 或 MCP -32602。
- 使用原有 TLS 1.3 固定指纹、Bearer 校验和 LAN 拨号。仅调用 `/v2/stream/fs` 的 PUT 或 GET。每个文件上限 8 GiB，成功返回 `transfer_protocol:"legacy"`、`files:1`、`bytes`、`is_dir:false`、`sha256` 和两端路径与连接类型。上传返回发送内容的 SHA-256，远端 v2 处理器校验完成标记并回报文件数和字节数。下载要求单个普通文件、匹配的 SHA-256 标记、完整归档尾和 HTTP 正常结束。仅使用获准的本机文件名和 0600 权限。
- 超限为 `ERR_LIMIT`。本机权限、目标已存在或校验失败为 `ERR_IO`，远端路径不存在为 `ERR_NOT_FOUND`。传输开始前取消为 `ERR_CANCELLED`，30 秒无进展会超时。若上传归档已完整交给传输层、未取得有效回执，断连、超时或取消后本机审计保留 `ERR_OUTCOME_UNKNOWN`。CLI 在本机请求发出后丢失响应也按结果未知处理。
- MCP 用 `notifications/cancelled` 取消在途请求，已取消的请求不另发结果帧。取消不能撤销已发布的文件。结果不明时先核对本机审计、目标目录和文件摘要，切勿直接重发，同一次授权再次上传会生成另一个文件名。不支持续传或跨网回退。

## Darwin arm64 主控命令调用

按 [CLI 示例](../cli/SKILL.md#主控命令调用)为每个已配对目标指定 `serve --allow-exec <完整节点 ID>`。前台进程按指纹和配对记录绑定授权。删除后重新配对须重新启动授权。私有运行文件只增加 `lan_exec:true`，不保存授权清单。入站仍只允许状态查询。命令模式不提供文件工具、进程管理、PTY 或 HTTP MCP。

- `mcp [--instance-dir <绝对路径>] --exec` 绑定该运行实例，停服后不能回退到独立快照或跟随重启。仅增加 `exec`，资源和提示不变。普通 `mcp`、setup 和版本目录保持默认范围。CLI 仅支持 `v2 exec -`，禁止内联参数。
- 必填 `host`，使用远端别名或完整指纹，优先用指纹。省略、本机、空值或参数错误返回 `ERR_INVALID_PARAMS` 或 MCP -32602。未配对返回 `ERR_UNKNOWN_HOST`，未授权返回 `ERR_UNAVAILABLE`。仅复用 LAN 同网段拨号、TLS 1.3 固定指纹、Bearer 认证和 `POST /v2/rpc/exec`。认证失败为 `ERR_AUTH`，离线为 `ERR_NODE_UNREACHABLE`。
- `argv`（首项非空的字符串数组）和 `command`（目标端 shell 字符串）二选一。可选 `cwd`、`timeout_sec`（1 至 3600，默认 60）、`env`（MCP 用 `["KEY=value"]`，v2 用 `{"KEY":"value"}`）。命令、环境和输出可能含秘密，不要在参数中传递凭据或转发敏感输出。审计仅记录操作元数据和错误码。
- 回执含 `exit_code`、`stdout`、`stderr`、`duration_ms`、`timed_out`、`truncated`。标准输出与错误各限 512 KiB，主控在 UTF-8 边界截断并标记。收到回执仍须检查退出码与超时。主控额外预留 5 秒接收清理后的回执。
- 发送前取消或超时分别为 `ERR_CANCELLED`、`ERR_TIMEOUT`。取得连接后丢失有效回执时按 `ERR_OUTCOME_UNKNOWN` 处理，包括断连和在途取消。本机 CLI 丢失本机响应也保守报告结果未知。MCP 用原 ID 发送 `notifications/cancelled`，取消后不再发结果帧。取消不能保证撤销命令。先核实双方审计和实际结果，禁止自动重放。

## 连接 AI 的本机状态

`integration_status.clients` 中，`detected` 反映本机配置痕迹，`mcp_installed` 反映当前实例命令和参数，`skills_installed` 要求内置内容完整匹配。三者都不表示在线。MCP 已移除但仍有可安全清理的内置文件时，可选字段 `can_remove_skills` 为 true。移除前仍会复核同名冲突和共享目录使用情况。配置异常可查看 `error` 和可选的 `error_line`（从 1 开始），解析失败不返回文件正文。无效配置、同名条目冲突分别返回 `ERR_INVALID_CONFIG` 和 `ERR_MCP_CONFLICT`。

桌面按客户端 ID 串行提交，写入前再次核对检测状态。补装和更新只请求 `install_skills`，重新配置请求两项。结果按 `results` 逐个判断，再回读状态。传输或响应异常不重放。解析冲突阻止覆盖和误删。客户端安装结果中的失败也记入审计，只记录错误码。

## 内置 Skills 与安装

| Skill | 使用场景 |
| --- | --- |
| `octact-setup` | 检查客户端、安装配置与验证接入 |
| `octact-multi-host-dev` | 在多台开发机之间分配任务和核对环境 |
| `octact-remote-ops` | 执行命令，检查日志、进程、终端及转发 |
| `octact-file-transfer` | 核实源和目的路径、传输与复核 |
| `octact-computer-use` | 按主机定位窗口、操作控件与画布、等待并复核结果 |

`octact setup --list` 查看检测结果与目标路径，`octact setup --agent codex` 安装，`octact setup --skills-dir <目录>` 单独导出。升级按精确摘要识别已分发的版本。同名旧版未经改动时先备份再替换。技能更名时先写新文件，再清理未改动的旧文件和空目录。自改文件保留，目标冲突需手工核对。客户端 ID、撤回和手动配置见 [CLI 指南](../cli/SKILL.md)。

## 错误处理

检查 HTTP 状态、操作返回的 `error_code`、JSON-RPC 错误和工具结果的 `isError`。`ERR_INVALID_PARAMS` 先核对参数，`ERR_AUTH` 核对身份，`ERR_HEADLESS_DISPLAY` 检查会话，`ERR_NODE_UNREACHABLE` 检查节点与网络。`ERR_OUTCOME_UNKNOWN` 表示已取得连接但未能确认执行结果，不要直接重发。`ERR_TIMEOUT` 或连接中断时，写文件、启动进程和输入动作可能已经生效，先查询目标状态。
