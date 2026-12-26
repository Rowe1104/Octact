# v1 策略、急停与审计

用户态策略已接线。[完整默认配置](../../examples/policy.example.yaml) 与 [policy.schema.json](policy.schema.json) 共同定义必填字段。列表上限 64 项，结构检查之外仍须验证地址、路径、权限依赖和实际 ACL。配置部署名 policy.yaml。服务配置由管理员维护（Windows ProgramData/Octact，Linux /etc/octact），用户模式按实例存放于 LocalAppData/Octact、~/Library/Application Support/Octact 或 XDG_CONFIG_HOME/octact。只从预定位置打开，拒绝宽写权限、链接、重复键、未知键、类型错误、YAML 标签与别名。版本仅 1，最大 64 KiB。启动异常拒绝业务，热加载先验证并原子换代，失败闭锁并保留旧快照供诊断。初装显式生成默认配置，缺失不自动重建。

## 决策顺序

1. 先看急停、实例、会话与授权世代。server.enabled=false 不创建入站网络监听，private_networks_only 必须 true，allow_public 必须 false。启用仍不授权。配对窗口仅本机开启，default_scopes 是邀请默认值且必须为 inbound_max_scopes 子集。所有非空授权必须含 readonly。六位区分 readonly、exec、sync、gui.inspect、gui.input、tunnel；gui.input 另需 gui.inspect 和 allow_input。只读不隐含桌面、任意读盘或探端口。
2. 入站取已配对身份授予与 inbound_max_scopes 交集。本地业务取 IPC 调用身份 ACL 与 local_scopes 交集。outbound_targets 是允许本机业务路由的已配对别名清单，默认空，出站还须本机调用 ACL 和目标端再裁决。管理配对与本机授权独立，local 不借用远端权限。MCP 与 CLI 同规则，MCP 没有管理接口。策略收紧时持久收窄受影响的入站授权并递增世代，撤销不再符合的工作与租约。放宽不扩已有配对授权。按[设备授权步骤](local-admin.md)单独核对并调整权限。别名绑定完整 pin，忘记后复用别名须重新授权。
3. 检查[方法权限](interfaces.md)、资源与 OS 状态，准入后记录审计与去重状态，执行前及长任务每块/每次外部动作复查世代。拒绝优先，不允许客户端覆盖现场配置。doctor.allowed_endpoints 和 tunnel.allowed_destinations 分别是独立私网 IP:port 精确字符串列表，IPv6 加方括号。拒绝未列出的目标 ERR_TARGET_DENIED。体检只返回有限摘要。
4. exec.allowed_programs 为受管理员保护的绝对程序路径，检查实际句柄与可执行文件身份，不走 PATH，不继承秘密环境。程序启动前用 denied_patterns（Go RE2 语义）匹配以单空格连接的完整 argv 或 shell 脚本文本，命中拒绝 ERR_COMMAND_DENIED，规则无法编译拒绝加载。此检查无法覆盖程序内部行为或 PTY 交互输入。shell 需 allow_shell 与显式放行解释器，PTY 另需 allow_pty。超时上限 1–300 s，输出合计 1–524288 字节，按完整字符截断并继续排空管道。GUI 限制长边 64–1280、质量 30–90，现场输入后阻止远程输入 0–60000 ms（0 表示关闭该附加保护），冲突报 ERR_BUSY。
5. **exec 实际能做执行账号能做的事。** 程序参数、脚本、PTY、GUI 输入和转发都可能间接读写数据。目录策略只约束受管文件接口，命令匹配不构成沙箱。执行身份必须与管理、配置、审计、凭据、服务身份隔离；使用专用低权账号、最小文件 ACL、受限令牌/进程组与网络限制。缺少隔离则禁用该能力。不得以 SYSTEM、root 或可修改受准程序的身份执行外来任务。

## 路径规则

读清单、读取日志、上传源与写目标分别匹配 allowed_read_roots / allowed_write_roots（已存在绝对目录，不接受整盘与共享挂载）。sync.apply 同时要求目标可读可写。每段做规范化与实际文件系统身份比较，禁止裸字符串前缀。拒绝空段、点段、反斜杠相对路径、绝对子路径、NUL、控制字符、Windows ADS、UNC、设备命名空间、尾空格/点、设备保留名及别名冲突。目标大小写与 Unicode 等价冲突报 ERR_CASE_CONFLICT。

根句柄固定后逐段无跟随打开，拒绝符号链接、junction、重解析点、挂载切换、文件多硬链接和特殊节点。持句柄相对操作，提交前重验身份并排除并发换链；平台无法排除竞态则拒绝。路径越界报 ERR_POLICY_PATH_DENIED。内建永久拒绝 Octact 自身安装、配置、凭据、密钥、配对、审计、幂等、暂存及恢复目录和别名，即使在白名单下也不能访问。对各层相对路径做不区分大小写的整段 glob 匹配，* 匹配段内，独立 ** 匹配零至多段。样例八条为最低保护集，只能增加，命中 ERR_PATH_PROTECTED。manifest 仅对保护项跳过计数，不能按名探测详情。

## 急停状态机

- 急停是实例级本机锁存。原生托盘、常驻提示、CLI stop 通道均可单次置位，无确认。先原子拒绝新的入站、配对、local 业务与出站派发，提升世代，清空输入队列，再持久化和审计。活连接能回包时发 ERR_REMOTE_PAUSED，随后关入站监听及连接，断网对端只能获知连接断开。仅保留[受限本机管理与修复操作](local-admin.md#故障与修复)。非正常退出或锁存落盘失败按暂停启动。
- 向在途请求发取消；停止输入、截屏、日志与文件传输，未完同步回滚，杀受管进程树、释放 PTY、端口与隧道、清空邀请。远端已发生的输入、外部设备动作及已脱离监管的副作用无法撤销。记录已完成、已取消、未决与残留，禁止把发出取消当成终止成功。
- 只有本机管理员复核残留、隔离目录、有效策略和审计可写后才能确认 resume。恢复至原 enabled 状态，旧连接、句柄、邀请和任务均不续接。关闭入站不清锁存。桌面受控必须持续显示来源与动作，独立急停可用，失去提示即闭锁。从 M1.3 起执行[桌面入站门禁](overview.md#phase-1-安全提示)，真正无桌面时由独立本机管理 CLI 保证停止入口。

## 留痕边界

audit.enabled 固定 true。UTF-8 JSONL 按 UTC 毫秒记录序号、方向、匿名主体、方法、request_id、策略世代、阶段、耗时、字节数与结果码。只记白名单字段，清理控制字符，禁止 URI、token、完整指纹、命令行、正文、路径、屏幕、PTY 内容和原始系统错误。审计独立写账号、追加权限和前记录摘要链，轮转跨文件续链。按 UTC 日界或 rotate_bytes（1–100 MiB）先到轮转，最多 max_files（2–100，含当前）且不超过 retain_days（1–365），清理记边界摘要。审计不可写拒绝新业务 ERR_AUDIT 并闭锁，急停永不被日志阻塞。无外部可信锚时，管理员可重写整链或截尾，不能声称不可篡改。
