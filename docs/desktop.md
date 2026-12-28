# Octact 桌面指南

Windows 从开始菜单打开 Octact 或双击安装目录的 `Octact.exe`。Linux 从应用菜单启动或运行 `/usr/lib/octact-desktop/octact desktop`，需要当前用户图形会话、Python 3、PyGObject、GTK 4 和 WebKitGTK 6。命令行与桌面共用用户目录。关窗会停止由该窗口启动的节点，长时间运行的无头主机请安装 CLI 版，在 Windows 上运行 `.\octact-cli.exe serve`，在 Linux 上运行 `octact serve`。

Windows 的命令行、服务和 MCP 使用 `octact-cli.exe`。下文命令中的 `octact` 在 Windows 上替换为 `.\octact-cli.exe`。Linux 桌面版使用 `/usr/lib/octact-desktop/octact`。Windows 安装目录保留两个 EXE 和 `resources`。其中 `runtime` 存放界面和 WebView2 加载器，`skills` 存放技能，`docs` 存放说明，`licenses` 存放许可与第三方通知，`metadata` 存放提交号及软件物料清单。

## 主机

1. 在目标机复制本机连接码，通过可信渠道交给控制机。连接码含访问和组网密钥，请避开公开聊天、截图和剪贴板同步。
2. 在控制机添加主机，粘贴连接码并取一个容易辨认的别名，如 `build-linux`。重复操作可保存多台 Windows 和 Linux 主机。
3. 刷新后核对在线状态、系统、延迟与路径。先用状态查询验证访问，再交给客户端操作。反向操作需另行添加。
4. 删除主机只清除本机记录。泄露后在签发端重置访问密钥，让可信控制端重新添加。若组网密钥也泄露，所有成员同步更换。

## MCP & Skills

选择 Orca、Claude Code、Codex 或 Cursor，检查检测到的路径，安装后重载客户端。查看工具、资源、提示和五个内置 Skills。验证时先请求「列出在线主机，只读检查目标系统信息」。出现配置冲突时核对备份及客户端自己的设置，勿覆盖其他服务。

命令行等价操作为 `octact setup --list`、`octact setup --agent codex`。更换程序目录后重新核对客户端记录的可执行路径。

## 审计日志

按主机、方向、操作和时间筛选，核对概要、状态、耗时和错误码。可导出 JSONL 或 CSV。发送给他人前先移除主机名、路径和现场信息。

## 设置

核对本机名称、监听地址、EasyTier、组网名称和密钥、中继节点及主题。默认监听 `0.0.0.0:7680`，仅在可信网络开放。监听地址变更后重启并重新取码。跨网行为见同目录的 `easytier.md`。出现端口占用先确认同一账户下是否已运行其他实例。
