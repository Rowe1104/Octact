# Octact 文档中心

[简体中文](../README.md) · [English](../README.en.md) · [安装与首次运行 / Install and run](install.md) · [官方发布 / Releases](https://github.com/Rowe1104/Octact/releases)

## 使用与验证

- [本机实例与运行限制](development/runtime.md) · [配对与吊销](architecture/local-admin.md) · [CLI 示例](cli/SKILL.md) · [MCP 工具和错误码](architecture/interfaces.md) · [排障](install.md#troubleshooting)
- [工程构建与契约测试](development/build.md) · [六目标 CI](../.github/workflows/ci.yml) · [桌面工作台](../desktop/README.md)。运行结果以对应提交的 CI 记录为准，[桌面版使用指南](desktop.md)介绍原生工作台和[局域网与 EasyTier 临时邀请](easytier.md)。普通静态预览仅演示交互。

<a id="maintenance"></a>

## 更新与发布 · Updates and releases

仅使用 [Rowe1104/Octact Releases](https://github.com/Rowe1104/Octact/releases)。先[检查更新](../README.md#检查更新)，核对[变更记录](../CHANGELOG.md)，保留密钥、审计与原安装。三平台的本机升级与回滚及 Windows 原生交互见[更新指南](development/updates.md)。维护者参阅[发布指南](development/releasing.md)。

Use only official releases. Keep keys, audit records and instance data separate from the writable installation directory. Retain the previous installation and follow the [update and rollback guide](development/updates.md).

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
- [协作入口](../AGENTS.md) · [行为准则](../CODE_OF_CONDUCT.md) · [缺陷反馈](../.github/ISSUE_TEMPLATE/bug.yml) · [功能与文档建议](../.github/ISSUE_TEMPLATE/task.yml) · [PR 模板](../.github/pull_request_template.md) · [协调助手设定稿](bot/SOUL.md)
