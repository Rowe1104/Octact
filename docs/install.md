# 安装与首次连接

从 [Octact Releases](https://github.com/Rowe1104/Octact/releases) 选定一个稳定版本，按[文件名表](../README.md#选择下载包)下载本机包和同页 `SHA256SUMS`。Windows 在系统信息查看 x64 或 ARM64，Linux 用 `uname -m` 区分 x86_64 与 aarch64。

## 校验与解压

在空目录核对下载的文件。示例选用 v0.3.0，实际名称要与发布页一致。

```powershell
$file = 'Octact-desktop-v0.3.0-windows-amd64.zip'
$hash = (Get-FileHash -Algorithm SHA256 -LiteralPath $file).Hash.ToLowerInvariant()
if ((Get-Content SHA256SUMS) -cnotcontains "$hash  $file") { throw 'SHA256 mismatch' }
Expand-Archive -LiteralPath $file -DestinationPath .\octact-0.3.0
```

```sh
file=octact_v0.3.0_linux_amd64.tar.gz
grep -F "  $file" SHA256SUMS | sha256sum -c - &&
  mkdir octact-0.3.0 && tar -xzf "$file" -C octact-0.3.0
```

摘要不匹配或系统提示来源异常时先停下核对。保留完整目录结构。使用专用普通账户，避免将程序装进共享可写位置。

## 启动

- Windows 桌面需要 WebView2 Runtime。进入解压后的 Octact 目录，启动 `Octact.exe`。命令行使用 `.\octact-cli.exe`。以下命令中的 `octact` 在 Windows 上均替换为 `.\octact-cli.exe`。保留桌面包的两个程序与 `resources` 文件夹，说明、许可和版本信息分别见其 `docs`、`licenses` 和 `metadata` 子目录。升级请先读[旧版路径变更](development/updates.md)。
- Linux 桌面需要图形会话、`/usr/bin/python3`、PyGObject、GTK 4 和 WebKitGTK 6。Ubuntu 可安装 `python3-gi gir1.2-gtk-4.0 gir1.2-webkit-6.0`，在 Octact 目录运行 `./octact desktop`。
- 无头机用 `./octact serve` 或 `.\octact-cli.exe serve`。在同一账户另开终端，运行 `octact version` 和 `octact hosts code`。命令示例假设已设置 PATH，否则写完整路径。

首次启动会生成身份和密钥，默认在 `0.0.0.0:7680` 上监听并启用 EasyTier。只允许可信网络访问，避免将端口转发到公网。一个配置目录只运行一个节点。按[桌面指南](desktop.md)添加主机后，用 `octact status 别名` 核对身份和系统信息。

## 排障

| 现象 | 检查 |
| --- | --- |
| 启动失败或端口被占 | 检查是否已有桌面或 serve 进程、监听地址冲突和配置目录权限 |
| `ERR_NODE_UNREACHABLE` | 确认节点运行、账户与 `OCTACT_HOME` 一致，再核对目标地址和[跨网条件](easytier.md) |
| `ERR_AUTH` | 通过可信渠道重新确认指纹和最新连接码，拒绝来源不明的替换 |
| 图形功能不可用 | 检查登录会话和[平台组件](architecture/gui-helper.md)，无头主机先用文件和命令工具 |
| 客户端找不到工具 | 检查 `octact setup --list`、可执行路径及客户端重载结果 |

卸载前按[CLI 示例](cli/SKILL.md)撤回不再需要的集成，退出窗口或停止服务后移除安装目录。用户配置和审计独立保留。
