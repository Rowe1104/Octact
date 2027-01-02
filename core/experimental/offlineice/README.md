# 离线会合与同端口 QUIC 实验

本目录提供受控回环测试、[p3status 单对端只读实验](P3-FIELD.md)和 [p3courier 前台文件换卡](P3-COURIER.md)，要求同时启用 `octact_native` 和 `octact_ice_lab`。根模块不引入 Pion，默认构建和单独启用 `octact_native` 均不提供此入口。没有新增产品命令、远端管理操作、MCP 工具或持久偏好。

**观察结果不能证明身份，也不授予发包或访问权限。** 下文的两个观察测试各用一个独立入口，均需单独的端口许可。独立命令默认不观察，只接受显式许可的单个对端。删除任一标签即可停用全部实验。

## 在仓库根目录复验

需本机已有 Go 1.27.5 和两个模块锁定的依赖缓存。普通测试包含真实 UDP 回环和本机认证 API。请在仅允许回环的隔离环境中运行，不使用已有实例。以下命令使用 POSIX shell，竞态检测另需本机支持 CGO。

根目录的 `go test ./...` 不进入嵌套模块。实验模块用 `replace octact => ../../..` 引用同一工作树。Go 1.27.5 单独在子模块执行 `go mod verify` 会为本地 `octact v0.0.0` 报 `missing ziphash`。仅在校验缓存时用仓库外的临时工作区把两份源码列作主模块。两份本地源码由 Git 核对，分别在关闭工作区时检查各自的依赖清单与校验和文件。

```sh
export GOPROXY=off GOWORK=off GOFLAGS=-mod=readonly
go mod verify
go mod tidy -diff
(
  set -e
  root="$PWD"
  temp=$(mktemp -d "${TMPDIR:-/tmp}/offlineice.XXXXXXXX")
  trap 'rm -f "$temp/go.work" "$temp/go.work.sum" && rmdir "$temp"' EXIT
  (cd "$temp" && go work init "$root" "$root/core/experimental/offlineice")
  GOWORK="$temp/go.work" go mod verify
)
go test -count=1 -tags=octact_native -run '^TestInviteQUICProcesses$' ./core/app
cd core/experimental/offlineice
tags=octact_native,octact_ice_lab
go mod tidy -diff
go vet -tags="$tags" ./...
go test -tags="$tags" -count=1 -timeout=6m -v ./...
GORACE=atexit_sleep_ms=0 go test -tags="$tags" -race -count=1 -timeout=6m ./...
```

`TestFieldProcesses`、`TestFieldTiming` 和 `TestFieldBOM` 需要普通账户和私有临时目录。Windows 的测试临时目录须在符合[私有目录要求](P3-FIELD.md)的本地非系统 E 盘。每个子进程使用专用目录中的测试程序副本，核对程序旁创建的实际临时目录及退出后的目录内容。`TestFieldFullPipe` 保持管道打开且不排空，检查超时、退出、重绑和清理。Unix 另测 SIGINT，Windows 的进程级中断需原生复验。Linux CI 在根模块执行双标签定向测试，并显式进入本目录执行 vet 与 race。

`TestEndpoint` 只在测试启动的两个子进程中运行，父进程直接运行该项会跳过。已知地址与签名观察的测试控制器为每一侧创建独立临时目录与合成身份，使用模拟平台能力，状态中仍有运行主机的系统字段。不要保留实例、私有管道内容或状态正文。结束测试即退出并删除临时目录。回退到 [P2 入口](../../../docs/development/build.md) 时无需迁移数据。

## 双进程签名检查，止于提名

在上述隔离环境中进入本目录，运行 `go test -tags=octact_native,octact_ice_lab -count=1 -v -run '^TestSignedChecksOnly$' .`。加 `-race` 可复验竞态。该路径仅在测试程序内可用。

两个子进程各绑定一个不同的 `127.0.0.1` UDP 端口。测试控制器通过私有管道分发本轮明确同意的地址对、方向、截止、对端指纹和公开证书，转交标准实验的签名 offer、签名 answer 和发起方对答卡摘要的签名。双方直接使用原绑定，收发只允许符合角色的 ICE Binding 报文。Pion 成功提名后双方核对候选对并关闭，不交出数据通道，不签发邀请、不启动 QUIC 或读取状态。

`direct` 要求只有发起方发出 USE-CANDIDATE，双方均获提名。`no_reply` 在两端收到真实请求后丢弃，要求双方均有发送和丢弃，未收到应答、未提名。其余拒绝用例要求两端零发送。每轮核对审计、无配对文件、子进程退出和端口重绑。该测试只证明本机同 IP 异端口的检查流程，不涉及网关、外部观察、现场授权或非回环可达性。既有业务实验仍单独执行 P2 鉴权。

## 标准 Binding 与四进程复验

`TestStandard` 显式选择独立实验，和下方 `TestObserver` 的签名观察点互不回退。两种模式都只接受精确的 `127.0.0.1` 或 `::1`，同一轮仅一个地址族。无可用公钥、独立端口许可、可信私有介质或同族回环时应停止。无需配置真实网络、外部 STUN、DNS 或账号。

### 单独运行

在仅允许回环的隔离环境中进入本目录，使用已有依赖缓存。文件介质要求本地文件系统支持硬链接、目录 0700 与文件 0600。Windows 上跳过四进程矩阵和文件介质用例，直接启动角色时仍会检查权限，无法确认则拒绝运行。交叉编译不能证明该介质可用于 Windows。

```sh
GOWORK=off GOPROXY=off GOFLAGS=-mod=readonly go test -tags=octact_native,octact_ice_lab \
  -count=30 -timeout=6m -run '^TestStandard$' -v .
```

也可绕过矩阵进程直接运行四个角色。下例用 Python 3 创建临时目录、启动并等待四个测试程序，父进程不生成身份、分配端口、搬运卡片或执行状态调用。每族应有四个 PASS。异常中止时清理本轮私有目录，重跑必须使用全新目录。

```sh
GOPROXY=off GOWORK=off GOFLAGS=-mod=readonly python3 -c '
import os, pathlib, subprocess, tempfile
os.umask(0o077)
with tempfile.TemporaryDirectory() as tmp:
    lab = pathlib.Path(tmp).resolve() / "lab"
    subprocess.run(["go", "test", "-c", "-tags=octact_native,octact_ice_lab", "-o", lab, "."], check=True)
    for family in ("udp4", "udp6"):
        root = lab.parent / family
        (root / "service").mkdir(parents=True)
        jobs = []
        for role in ("a", "binding", "b", "gateway"):
            medium = root / "service" if role == "binding" else root
            env = dict(os.environ, OCTACT_STUN_ROLE=role, OCTACT_STUN_DIR=str(medium),
                       OCTACT_STUN_CASE="standard", OCTACT_STUN_FAMILY=family,
                       QUIC_GO_DISABLE_RECEIVE_BUFFER_WARNING="true")
            jobs.append(subprocess.Popen([lab, "-test.run=^TestStandardRole$", "-test.timeout=20s"], env=env))
        if any([job.wait() for job in jobs]):
            raise SystemExit("role failed")
        print(family, "complete")
'
```

### 准入与观测

1. 两端 `b`、`a` 分别建立临时实例，各自生成节点身份、持有私钥并绑定唯一业务 UDP 套接字。经受信私有介质预置对端证书指纹和公开叶证书。合成网关 `gateway` 依据独立的内侧绑定声明预留两个外侧端口，发放单轮的准确地址对、观察入口和 30 秒截止。身份、方向、地址与轮次均在收卡前确定。地址许可缺失、指纹不符、禁用或过期时，连观察请求也不发送。
2. `binding` 进程只从 service 子目录取得两个允许的网关源端口。它用 Go 标准库独立处理 28 字节 Binding 请求，校验 FINGERPRINT，按实际来源生成仅带 XOR-MAPPED-ADDRESS 的成功响应。它无需知道端点身份、ICE 凭据或轮次。Pion 客户端只向单一入口发送一次，最多等待 500 毫秒，核对来源、事务、完整报文与唯一映射，接受可选的末尾 FINGERPRINT。其他属性（含私有证明）在这个最小子集内拒绝。**观察只可否决已有许可**。结果不符即停止，不从回包或卡片学习新目的地。
3. 结束观察读者后，Pion ICE 独占原绑定，双方采集完再用一次性文件交换短期卡。复用节点叶证书、`config.MatchesPeer` 和标准库 Ed25519，在规范 JSON 前附加 64 字节签名，签名输入包含专用前缀和完整正文。B 发 offer，A 的 answer 绑定完整签名 offer 摘要。验证双方角色、目标、轮次、截止、凭据和唯一地址对，双方确认通过才检查。卡片签名不提供保密性，接收后移除卡片与邀请文件。禁止把介质内容、邀请或诊断正文复制到日志。
4. 提名后沿相同 UDP 绑定进入下文 P2 只读流程。各端仅调用自己的本机认证 API，分别签发、兑换并读取双向完整状态，复验重兑拒绝、单向撤销与反向独立可用。标准观察、签卡和提名均不能替代 QUIC 的双向证书核验与应用授权。

### 结果解释

- `standard` 验证双向只读状态。`drift` 在双向成功后更换来源，旧路径上两侧查询都不得成功。`dependent` 在检查期改变来源，必须有过滤记录且无业务流量。`block` 在网关丢弃全部对端包，要求有丢包且无业务流量。ICE 常规预算 3 秒，阻断 350 毫秒，漂移查询 300 毫秒。私有介质每个进程等待上限 15 秒。
- `disabled`、`expired`、`unapproved`、`wrongpin` 要求零发包。`wrongsource` 将正确回包从另一端口送达，双方各过滤一包后超时。`wrongtx` 改写事务，端点立即拒绝。这两组及 `timeout`、`mismatch`、`absent`、`tampered`、`redirect` 允许两端各一次观察，禁止对端发包。最后一组的答卡签名有效，但改用了未经批准的端口。日志中的 `probes` 单列观察，`sent` 仅统计对端发送。
- `TestStandardBinding`、`TestStandardCards`、`TestStandardScope` 和 `TestPrivateMedium` 检查模式混用、格式、签名、换轮、过期、取消、授权范围、介质权限、覆盖与超长输入。四角色信任本机同一用户的私有目录、各角色进程、预置指纹、网关许可与同步信号。服务子目录只用于分离输入，同一系统用户仍能访问其他目录。文件模拟离线传递，没有验证不可信本机进程或人工跨机交接。
- 标准互操作证据只覆盖上述最小 Binding 报文与独立实现。真实部署仍需要独立可信的映射准入办法、保密换卡渠道、获准服务与双机网络样本。本实验无法由普通 STUN 推断某端口归谁所有。没有这些条件就停止，不猜端口或退回其他模式。

## 测试专用签名观察点

`TestObserver` 在两个地址族分别启动两个端点进程。控制器持有私有管道，兼任模拟网关和观察点，预先知道本轮身份与端口。该模式与标准服务不兼容。观察默认关闭，显式启用时只接受单一回环入口和临时 Ed25519 公钥。

1. 初始计划要求两个发布地址均为空。两端各自从原绑定发一次 Binding，网关按两个准确的内侧绑定转发。观察点从收包源生成 XOR-MAPPED-ADDRESS，用实验属性 `0xc001` 签署双方身份、角色、轮次、截止、事务与观察结果。请求不含身份。端点在 500 毫秒或更短的调用截止内核对来源、事务、规范编码、FINGERPRINT、签名和同族回环地址。
2. 两侧观察结束后，控制器通过私有管道分别给出网关预留的唯一端口对。端口许可来自网关的预留记录，独立于观察结果与卡片。本地观察必须与许可相符。两张卡 `offer-2` 和 `answer-2` 都带双方端点与各自的观察证明，回卡另含原始 offer 摘要。签名有效也不能填补缺失许可或修改目标。身份依赖预置指纹，卡片依赖可信保密管道。
3. 两种观察模式均须先释放观察读者并清除截止，再通过一次 `UDPMux.GetConn` 将原绑定交给 Pion，无额外读取循环。这样可在普通接口枚举过滤 `::1` 的情况下使用 IPv6 回环。每端只发布一个重写端口的 host 候选。失败后退出，不做端口猜测、刷新、扫描或降级。

## 已知地址对照与共同约束

1. 两个子进程分别在 `127.0.0.1` 绑定一个随机 UDP 端口。控制器单独指定双方证书指纹、唯一发布端点对、随机轮次、角色和共同截止。映射组由控制器另开固定回环转发端口，内外端口分开记录。缺映射返回 `ERR_NODE_UNREACHABLE mapping_required`。
2. 双方各自收集一个 UDP4 host 候选。B 生成 offer，A 校验后生成 answer，回卡带原始 offer 的 SHA-256。两份限长规范 JSON 仅含类型、轮次、双方身份与端点、截止和各自临时 ICE 凭据，须经可信保密渠道交换。实验用私有管道模拟离线拷贝与手动开始。摘要只绑定原文，无法证明发送者身份。拒绝跨轮、过期、目标不符和重复字段。缺卡返回 `ERR_NODE_UNREACHABLE signaling_required`。
3. B controlling，A controlled。Pion ICE v4.4.11 独占原始套接字。合成接口只交出已绑定套接字，关闭 mDNS、TCP 和外部服务。每次发包锁定已批准端点，先过滤来源再交给 Pion。已知地址组只有 ICE 端到端 STUN 检查。所有模式都没有 DNS、扫描、端口推测、外部 STUN 服务器、TURN 或自动回退。失败返回 `ERR_NODE_UNREACHABLE udp_unconfirmed`，取消返回 `ERR_CANCELLED`。
4. 选中地址对必须成功且获提名。复核绑定、发布和实际来源，单独处理 Pion 缓存原始本地端口的情况。仅将一对一报文适配器交给 quic-go v0.67.0，拒绝换目标与截断前缀。双方复用 P2 的 TLS 1.3 双向证书固定、禁用会话恢复和 0-RTT。只有握手后才允许通过专用流兑换邀请、回查或读取完整状态。
5. **会合不授予访问权。** 本机认证 API 单独签发 P2 v3 单向邀请。反向须另签，已消费邀请不可再兑。相同发布地址下重启仍需新一轮 ICE，已持久化的撤销和反向授权分别生效。地址漂移不接受新来源，必须关闭原路径、重新指定地址、重新换卡和签发。换址不等于撤销旧地址组合的权限。

## 验收范围

- `TestObserver` 各族覆盖正常授权、目标相关源端口、提名后漂移、禁用、静默超时、已过期、缺卡、篡改候选、无效签名。禁用和已过期的 `probes` 与 `sent` 均为零。其余各端仅一个观察请求，`sent` 单列发往对端的 ICE 与业务报文。检查子进程及网关全部端口可重绑。`TestReceipt` 与 `TestObservationScope` 复验事务、规范编码、换代、授权范围、读者取消和拒绝预填。
- `TestOffline` 覆盖冷启直连、双方已知映射且须各自先出站、硬阻断、源端口与约定不符、首个检查触发取消、提名后本机证书与批准指纹不符、状态成功后漂移再换代、双方进程重启。检查双方真实端口、转发方向、单读者、退出重绑、运行记录清理、分方向授权与撤销，以及审计和诊断脱敏。
- `TestLateReceipt` 在签发端替换授权表后暂停响应。调用方取消并确认 `ERR_OUTCOME_UNKNOWN` 后才放行迟到响应。核对本机尚无出站授权，用原卡回查原授权 ID，读取状态并验证撤销。签发端只收到一次兑换和一次回查。实际结果未知时禁止重兑，回查也无法确认时应由签发端撤销。
- `TestNoExchange` 覆盖未知映射、无卡、轮次及候选不符，要求零发包。`TestCard` 检查输入边界，`TestDatagram` 检查错误目的陷阱和超长报文。应用计数与网关观测不能代替系统抓包。
- 已知地址与签名观察的每轮批准窗口 30 秒，控制器对子进程另设 12 秒上限。正常 ICE 预算 3 秒，阻断 350 毫秒。漂移用例在本机 API 调用方等待 300 毫秒，验证无成功状态并观察网关改写与收包过滤，不从超时推断真实网络原因。
- 已知地址组仅覆盖 IPv4，两个观察组覆盖同族 IPv4、IPv6 合成回环。未验证实际 NAT 发现、交互式换卡、自动恢复、路径竞速、VPN、跨机、长稳或吞吐结论。交叉编译不能作为目标系统原生验收。
