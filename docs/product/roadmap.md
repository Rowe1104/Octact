# Octact 产品与验收路线图

Planning & Architecture。以下全部为规划中，仓库仅有设计、契约、品牌、离线交互原型与目录骨架。无业务命令、安装包或已运行的 CI。

开发、测试与现场联调使用同一节点软件。目标包括经局域网或 EasyTier / Tailscale / WireGuard 私网在开发机和工控机间差量部署、保留数据库与现场配置、读取日志，按需做跨系统桌面验证，在 ARM64 无桌面板卡上运行非 GUI 服务。CLI 与单一 MCP 入口按显式目标路由。无公网穿透、中继、云账号、实时 WebRTC 视频或特定业务耦合。基础是单向授权与被控端裁决。

## Phase 1 纵向交付

每行须同时满足产出、正反例、证据与依赖。按 [契约](../architecture/protocol-and-mcp.md)、[接口表](../architecture/interfaces.md)和[开发门禁](../development/guidelines.md)验收。M1.2、M1.3 可用冻结的接口独立验证，策略闭环前仅限隔离测试。每一项合入前记录实际平台与未验风险，失败即未完成。

| 任务 | 依赖与并行 | 产出与正向测试 | 反例与完成证据 |
| --- | --- | --- | --- |
| M1.1 工程与契约 | 无。协议、构建、测试夹具可并行 | 固定编译器和依赖，建立平台启动器、核心接口、版本与 JSON 编解码器。以有效向量往返并输出基线构建记录 | 无效向量、错码、超限、乱码和越层依赖须失败。提交可重复的正式契约测试和依赖清单 |
| M1.2 配对传输 | M1.1。身份库与流管理并行，使用假时钟和策略桩 | 双节点回环签发、两端核验、单向落库、重连 mTLS、hello、并发数据流与受压取消。留握手与流序列脱敏证据 | 伪 pin、过期、并发消费、未配对调用、反向访问、吊销复用和乱序错绑均被拒绝。验证首流 1 与断链回收 |
| M1.3 策略与 IPC | M1.1 后可做本地，出入站合验依赖 M1.2 | A 端点、B/C 消息桩、策略加载、审计、暂停恢复、去重和 node.status / doctor / request_status。local 与双端同用例对照 | 默认无监听、错用户、双启动、越权、停机重启、同键异参、审计失败均可观测。提供拒绝码、端口与仅一次执行计数 |
| M1.4 执行、差量与日志 | M1.2 + M1.3。三类 Provider 分开实现 | exec.run 测 argv 与中文输出，sync.manifest/apply 测增量、空目录、逐文件 MATCH 与额外项保留，log.tail 测过滤、跟随与撤销。附文件树和摘要对照 | 输出超限、非零退出、换链、跨卷、锁占、受保护文件、提交中断、回滚失败、日志轮转。确认未决可查且绝无盲重放 |
| M1.5 首版入口与六目标 CI | 客户端和矩阵可从 M1.1 起并行，端到端依赖 M1.4 | 本机管理 serve/invite/pair/approve/revoke/forget/pause/resume/policy，hosts、status、doctor、request-status、exec、sync manifest/apply、log tail、mcp。验证下列七工具和 JSON 退出码 | 错 host、无权限、畸形 stdio、输出混入日志、取消与工具失败均可识别。附六构建任务、回环测试和实际客户端记录 |
| M1.6 长会话 | M1.5。进程/PTY 与隧道并行 | process.list/launch/kill，pty.open/write/read/resize/close，tunnel.open/list/close，配套 CLI 与 process_manage、pty_manage、tunnel_manage | 错属主、过期游标、非允许目标、断网、急停、注销。提交进程树、端口、句柄释放与重连不复活证据 |

M1.5 的七工具为 host_list、host_status、host_doctor、request_status、exec_run、sync_delta、log_tail。配对和恢复留在本机管理面。M1.6 扩展后才做 Phase 1 出口验收。

### Phase 1 出口

- 六个 Go 目标编译成功，Linux 依赖审查和 Ubuntu/Debian amd64、arm64 纯终端启动另验。三系统两两双向在真实私网完成单向配对和吊销，每方向独立授权。记录 OS、架构、路由、RTT、吞吐与冷暖状态。
- 可达且双方人员就绪时 3 分钟内完成配对。固定 100 Mbps 以上、RTT ≤20 ms 私网，预热连接后单个 2 MB 变更从 manifest 至复核完成测 10 次，目标每次 <3 s，摘要全匹配。越界与数据库覆盖分别 ERR_POLICY_PATH_DENIED、ERR_PATH_PROTECTED，目标保持原样。
- Claude Code、Cursor、Antigravity 按实际版本分别验证一个 stdio 服务切换两台主机。可用性、交叉编译、真机运行、签名打包分别报告。

## Phase 2 桌面操作与原生急停

依赖 Phase 1。Windows 与 macOS Helper、B/C 真链路和托盘并行。交付窗口、语义树、等待、操作、显式 OCR 与 JPEG，增加 ui_windows、ui_snapshot、ui_ocr、ui_act、ui_capture。验证 Win32/WPF、Qt、Electron/浏览器、自绘窗口，150% 双屏与 Retina 互控准确、Primary 映射正确。固定参考窗口 1280 px JPEG 78 目标 ≤200 KB，记录失败图，不做协议硬截断。按[会话矩阵](../architecture/overview.md)实测权限、锁屏和 RDP。托盘单击至阻断新输入目标 ≤100 ms，另测清理与审计，不计为外部副作用已撤销。

## Phase 3 Linux 桌面与分发

依赖 Phase 2 接口。并行推进 X11/Wayland、完整控制台与发布流水线。验证 AT-SPI2、捕获与输入授权、令牌失效、重启再授权和无桌面包隔离。按 [UI 规范](../design/ui-style.md)实拍三端，验证干净安装、升级、卸载、签名、校验与无残留服务/规则。客户端配置写入、浏览器 DOM 插件、交互进程启动仅为候选，扩权前单独立项和评审。
