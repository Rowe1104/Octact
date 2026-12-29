# 安装与首次连接

从 [Octact Releases](https://github.com/Rowe1104/Octact/releases) 选定一个稳定版本，按[文件名表](../README.md#选择下载包)下载本机包和同页 `SHA256SUMS`。Windows 在系统信息查看 x64 或 ARM64，Linux 用 `uname -m` 区分 x86_64 与 aarch64。

## 安装与卸载

下载同一 Release 的桌面或 CLI 安装包与 SHA256SUMS，核对文件名与完整 SHA-256。Windows 使用 PowerShell 的 `Get-FileHash -Algorithm SHA256 -LiteralPath <安装包路径>`，Linux 使用 `sha256sum <安装包路径>`。摘要不符时停止安装。跨旧版目录升级前先读[升级指南](development/updates.md)。

- Windows 双击对应的 `-Setup.exe`，按当前用户安装。桌面版默认放在 `%LOCALAPPDATA%\Programs\Octact`，从开始菜单打开 Octact，或运行安装目录中的 `Octact.exe`。系统需有 WebView2 Runtime。CLI 独立版安装在 `%LOCALAPPDATA%\Programs\Octact CLI`。两版分别在系统“已安装的应用”中卸载，不写入 PATH，不安装服务。
  桌面版全新安装和覆盖安装的完成页均默认勾选“打开 Octact”和“添加桌面快捷方式”。点击“完成”后生效，卸载时移除桌面快捷方式。建议直接双击安装包。若手动提权安装且无法确认普通桌面用户身份，安装程序会跳过启动，请以普通用户从开始菜单打开。
  桌面版静默安装不会创建或覆盖桌面快捷方式。仅显式传入 `/OCTACT_RELAUNCH=1` 时，静默安装成功后才尝试以普通用户身份启动桌面版。升级前请保存工作，安装器可能关闭占用文件的进程，不自动重启 CLI。
- Debian/Ubuntu 运行 `sudo apt install ./Octact-desktop-v0.3.0-linux-amd64.deb` 或 `sudo apt install ./Octact-cli-v0.3.0-linux-amd64.deb`，请换成实际文件名。桌面版依赖 Python 3、PyGObject、GTK 4 和 WebKitGTK 6，从应用菜单打开 Octact，或运行 `/usr/lib/octact-desktop/octact desktop`。CLI 独立版在 `/usr/bin/octact`，无图形依赖。用 `sudo apt remove octact-desktop` 或 `sudo apt remove octact-cli` 分别卸载。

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

卸载前按[CLI 示例](cli/SKILL.md)撤回不再需要的集成，退出窗口或停止服务后使用系统卸载程序。用户配置和审计独立保留。
