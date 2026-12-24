# Octact 产品功能规划与路线图

> 文档状态：v0.1 规划基线（暂未开始业务代码开发）

## 1. 产品愿景与定位

**Octact** 是一款面向开发者、测试工程师、嵌入式/工控联调人员及 AI Coding Agent 的**跨平台通用远程主机操控与联调桥**。

- **一句话价值**：在 Windows、macOS、Linux 上安装同一个轻量软件，借助局域网或 EasyTier 等私网工具直连，让人和任意 AI Agent（Claude Code、Codex、Cursor、Antigravity 等）安全、低延迟、低 Token 消耗地完成远程部署、排查、日志采集、界面操控与内网穿透调试。
- **形态定位**：单软件对等节点（既可做客户端，也可一键做服务端），零云端依赖，开源（Apache-2.0）。

---

## 2. 核心用户场景

| 场景 | 典型拓扑 | Octact 解决的核心痛点 |
| :--- | :--- | :--- |
| **硬件 / 工控实机联调** | 开发机（Win/macOS）→ 现场工控机（Win/Linux）via EasyTier | 本地编译 + 远程秒级增量热更 DLL/可执行文件，保留现场 `.db` 与标定配置；日志优先排查 + 按需语义点击桌面程序并截压缩图取证 |
| **跨平台构建与 GUI 验收** | macOS 本机 ↔ Windows 测试机 ↔ Linux 桌面机 | 一套 MCP/CLI 跨三端触发构建、启动任意桌面软件、验证深浅主题与窗口交互、抓取规范截图 |
| **无桌面服务器 / ARM64 板卡运维** | 开发机 → Ubuntu Server / Jetson / 树莓派 | 零图形库依赖运行；单连接复用同步 `exec`、差量文件同步、日志拉取与端口转发 |
| **AI Coding Agent 扩展物理边界** | 本机 Claude Code / Cursor / Codex → 多台测试设备 | 注册 **1 个**标准 MCP Server 路由多台设备，靠无障碍树与结构化错误码消除纯视觉盲点高成本与死循环 |

---

## 3. 明确的非目标（Non-Goals）

为保持架构极简、高可靠且易维护，Octact **明确不做**以下功能：
1. **不做内网穿透 / NAT 打洞 / 公网中继服务器**：由局域网或 EasyTier、Tailscale、ZeroTier、WireGuard 等专业组网工具提供私网可达性。
2. **不做云账号与中心化设备管理平台**：全部身份认证、密钥与授权策略纯本地离线存储。
3. **不做 WebRTC 实时视频流远控**：不与 RustDesk / AnyDesk / 向日葵在实时音视频画面流赛道竞争，专注按需静态压缩截图 + 语义 UI 自动化。
4. **不绑定特定业务软件或特定 AI 宿主**：不内置某个业务软件的专属逻辑，也不绑定单一 AI IDE。

---

## 4. 功能模块全景清单

### 4.1 节点与配对（Node & Pairing）
- 单软件双角色：默认仅启本地连接池与 CLI/MCP，不监听任何网络端口；按需一键开启入站服务。
- 离线 Ed25519 身份指纹 + 5 分钟单次有效配对码（`octact://pair?...`）。
- 单向授权模型：`outbound_peers`（我能连谁）与 `inbound_peers`（谁能连我）彻底隔离，支持按设备单独编辑权限或一键吊销。
- 多私网地址候选（LAN + EasyTier）自动连通性优选；强制绕过系统代理直连私网。

### 4.2 命令执行与进程托管（Exec & Process）
- 结构化同步执行（`exec.run`）：优先 `argv` 直启，支持显式 `shell` 选择，强制 UTF-8 输出、单次输出上限截断与超时控制。
- 进程管理（`process.list / launch / kill`）：支持在交互桌面后台拉起 GUI 程序。
- 跨平台托管 PTY（`ConPTY` / POSIX `openpty`），供长驻交互场景按需使用。
- 一键环境体检（`node.doctor`）：进程占用、TCP 端点探活、网卡/系统代理检测、磁盘余量。

### 4.3 差量文件同步与日志观测（Delta Sync & Logs）
- 目录清单比对（相对路径 + 大小 + SHA-256），仅打包传输有变化的增量文件，流式上传后原子替换并逐文件复核 SHA-256。
- 支持同步前安全停目标进程（`stop_process`）与跨平台 Unix 可执行权限位保留。
- 日志采集（`log.tail`）：支持按行数、正则/关键字过滤与自动编码识别转 UTF-8。

### 4.4 通用跨平台 GUI 引擎（Universal GUI Engine）
- **L1 语义无障碍层（优先）**：Windows UIA / macOS AXUIElement / Linux AT-SPI2，统一控件角色枚举，远端裁剪过滤并分配短引用 `e1..eN`，优先调用不抢焦点的语义动作。
- **L2 浏览器/Electron 增强层（远期可选）**：探测 CDP 调试端口实现 DOM 级操作。
- **L3 视觉 + OCR + 归一化坐标层（通用兜底）**：WGC / ScreenCaptureKit / X11 & Wayland Portal 按窗口捕获压缩 JPEG；Windows 内置 `Windows.Media.Ocr` 与 macOS `Vision` 原生文字坐标识别；窗口 `[0,1]` 归一化坐标 + `Primary` 跨平台快捷键。
- 显式状态与错误码：精准识别锁屏、无显示器、UIPI 权限不足、macOS/Wayland 系统授权缺失。

### 4.5 按需网络隧道（Port Forward）
- 复用已建立的加密长连接，提供类似 `ssh -L` 的本地到远端局域网 TCP 端口转发，便于本机浏览器、调试器或专业工具访问远端内网资源。

### 4.6 安全治理与现场急停（Safety & Audit）
- 声明式 `policy.yaml`：6 项细分权限位（`readonly` / `exec` / `sync` / `gui.inspect` / `gui.input` / `tunnel`）、目录白名单（`allowed_write_roots`）、全局保护后缀（`protected_globs` 如 `*.db`）与危险命令黑名单。
- 副作用调用强制 `request_id` 幂等去重，断网绝不盲目重放。
- 远端托盘受控实时脉冲提示 + 一键「暂停远程控制」硬急停按钮 + 全量本地审计日志。

### 4.7 多入口生态接入（CLI + MCP + Console）
- 标准 `stdio` MCP Server（`octact mcp`），收敛为 **12 个正交工具**，支持单 MCP 路由本机与多台跨平台远端主机，截图直接以 `ImageContent` 返回。
- 一键接入命令：`octact integrate --target <claude-code|codex|cursor|antigravity|windsurf>`。
- 机器友好 CLI（全命令 `--json` + 语义退出码）与配套 `SKILL.md`。
- 轻量桌面托盘弹层 + 深浅双主题桌面控制台（节点总览、入站配对、策略护栏、MCP 接入、审计流）。

---

## 5. 分阶段里程碑与验收标准

### Phase 1 · 三端核心底座与非 GUI 闭环（MVP）
- **范围**：单二进制三端底座（Win/macOS/Linux）、Ed25519 + TLS 1.3 指纹配对、Yamux 流复用、`policy.yaml` 硬护栏、`node.status / doctor`、`exec.run`、`pty`、`sync.manifest / apply`、`log.tail`、`tunnel`、CLI（`--json`）与 MCP Server 核心子集。
- **验收门禁**：
  1. 经 EasyTier 实现 Win ↔ Linux ↔ macOS 任意两两互连，3 分钟内完成配对；
  2. 增量热更 2 MB 文件耗时 < 3 秒且逐文件 SHA-256 全部 `MATCH`；
  3. 越权写入白名单外目录或覆盖 `*.db` 被远端硬拦截并返回 `ERR_POLICY_PATH_DENIED` / `ERR_PATH_PROTECTED`；
  4. 无桌面 Linux（Ubuntu/Debian x64 & arm64）零图形库依赖正常启动；
  5. Claude Code / Cursor / Antigravity 通过单一 MCP 配置稳定调用多台远端节点。

### Phase 2 · Windows & macOS 通用 GUI 引擎 + 托盘急停
- **范围**：Windows（Service + Session 1 Helper 双进程、UIA 裁剪、WGC 压缩截图、Per-Monitor DPI v2、`Windows.Media.Ocr`、UIPI/锁屏检测）、macOS（签名 `.app` Bundle + `launchd`、AXUIElement、ScreenCaptureKit、Vision OCR、TCC 权限自检与引导）、系统托盘弹层与一键暂停远控。
- **验收门禁**：
  1. 实测覆盖 Win32/WPF、Qt、Electron/浏览器及自绘窗口共 4 类目标界面；
  2. macOS 控 Windows 150% 缩放双屏、Windows 控 macOS Retina 2x 均点击精准无偏移，`Primary` 快捷键自动映射正确；
  3. 默认 JPEG 压缩截图（长边 1280px）体积控制在 200 KB 以内，写操作默认不附带截图；
  4. 管理员窗口未提权、锁屏、macOS 未授录屏/辅助功能时均返回对应标准错误码；
  5. 托盘点击「暂停远程控制」后 100 ms 内阻断所有入站输入并写审计记录。

### Phase 3 · Linux 桌面 GUI、完整控制台与自动化发版
- **范围**：Linux X11（`XShm` + `XTest`）与 Wayland（`xdg-desktop-portal` ScreenCast / RemoteDesktop + Restore Token 持久化）+ `AT-SPI2`、完整深浅双主题桌面控制台、全量审计检索、`octact integrate` 多客户端自动注入、GitHub Actions 三端六架构自动构建/签名/打包（MSI、DMG、DEB/RPM）。
- **验收门禁**：
  1. Ubuntu X11 与 Wayland 桌面均跑通 `ui_snapshot`、`ui_act` 与 `ui_capture`（Wayland 重启后复用 Restore Token 免弹窗）；
  2. 三端安装包干净安装与彻底卸载，不残留孤儿进程或破损防火墙规则；
  3. 桌面控制台深浅主题完成高分辨率实拍验收，所有文案符合工业级克制规范。
