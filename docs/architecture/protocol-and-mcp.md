# Octact 传输协议、RPC 清单与 MCP 规范

> 文档状态：v0.1 协议草案（Phase 1 实现基线）

## 1. 传输与多路复用层

- **底层传输**：TCP + **TLS 1.3** + **Yamux** 多路复用，默认端口 `7680`（可配置）。
- **流优先级与隔离**：
  - `Stream 0`（Control Stream）：高优先级控制 RPC（JSON-RPC 2.0 帧，4 字节大端长度前缀）与 15 秒双向心跳；
  - `Data Streams`（按需新建流）：差量同步 zip 上传/下载（带限速背压）、端口转发 TCP 透传流、日志实时推送流。大文件传输不阻塞控制命令与急停指令。
- **协议版本协商**：握手首帧交换 `protocol_version: "1.0"`、`node_id`、`os`、`arch` 与双方能力摘要，不兼容主版本直接优雅拒绝。

---

## 2. 配对协议（离线指纹固定）

### 配对 URI 格式
```text
octact://pair?v=1&ep=10.20.0.2:7680&ep=192.168.1.50:7680&fp=<base64url_sha256>&tok=<256bit_random>&scopes=readonly,exec,sync,gui.inspect,gui.input
```
- `ep`：可重复，携带多个候选私网地址（EasyTier + LAN）；
- `fp`：被控端 Ed25519 公钥 / 自签证书 SHA-256 指纹；
- `tok`：默认 5 分钟过期、成功使用 1 次即作废的配对令牌；
- `scopes`：被控端本次授予对端的最大能力集合。

### 握手流程
1. 控制端按 `ep` 列表并行/顺序发起 `NoProxy` TLS 1.3 拨号；
2. 校验服务端证书公钥指纹严格等于 `fp`（否则立刻中止连接）；
3. 控制端发送 `pair.complete({ tok, client_pubkey, client_name, client_os })`；
4. 被控端核验 `tok` 有效后立即销毁 `tok`，将 `client_pubkey` + `scopes` 持久化写入 `inbound_peers`；
5. 控制端将 `node_id`、`endpoints`、`fp` 写入 `outbound_peers`，后续连接凭双向客户端证书（mTLS）直接认证。

---

## 3. RPC 信封与幂等模型

### 请求信封
```json
{
  "jsonrpc": "2.0",
  "id": "rpc-00042",
  "method": "gui.act",
  "params": {
    "request_id": "0194b1e8-8f2a-7d3c-9c12-4a2b3c4d5e6f",
    "timeout_ms": 15000,
    "payload": { "...": "..." }
  }
}
```
- **副作用幂等**：`exec.run`、`process.launch`、`process.kill`、`sync.apply`、`gui.act` 必带 `request_id`（UUIDv7）。被控端保留最近 10 分钟内 `request_id -> result` 状态表；若调用超时后重连，控制端可先调 `node.request_status(request_id)` 确认是否已执行，严禁盲目重试导致重复点击或重复触发硬件。

### 统一错误响应与标准错误码
```json
{
  "jsonrpc": "2.0",
  "id": "rpc-00042",
  "error": {
    "code": -32031,
    "message": "Target window is elevated and requires an elevated Octact helper.",
    "data": {
      "error_code": "ERR_UIPI_BLOCKED",
      "retryable": false,
      "hint": "Run Octact in service mode or launch the target process without administrator elevation."
    }
  }
}
```

| 标准 `error_code` | 含义 | 可否自动重试 |
| :--- | :--- | :---: |
| `ERR_NODE_UNREACHABLE` | 网络不可达或远端未在线 | 否（先探活） |
| `ERR_TIMEOUT` | RPC 超时（写操作须先查 `request_status`） | 仅只读可重试 |
| `ERR_AUTH_REVOKED` | 本机证书已被远端吊销 | 否 |
| `ERR_REMOTE_PAUSED` | 远端人工点击了「暂停远程控制」急停 | 否 |
| `ERR_SCOPE_DENIED` | 缺少对应能力位（如未开 `gui.input`） | 否 |
| `ERR_POLICY_PATH_DENIED` | 写入路径不在 `allowed_write_roots` 白名单内 | 否 |
| `ERR_PATH_PROTECTED` | 命中 `protected_globs`（如 `*.db`） | 否 |
| `ERR_CASE_CONFLICT` | 大小写不敏感文件系统上的路径冲突 | 否 |
| `ERR_COMMAND_DENIED` | 命中命令黑名单规则 | 否 |
| `ERR_DESKTOP_LOCKED` | 远端桌面已锁屏或无活动输入桌面 | 否 |
| `ERR_HEADLESS_DISPLAY` | 无桌面环境或未连接显示输出 | 否 |
| `ERR_UIPI_BLOCKED` | Windows 目标窗口为管理员权限，代理权限不足 | 否 |
| `ERR_OS_PERMISSION_REQUIRED` | macOS TCC 或 Wayland Portal 尚未授权 | 否 |
| `ERR_WINDOW_NOT_FOUND` | 目标窗口已关闭或句柄失效 | 否（重列窗口） |
| `ERR_ELEMENT_STALE` | 控件引用 `ref` 已过期 | 否（重拍树） |

---

## 4. 核心 RPC 方法清单（v1）

| 命名空间 | 方法 | 所需 Scope | 说明 |
| :--- | :--- | :--- | :--- |
| `node` | `node.status` | `readonly` | 返回 OS、Arch、Shell、桌面状态、DPI、多屏信息、已授 scopes、急停态 |
| `node` | `node.doctor` | `readonly` | 批量检测进程占用、TCP 端点连通性、网卡/代理状态、磁盘余量 |
| `node` | `node.request_status` | `readonly` | 按 `request_id` 查询历史副作用调用的执行态与结果 |
| `exec` | `exec.run` | `exec` | 同步执行（`argv` 或指定 `shell`），严格 UTF-8 返回 `exit_code / stdout / stderr / truncated` |
| `process` | `process.list` | `readonly` | 枚举进程 PID、名称、命令行摘要与提权标记 |
| `process` | `process.launch` / `kill` | `exec` | 后台启动程序（支持交互桌面）或安全终止指定进程 |
| `pty` | `pty.open / write / read / resize / close` | `exec` | 托管跨平台交互式 PTY |
| `sync` | `sync.manifest` | `readonly` | 扫描远端目录哈希清单（自动跳过保护文件） |
| `sync` | `sync.apply` | `sync` | 接收增量包流 → 可选停进程 → 校验包哈希 → 原子替换 → 逐文件 SHA-256 复核 |
| `log` | `log.tail` | `readonly` | 按行尾、关键字或正则读取最新日志（自动转 UTF-8） |
| `gui` | `gui.windows` | `gui.inspect` | 枚举可见窗口、所属进程、UIPI 状态与逻辑/物理矩形 |
| `gui` | `gui.snapshot` | `gui.inspect` | 返回裁剪后的标准角色无障碍树（带短期 `ref`、`query` 过滤与 `max_elements`） |
| `gui` | `gui.ocr` | `gui.inspect` | 对目标窗口/区域执行系统原生 OCR，返回文本与归一化坐标框 |
| `gui` | `gui.capture` | `gui.inspect` | 捕获窗口画面，远端按 `max_edge` 缩放并压为 JPEG/WebP |
| `gui` | `gui.wait` | `gui.inspect` | 等待窗口出现、文本出现、控件可交互或消失 |
| `gui` | `gui.act` | `gui.input` | 执行 `click / double_click / right_click / type_text / set_value / press_key / hotkey / scroll / drag / focus`（默认 `capture: false`） |
| `tunnel` | `tunnel.open / list / close` | `tunnel` | 建立/管理本机回环到远端目标 `host:port` 的 TCP 端口转发 |

---

## 5. 标准 MCP Server 契约（`octact mcp`）

### 客户端配置（三端通用）
```json
{
  "mcpServers": {
    "octact": {
      "command": "octact",
      "args": ["mcp"]
    }
  }
}
```

### 12 个正交 MCP 工具清单
> 所有工具（除 `host_list`）均接受可选字符串参数 `host`（默认 `"local"` 或当前活跃节点别名），实现 **1 个 MCP Server 路由任意多台跨平台主机**。

| # | MCP 工具名 | 映射底层 RPC | 关键省 Token / 安全约束 |
| :-: | :--- | :--- | :--- |
| 1 | `host_list` | 本地节点表 + 探活 | 返回别名、OS、在线状态、延迟 ms、是否默认目标 |
| 2 | `host_status` | `node.status` | 操作新主机前首选调用，返回 OS、Shell、桌面与权限位 |
| 3 | `host_doctor` | `node.doctor` | 一次调用拿全进程、端口、代理、磁盘体检结果 |
| 4 | `exec_run` | `exec.run` | 输出超限时截断并标明 `truncated: true`，强制 UTF-8 |
| 5 | `sync_delta` | `sync.manifest` + `sync.apply` | 本地自动算差量并打包，返回变更文件列表与逐文件 `MATCH` |
| 6 | `log_tail` | `log.tail` | 支持 `lines`、`pattern`、`since` 过滤，鼓励“日志优先于界面” |
| 7 | `ui_windows` | `gui.windows` | 紧凑列表，标注 `elevated`（UIPI）和 `minimized` |
| 8 | `ui_snapshot` | `gui.snapshot` | 默认 `max_elements: 120`，支持 `query` 精准检索控件 |
| 9 | `ui_ocr` | `gui.ocr` | 仅在无障碍树为空或自绘画布时调用，返回文本 + 归一化框 |
| 10 | `ui_act` | `gui.act` / `gui.wait` | 自动生成幂等 `request_id`，默认不附带截图 |
| 11 | `ui_capture` | `gui.capture` | 默认 JPEG 质量 78、长边 ≤ 1280px，以 MCP `ImageContent` 返回 |
| 12 | `tunnel_manage` | `tunnel.*` | 开启/查看/关闭端口转发（`action: open|list|close`） |

### MCP 内置 `instructions` 摘要
MCP Server 在初始化握手时主动向模型注入以下工作原则：
1. 首次操作某远程节点前，先调用 `host_status` 确认其操作系统、默认 Shell、桌面可用性与已授权限；
2. 排查与验证优先使用 `log_tail`、`host_doctor`、`exec_run`，仅在需要交互界面或视觉验收时调用 `ui_*`；
3. 操作桌面优先用 `ui_snapshot` 语义控件，仅在自绘无控件时用 `ui_ocr` / `ui_capture`；
4. 任何带副作用调用超时后禁止盲目重发，须先确认远端状态；遇到 `ERR_REMOTE_PAUSED`、`ERR_DESKTOP_LOCKED`、`ERR_UIPI_BLOCKED`、`ERR_OS_PERMISSION_REQUIRED` 立即停止重试并向用户报告。

---

## 6. CLI 语义退出码规范

面向无 MCP 的 Agent、自动化脚本与 CI 流水线，所有 CLI 命令支持 `--json` 并遵守固定退出码分类：

| 退出码 | 类别 |
| :-: | :--- |
| `0` | 执行成功 |
| `2` | 参数或本地配置错误 |
| `10` | 网络不可达 / 远端离线 |
| `20` | 鉴权失效 / 策略拒绝 / 远端已暂停急停 |
| `30` | 目标状态异常（锁屏、无显示器、UIPI、系统权限缺失） |
| `40` | 执行超时 |
| `50` | 远端目标进程返回非零退出码或校验失败（如 SHA-256 不匹配） |
