# 工程构建、离线契约与回环验证

根目录为单一 Go 模块 `octact`。Go 1.26.12 为最低受测补丁，Go 1.27.5 为首选构建器。`go.mod` 的 `toolchain` 指令只表达首选版本。复验时设置 `GOTOOLCHAIN=local`，核对 `go version`，使用指定版本的完整安装目录，禁止自动换版。产品开发版本 `dev`、线协议 `1.0`、JSON-RPC `2.0` 和 MCP 日期独立管理。正式构建另用 `-X octact/core/app.Version=<带 v 的正式标签>` 注入产品版本，并核对成品的 `version` 输出。开发构建只允许[检查更新](updates.md)。

## CI 分流与复验

- [分支反馈](../../.github/workflows/branch.yml)只对普通分支 push 运行 Linux 编译、依赖和策略回归，名称为 `branch-linux`。主干和合并队列不使用该结果。
- [PR](../../.github/workflows/pr.yml) 按编号分组，新提交自动取消旧运行。重跑不抢占，执行七项检查前再次核对 PR 状态和头、基提交。[主干、标签与合并队列](../../.github/workflows/ci.yml)各自独立。主干保持恰好七项成功，发布工具仍按提交逐项核对。PR 和主干共享 [checks](../../.github/actions/checks/action.yml) 与 [native](../../.github/actions/native/action.yml)。
- PR 先完整检出合并提交。目标非 main、基准缺少分类器，或合并结果改动 `.github` 时直接跑全量。仅从事件指定的 main 基准提交提取脚本到 runner 临时目录，使用 `python3 -I` 隔离执行。[分类器](../../.github/ci/docs.py)核对双亲、唯一合并基点、PR 文件数及两份完整 Git 差异。仅允许白名单内已有普通 Markdown 文件的内容修改。执行位、链接、增删、重命名、模式变化、混合改动、未知文件或历史不足均跑全量或阻断。桌面帮助、EasyTier 重建说明、发布正文、变更记录、CLI 测试所读接口文档、嵌入资源和契约向量均不豁免。
- 纯文档执行 UTF-8、换行、冲突标记、行内本地链接及 Markdown 锚点检查。原七项在 Linux 各自核对分类结果，摘要明确记录免跑，不提供原生验收证据。分类异常、校验失败或输出缺失不能通过。代码 PR 在分类后并行跑七项，保留原有原生、静态、竞态、桌面和急停要求。

普通 CI 用固定提交的 `actions/cache` 缓存 Go 模块及编译目录和 pnpm store，按 OS、架构、工具链与依赖文件摘要区分，Go 另分作业。指向 main 的 PR 用 [restore](https://github.com/actions/cache/blob/55cc8345863c7cc4c66a329aec7e433d2d1c52a9/restore/action.yml) 只读请求 main push 的同键缓存。按 [GitHub 引用隔离规则](https://docs.github.com/en/actions/reference/workflows-and-actions/dependency-caching)，主干无法读取 PR 合并引用的缓存。分支、队列和标签写不同键。主干尚未预热、锁文件变化、缓存失效或目标非 main 时，PR 从空缓存构建。禁存身份、机密、node_modules、打包目录和验证结果。无跨域回退键。冷缓存和命中都执行模块下载与校验、冻结安装及对应测试。候选构建禁用缓存。历史提交 `4f19b51` 和 `3ad2828` 分别显式关闭 Go 缓存和 Node 自动缓存，提交说明没有给出具体原因。

### 托管 Mac 未分配

[恢复工作流](../../.github/workflows/retry.yml)仅在默认分支运行，单独授予 Actions 写权限。只检出默认分支对应提交的[判断脚本](../../.github/ci/retry.py)，不用来源分支、产物、缓存或个人令牌。只处理本仓库受保护 main 的 push、同仓库指向 main 且未改 PR 工作流的当前 PR、所有者启动的候选。分支反馈、fork、标签、合并队列及对外发布不自动补跑。

运行须为已结束的 failure。逐项核对工作流身份、首次尝试、当前提交、完整矩阵、GitHub Actions 检查套件、托管标签、取消结论、空 runner 和步骤及明确的未分配注解。排队中、人工取消、并发取消、其他失败、注解冲突、证据缺失或过期均停止。以源 run ID 串行化，提交前回读状态。每次只请求[重跑一个作业及其下游](https://docs.github.com/en/rest/actions/workflow-runs#re-run-a-job-from-a-workflow-run)，201 仅表示受理。仅首次尝试的完成事件可以发起恢复。两个 Mac 均未分配时，同一恢复作业每 30 秒查询一次，最多 40 次。须确认第二次尝试为机器人触发、首项已成功、整轮仍失败。核对[完整作业列表](https://docs.github.com/en/rest/actions/workflow-jobs#list-jobs-for-a-workflow-run-attempt)中的新 ID、沿用结果的执行时间和步骤。仅当另一项仍是原取消记录、检查来源一致且无冲突注解，才对其新 ID 申请补跑。每个原作业至多申请一次，不重跑整个矩阵。

平台没有原子比较 head 后重跑的接口。无需第二次完成事件。双项恢复会额外占用 Linux runner 等待时间。权限不足、服务器未保留原始执行信息或拒绝重跑沿用的作业，都可能使补跑无法完成。遇到拒绝、超时或状态不明，人工核实最新 head、尝试与日志，禁止盲目重试。候选的同次产物限制见[发布指南](releasing.md)。

本地执行 `python3 -B -m unittest discover -s .github/ci -v` 和 `python3 -B -m unittest discover -s packaging/release -v`。前者需要 Git，门禁脚本测试需要 Bash，补跑只使用模拟 API。

## 桌面临时私网

桌面打包启用 `-tags octact_easytier`。六目标使用 CGO_ENABLED=0。模块 ZIP 的 SHA-256 如下，完整版本和 Go 校验值见 go.mod 与 go.sum。Go 代理可按模块路径下载固定版本，打包前执行 `go mod download` 和 `go mod verify`。组件来源、许可与重建见[临时私网](../easytier.md)。

| 模块 | SHA-256 |
| --- | --- |
| github.com/easytier/easytier/easytier-go | a496bbb13ebbddff1e559359ca1c13deefc5b5c955823f7c923131a8da78544e |
| github.com/metacubex/wazero | 4ea3bc1ac53fa76fe697f19f1fa849620029ffd01d38a71620c5801b6bc7e2ce |
| google.golang.org/protobuf | 10308a9146b8fd78c8d04347e3e4c6a446e44d0d2834d05b64210f2911b0416e |

常规回归用 `go test -tags octact_easytier -count=1 ./...`。仅在明确授权访问公益节点的隔离测试环境设置 OCTACT_TEST_PUBLIC=1 并单独运行 `go test -tags octact_easytier -count=1 -run TestPublicOverlay -v ./core/internal/transport`。该用例发送固定测试字符并回读路由跳数，不能代替异网实机验证。

## 准备与运行

Windows PowerShell 从根目录执行。示例使用非系统盘，请将工具和构建目录替换为本机路径。只修改本进程环境。先从 [Go 官方下载页](https://go.dev/dl/) 获取对应平台的归档并比对 SHA-256。Windows amd64 的两份 ZIP 如下。

| 文件 | SHA-256 |
| --- | --- |
| go1.27.5.windows-amd64.zip | d32fac0b088b92c35df5c230fd5e8a71f3b68c5196c5c53dd349cbcb989e1847 |
| go1.26.12.windows-amd64.zip | 9c7ccefaccc9865cc5493fb02f6eddc053d45acbc6e86f30ab6c400613d7fcf4 |

```powershell
Get-PSDrive E
$work = 'E:\OctactBuild'
New-Item -ItemType Directory -Force "$work\tmp" | Out-Null
$env:TEMP = $env:TMP = $env:TMPDIR = $env:GOTMPDIR = "$work\tmp"
$env:GOCACHE = "$work\cache"
$env:GOPATH = "$work\gopath"
$env:GOMODCACHE = "$work\gopath\pkg\mod"
$env:APPDATA = "$work\appdata"
$env:LOCALAPPDATA = "$work\local"
$env:PATH = "E:\Tools\go1.27.5\bin;$work\gopath\bin;$env:PATH"
$env:GOENV = 'off'
$env:GOTOOLCHAIN = 'local'
$env:CGO_ENABLED = '0'
$env:GOPROXY = 'https://proxy.golang.org'
go version
go mod download
# 桌面打包的许可与 SBOM 清单需要完整模块图，离线前缓存模块元数据。
go list -mod=readonly -m all
go mod tidy -diff
go mod verify
```

首次准备依赖需网络，保留默认的 sum.golang.org 校验。工具另装到隔离 GOPATH，执行 `go install honnef.co/go/tools/cmd/staticcheck@v0.8.2` 与 `go install golang.org/x/vuln/cmd/govulncheck@v1.11.0`。`govulncheck -test ./...` 需要漏洞库，离线时须提供经核验的本地库或单列未测。准备后切到离线模式。其他平台使用相同 Go 命令与等效环境变量。

```powershell
$env:GOPROXY = 'off'
gofmt -l checks core docs/architecture platform
go vet ./...
staticcheck ./...
go test -count=1 ./...
go run ./platform/windows version
```

格式检查输出须为空。Linux 使用 `go run ./platform/linux version`，macOS 使用 `go run ./platform/darwin version`。版本命令不启动服务，修订号或工作树状态不可得时显示 unknown。v1 运行与验收见[实例指南](runtime.md)。

## 六目标复验

使用干净提交，显式写入完整 SHA，避免独立工作树缺失自动 VCS 信息。下例沿用上面的 PowerShell 会话与隔离变量，保留开发版标识。构建带正式版本号的完整便携包请按[发布指南](releasing.md)执行。

```powershell
if (git status --porcelain) { throw '需要干净工作树' }
$sha = git rev-parse HEAD
if ($LASTEXITCODE -ne 0) { throw '缺少提交' }
$flags = "-X octact/core/app.revision=$sha -X octact/core/app.modified=false"
foreach ($osName in 'windows','linux','darwin') {
    foreach ($arch in 'amd64','arm64') {
        $env:GOOS = $osName
        $env:GOARCH = $arch
        $out = "$work\octact-$osName-$arch"
        if ($osName -eq 'windows') { $out += '.exe' }
        go build -trimpath -buildvcs=false -mod=readonly -ldflags $flags -o $out "./platform/$osName"
        if ($LASTEXITCODE -ne 0) { throw $out }
        go version -m $out
        Get-FileHash -Algorithm SHA256 $out
        if ($osName -eq 'linux') { readelf -h -d $out }
    }
}
Remove-Item Env:GOOS,Env:GOARCH
```

Linux 检查 ELF 架构与 NEEDED，不得依赖桌面库。交叉编译不代表原生启动、无桌面实机、权限验证、安装或签名通过。Windows amd64 有兼容 MinGW 时另用 `CGO_ENABLED=1` 跑 `go test -race -count=1 ./...`，交付构建保持 0。

Windows amd64 原生任务另用 Go 1.27.5、CGO_ENABLED=1 与提供 libsynchronization.a 的 x64 MinGW-w64 GCC 运行 `python -B packaging/windows_race.py`。只选择桌面桥、独立提示、IPC 与窗口相关用例。每包最长 90 秒，整条测试命令最长 420 秒。校验退出码、每项 PASS、包结果及 PASS 后诊断，存在 racefini、fatal、崩溃、跳过或竞态均失败。只保留脱敏结论 windows-race.log，原始合并输出留在进程内。可用 `python -B packaging/test_windows_race.py` 离线验证判定逻辑。

### Windows 桌面包的两种 CI 结果

正常验收要求独立 MSVC 原生托盘完成添加、版本协商、修改和删除。解压的同提交桌面包还须通过真实启动器、工作台、身份验证、提示就绪、急停回读、两张主窗截图和进程组正常退出。摘要显示 `Full Windows desktop PASS`。本地、自托管与 Windows x64 仅接受此路径。

仅 GitHub 托管的 Windows 11 ARM64 原生作业可单独验证安全拒绝。先核对原生测试和急停用例。原生 SDK 未成功时，只要仍能确认同一活动控制台、默认输入桌面和任务栏归属，就继续采集 x64 对照和原包启动证据。收尾后再判定。两个独立编译的 PE 必须分别通过架构校验，并在同一已核验的 Explorer 和可见任务栏上，各自用窗口句柄和新 GUID 明确得到 NIM_ADD 失败。对照缺失、超时、异类错误、环境变化或矛盾证据均失败。独立执行 `python -B packaging/windows_tray_probe.py` 始终要求成功注册。

托盘日志分列任务栏尺寸、通知区查找、枚举、归属、可见性和矩形。两份记录必须一致。通知区子窗口已确认属于任务栏时，隐藏或矩形尺寸为零可以作为受限环境证据，矩形读取失败则拒绝。若查找未命中，还须同时满足查找无错误、枚举可读、首尾子窗口稳定、存在同进程直属子窗口、枚举中也没有该类。只有这些条件齐全时，归属、可见性与尺寸的缺席标记才有效。此判断仅描述私有子窗口布局，注册结果仍以两组真实 Shell 调用为准。

拒绝验收要求新实例准确报 `ERR_UNAVAILABLE / tray-add`，验证独立指示进程与工作台退出码、无主窗口和 WebView、默认关闭入站、暂停回执与审计链。按所属进程采样 IPv4/IPv6 的 TCP 监听和 UDP 绑定，退出后核对作业清空、实例锁与 IPC 回收，并由仅供测试的 `octact_ci` 校验器认证双向授权簿均为空。端点采样不能证明采样间隔内的瞬时行为，需结合策略、审计和授权状态判定。摘要 `Hosted ARM64 safety refusal PASS only` 仅表示安全拒绝成立。保留本次包散列、smoke.log 和 tray-control.log，不上传该桌面包。Windows ARM64 完整桌面仍须按 Item 261 在实机验收。

模糊测试按目标分别执行 `go test ./core/internal/protocol -run '^$' -fuzz '^FuzzControl$' -fuzztime 10s` 和同参数的 `FuzzChunk`。

## 依赖与来源

`go.sum` 固定模块内容及 go.mod 校验值。下表为官方 Go 模块代理 `https://proxy.golang.org/<模块>/@v/<版本>.zip` 的归档 SHA-256。隔离缓存由 `go env GOMODCACHE` 定位，保留 `cache/download` 可供离线复验。用 `go list -deps ./platform/windows` 查实际导入，用 `go version -m` 核对最终产物。升级前复查上游维护、许可、漏洞影响和传递依赖，重跑矩阵。

| 模块与版本 | 用途与许可 | ZIP SHA-256 |
| --- | --- | --- |
| github.com/hashicorp/yamux v0.1.2 | HashiCorp 上游 tag 17017e90，MPL-2.0，独立流与背压，无外部模块依赖 | 8ba2b4b2d37260d4aeabf85ac9c26841a287a264c02bc629f40f19d2bd977df4 |
| github.com/santhosh-tekuri/jsonschema/v6 v6.0.3 | 上游 v6 正式版，执行 Draft 2020-12，Apache-2.0，依赖 x/text | 79282583888de6fd146e513f01e09bd3b228976942d2114688e97608279b1ebe |
| golang.org/x/text v0.45.0 | Go 项目维护，检查 NFC，BSD-3-Clause | 548fc71c2caac7220b40ec9df5dd11f66f75879f9e27e674804825fb008521a0 |
| go.yaml.in/yaml/v4 v4.0.0 | YAML 组织维护，生产策略解析与测试，Apache-2.0，移植部分见上游 MIT NOTICE | 06fd129dc0c517aacd9d50d1dfafa2b9aea04017959786aa77edf3a21d00cb00 |
| github.com/dlclark/regexp2 v1.11.0 | jsonschema 自身测试间接锁定，MIT，未链接到节点 | 2a93432600feacb866669789bb7910ff283e1af764fcd03d70c6592f9619aeb4 |

Yamux 保持上游原样，打包时须保留模块许可、来源和相应源码获取说明，升级前复核上游维护与漏洞库。统一二进制已链接 Yamux，用于节点间的多路复用。`version` 子命令只输出构建和协议信息，不启动网络监听或建立连接。stdio MCP 由项目实现，协议日期为 `2025-11-25`。与外部客户端的互操作需单独验证。

## 编解码边界

- `platform/<os>` 启动器实现 `core/ports.Platform`，`core/app` 组装，`core/cmd/octact` 负责版本命令。`checks` 对六目标运行 `go list -deps`，检查实际导入、反向依赖和原生依赖。核心层仅 `transport` 可直接导入 `net` 与 Yamux，`identity` 通过 TLS/X.509 间接依赖 `net`。各平台的隧道适配文件可直接使用 `net`。
- `core/internal/update` 的 `github.go` 和 `command.go` 可直接导入 `net/http`，由本机更新命令使用。版本查询、启动节点和加载工作台不会触发发布查询。业务 RPC、管理 RPC 与 MCP 都没有更新入口。各平台测试用本地模拟响应和真实 Go 启动器验证升级、回滚与中断恢复。
- `core/internal/protocol` 按 [v1.schema.json](../architecture/v1.schema.json) 校验。`docs/architecture/embed.go` 只嵌入这一个源文件。编译器不加载外部引用。`Decode` 与 `Encode` 验证请求、hello、attach、取消及独立错误。用 `Bind` 保存请求快照，再用 `Call.DecodeResponse` 或 `Call.EncodeResponse` 校验方法专属成功结果或同 id 的错误。独立错误允许 null id，不能用它完成调用。
- `ReadControl`、`ReadAttach` 只切帧，随后按预期类型解码。写入前先编码。`CheckAttach` 核对关联字段，`ReadAcceptance` 和 `ReadChunk` 处理确认与数据帧，日志块再用 `DecodeLogLine` 验证。错误后由调用方终止相应流，禁止盲重放。编解码器不跟踪连接、先后顺序、证书、令牌时效、权限、文件摘要或流生命周期。
- JSON 层拒绝重复键、孤立代理、非法编码、U+FFFD 与深度超过 32 的容器。对精确数值校验设置资源上限，单个数字最多 1024 字节，十进制指数绝对值最多 1024，拒绝浮点溢出。另检查私网地址、流标识、部分路径与区域约束、字节总数及 PTY 游标等。运行时另做文件系统、策略和会话裁决。
- [向量](../architecture/v1.vectors.json)先验结构，再用生产代码测试线消息往返和错误路径。MCP Input 仅验结构。[策略样例](../../examples/policy.example.yaml)检查 YAML、[策略 Schema](../architecture/policy.schema.json)及默认拒绝项，不访问实际策略位置。

## M1.2 隔离配对与传输（历史里程碑）

在隔离环境执行 `go test -count=1 -v ./core/internal/identity ./core/internal/transport`。正式测试只用 127.0.0.1 随机端口、临时目录、测试密钥库与本机策略替身。输出只保留协议、流号、顺序和判定。运行 `go build -mod=readonly ./core/...` 验证未链接到平台入口的库，六目标分别执行。交付入口的依赖仍应独立检查。

- `identity.Open` 要求平台 Vault 先验证私有目录、独占实例并提供独立的 32 字节受保护密钥。新建只接受空目录。身份和两个方向的授权簿分别使用标准库 AES-GCM 随机 nonce 与文件名附加认证数据，写入临时文件、刷盘后改名。授权簿分别递增世代。密钥、身份或授权簿打不开时拒绝工作。未提供真实系统密钥库、账户 ACL、跨进程锁、抗存储回滚或断电恢复保证。
- `transport.New` 后默认闭锁。可信宿主注入 Gate 并显式 Activate，策略切换、暂停或关闭必须先 Stop。Gate 负责已认证本机身份、提示与急停就绪、邀请范围与策略快照、路由和审批权限。出站放行绑定别名、完整 pin 和授权世代，忘记时宿主还须清除对应策略条目。可信界面只通过 Reveal / Confirm 交付邀请和独立核对目标指纹，B 端对 Pending 复核来源并 Decide，关闭审批必须明确拒绝。Withdraw 撤回邀请与待批。已烧毁令牌只保留限时摘要。A 落库失败需 B 端撤销残留后重新配对。
- 每次 Activate 建立独立的操作集合，从本机确认、退避、拨号和入站握手开始登记。Stop 同步闭锁和取消，复用策略世代也不继承旧操作。授权簿单写者串行，磁盘操作不占节点状态锁。吊销立即使旧租约和路由失效，新增授权须在写后复验。写入期间拒绝重新激活。写失败闭锁到重新打开，若存在加密恢复记录则恢复较小授权集，记录不可读时拒绝启动。若连恢复记录都无法写入，必须由本机管理者先排障并复核磁盘授权，不能假定吊销已持久化。阻塞存储测试只验证先后顺序，未验原生急停时延。
- Accept 只接管一条已接入的 TCP 连接，未实现监听器。TLS 解析前最多允许每来源 16 条、实例 64 条并发接入，首流建立或失败后归还。ClientHello 必须指定唯一 ALPN。普通会话另限每来源 8 条、实例 32 条并发握手。配对在证书交换前扣除来源和实例次数，验叶后计指纹，各来源和各指纹每分钟 5 次、实例 30 次，含失败。普通会话不扣配对次数，配对次数耗尽不阻止已授权重连。未分类接入资源耗尽仍拒绝新连接。Connect 仅接受已有且策略放行的出站别名。Reconnect 只重试 TCP 不可达，身份、策略和版本失败停止，不发送旧请求。
- 每条会话独立绑定租约、控制流、请求 ID 和附件表。最多 16 个在途、8 条数据流、4 个待配、每流 4 块，4096 个不同请求 ID 后关闭以限制历史占用。单写者通过原子认领区分未发与写入中。排队取消或超时跳过该帧，已发按原 ID 取消并收终态，帧写失败关闭会话且不重发。控制写有独立队列，数据按块共享 16 MiB/s 节奏，无法保证 TCP 严格优先级。调用方必须遵守取消并等待终态才提交内容。合成日志测试才安装处理器，产品能力仍为空。真实文件、进程、转发、GUI、业务审计、管理 IPC 和跨平台互连均未在此阶段交付。

## M1.3 离线路径端口

仅 Linux 与 Darwin 平台适配器使用 Go 团队维护的 `golang.org/x/sys/unix` v0.51.0（BSD-3-Clause，无新增传递模块）。它提供标准库未公开的 Darwin Openat 与 Linux Openat2 及挂载限制常量。Windows 使用标准库 syscall，core 禁止依赖 x/sys。发布时须附模块 LICENSE。

离线来源为已缓存的 Go 模块归档 `cache/download/golang.org/x/sys/@v/v0.51.0.zip`，SHA-256 为 `10f9cb628114e11cc863455fadc93013e1b666dc99267c37eb9125dabab4b02c`，同时以 go.sum 和 go mod verify 复核。原生调用直接影响路径隔离，升级须复查句柄、链接及挂载测试。离线校验不覆盖新公布的漏洞，接入可信漏洞库后须按上文补测两个 Unix 目标。

本机集成器仅为 Codex 配置解析和生成引入 `github.com/BurntSushi/toml`，锁定 `v1.4.1-0.20240526193622-a339e1f7089c`。MIT 许可，模块没有额外运行依赖。使用既有离线 Go 模块缓存，模块 zip SHA-256 为 `f15f0ca7a3c5a4275d3d560236f178e9d735a084534bf3b685ec5f676806230a`。分发前附该版本 COPYING，复核上游维护状态和漏洞信息。离线模块校验不代表已完成漏洞库查询。
