# Octact 代码审查与 CodeRabbit

人工审查核对 PR 基线到最新提交的完整差异，CodeRabbit 在后续推送时增量复审。先读 [AGENTS](AGENTS.md)，沿变更追到调用方、失败分支和测试。只提本次引入或触发、可定位且会影响用户或交付的问题。合并同根因意见，跳过格式偏好和无关旧问题。路线图不能证明功能已实现。

## 如何报告

| 严重度 | 判断依据 | 处理 |
| --- | --- | --- |
| 严重（Critical） | 越权、凭据泄露、不可恢复的数据损坏 | 暂停合入，涉及安全的内容走[私密报告](SECURITY.md) |
| 重大（Major） | 支持平台构建失败、协议不兼容、关键操作误报成功或退出死锁 | 合入前修复并复验 |
| 一般（Minor） | 有明确触发条件、影响局部且有可行规避办法 | 给出最小修正，延期须由维护者确认风险和跟踪方式 |

在变更行留言，附提交 SHA、文件与行号或固定链接，说明平台、输入或并发顺序、预期和实际行为、影响、最小修复及回归用例。用调用链或脱敏复现支持结论，区分实测和推断。证据不足时提出待核实的问题，说明还缺什么。公开讨论不得披露漏洞细节、真实凭据、地址、文件正文或客户画面。

## 按变更选择验证

- **平台与生命周期**。按[构建指南](docs/development/build.md)核对依赖分层、四目标和 Linux 无头静态 ELF。并发路径检查超时、取消、重复关闭和资源回收。交叉编译、原生执行和双机实测分别记录。
- **协议与传输**。对照[接口表](docs/architecture/protocol-and-mcp.md)检查本机与远端权限、认证失败、审计脱敏、MCP 与 Skills 一致性。用错误码和中文输出验证失败路径。传输中断后检查源和目标内容、残件与回查结果。
- **桌面与交付**。UI 变更核对[脱敏实拍](docs/design/ui-style.md#验收清单)。安装或更新变更按[升级与回滚](docs/development/updates.md)验证包、架构、摘要异常、旧版迁移及用户数据保留。文档和配置核对当前实现、链接、编码和适用的 schema。

## 回复与复审

1. 作者在最新提交上核对每条意见。误报在原线程附反例、代码位置或测试结果，说明哪项前提不成立。无法复现时列明环境差异和待查项。
2. 确认问题后提交修复，补回归用例或说明替代验证，在原线程回复修复 SHA、命令、结果和未测项。复审者核对新差异、原触发条件及相邻路径，确认结论后逐条解决讨论。
3. 按[贡献约定](CONTRIBUTING.md)跟进主线同步、CI 和全部讨论。CodeRabbit 提供建议，维护者核对最新提交并决定合并。无需机器人批准，不用批量解决命令代替复核。

## GitHub.com 启用与验收

1. 由仓库所有者按[官方安装指南](https://docs.coderabbit.ai/platforms/github-com)用 GitHub 登录 CodeRabbit，选择个人账号 `Rowe1104`。安装或配置 GitHub App 时选 **Only select repositories**，只选 **Rowe1104/Octact**。核对代码、工作流和 PR 等读写权限后再授权，保存后回看 GitHub 的已安装应用范围。仅提交 YAML 不会授予访问权。
2. 在获准的、目标为 `main` 的非草稿 PR 上核对首次自动审查，记录 PR、提交 SHA、CodeRabbit 检查详情和简体中文审查结果。用 PR 顶层评论 `@coderabbitai configuration` 对照[根配置](.coderabbit.yaml)，检查来源、`zh-CN`、`quiet`、路径指引和规范映射。再提交一处匹配路径的实际改动，确认新 SHA 有增量审查记录。跳过、限流或仅有绿色状态均不能证明审查已完成。
3. 若未触发，核对应用范围、草稿状态、暂停或忽略设置、方案额度和[配置来源](https://docs.coderabbit.ai/configuration/resolution)。默认情况下，可信同仓 PR 可读取分支配置，fork PR 用基线配置，组织覆盖也可能影响结果。

[PR #20 的机器人回复](https://github.com/Rowe1104/Octact/pull/20#issuecomment-8177326604)指出，本仓库当时不足 10 星，因而跳过了[自动首审](https://github.com/Rowe1104/Octact/runs/162313724370)和[后续推送的审查](https://github.com/Rowe1104/Octact/runs/162314246532)。这是本次服务返回的限制，其他仓库、方案或时间以实际提示为准。YAML 开关无法覆盖服务资格，`SKIPPED` 表示未审查，不能记为通过。

确认授权和可用额度后，可勾选机器人回复中的 **Trigger review** 或在 PR 顶层评论 `@coderabbitai review`，二选一。按[命令指南](https://docs.coderabbit.ai/guides/commands)，已有审查时该命令只看增量，完整复审用 `@coderabbitai full review`，恢复暂停用 `@coderabbitai resume`。手动结果与自动审查按 SHA 分开记录，仍须通过现有 CI 和人工复核。

## 配置边界

- [自动审查](https://docs.coderabbit.ai/pr-reviews/when-reviews-run)始终包含默认分支，当前为 `main`。跳过草稿，后续推送不按次数自动暂停，仍受服务额度限制。[低噪音模式](https://docs.coderabbit.ai/pr-reviews/review-style)主要将严重和重大问题放在行内，其余意见可能折叠。机器人可能漏报或误报。
- [路径指引](https://docs.coderabbit.ai/pr-reviews/review-instructions)补充专项检查，[规范映射](https://docs.coderabbit.ai/knowledge-base/code-guidelines)将本文用于全仓。修改[仓库配置](https://docs.coderabbit.ai/configuration/file)时按 [V2 参考](https://docs.coderabbit.ai/reference/configuration)和[公开 schema](https://coderabbit.ai/integrations/schema.v2.json)校验 YAML，用实际跟踪路径检查匹配范围。线上仍须按上述步骤验收。
