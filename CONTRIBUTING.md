# 参与 Octact

1. 阅读 [AGENTS](AGENTS.md) 与 [文档索引](docs/README.md)。核对已有任务、分支、worktree 和 PR，约定范围、依赖、接口、平台、验收标准与负责人。安全问题使用[私下报告流程](SECURITY.md)。
2. 查 git status、git worktree list、git remote -v。已核实项目远端时先 fetch 并从最新远端 main 建独立分支和 worktree。无远端则记录本地 main SHA，不自行绑定远端。沿用已分配工作树，不重置或覆盖他人的工作。推荐 feat/主题、fix/主题、docs/主题。多人并行先冻结契约、划分文件所有权，由协调者集成复验。
3. 按[工程规范](docs/development/guidelines.md)实现最小闭环。提交前检查完整 git status、git diff、git diff --cached、git diff --check 与 git diff --cached --check，新文件单独核对。排除临时脚本、日志、运行数据、账号、令牌、证书、真实 IP 与客户画面。使用 Conventional Commits，例如 `docs(protocol): 明确配对失败语义`。
4. 分别取得维护者授权后才推送、创建 PR、合并、打标签、发布、变更许可或产生费用。禁止直接强推 main。按[模板](.github/pull_request_template.md)记录证据，未测项注明原因和风险，纯文档注明不适用范围。无远端或未授权时本地交付分支、提交、完整 diff 与仓库外证据。
5. 开 PR 的执行者负责跟进 CI、冲突、讨论、返修与重验直到可合并。主协调复核实现与证据，确认最新 head、门禁和授权后才可合入。归档及清理不得影响其他工作树。
