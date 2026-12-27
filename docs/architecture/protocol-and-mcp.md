# Octact v1.0 传输与执行契约

M1.1 已实现[离线编解码与正式契约测试](../development/build.md)。M1.2 实现隔离的配对、双向 TLS 与 Yamux 会话组件，M1.5 已接入[用户态服务与 MCP](../development/runtime.md)。字段以 [JSON Schema 2020-12](v1.schema.json) 为准，状态机和跨字段约束以本文为准。[接口对照](interfaces.md)列出全部 25 个方法（含配对）、控制通知、权限、错误与工具。[策略](policy.md)同时适用于 local。

## 连接与初信

桌面[临时分享](../easytier.md)在本机签发 v2 邀请封装，验签后复用以下配对流程。v2 的认证记录和只读放行按激活世代保存在内存，不更新下文 v1 的持久簿。重新签发需要独立确认，不继承上轮许可。跨网的 TCP 套接字仅在 EasyTier 虚拟私网中提供，第三方共享节点只用于底层组网及可能的中继。下列直拨约束适用于 Octact 层。

默认关闭服务。启用后仅绑定明确的本地私网或回环 IP（默认 127.0.0.1:7680）。TCP 直拨，不用 DNS、代理、重定向。双方把 IPv4 映射地址还原后，只放行 RFC1918、100.64.0.0/10、fc00::/7、127/8、::1。拒绝未指定、组播、广播、zone、链路本地、公网及无效端口。每个候选检查实际连接两端，任一身份不符立即终止，仅建连不可达可按序换地址。私网不等于授权。

1. 各实例本地生成独立 Ed25519 密钥和自签叶证书。node_id 和 fp 都是 DER SubjectPublicKeyInfo 的 SHA-256，32 字节按无填充 base64url 编码。检查恰好一个叶、自签签名、有效期、Ed25519、非 CA、digitalSignature、用途同时含 clientAuth 和 serverAuth。当前 Windows 用户态实例使用用户 DPAPI。Linux 和 macOS 均要求管理员通过 `OCTACT_KEY_FILE` 指定独立的 32 字节随机二进制密钥文件，使用绝对路径，目录权限 0700、文件权限 0600，存放位置见[运行指南](../development/runtime.md)。通过 macOS Keychain 或 Linux Secret Service 保护节点身份密钥仍属目标设计。不可解锁时拒绝启动身份服务。
2. 被控端 B 本机生成 `octact://pair?v=1&ep=10.20.0.8:7680&fp=<fp>&tok=<tok>&scopes=readonly`。按 RFC3986 百分号解码一次，IPv6 加方括号。仅 ep 可重复（1–4 项），拒绝未知键、片段和大于 2048 字节 URI。tok 为安全随机 32 字节，同 fp 编码，仅存摘要、授予上限和单调时钟 300 s 截止点，重生成、重启、暂停或关闭即失效。通过独立可信渠道交付，A 在本机另行核对 B 完整指纹。不可仅凭可被替换的 URI 建立信任。不得放入命令行、历史、遥测或审计。
3. TLS 仅 1.3，禁早数据与票据恢复。ALPN `octact-pair/1` 仅有本机有效配对窗口时开放。A 在握手回调校验上述叶和固定 fp，B 强制索取并校验客户端叶。双方 TLS CertificateVerify 证明持有对应私钥。自签 pin 模式须使用独立配置、强制 VerifyConnection 做完整替代验证，禁止仅跳过默认证书检查。B 从握手证书取 A 身份，拒绝 payload 自报公钥。无证书、握手失败直接断开，不伪造远端 RPC 错误。
4. 配对连接只允许首控制流单次 pair.complete，禁止 hello、数据流和业务。B 恒定时间比对 tok 摘要，按来源 IP 和 fp 各 5 次/min，实例 30 次/min（含失败，TLS 前先限 IP），超限拒绝。命中后原子独占并烧毁令牌，本机在剩余有效期且 RPC 截止前核对独立取得的 A 完整 fp、名称和能力，明确批准才持久写入 inbound_peers，任何拒绝、审批关闭、超时、断链、暂停、禁用或崩溃均终止待批且不退还。名称和 OS 仅显示。授予不得超过令牌记录与当前策略，URI scopes 仅提示。重复身份不得覆盖旧授权。保留已用和已过期摘要至原截止后 5 分钟，仅在已有配对通道上区分错误，不为查询重开通道。响应 node_id 必须等于 B 的 fp。成功后 A 仅写 outbound_peers（别名、端点、pin），关闭连接。
5. 后续使用 ALPN `octact/1` 双向 TLS。握手完成前 B 必查本地 inbound_peers 活跃 pin，A 必查 outbound_peers pin。两库物理分离，不互推。每请求与数据流再次核对授权世代。拒绝未知身份，禁止回退配对。原密钥续证仍校验叶，换钥须吊销旧项、断开所有相关连接、失效租约和缓存，再本机显式重新配对。A 忘记出站项不替代 B 吊销。仅已持久化的出站 pin 且已放行 outbound_targets 的目标允许普通握手。首次回包丢失或未能落库，严禁使用待确认 pin 探测业务，由 B 本机检查并吊销残留后签发新码，不重放旧码。详见[本机管理](local-admin.md)。

依据 [TLS 1.3 第 4.4.3 节](https://www.rfc-editor.org/rfc/rfc8446.html#section-4.4.3)、[Go tls.Config](https://pkg.go.dev/crypto/tls#Config)。指纹外带和双端确认是本产品初信约束。

## 复用与帧

按 [Yamux 规范](https://github.com/hashicorp/yamux/blob/master/spec.md)与[会话实现](https://github.com/hashicorp/yamux/blob/master/session.go)，流 ID 0 保留给会话，客户端从 1 取奇数，服务端从 2 取偶数。A 为 Yamux client，TLS 后 5 s 内由 A 打开第一条流 **1** 并立刻写首帧，唯一控制流。B 不主动开流。控制流断即销毁会话和所有子流。启用 Yamux 15 s keepalive，45 s 无响应关闭，控制流同时由单一读循环分派响应和通知，长任务不能阻塞读取。连续失败 1/2/4/8/16/30 s 加随机 0–20% 退避，仅恢复连接。版本、认证或策略失败停止重连。

- 控制帧与数据流首帧均为 `length:u32be + body[length]`，长度不含头。控制体 1–1,048,576 字节，数据首帧 ≤ 4096，严格 UTF-8 单 JSON 对象，无 BOM、重复键、孤立代理项、非有限数或深度超过 32。读满再解码，超长先拒绝再分配，截断/错序即关流。普通会话先 A 后 B 各发一次 `$defs.hello`，node_id 匹配证书。仅接受 1.0，方法取双方交集并排除 pair.complete，未知版本断开，客户端报 ERR_VERSION。配对流直接传该 RPC。
- 控制请求为 [JSON-RPC 2.0](https://www.jsonrpc.org/specification) 受限子集。连接内字符串 id 唯一，不复用，单写者可乱序回包，每连接 16 在途。禁止批量，仅 `octact.cancel` 是无响应通知，params.id 指向同连接未完成调用，未知忽略，取消后仍返回原调用终态。timeout_ms 自收齐起计，排队计入，客户端另算端到端剩余预算。保留取消读取能力。在已验证会话内格式错误按标准码返回，无法辨认 id 时用 null。首部损坏直接断开。
- 需数据的请求带一次随机 stream（32 字节 base64url）。A 先写请求再立即开新奇数流写 `$defs.attach`，B 以会话、方向、id、kind 和 stream 精确匹配，允许乱序等待最多 3 s、4 个待配项。未匹配、重复、越权或超时关闭，关联请求报 ERR_STREAM。每连接最多 8 条数据流，B 回一个字节（下列类型均为十六进制）01 接受，00 拒绝，接受前不得发数据。sync 为 A→B，capture/log 为 B→A。隧道例外见下。
- 后续数据帧 `type:u8 | len:u32be | body`，01 数据 1–65536 字节，02 本方向 EOF、03 中止均零长。传输方向各自有序，单向发送方 EOF 后等待控制终态；双向两边 EOF 后关流，TCP 半关映射至对端 CloseWrite。任一中止或短读取消关联工作。校验字节数、SHA-256 与成功终态齐全才接受文件/图片。每流 4 块队列，满则暂停源读取，写阻塞 10 s 取消，连接总数据带宽默认 16 MiB/s，分块轮转，优先调度控制写。Yamux 与 TCP 不保证严格优先级，急停始终走本机独立通道。
- 日志跟随每块为一个完整 JSON `{"line":"…"}`，行长上限 8192 字节，超限报 ERR_LIMIT。先推尾部再跟随，最终结果 lines 为空；普通 tail 没有流。跟随只认打开时的文件身份，截短、轮转、换链或权限变更停止并报错。最长 300 s 或 16 MiB，达到上限明确标 truncated 后结束。正则用 Go RE2 语义，默认字面子串，since 仅匹配行首 UTC 毫秒时间，无法解析的行不匹配。普通 tail 扫末尾最多 4 MiB、输出最多 512 KiB，任一裁剪显式标记。所有 RPC 在 JSON 转义后仍须满足帧上限，允许 truncated 的结果按完整元素或字符进一步裁剪，其他报 ERR_LIMIT；为状态回查信封预留 2048 字节。
- tunnel.open 成功后控制端 Daemon 持有回环 127.0.0.1:local_port 监听（禁止端口复用，绑定失败撤销），每个 TCP 连接由 A 新开流，以原 open id、tunnel_id、kind=tunnel 和全新一次 stream 附着。B 复查会话、所有者、有效租约和精确目的 IP:port 白名单，连接后才接受。禁止 DNS、代理、Octact 本身或元数据服务。只转 TCP，不提供反向转发。其他本机用户也可能访问回环端口，共享主机默认禁止。open 的 id 在整个租期不得复用，关闭时控制端先停监听，即使远端 close 超时也不恢复。每主体 4 隧道，每隧道 4 连接，闲置 60 s、绝对 30 min 到期。close 关闭监听与全部子连接。

## 执行、会话与恢复

所有副作用在发出前由入口持久记下 UUIDv7 request_id。B 在执行前事务写入（主体身份、授权世代、request_id）唯一键和方法、规范化 payload 的 [JCS](https://www.rfc-editor.org/rfc/rfc8785.html) SHA-256，包含流标识，timeout 和 RPC id 不计。并发同键同内容返回 ERR_BUSY 或已记终态，不重新附流；内容不同 ERR_REQUEST_CONFLICT。完成后保留 10 min，运行中不淘汰，满 4096 条拒绝新写。状态文件受保护，重启将未决置 indeterminate。去重窗口外无恰好一次保证。

node.request_status 只查本主体且重新核验原权限。unknown 表示未找到或已过期；running、indeterminate 和终态均带 method。succeeded 携带原方法 result，failed/cancelled 携带 error，其他不带二者。结果敏感部分加密限时保存，不缓存流内容。超时、取消、断连和急停只能阻止尚未提交的动作，无法确认时保留 indeterminate。禁止客户端自动重发副作用或自动换 ID。只读在明确未收到任何输出时允许上层人工再试。pair.complete 走独占令牌流程，状态确认见初信。

- exec.run 必选 argv 或显式 shell+script。默认工作目录为本机指定的隔离工作目录。退出非零仍为有效 RPC 结果。无效编码按[工程规范](../development/guidelines.md)失败。process.list 仅枚举执行身份可见且策略允许的进程，禁止命令行泄密。v1.0 launch 只启动受监管非交互任务，kill 须匹配主体、进程句柄、启动时间和不透明 process_id，禁止按裸 PID 或系统进程终止。交互桌面启动按[路线图](../product/roadmap.md)在 Phase 2/3 通过新协商版本交付，旧端拒绝新字段。
- CLI 多次调用经同一 Daemon，句柄归本地调用 UID/SID、目标、授权世代与控制会话，MCP 再按 stdio 实例隔离。连接池按本地所有者和目标分区，不跨主体复用。会话结束时失效，远端的去重记录仍按证书主体与授权世代保留。每主体最多 4 PTY 和 8 托管进程。PTY 使用 ConPTY/openpty，读写 UTF-8，read 从字节 offset 非消费式读取完整字符，初始 0，成功 next_offset 等于 offset 加 text 的 UTF-8 字节数，写成功 written_bytes 等于完整写入字节数。max_bytes 不足一个字符或游标过期报 ERR_LIMIT，1 MiB 环形缓冲。无数据等至截止，EOF 显式结束。闲置 5 min 或总长 1 h 关闭 PTY，进程最长 1 h。断链、吊销、暂停、所有者退出（CLI 以 Daemon 租约为准）撤销句柄、终止托管进程组、释放端口；无法终止记录残留并报警，绝不自动续接。
- GUI 除按标题等待外先取 windows，再显式请求 snapshot、OCR 或 JPEG。窗口及 ref 绑定会话、窗口世代、主体和 30 s 有效期，重拍或布局变化失效，分别报 ERR_WINDOW_NOT_FOUND、ERR_ELEMENT_STALE。snapshot 默认 120，query 子串过滤，parent 可省。wait 见下节。坐标相对目标客户区逻辑宽高 [0,1]，起点小于终点，右下边界夹至最后像素，按实时 DPI 转换。Primary 等价 macOS Cmd、其余 Ctrl，键名用 KeyboardEvent.key，拒绝冲突修饰键。输入互斥、核验前台与目标，拒绝失焦注入；语义失败不自动改用坐标。动作仅确认系统接受，不附图、不证明业务完成。capture 默认 1280 px、JPEG 78，OCR 按平台已授权后端。无权限必须明确失败。

## 等待语义

gui.wait 在批准的交互会话内先检查当前状态，再订阅变化或按 100 ms 间隔复查，最长至 timeout_ms。query 为非空、区分大小写的 NFC 子串。满足条件只返回 `{"ok":true}`，超时 ERR_TIMEOUT，权限丢失、锁屏、会话切换或枚举失败立即报对应错误，绝不能将失败解释为消失。

- appeared 与 gone 仅接受 condition 和 query，不接受 window。按可见窗口标题匹配。appeared 在至少一个匹配时成功；gone 在匹配数为零时成功，起初就没有也成立。同名窗口剩一个或出现新的同名窗口仍须等待。不得擅自选中某个句柄，操作前重新调用 gui.windows 并明确选定。
- enabled 与 text 另必传有效 window。只检查该窗口内可访问控件的 name，text 要求至少一个匹配，enabled 还要求匹配项中至少一个可用。目标窗口消失、代次变化或句柄到期报 ERR_WINDOW_NOT_FOUND，不能改等同名新窗口。需要 OCR 时显式另调，禁止隐式截图。

## 同步事务

1. manifest 在读根下扫描，返回文件与空目录，保护项跳过并计数。path 为 NFC UTF-8 正斜杠相对路径，按 UTF-8 字节升序，目录先于子项，revision 为排序 items 的 JCS SHA-256。最多 1024 项，正规文件和目录以外拒绝。超出控制帧或清单上限整体失败，不截取部分视为完整。
2. A 比较相同规则的源清单，仅发送新增或不同项及缺失父目录。目标多余项保留，禁止删除、类型互换、链接、设备文件和隐含 stop_process。需要停进程先单独授权执行 process.kill。changes 也按上述顺序。数据是各 file 原始内容按顺序拼接，按 size 切分，目录和零字节文件不占字节，bytes 等于总长且 ≤512 MiB，sha256 覆盖整流。空差量也发 EOF。拒绝重复路径、尾随字节与摘要不符。
3. B 独占重叠目标树，忙或 revision 变化返回 ERR_BUSY。复查读写根和[路径规则](policy.md)，锁定父目录句柄，验证空间、卷、目标可替换性。只在同卷受保护暂存区写入并刷盘，逐文件验哈希，禁止跨卷复制回退。Unix 新文件 0644/0755（受 umask 约束），目录 0755，Windows 继承受限 ACL。已有安全元数据无法保留则拒绝。
4. 提交前重验策略、世代、版本和句柄身份，按序写持久恢复日志，备份旧对象并逐文件原子替换（Unix rename + 目录同步，Windows ReplaceFileW，新增用同卷不覆盖移动），复读校验后记录 matched 路径和新 revision。只保证单文件原子性。占用、取消、异常或掉电按日志逆序还原，只删本事务新建且未被改动的对象，启动先恢复再开放根。失败报 ERR_IO 或 ERR_HASH_MISMATCH，回滚不完整报 ERR_ROLLBACK，隔离该根并保留证据，等待本机处置。
