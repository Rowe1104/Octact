# 图形会话与 Helper

桌面工作台负责显示 Octact。`gui_windows`、`gui_snapshot`、`gui_capture`、`gui_act` 和 `gui_wait` 操作目标用户会话。工作台可用并不保证目标应用允许读取或输入。

- Windows 由平台适配器访问当前交互桌面。使用系统 UI Automation 读取控件与模式，过滤密码控件。语义动作不主动切换前台。真实输入要求前台目标，按物理客户区和虚拟屏幕转换点位，拖拽逐段检查目标和遮挡。窗口截图使用 PrintWindow，显示器使用可见屏幕像素，失败不自动改抓另一种来源。核对窗口 ID、进程、缩放和权限。遇到锁屏、隔离桌面或更高权限窗口时，保留平台错误。
- Linux 的 GTK/WebKit 工作台与 GUI Helper 各自独立。GUI 操作要求有效的 X11 或 Wayland 登录会话、D-Bus 和经核验的 Helper。桌面 deb 自带 Helper、Portal 模块和 X11 库，节点仅在请求时加载图形能力。目标需运行 /usr/lib/octact-desktop/octact，独立 CLI 无法启动 Helper。X11 默认拒绝，需要已有管理员授权。Wayland 截图和点位操作要求 Portal 授权及可验证的窗口映射。部署条件见[平台说明](../../platform/linux/helper/README.md)。
- Linux 宿主校验三个组件的固定路径、所有者、权限和构建摘要，经继承的通道核对启动 nonce、实例、代次、角色和 hello。握手失败时不可继续发送操作。无显示返回 ERR_HEADLESS_DISPLAY，检测到桌面但缺少可信 Helper 返回 ERR_UNAVAILABLE，X11 未授权或 Wayland 映射缺失返回 ERR_OS_PERMISSION_REQUIRED。
- 优先按窗口 ID 定位。标题包含匹配可能命中多个窗口。输入前再核对目标，操作后重读控件树或截图验证结果。截图和输入内容均可能含敏感数据。
