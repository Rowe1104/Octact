# Octact

[English](README.en.md) · [下载](https://github.com/Rowe1104/Octact/releases) · [安装与排障](docs/install.md) · [全部文档](docs/README.md)

从一台电脑管理多台 Windows 和 Linux 主机。桌面、命令行和 AI 客户端共用主机列表，可执行命令、传文件、查看日志和操作可用的图形桌面。

## 3 分钟开箱

以下步骤适用于 **v0.3.0 完整发行包**。请先确认发布页的版本。

1. **打开即开服。** 在每台机器上解压桌面包。Windows 双击 `Octact.exe`，Linux 在 Octact 目录运行 `./octact desktop`。无头服务器解压便携包，Windows 运行 `.\octact-cli.exe serve`，Linux 运行 `./octact serve`。保持窗口或服务进程运行。
2. **逐台添加主机。** 在目标机的「主机」页复制本机连接码，回到控制机点「添加主机」，粘贴并设别名。无头机可另开终端运行 `.\octact-cli.exe hosts code`（Windows）或 `./octact hosts code`（Linux）。连接优先尝试局域网，拨号失败后自动尝试内置 EasyTier。跨网条件见[组网指南](docs/easytier.md)。
3. **接入 MCP & Skills。** 在控制机的「MCP & Skills」页选择 Orca、Claude Code、Codex 或 Cursor 并安装。重载客户端，试着问「列出在线主机，检查 build-linux 的磁盘余量」。将示例别名换成你刚添加的主机。

**连接码等同访问凭据。** 持有者可用节点运行账户的权限执行命令和读写文件。只在可信设备间私下传递。泄露后在签发机重置访问密钥，并更换已泄露的组网密钥。关窗会停止本次桌面启动的节点。

## 选择下载包

在[同一正式版本](https://github.com/Rowe1104/Octact/releases/latest)中按系统和架构选一个包。`<tag>` 含前缀 v，`<arch>` 选 amd64（x64）或 arm64。

| 用途 | Windows | Linux |
| --- | --- | --- |
| 桌面一体包 | `Octact-desktop-<tag>-windows-<arch>.zip` | `Octact-desktop-<tag>-linux-<arch>.tar.gz` |
| CLI 与无头服务 | `octact_<tag>_windows_<arch>.zip` | `octact_<tag>_linux_<arch>.tar.gz` |

Windows 桌面版保留同目录的 `Octact.exe`、`octact-cli.exe` 和 `resources`，升级请解压到新目录。两类都含 CLI、MCP、EasyTier 和 5 个内置 Skills。用 `SHA256SUMS` 核对下载文件。完整对应源码与重建说明在 `Octact-source-<tag>.zip`。Linux 无头程序不依赖图形库。

## 用命令行接入

在控制机的解压目录执行。Windows 将 `./octact` 换为 `.\octact-cli.exe`。

```sh
./octact hosts list
./octact setup --list
./octact setup --agent codex
```

[22 个 MCP 工具、Resources 与 Prompts](docs/architecture/protocol-and-mcp.md) · [桌面指南](docs/desktop.md) · [升级与回滚](docs/development/updates.md) · [构建](docs/development/build.md) · [Apache-2.0](LICENSE)
