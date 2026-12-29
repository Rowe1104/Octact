# Contributing to Octact · 参与贡献

[English](#quick-contributions) · [简体中文](#快速参与) · [Discussions](https://github.com/Rowe1104/Octact/discussions) · [Issues](https://github.com/Rowe1104/Octact/issues/new/choose)

[@Rowe1104](https://github.com/Rowe1104) is the sole maintainer. Follow the [code of conduct](CODE_OF_CONDUCT.md). [Report vulnerabilities privately](SECURITY.md). Keep credentials, connection codes, real addresses, raw logs, file contents and customer images out of public reports and commits.

## Quick contributions

| Start here | What helps |
| --- | --- |
| Fix a typo or translate a guide | Link the page, keep command names intact and check both README versions, links, anchors and rendering. |
| Add a [Skill](skills/) or client example | Name the client version and platform. Use fictional aliases, run the example and include the expected result. |
| Reproduce a [bug](https://github.com/Rowe1104/Octact/issues/new?template=bug.yml) or [compatibility issue](https://github.com/Rowe1104/Octact/issues/new?template=client_compat.yml) | Give the Octact revision, OS, architecture, steps, expected and actual results, and a redacted error code. |
| Fix a small bug | Focus on one behavior. Show a failing case, the fix and the passing regression check. |

Search existing issues and PRs first. Small documentation fixes can go straight to a PR. For a [feature request](https://github.com/Rowe1104/Octact/issues/new?template=feature_request.yml), describe the workflow, platform, permissions and acceptance criteria before implementation. Use the engineering task form for maintainer and collaborator planning.

## Core changes

1. Read [AGENTS](AGENTS.md), the [docs index](docs/README.md) and [engineering guidelines](docs/development/guidelines.md). Check `git status`, `git worktree list` and `git remote -v`. Fetch the confirmed upstream and use a separate topic branch and worktree from its latest `main`. Keep an assigned worktree. With no remote, record local `main` and leave remotes unchanged. External contributors can open a PR from a fork.
2. Keep Go code in `core/` platform-independent. Route OS access through `core/ports` to `platform/`. For protocol changes, update [API and MCP documentation](docs/architecture/protocol-and-mcp.md), validation, errors, audit redaction, Skills, examples and tests. Keep management operations local.
3. Follow the [build guide](docs/development/build.md). Run `go mod verify`, `go vet ./...`, `go test -count=1 ./...` and the applicable platform checks. Build Windows and Linux for both amd64 and arm64. Verify static Linux headless ELFs with `CGO_ENABLED=0`. Report cross-builds, native tests, multi-host tests and untested cases separately. On Windows keep caches, temporary files and evidence off the system drive and outside the repository.
4. Test remote control only in an authorized, isolated environment. Cover pairing, failed authentication, key rotation, disconnects and redacted audits. Check state before retrying an operation with an unknown outcome. Never test on production devices. For UI changes follow the [desktop guide](desktop/README.md) and attach [redacted screenshots](docs/design/ui-style.md#验收清单).

## Before submitting

- Review `git status`, new files, `git diff` and `git diff --cached`. Run `git diff --check` and `git diff --cached --check`. Use UTF-8 without BOM and LF except for Windows script line endings. Exclude generated artifacts, temporary scripts, identities, logs and secrets.
- Use [Apache-2.0](LICENSE) compatible contributions and [Conventional Commits](https://www.conventionalcommits.org/), for example `docs(cli): explain host status`. Document the source, maintenance, license, pinned version and verification of new dependencies.
- Use the [PR template](.github/pull_request_template.md) to explain motivation, risk, migration, rollback, commands, results and gaps. Follow the [review guide](REVIEW.md) for both human and CodeRabbit feedback. Reply in each thread with the fix commit and verification or evidence for a false positive. A skipped review provides no approval.
- Keep the PR current with `main` and follow CI, conflicts and discussions through resolution. Protected `main` requires a PR, the [shared and four native checks](.github/workflows/ci.yml) and resolved conversations. No bypass, deletion or force push. The required approval count is zero. [CODEOWNERS](.github/CODEOWNERS) identifies the maintainer who checks the final diff and evidence.
- Delegated agents need separate maintainer authorization to push, open a PR, merge, tag, publish, change licenses or incur costs. Otherwise deliver local commits and external evidence for coordinator review.

## 快速参与

唯一维护者是 [@Rowe1104](https://github.com/Rowe1104)。请遵守[行为准则](CODE_OF_CONDUCT.md)。漏洞请走[私密报告](SECURITY.md)。公开材料和提交中不得包含凭据、连接码、真实地址、原始日志、文件正文或客户画面。

| 从这里开始 | 提交时请附上 |
| --- | --- |
| 改错别字、补文档或多语言翻译 | 原文位置，保留命令原名，核对双语 README、链接、锚点和渲染。 |
| 补充 [Skill](skills/) 或客户端接入示例 | 客户端版本、平台、虚构别名、实际运行步骤和预期结果。 |
| 复现[缺陷](https://github.com/Rowe1104/Octact/issues/new?template=bug.yml)或[兼容问题](https://github.com/Rowe1104/Octact/issues/new?template=client_compat.yml) | Octact 版本、系统、架构、最少步骤、预期与实际结果、脱敏错误码。 |
| 修复小问题 | 聚焦一种行为，给出失败用例、修复和回归验证结果。 |

先查已有 Issue 和 PR。小型文档修正可以直接提 PR。[功能建议](https://github.com/Rowe1104/Octact/issues/new?template=feature_request.yml)请先说明场景、平台、权限和验收条件。工程任务表单供维护者与协作者规划分工。

## 核心工程贡献

1. 先读 [AGENTS](AGENTS.md)、[文档索引](docs/README.md)和[工程规范](docs/development/guidelines.md)。检查 `git status`、`git worktree list`、`git remote -v`，确认上游后 fetch，基于最新上游 `main` 建独立工作树和主题分支。沿用已分配工作树。无远端时记录本地 `main`，不自行绑定。外部贡献者可从个人 fork 提交 PR。
2. `core/` 中的 Go 代码保持平台无关，系统能力由 `platform/` 经 `core/ports` 接入。协议变更同步更新[接口与 MCP 文档](docs/architecture/protocol-and-mcp.md)、参数校验、错误处理、审计脱敏、Skills、示例和测试。节点管理操作仅限本机。
3. 按[构建指南](docs/development/build.md)运行 `go mod verify`、`go vet ./...`、`go test -count=1 ./...` 和相应平台检查。构建 Windows 与 Linux 的 amd64、arm64 四目标，检查 `CGO_ENABLED=0` 的 Linux 无头静态 ELF。分开记录交叉构建、原生执行、跨机实测和未测项。Windows 缓存、临时文件与证据放在非系统盘仓库外。
4. 远控仅在授权隔离环境测试，覆盖配对、认证失败、密钥轮换、断线回查和审计脱敏。结果不明时先查状态再决定是否重试。严禁在生产设备试验。界面改动按[桌面指南](desktop/README.md)验证，并按[验收清单](docs/design/ui-style.md#验收清单)附脱敏实拍。

## 提交与合入

- 检查 `git status`、所有新文件、`git diff` 和 `git diff --cached`，运行 `git diff --check` 与 `git diff --cached --check`。使用 UTF-8 无 BOM、LF（Windows 脚本换行除外），排除产物、临时脚本、身份、日志和秘密。
- 确保提交内容符合 [Apache-2.0](LICENSE) 许可，遵循 [Conventional Commits](https://www.conventionalcommits.org/)，例如 `docs(cli): 补充主机状态示例`。新增依赖说明来源、维护情况、许可、版本锁定和验证方式。
- 按 [PR 模板](.github/pull_request_template.md)列明动机、风险、迁移、回滚、验证命令、结果和未测项。按[代码审查规范](REVIEW.md)逐条核实人工和 CodeRabbit 意见，在原讨论回复修复提交与验证结果或误报依据。跳过审查不能记为通过。
- 提交者跟进主线同步、CI、冲突、讨论与返修直到可合并。`main` 要求通过 PR、跟上最新主线、通过[通用检查和四个原生目标](.github/workflows/ci.yml)并解决全部讨论。禁止旁路、删除和强推。强制审批数为 0，[CODEOWNERS](.github/CODEOWNERS) 标明评审归属，维护者仍须核对最终差异和证据。
- 受托代理在推送、开 PR、合并、打标签、发布、修改许可或付费前分别取得维护者授权。未获授权时只交付本地分支、提交、差异与仓库外证据，由协调者复核。
