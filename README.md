<div align="center">

<img src="./assets/brand/octact-hero-banner.jpg" alt="Octact — One Node. Eight Arms. Reach Every OS." width="100%" />

# Octact

**One Node. Eight Arms. Reach Every OS.**
**一端起念，八触即达 — 跨平台私网直连的通用远程操控与 AI 联调桥**

[![License](https://img.shields.io/badge/License-Apache--2.0-22D3EE?style=flat-square)](./LICENSE)
[![Platforms](https://img.shields.io/badge/Platforms-Windows%20%7C%20macOS%20%7C%20Linux-6366F1?style=flat-square)](#跨平台能力矩阵)
[![Protocol](https://img.shields.io/badge/Protocol-MCP%20%7C%20CLI%20%7C%20TLS%201.3-10B981?style=flat-square)](./docs/architecture/protocol-and-mcp.md)
[![Status](https://img.shields.io/badge/Status-Planning%20%26%20Architecture-F59E0B?style=flat-square)](./docs/product/roadmap.md)

[功能规划](./docs/product/roadmap.md) · [系统架构](./docs/architecture/overview.md) · [协议与 MCP](./docs/architecture/protocol-and-mcp.md) · [品牌与 UI 规范](./docs/design/brand-and-ui.md) · [交互原型](./docs/design/ui-prototype.html) · [开发规范](./docs/development/guidelines.md)

</div>

---

## 什么是 Octact？

**Octact**（`Octo` + `Tact` + `Act`）是一款开源的**单软件对等节点（Symmetric Node）远程控制与 AI 自动化联调桥**。

在任意 **Windows、macOS 或 Linux** 机器上安装同一份软件，借助局域网或 **EasyTier / Tailscale / WireGuard** 等私网组网直连，即可让你的本机终端、脚本或任意支持 MCP 的 AI Agent（Claude Code、Codex、Cursor、Windsurf、Antigravity 等）以**极低 Token 成本和严格安全护栏**完成：

- **通用桌面语义操控**：跨平台原生无障碍树（Windows UIA / macOS AXUIElement / Linux AT-SPI2）+ 系统原生 OCR + 按需压缩窗口截图，不局限于特定界面框架，覆盖 Win32/MFC/WPF/Qt/Electron/浏览器及自绘工业软件；
- **结构化命令与终端**：无 Shell 注入风险的同步 `exec`（严格 UTF-8 输出与截断保护）+ 跨平台托管 PTY；
- **秒级差量文件热同步**：基于清单与 SHA-256 的增量打包覆盖与原子校验，内置目录白名单与 `.db` / 现场配置硬保护护栏；
- **按需内网端口转发**：单加密长连接多路复用 TCP 隧道，本机直接访问远端内网服务与调试器；
- **一端接入，多机路由**：注册 **1 个标准 MCP Server** 即可按 `host` 参数无缝切换操控本机（`local`）与任意多台跨平台远程设备。

---

## 核心设计原则

1. **软件对称，授权单向**：两端运行同一份二进制；默认关闭入站监听（零端口暴露）；A 配对 B 仅代表 B 放行 A，绝不反向授信。
2. **纯私网直连，零云端依赖**：不建公网中继、不绑云账号，直接运行于局域网或 EasyTier 等私网之上，离线 Ed25519 + TLS 1.3 指纹固定认证。
3. **语义优先，省流省 Token**：能通过日志/命令验证的不点界面；能通过无障碍树与语义动作完成的不传大图；截图仅在显式请求时按窗口缩放为 JPEG。
4. **安全可控，随时硬急停**：所有写目录、保护后缀（如 `*.db`）与能力位由被控端 `policy.yaml` 本地硬裁决；桌面托盘实时亮灯提示并支持一键切断远程控制。
5. **显式失败，绝不静默降级**：锁屏、无显示器、UIPI 管理员权限隔离、macOS/Wayland 权限缺失全部返回明确错误码，不假成功、不盲重放。

---

## 跨平台能力矩阵

| 能力域 | Windows (x64 / arm64) | macOS (arm64 / x64) | Linux (X11 / Wayland / Headless) |
| :--- | :--- | :--- | :--- |
| **执行与终端** | UTF-8 `exec` + `ConPTY` | UTF-8 `exec` + `openpty` | UTF-8 `exec` + `openpty` |
| **差量同步** | SHA-256 原子替换 + 路径护栏 | 保留 Unix 权限位 + 护栏 | 保留 Unix 权限位 + 护栏 |
| **无障碍控件树** | `UI Automation (IUIAutomation)` | `AXUIElement` | `AT-SPI2` (D-Bus) |
| **窗口截图** | `Windows.Graphics.Capture` | `ScreenCaptureKit` | X11 `XShm` / Wayland Portal + PipeWire |
| **本地 OCR 兜底** | `Windows.Media.Ocr` | Apple `Vision` | 可选 `tesseract`（无桌面自动退化） |
| **保活与运行态** | Service (S0) + 桌面 Helper (S1) | `RBridge/Octact.app` + `launchd` | `systemd` / `systemd --user`（无图形库强依赖） |

---

## 规划中的 4 步上手体验

> 当前仓库处于**架构定型与前期准备阶段**（尚未开始业务代码开发），以下为规划目标交互：

```bash
# 1. 远程主机开启接入并生成 5 分钟一次性配对码（私网直连，如 EasyTier）
octact serve --grant readonly,exec,sync,gui.inspect,gui.input

# 2. 本机校验指纹并绑定远程节点（跨平台无缝互连）
octact pair "octact://pair?ep=10.20.0.2:7680&fp=...&tok=..." --name ipc-win-01

# 3. 本机一键接入 AI 工具（或在 MCP 客户端添加 5 行 stdio 配置）
octact integrate --target claude-code

# 4. 本机 CLI 或 AI Agent 直接操控远程主机（也可用 --target local 操控本机）
octact status --target ipc-win-01 --json
octact sync ./build/release D:/TestDeploy --target ipc-win-01
```

MCP 客户端通用配置：

```json
{
  "mcpServers": {
    "octact": {
      "command": "octact",
      "args": ["mcp"]
    }
  }
}
```

---

## 仓库目录规划

```text
Octact/
├─ assets/brand/           # 品牌矢量 SVG、App Icon、Hero Banner 与托盘图标
├─ docs/                   # 完整设计文档、协议规范、品牌手册、可交互 UI 原型与开发规范
├─ examples/               # 安全策略配置模板（policy.example.yaml）与接入示例
├─ core/                   # 跨平台共享核心（传输、配对、策略、路由、同步、CLI、MCP）
├─ platform/               # 按 OS 隔离的原生适配层（windows / darwin / linux）
├─ packaging/              # 三端安装包与自动构建脚本（MSI / DMG / DEB / RPM）
└─ AGENTS.md               # AI 协作总入口与工程红线
```

---

## 文档导航

- [AGENTS.md](./AGENTS.md) — 面向 AI 协调者与开发者的仓库总入口与硬性红线
- [docs/README.md](./docs/README.md) — 全套文档索引
- [docs/product/roadmap.md](./docs/product/roadmap.md) — 功能规划、非目标边界与三阶段验收里程碑
- [docs/architecture/overview.md](./docs/architecture/overview.md) — 系统架构、跨平台统一抽象与平台避坑方案
- [docs/architecture/protocol-and-mcp.md](./docs/architecture/protocol-and-mcp.md) — 传输协议、RPC 清单、错误码与 MCP 工具契约
- [docs/design/brand-and-ui.md](./docs/design/brand-and-ui.md) — 品牌视觉规范（VI）与 UI 信息架构
- [docs/design/ui-prototype.html](./docs/design/ui-prototype.html) — 可在浏览器直接打开的高保真交互原型（支持深浅主题切换、托盘弹层与急停演示）
- [docs/development/guidelines.md](./docs/development/guidelines.md) — 编码规范、测试与安全门禁、GitHub PR 流程

## License

本项目采用 [Apache License 2.0](./LICENSE) 开源许可。
