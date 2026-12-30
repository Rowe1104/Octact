# Octact 文档

[中文快速开始](../README.zh-CN.md) · [English quick start](../README.md) · [全部版本](https://github.com/Rowe1104/Octact/releases) · [变更记录](../CHANGELOG.md) · [迁移与回退](development/updates.md)

<!-- octact:snapshot:start -->
源码快照 **v0.4.0** · [最新正式版](https://github.com/Rowe1104/Octact/releases/latest) · [同版发布页（发布后可用）](https://github.com/Rowe1104/Octact/releases/tag/v0.4.0)
<!-- octact:snapshot:end -->

| 我要做什么 | 从这里开始 |
| --- | --- |
| 选包、校验、启动或排障 | [安装指南](install.md) · [运行边界](development/runtime.md) |
| 添加多台主机、配置跨网 | [桌面指南](desktop.md) · [EasyTier 与 Workspace Mesh](easytier.md) |
| 给 AI 客户端安装 MCP 和 Skills | [CLI 示例](cli/SKILL.md) · [本机 API、工具与资源](architecture/protocol-and-mcp.md) |
| 了解凭据和平台能力 | [架构决策](architecture/adr-001.md) · [节点架构](architecture/overview.md) · [接口入口](architecture/interfaces.md) · [图形会话与 Helper](architecture/gui-helper.md) |
| 检查更新与恢复 | [升级与回滚](development/updates.md) |
| 开发、评审、验收与发版 | [协作入口](../AGENTS.md) · [开发规范](development/guidelines.md) · [代码审查与 CodeRabbit](../REVIEW.md) · [构建](development/build.md) · [标签自动发布与恢复](development/releasing.md) |
| 核对设计和里程碑 | [品牌](design/brand-and-ui.md) · [工作台](design/ui-style.md)（[响应与等待反馈](design/ui-style.md#响应与等待反馈)） · [路线图](product/roadmap.md) · [协调约定](bot/SOUL.md) |

文档跟随当前分支。使用已发布的安装包时，请对照同版本标签下的文档。Windows 命令行入口为 `octact-cli.exe`。核对具体构建时先运行 `octact version`，再看 `octact setup --list` 和 MCP 的 `tools/list`。
