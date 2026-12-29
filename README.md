# Octact

[English](README.en.md) · [下载](https://github.com/Rowe1104/Octact/releases) · [安装与排障](docs/install.md) · [全部文档](docs/README.md)

从一台电脑管理多台 Windows 和 Linux 主机。桌面、命令行和 AI 客户端共用主机列表，可执行命令、传文件、查看日志和操作可用的图形桌面。

## 3 分钟开箱

以下步骤适用于 **v0.3.0 完整发行包**。请先确认发布页的版本。

1. **打开即开服。** 安装桌面版后，从 Windows 开始菜单或 Linux 应用菜单打开 Octact。无头服务器安装 CLI 版，Windows 在安装目录运行 `.\octact-cli.exe serve`，Linux 运行 `octact serve`。保持窗口或服务进程运行。
2. **逐台添加主机。** 在目标机的「主机」页复制本机连接码，回到控制机点「添加主机」，粘贴并设别名。无头机可另开终端运行 `.\octact-cli.exe hosts code`（Windows）或 `octact hosts code`（Linux）。首次连接优先尝试局域网，后续根据控制和文件传输表现自动选择已配对的 TCP 或内嵌 EasyTier 路径。跨网条件见[组网指南](docs/easytier.md)。
3. **接入 AI 客户端。** 标准 stdio MCP 可单独使用，Skills 是控制端的可选操作指南。只接入 MCP 时，在控制机「MCP & Skills → 快速接入」复制适合客户端的 JSON 或 TOML 片段，合入现有配置。一键安装默认同时安装 MCP 和 Skills。重载客户端后，试着让它检查你刚添加的主机的磁盘余量。

**连接码等同访问凭据。** 持有者可用节点运行账户的权限执行命令和读写文件。只在可信设备间私下传递。泄露后在签发机重置访问密钥，并更换已泄露的组网密钥。有系统托盘时，默认关窗后节点仍在运行。要停止节点，请在托盘菜单中选择「退出 Octact」。

桌面版可在「设置 → 版本与在线更新」手动检查、下载并校验安装包。Windows 支持确认安装并重启，Linux 提供安装目录和 apt 命令。详见[升级与回退](docs/development/updates.md)。

## 选择下载包

在[同一正式版本](https://github.com/Rowe1104/Octact/releases/latest)中按系统和架构选一个包。`<tag>` 含前缀 v，`<arch>` 选 amd64（x64）或 arm64。

| 用途 | Windows | Linux |
| --- | --- | --- |
| 桌面一体包 | `Octact-desktop-<tag>-windows-<arch>-Setup.exe` | `Octact-desktop-<tag>-linux-<arch>.deb` |
| CLI 与无头服务 | `Octact-cli-<tag>-windows-<arch>-Setup.exe` | `Octact-cli-<tag>-linux-<arch>.deb` |

Windows 使用当前用户安装程序，桌面版和 CLI 版可独立卸载。Linux 安装包适用于 Debian/Ubuntu 系统。两类都含 CLI、MCP、EasyTier 和 5 个内置 Skills。用 `SHA256SUMS` 核对下载文件。完整对应源码与重建说明在 `Octact-source-<tag>.zip`。Linux 无头程序不依赖图形库。

## 用命令行接入

在控制机的程序目录执行。Linux 桌面版用 `/usr/lib/octact-desktop/octact`，CLI 版用 `octact`。Windows 将 `octact` 换为 `.\octact-cli.exe`。

```sh
octact hosts list
octact setup --list
octact setup --agent codex
```

[23 个 MCP 工具、Resources 与 Prompts](docs/architecture/protocol-and-mcp.md) · [桌面指南](docs/desktop.md) · [升级与回滚](docs/development/updates.md) · [构建](docs/development/build.md) · [Apache-2.0](LICENSE)
