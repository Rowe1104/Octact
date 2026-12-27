# Octact 桌面版 {tag}

在工作台左栏粘贴邀请，连接另一台主机。在右栏选择局域网或跨网，生成邀请分享本机。双方通过独立渠道逐一核对完整指纹，主机批准后才授予本轮只读访问。邀请 5 分钟内有效，只能使用一次。急停可用窗口中的红色按钮或 Alt+Shift+S，恢复不会续接已中断的授权。

## 下载与启动

请下载本页与本机架构一致的桌面压缩包及 SHA256SUMS，核对 GitHub 不可变发布标记和文件 SHA-256，再完整解压到本人独占的新目录。

| 平台 | 启动入口 | 依赖 |
| --- | --- | --- |
| Windows 10/11 x64 | OctactDesktop.exe | WebView2 Evergreen x64 和当前交互桌面 |
| macOS 13 及以上，Intel 或 Apple 芯片 | Octact.app | 当前用户图形会话 |
| Linux x64 或 ARM64 | Octact.desktop | Python 3、PyGObject、GTK 4、WebKitGTK 6 |

Windows ARM64 桌面版仍待实机验收。需要 CLI、Daemon 或 MCP 的用户可选[六平台便携版](https://github.com/Rowe1104/Octact/releases/tag/{tag})，其中包括 Windows ARM64。

Windows 与 Linux 应用未提供发行签名，macOS 使用 ad hoc 签名，未提供 Developer ID 签名或公证。请勿绕过系统安全提示。源码包 Octact-source-{tag}.zip 包含 Octact、EasyTier 两个上游提交和重建说明。

## 使用前请阅读

- 默认关闭入站，局域网为默认连接方式。跨网须双方同意使用第三方 EasyTier 共享节点和 STUN，连接可能经中继，服务方可见公网地址和连接时间等信息。禁用外联时只使用局域网。
- 首次使用前请阅读[桌面指南](https://github.com/Rowe1104/Octact/blob/desktop-{tag}/docs/desktop.md)和[临时私网与组件重建指南](https://github.com/Rowe1104/Octact/blob/desktop-{tag}/docs/easytier.md)。受限模式仅支持出站。Windows 开启入站前请核实急停响应和审计落盘时间。
- 保留原安装、密钥和实例备份。桌面版单独下载并分目录解压，请勿使用便携升级命令覆盖。切换版本前暂停访问并停止相关进程，退回时恢复配套程序和状态。
- 无生产隔离执行助手。托管环境测试无法覆盖所有设备的系统授权、桌面会话和跨机通信。若系统无法验证应用，请停止启动并核对来源，不要关闭系统防护。
