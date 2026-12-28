# 单一稳定版本发布

## 准备

1. 维护者审定版本、变更说明、对应源码与许可。根目录 CHANGELOG.md 顶部必须为 `## vX.Y.Z` 和非空说明。`python packaging/release/version.py` 可按提交历史建议版本，`--write` 会改写草稿，须人工复核。正式版本取已审核的稳定标签，各段使用规范十进制且不超过 65535。
2. 核对受保护 main 的完整提交和成功 push CI。必需任务为 `checks` 及四个 `native`，精确名称见 [CHECKS](../../packaging/release/publish.py)。分支保护和不可变发布设置由维护者在仓库单独核对。确认 Windows、Linux 两种架构的实机和安装验收。
3. 取得明确授权后，由仓库所有者在该 main 提交创建并推送唯一轻量标签 `vX.Y.Z`。[Release 工作流](../../.github/workflows/release.yml)只读，执行校验和候选构建，不持有发布写权限。

## 生成候选

四台原生 runner 各生产便携和桌面归档。汇总只接受同一仓库、提交、标签、run ID 和 attempt 的四份产物，并核对 GitHub artifact 摘要。失败后先排查原因，需要重新生成候选时完整重跑，避免混用不同轮次的文件。

候选共 **10 个文件**。`<tag>` 含 v，`<arch>` 分别取 amd64 和 arm64。

| 文件 | 数量 |
| --- | --- |
| `octact_<tag>_windows_<arch>.zip`、`octact_<tag>_linux_<arch>.tar.gz` | 4 |
| `Octact-desktop-<tag>-windows-<arch>.zip`、`Octact-desktop-<tag>-linux-<arch>.tar.gz` | 4 |
| `Octact-source-<tag>.zip` | 1 |
| `SHA256SUMS` | 1 |

校验表逐行列出其他九份文件，按文件名排序，小写 SHA-256 与文件名之间为两个空格，LF 结尾。每个资产最多 96 MiB，校验表最多 4096 字节。Windows 桌面包根目录仅有 Octact.exe、octact-cli.exe 和 resources，技能文档在 resources/skills。Linux 桌面包保留 skills 目录。Windows 便携包入口为 octact-cli.exe。便携包按更新器允许的固定路径，把同一组文档附在 THIRD_PARTY_NOTICES.txt 内，可用 `octact setup --skills-dir <目录>` 导出。源码包含本仓库提交、两份固定来源的 EasyTier 源码与[重建说明](../easytier.md)。

## 审核与发布

从运行摘要记录 tag、完整 SHA、run ID、attempt 和 **SHA256SUMS 文件本身**的 SHA-256。解开候选 artifact，在目录内执行 `sha256sum -c SHA256SUMS`。核对程序版本、凭据保护、真实桌面、跨机操作、升级和回滚。候选保留 7 天。

在完整、干净、HEAD 位于对应提交且已有本地标签的官方仓库副本，用仓库所有者的本机 gh 登录。不设置 GH_TOKEN、GITHUB_TOKEN 或调试输出。以下 Bash 变量替换为已核准记录。

```sh
args=(--tag "$TAG" --sha "$SHA" --run "$RUN" --attempt "$ATTEMPT" --sums "$SUMS_DIGEST")
python3 -B packaging/release/publish.py preview "${args[@]}"
```

预览只读。获得草稿写入授权后才运行 `python3 -B packaging/release/publish.py draft "${args[@]}" --confirm`，核对返回的单个草稿 ID、说明和十个附件。上传中断先重新预览，来源一致时可补齐缺项。未知资产或摘要冲突要先排查。

获得公开发布授权后才运行 `python3 -B packaging/release/publish.py publish "${args[@]}" --draft-id "$ID" --confirm`。脚本复核标签、main、候选、草稿和每个上传摘要，发布后回读 immutable 与 latest。若回读异常，先检查实际远端状态，不要重复发布或改写旧标签。
