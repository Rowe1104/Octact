# 图形会话与 Helper

桌面工作台负责显示 Octact。`gui_windows`、`gui_snapshot`、`gui_capture`、`gui_ocr`、`gui_act` 和 `gui_wait` 操作目标用户会话。工作台可用并不保证目标应用允许读取或输入。

- Windows 由平台适配器访问当前交互桌面。使用系统 UI Automation 读取控件与模式，过滤密码控件。语义动作不主动切换前台。真实输入要求前台目标，按物理客户区和虚拟屏幕转换点位，拖拽逐段检查目标和遮挡。窗口截图使用 PrintWindow，显示器使用可见屏幕像素，失败不自动改抓另一种来源。核对窗口 ID、进程、缩放和权限。遇到锁屏、隔离桌面或更高权限窗口时，保留平台错误。
- Linux 的 GTK/WebKit 工作台与 GUI Helper 各自独立。GUI 操作要求有效的 X11 或 Wayland 登录会话、D-Bus 和经核验的 Helper。桌面 deb 自带 Helper、Portal 模块和 X11 库，节点仅在请求时加载图形能力。目标需运行 /usr/lib/octact-desktop/octact，独立 CLI 无法启动 Helper。X11 默认拒绝，需要已有管理员授权。Wayland 截图和点位操作要求 Portal 授权及可验证的窗口映射。部署条件见[平台说明](../../platform/linux/helper/README.md)。
- Linux 宿主校验三个组件的固定路径、所有者、权限和构建摘要，经继承的通道核对启动 nonce、实例、代次、角色和 hello。握手失败时不可继续发送操作。无显示返回 ERR_HEADLESS_DISPLAY，检测到桌面但缺少可信 Helper 返回 ERR_UNAVAILABLE，X11 未授权或 Wayland 映射缺失返回 ERR_OS_PERMISSION_REQUIRED。
- 优先按窗口 ID 定位。标题包含匹配可能命中多个窗口。输入前再核对目标，操作后重读控件树或截图验证结果。截图和输入内容均可能含敏感数据。

## gui_ocr

标准 Windows 与 Linux 桌面安装包内置 [PP-OCRv6 Small、ONNX Runtime CPU、字典与许可](../../platform/ocr/README.md)，随应用更新和卸载。无需单独安装、设置、联网激活或 Python 推理环境。由被控节点在本机识别，桌面安装目录内的命令行程序也带有同一资源绑定。独立 CLI 不带增强资源，Linux 无头节点保持静态，无显示时报 ERR_HEADLESS_DISPLAY。

- 先读 gui_snapshot。基础能力未知或缺失时直接使用 auto 或 enhanced，无需补装 Tesseract 或语言包。已知可用时，简单标签可显式用 basic。Windows 基础模式使用 Windows.Media.Ocr，需目标系统具备对应语言能力。Linux 基础模式使用 /usr/bin/tesseract 的 TSV 输出，需已有 Tesseract 5 和 chi_sim+eng 或 eng 数据。缺少这些可直接用 enhanced。复杂调试、小字日志、表格、混排、自绘或低对比文字优先 enhanced。默认 auto 只根据目标机能力选用，见 [协议示例](protocol-and-mcp.md#gui_ocr)。
- 保留原有会话与截图权限，Linux 仍须授权图形会话和可信 GUI Helper。目标端先在内存抓整窗再裁剪，只将授权选区的灰度像素交给引擎。不使用剪贴板，不保存画面或正文，不发给第三方。审计记录动作、耗时和状态。Windows 离屏或重绘时可能截到黑帧或残缺画面。空结果不能证明界面无字。
- 每节点同时一个请求。增强识别前检查固定目录、文件清单和编入程序的 SHA-256 绑定。校验失败即停止，不能指定程序或资源路径。首次使用通过匿名管道启动独立原生进程，空闲 30 秒、超时、取消、通信异常或节点退出时回收。增强输出整段框，不能推断段内文字的位置。OCR 不授权输入。

### 参考与取舍

[PowerToys Text Extractor](https://learn.microsoft.com/en-us/windows/powertoys/text-extractor)（[MIT](https://github.com/microsoft/PowerToys/blob/main/LICENSE)）启发了先选区再识别、检查系统语言能力的设计。Octact 由调用者明确窗口和范围，省去选区浮层和剪贴板。Windows 按 [TextAngle](https://learn.microsoft.com/en-us/uwp/api/windows.media.ocr.ocrresult.textangle) 绕中心还原词框。[Tesseract TSV](https://tesseract-ocr.github.io/tessdoc/Command-Line-Usage.html#tsv-output)（[Apache-2.0](https://github.com/tesseract-ocr/tesseract/blob/main/LICENSE)）的块、段、行、词与分数可保留定位信息。Linux 调用独立进程避免链接原生库，代价是逐次加载数据。两种引擎分词、空格、标点与阅读顺序可能不同。基础模式不附带模型或引擎。
