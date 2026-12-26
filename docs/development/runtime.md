# M1.5 用户态实例

同一二进制提供 Daemon、CLI 与 stdio MCP。首次运行使用所有者独占的空目录，后续命令指定同一路径。Windows 使用用户 DPAPI。Linux 与 macOS 管理员须预置独立的 32 字节随机二进制密钥文件，权限 0600，通过 `OCTACT_KEY_FILE` 传绝对路径。单独存放密钥目录，远离数据根、安装目录和实例树，不把密钥内容放入环境变量。UDS 路径过长时选用短的私有目录。

```text
octact version
octact daemon --instance-dir E:\Private\node-b --name bench-b
octact inspect --instance-dir E:\Private\node-b --json
octact status --instance-dir E:\Private\node-b --target local --json
octact mcp --instance-dir E:\Private\node-b
```

Daemon 在前台运行，后续命令另开终端执行。未指定目录时使用系统用户配置目录的 Octact/default。普通客户端可通过单实例锁自动拉起，急停只连已运行的 stop 端点。初装生成 policy.yaml、身份、请求库、审计链和锁存文件。异常退出按暂停启动。策略损坏时仅有 inspect、pause 和 policy check/apply，修复后仍需审核并执行 resume。

## 入站与信任

- 默认关闭入站。Windows 桌面可在启动时加 `--indicator`，启动同会话独立原生提示进程，经映像摘要、继承管道凭据和 stop 自检，每次派发前等待可见确认。失联闭锁。尚待现场实拍、锁屏和混合 DPI 验收。其他系统的原生提示宿主待交付，不能用此选项开通入站。
- 纯终端服务器须由管理员启动时显式加 `--headless`。检测有图形会话时拒绝启用。Linux 检查显示环境、X11 套接字与 systemd 会话。Unix 敏感复核需要 Daemon 的控制终端。
- 访问按[本机配对演练](../architecture/local-admin.md)进行。邀请只写控制终端，配对无回显输入。双方通过独立渠道核对完整指纹。用 `daemon --advertise IP:PORT` 追加至多三个已验证私网候选地址，可重复传参。候选地址加入邀请，不增加监听。仅 TCP 不可达时尝试下一个候选，身份失败终止，断链不重放请求。
- 当前以本机用户账号为信任边界。MCP 只连 api。禁止把同账号的任意程序当作隔离主体。Windows 客户端核对同 SID、服务 PID 与当前映像文件身份，开发版未签名。多用户部署仍需独立服务身份、签名及安装 ACL 验收。

## 业务与复验

本构建接线 node.status、node.doctor、node.request_status、exec.run、sync.manifest、sync.apply、log.tail。状态新增可选 version 与 listening。doctor 可达时返回 tcp=ok，解码保留历史 reachable。旧闭合 Schema 不能直接校验新字段，联调使用同版。未传探测地址返回 skipped，越权返回 ERR_TARGET_DENIED。

出站须放行 outbound_targets 和本机 local_scopes。被控端另查逐设备授权与 inbound_max_scopes。源目录须满足控制端读根，目标须满足被控端读写根，暂存目录与目标同卷。源中发现保护项时上传整体拒绝。写请求返回 request_id，失联后按[接口表](../architecture/interfaces.md)回查。执行还要求独立低权身份与可信程序 ACL。拥有本机密钥的用户进程不能直接承担该身份。三个用户启动器均未配置生产执行助手，未提供隔离 Executor 时即使策略放行也返回 ERR_UNAVAILABLE。

Windows 集成测试使用独立临时目录、真实 Named Pipe、回环 mTLS、Yamux 与 Windows Job。仅测试编译单元注入测试终端、复核、无图形会话和仅允许运行固定测试入口的执行器。将生产程序构建到临时目录以外的独立 bin 目录，设置 `OCTACT_E2E_BINARY` 为其绝对路径，执行以下命令额外验证生产 Daemon 与 MCP 进程。

```text
go test -count=1 -v -run TestRuntime ./platform/windows ./core/internal/transport
```

回环结果仅代表本机。其他系统原生运行、桌面提示、生产执行身份、私网多机矩阵与实际外部 MCP 客户端需另验。M1.6 与 Phase 2 方法未接线。
