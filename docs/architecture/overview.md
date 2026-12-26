# 节点架构与本机 IPC

M1.5 用户态 A 链路和运行时已接线。[实例指南](../development/runtime.md)区分当前交付与下文的服务模式、桌面和 B/C 目标。选型见 [ADR-001](adr-001.md)，线协议见[协议](protocol-and-mcp.md)，控制规则见[策略](policy.md)。

```text
CLI / stdio MCP / 原生桌面宿主
  → A 本机 Daemon → Router ┬ 出站池 → 私网 TLS → 对端 Daemon 入站
                           └ local ─┐
远端入站 → 验证 peer 与方向 ────────┴→ 策略 → 审计与幂等 → Provider
Windows 服务 → B 登录会话代理 → C GUI Helper
用户态 Daemon ─────────────────→ C GUI Helper
```

每个安装实例有独立身份、策略、状态库和锁。用户模式按 UID/SID 隔离，服务模式使用专用低权限账号并显式绑定管理组与目标用户。二者不可共享身份目录、转接请求或抢占端口。目的节点只执行本地操作，RPC 无二跳 host。仅本地客户端选择 local 或明确别名。核心依赖抽象接口，平台启动器组装，见[工程分层](../development/guidelines.md)。

## 三条链路

| 链路与端点（实例 id 为本地生成的 128 位十六进制） | 双向认证和授权 | 并发、退出与恢复 |
| --- | --- | --- |
| A 用户客户端 → Daemon。Windows `\\.\pipe\Octact-<instance>-api`，Unix 实例端点目录下 `api.sock`。管理与急停各用同前缀独立 admin、stop 端点 | 用户端点仅该用户，服务端点按本地 ACL。Pipe 禁远端，DACL 限 SID，模拟获取调用方令牌后立即 revert，客户端核验服务 PID、签名和 SID。Linux SO_PEERCRED、Darwin getpeereid 双验 UID。管理只给实例所有人/服务管理员，急停也给指定会话用户。MCP 只连 api | 首次客户端争用每实例受 ACL 保护的互斥体或 flock，胜者启动一次，其他退避等就绪最多 5 s。服务仅由服务管理器启动。Pipe 用首实例保护，Unix 用户模式私有 0700 目录、0600 socket，持锁核实无活主且同属主才清残留。无入站且无任务 5 min 后用户 Daemon 可退出 |
| B Windows Session 0 服务 ↔ 登录会话代理。服务创建 `\\.\pipe\Octact-<instance>-session-<WTSid>` | 只允服务 SID 和指定登录 SID，本地 Pipe。服务核验进程签名路径、PID、TokenSessionId、登录 LUID、SID 与 WTS 活跃连接，代理反查 SCM 服务 PID 和服务身份。登录任务启动代理，完成一次随机挑战回显并绑定当前 Pipe。只承载会话注册、状态、急停和已批准的 GUI 转发，不能修改授权 | 每次登录一个世代，重复注册拒绝。断线、锁屏、注销、快速切换立即冻结输入，撤旧租约与引用，关闭 C。重连重新校验并由本机重新选择，绝不自动迁移 |
| C 用户 Runtime 或 B 代理 ↔ 同会话平台 GUI Helper。Windows 两个专用匿名管道，Unix socketpair | 父进程核实安装路径、签名或包摘要、用户和会话再启动，仅继承指定句柄与一次启动 nonce，子进程校验父身份、首帧回显 nonce，不通过 argv/env 暴露。只接受已裁决的 gui 方法与会话代次，Helper 再查系统授权 | 每会话一例，启动锁串行，输入队列深度 1，忙拒绝。父死子退，崩溃清引用、丢未完图片，失败返回 ERR_UNAVAILABLE，1/2/4 s 退避三次后需人工重启，不重放动作 |

### Unix 与 Windows 访问控制

- 用户模式使用 XDG_RUNTIME_DIR/octact/实例或 macOS 用户临时私有目录，目录 0700、socket 0600，只接受所属 UID。服务模式把状态与密钥存入独立 0700 目录，文件 0600，不授予客户端遍历权。IPC 不放在该私有目录中。
- 服务模式另建 /run/octact/实例（macOS /var/run/octact/实例），由安装器预设属主与 ACL。父路径允许目标账号遍历，不允许写。api、admin、stop 各有独立子目录，服务账号拥有，分别授予调用组、管理组、急停组。子目录 0710、socket 0660，服务以受限 umask 创建并在 listen 前设组和复核权限。拒绝链接、属主不符、意外可写路径和未配置组。使用路径型 UDS，双方验证内核提供的有效身份，客户端校验服务器 UID，服务按端点核对 UID 与安装时批准的成员名单。组权限只控制可达性，不单独作为授权依据。系统不能表示该隔离时拒绝安装共享实例。
- Windows 对三个 Pipe 分别设置 DACL，按需授予具体读写权限，不向客户端授予创建管道实例权。跨平台不得信任 role、PID 或消息自报用户来授予管理权。同 UID/SID 的普通进程可能直连或篡改本账号程序，不能靠 CLI/MCP 名称或 nonce 隔离。启用不受信自动化前必须采用独立低权账号和受保护服务实例。该账号只获 api 权限，禁止读取管理凭据、写管理程序或策略。敏感管理需独立管理员身份验证或受保护的原生用户在场确认，普通终端 yes/no 不能证明独立身份。不具备条件时拒绝管理操作，急停例外。

依据 [Linux unix(7)](https://man7.org/linux/man-pages/man7/unix.7.html)、[Darwin getpeereid](https://developer.apple.com/library/archive/documentation/System/Conceptual/ManPages_iPhoneOS/man3/getpeereid.3.html)、[Named Pipe 权限](https://learn.microsoft.com/en-us/windows/win32/ipc/named-pipe-security-and-access-rights)。模式位和分组是本项目约束。

## 本地帧与所有权

A/B/C 均为顺序字节流，头为大端 `len:u32 | kind:u8 | channel:u32`，len 仅指后续体长。kind 1 为严格 UTF-8 JSON（1 至 1 MiB），2 为二进制（1 至 64 KiB），3 为结束（零长）。channel 0 只承载握手、心跳、会话状态和停止，发起方其余从 1 递增，一调用一号，耗尽重连。首帧 3 s 内 `{op:"hello",v:1,instance,role,generation,nonce}`，generation 为会话世代或 A 的 0，nonce 为 32 随机字节 base64url（A 客户端自生，B 由服务先发挑战，C 用启动值）。对侧回同字段、role 改为自身，身份核验通过才接业务。每 5 s 互发 `{op:"ping"}`，15 s 无帧断开。A 的 generation=0，B/C 使用注册时由父进程分配的递增正整数。role 为 cli、mcp、desktop、daemon、agent 或 gui，须与端点及外部验证身份一致。未知版本、字段、越长、重号或错序均关链。

普通调用体为 `{op:"call",target,rpc}`，rpc 使用 v1 请求，仅 A 接受别名，B/C 固定 local 并带 generation。A 的 api 另支持 `{op:"hosts",id}`（仅出站缓存，同 id 返回 items）并由 Daemon 维护客户端对应的授权世代与流所有权。A 管理使用[本机管理](local-admin.md) 管理动词与等名参数组成 `{op:"admin",verb,args,request_id}`，stop 仅 `{op:"pause"}`（置位天然幂等且不依赖日志写入）。invite 仅在通过身份验证的 admin 通道发送一次 reveal，接收 shown 后销毁明文，不进 JSON-RPC result。pair 输入同样仅经该专线。响应同 channel 用 JSON-RPC 结果或错误，管理 id 为 request_id，pause 用固定 id pause。取消发同号 `{op:"cancel"}`，等待终态或断链。B/C 事件走 0 上 `{op:"state",generation,state}`，state 取 ready、locked、gone、paused。每连接最多 16 个调用，预留急停通道独立读循环。

截图、同步与流式日志不塞 JSON。沿原 channel 先发 `{op:"blob",bytes,sha256}`，按序发送二进制和结束，再给最终响应；日志跟随和隧道用 `{op:"stream"}` 开始、同号双向传块、各自结束，限额同网络。每跳 4 块有界队列，10 s 不前进取消。截图上限 4 MiB，逐跳验长度与摘要，收齐且最终成功才显示。断开传播取消、清暂存和租约，副作用状态不明须查询。B/C 之外保留直达 A stop 的独立本机急停事件，不能排在截图之后。

## Phase 1 安全提示

从 M1.3 起，桌面启用入站之前必须登记同会话独立原生常驻条和直达 stop 的按钮，覆盖三个 OS。无需加载 WebView 或 GUI 操作引擎。常驻条通过认证的只读 api 订阅 `{op:"watch",id}`，同 channel 依次发 `{op:"notice",generation,state,source,method}`，state 取 idle、controlled、paused，source 为脱敏别名，method 为空或当前动作名，多源汇总显示并可展开。watch 和 visible 只允许被实例管理者登记的原生组件专属连接，校验安装身份、会话世代、启动时私有句柄与存活状态，拒绝普通业务连接代答。每次进入受控态先显示来源、动作、珊瑚点与急停，收到同号 `{op:"visible",generation}` 再派发。显示失败、无法确认、提示进程退出、会话丢失或心跳超时均闭锁，独立 stop 可用性须在开放前自检。托盘不能可靠常驻的桌面必须使用可验证的原生提示条，无法保证时不接受入站。只有经本机管理员明确登记且确认无图形会话的服务器可用纯 CLI 急停；桌面提示失败不得改判为 headless。图形用户登录时先暂停再建立提示。

## 会话判定与真机矩阵

每次列举、捕获与输入前及真正派发前复验。显式选择本机绑定的用户与登录会话，多活无选择、用户不匹配、RDP 已断开 → ERR_SESSION_UNAVAILABLE。选定活跃 RDP 可在该会话授权，断开重连必须重选。锁屏、切至安全桌面 → ERR_DESKTOP_LOCKED。无输出或确认无显示 → ERR_HEADLESS_DISPLAY。全黑空帧无法判因 → ERR_CAPTURE_INVALID，不以黑图充成功。无桌面时非 GUI 可用，status 如实报告。逐项在以下系统做允许、拒绝、运行中撤销和恢复测试，核对没有跨会话动作。

- Windows 在用户会话启用 PerMonitorV2。Session 0 只协调，禁止服务替用户输入。比对完整性级别、UIAccess 与目标桌面，确定高完整性隔离返回 ERR_UIPI_BLOCKED，SendInput 数量不符且原因不明返回 ERR_INPUT_FAILED。覆盖双屏 150%、普通与管理员窗口、UAC、两用户、RDP 断开。依据 [Interactive Services](https://learn.microsoft.com/en-us/windows/win32/services/interactive-services) 与 [SendInput 限制](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-sendinput)。
- macOS 分别以 AXIsProcessTrusted 和 [录屏预检](https://developer.apple.com/documentation/coregraphics/cgpreflightscreencaptureaccess%28%29) 检查相关能力。缺 TCC 返回 ERR_OS_PERMISSION_REQUIRED，仅本机引导设置。实测签名更新、Retina、拒绝与撤权。
- Linux 核对活跃会话、总线与显示，缺后端报 ERR_UNAVAILABLE。X11 需显式允许，Wayland 分别申请 ScreenCast 和 RemoteDesktop，取消、过期或撤销报 ERR_OS_PERMISSION_REQUIRED。按 [ScreenCast](https://flatpak.github.io/xdg-desktop-portal/docs/doc-org.freedesktop.portal.ScreenCast.html) 与 [RemoteDesktop](https://flatpak.github.io/xdg-desktop-portal/docs/doc-org.freedesktop.portal.RemoteDesktop.html) 区分恢复令牌，只有后端支持且用户同意才安全保存、使用后替换。不保证免弹窗，不切 X11 绕过。测试有无 Portal、分数缩放、重启与纯终端。
