# 便携版发布指南

唯一发布源为 [Rowe1104/Octact Releases](https://github.com/Rowe1104/Octact/releases)。本流程仅发布六个便携包和 `SHA256SUMS`。它不构建 MSI、DMG、DEB 或 RPM，不安装服务、不启用入站，也不处理用户数据。获得推送、PR、合并、打标签与公开发布各自的授权后再执行对应操作。没有授权时只做本地预演。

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
tag=v0.1.0  # 按本次计划替换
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
- 工作流仅用 GitHub 自带的只读权限检查 main、读取 Actions 并构建工件。所有发布写入都使用本机 `gh api`，不需要另建令牌、环境、机密或服务。先核对现有运行与存储额度，禁止擅自开通付费服务。

## 构建与复核候选包

1. 完成合并后，在官方仓库 Actions 选择 **Octact portable candidate**，分支选 main。由所有者手动运行，输入已审核的完整小写 40 位 SHA。不得用 PR 工件、分支构建或其他工作流代替。PR、推送和标签不会触发此工作流。
2. 作业只接受受保护 main 的当前提交，要求该 SHA 的 push 事件 Octact CI 最新运行成功，`checks` 和六个 `native` 任务必须齐全且成功。按完整历史自动计算标签，校验变更记录并构建六包。跳过作业、无可发版本或无候选工件均不得继续。
3. 记录运行页面的 run ID、运行次数 attempt、版本、SHA 和摘要。下载候选 ZIP 至仓库外，解压到空目录。临时工件保留七天，过期须重建并重新审核。检查六包和唯一的 `SHA256SUMS`，在该目录运行以下命令。第一行计算的 64 位小写值须与工作流摘要一致，作为后续 `--sums` 参数。不要填写外层 ZIP 摘要。

```sh
sha256sum SHA256SUMS
sha256sum -c SHA256SUMS
```

4. 在隔离目录检查各包的清单、许可、SBOM、版本、平台与源码提交。目标机运行 `octact version`，确认 `modified=false`。复测升级、失败回退、数据保留与平台限制，记录未测项。首发无旧正式版时使用隔离副本验证开发版迁移。候选包仅用于验收。

## 在维护者本机分阶段发布

使用官方仓库的干净完整检出，HEAD 必须与批准提交一致。先核实 origin 并执行 `git fetch origin main --tags`。下面的 Bash 参数只填写一次，来自同一份已复核候选。未授权写入时只运行第一段。

```bash
candidate=(--sha '<完整提交>' --tag '<v版本>' --run '<数字运行ID>' --attempt '<数字运行次数>' --sums '<SHA256SUMS文件摘要>')
python3 -B packaging/release/publish.py preview "${candidate[@]}"
```

`preview` 只读，不创建草稿、标签或 Release。脚本核对[工作流运行](https://docs.github.com/en/rest/actions/workflow-runs)、执行者、事件、分支、SHA、工作流文件及 ID，按当前次数锁定唯一的[工件](https://docs.github.com/en/rest/actions/artifacts)。每次独立从 GitHub 下载，核验 API 的 ZIP 大小和 SHA-256，再在内存中核对七个文件、人工复核的清单摘要和全部包摘要。脚本不接受本地替代包。发现同名草稿时复核元数据和已上传资产。

获得创建或续传草稿的授权后执行第二段。

```bash
python3 -B packaging/release/publish.py draft "${candidate[@]}" --confirm
```

记录 `Verified draft` 后的数字 ID。人工核对草稿说明、提交和全部七项资产。说明末尾的隐藏注释绑定候选身份、工件 ID 和 ZIP 摘要，保留原文。草稿操作不公开版本。取得创建标签和公开发布的单独授权后，填入刚刚确认的草稿 ID，继续使用原候选参数。

```bash
python3 -B packaging/release/publish.py publish "${candidate[@]}" --draft-id '<数字草稿ID>' --confirm
```

创建草稿、逐一上传和公开前都会重新查询当前身份、候选、主线、CI、不可变设置、标签和草稿。已有资产须名称、状态、字节数和摘要全部匹配。公开操作只对指定且完整的草稿发出一次请求，随后核对标签提交、正式版不可变状态与七项资产。再从公开页面核验，可使用 `gh release verify <tag> --repo Rowe1104/Octact` 和 `gh release verify-asset <tag> <file> --repo Rowe1104/Octact` 独立复核。

### 故障恢复

- 中断或回执丢失后先查询[远端发布状态](https://docs.github.com/en/rest/releases/releases)，切勿盲重试。候选及授权未变且仍为草稿时，用原参数重新预演并执行 `draft`，只补缺失附件。公开操作不补传。
- 任一工件被换、运行重跑、主线移动、草稿归属或内容不符、存在重复项、残留上传、标签冲突或发布后复核失败，立即停下并保留证据。脚本不覆盖、不删除、不强推。新候选须重新审核，旧草稿须由维护者另行处置。
- 检查与写入之间没有跨请求原子锁。发布期间禁止并行运行脚本或人工编辑草稿、设置和标签。若已公开但核验异常，暂停分发，按安全流程通报并以新版本修正。
