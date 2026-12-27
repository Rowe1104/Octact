# 临时私网

## 选择连接方式

- 分享本机默认选局域网。先按物理接口筛选，再在最多四个已启用的私网地址上绑定动态端口。兼顾 IPv4 与 IPv6 ULA。无 DNS、广播或 EasyTier 依赖。Windows 按系统硬件标志和接口类型，Linux 按 sysfs 设备和链路，macOS 按 en 接口名与路由保守筛选。忽略常见隧道和虚拟适配器。系统标志和名字无法证明硬件来源，虚拟机模拟的网卡也可能符合条件。
- 入站检查目的地址对应的当前网段，出站通过本地 UDP connect 查询源地址并绑定 TCP 源。异机须同时通过接口和直连路由检查，不走网关。多网卡、桥接、企业 VPN 或系统路由规则可能导致自动模式不可用。明确需要指定虚拟私网或路由网段时使用“高级设置”的手工监听。
- 互联网两端主动确认跨网后使用 [EasyTier 共享节点](https://www.easytier.cn/guide/network/quick-networking.html)。按[公共节点目录](https://ruixuan.online/uptime/easytierv2/)使用上海电信 225284.xyz TCP 11010（可中转），另用[华东 DreamLife](https://easytier.dreamlife.indevs.in/) 同端口协助发现和打洞（不承诺中转）。UDP STUN 配置为 stun.miwifi.com:3478 和 [Cloudflare 公共 STUN](https://developers.cloudflare.com/realtime/turn/faq/)（stun.cloudflare.com:3478，免费，不用 TURN）。两者由组件自行探测，不保证先后顺序。节点可看到来源网络地址、随机网络名及流量特征。仅限获授权的合法低流量使用，遵守运营方条款，公益服务没有可用性保证。禁用外联的环境只用局域网。
- 组网等待上限约 22 秒，虚拟拨号最多三次、合计 8 秒。连接端每 150 毫秒读取本地路由表，中继目标和下一跳连续两次一致后才启动虚拟拨号，避免在路由刚发布时对不稳定路径抢拨。直达路径无需等待第二次采样。拨号串行执行，配对和业务仍分别认证。超时、依赖错误或拒绝后核对两端状态，结束分享，再签发新邀请。无自动模式切换。控制端在原生指纹核验时同意本轮只读放行，主机再核对申请并批准。已连接表示本次 node.status 成功。工作台按本次经认证会话的目标路由标注中继或 UDP 直连。路径会变化，证据不足显示路径未知。桌面忙碌会自动复查，不能据此推断具有操作权限。

## 首次连接失败时

如果主机仍有待批申请，先核对完整指纹。拒绝、不匹配或超时后，请主机结束本轮分享或直接重新生成邀请，连接端使用新邀请重新核验。不要重发旧邀请。已收到申请不代表建立了业务连接。

仅跨网配对的第一次 TLS 握手在本地五秒截止、未收到任何对端 TLS 字节、尚未写入申请，并且用户未取消、策略仍允许时，才可再建一次连接。两次握手共享原虚拟拨号窗口和最多三次拨号的限额。不会重试身份失败、拒绝、部分握手或已经开始写入的申请。收到答复后必须读到干净的 EOF 才能提交授权。

本机 `inspect --json` 的 last_pair_failure 可短暂查看本次连接失败的位置，字段仅为阶段、类别、总耗时、当前阶段耗时、拨号和握手次数及 submitted。submitted 表示已进入写入操作，可能只有部分内容送达。reply 包含等待被控端审批，eof 是等待单次答复结束，verify 是校验答复和权限。保留最近一条，90 秒后、下一次组网开始或进程退出时清除。不含原始错误、身份或地址，不向对端发送。中断不一定是身份拒绝，认证未通过时不得绕过核验。

## 跨网诊断

- 桌面选择跨网时，拥有服务的同一进程开始本地预编译。连接端在读取有效的跨网邀请后开始。只使用组件内置的进程内编译缓存，关闭预编译宿主，不启动组网实例，不读写可执行缓存文件。审核同意后才解析地址并组网。两个引导域名并发解析，每个最多两次，每次最多一秒。STUN 仅允许固定域名，每次解析最多 1.5 秒。就绪不等待打洞成功。
- 本机运行 `octact inspect --instance-dir <实例目录> --json`。跨网时可见 cross。path 为 udp 表示目标是直接下一跳、开销为 1 且有活动目标 UDP 隧道。relay 表示下一跳不是目标且开销大于 1。没有有效业务会话或无法判定时为 unknown。结果为采样时的路由，不保证每个数据包均沿此路径。诊断不包含地址或网络凭据。
- warm_ms 是本进程首次预编译时间，可能与人工确认、解析和 load_ms 重叠。dns_ms 是引导解析总等待，load_ms 是实际创建主机耗时。start_ms、bootstrap_ms、ready_ms 均从开始创建网络实例算起，分别对应启动完成、首个引导 TCP 建连和路由就绪（分享者等待共享节点，连接者等待对端）。review_ms 为连接者原生确认，pair_ms 包含确认、组网、配对握手和等待批准。handshake_ms 与 first_rpc_ms 分别记录首次业务建链及首次成功状态请求耗时。以上均为毫秒，不能直接相加。
- pair_dial_ms、pair_tries、pair_tls_ms 分别是虚拟配对拨号总耗时、次数和 TLS 时间。pair_frame_ms 从开始拨号到首帧写完，pair_reply_ms 从发出帧到收到完整答复，pair_eof_ms 是等单次响应结束的时间。分享端 shown_ms、decision_ms 都从收到待批申请起算，分别记录工作台渲染帧通知和批准。通知只唤醒既有身份查询，不带身份或授权。跨网时最多等两秒再回查。另一进程持有服务或界面未显示时可能没有渲染通知。
- business_dial_ms、business_tries、business_tls_ms 和 hello_ms 覆盖首次业务连接。小控制帧在虚拟 TCP 上合并长度与内容写入，协议顺序、配对与业务 ALPN 隔离不变。只有无请求标识的空参数状态读取可合并，首发者取消时仍有效的调用方可按自身时限独立读取。
- stun_requests 统计固定服务端口上的 STUN 绑定事务，stun_responses 统计匹配事务且带 IPv4 映射属性的成功应答。stun_expired 为四秒观测窗口内未匹配的事务数，独立于组件超时策略，最多跟踪 128 个在途事务。punch_controls、direct_sockets 分别记录控制和直连套接字创建，punch_writes 统计候选或控制套接字的非 STUN 发包，udp_blocked 为地址策略拦截。不记录端点或映射值。上述计数都不能证明应用走直连。
- resolved 为引导地址数。stun_dns、stun_answers 统计组件 DNS 查询与有可用地址的应答次数，不代表 STUN 绑定成功。nat_known 表示组件是否识别了 NAT，candidates 为候选套接字创建次数。merged 为临时授权下合并的重叠只读状态查询数。零值可表示尚无样本。每次本地操作仍单独鉴权和审计，非重叠查询不复用状态结果。
- 分享限当前实例会话。未批准时最多 5 分钟，批准后允许同一身份重新建立 mTLS 连接。结束分享、急停、退出、调策略或撤销该入站授权会结束临时监听。连续六次未见对端路由（每 5 秒检查），收回对应跨网资源。跨网凭据不随身份保存。再次连接直接生成新邀请，双方重新确认即可。同一主机可以在局域网和跨网之间切换。当前最多一轮临时连接，换主机前请先断开。批准后连续约 30 秒没有认证业务会话会释放临时授权。手工监听仍按原策略持久保存。关闭邀请显示窗只隐藏内容。待申请时用“取消邀请”撤回，批准后用“结束分享”切断。复制后自行清除剪贴板和历史记录。

## 信任边界

桌面签发 v2 邀请。Ed25519 对带域分隔的规范查询串签名，绑定有效期、模式、公钥指纹、一次性令牌、只读范围和端点。跨网附加独立的随机 256 位凭据。完整邀请仅在原生面板和私密管理通道中处理。签名校验不能替代独立核对身份。每一轮使用新的授权世代，临时入站授权和出站地址仅在内存中使用。主机的临时授权不支持扩权。出站临时别名由主机指纹派生，与已有手动别名冲突时拒绝替换。切换模式、重载策略、急停或关闭拥有服务的工作台不续用旧连接。手工 v1 路径保持兼容。首版开发包已写入的配对与策略不会被静默删除，手工入站原有授权仍须在入站列表单独管理。

EasyTier 核心只在请求跨网时加载到本进程的 WASM 沙箱。固定 10.79.67.1:7680 与 10.79.67.2 位于进程私有地址空间。无 TUN、系统路由、子网导出、出口代理、持久服务或管理端口。关闭外网转发和无关代理，并在宿主限制 socket 用途。虚拟 TCP 源端口仅在回环保留临时端口。未经配对不可使用业务。详见[共享节点设置](https://easytier.cn/guide/network/host-public-server.html)。

## 组件和重新构建

桌面打包自动启用 octact_easytier 构建标签。核心包不链接组件，跨网返回 ERR_UNAVAILABLE。按[构建说明](development/build.md)缓存完整模块图并核验依赖后按 desktop/README.md 用 pnpm native 及 packaging/desktop.py 重建。内嵌 WASM 随二进制一起安装、更新、删除，没有要单独管理的服务。打包检查缺失与散列，Windows 启动器还校验整个可执行文件。未签名开发包依赖可信介质。

- [EasyTier Go](https://github.com/EasyTier/EasyTier/tree/2d5d1c9ee8538dbed4e3111f4f19e73a279a7d3c/easytier-go) 来自 v2.7.2。模块自带的 [WASM 对应源码](https://github.com/EasyTier/EasyTier/tree/469614084533781d4352668042a31594718f604a) 与标签提交不同，SHA-256 为 23184c6e2619e1848e5d682d055911f4625eae77cc35020fcc83df1a4dd792ba。
- EasyTier 依 LGPL-3.0 分发，许可见 THIRD_PARTY_NOTICES.txt 和 GPL-3.0.txt。允许按许可修改组件并为调试这些修改进行逆向工程。可按上述提交取得源文件并依上游 easytier-go/cmd/update-wasm 说明重新生成。组件替换和重新链接见下文。外部分发前须随附对应完整源码与可重建的应用代码并复核许可、签名及节点使用条件。
- Go 传递依赖包括 metacubex/wazero 与 google.golang.org/protobuf。版本及摘要见 go.mod、go.sum，实际链接的 Go 模块与许可见 SBOM.json、THIRD_PARTY_NOTICES.txt。

### 从桌面源码包重建

在桌面发布页核对 SHA256SUMS 后解开 Octact-source-v0.2.0.zip，分别展开 Octact-完整提交.zip 和两个 EasyTier-完整提交.zip。前者含构建脚本和锁文件。2d5d1c9 的 easytier-go/internal/artifact/provenance.go 记录了 WASM 的 SHA-256 和生成它的 Rust 源码提交 4696140。重建时使用后者的 Cargo.lock、构建脚本和 Rust 源文件，勿将其树中较早的预编译文件当成本版组件。按 Octact 内 docs/development/build.md 和 desktop/README.md 安装固定工具与依赖。普通源码副本以开发模式构建，正式模式另需完整 Git 历史和干净提交。

替换组件时在独立目录按上游 script/build-wasi-core.sh、script/generate-proto.sh 准备 Rust、WASI 和 protobuf 工具。上游生成器需要干净的 Git 工作树。可检出 4696140 的完整提交，也可将附带的 Rust 源码及修改作为独立本地提交，记录实际提交号。进入 2d5d1c9 的 easytier-go 目录，执行 `go run ./cmd/update-wasm -easytier <Rust源码绝对路径>`，复核生成的 WASM、协议和来源记录。

个人调试与重新链接时先在隔离副本按开发模式打出原生包，保留原生资源。然后在 Octact 源码根目录用 `go mod edit -replace github.com/easytier/easytier/easytier-go=<修改后的easytier-go绝对路径>`。在当前架构下设 CGO_ENABLED=0，替换以下命令的占位项。HTML 为 workbench.html 的 SHA-256，宿主分别取 WebView2Loader.dll、OctactView 或 workbench.py 的 SHA-256，均用小写十六进制。

```sh
go build -trimpath -buildvcs=false -tags octact_easytier -ldflags "-X octact/core/app.DesktopHash=<HTML> -X octact/core/app.NativeHash=<宿主>" -o <新程序路径> ./platform/<windows或linux或darwin>
```

在新目录的开发包中用新程序替换 octact 或 octact.exe。Windows 另用 `go build -trimpath -buildvcs=false -ldflags "-H windowsgui -X main.digest=<新程序SHA256>" -o OctactDesktop.exe ./platform/windows/launcher` 重建启动器。macOS 主程序位于 Octact.app/Contents/MacOS，替换后用本地开发身份重新签名并验证应用。重新生成自有组件清单与校验值，保留许可证和修改记录。以上构建仅用于本地修改与调试，不能使用官方发布身份、签名或摘要。
