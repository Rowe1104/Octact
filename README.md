![Octact](assets/brand/octact-hero-banner.jpg)

# Octact

**One Node. Eight Arms. Reach Every OS.** 一端起念，八触即达。

Octact 规划为 Windows、macOS、Linux 上的对等节点软件，让开发者和 AI 工具经局域网或已有私网完成部署、诊断与桌面联调。

**M1.6 本地集成版。** 用户态 Daemon、单向配对、18 个业务 RPC、CLI 和 10 个 stdio MCP 工具已接线。默认关闭入站。启用前请阅读[实例启动与限制](docs/development/runtime.md)。生产隔离执行助手、跨平台实机验收、GUI 操作、安装验证及发布仍待完成。

## 现在可以体验

按[构建与测试指南](docs/development/build.md)准备 Go 环境，在仓库根目录执行 `go run ./platform/windows version`。Linux 和 macOS 分别改用 `./platform/linux` 和 `./platform/darwin`。版本输出列出本构建接线的方法，实际权限由两端策略和运行环境决定。运行 `go test -count=1 ./...` 可离线复验契约和随机端口回环测试。

从本地仓库用浏览器打开 [ui-prototype.html](docs/design/ui-prototype.html)。选择远端节点查看连接方向和异常；进入“入站授权”，开启模拟入站，选择“模拟受控”，可跨页或在托盘弹层单击急停。仅在本机确认恢复。演示数据随刷新重置，不连接真实设备。

## 产品规划

- 默认关闭入站。两端核对指纹、单次配对，后续使用 TLS 1.3 双向认证。A 获准访问 B 不授予 B 反向权限。
- 首版面向 CLI 与 MCP，提供节点状态、体检、结构化命令、差量同步、日志与副作用回查。随后增加进程、PTY 和受限 TCP 转发。
- 桌面能力分阶段引入 Windows UIA、macOS AX 与 Linux AT-SPI2，显式请求压缩截图、OCR 或输入。锁屏和未授权时明确失败。Linux 核心保持无图形依赖。
- 仅使用已有私网，不做公网穿透、云中继、云账号或实时视频远控。目标端裁决权限；程序执行遵循真实账号权限，文件护栏不能隔离任意程序。

## 阅读与贡献

[文档中心](docs/README.md) · [路线图](docs/product/roadmap.md) · [架构决策](docs/architecture/adr-001.md) · [协议](docs/architecture/protocol-and-mcp.md) · [本机配对](docs/architecture/local-admin.md) · [UI 规范](docs/design/ui-style.md) · [贡献](CONTRIBUTING.md) · [安全报告](SECURITY.md) · [Apache-2.0](LICENSE)
