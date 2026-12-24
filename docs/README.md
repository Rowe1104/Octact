# Octact 文档中心

本目录保存 **Octact** 项目的产品规划、系统架构、协议规范、品牌视觉、交互原型、工程开发规范与专属 Bot 设定。

## 阅读路径

1. **新成员 / AI 代理入场必读**
   - [根目录 AGENTS.md](../AGENTS.md) — 最高优先级工程红线与协作规范
   - [根目录 README.md](../README.md) — 项目对外简介与核心价值
2. **产品与范围边界**
   - [产品功能规划与路线图](./product/roadmap.md) — 核心场景、功能清单、非目标边界与 Phase 1/2/3 验收标准
3. **系统架构与协议规范**
   - [系统架构总览](./architecture/overview.md) — 单软件对等节点架构、跨平台统一抽象、Windows/macOS/Linux 底层适配与技术栈选型（ADR）
   - [传输协议、RPC 与 MCP 规范](./architecture/protocol-and-mcp.md) — TLS 1.3 + Yamux 复用、离线指纹配对、幂等模型、完整 RPC 清单、错误码与 12 个 MCP 工具契约
4. **品牌文宣与界面原型**
   - [品牌视觉（VI）与 UI 设计规范](./design/brand-and-ui.md) — Logo 体系、深海精密配色、排版字阶、托盘与桌面控制台信息架构
   - [高保真可交互 UI 原型](./design/ui-prototype.html) — 可直接在浏览器打开交互的深浅双主题原型（含节点视图、入站配对、策略护栏、MCP 一键接入、审计流与托盘急停演示）
   - [品牌图标与横幅资产](../assets/brand/) — SVG 矢量图标、托盘模板图标、Wordmark、高清 App Icon 与 GitHub Hero Banner
5. **工程开发与治理**
   - [开发与发布规范](./development/guidelines.md) — 目录分层、代码与安全红线、测试门禁、GitHub PR 流程与跨平台发版规范
   - [Octact 专属 Bot 设定稿](./bot/SOUL.md) — 供 Orca `Octact` Bot 沿用当前开发协调习惯的 `SOUL.md` 预设
