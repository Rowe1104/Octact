# Octact 文档中心

先读 [AGENTS](../AGENTS.md) 和[项目简介](../README.md)。统一构建提供[用户态运行与验证入口](development/runtime.md)、[工程构建与契约测试](development/build.md)和[六目标 CI](../.github/workflows/ci.yml)。运行结果以对应提交的 CI 记录为准。桌面原型仅演示交互。

## 产品与技术

1. [路线图与分阶段验收](product/roadmap.md)
2. [ADR-001 技术决策](architecture/adr-001.md) · [节点架构、三条 IPC 与平台测试](architecture/overview.md)
3. [私网配对、传输与执行](architecture/protocol-and-mcp.md) · [本机管理与单向配对](architecture/local-admin.md) · [策略、急停与审计](architecture/policy.md) · [策略样例](../examples/policy.example.yaml) · [策略 Schema](architecture/policy.schema.json)
4. [RPC、CLI、MCP 和错误映射](architecture/interfaces.md) · [JSON Schema](architecture/v1.schema.json) · [有效与无效向量](architecture/v1.vectors.json)
5. [桌面入站门禁](architecture/overview.md#phase-1-安全提示) · [交互桌面启动](architecture/interfaces.md#交互桌面程序启动) · [客户端接入与撤回](architecture/interfaces.md#接入与撤回)
6. [CLI 代理操作指引](cli/SKILL.md)
7. [GUI Helper 与交互启动边界](architecture/gui-helper.md)

## 设计与协作

- [品牌规范](design/brand-and-ui.md) · [品牌资产](../assets/brand/) · [工作台 UI 规范](design/ui-style.md) · [离线原型](design/ui-prototype.html)
- [UI 验收](design/ui-style.md#验收清单) · [贡献与评审](../CONTRIBUTING.md) · [工程开发与发布](development/guidelines.md) · [安全报告](../SECURITY.md)
- [任务模板](../.github/ISSUE_TEMPLATE/task.md) · [PR 模板](../.github/pull_request_template.md) · [协调助手设定稿](bot/SOUL.md)
