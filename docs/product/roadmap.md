# Octact 产品与验收路线图

v1 本地集成版已接入 24 个业务 RPC 和 15 个 MCP 工具，已验证六目标编译、Windows 回环与双机私网同步。生产隔离执行助手、跨系统互连、原生桌面和安装仍待验收，详见[实例指南](../development/runtime.md)。下表列出验收条件，长会话仍须满足 M1.6 的完整要求。

开发、测试与现场联调使用同一节点软件。目标包括经局域网或 EasyTier / Tailscale / WireGuard 私网在开发机和工控机间差量部署、保留数据库与现场配置、读取日志，按需做跨系统桌面验证，在 ARM64 无桌面板卡上运行非 GUI 服务。CLI 与单一 MCP 入口按显式目标路由。无公网穿透、中继、云账号、实时 WebRTC 视频或特定业务耦合。基础是单向授权与被控端裁决。

## Phase 1 纵向交付

每行须同时满足产出、正反例、证据与依赖。按 [契约](../architecture/protocol-and-mcp.md)、[接口表](../architecture/interfaces.md)和[开发门禁](../development/guidelines.md)验收。M1.2、M1.3 可用冻结的接口独立验证，策略闭环前仅限隔离测试。每一项合入前记录实际平台与未验风险，失败即未完成。

| 任务 | 依赖与并行 | 产出与正向测试 | 反例与完成证据 |
| --- | --- | --- | --- |
| M1.1 工程与契约 | 无。协议、构建、测试夹具可并行 | 固定编译器和依赖，建立平台启动器、核心接口、版本与 JSON 编解码器。以有效向量往返并输出基线构建记录 | 无效向量、错码、超限、乱码和越层依赖须失败。提交可重复的正式契约测试和依赖清单 |
| M1.2 配对传输 | M1.1。身份库与流管理并行，使用假时钟和策略桩 | 双节点回环签发、两端核验、单向落库、重连 mTLS、hello、并发数据流与受压取消。留握手与流序列脱敏证据 | 伪 pin、过期、并发消费、未配对调用、反向访问、吊销复用和乱序错绑均被拒绝。验证首流 1 与断链回收 |
| M1.3 策略与 IPC | M1.1 后可做本地，出入站合验依赖 M1.2 | A 端点、B/C 消息桩、三端独立常驻提示和急停入口、策略加载、审计、暂停恢复、去重和 node.status / doctor / request_status。local 与双端同用例对照 | 默认无监听、错用户、双启动、越权、停机重启、同键异参、审计失败均可观测。提供拒绝码、端口与仅一次执行计数 |
| M1.4 执行、差量与日志 | M1.2 + M1.3。三类 Provider 分开实现 | exec.run 测 argv 与中文输出，sync.manifest/apply 测增量、空目录、逐文件 MATCH 与额外项保留，log.tail 测过滤、跟随与撤销。附文件树和摘要对照 | 输出超限、非零退出、换链、跨卷、锁占、受保护文件、提交中断、回滚失败、日志轮转。确认未决可查且绝无盲重放 |
| M1.5 首版入口与六目标 CI | 客户端和矩阵可从 M1.1 起并行，端到端依赖 M1.4 | [本机管理](../architecture/local-admin.md)含 identity/inspect/serve/invite/pair/pending/approve/reject/peers/grant/revoke/forget/pause/resume/policy，hosts、status、doctor、request-status、exec、sync manifest/apply、log tail、mcp。验证下列七工具和 JSON 退出码 | 错 host、无权限、畸形 stdio、输出混入日志、取消与工具失败均可识别。附六构建任务、回环测试和实际客户端记录 |
| M1.6 长会话 | M1.5。进程/PTY 与隧道并行 | process.list/launch/kill，pty.open/write/read/resize/close，tunnel.open/list/close，配套 CLI 与 process_manage、pty_manage、tunnel_manage | 错属主、过期游标、非允许目标、断网、急停、注销。提交进程树、端口、句柄释放与重连不复活证据 |

M1.5 的七工具为 host_list、host_status、host_doctor、request_status、exec_run、sync_delta、log_tail。配对和恢复留在本机管理面。M1.6 扩展后才做 Phase 1 出口验收。

### Phase 1 出口

- 六个 Go 目标编译成功，Linux 依赖审查和 Ubuntu/Debian amd64、arm64 纯终端启动另验。经 EasyTier 实测 Windows ↔ Linux、Windows ↔ macOS、Linux ↔ macOS 三组两两互连，六个方向分别完成单向配对和吊销，每方向独立授权。记录 OS、架构、路由、RTT、吞吐与冷暖状态。
- 每方向从签发邀请至双方核验、授权落库及首次 status 成功须在 3 分钟内完成。经上述网络增量热更 2 MB 文件须 <3 秒且逐文件 SHA-256 全部 MATCH。记录从 manifest 到复核的首轮与连续 10 次耗时、网络实况和失败样本，禁止仅以预热、回环或更快内网结果替代。越界与数据库覆盖分别 ERR_POLICY_PATH_DENIED、ERR_PATH_PROTECTED，目标保持原样。
- M1.3 起[桌面入站门禁](../architecture/overview.md#phase-1-安全提示)必须通过。分别实测无 WebView、提示进程崩溃、急停入口断开和主业务满载。无可验证常驻指示或无独立急停时禁止入站。登录中途出现桌面须先暂停。纯终端服务器验证独立 stop。M1.5 做逐设备授权编辑和吊销，两台已授权设备仅收紧其中一台，验证旧租约断开、另一台不变及反向权限仍为空。
- M1.5 随 CLI 提供 SKILL.md，含目标核对、权限询问、只读优先、UTF-8、退出码、失败回查和暂停处置。使用无 MCP 的客户端在隔离环境按该文件完成 status、log、授权后 exec 与 sync，复测超时不重发和越权拒绝。M1.6 扩充进程、PTY 与隧道说明。
- M1.6 满足原 stop_process 需求。先查受管进程与归属，另经用户授权执行 process.kill，确认确已退出后重新取 manifest 才能 sync.apply。停进程与同步各用独立 request_id 和权限。验证停机失败时不部署、同步失败只回滚文件且告知进程仍停，不隐式终止、提权或重启。
- 多私网端点按近期成功与连通时延优选，核验身份不符立即终止。实测候选不可达、指纹变化和系统代理配置。日志按 BOM 或严格 UTF-8 自动辨识，无法可靠判定要求显式编码。执行程序白名单之外，M1.4 还须验证本机危险命令拒绝规则，不能替代账号隔离。
- Claude Code、Cursor、Antigravity 按实际版本分别验证一个 stdio 服务切换两台主机。可用性、交叉编译、真机运行、签名打包分别报告。

## Phase 2 桌面操作与原生急停

依赖 Phase 1。Windows 与 macOS Helper、B/C 真链路和完整托盘并行。在 M1.3 独立急停基础上接入系统托盘。交付窗口、语义树、等待、操作、显式 OCR 与 JPEG，增加 ui_windows、ui_snapshot、ui_ocr、ui_act、ui_capture。以下逐项阻断阶段验收。

1. 实测 Win32/WPF、Qt、Electron/浏览器和自绘窗口。macOS 控 Windows 150% 双屏、Windows 控 macOS Retina 2x 均点击无偏移，Primary 映射正确。按[会话矩阵](../architecture/overview.md)验证锁屏、RDP、UIPI、TCC 缺失与撤销，核对实际错误码和零越权动作。
2. 各类验收窗口默认 JPEG（长边 1280 px、质量 78）每张 ≤200 KB，写操作默认不附图。记录像素、质量、字节与可读性。超标判失败，不得自动降质、截断或以 4 MiB 传输上限代替。
3. 单击托盘急停后 **100 ms 内阻断所有入站输入并写入审计记录**。用同机单调时钟记录点击、闭锁、队列作废与审计落盘，空闲与并发负载分别实测。任一超时、漏记或闭锁后新派发均失败。审计异常仍须先停机，后续进程清理耗时单列，已发生的外部动作不保证撤销。
4. 交付[受管交互桌面启动](../architecture/interfaces.md#交互桌面程序启动)，Windows 与 macOS 互为控制端拉起已准许的测试 GUI，验证目标登录用户、会话和窗口可见性。另测错用户、锁屏、会话重建、撤权和急停，不在服务桌面或其他会话重试。

## Phase 3 Linux 桌面与分发

依赖 Phase 2 接口。以下均为计划内交付。

- Ubuntu X11 与 Wayland 分别跑通 ui_snapshot、ui_act、ui_capture。验 AT-SPI2、XShm、XTest、Portal、PipeWire、跨系统交互程序启动与纯终端包隔离。后端支持持久化且用户同意时验证重启复用 Restore Token 免重复弹窗。后端不支持、失效、撤权或仍要求确认时明确提示重新授权，记录受限项，不能把拒绝或切换后端计为恢复成功。
- 完整控制台提供逐设备授权编辑和全量本机审计检索。以跨轮转文件、不同主体及相同时间戳事件验证按 UTC 区间、方向、匿名主体、方法、request_id 和结果交叉过滤、稳定分页、脱敏导出、留存边界和无越权读取。编辑两台入站授权分别实测增减权、世代冲突、吊销及独立出站表。按[设计规范](../design/ui-style.md)实拍三端高分辨率深浅主题、异常与键盘操作。
- 交付 [octact integrate](../architecture/interfaces.md#接入与撤回)，五种客户端逐项验证预览、授权自动写入、重复调用、启动 stdio、拒绝、并发冲突与撤回。不得覆盖用户其他设置，未经授权、缺客户端或不支持的版本须记录未验范围。同步更新 SKILL.md。浏览器 DOM 插件仍属远期可选。
- GitHub Actions 对三系统 amd64/arm64 六目标自动构建、签名与打包（MSI、Universal DMG、DEB/RPM）。每项有独立授权及受控凭据后才能签发或发布。验证干净安装、升级、卸载、回滚、包签名及无孤儿进程、残留防火墙规则。
