# 离线会合与同端口 QUIC 实验

仅在本机受控测试中使用。入口为本目录的 Go 测试，要求同时启用 `octact_native` 和 `octact_ice_lab`。根模块不引入 Pion，默认构建和单独启用 `octact_native` 均不提供此入口。没有新增产品命令、远端管理操作、MCP 工具或持久偏好。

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
go test -tags="$tags" -count=30 -timeout=5m -v .
GORACE=atexit_sleep_ms=0 go test -tags="$tags" -race -count=3 .
```

`TestEndpoint` 只在测试启动的两个子进程中运行，父进程直接运行该项会跳过。测试控制器为每一侧创建独立临时目录与合成身份，使用模拟平台能力，状态中仍有运行主机的系统字段。不要保留实例、私有管道内容或状态正文。结束测试即退出并删除临时目录。回退到 [P2 入口](../../../docs/development/build.md) 时无需迁移数据。

## 一轮的约束

1. 两个子进程分别在 `127.0.0.1` 绑定一个随机 UDP 端口。控制器单独指定双方证书指纹、唯一发布端点对、随机轮次、角色和共同截止。映射组由控制器另开固定回环转发端口，内外端口分开记录。缺映射返回 `ERR_NODE_UNREACHABLE mapping_required`。
2. 双方各自收集一个 UDP4 host 候选。B 生成 offer，A 校验后生成 answer，回卡带原始 offer 的 SHA-256。两份限长规范 JSON 仅含类型、轮次、双方身份与端点、截止和各自临时 ICE 凭据，须经可信保密渠道交换。实验用私有管道模拟离线拷贝与手动开始。摘要只绑定原文，无法证明发送者身份。拒绝跨轮、过期、目标不符和重复字段。缺卡返回 `ERR_NODE_UNREACHABLE signaling_required`。
3. B controlling，A controlled。Pion ICE v4.4.11 独占原始套接字。合成接口只交出已绑定套接字，关闭 mDNS、TCP 和外部服务。每次发包锁定已批准端点，先过滤来源再交给 Pion。仅有标准 ICE 端到端 STUN 检查。没有 DNS、扫描、端口推测、STUN 服务器、TURN 或自动回退。失败返回 `ERR_NODE_UNREACHABLE udp_unconfirmed`，取消返回 `ERR_CANCELLED`。
4. 选中地址对必须成功且获提名。复核绑定、发布和实际来源，单独处理 Pion 缓存原始本地端口的情况。仅将一对一报文适配器交给 quic-go v0.67.0，拒绝换目标与截断前缀。双方复用 P2 的 TLS 1.3 双向证书固定、禁用会话恢复和 0-RTT。只有握手后才允许通过专用流兑换邀请、回查或读取完整状态。
5. **会合不授予访问权。** 本机认证 API 单独签发 P2 v3 单向邀请。反向须另签，已消费邀请不可再兑。相同发布地址下重启仍需新一轮 ICE，已持久化的撤销和反向授权分别生效。地址漂移不接受新来源，必须关闭原路径、重新指定地址、重新换卡和签发。换址不等于撤销旧地址组合的权限。

## 验收范围

- `TestOffline` 覆盖冷启直连、双方已知映射且须各自先出站、硬阻断、源端口与约定不符、首个检查触发取消、提名后本机证书与批准指纹不符、状态成功后漂移再换代、双方进程重启。检查双方真实端口、转发方向、单读者、退出重绑、运行记录清理、分方向授权与撤销，以及审计和诊断脱敏。
- `TestLateReceipt` 在签发端替换授权表后暂停响应。调用方取消并确认 `ERR_OUTCOME_UNKNOWN` 后才放行迟到响应。核对本机尚无出站授权，用原卡回查原授权 ID，读取状态并验证撤销。签发端只收到一次兑换和一次回查。实际结果未知时禁止重兑，回查也无法确认时应由签发端撤销。
- `TestNoExchange` 覆盖未知映射、无卡、轮次及候选不符，要求零发包。`TestCard` 检查输入边界，`TestDatagram` 检查错误目的陷阱和超长报文。应用计数与网关观测不能代替系统抓包。
- 每轮批准窗口 30 秒，控制器对子进程另设 12 秒上限。正常 ICE 预算 3 秒，阻断 350 毫秒。漂移用例在本机 API 调用方等待 300 毫秒，验证无成功状态并观察网关改写与收包过滤，不从超时推断真实网络原因。
- 仅覆盖合成 IPv4 回环，不支持实际 NAT 发现、交互式换卡、自动恢复、IPv6 ICE、路径竞速、VPN、跨机、长稳或吞吐结论。交叉编译不能作为目标系统原生验收。
