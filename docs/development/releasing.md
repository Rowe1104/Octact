# 桌面版和便携版发布指南

唯一发布源为 [Rowe1104/Octact Releases](https://github.com/Rowe1104/Octact/releases)。同一提交对应两个独立正式发布。唯一 latest 为 `vX.Y.Z`，严格保留六个便携包和 `SHA256SUMS`。桌面 `desktop-vX.Y.Z` 不参与稳定版本计算，不得成为 latest。双发布工具要求已存在旧版不可变便携 latest。它不构建 MSI、DMG、DEB 或 RPM，不安装服务、不启用入站，也不处理用户数据。获得推送、PR、合并、打标签与公开发布各自的授权后再执行对应操作。没有授权时只做本地预演。

## 版本与变更记录

在有完整提交历史与全部标签的独立工作树中操作。核对 origin 指向官方仓库，先取得最新 main、标签和已公开版本，确认稳定标签均对应正式发布，且没有孤立、撤回或同名草稿需要处置。不要创建本地项目标签来测试。使用 Python 3.9 以上版本，脚本从仓库根执行。

```sh
git remote -v
git fetch origin main --tags
git status --short --branch
python3 -B packaging/release/version.py
python3 -B -m unittest discover -s packaging/release -v
```

- 只识别 HEAD 可达、无前导零的 `vMAJOR.MINOR.PATCH`，取数值最大的稳定标签。忽略预发布、构建元数据和无关标签。无正式标签时首版固定为 `v0.1.0`。协议版本、MCP 日期和开发版标识另行管理。
- 自该标签之后统计非合并提交，含普通分支合入的提交和 squash 后留下的提交。Conventional Commits 标题中的 `!` 或正文行首的 `BREAKING CHANGE: `、`BREAKING-CHANGE: ` 升主版本，0.x 同样适用。`feat` 升次版本，`fix`、`perf`、`revert` 升补丁版本。取最大幅度，低位清零。纯文档、测试和维护等不会单独发版。返回 `"version": null` 时停止。
- 首发人工整理 [CHANGELOG.md](../../CHANGELOG.md) 的能力、限制和迁移。后续在待发布分支执行 `python3 -B packaging/release/version.py --write`，会在最新章节的 `### 提交记录` 下按实际提交生成链接。可在该小节上方写人工说明。重复执行会保留说明，已发布历史须与上一标签完全一致。若草稿期间变更级别提高，先复核并调整未发布章节的版本标题，再生成。
- 审核公开文字、迁移、回退与已知限制，确认没有内部信息。将记录作为 `chore(release)` 提交，走正常评审。不要把发版准备 squash 成掩盖业务变更的维护提交。合并方式会改变 SHA，必须在最终主线再次检查。若合并改变已记录的提交，另走修正记录的 PR，保留原业务提交的历史。

## 本地预演

使用新检出的干净目录，完整历史，输出写在仓库外。按[构建指南](build.md)准备 Go 1.27.5、非系统盘临时目录与缓存，另按[桌面说明](../../desktop/README.md)准备 Node 24.18.0 和 pnpm 12.26.0。Windows 使用非系统盘隔离环境，以下为 Bash 示例。不要复用旧 dist，缺工具、依赖或版本注入变量时中止。

```sh
set -eu
export GOTOOLCHAIN=local CGO_ENABLED=0
sha=$(git rev-parse HEAD)
tag=v0.2.0  # 按本次计划替换
python3 -B packaging/release/version.py --check "$tag"
go mod download
go mod verify
(
  cd desktop
  test ! -e dist
  test "$(corepack pnpm --version)" = 12.26.0
  corepack pnpm install --frozen-lockfile --ignore-scripts
  corepack pnpm test
  corepack pnpm build
)
out=$(mktemp -d)/portable
python3 -B packaging/release/bundle.py "$out" "$tag" "$sha"
(cd "$out" && sha256sum -c SHA256SUMS)
git diff --check
git status --short
```

正式构建前后核对工作树和完整 HEAD，使用 `-trimpath -buildvcs=false -mod=readonly`，分别注入 `octact/core/app.Version`（含 v）、`octact/core/app.revision`（完整 SHA）与 `octact/core/app.modified=false`。检查器从 PE、ELF、Mach-O 中读取三个实际字符串，核实目标、Go 工具链和编译选项，并拒绝带动态节或解释器的 Linux 节点。在构建宿主匹配时运行 `version`。交叉编译不等于目标机验收。

### 包契约

Windows 使用 `octact_<tag>_windows_<arch>.zip`，其他使用 `octact_<tag>_<goos>_<arch>.tar.gz`。goos 为 linux 或 darwin，各平台 arch 为 amd64、arm64。解压根即安装根，所有成员均为普通文件。仅 `octact.exe` 或 `octact` 为 0755，其余 0644。程序同时承担 CLI、Daemon 与 MCP 功能。没有 Unix 特权 Helper，桌面工作台为离线前端。

| 相对路径 | 内容 |
| --- | --- |
| LICENSE、THIRD_PARTY_NOTICES.txt | 项目许可证、桌面依赖声明、Go 与实际链接模块的许可和源码获取地址 |
| SBOM.json | CycloneDX 1.5，含产品版本、提交、架构、程序摘要、锁文件摘要与运行依赖 |
| desktop/index.html、desktop/octact-mark.svg、desktop/assets/ | 构建生成的 HTML、标志和单层 JS、CSS |
| OCTACT-MANIFEST.sha256 | 覆盖上述文件和程序，排除自身 |

原始 dist 的两份清单要通过实物全量核验。桌面许可证必须与根 LICENSE 相同，第三方声明并入根声明。若新增运行资源、源清单有未覆盖文件或前端依赖将被排除的元数据，先协调升级端白名单，再改打包工具。内外两份摘要均按 ASCII 文件名升序，UTF-8 无 BOM，每行小写 SHA-256、两个空格、正斜杠相对路径和 LF，外部仅六个资产 basename。工具写完后回读压缩包，对照原始字节、名称、权限与摘要。保留运行日志、SHA、摘要和验收证据至仓库外。

## 维护者与 GitHub 设置

- 维护者使用本人电脑已有的 GitHub CLI 登录。脚本固定访问 github.com 的 [Rowe1104/Octact](https://github.com/Rowe1104/Octact)，核实 origin、官方仓库 ID、所有者 ID、当前登录身份和管理权限。转移仓库或变更所有者时需先评审发布工具。不要导出令牌、设置令牌环境变量、启用调试输出，或向 Actions 上传个人凭据。
- main 必须保持受保护，工作流变更需评审。所有者须事先[启用不可变发布](https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases)，在本机有权读取[不可变设置](https://docs.github.com/en/rest/repos/repos#check-if-immutable-releases-are-enabled-for-a-repository)、下载工件并创建正式发布及对应标签。任何一步权限不足都停止。限制其他账号、自动化和令牌修改工作流、草稿及标签。
- 候选工作流仅用 GitHub 自带的只读权限检查 main、读取 Actions 并构建工件。所有发布写入都使用本机 `gh api`，不需要另建令牌、环境、机密或服务。先核对现有运行与存储额度，禁止擅自开通付费服务。

## 构建与复核候选包

1. 确认费用与存储额度、仓库设置和授权，排除同一版本与 SHA 的可用工件或在途运行。只由所有者在官方仓库受保护 main 手动运行 **Octact portable candidate**，输入最终主线完整小写 SHA。工作流保持 contents/read 和 actions/read，PR、推送和标签不触发候选。Octact PR 负责拉取请求，Octact branch feedback 负责普通分支推送，Octact CI 负责 main、标签和合并队列。只有 main push 的七项成功可用于发布核验。
2. release.yml 的 plan 校验 Git 历史、变更记录、受保护 main 最新 push 的 checks 与六个 native 任务。成功后 build 和 desktop 从同一 SHA 并行启动，使用 plan 的版本。build 生成原便携七项。desktop 按平台运行 pnpm native 和 `python -B packaging/desktop.py SYSTEM ARCH dist --sha SHA --tag vX.Y.Z`，Windows 另传 `--sdk`。完整检出和锁定工具要求与便携版一致，另见[开发依赖](../../desktop/README.md)。测试原生版本、启动、截图、急停和退出。Windows ARM64 托管拒绝测试仍在普通 CI，不进入正式桌面矩阵。
3. collect 等待 plan、build 和全部 desktop 成功后，按本次 run、attempt、SHA、目标收取五份工件，复核原生证据、程序与资源哈希、平台、签名后实物 SBOM 和源码。桌面附件为 Windows amd64 ZIP、Linux 和 macOS 各 amd64、arm64 tar.gz、Octact-source-vX.Y.Z.zip 与独立 SHA256SUMS。macOS 将 SBOM 放在 .app 旁以避免重签改变清单所指对象。确认 Windows 与 Linux 未提供应用发行签名、macOS 仅 ad hoc 签名且未公证。核验 [EasyTier 双来源、替换与重建](../easytier.md)、第三方许可和公共节点使用条件。上游 ZIP 字节变化须停下复核，不能自动接受新值。
4. 只接受完整成功的一次运行。记录 run、attempt、SHA、标签和两个作业摘要中的清单 SHA-256。分别下载 portable- 与 desktop- 开头的汇总工件到两个独立空目录，切勿混用同名清单。工件仅保留七天。分别执行以下两行，第一行须与对应作业摘要一致。检查每份清单恰有六条，解包实测各平台入口、升级、失败回退和原目录保留。检查原生五目标的 ready 和 paused 实拍。Linux Xvfb 仅覆盖受限出站。交叉编译不能替代原生验收。

```sh
sha256sum SHA256SUMS
sha256sum -c SHA256SUMS
```

## 在维护者本机分阶段发布

从官方仓库干净完整检出，先 fetch main 与全部标签，HEAD 为批准的最终 SHA。便携版 CHANGELOG 首行需链接对应桌面页，桌面正文模板为 packaging/release/desktop.md。正文末尾的两份候选绑定均需原样保留。以下为 Bash 示例，参数须来自同一工作流运行与次数。仅首段为只读操作。

```bash
candidate=(--sha '<完整提交>' --tag '<v版本>' --run '<运行ID>' --attempt '<次数>' --sums '<便携清单摘要>' --desktop-sums '<桌面清单摘要>')
python3 -B packaging/release/publish.py preview "${candidate[@]}"
```

工具检查所有者、工作流、CI、不可变设置、已有标签、旧 latest、工件来源和两份清单。每次从官方 API 下载两份工件，核验 ZIP 大小、摘要、文件集合和每项摘要，拒绝本地替代包。核对两个预览正文与目标提交。获得两份草稿的创建或续传授权后执行第二段。

```bash
python3 -B packaging/release/publish.py draft "${candidate[@]}" --confirm
```

记录 Verified drafts 输出的便携 ID 和桌面 ID，逐一人工核对两份草稿及各自七项附件，再次 preview。两个标签和公开操作均须事先获得明确授权。双发布没有跨请求事务，禁止同时编辑草稿、设置、标签和主线。先执行桌面步骤。

```bash
ids=(--draft-id '<便携ID>' --desktop-id '<桌面ID>')
python3 -B packaging/release/publish.py publish-desktop "${candidate[@]}" "${ids[@]}" --confirm
```

桌面发布显式设置 [make_latest=false](https://docs.github.com/en/rest/releases/releases#update-a-release)，核验不可变、标签提交及附件，回读 /releases/latest 仍指向上一个便携版。确认旧客户端仍能检查，桌面已公开且两份来源无变化，才可执行最后一步。

```bash
python3 -B packaging/release/publish.py publish "${candidate[@]}" "${ids[@]}" --confirm
```

便携版显式设置 make_latest=true。复核 /releases/latest ID、标签、不可变状态、七项资产、两个标签指向同一提交，分别用 gh release verify 与 verify-asset 核验。用旧版隔离副本复验升级、回滚和中断恢复，桌面检查只能引导至新桌面页，不得交叉安装。

### 故障恢复

- [托管 Mac 未分配补跑](build.md#托管-mac-未分配)只作用于构建作业及平台自动关联的下游，不触发任何发布写入。单项重跑会增加 attempt，未重跑的兄弟作业不生成新一轮工件。collect 不得拼接不同尝试，发布工具继续要求同次双包和所有者身份。机器人或跨 plan 尝试的桌面补跑仅验证原生行为，成功时写入验证摘要，不上传候选工件。collect 在检出和读取工件前明确失败，防止把单项验证通过当成整套候选成功。所有者须重新核对受保护 main、七项 CI 与授权，使用批准的完整 SHA 重新启动完整候选并复核。

- 每次写入前重新读取身份、来源、别名和资产。任何异常立即停止，先核实远端。草稿中断可用原参数重跑 preview 后再 draft，只补缺件，不删除或覆盖。禁止盲目重试公开请求。
- 桌面已公开时勿再创建或上传。确认不可变桌面、旧 latest 和完整便携草稿后，仅可用原参数与相同 ID 继续最后一步。发现 latest 错位、主线变化、候选过期或重跑、标签冲突、公开后核验异常时停止分发，保留材料并交维护者处置。不可变版本有误需另行发版。
