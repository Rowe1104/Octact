# 本机管理与单向配对

**M1.5 用户态管理接口。** 启动与环境限制见[实例指南](../development/runtime.md)。 下列步骤是实现与验收用例。A 是控制端，B 是被控端。管理命令只操作发起机器的本地实例，不接受远端目标。连接前先核对实例归属。对应[三条 IPC](overview.md)、[线协议](protocol-and-mcp.md)与[策略](policy.md)。

## 端点与授权

`octact pause` 独占 stop 通道，其他管理命令走 admin。每个 admin 请求有新的 UUIDv7 request_id，包括只读请求的关联号。写请求按本机调用身份、实例和 request_id 去重。admin 的 verb 是下表首词，args 为去掉 `--` 后的等名字段，第二个词放 action。开关为布尔，scopes/grant 为去重字符串数组，generation 为正整数，其余选项为字符串。--json 只控制呈现，不透传。未列字段拒绝。ID 为不透明申请号，FP 为完整 43 字符公钥指纹。成功未列返回值时为 `{"ok":true}`，错误与[入口](interfaces.md)同形。

| 本机语法 | 结果或动作 |
| --- | --- |
| identity | {instance,name,os,fp}，本机另行交换 fp，绝不输出私钥 |
| inspect | {enabled,listen,paused,policy_valid,audit_ready,indicator_ready,residual_count}，只读安全状态，独立于业务 status |
| pending | {items:[{id,fp,name,os,scopes,expires_at}]}，仅本机待批记录，包含握手得到的完整 fp |
| peers --direction inbound 或 outbound | {items:[{name,fp,generation,scopes,enabled}]}。入站 scopes 是实际授予，出站 name 是本机别名，scopes 为最近已知值或 null，enabled 表示该方向允许路由，不证明在线 |
| serve --listen IP:PORT 或 serve --off | 显式绑定本机私网/回环地址或关闭入站，原子更新 server，失败保持关闭。关闭清邀请、待批、连接与租约 |
| invite --grant readonly[,SCOPE...] | 受 default_scopes 默认值和 inbound_max_scopes 上限约束。省略 --grant 用默认，空集合拒绝。{expires_at,scopes}，秘密另走一次显示通道 |
| pair --name ALIAS --stdin | 当前终端无回显读一行 URI，禁止脚本管道和重定向。args 用 name 与 uri，省略 stdin。client_name、client_os 来自 identity。预算最多 300 s。成功返回 {node_id,scopes}，仅保存出站记录 |
| approve --id ID --fp FP 或 reject --id ID | 仅处理该待批项。批准时比对证书与独立核对的指纹、申请号、策略世代、剩余时间和实际呈现的权限。世代变化或超时作废 |
| grant --fp FP --generation N --scopes readonly[,SCOPE...] | 仅替换对应入站设备的整组授权，不修改全局上限。必须本机重新确认，扩权明确列差异并重核完整 fp。返回 {generation,scopes} |
| revoke --fp FP 或 forget --name ALIAS | 前者吊销本机入站授权，后者忘记出站并清理对应 outbound_targets 条目。两者分别使该方向当前连接、句柄、工作与缓存失效 |
| policy check 或 policy apply | 校验固定位置 policy.yaml 或原子加载已审核版本，不接受调用方任意路径。check 返回 {valid:true} 或标准错误，apply 校验后返回 {generation} |
| audit search --from UTC --to UTC | Phase 3 本机审计检索，另可选 --direction、--subject、--method、--request_id、--result、--cursor、--export ABS，返回 {items,next_cursor}。每页最多 100 条，按 UTC、序号倒序。起含止不含，游标绑定主体、条件与快照，过期显式失败。导出由本机确认后仅写脱敏结果 |
| pause 或 resume | 置位无确认，恢复需本机审核与确认。恢复只解除闭锁，不改 enabled，不续旧会话 |

查询结果有界，邀请与申请各最多 1 个，每方向最多 64 个配对对象，时间为 UTC 毫秒。反复签发废弃原邀请，待批期间拒绝新签发 ERR_BUSY。命中令牌时锁内移除可用摘要并建立仅属于当前握手的待批项。拒绝、关闭审批、断开、到期、暂停和关入站均清待批且不退码。已过期报 ERR_PAIR_EXPIRED，拒绝 ERR_AUTH_FAILED。grant 要求世代相等，冲突返回 ERR_REQUEST_CONFLICT 并重读列表。更新先隔绝该设备旧世代，再取消工作与租约，完成后仅允许新世代重连，不影响其他设备。权限变更不续用旧的请求结果。

## 桌面宿主的本机管理扩展

下列扩展只走经过实例身份验证的 admin 通道，不进入 CLI、节点 RPC 或 MCP。桌面工作台的网络访问仍通过 api 的固定状态和体检方法。

- `workbench {}` 回读 `{status,name,os,pending,active,policy,routes,mode,listening,network,application}`。status 与 inspect 同形，pending 为当前申请号或空字符串，application 为该申请的匿名名称、申请号、范围与到期时间，无待批时为 null。readIdentity 从这次回读同时取得入站权限上限与待批摘要。读失败或换代期间禁用签发和批准。active 仅含受控来源与方法，policy 仅含路径、世代、出站目标、权限上限、保护规则、程序列表与读写根。routes 返回别名、已知端点、作用域、放行标志和本机匿名审计主体。mode 区分 desktop、restricted 与 unregistered。listening 回读实际监听对象，只有桌面提示有效、未暂停、已配置开启且正在监听才向页面报告入站开启。受限窗口只允许附加到同样受限、没有监听和提示登记的实例。
- `invite {mode}` 仅接受 lan 或 cross，启用只读临时分享，仍经 reveal/shown。workbench 的 network 返回空串或 lan、cross、joining、offering、approval、paired，只描述分享与配对进度。通过 `cancelconnect {}` 取消组网或出站跨网，结束分享走 serve --off。签发与取消分别保留 admin.invite 和 admin.pair 审计。routes 的 temporary 标志指示只读临时路由。v2 邀请在原生面板核验主机指纹时确认仅本轮放行，入站仍需核对完整身份。双方的临时许可只在本轮生效，不写配对簿或 outbound_targets。实际状态成功前不能标为在线。上表中的持久配对和显式放行是 v1 手工模式。
- `route {name,fp,enabled}` 按当前出站簿复核指纹，确认后仅修改一个 outbound_targets 条目。按 UUIDv7 去重，记入 admin.policy，重新校验并加载。桌面发起 forget 时还要匹配原指纹，revoke 时还要匹配原入站世代。

## 邀请显示与输入

签发前须有已认证且独占的系统可信显示面。Daemon 通过同一 admin 连接的同一非零 channel 发一次 kind=1 私密事件 `{op:"reveal",request_id,uri}`，先于普通终态。仅限 invite 的本机原生宿主或直连交互 CLI 接收。宿主显示在原生面板；CLI 直接写控制终端设备，绝不走 stdout、stderr、日志、持久结果或 WebView。接收方显示后 5 s 内回同 channel 的 `{op:"shown",request_id}`，确认前拒绝消费，缺少终端、录制风险不可控、超时或断链则作废。--json 也不能抑制独立私密显示要求。关闭显示后清缓冲，重复 request_id 不再显示，丢失须重签。托盘和浏览器只见有效期与范围。A 端由同等可信的原生输入框或无回显 TTY 输入，禁止 URL 自动唤起、命令行参数、剪贴板自动读取与历史记录。终端滚屏、录屏及同账号进程可能泄露秘密，不能保证物理清除，应使用可信私人环境。

## 从默认关闭到吊销

以下使用模拟 IP 和别名，尖括号代表前一步读得的实际值，替换后使用。每一步均在标明的本机执行。双方先启动安全提示与急停入口。默认模板中 inbound_max_scopes 只有 readonly，故首次只读配对，无需扩大权限。

1. A 和 B 各执行 `octact identity` 与 `octact inspect`，确认初始 enabled=false、paused=false、policy_valid=true，互相通过独立可信渠道核对完整公钥指纹。B 选择本机实际私网地址，签发并安全交付一次邀请。

   ```text
   octact serve --listen 10.20.0.8:7680
   octact invite --grant readonly
   ```

2. A 执行 `octact pair --name bench-b --stdin`，在无回显提示中输入，重新核对显示的 B 指纹与身份，保持命令等待。B 在本机另一终端执行以下命令。确认 A 指纹和授权，若不符执行 `octact reject --id <ID>` 并停止。

   ```text
   octact pending
   octact approve --id <ID> --fp <A_FP>
   octact peers --direction inbound
   ```

3. A 待成功回包且落库后查 `octact peers --direction outbound`。此时出站路由仍未放行，status 应报 ERR_TARGET_DENIED。A 管理员在本机受保护的 policy.yaml 把 `outbound_targets: []` 改为 `outbound_targets: [bench-b]`，保留其他字段。确认别名仍对应已核对的 B 指纹及调用者 ACL 后执行以下命令。B 无权反控 A，A 无需开启入站。

   ```text
   octact policy check
   octact policy apply
   octact status --target bench-b --json
   ```

4. 仅在获准测试增减权的隔离环境，B 将 inbound_max_scopes 改为 [readonly, sync]，check、apply 后既有 A 仍只有 readonly。以下每次使用刚查询的 generation。空读写根仍禁止传文件。收紧后复测 sync.apply 拒绝，其他设备权限不变。未获扩权授权可直接执行吊销。

   ```text
   octact peers --direction inbound
   octact grant --fp <A_FP> --generation <N> --scopes readonly,sync
   octact peers --direction inbound
   octact grant --fp <A_FP> --generation <NEW_N> --scopes readonly
   octact revoke --fp <A_FP>
   ```

5. 先让 A 在 B 仍监听时验证吊销后不能认证。B 恢复初始上限并 check、apply，执行 `octact serve --off`。A 确认旧连接失效、不可再访问，再执行 `octact forget --name bench-b`，检查别名及路由均已消失。不要把关闭入站当作吊销凭据。

## 故障与修复

- 首次配对回包丢失或 A 落库失败，待确认指纹不具备普通握手资格。B 在本机查入站记录并吊销可能已写入的授权。A 清理未完成记录，双方重新核对后使用新码。成功落库的既有 pin 才能在路由已放行时做普通 mTLS 与 status 核实。
- 暂停时仅保留本机 inspect、identity、pending、peers、reject、revoke、forget、serve --off、pause、policy check/apply 和满足条件的 resume。配置错误时进入最小修复模式，依赖安装时独立管理 ACL，仅保留 inspect、pause、policy check/apply。若 ACL 自身损坏，保持停服，系统管理员从可信安装基线修复，禁止临时开放套接字。
- 本机管理员先检查 inspect，修复固定目录权限、配置、审计和残留问题，再 check、apply、inspect。加载成功仍保持暂停，可先 serve --off 再 resume。恢复要求独立可信确认和可用急停入口。任一步失败保持闭锁。admin、stop 与业务 api 物理分开，不向 MCP、远端或执行账号转授。
