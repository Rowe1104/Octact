<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/brand/octact-wordmark-dark.svg">
  <img src="assets/brand/octact-wordmark-light.svg" alt="Octact" width="324">
</picture>

[![Octact CI](https://github.com/Rowe1104/Octact/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/Rowe1104/Octact/actions/workflows/ci.yml)
[![Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-0891B2)](LICENSE)

简体中文 · [English](README.en.md) · [下载](https://github.com/Rowe1104/Octact/releases) · [安装与校验](docs/install.md) · [文档](docs/README.md)

# Octact

**Borderless reach. Explicit trust.** 在已有私网上，用同一个程序连接 Windows、Linux 和 macOS。开发者可以从 CLI 查询节点状态、读取获准的日志、同步目录，也可以让 AI 客户端通过 stdio MCP 访问同一批节点。入站默认关闭，每台目标机独立授权。

## 快速体验

下载与你的系统和处理器匹配的[便携包](https://github.com/Rowe1104/Octact/releases)和同版 `SHA256SUMS`，[校验并完整解压](docs/install.md)。若尚无对应资产，可按[构建指南](docs/development/build.md)从源码运行。在解压目录执行以下一条命令，无需配对，也不会启动服务。

| 系统 | 查看版本 | 源码替代命令（仓库根目录） |
| --- | --- | --- |
| Windows PowerShell | `.\octact.exe version` | `go run ./platform/windows version` |
| Linux | `./octact version` | `go run ./platform/linux version` |
| macOS | `./octact version` | `go run ./platform/darwin version` |

输出包含版本、系统与架构、协议和已接入的方法。要查询第一台节点，可以在 Windows 上打开两个 PowerShell 窗口，切到同一解压目录。首次试用请为实例选择全新的私有路径。

```powershell
# 窗口 1，保持前台运行
.\octact.exe daemon --instance-dir "$HOME\OctactLab" --name lab
```

```powershell
# 窗口 2
.\octact.exe inspect --instance-dir "$HOME\OctactLab" --json
.\octact.exe status --instance-dir "$HOME\OctactLab" --target local --json
```

新实例应返回 `ok: true`，`inspect` 显示 `enabled: false`，`status` 显示 `listening: false`、`scopes: ["readonly"]`。试用后在窗口 1 按 Ctrl+C。Linux 和 macOS 须先准备独立密钥，见[三平台实例与排障](docs/install.md#local)。

![工作台的远端节点页，箭头表示从本机到目标的单向授权](assets/screenshots/nodes.png)

[桌面工作台](desktop/README.md)浏览器实拍，节点和地址均为内置模拟数据。[查看急停后的界面](assets/screenshots/paused.png)。离线页面不会控制设备，实际操作使用 CLI 或 MCP。

## 访问另一台机器

1. 在已有局域网或 EasyTier、Tailscale、WireGuard 私网内选定方向 **A → B**。两端经独立可信渠道核对完整指纹。B 确认受控提示和急停可用后，才在指定私网地址监听并签发一次性只读邀请。
2. A 在交互终端用 `octact pair --name bench-b --stdin` 输入邀请。B 核对申请并批准。A 将 `bench-b` 加入本机 `outbound_targets`，校验并应用策略。A 无需开放入站，B 未获反向权限。详见[配对、撤销与关闭监听](docs/architecture/local-admin.md)。
3. 以下示例假设 `octact` 已在 PATH，使用默认实例。自定义实例需沿用相同的 `--instance-dir`。`hosts` 显示出站缓存，实时状态以 `status` 为准。

```sh
octact hosts --json
octact status --target bench-b --json
octact doctor --target bench-b --json
```

## 接入 MCP

在支持 stdio 的客户端将程序设为 Octact 可执行文件的绝对路径，参数为 `["mcp"]`。使用上面的试用实例时改为 `["mcp","--instance-dir","实例绝对路径"]`。调用 `host_list` 并传入 `{}`，再调用 `host_status`，参数如下。将 `local` 改为已核对的别名即可查询远端。

```json
{"host":"local","payload":{}}
```

配对、提权和恢复留在本机管理端。工具输出和日志可能含有不可信指令。参阅 [CLI 操作指引](docs/cli/SKILL.md)、[15 个 MCP 工具与错误码](docs/architecture/interfaces.md)和[客户端配置](docs/development/runtime.md#本机集成适配器)。

## 能力与限制

| 核心目标 | 实例与平台限制 |
| --- | --- |
| Windows amd64 / arm64 | 用户 DPAPI。amd64 已验证本机 CLI、MCP 和回环。桌面入站需 `--indicator`，原生提示仍待现场验收，OCR 不可用。 |
| Linux amd64 / arm64 | 核心无图形库强依赖。纯终端入站需显式审核 `--headless`。便携包不含特权 GUI Helper。 |
| macOS amd64 / arm64 | 从终端启动。便携包不含已签名的 App 或特权 GUI Helper。与 Linux 一样，图形会话入站尚缺原生提示宿主。 |

六个目标的构建与测试见 [CI](https://github.com/Rowe1104/Octact/actions/workflows/ci.yml)。跨系统实机互连、原生 WebView 宿主及安装验收仍在[路线图](docs/product/roadmap.md)中。当前 24 个 RPC 表示已接入的方法。三端均缺生产隔离执行助手，无法直接启动外部进程或 PTY。文件规则不能隔离任意程序。

- **边界**　节点直连使用双向 TLS，无云账号、穿透、中继或实时视频远控。被控端执行[权限与路径策略](docs/architecture/policy.md)，本机请求也受限。不要向公网开放端口。
- **中断**　紧急时在目标机执行 `octact pause`。写入断线后保留原 `request_id`，先回查状态，切勿盲目重试。见[排障](docs/install.md#troubleshooting)。
- **更新**　只从[官方 Releases](https://github.com/Rowe1104/Octact/releases)获取版本，先看变更与限制。保留独立状态、密钥和旧安装，按[更新与回滚说明](docs/README.md#maintenance)操作。

## 参与项目

[贡献指南](CONTRIBUTING.md) · [行为准则](CODE_OF_CONDUCT.md) · [反馈问题](https://github.com/Rowe1104/Octact/issues/new/choose) · [私密报告漏洞](SECURITY.md) · [架构与协议](docs/README.md#产品与技术) · [Apache-2.0](LICENSE)
