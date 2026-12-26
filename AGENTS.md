# AGENTS.md — Octact 仓库协作入口

本文件是面向人类开发者与 AI 代理的仓库最高优先级工程入口。任何任务开始前，必须先阅读本文件与 `docs/README.md`。

## 1. 项目概览与当前阶段

- **项目名称**：`Octact`（`One Node. Eight Arms. Reach Every OS.`）
- **项目定位**：跨平台（Windows / macOS / Linux）单软件对等节点远程操控与 AI 联调桥，协议为 Apache-2.0。
- **核心边界**：纯私网直连（依赖局域网或 EasyTier / Tailscale / WireGuard 等私网组网），**不做内网穿透/云中继、不做云账号、不做 WebRTC 实时视频流远控**。
- **当前阶段**：v1 本地集成版已接入用户态 Daemon、24 个业务 RPC、CLI 和 15 个 stdio MCP 工具。已验证六目标编译与 Windows 回环，生产隔离执行助手、跨系统实机互连、原生桌面与安装验收仍待完成。按[运行指南](docs/development/runtime.md)区分已验证能力与规划。

## 2. 文档入口（按需查阅）

- [docs/README.md](./docs/README.md) — 文档总索引
- [docs/product/roadmap.md](./docs/product/roadmap.md) — 功能规划与 Phase 1/2/3 里程碑
- [docs/architecture/overview.md](./docs/architecture/overview.md) — 跨平台系统架构、三端 OS Adapter 与技术栈选型
- [docs/architecture/protocol-and-mcp.md](./docs/architecture/protocol-and-mcp.md) — 传输、配对、RPC 清单、错误码与 MCP 工具规范
- [ADR-001](docs/architecture/adr-001.md) · [接口映射](docs/architecture/interfaces.md) · [策略](docs/architecture/policy.md) · [Schema](docs/architecture/v1.schema.json)
- [UI 工作台规范](docs/design/ui-style.md) · [贡献与评审](CONTRIBUTING.md)
- [docs/design/brand-and-ui.md](./docs/design/brand-and-ui.md) — 品牌 VI 与资产用途
- [docs/design/ui-prototype.html](./docs/design/ui-prototype.html) — 高保真交互 UI 原型
- [docs/development/guidelines.md](./docs/development/guidelines.md) — 开发、编码、测试与 GitHub PR 规范 · [构建与验证](./docs/development/build.md)

## 3. 不可妥协的工程与安全红线

1. **严格分层与零图形库强依赖**
   - `core/` 必须保持 100% 平台无关；所有 Win32/WinRT、macOS Cocoa/ScreenCaptureKit/AXUI、Linux X11/Wayland/AT-SPI 代码严格隔离在 `platform/<os>/`。
   - Linux 构建产物绝不能强链接 `libX11`/`libgtk` 等图形库；无桌面服务器（Headless Linux）必须零图形依赖直接运行。
2. **默认零暴露与单向授权**
   - 软件初次安装默认关闭入站网络监听（`server.enabled: false`）；开启后默认仅允许私网与回环入站。
   - A 配对 B 绝不自动授予 B 反控 A 的权限；`outbound_peers` 与 `inbound_peers` 严格物理隔离。
3. **被控端硬策略护栏**
   - 权限位（`readonly` / `exec` / `sync` / `gui.inspect` / `gui.input` / `tunnel`）、目录白名单（`allowed_write_roots`）与保护后缀（`protected_globs`，如 `*.db`）**必须由被控端本地强制裁决**，客户端参数无法绕过。local 同样过独立策略。文件规则不限制任意外部程序的系统权限，exec 必须隔离执行身份。
   - 任何带副作用的 RPC（`exec.run`、`sync.apply`、`gui.act`、`process.kill`）必须带 `request_id` 幂等保护，断网后禁止盲目重放。
4. **禁止静默降级与假成功**
   - 锁屏、无显示器黑屏、Windows UIPI 管理员隔离、macOS TCC 权限缺失、Wayland 未授权、路径被策略拦截时，必须返回标准机器可读错误码（如 `ERR_DESKTOP_LOCKED`、`ERR_UIPI_BLOCKED`、`ERR_OS_PERMISSION_REQUIRED`），严禁静默回退或返回伪造成功。
5. **全局 UTF-8 与零乱码**
   - 源码、文档、配置文件统一 UTF-8（无 BOM）+ LF（Windows 脚本 `.ps1/.bat` 除外）；所有跨平台命令输出与系统错误信息须严格转合法 UTF-8，禁止 `U+FFFD` 乱码透传。
6. **版本库纯净**
   - 构建产物、临时测试脚本、日志、真实私钥/证书、本地配对状态、`policy.local.yaml` 与 `.db` 一律禁止提交至 Git 或 PR；不提交未授权的临时测试代码。

## 4. 品牌与 UI 规范红线

- 界面布局、组件与无障碍按 `docs/design/ui-style.md`，品牌遵循 `docs/design/brand-and-ui.md` 定义的 **Deep-Sea Precision（深海精密美学）**，支持深色（默认）与浅色双主题。
- 界面文案简洁克制，禁用口语化解释小字、营销卖点列表与冗余底层术语。
- 远程受控状态必须具备醒目视觉标识（珊瑚红 `#F43F5E` 脉冲提示）与随时可触发的**一键暂停/切断远控**入口。

## 5. 开发与协作流程（启动编码阶段后适用）

- 先核实远端并 fetch，无远端则记录本地 `main` 提交且不自行绑定。有远端默认基于最新远端 `main` 在独立分支 / 独立 worktree 开发，提交信息遵循 Conventional Commits。
- Windows 本机临时构建、测试输出与归档目录优先使用非系统盘，严禁占用系统盘临时空间。
- 推送远端、创建/合并 GitHub PR、打标签、发布 Release 或修改开源协议前，须取得项目维护者明确授权；合并前确保 `git diff --check`、自动化测试、跨平台编译与 UI 实拍/验收集齐。开 PR 的执行者负责跟进至可合并，协调者复核。
