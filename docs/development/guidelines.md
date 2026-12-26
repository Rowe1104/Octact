# 工程、评审与发布规范

当前为 v1 本地集成版。先读 [AGENTS](../../AGENTS.md)、[索引](../README.md)、[ADR](../architecture/adr-001.md)与[贡献入口](../../CONTRIBUTING.md)。已使用的工具和版本见[构建与验证](build.md)，后续语言和发布工具在引入时锁定。

## 分层

- core/internal 下 protocol、identity、transport、policy、runtime、providers、cli、mcp 分包。入口只依赖协议和 Runtime 客户端。Router 区分 local 与出站，所有执行经过授权、策略、审计与幂等。Provider 不反向引用入口。禁止 init 隐式启动监听或全局可变连接池。
- core/cmd/octact 保留平台无关命令逻辑。core 下公开的小型 ports 与 app 组装接口供 platform/<os> 启动器实现和调用，外部包不得越过 Go internal 规则。原生系统调用、句柄、服务、IPC 适配、托盘和原生宿主仅在 platform/windows、darwin、linux。desktop/ 仅离线 UI。packaging/ 按平台维护安装元数据。依赖扫描要覆盖传递导入与最终二进制。
- 接口按使用方定义，显式注入时钟、存储与取消源。禁止 UI 自行做安全裁决或直连 Provider。Linux 核心 CGO_ENABLED=0，独立桌面包可运行时加载图形后端；无桌面是显式能力状态。

## 语言与依赖

| 范围 | 格式与静态检查 | 评审重点 |
| --- | --- | --- |
| Go | gofmt、go vet、staticcheck、govulncheck | context 首参，错误用 %w 保留因果，避免导出实现类型，检查 Close 和写回 |
| C++17 / WinRT | clang-format、clang-tidy、MSVC /W4 /WX、/analyze | RAII，COM apartment、HRESULT、宽字符缓冲与线程归属，异常不跨 ABI |
| Linux C | clang-format、clang-tidy、-Wall -Wextra -Werror | 长度溢出、动态符号版本、成对释放，ASan/UBSan |
| Swift | swift-format、SwiftLint、严格并发检查 | UI 限 MainActor，异步任务传递取消，禁止强制解包系统返回值 |
| TypeScript / CSS | tsc strict、ESLint、Prettier、Stylelint | 禁 any 逃逸和不可信 HTML，组件用 token，运行时校验 IPC，清订阅和计时器 |
| 配置与契约 | YAML 严格解析、JSON Schema 2020-12、Markdown 链接和锚点检查 | 未知键失败，示例、向量、CLI、工具映射和文档同步 |

锁 Go 模块与 go.sum、前端包管理器版本和锁文件、原生 SDK 与部署下限。新增依赖说明必要性、维护状态、许可证与传递依赖、漏洞影响、离线来源和 SHA-256。构建禁动态拉最新和未审安装脚本。更新用独立可回滚提交，重跑受影响矩阵，保留 SBOM 和第三方声明。依赖检查豁免须记录责任人、理由、范围和到期时间。

## 运行时约束

1. 每个连接、goroutine、进程树、文件、临时对象和订阅有唯一收尾责任人。父 context 取消向下传播，截止取调用、策略和剩余预算最小值。单写者与有界队列，不持锁等待网络或 UI。定义锁序（实例、主体、目录、对象），竞争拒绝或限时退出。退出先停接收，再取消、限时等待和复核泄漏，保留未决记录。
2. 按[协议](../architecture/protocol-and-mcp.md)映射错误，分离安全短消息与内部原因，不吞错、不把超时视为未执行。写调用先登记 request_id，查询状态后再决策。授权、可用性和系统权限分开判断。日志只写允许字段，失败路径也要脱敏。
3. UTF-8 无 BOM、LF，ps1/bat/cmd 按 .gitattributes 用 CRLF。Windows 系统消息 FormatMessageW 动态缓冲，严格 UTF-16 解码。进程输出按已配置编码或 BOM / 严格 UTF-8，无明确依据不猜 OEM，OEM 必须有实际代码页。分块保留残缺多字节，严格拒绝孤立代理、非法字节及 U+FFFD，报 ERR_ENCODING，禁止替换丢字。测中文路径、空格、引号、反斜杠、换行、emoji、组合字符、GB18030、UTF-16LE 和截断边界。
4. 安全相关实现逐项核对[策略](../architecture/policy.md)与[IPC](../architecture/overview.md)。测试真实句柄换链、锁定、磁盘不足、急停与权限撤销。任何 UI 自动化只在授权的隔离会话及测试数据上执行。

## 演进与验证

- 先提契约变更和兼容表，再改 schema、向量、示例、CLI、MCP、日志和 UI。封闭字段不能假设旧端忽略。增加能力需显式协商、保留旧模式测试；删除、改语义或扩权升主版本并提供迁移、拒绝路径和回滚。MCP 日期、IPC 版本、产品版本分开管理。新增安全边界要有 ADR。
- 单测覆盖正反例、边界、假时钟与并发，解析器/帧/路径做模糊测试。原生支持的 runner 跑 race 或 sanitizer，记录不支持项。离线集成使用临时身份、回环双节点、故障注入与纯净配置，核对命令退出、stdout、审计和残留。禁止用样例成功代替真机验证。
- GitHub Actions 的构建矩阵覆盖 windows、darwin、linux 分别 amd64、arm64。逐项记录 GOOS/GOARCH、工具链、依赖锁、命令、退出、产物与摘要。Linux 用 readelf 检查 NEEDED 和包依赖，再在无图形库镜像实际启动。跨编译不计原生测试；服务、权限、输入、系统 WebView、安装与签名按[阶段](../product/roadmap.md)单列目标机与实拍。UI 修改按[检查表](../design/ui-style.md)附前后图、主题、逻辑分辨率、缩放、键盘与错误态。
- Windows 构建前先检查可用空间。worktree、TEMP/TMP、GOCACHE、GOMODCACHE、包管理缓存、浏览器隔离目录、测试和归档使用非系统盘的仓库外目录。生产配置、私钥、本机状态和临时测试记录禁止入库。

## 评审与发布

依[贡献流程](../../CONTRIBUTING.md)和 [PR 模板](../../.github/pull_request_template.md)核对完整改动。评审记录固定 commit、文件与行号、复现条件、影响、预期和复验证据。权限扩大、数据损坏、假成功、不可恢复、契约漂移或缺少必要验证阻断合入。实现人自查，协调者实质复核并跟踪返修，按最新 head 重验，未决讨论不得视作通过。

发布另获授权后从干净已验提交构建。按[发布指南](releasing.md)交付六个便携包与 `SHA256SUMS`，记录版本、Tag、完整 SHA、工具链、SBOM、许可、变更与已知限制。Windows MSI、macOS Universal DMG、公证与 Linux DEB/RPM 分包分别记录签名、依赖、安装升级卸载与回滚结果。将交付物归档到 `<deliveries-dir>/Octact/<topic>-<short8>/`，先解包复测与核验哈希，再清本次临时目录并复核归档。密钥只由受控签名环境持有，不写日志。发布失败保留证据，撤回与替换另行授权。
