# Octact 系统架构设计总览

> 文档状态：v0.1 架构基线（对应规划阶段）

## 1. 总体架构：单软件对等节点（Symmetric Node）

Octact 在 Windows、macOS、Linux 上均交付同一套软件，内部抽象为 **统一节点运行时（Unified Node Runtime）**，按角色与策略开关决定是否对外提供服务：

```text
          任意控制端 (Win / macOS / Linux)                        任意被控端 (Win / macOS / Linux)
┌─────────────────────────────────────────────────┐      ┌─────────────────────────────────────────────────┐
│ 入口层：CLI (`octact ...`) │ MCP (`octact mcp`) │      │ 桌面托盘 / 桌面控制台 / Headless CLI 管理        │
└────────────────────────┬────────────────────────┘      └────────────────────────┬────────────────────────┘
                         │ 本地 IPC (Named Pipe / UDS)                            │ 本地 IPC
┌────────────────────────▼────────────────────────┐      ┌────────────────────────▼────────────────────────┐
│ Unified Node Runtime（100% 跨平台共享核心）      │      │ Unified Node Runtime（100% 跨平台共享核心）      │
│  ├─ Command Router  (--target local / <peer>)   │      │  ├─ Inbound Server   (TLS 1.3 + Yamux, 默认关) │
│  ├─ Outbound Pool   (多主机长连接池 + NoProxy)  │◄════►│  ├─ Policy Engine    (能力位/目录护栏/黑名单)   │
│  ├─ Identity Store  (Ed25519 + 系统凭据库)      │ 私网 │  ├─ Idempotency Cache(request_id 10分钟去重)    │
│  └─ Protocol Norm   (路径/UTF-8/坐标/快捷键)    │ 直连 │  └─ Audit Writer     (本地落盘结构化审计)       │
└────────────────────────┬────────────────────────┘      └────────────────────────┬────────────────────────┘
                         │ (支持 --target local)                                  │ 统一 Provider 接口
                         ▼                                                        ▼
               Local Capability Providers                               Platform Adapter Layer
         (Exec/PTY · Delta Sync · GUI · Tunnel)            ├─ platform/windows (Service+Helper/UIA/WGC/OCR)
                                                           ├─ platform/darwin  (.app/AXUI/SCKit/Vision)
                                                           └─ platform/linux   (systemd/AT-SPI/X11/Wayland)
```

### 架构核心收益
1. **本地与远端 100% 复用执行器**：`--target local` 与 `--target <peer>` 调用完全相同的 `Local Providers`，仅差中间是否经加密 RPC 路由。
2. **本地连接池低延迟**：本机 Runtime 作为按需懒启动的轻守护进程，维护所有出站长连接与心跳；每次 CLI / MCP 调用仅走本机 IPC，毫秒级复用通道，免去重复 TLS 握手。
3. **默认零攻击面**：新装机器默认 `server.enabled = false`，不绑定网络端口；只有显式启用接入模式才开启 `Inbound Server`。

---

## 2. 技术栈选型决策记录（ADR-001）

### 推荐方案：**Go 统一核心 + 平台原生极薄 GUI Adapter**

| 层级 | 选型 | 理由 |
| :--- | :--- | :--- |
| **跨平台核心 (`core/`)** | **Go 1.23+** | 标准库 TLS 1.3 / 并发 / 交叉编译极稳；`hashicorp/yamux`、MCP SDK、系统服务与 CLI 生态成熟；编译速度快、团队上手成本低 |
| **Windows GUI Adapter (`platform/windows/`)** | **C++17 / WinRT**（或 C# Native AOT）轻量 Helper | 原生零障碍调用 `IUIAutomation`、`Windows.Graphics.Capture`、`Windows.Media.Ocr`、`PerMonitorV2` 与 `TokenElevation` 检测 |
| **macOS GUI Adapter (`platform/darwin/`)** | **Swift** 轻量 Helper（内置于 `Octact.app`） | Swift 调 `ScreenCaptureKit`、`AXUIElement`、`Vision (VNRecognizeTextRequest)` 与 TCC 权限 API 最稳定且紧跟 Apple 官方文档 |
| **Linux GUI Adapter (`platform/linux/`)** | **Go / 轻量原生 Helper**（D-Bus + X11/Wayland Portal） | 运行时动态探测 `DISPLAY` / `WAYLAND_DISPLAY`；核心二进制零图形库强链接，Headless 服务器原生零依赖运行 |
| **桌面控制台 UI** | 轻量原生托盘 + 嵌入式 WebView2/WKWebView/WebKitGTK（或按需本地打开 UI） | 保持安装包小巧（< 30 MB），三端视觉与交互 100% 遵循品牌规范且无需捆绑重型 Electron 运行时 |

> **备选评估（ADR-001-Alt）**：若团队核心成员精通 Rust，可采用 **Rust 全栈单二进制**（`tokio` + `rustls` + `yamux` + `windows-rs` + `objc2` + `zbus`），可将三端进一步收敛为单一可执行文件；但 macOS `ScreenCaptureKit` / `Vision` 与 Linux PipeWire 绑定维护成本高于 Swift/Go 混合方案。最终选型在 Phase 1 开工前由项目维护者一次性拍板锁定。

---

## 3. 跨平台抽象与差异消解设计

### 3.1 路径、文件系统与编码规范化
- **相对路径统一 POSIX `/`**：协议层所有同步与文件操作相对路径统一使用 UTF-8 正斜杠；服务端在映射为本机路径前强制校验：
  - 禁止 `..` 穿越与符号链接逃逸白名单根目录（`filepath.EvalSymlinks` 真实路径前缀复核）；
  - 目标为 Windows 时拒绝保留设备名（`CON`、`PRN`、`AUX`、`NUL`、`COM1..9`、`LPT1..9`）及非法字符 `:*?"<>|`；
  - 同步到大小写不敏感文件系统（Windows / 默认 APFS）遇到仅大小写不同的路径冲突时直接返回 `ERR_CASE_CONFLICT`。
- **Unix 权限位透传**：`sync` 清单记录最小权限位（是否可执行）；写入 Linux/macOS 时应用 `0755`/`0644`，写入 Windows 时忽略。
- **全链路严格 UTF-8**：Windows `exec` 输出自动检测 UTF-8 / UTF-16LE / OEM 代码页并转合法 UTF-8；Win32 系统错误统一经 `FormatMessageW` 动态缓冲转换，严禁乱码与 `U+FFFD`。

### 3.2 命令执行与目标自描述
- `node.status` 显式上报 `os`、`arch`、`default_shell`、`path_sep`、`case_sensitive_fs`、`display_server`、`gui_ready`、`gui_unavailable_reason`，供控制端与 AI 准确构造跨平台操作。
- `exec.run` 优先 `argv` 模式（直接 `CreateProcess` / `execve`，零 Shell 转义差异），仅在需要管道或复合脚本时显式指定 `shell`。

### 3.3 通用 GUI 分层抽象（L1 语义 → L2 Web → L3 视觉/OCR）
- **统一控件角色（Canonical Role）**：将 Windows `UIA_ControlType`、macOS `AXRole`、Linux `ATSPI_ROLE` 映射到精简枚举：`window | dialog | button | input | checkbox | radio | select | tab | list | list_item | menu | menu_item | text | image | canvas | unknown`。
- **统一归一化坐标**：所有窗口截图附带 `{ logical_width, logical_height, scale_factor }`，交互坐标支持 `[0.0, 1.0]` 窗口归一化坐标，屏蔽 Windows Per-Monitor DPI、macOS Retina 2x 与 Linux 分数缩放差异。
- **统一语义修饰键**：引入 `Primary`（macOS 自动转 `Cmd`，Windows/Linux 自动转 `Ctrl`），并保留显式 `Ctrl / Alt / Shift / Meta`。
- **三层自动路由**：
  1. **L1（首选）**：UIA / AXUI / AT-SPI2 读取裁剪树并执行不抢焦点的语义动作；
  2. **L2（可选插件）**：探测 Electron / Chrome / Edge CDP 端口执行 DOM 操作；
  3. **L3（兜底）**：WGC / ScreenCaptureKit / X11-Wayland 捕获缩放 JPEG + 系统原生 OCR（`Windows.Media.Ocr` / Apple `Vision`）定位文字 + 互斥锁保护下的窗口坐标输入注入。

---

## 4. 三端进程模型与平台避坑方案

### 4.1 Windows：双进程模型（突破 Session 0 与 UIPI）
- **开发机 / 便携模式**：单进程在当前交互桌面会话（Session 1+）运行托盘与 Runtime。
- **长期无人值守模式（`octact service install`）**：
  - `OctactService`（Session 0，SYSTEM 权限）：开机自启、断网重连、承载网络监听、`exec`、`sync`、`tunnel`；
  - `OctactSessionHelper`（用户登录桌面后由服务/计划任务在 Session 1+ 自动拉起）：通过受 DACL 保护的 Named Pipe 注册到服务，专司 UIA、WGC 截图、OCR、输入注入与托盘急停。
- **避坑**：启动即设置 `DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2`；检测目标进程 `TokenElevation` 防 UIPI 静默失败；用 `OpenInputDesktop` + `WTSQuerySessionInformation` 精准检测锁屏与无显示器态。

### 4.2 macOS：签名 `.app` Bundle + `launchd`
- 必须打包为签名公证的 **`Octact.app`**（CLI 通过软链 `/usr/local/bin/octact -> Octact.app/Contents/MacOS/octact` 共用），确保 macOS TCC 的 **Accessibility（辅助功能）** 与 **Screen Recording（屏幕录制）** 权限稳定绑定在 App 签名身份上。
- `LaunchAgent` 随登录图形会话启动；启动和每次 `gui.*` 调用前校验 `AXIsProcessTrusted()` 与 `CGPreflightScreenCaptureAccess()`，缺权时返回 `ERR_OS_PERMISSION_REQUIRED` 并在托盘引导用户一键打开系统设置。

### 4.3 Linux：X11 / Wayland / Headless 自适应
- **Headless 服务器**：未检测到 `DISPLAY` / `WAYLAND_DISPLAY` 时直接跳过 GUI 模块加载，零图形库依赖运行 `systemd` 服务，`node.status` 如实汇报 `display_server: "headless"`。
- **X11 桌面**：`XShm/XComposite` 截窗 + `XTest` 注入 + `AT-SPI2` over D-Bus。
- **Wayland 桌面**：走 `xdg-desktop-portal`（`ScreenCast` + `RemoteDesktop`）并持久化 **Restore Token**，首次开启 GUI 接入时用户确认一次，后续免弹窗自动恢复。

---

## 5. 安全纵深防御体系

1. **网络隔离层**：`Inbound Server` 默认仅接受私网与回环地址（RFC1918 / CGNAT `100.64/10` / ULA `fc00::/7` / `127.0.0.0/8`）；客户端拨号私网强制 `NoProxy`。
2. **传输与身份层**：Ed25519 持久化身份密钥 + TLS 1.3 证书指纹强校验 + 5 分钟单次有效配对令牌；凭据存入各 OS 原生凭据库（Credential Manager / Keychain / libsecret 或 `0600` 加密文件）。
3. **单向信任层**：`outbound_peers` 与 `inbound_peers` 严格分离，绝不双向隐式授信；支持按对端 ID 随时吊销。
4. **策略门禁层**：所有入站请求先过被控端本地 `policy.yaml` 校验（能力位、目录白名单、`protected_globs`、命令黑名单、输出上限）。
5. **幂等与现场物理兜底层**：副作用操作强制 `request_id` 去重；远端托盘受控实时提示 + 一键暂停远控 + 本地不可篡改审计日志。

---

## 6. 推荐仓库模块划分

```text
core/
├─ cmd/octact/           # 唯一 CLI/Daemon/Tray/Service/MCP 启动入口
└─ internal/
   ├─ identity/          # Ed25519、自签 TLS、配对码、跨平台 Keyring
   ├─ transport/         # TLS 1.3 + Yamux、私网过滤、NoProxy 拨号、多地址优选
   ├─ protocol/          # JSON-RPC 信封、标准错误码、幂等缓存、跨平台规范化
   ├─ policy/            # policy.yaml 加载、Scope/路径/.db 拦截、审计落盘
   ├─ runtime/           # 本地连接池 Daemon、Router (local vs peer)、IPC 桥
   ├─ providers/         # exec, pty, sync, log, tunnel, gui 接口与公共裁剪逻辑
   ├─ cli/               # --json CLI、语义退出码、integrate 自动注入
   └─ mcp/               # stdio MCP Server（12 工具 + ImageContent + instructions）
platform/
├─ windows/              # Win32 Service/Helper, UIA, WGC, WinOcr, NamedPipe, Tray
├─ darwin/               # Octact.app, Swift(AXUI/SCKit/Vision), launchd, Keychain
└─ linux/                # systemd, AT-SPI2, X11, Wayland Portal, Headless fallback
```
