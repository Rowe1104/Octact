# 多机连接与 EasyTier

## 从连接码开始

本文命令中的 `octact` 在 Windows 上使用 `.\octact-cli.exe`。在每台目标机打开 Octact，复制本机连接码。控制机逐台添加，使用不同别名。无头目标可用 `octact hosts code`。连接码包含证书指纹、访问密钥、局域网地址、网络名、组网密钥和虚拟地址。它可以重复使用，须像密码一样保管。双方都要控制对方时，分别添加对方的码。

首次连接优先使用连接码内的局域网 TCP 地址，拨号预算 **1.5 秒**，不含后续 TLS 和业务执行。启用组网且配对信息齐全时，内嵌 EasyTier 是另一个候选。两条路径均校验 TLS 1.3、配对证书指纹和访问密钥。身份或凭据错误立即报告，不改用另一路径绕过验证。

### 自动选路与换网

无需增加配置。桌面、无头节点及独立 MCP 会话在本进程内按对端身份和路径分别保留连接池，分别判断状态查询、其他控制请求、上传和下载。连接握手、实际响应时间、延迟波动、近期失败及停滞影响判断。至少 64 KiB 的文件还按实际耗时估计吞吐。状态探测成功不能消除文件方向上的停滞记录。

- 两条路径都已配置时，连接失败或相应方向停滞会触发 2、4、8、16、32 秒递增冷却。冷却中的路径不作为首选或回退。用完冷却后可再参与选择，但状态成功不会抵消上传或下载失败。只有一个候选时仍按需尝试。
- 业务已经能完成时，不因速度慢改用没有同类完成记录、历史更慢或上次同方向失败的路径探路。两边有可比较的正常样本时才按成本和切换余量择优。下载在完成归档验证并成功发布或下游确认后记成功，仅遇到 HTTP EOF 不计成功。对端明确返回 `ERR_TIMEOUT` 按上传停滞处理，文件不存在等业务错误不计入路径失败。
- 只有显式只读状态查询会优先试探备用候选，同一主机两次主动探索至少间隔 20 秒，探测失败不缩短这个间隔。没有定时测流或额外写操作。两条路径均可尝试时，5 秒总预算内首次 TCP 最多 2 秒、首次 EasyTier 最多 3 秒，余下时间留给另一条路径。鉴权失败仍立即停止。
- 连接池只关闭空闲连接，已建立的传输、PTY 和隧道不会因改选而迁移。底层断网仍可能中断会话。
- 有业务时最多每 3 秒检查一次可用接口和地址。发现变化会清空旧评分与空闲池。即使未收到换网通知，失败后的新请求也会重新评估路径。TCP 引导重连按原配置的域名和端口使用系统解析，持续失败时可释放空闲组网实例。不会因 198.18 地址本身判定故障，不扫描地址、绕过 VPN 或改写系统网络。
- `hosts_list` 的 `connection` 表示这次成功探测所用的路径。`fs_transfer` 成功结果的 `from_connection`、`to_connection` 表示来源和目标路径，分别可能为 `local`、`lan` 或 `easytier`。`lan` 指直拨所记录的 TCP 地址，底层也可能经过系统 VPN。EasyTier 自行决定 P2P 或中继。
- 只读状态可在原有 5 秒预算内尝试备用路径。其他业务仅在尚未取得连接、未交付请求时允许换路。不会双投、重放副作用操作或反向发起传输。出现 `ERR_OUTCOME_UNKNOWN`、`ERR_TIMEOUT` 或连接中断时，先核对目标效果再决定如何处理。全部已配对路径不可达时仍会报错，无法自动发现对方的新地址。

## 独立网络和 Workspace Mesh

- 默认每个节点有自己的网络名和随机密钥，主节点虚拟地址为 `10.79.67.1`。控制机可按网络名与密钥复用连接，依次访问多台主机，无需每次切换本机网络。
- 同一工作组可以在各节点设置相同的自定义网络名和强随机组网密钥，组成 Workspace Mesh。各节点从身份派生 `10.79.67.2–254` 中的虚拟地址。检查地址是否冲突，尤其在较大的网络中。组网完成后重新复制各自的连接码，逐台刷新记录。
- 组网密钥决定网络成员资格。每个节点的访问密钥单独生成。移出成员时应轮换受影响的访问密钥和共享组网密钥，更新仍受信任的主机记录。
- 访问其他网络时，同一网络的连接共用一个内嵌实例。取消一次拨号不会触发实例重建。仍有连接打开时，另一次拨号失败会返回给调用方，避免关闭在用的传输或控制连接。若当前无打开的连接，后续拨号仍可在失败时重建该实例。

## 中继与排障

在设置中配置自有引导或中继节点，例如 `tcp://relay.example.org:11010`，替换成实际可达的地址。节点需要解析 IPv4 地址。列表为空时使用内置节点。需要禁止外部组网时关闭 EasyTier，确认其他连接途径和现有会话状态。

默认组网会尝试外部引导和 STUN，网络可能经中继转发。实际可达性取决于 DNS、出口限制、NAT 和中继容量。内嵌 WASM 在进程中运行，不需要 TUN、系统路由修改或独立 EasyTier 服务。

先核对目标已运行、地址和端口正确，再用 `octact hosts list` 和 `octact status <别名>` 观察实际连接。跨网异常时检查双方开关、网络名、密钥、虚拟地址、引导节点和出站连通性。组网在线不能证明特定主机已经通过认证。不要把完整连接码贴入工单。

## 传输与超时

内嵌网络使用 EasyTier 默认选路。引导服务可达、路由表中存在目标，都不保证新的虚拟 TCP 连接能在 8 秒内建立。控制请求复用已认证的 HTTP 连接，跨网延迟仍受往返时间影响。跨主机文件流按应用层读写进度检查连续 30 秒停滞，底层缓冲中的字节对应用不可见。读完正文后不再用正文空闲时间判断提交或回执失败，调用方仍可取消。遇到 ERR_TIMEOUT、ERR_IO 或断线时先核对接收端审计、文件大小与摘要，避免重复写入。两端都升级后，接收端也会独立处理失去发送方的停滞流。

## 组件和重建

两个包系列均内嵌 EasyTier。`Octact-source-<tag>.zip` 内含 Octact 对应提交、以下两个上游提交的源码压缩包和本说明的 `REBUILD.md` 副本。先核对同版 `SHA256SUMS`。

- [EasyTier Go 模块](https://github.com/EasyTier/EasyTier/tree/2d5d1c9ee8538dbed4e3111f4f19e73a279a7d3c/easytier-go)固定提交 `2d5d1c9ee8538dbed4e3111f4f19e73a279a7d3c`。
- [WASM 对应 Rust 源码](https://github.com/EasyTier/EasyTier/tree/469614084533781d4352668042a31594718f604a)固定提交 `469614084533781d4352668042a31594718f604a`。模块中 `internal/artifact/provenance.go` 记录组件来源，WASM 的 SHA-256 为 `23184c6e2619e1848e5d682d055911f4625eae77cc35020fcc83df1a4dd792ba`。
- EasyTier 按 LGPL-3.0 分发。查看 `THIRD_PARTY_NOTICES.txt` 中的许可、GPL 全文及 `SBOM.json` 中的版本和摘要。桌面包另附 `GPL-3.0.txt`。允许按许可修改组件及为调试这些修改进行逆向工程。

分别展开三个源码包，按 Octact 中 `docs/development/build.md` 安装工具并先生成开发包。使用 Rust 提交的 Cargo.lock、`script/build-wasi-core.sh` 和 `script/generate-proto.sh` 准备 Rust、WASI 和 protobuf 工具。上游生成器需要干净的 Git 树，可将附带的 Rust 源码与修改独立提交。在 Go 模块的 easytier-go 目录执行 `go run ./cmd/update-wasm -easytier <Rust源码绝对路径>`，核对生成组件和来源记录。

个人重新链接时在独立的 Octact 源码副本执行 `go mod edit -replace github.com/easytier/easytier/easytier-go=<修改后的模块绝对路径>`，按实际新 WASM 更新 `core/internal/transport/mesh.go` 的 coreHash。设置 `CGO_ENABLED=0`，使用 `go build -trimpath -buildvcs=false -o <输出路径> ./platform/<windows或linux>`。桌面程序还需在 build 参数中加入 `-ldflags "-X octact/core/app.DesktopHash=<HTML摘要> -X octact/core/app.NativeHash=<宿主摘要>"`。Windows 输出名为 `octact-cli.exe`，桌面运行资源位于 `resources/runtime`。摘要为开发包 workbench.html 和 WebView2Loader.dll 或 workbench.py 的小写 SHA-256。

将新程序放回开发包副本。Windows 另用 `go build -trimpath -buildvcs=false -ldflags "-H windowsgui -X main.digest=<新程序摘要>" -o Octact.exe ./platform/windows/launcher` 重建启动器。保留许可、源码和修改记录，重新生成自己的清单和摘要。修改版不可沿用官方发布身份。
