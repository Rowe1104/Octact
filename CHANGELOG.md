# Octact 变更记录

## v0.5.0

### Upgrade from v0.4.0 / 从 v0.4.0 升级

Back up instance data and client settings. Stop Octact and MCP processes before installing the same edition and architecture. Verify SHA256SUMS. Replace static Linux binaries manually. Update both ends for OCR. Refresh optional Skills in Connect AI. Edited guides are preserved and reported as errors.

备份实例数据和客户端配置，退出 Octact 并停止 MCP 进程。选相同版型和架构，核对 SHA256SUMS 后安装。Linux 静态版需手动替换。使用 OCR 请升级两端。在「连接 AI」补装可选 Skills，修改过的指南会保留并报错。

### Highlights / 主要变化

- Read Chinese and English text in authorized windows with gui_ocr. Choose auto, basic or enhanced per call. Windows and Linux desktop packages for amd64 and arm64 include offline enhanced OCR. Standalone CLI packages omit it.
- gui_ocr 可离线读取授权窗口中的中英文，按次选 auto、basic 或 enhanced。Windows 和 Linux 的 amd64、arm64 桌面包均内置增强识别，独立 CLI 包不含增强引擎。
- Check network scope and transport on host cards, test one host’s latency and optionally trace cross-network MCP host_status calls.
- 主机卡片显示网络范围和传输协议，可单机测速查看延迟。可按需开启跨网 MCP 点名查询 host_status 的分段计时。
- Copy setup instructions or configure clients in Connect AI. Update or remove unedited v0.4.0 Skills. The workbench shows progress per action and localizes tray menus and dialogs.
- 「连接 AI」可复制提示词或直接配置客户端，支持更新或移除 v0.4.0 原版指南。工作台按操作显示等待状态，托盘和对话框跟随语言切换。

### 提交记录

- 修复与维护 · fix(setup): 识别 v0.4.0 原版电脑操作指南，支持更新和移除 ([053587d5](https://github.com/Rowe1104/Octact/commit/053587d5121560ed886c5e703a9a3e023a22cca3))
- 功能 · feat(ocr): 桌面内置离线中英文识别，支持 MCP 按次选择模式 (#36) ([2a0bf329](https://github.com/Rowe1104/Octact/commit/2a0bf32919c8eef31efb3326db455bd2d814c5dc))
- 功能 · feat(desktop): 统一四页工作台样式，新增哑光分段滑块并稳定审计表格布局 (#35) ([50c156f2](https://github.com/Rowe1104/Octact/commit/50c156f2b6233696f37ac9d065ce319cf7706c7a))
- 功能 · feat(desktop): 新增「连接 AI」双入口，统一四页工作台与客户端图标 (#34) ([355eb2b0](https://github.com/Rowe1104/Octact/commit/355eb2b02c4d0a32fccc7cbb532a6f595860b1da))
- 修复与维护 · fix(desktop): 避免工作台消息拥塞时退出，按操作显示等待反馈 (#32) ([c32f8101](https://github.com/Rowe1104/Octact/commit/c32f81017f35bcd92bff5a28fe578b0ea1ce86bf))
- 功能 · feat(desktop): 显示主机网络范围与传输协议，支持单机测速 (#30) ([addf2440](https://github.com/Rowe1104/Octact/commit/addf2440211b96598b49f2f24a3acde3daa5217e))
- 修复与维护 · fix(gui): 说明 Windows 键入拒绝原因和应用启动验证边界 (#33) ([1bb7e944](https://github.com/Rowe1104/Octact/commit/1bb7e9443da557c2540c1e5f49c6d91ec3f61b86))
- 修复与维护 · perf(transport): 优化 MCP 跨网首次点名并增加分段计时 (#31) ([df0f824a](https://github.com/Rowe1104/Octact/commit/df0f824a7d73d86f83d6e47f227f0cf813143c11))
- 修复与维护 · fix(desktop): localize native tray, system dialogs, and AI install prompt (#29) ([3e30df30](https://github.com/Rowe1104/Octact/commit/3e30df30f472b52227dd11ee53328bcdfb177778))

## v0.4.0

### Upgrade from v0.3.0 / 从 v0.3.0 升级

**Upgrade manually.** v0.3.0 rejects the expanded asset list (`ERR_UPDATE_INVALID`). Back up instance data and client settings. Stop Octact and MCP processes. Match edition and architecture. Verify `SHA256SUMS`, then run Setup in the current Octact folder on Windows or install the Linux `.deb`. Check version, hosts and MCP paths. Protocol v2 is unchanged.

**请手动升级。** 新增 Linux 归档会让各平台 v0.3.0 更新器报 `ERR_UPDATE_INVALID`。备份实例数据和客户端配置，退出 Octact 并停止 MCP 进程。选用与原版相同的类型和架构，核对 `SHA256SUMS`。Windows 运行安装程序并沿用原目录，Linux 安装对应的 `.deb`。协议仍为 v2。重启后核对版本、主机和 MCP 路径。

### Highlights / 主要变化

- Desktop adds English and Chinese, a settings page, inbound status and improved updates. With a tray, closing hides the window by default. Quit to stop the node.
- 桌面版可切换中英文，新增设置页和入站连接提示，改进在线更新。有托盘时，默认关窗后节点继续运行，请从托盘退出。
- MCP guides desktop actions without Skills. Windows can restore windows and recheck readiness via `gui_wait`. In tests, a drag after autofocus left no stroke. Automated drawing failed. Cross-display dragging is untested.
- MCP 无需 Skills 即可引导桌面操作。Windows 支持恢复窗口和 `gui_wait` 只读复核。实测自动获焦后拖拽未落笔，自动绘制未通过，跨屏拖拽未测。
- Linux adds static CLI archives and an installer script. Windows Setup is bilingual. See the bilingual guides, issue forms and contribution guidelines.
- Linux 新增静态 CLI 归档和安装脚本。Windows 安装向导支持中英文，可选启动桌面版和创建快捷方式。双语指南已更新，新增问题模板和贡献指南。

### 提交记录

- 功能 · feat(release): add MCP Registry metadata, static Linux CLI archives and bilingual installers and notes (#24) ([72380cc0](https://github.com/Rowe1104/Octact/commit/72380cc037bfc8f46d1e33d44faeb50b0c60b238))
- 功能 · feat(desktop): add bilingual en-US/zh-CN i18n, v0.3.0 screenshots and social preview (#25) ([9393937d](https://github.com/Rowe1104/Octact/commit/9393937df3bfcc61b09e01a49746cb5aa65d491e))
- 功能 · feat(mcp): 支持独立桌面操作、Windows 窗口恢复与只读就绪复核 (#23) ([d6b821a6](https://github.com/Rowe1104/Octact/commit/d6b821a6e7d75e66871ff65b4121d99202034ca4))
- 功能 · feat(desktop): 升级圆角图标与窗口、系统托盘、安装选项、被连接状态、独立设置页并修复在线更新 (#22) ([c25d560a](https://github.com/Rowe1104/Octact/commit/c25d560a51abc90f439a69e6cf14910889f5e227))

## v0.3.0

### 安装与兼容性

Windows 和 Linux 的桌面版与独立 CLI 版现从同一发布页下载。两个系统均提供 amd64（x64）和 arm64 安装包。桌面版已含 CLI，通常只需安装一款。Windows 使用当前用户安装程序，桌面版需要 WebView2。Debian/Ubuntu 使用 `.deb`，桌面版需要 GTK 4 和 WebKitGTK 6。本版不提供 macOS 或免安装包。请先用 `SHA256SUMS` 核对下载文件。

**从 v0.2.0 升级须在两端重新建立连接。** 协议已升级到 v2，旧邀请和授权不能沿用。先停用旧节点，备份原程序、实例、密钥、审计和客户端配置，再安装到空的新目录。旧更新器不能原地升级。Windows 的 `Octact.exe` 打开桌面，请将脚本和 MCP 客户端指向新目录中的 `octact-cli.exe`，保留 `mcp` 参数。回退时恢复配套的旧程序、状态与客户端路径。详见[升级与回滚](https://github.com/Rowe1104/Octact/blob/v0.3.0/docs/development/updates.md)。

### 多主机操作

- 工作台集中管理主机、MCP 与 Skills、审计日志。打开桌面即启动节点，关窗停止本次启动的节点。无头环境使用 `octact serve`，Windows 使用 `.\octact-cli.exe serve`。
- 通过连接码添加主机后，可按别名执行命令、查看日志、传输文件和操作图形会话。提供 22 个 MCP 工具、2 项资源、1 个资源模板、3 项提示词和 5 个内置 Skills。
- 节点可协商 QUIC 直连，按传输方向和网络状况选择路径。两端支持增量协议时，单跳文件传输可在校验数据块后断点续传、复用已有数据并自适应调整速度。目录合并保留无关文件。

**请仅向可信设备分享连接码。** 桌面首次启动默认监听 `0.0.0.0:7680` 并启用 EasyTier。持码者可按节点运行账户的权限操作主机，本版不提供逐操作审批或急停条。请限制网络访问，避免将端口暴露到公网。删除主机仅移除本机记录，撤销旧码须在签发端重置访问密钥。

### 提交记录

- 功能 · feat(transfer): add verified resume, incremental sync and adaptive pacing (#18) ([d3b6bf31](https://github.com/Rowe1104/Octact/commit/d3b6bf31069be31392134647bc8d250a6c1b6f12))
- 修复与维护 · fix(localapi): close unused connections before draining handlers ([ad8e022c](https://github.com/Rowe1104/Octact/commit/ad8e022c428fa0d7a0739f6d9d98e7587596781d))
- 功能 · feat(desktop): 全面优化客户端四批 UI 交互与跨平台原生外壳 (#16) ([e2a662de](https://github.com/Rowe1104/Octact/commit/e2a662de894e519c62e3280c3dbc8e725b87da26))
- 修复与维护 · fix(transport): keep cold mesh routes live and negotiate QUIC on first contact ([2d14b227](https://github.com/Rowe1104/Octact/commit/2d14b227c0d97d460a6ddda8d244432fd5c743f5))
- 功能 · feat(transport): discover shared private links and verify reverse QUIC streams ([1cf25bd0](https://github.com/Rowe1104/Octact/commit/1cf25bd0272cf8542bd1bb8ab6c87c079cbdcbfa))
- 功能 · feat(transport): negotiate authenticated QUIC and resumable file blocks ([011c1303](https://github.com/Rowe1104/Octact/commit/011c1303c2ef56a5eee562792ad83fe89fa81b47))
- 修复与维护 · fix(node): reserve route exploration for bounded read-only status probes ([0baa9515](https://github.com/Rowe1104/Octact/commit/0baa951541c4b18f4ea48a9434ea28626b4dbc8f))
- 功能 · feat(node): adapt authenticated peer routes by traffic direction without replay ([a39f26c8](https://github.com/Rowe1104/Octact/commit/a39f26c8f693c98d44a31f780c3256d87502e068))
- 功能 · feat(transport): refresh idle meshes and resolve relay names on reconnect ([e5395055](https://github.com/Rowe1104/Octact/commit/e53950556d1bd5cabdd83f287b97e4a851d90b6a))
- 修复与维护 · fix(transfer): keep GET idle protection through request half-close ([b5f66a43](https://github.com/Rowe1104/Octact/commit/b5f66a4350c1ac814b5ee3ee92f0723ad8809fee))
- 修复与维护 · fix(mesh): preserve shared client streams when another dial fails ([36de69ca](https://github.com/Rowe1104/Octact/commit/36de69ca3cf613d4cc0d8e2c553e4eb89818734c))
- 修复与维护 · fix(transport): cancel abandoned peer dials and end the idle watch at EOF ([2dad89e3](https://github.com/Rowe1104/Octact/commit/2dad89e3e983096e616def8c8135ea8f9007ae62))
- 修复与维护 · fix(mesh): reuse the starting primary and restore default route selection ([ebdbb2d7](https://github.com/Rowe1104/Octact/commit/ebdbb2d756796aa167b2ec938adf78ae7776898d))
- 修复与维护 · fix(transfer): restore backups over read-only publications on rollback ([3cee5d6e](https://github.com/Rowe1104/Octact/commit/3cee5d6ef66eaa52ea2adfae3da5e168fa380877))
- 修复与维护 · fix(transport): prefer low-latency mesh routes and bound stalled file streams ([b5f9cad2](https://github.com/Rowe1104/Octact/commit/b5f9cad24fc5cf984705c3c37993ca4a12fb1b87))
- 修复与维护 · fix(transfer): stage and verify complete archives before replacing files ([75846fff](https://github.com/Rowe1104/Octact/commit/75846fff85af2dba7010ec4fb001f7e72cb4fe6d))
- 功能 · feat(release): ship per-user Windows Setup and native Debian installers ([c1cd21b3](https://github.com/Rowe1104/Octact/commit/c1cd21b3929e88e4c02426b009d8895da22e92c9))
- 功能 · feat(windows): separate desktop and CLI entry points and organize resources ([e35bc836](https://github.com/Rowe1104/Octact/commit/e35bc836012f7df87b7f9f89c77095d4245647da))
- 修复与维护 · fix(config): isolate Windows v2 state from legacy default installs ([5f24408c](https://github.com/Rowe1104/Octact/commit/5f24408c3c74e9ee3cda39d08d24808c53670f80))
- 修复与维护 · fix(core): resolve remaining PR #13 review findings across Windows PTY job cleanup, fs\_read/log\_tail, shutdown guards, symlink src, Linux MemAvailable, and MCP instance-dir ([1637c23e](https://github.com/Rowe1104/Octact/commit/1637c23e77d0fe62a8c05f8f5aa50711d3d55368))
- 修复与维护 · fix(platform): drain managed process pipes before Done and set nonblock UDS socketpair in test ([be8d5384](https://github.com/Rowe1104/Octact/commit/be8d5384d99ac66487654b7472778daae804d446))
- 修复与维护 · fix(core): address PR #13 round-2 review findings for symlink ancestors, fs\_write perms, linux gui-helper block\_ms, and process\_list errors ([e2fb2de5](https://github.com/Rowe1104/Octact/commit/e2fb2de5d174da221517c0a2f769059aeb3f5260))
- 修复与维护 · fix(node): make TestStreamableHTTP audit ordering deterministic and flush inbound peer audit before response ([e031c615](https://github.com/Rowe1104/Octact/commit/e031c615b69aed0d9cbe2bcc6159e6b3d261f500))
- 修复与维护 · fix(core): resolve PR #13 review findings across fs transfer, linux process cleanup, PTY UTF-8, cwd exec, and mesh concurrency ([9b65a365](https://github.com/Rowe1104/Octact/commit/9b65a3655af32945d3472a6e0430bc4692f8e831))
- 修复与维护 · fix(desktop): probe hosts through authenticated MCP and correct demo audit ([ba0d5853](https://github.com/Rowe1104/Octact/commit/ba0d5853aa366c4abd092c5f379c22dd8eb0c9dd))
- 修复与维护 · fix(audit): describe setup and MCP actions without exposing payloads ([21562ade](https://github.com/Rowe1104/Octact/commit/21562ade807ca52a78c8202e030a25748da7b108))
- 修复与维护 · fix(desktop): validate every setup result against the Wave 2A contract ([f18292da](https://github.com/Rowe1104/Octact/commit/f18292da964dd3007734c492cd6d2dcf022bfcf1))
- 功能 · feat(desktop): rebuild the three-page console on the v2 loopback bridge ([ed8792ad](https://github.com/Rowe1104/Octact/commit/ed8792adf63dc4008aeaa12e377c116c5e2b88d4))
- 功能 · feat(mcp): integrate v2 tools, resources, prompts and offline skill setup ([1b545a0e](https://github.com/Rowe1104/Octact/commit/1b545a0edd24f74e33ae4da9220e5badcff45fc4))
- 功能 · feat(core): simplify to v2 multi-host peer engine with LAN+EasyTier mesh and full Win/Linux capabilities ([600495f6](https://github.com/Rowe1104/Octact/commit/600495f6552540bdcd11d8b3fe19564c9a0e4f3c))
- 功能 · feat(inventory): add certificate-pinned status, private local API and terminal audit events ([97f1c848](https://github.com/Rowe1104/Octact/commit/97f1c848460b3acb378c61fff617aa7b84145fc3))
- 修复与维护 · fix(ci): 使用作业临时目录修复嵌套 Go 缓存保存路径丢失 ([2ba9d890](https://github.com/Rowe1104/Octact/commit/2ba9d890b9778310a7f1b2fddcfbea849ae2d0f4))
- 修复与维护 · fix(ci): 按完整尝试核验补跑，隔离文档分类与候选工件并只读复用主干缓存 ([33abef99](https://github.com/Rowe1104/Octact/commit/33abef9979022a3f2c6412dd314d507ea045f59d))

## v0.2.0

**[下载双栏桌面版 v0.2.0](https://github.com/Rowe1104/Octact/releases/tag/desktop-v0.2.0)**

左栏粘贴邀请连接主机，右栏生成邀请分享本机。Windows 提供 x64，macOS 与 Linux 提供 x64 和 ARM64。Windows ARM64 桌面版仍待实机验收。

此页的六个便携包提供命令行、用户态 Daemon 和 stdio MCP，包含 Windows ARM64。包内网页仅供离线预览。安装前核对本页的 SHA256SUMS 和目标架构。

### 邀请和授权

独立桌面版默认使用局域网。单次邀请有效期为 5 分钟，双方核对完整指纹、主机批准后仅本轮只读。选择跨网需要双方确认使用第三方 EasyTier 公共节点和 STUN，连接可能经中继，服务方可见网络地址等元数据。急停后不会自动恢复本轮授权。工作台可复制 AI 安装提示词，不会自动修改客户端配置。

### 升级与回退

先暂停访问，停止相关进程，备份密钥、实例和原安装。已有便携版可运行 `octact update check` 核对版本，再按[更新指南](https://github.com/Rowe1104/Octact/blob/v0.2.0/docs/development/updates.md)确认安装并保留回滚回执。桌面版须另选空目录完整解压，不能与便携版交叉覆盖。跨版本迁移前保留原状态，退回时恢复配套程序和状态。

### 使用限制

默认关闭入站。Windows 开启入站前须按[运行指南](https://github.com/Rowe1104/Octact/blob/v0.2.0/docs/development/runtime.md#stop-storage)实测急停和审计落盘。受限会话保持仅出站。尚无生产隔离执行助手，命令执行、进程启动及 PTY 等能力仍受限。便携包未提供系统安装器、平台签名或 macOS 公证。

### 提交记录

- 修复与维护 · fix(desktop): 显示配对阶段并在急停期间暂停审计查询 ([b5917620](https://github.com/Rowe1104/Octact/commit/b59176204d56c7ac8ae2758f6c3254848b9888e4))
- 修复与维护 · fix(desktop): 保证弹窗急停对比度并保留会话错误提示 ([ed6af36d](https://github.com/Rowe1104/Octact/commit/ed6af36dbae14db732da9a1f9abce492552a561f))
- 修复与维护 · fix(desktop): 原生包剔除演示分支并统一指纹摘要上限 ([0f1cde2d](https://github.com/Rowe1104/Octact/commit/0f1cde2dbe3c54aba1eaf4be465918f613c24b95))
- 功能 · feat(desktop): 重构连接与分享工作台并接入可信会话和 AI 提示词 ([5e78c23b](https://github.com/Rowe1104/Octact/commit/5e78c23b9f02b48b8ce1fcd88a3b6b979578ea66))
- 修复与维护 · fix(windows): 在托盘注册期间处理急停并核验原生 Shell 上下文 ([113bc5a4](https://github.com/Rowe1104/Octact/commit/113bc5a40fc5e87dc9d1e6c7c5f249bb9f8e5cee))
- 功能 · feat(desktop): 支持局域网与内嵌 EasyTier 的单次只读邀请 ([ddc1f286](https://github.com/Rowe1104/Octact/commit/ddc1f28608ae7a7de8b0979d59eb670379404c0f))
- 修复与维护 · fix(desktop): 保持 macOS 窄窗口品牌单行并规范系统名称显示 ([9805df4c](https://github.com/Rowe1104/Octact/commit/9805df4cfc8fd45f15bebd7e5b9788cd25872ee8))
- 修复与维护 · fix(desktop): 隔离 Windows 打包资源并同步原生提示条注册 ([bd7ed3c1](https://github.com/Rowe1104/Octact/commit/bd7ed3c11935693df8d269caf15be92dbf4dfebd))
- 修复与维护 · fix(desktop): 分离 macOS 截图启动阶段并独立验证 Windows 托盘注册 ([c73cdf7d](https://github.com/Rowe1104/Octact/commit/c73cdf7d856bd2384f196c9fecdf7d4d811e6f9f))
- 修复与维护 · fix(windows): 接收托盘版本协商前已入队的急停点击 ([cbe82850](https://github.com/Rowe1104/Octact/commit/cbe82850ea1727aed88419af2de803c69fc03bbc))
- 修复与维护 · fix(desktop): 初始化 macOS 截图进程并校验 Windows 托盘注册 ([ef504b58](https://github.com/Rowe1104/Octact/commit/ef504b580bd07800ba9921c801532c0b0e2ba7f5))
- 修复与维护 · fix(desktop): 修复 macOS 登录态校验和原生窗口启动诊断 ([73d7eafb](https://github.com/Rowe1104/Octact/commit/73d7eafbc79056c02f7fdf7b6579fb5f7a4fbf2c))
- 修复与维护 · fix(ci): 修复三端桌面原生启动与受控进程清理 ([e388e982](https://github.com/Rowe1104/Octact/commit/e388e98285be8a2c57b0cb47910a2d11f5046450))
- 修复与维护 · fix(desktop): 修复 Linux 退出异常并补齐原生窗口与竞态验收 ([41aedbd5](https://github.com/Rowe1104/Octact/commit/41aedbd524e576c222e106cef8ea93d366f8f3cf))
- 修复与维护 · fix(desktop): 统一真实状态回读并闭锁受限会话，验证 Unix 整包入口 ([b10d605f](https://github.com/Rowe1104/Octact/commit/b10d605f0c2d3614965603094528757b156ccc69))
- 修复与维护 · fix(windows): 管理管道繁忙时在发送前短暂等待可用连接 ([f13db7d0](https://github.com/Rowe1104/Octact/commit/f13db7d0d84ca788e670d27826c4d412f34e7a81))
- 修复与维护 · fix(desktop): 消除确认框关闭后的标题残影并减少急停条重绘 ([d2b2083f](https://github.com/Rowe1104/Octact/commit/d2b2083fef53671d6300aefeabd265bfe64fca32))
- 功能 · feat(desktop): 将三端无边框窗口与工作台顶栏整合 ([1b11bd1e](https://github.com/Rowe1104/Octact/commit/1b11bd1e139cc005b2ef44ac577b9b76332c8ecc))
- 修复与维护 · fix(desktop): 仅在申请变化时刷新待批详情并保留命令行入口 ([7e8b896d](https://github.com/Rowe1104/Octact/commit/7e8b896d24681b453051df0ef595fe45fffc46ad))
- 功能 · feat(desktop): 接入三端原生工作台、单向授权与独立急停并构建桌面包 ([3ad28288](https://github.com/Rowe1104/Octact/commit/3ad282885ceb87dfd395c585dc7ad3792efd4ad8))

## v0.1.0

### 首个便携版

- Windows、Linux 和 macOS 各提供 amd64、arm64 两种构建。同一程序提供命令行客户端、前台用户态 Daemon 和 stdio MCP 桥。
- 支持私网直连、单向配对、逐设备授权、暂停和审计。入站默认关闭，跨网段需自行准备可达的私网。
- 提供节点诊断、文件同步、日志、进程、终端、转发和 GUI 等 24 个 RPC 入口及 15 个 MCP 工具。实际能力取决于本机策略、会话和平台实现。

### 在线升级

在本机便携目录运行 `octact update check` 检查官方正式版。需要升级时，先暂停访问并停止相关进程，再运行 `octact update apply`，核对说明并输入目标标签确认。Windows 也可运行 `.\octact.exe update dialog` 打开原生窗口。

仅接受官方 GitHub 不可变发布，核对平台和文件摘要。开发版只能检查，静态工作台仅展示操作指引。更新不会后台自动安装、迁移用户数据或重启服务。保留备份和回执，回滚与中断恢复见[本机更新指南](https://github.com/Rowe1104/Octact/blob/v0.1.0/docs/development/updates.md)。

### 已知限制

- Windows 急停确认可能早于审计回执落盘，部分存储在并发写入时会超时。将实例目录与解压目录分开，优先使用独立低延迟存储。开启入站前在实例所在卷[实测空闲和并发负载](https://github.com/Rowe1104/Octact/blob/v0.1.0/docs/development/runtime.md#stop-storage)，确认、拒绝和落盘均须小于 100 ms。任何一项超时都应保持入站关闭。
- 尚无生产隔离执行助手，命令执行、进程启动及 PTY 等受限操作不可用。Windows 的原生受控提示与 GUI 仍需现场验收，OCR 不可用。
- 桌面工作台附离线静态资源，浏览器演示数据只在内存中存在。便携包不含独立 WebView 宿主、Unix 特权 GUI Helper 或系统服务。Unix 图形会话不能据此开启受控入站。
- 本版未提供系统安装器、平台签名或 macOS 公证。六目标构建不能证明跨机互连、桌面权限或安装升级已在各目标机上验收。

### 安装与迁移

从官方 Release 按系统与架构下载，核对不可变发布标记和 SHA256SUMS，解压至独立目录。先运行 `octact version` 检查版本、架构和源码提交。首次使用请按[运行指南](https://github.com/Rowe1104/Octact/blob/v0.1.0/docs/development/runtime.md)单独准备受保护的实例目录和密钥。

从开发版迁移前先暂停、停止实例并备份私有状态与原程序。保留原密钥及权限，避免用新版本直接覆盖唯一数据副本。两端使用同一版本，复核策略与授权后再恢复。没有自动迁移承诺，回退时停止新版并恢复配套的程序和状态。
