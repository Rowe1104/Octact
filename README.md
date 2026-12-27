# <img src="assets/brand/octact-icon.svg" alt="" width="40" height="40"> Octact

[![Octact CI](https://github.com/Rowe1104/Octact/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/Rowe1104/Octact/actions/workflows/ci.yml)
[![Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-0891B2)](LICENSE)

[English](README.en.md) · [下载](https://github.com/Rowe1104/Octact/releases) · [安装与校验](docs/install.md) · [变更记录](CHANGELOG.md) · [文档](docs/README.md)

在已有私网上，用 CLI 或 stdio MCP 查询 Windows、Linux 和 macOS 节点，读取获准的日志、同步目录。每台机器运行同一个程序，入站默认关闭，目标机逐台授权。

**[下载双栏桌面版 v0.2.0](https://github.com/Rowe1104/Octact/releases/tag/desktop-v0.2.0)** · [便携版 CLI / MCP](https://github.com/Rowe1104/Octact/releases/latest)。前者提供原生窗口，后者的网页只供预览。Windows ARM64 仅提供便携版。使用前请核对[能力与限制](#能力与限制)。

## 快速体验

从[官方发布页](https://github.com/Rowe1104/Octact/releases)下载适用的包和同版 `SHA256SUMS`。[校验并完整解压](docs/install.md)后，在安装目录查看版本和架构。此命令无需配对，不启动服务。

**Windows · PowerShell**

```powershell
.\octact.exe version
```

**Linux / macOS**

```sh
./octact version
```

<details>
<summary>没有对应安装包？从源码查看版本</summary>

按[构建指南](docs/development/build.md)准备 Go，在仓库根目录只运行当前系统对应的一行。

```sh
go run ./platform/windows version
go run ./platform/linux version
go run ./platform/darwin version
```

</details>

### 查询本机

Windows 在同一安装目录打开两个 PowerShell 窗口。首次试用请选择全新的实例路径。Linux 和 macOS 请先[创建独立密钥并启动实例](docs/install.md#local)。

```powershell
# 窗口 1，保持前台运行
$lab = "$HOME\OctactLab"
.\octact.exe daemon --instance-dir $lab
```

```powershell
# 窗口 2
$lab = "$HOME\OctactLab"
.\octact.exe inspect --instance-dir $lab --json
.\octact.exe status --instance-dir $lab --target local --json
```

两次应都返回 `ok: true`。新实例的 `enabled` 和 `listening` 都为 `false`，`scopes` 只有 `readonly`。试用结束后在窗口 1 按 Ctrl+C，等提示符返回，立即检查 `$LASTEXITCODE` 为 0。若没有退出，按[停止指南](docs/development/runtime.md#stop-daemon)核对实例，勿按进程名强杀。

**Windows 开启入站前**，将实例目录与解压目录分开，优先为实例选用低延迟的独立存储。在实际实例卷上按[急停验收步骤](docs/development/runtime.md#stop-storage)分别测试空闲与并发负载。急停确认、拒绝后续请求、审计回执落盘三项都须小于 100 ms。收到确认时审计可能仍未写完，任一次超时应保持入站关闭。

![工作台的远端节点页，箭头表示从本机到目标的单向授权](assets/screenshots/nodes.png)

[桌面版](docs/desktop.md)提供 Windows、macOS 和 Linux 图形入口。主机点“分享本机”，默认使用局域网。异地连接可选“跨网”，经确认后启用内嵌 EasyTier，第三方共享节点可能中继。另一端点“连接主机”并粘贴邀请，双方核对指纹、主机批准后仅本轮只读。详见[邀请与撤销](docs/easytier.md)。

上图是静态预览的浏览器实拍，节点和地址均为内置模拟数据。[查看急停后的界面](assets/screenshots/paused.png)。静态预览不会控制设备。真实操作使用桌面应用、CLI 或 MCP。

## 访问另一台机器

以下是手动配置长期配对的 CLI 步骤。桌面临时邀请无需手动设置地址或编辑策略。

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

## 检查更新

在便携版安装目录运行对应命令，联网查询官方 GitHub 正式版。检查不会安装更新。尚无正式版或仓库不可访问时，可能返回 `ERR_UPDATE_NOT_FOUND`。

Windows · PowerShell

```powershell
.\octact.exe update check
```

Linux / macOS

```sh
./octact update check
```

先读[变更记录](CHANGELOG.md)。安装前暂停并停止相关进程，备份实例和密钥，再按[更新与回滚指南](docs/development/updates.md)操作。Windows 另有独立原生窗口 `.\octact.exe update dialog`。离线工作台不能安装更新。

## 参与项目

[贡献指南](CONTRIBUTING.md) · [行为准则](CODE_OF_CONDUCT.md) · [反馈问题](https://github.com/Rowe1104/Octact/issues/new/choose) · [私密报告漏洞](SECURITY.md) · [架构与协议](docs/README.md#产品与技术) · [Apache-2.0](LICENSE)
