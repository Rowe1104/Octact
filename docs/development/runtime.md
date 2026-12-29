# 运行边界

| 入口 | 运行条件 | 停止方式 |
| --- | --- | --- |
| 桌面 | 当前用户图形会话、完整资源和系统 WebView | 托盘菜单退出，或在直接退出模式下关闭窗口 |
| `octact serve` | 独占用户目录和监听端口，Linux 无需图形库 | Ctrl+C 或从同一实例调用 `octact v2 shutdown` |
| CLI 与本机 HTTP | 同一用户的活跃节点和运行文件 | 命令结束或节点退出 |
| `octact mcp` | 客户端提供标准输入输出，优先复用已运行节点 | 客户端关闭 stdio 进程 |

Windows 命令行和 MCP 均使用 `octact-cli.exe`，GUI 使用 `Octact.exe`。上表中的 `octact` 是 Linux 命令名。Windows 默认为 `%APPDATA%\Octact`，Linux 默认为 `$XDG_CONFIG_HOME/octact` 或 `~/.config/octact`。可用绝对路径 `OCTACT_HOME` 指定独立实例。不同实例应使用不同目录和端口。程序目录与用户数据分开，严禁共享可写状态目录。

Windows 旧版将状态保存在 `%APPDATA%\Octact\default`。当父目录中只有这个子目录，且其中有 `installed` 和 `policy.yaml` 两个普通文件时，桌面、CLI 和 MCP 共用独立的 `%LOCALAPPDATA%\Octact-v2`。新版会创建独立身份，保留旧版数据和权限。移除旧版后仍使用已初始化的独立实例。若 `%APPDATA%\Octact` 已有新版状态，则优先使用原目录，权限校验失败时停止启动。显式指定的实例目录始终优先。

`config.json` 保存访问、组网等设置，`hosts.json` 保存目标凭据，`key.pem` 与 `cert.pem` 组成身份。`node.lock` 保护写入，`runtime.json` 指向本次本机 API。`audit/` 为按日期轮转的可读记录。不要把这些文件上传到工单或源码库。

节点按启动账户的权限工作。可用的 GUI 功能取决于系统会话和平台适配器。无头主机可以使用命令、文件、终端、进程与隧道能力。运行时的连接路径由实际拨号决定，跨网可达性需要在目标网络实测。
