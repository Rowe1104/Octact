# 安装与首次连接

<!-- octact:install:start -->
源码快照 **v0.4.0** · [最新正式版](https://github.com/Rowe1104/Octact/releases/latest) · [同版发布页（发布后可用）](https://github.com/Rowe1104/Octact/releases/tag/v0.4.0)

> [!IMPORTANT]
> **从 v0.3.0 升级** · **请手动升级。** 新增 Linux 归档会让各平台 v0.3.0 更新器报 `ERR_UPDATE_INVALID`。备份实例数据和客户端配置，退出 Octact 并停止 MCP 进程。选用与原版相同的类型和架构，核对 `SHA256SUMS`。Windows 运行安装程序并沿用原目录，Linux 安装对应的 `.deb`。协议仍为 v2。重启后核对版本、主机和 MCP 路径。

Debian / Ubuntu 示例（按架构和版型替换文件名） `sudo apt install ./Octact-desktop-v0.4.0-linux-amd64.deb` 或 `sudo apt install ./Octact-cli-v0.4.0-linux-amd64.deb`。

Linux CLI · 审阅[同版脚本](https://github.com/Rowe1104/Octact/blob/v0.4.0/scripts/install.sh)并保存为 `install.sh`。有 dpkg 的 Debian 系默认选 deb，其他环境选静态归档。

```sh
sh install.sh --version v0.4.0 --dry-run &&
  sh install.sh --version v0.4.0
```
<!-- octact:install:end -->

从 [Octact Releases](https://github.com/Rowe1104/Octact/releases) 选定一个稳定版本，按[文件名表](../README.zh-CN.md#选择下载包)下载本机包和同页 `SHA256SUMS`。Windows 在系统信息查看 x64 或 ARM64，Linux 用 `uname -m` 区分 x86_64 与 aarch64。

## 安装与卸载

下载同一 Release 的桌面或 CLI 安装包与 SHA256SUMS，核对文件名与完整 SHA-256。Windows 使用 PowerShell 的 `Get-FileHash -Algorithm SHA256 -LiteralPath <安装包路径>`，Linux 使用 `sha256sum <安装包路径>`。摘要不符时停止安装。跨旧版目录升级前先读[升级指南](development/updates.md)。

- Windows 双击对应的 `-Setup.exe`，按当前用户安装。桌面版默认放在 `%LOCALAPPDATA%\Programs\Octact`，从开始菜单打开 Octact，或运行安装目录中的 `Octact.exe`。系统需有 WebView2 Runtime。CLI 独立版安装在 `%LOCALAPPDATA%\Programs\Octact CLI`。两版分别在系统“已安装的应用”中卸载，不写入 PATH，不安装服务。
  桌面版全新安装和覆盖安装的完成页均默认勾选“打开 Octact”和“添加桌面快捷方式”。点击“完成”后生效，卸载时移除桌面快捷方式。建议直接双击安装包。若手动提权安装且无法确认普通桌面用户身份，安装程序会跳过启动，请以普通用户从开始菜单打开。
  桌面版静默安装不会创建或覆盖桌面快捷方式。仅显式传入 `/OCTACT_RELAUNCH=1` 时，静默安装成功后才尝试以普通用户身份启动桌面版。升级前请保存工作，安装器可能关闭占用文件的进程，不自动重启 CLI。
- Debian/Ubuntu 按上例安装。桌面版随包提供 Computer Use Helper，apt 一并解析工作台、AT-SPI、X11 和 Wayland 所需依赖。安装后从应用菜单打开 Octact，或运行 `/usr/lib/octact-desktop/octact desktop`。CLI 独立版在 `/usr/bin/octact`，无图形依赖。用 `sudo apt remove octact-desktop` 或 `sudo apt remove octact-cli` 分别卸载。

需要 Linux 图形操作时，请在目标用户的已解锁图形会话中运行桌面版节点。桌面包与 CLI 可共存，检查正在运行的节点路径，避免复用已运行的无头实例。仅配置 MCP 即可调用，无需手工部署 Helper、其他 Agent 或 Skills。安装包不会自动开启 X11 授权或修改系统策略。限制见[图形组件说明](architecture/gui-helper.md)。

## Linux 静态 CLI

自 v0.4.0 起提供 amd64 和 arm64 的 `Octact-cli-<tag>-linux-<arch>.tar.gz`。可用同版 `SHA256SUMS` 校验后解压，直接运行其中的 `octact`。静态 CLI 无图形依赖，Linux 目标机需要操作桌面时请安装桌面版。

使用上方脚本时，`--dry-run` 只显示计划。省略版本的实际安装会锁定最新正式版。用 `--method tar` 指定静态包。默认安装到 `~/.local/bin/octact`，root 为 `/usr/local/bin/octact`，指定 `--prefix DIR` 则为 `DIR/bin/octact`。不改 PATH，不启动服务。详见[脚本选项](development/releasing.md)。

## 在线检查与下载

**v0.3.0 不支持在线升级到 v0.4.0**，请按[升级指南](development/updates.md)手动安装。Linux 在线下载只选 deb。升级静态 CLI 前，先确认实际使用的可执行文件路径，停止节点和 MCP 进程。

- 直接从任意目录运行时，按目标版本的 `SHA256SUMS` 校验同架构静态归档，解压后手动替换原文件。
- 仅当原路径为 `DIR/bin/octact` 时才可用目标版本的脚本原位升级。将 `tag` 设为目标标签，用实际前缀预演，例如 `sh install.sh --version "$tag" --method tar --prefix /opt/octact --dry-run`。确认显示 `(tar) -> /opt/octact/bin/octact` 且与原路径一致后，才去掉 `--dry-run` 执行。该命令不会更新 `/opt/octact/octact`。

运行 `octact update check` 检查正式版本，或用 `octact update download <已存在的目录>` 下载本机对应的安装包。命令行保留同名文件，下载后由你手动安装。只从 Octact 官方 GitHub Release 获取文件。检查会先读取最新正式版链接，当前版本相同或更高时无需调用 GitHub API。

发现新版本后会检查发布状态、`SHA256SUMS` 和本机安装包。GitHub API 限流时，程序直接从发布页下载校验清单，并提示无法复核发布的不可变标志。此时 SHA-256 验证只能说明文件与该次获取的清单一致。若需确认发布不可变，请等限流解除后重新检查。

更新请求优先使用环境代理和 `NO_PROXY` 例外。Windows 还会按请求读取系统代理设置，切换系统代理后可直接重试。

## 启动

Windows 命令中的 `octact` 请改用安装目录中的 `.\octact-cli.exe`，Linux 桌面版使用 `/usr/lib/octact-desktop/octact`，Linux CLI 版使用 `octact`。无头运行用 `octact serve`，另开终端运行 `octact version` 和 `octact hosts code`。脚本和 MCP 使用实际绝对路径。

首次启动会生成身份和密钥，默认在 `0.0.0.0:7680` 上监听并启用 EasyTier。只允许可信网络访问，避免将端口转发到公网。一个配置目录只运行一个节点。按[桌面指南](desktop.md)添加主机后，用 `octact status 别名` 核对身份和系统信息。

## 排障

| 现象 | 检查 |
| --- | --- |
| 启动失败或端口被占 | 检查是否已有桌面或 serve 进程、监听地址冲突和配置目录权限 |
| `ERR_NODE_UNREACHABLE` | 确认节点运行、账户与 `OCTACT_HOME` 一致，再核对目标地址和[跨网条件](easytier.md) |
| `ERR_AUTH` | 通过可信渠道重新确认指纹和最新连接码，拒绝来源不明的替换 |
| 图形功能不可用 | 检查登录会话和[平台组件](architecture/gui-helper.md)，无头主机先用文件和命令工具 |
| 客户端找不到工具 | 检查 `octact setup --list`、可执行路径及客户端重载结果 |

卸载前按[CLI 示例](cli/SKILL.md)撤回不再需要的集成，从托盘真正退出或停止节点及 MCP，再使用系统卸载程序。手动安装的静态版只移除对应二进制。用户配置和审计独立保留。
