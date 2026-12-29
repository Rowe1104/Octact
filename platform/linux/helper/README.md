# Linux 桌面图形组件

正式 Linux 桌面 deb 提供完整工作台和 Computer Use 组件。使用 [安装指南](../../../docs/install.md) 中的 apt 命令安装本机架构的桌面包即可。无需再编译或手工部署 Helper，也无需安装客户端 Skills。图形调用在目标用户的有效登录会话内执行，不能以 root 运行。

| 文件 | 权限 | 调用时机 |
| --- | --- | --- |
| /usr/lib/octact-desktop/octact | 0755 | 桌面版节点，唯一受信父进程路径 |
| /usr/libexec/octact/gui-helper | 0755 | 目标节点首次请求图形能力时启动，使用系统 Python 3 隔离模式 |
| /usr/libexec/octact/portal.py | 0644 | Wayland 单窗口授权和捕获 |
| /usr/libexec/octact/x11.so | 0644 | X11 原生窗口截图和点位输入 |

文件和所有上级目录由 root 持有，不允许组或其他用户写入，不接受链接。打包时把三个组件的 SHA-256 分别链接到桌面节点。启动时逐一核对，再通过继承的私有描述符完成[握手](../../../docs/architecture/gui-helper.md)。组件缺失、摘要不符或安装路径变化时停止调用。更新后应重新启动节点再验证。CLI 独立包没有这些组件和摘要。

工作台和 Helper 共用 GTK 4 的系统依赖，各自运行在不同进程。Helper 通过 logind 核对活动用户、会话类型和锁屏状态，需要 XDG_SESSION_ID、会话 D-Bus 和有效的 DISPLAY 或 WAYLAND_DISPLAY。AT-SPI 提供窗口及控件，应用自身可能不暴露可用控件。当前仅接受缩放系数为 1 的显示器。

默认拒绝 X11。本机管理员在 /etc/octact/gui.json 设置 x11 为 true 后才允许该后端。Wayland 不会退回 X11。X11 需要 AT-SPI 可读窗口 ID、可核验进程身份、前台归属、空闲检测和 XShm。未支持的按键、分数缩放、OCR 或不具备可靠目标绑定的操作明确拒绝。Wayland 只接受 Portal 授权的单窗口源。必须有可信合成器提供可与 AT-SPI 窗口核验的 mapping_id，否则拒绝捕获与指针注入。标准后端不保证此能力。

只有用户明确同意、管理员配置 remember 为 true 且后端版本支持时才启用令牌持久化。ScreenCast 与 RemoteDesktop 分开按 UID 存入 Secret Service。恢复前取出并删除旧令牌，成功后仅保存新返回值。拒绝、撤销、令牌失效或后端要求交互时返回权限错误，下次由用户显式重新授权。禁止写日志、通过命令行传递或在失败后改走其他后端。

发布前验收按 headless、X11、Wayland 分别检查会话、锁屏、语义读取、授权取消、重启恢复、失权和隔离窗口点击。分别检查核心 ELF 无动态节、桌面包缺失时非 GUI 方法仍可用。
