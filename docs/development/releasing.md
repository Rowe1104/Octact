# 稳定标签自动发布

**推送正式标签即启动公开发布。** 维护者须在推送前取得打标签和公开发布两项授权，审定版本、变更说明、许可、安装与实机验收结果。流程无需中途批准、本机发布程序、PAT 或额外服务。普通分支推送、PR、预发布标签和标签删除均不触发正式发布。

## 发版前

1. 仓库所有者核对默认分支为受保护的 main，正式标签规则禁止更新和删除，Settings 中已开启不可变发布。内置令牌没有[管理读取权限](https://docs.github.com/en/rest/repos/repos#check-if-immutable-releases-are-enabled-for-a-repository)，无法在公开前查询该设置。工作流核验历史正式版不可变，公开后检查新版本的 `immutable`。历史状态不能保证当前开关仍开启。
2. 从完整远端历史和**已公开的稳定 Release** 推导版本。根目录 CHANGELOG.md 保留历史原文，顶部为 `## vX.Y.Z` 和非空说明。使用 [version.py](../../packaging/release/version.py) 核对生成的提交记录。每段是无前导零的十进制整数，最大 65535。首版为 v0.1.0，后续按非合并提交的最高变更级别递增，破坏性变更升主版本，feat 升次版本，fix、perf、revert 升补丁。单纯流程调整用 `ci(release): ...`，不新增发布项。
3. 本地离线建议默认考虑全部已合并标签。存在未发布或已撤销的标签时，在独立副本中核实远端 Release 和标签，向 `--published` 列出全部已公开的稳定版本。先核对本地标签与远端提交完全相同。按下节准备说明并审阅差异后合入主干。Actions 自动分页读取正式版，排除草稿、预发布和本次标签，检查版本、历史和生成段完全一致。不要复用或移动旧标签。
4. 等待目标 main 提交的 push CI 成功，须有 `checks` 和四个 [native 任务](../../packaging/release/publish.py)。所有者在该提交上新建并单独推送一个受保护的轻量标签 `vX.Y.Z`。发布期间让 main 保持在该 SHA，避免同时发布多个版本。

## 准备双语快照

在完整历史上运行 `python -B packaging/release/version.py` 查看计划。若指定 `--published`，两次运行都传入同一份完整的稳定版本列表。无可发布提交时不新增版本。

1. 只在 [CHANGELOG](../../CHANGELOG.md) 顶部新增计划版本段。沿用 v0.4.0 格式，`## vX.Y.Z` 下依次写 `### Upgrade from vA.B.C / 从 vA.B.C 升级`（上一正式版）、英文和中文各一段，再写 `### Highlights / 主要变化`。各段间空一行，每条亮点用相邻两行 `- ` 列出英文、中文。先写迁移风险，总计不超过 2048 UTF-8 字节。人工复核译义、实测范围和兼容限制。
2. `python -B packaging/release/version.py --write` 校验历史，更新提交记录，并同步双语 README、文档索引、安装、桌面、升级和 server.json 版本。仅重刷快照可运行 `python -B packaging/release/sync_docs.py --write`。保留 `<!-- octact:… -->` 边界，标记外内容手工维护。版本入口对应源码快照，标签公开前链接可能尚不可用。线上稳定版以 [Latest](https://github.com/Rowe1104/Octact/releases/latest) 为准。
3. `python -B packaging/release/sync_docs.py --check` 离线只读显示差异。纯文档 PR 由基线程序检查，其余 PR 和主干运行公共检查，标签计划再核对目标版本。合并前复核两种语言、选择矩阵、同版脚本与摘要。静态包内含英文 README，桌面包内含桌面指南，源码包按标签提交归档。发布后的文档修订只进入主干与后续包。

## 从标签到候选

[Octact release candidate](../../.github/workflows/release.yml) 只读，限定官方仓库、所有者及其重跑、创建事件、受保护标签、当前 main 和成功的同 SHA CI。校验通过后运行公共检查与四个原生任务。每个 runner 生成 CLI 和桌面安装包，只收集 dist/installers 中的 Setup.exe 和 .deb。汇总限定同仓库、SHA、标签、run ID、attempt 的四个 artifact，校验摘要、成员和载荷。汇总时从两个通过校验的 CLI deb 提取原始载荷，生成与本地 build_installers.py 相同格式的静态归档。回读时逐项比对二进制、许可、第三方说明、SBOM、README.md 和包内 SHA256SUMS。不会发布带桌面资源的中间包。候选保留 7 天。

候选共 **12 个文件**。`<tag>` 含 v，`<arch>` 分别取 amd64 和 arm64。

| 文件 | 数量 |
| --- | --- |
| `Octact-cli-<tag>-windows-<arch>-Setup.exe`、`Octact-cli-<tag>-linux-<arch>.deb` | 4 |
| `Octact-desktop-<tag>-windows-<arch>-Setup.exe`、`Octact-desktop-<tag>-linux-<arch>.deb` | 4 |
| `Octact-cli-<tag>-linux-<arch>.tar.gz` | 2 |
| `Octact-source-<tag>.zip` | 1 |
| `SHA256SUMS` | 1 |

校验表逐行列出其他十一份文件，按文件名排序，小写 SHA-256 与文件名之间为两个空格，LF 结尾。每个资产最多 96 MiB，校验表最多 4096 字节。Windows 由 Inno Setup 生成当前用户安装程序，Linux 提供 Debian 软件包和无图形依赖的 CLI 静态归档。桌面版安装五份可读的技能文档。两版都可通过 setup --skills-dir 导出内置技能。收集和只读复验时均校验安装包头、平台、版本、实际载荷、资源摘要、许可和 SBOM。源码包含本仓库提交、两份固定来源的 EasyTier 源码与[重建说明](../easytier.md)。

## Linux CLI 安装演练

从目标标签取回并审阅 [scripts/install.sh](../../scripts/install.sh)。先执行 `sh install.sh --version vX.Y.Z --dry-run` 检查选择，再去掉 `--dry-run` 安装。省略版本时通过 GitHub Latest 重定向锁定一次版本。早于提供静态包的版本只能使用其已有安装包。

- `--method auto` 在有 Debian 标记和 dpkg 时选 deb，非 root 通过 sudo 执行 dpkg。其他环境或传入 `--prefix` 时选 tar。可显式传 `--method deb` 或 `--method tar`。
- tar 默认写入当前用户的 `~/.local/bin/octact`，root 默认写入 `/usr/local/bin/octact`。可用 `--prefix /opt/octact` 指定安装到 `/opt/octact/bin/octact`。脚本不启动服务，不修改 PATH。手动安装的二进制需自行替换或移除。
- 需要 curl、awk、sha256sum、mktemp 和相应解包工具。脚本只接受同一版本 SHA256SUMS 中唯一匹配的摘要，核对后才安装。摘要用于检查下载内容与该次清单的一致性。验收时用绝对路径执行 `octact version`，核对平台、版本和提交。

## 自动发布与权限

[Octact publish](../../.github/workflows/publish.yml) 由候选工作流完成事件触发。两个任务均检出该事件对应的默认分支 SHA，禁用凭据持久化，不恢复缓存，也不运行候选中的代码。全仓库通过同一个并发组串行发布。只允许最高稳定标签，旧触发器不能覆盖新版本。

- `verify` 只有 contents 和 actions 读取权限。[Actions 入口](../../packaging/release/actions_publish.py) 通过 API 复验候选工作流路径、ID、仓库、所有者、七项任务、提交和轮次，下载唯一候选，校验 ZIP、清单和全部载荷。只输出 artifact ID 和 SHA-256。
- `publish` 单独获得 `contents: write` 与 `actions: read`，仅脚本步骤显式接收内置令牌。再次验证来源和候选绑定后，在内存中核对 ZIP 和十一项校验和。凭据只交给固定 GitHub API 的 gh 子进程。旧本机入口仍限制为所有者本机身份，禁止在 Actions 使用，不能接管机器人草稿。
- 每次写入前复查主干、CI、标签、候选和同名发布。由 github-actions[bot] 创建唯一草稿，正文含审核说明、源码 SHA 和候选绑定。逐个核对名称、上传状态、长度、摘要。全部吻合后仅一次切换为正式版和 Latest。随后检查标签、不可变属性、正文、Latest 和匿名可见的资产目录，并从公开链接下载十二个文件逐字节比对。

## 发布后的只读复核

公开下载回验成功后，独立的 [Octact release audit](../../.github/workflows/audit-release.yml) 以 `contents: read` 核对轻量标签、发布来源、正式不可变状态、正文、线上文档、资产目录及公开 SHA256SUMS 与 API 摘要。验证器从受保护主干运行，只读取标签数据。它直接依赖 publish 成功，避免依赖内置令牌产生的 [Release 事件](https://docs.github.com/en/actions/how-tos/write-workflows/choose-when-workflows-run/trigger-a-workflow)。

仅此复核失败时，所有者在受保护 main 上手动运行 **Octact release audit**，输入原标签和已审核的完整 SHA。也可在完整、已核准的主干检出中用 `python -B packaging/release/audit_release.py --tag vX.Y.Z --sha <完整提交>` 只读复核。不会重新发布或登记。主干前移后仍按原提交比对，已有更高正式版时只报告历史快照。v0.4.0 的原始提交尚无生成标记，仅核对旧快照。复核不代替发布时十二份文件的逐字节回验。

## 失败与恢复

| 现象 | 处理 |
| --- | --- |
| 候选失败或混用轮次 | 查明原因，在没有同名草稿时完整重跑候选。仅重跑部分构建任务无法通过同一 attempt 检查。 |
| 发布失败或写请求响应不明 | 先检查远端状态与两个运行摘要。在保留期内重跑原 **Octact publish**，保持原候选 run 和 attempt。相同来源、作者、正文及摘要的草稿只补缺项，公开版本只回验。 |
| 草稿重名、残缺的 starter、额外文件、正文或摘要冲突、候选过期 | 停止并交维护者核查。自动化不删除草稿或附件，不混用新旧构建，不改规则或标签。任何清理须单独授权。 |
| main 已移动、版本错误、最新标签变化 | 停止并重新评估发布计划。不要强推、回移或重建已存在的标签。 |
| 已公开但回验失败 | 立即停止分发并检查公开页面和下载。仅网络或可见性延迟时可按上文重跑发布回验。不可变版本不能原地替换，内容错误按新版本修复，客户端恢复见[升级与回滚](updates.md)。 |

[本地验证](build.md)使用临时 Git 仓库和模拟的 GitHub API，不创建真实远端标签、草稿或 Release。真实 Actions 令牌权限、原生安装和公开下载仍需在获授权的正式流程中验收。

## 独立登记 Official MCP Registry

[server.json](../../server.json) 使用 [2025-12-11 正式 schema](https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json)。Octact 随 GitHub Release 二进制分发，按[官方手动安装规则](https://github.com/modelcontextprotocol/registry/blob/v1.8.53/docs/reference/server-json/official-registry-requirements.md#installation-or-connection-information)用 HTTPS `websiteUrl` 指向客户端接入指南。安装后用 `octact setup` 或绝对路径加 `mcp` 参数启动 stdio。没有独立包或公网 MCP 地址，省略 `packages` 和 `remotes`。本机认证接口与令牌不得写入登记信息。

1. 发版前核对自动同步的 `version` 与 CHANGELOG 首个稳定版本一致（去掉 v）。GitHub 发布不代表 Registry 已登记。运行 `python -B -m unittest discover -s packaging/release -p test_registry.py` 离线核对。手动检查公开指南、仓库所有权和命名空间 `io.github.rowe1104/octact`。
2. 所有者在受保护的 main 手动运行 [Publish Octact to MCP Registry](../../.github/workflows/publish-mcp.yml)，填入带 v 的标签并保留 `dry_run=true`。先核对版本，按[官方流程](https://modelcontextprotocol.io/registry/github-actions)验证固定版发布器的 Sigstore 签名，再将公开元数据送到 Registry 执行 `validate`。演练不登录、不登记，允许在打标签前运行。
3. 取得登记授权后，在 main 仍指向标签提交、同版稳定 Release 已公开且不可变时，关闭 dry run 再运行。仅此路径使用 GitHub OIDC 登录并发布。核对 Registry 中名称、版本和安装链接，响应不明时先查询已有记录。
4. 首次演练与登记通过前保持独立手动触发。日后若获准联动，可将登记步骤封装为可复用工作流，由 publish.yml 在公开下载回验成功后单独调用，传入已验证的标签和提交，保留来源校验及最小权限。直接监听标签推送会早于正式资产可用。

## Windows 入口和升级验收

发布前按[构建指南](build.md)同时生成桌面和独立 CLI 安装包，在回读中检查版本清单、各成员摘要及启动器的 PE 架构。启动器由 platform/windows/bootstrap 生成。版本目录和选择记录的格式是跨版本契约，新包必须兼容已经安装的固定入口。若确实需要变更它，先使用原版入口验证可读性，另行安排停用客户端后的受控维护安装，并在发布说明中注明维护参数、回退版本及恢复步骤。

至少覆盖原 v0.3.0 / v0.4.0 / v0.5.0、混版迁移、同版重装、跨两个版本的常驻 MCP、损坏指针、首次工作台失败、客户端退出回收、卸载重装。核对原路径的 version、工作台就绪记录、系统卸载版本、真实任务输出及用户数据，不能只看启动器 PE 版本或安装进程退出码。Windows 单用户隔离验证方法见[安装维护说明](../../packaging/windows/README.md)。

平铺版本迁移须先验证原始 Setup 资产与同次发布的 SHA256SUMS 一致，随后顺序拼接 INSTALL.json 原始字节（包括 LF）与每个原始载荷文件，计算并独立复核整体 SHA-256。Windows 固定入口的迁移表只收录已复核的字节流。对缺失的版型或架构按无可信回退点处理，不能以路径、版本字段或本机旧版自报健康。验收连续两次未就绪、过期就绪事件、指针锁定与损坏、取消等待、等待期间新入站设备和安装前后相同实例目录。

可在离线资产目录运行 `python -B packaging/release/verify_legacy_windows.py <目录>` 复核全部 12 个历史回退摘要。每个标签 v0.3.0、v0.4.0、v0.5.0 各有一个同名子目录，内含四份官方 Windows Setup、SHA256SUMS 和同版 GitHub Release API 响应 metadata.json。先通过官方仓库的远端标签核对提交，不能只信任本地标签。脚本检查正式版状态、官方下载地址、API 摘要及大小、校验清单、安装包绑定、PE 架构、桌面与 CLI 的摘要绑定和原始载荷流。它不执行安装包，也不更新信任表。
