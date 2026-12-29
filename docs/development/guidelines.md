# 开发与评审

1. 阅读 [AGENTS](../../AGENTS.md) 和[文档索引](../README.md)，核对工作树、任务范围和远端。独立分支使用 Conventional Commits，例如 `fix(transport): bound LAN dial time`。
2. 业务逻辑放在 `core/`，系统差异经 ports 隔离。新增操作应同时核对本机路由、远端可调用范围、MCP 工具目录、客户端参数、审计脱敏和错误路径。增加 MCP 工具时同步 Skills 与协议表。
3. 提交前检查 `git status --short`、`git diff --check` 和 `git diff --cached --check`。用真实变更范围运行[构建与测试](build.md)。检查 LF、UTF-8 和新文件，禁止提交运行记录、凭据和构建结果。
4. 文档 PR 用受信任的基线分类器核验完整差异和本地链接。代码 PR、主干与合并队列运行公共检查和四个平台的原生任务。PR 更新会取消同一 PR 的过期运行。分类不完整不得当作成功。
5. PR 描述要包含动机、风险、迁移与回滚、命令、结果和未测项。UI 改动提交[实拍证据](../design/ui-style.md#验收清单)。跨网或系统交互按主机、系统、架构和结果记录。截图、日志与演示数据先脱敏。

按[代码审查规范](../../REVIEW.md)定位问题、复核证据并跟进返修。推送、开 PR、合并、打标签与正式发布分别核对授权。发版使用[单一候选流程](releasing.md)。
