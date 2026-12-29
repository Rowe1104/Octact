# 参与 Octact · Contributing

欢迎提交可复现的问题、文档修正和聚焦单一目标的改动。唯一维护者是 [@Rowe1104](https://github.com/Rowe1104)。请遵守[行为准则](CODE_OF_CONDUCT.md)。漏洞和可能泄露身份的材料请走[私密报告](SECURITY.md)。

Start with a [public issue](https://github.com/Rowe1104/Octact/issues/new/choose) or a focused documentation fix. Include your platform, version, steps and expected result. Keep secrets out of public reports. [Report vulnerabilities privately](SECURITY.md). Contributions are reviewed by the sole maintainer, [@Rowe1104](https://github.com/Rowe1104), under the project [code of conduct](CODE_OF_CONDUCT.md).

## 选定范围

- 先读 [AGENTS](AGENTS.md)、[文档索引](docs/README.md)和[工程规范](docs/development/guidelines.md)。查找已有 Issue 和 PR。功能变更先说明用户场景、权限边界、受影响平台与验收标准。协议改动同步更新 [接口清单](docs/architecture/protocol-and-mcp.md)、参数校验、Skills、测试与调用示例。
- 外部贡献者可从个人 fork 提交 PR。检查 `git status`、`git worktree list`、`git remote -v`，确认上游后 fetch，从最新上游 `main` 建独立工作树与主题分支，如 `fix/cli-status`。沿用已分配工作树，无远端时记录本地基线，不自行绑定或覆盖他人工作。
- 使用 [Apache-2.0](LICENSE) 许可允许提交的内容，新增依赖说明来源、维护情况、许可、版本锁定和验证方式。提交使用 Conventional Commits，例如 `docs(cli): 补充状态查询示例`。

## 验证改动

| 范围 | 最低自检与证据 |
| --- | --- |
| 文档与示例 | 运行示例，核对链接、锚点、渲染、截图脱敏和 UTF-8 无 BOM。未测系统单列。 |
| 核心与平台 | 按[构建指南](docs/development/build.md)运行 `go mod verify`、`go vet ./...`、`go test -count=1 ./...` 和相关平台验证。记录Windows 和 Linux 的 amd64、arm64 四目标编译、原生运行和未测范围。 |
| 权限与远控 | 仅在授权隔离环境验证连接码添加、认证失败、密钥重置、断线回查与审计脱敏。禁止对生产设备试验。 |
| 前端 | 按[桌面指南](desktop/README.md)验证构建和交互，按[验收清单](docs/design/ui-style.md#验收清单)附脱敏实拍。 |

提交前查看 `git status`、`git diff`、`git diff --cached`，逐一检查新文件，并运行 `git diff --check` 和 `git diff --cached --check`。排除构建产物、临时脚本、日志、身份、凭据、真实地址和客户画面。Windows 构建缓存、临时目录与测试证据放在非系统盘仓库外。

## 提交与合入

按[代码审查规范](REVIEW.md)逐条核实人工和 CodeRabbit 意见，在原讨论回复修复提交与验证结果或误报依据。

按 [PR 模板](.github/pull_request_template.md)列明动机、风险、验证命令和未测项。开 PR 者跟进 CI、讨论、冲突、返修与重验直到可合并。`main` 要求通过 PR、跟上最新主线、按[工作流](.github/workflows/ci.yml)通过通用检查和四个原生目标并解决所有讨论。无旁路，禁止删除和强推。单维护者模式下强制审批数为 0，[CODEOWNERS](.github/CODEOWNERS) 用于标明评审归属。维护者仍须核实最新提交与证据。

受托代理在推送、开 PR、合并、打标签、发布、改许可或付费前分别取得维护者授权。未获授权时只交付本地分支、提交、差异和仓库外证据。协作改动由协调者复核。

For code changes, work from current upstream `main` in a topic branch, use Conventional Commits and follow the [build guide](docs/development/build.md). Open a PR from your fork with reproducible checks, risks and any gaps. Follow it through the shared check and four native checks and resolved conversations. Keep the branch current with `main`. The maintainer reviews the final diff and evidence before merging.
