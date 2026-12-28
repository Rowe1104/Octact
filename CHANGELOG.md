# Octact 变更记录

## v0.3.0

**Unreleased · 尚未发布**

- 工作台精简为主机、MCP & Skills、审计日志三页。打开桌面即启动节点，关闭窗口时停止服务。无头环境使用 `octact serve`。
- 协议升级到 v2。可用连接码添加多台主机，按别名执行命令、跨机传输文件和查看日志。连接码含访问密钥，请妥善保管。旧版邀请和授权流程不再适用。
- 提供 22 个 MCP 工具、3 项资源（含主机模板）、3 项提示词和 5 个内置 Skills。`octact setup` 可检测客户端、安装和移除接入。
- Windows 和 Linux 均提供 amd64、arm64 便携包与桌面一体包，共用一份版本和校验表。升级前备份实例与客户端配置，详见[升级与回滚](docs/development/updates.md)。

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
