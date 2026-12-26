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

## GitHub 设置与边界

1. 保护 main，限制工作流和发版权限，仅允许经评审的提交进入主线。保护 `v*` 标签的创建、修改和删除，核实批准的发布身份能在公开草稿时创建目标标签。保持 PR 工作流只读，不启用向 fork 发送写令牌或机密的选项。审查具有工作流写权限的账号，防止其他工作流改写发布资产。
2. 由所有者事先[启用不可变发布](https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases)。创建 GitHub Environment `octact-release`，部署分支只允许 main，并设置获授权的审批人。禁用绕过，条件允许时禁止自批。不要依赖自动创建的空环境。
3. 设置仓库变量 `RELEASE_ACTOR_ID` 为获授权发版人的 GitHub 数字 ID。环境 Secret `IMMUTABILITY_READER` 仅供读取官方仓库的[不可变发布设置](https://docs.github.com/en/rest/repos/repos#check-if-immutable-releases-are-enabled-for-a-repository)，使用限本仓、限期、Administration 只读的 fine-grained token。该接口需要管理读取权限，普通工作流令牌无法授予此项。缺少凭据、权限不足、设置关闭或接口异常均阻断写入。不得将个人写令牌作为替代。
4. 只读构建使用隔离 runner，依赖安装、构建和测试均无发版权限。写作业只取同一次运行的指定 artifact ID，核对构建作业传出的清单摘要和每个文件，使用自带的 `GITHUB_TOKEN` 的 contents 写、actions 读权限操作[发布 API](https://docs.github.com/en/rest/releases/releases)。构建不依赖 PR 产物或缓存。使用现有 GitHub 托管运行器和一天的临时工件保留期，先核对现有额度，禁止擅自开通付费服务。

## 手动发布

在 Actions 选择 **Octact portable release**，固定分支 main。每一步都填相同的完整小写 `sha` 和带 v 的 `tag`。只有受保护的当前 main 和这个 SHA 的 push 事件 Octact CI 成功才可继续，核对 `checks` 与六个 `native` 任务，任何缺失、跳过或失败都要先解决。分支不符会跳过作业，跳过不算预演通过。PR、推送和标签事件不会触发发布。

1. 选择 `preview`，其余输入留空。下载运行工件，复查六包、清单、SBOM、许可和生成的说明。按目标机分别解压，验证摘要后运行 `octact version`，核对版本、平台、提交与 `modified=false`。验证真实旧版到新版升级、失败回退、数据保留和目标平台限制，并记录未测项。首发无正式旧版时在隔离副本验证开发版迁移。此步不会创建标签或 Release。
2. 取得草稿授权后选择 `draft`，`confirm` 填 `draft <tag>@<sha>`，实际输入不含尖括号。核对审批页面、工件和摘要。作业只创建或续传当前提交唯一且元数据完全匹配的 Actions 草稿，逐个检查 GitHub 返回的名称、状态、大小和 `digest`。记录日志中的 `Verified draft` 数字 ID，人工核对草稿及全部七个附件。
3. 单独取得创建标签与公开授权后选择 `publish`，`draft_id` 填上一步数字，`confirm` 填 `publish <tag>@<sha>`。审批前确保没有其他人编辑草稿、标签或仓库设置。作业重新构建并比对所有摘要，紧邻公开前再检查主线、CI、设置、标签和草稿，仅对已完整的草稿提交一次公开请求。完成后核实返回 `immutable=true`、标签指向批准 SHA，复核公开页面与附件。不可变发布的自动证明可用 `gh release verify <tag> --repo Rowe1104/Octact` 与 `gh release verify-asset <tag> <file> --repo Rowe1104/Octact` 独立核验。

### 故障恢复

- 中断后先查询远端事实。保持主线 SHA 和授权不变时，重新执行 `draft` 仅补缺失附件，已上传且摘要相同的附件复用。公开操作不补传。新运行重建出的字节必须与已传附件一致。
- 同名标签、已发布版本、多个草稿、不同作者或提交、额外附件、上传残留、摘要或说明差异均停止。记录证据，请维护者单独处置。工具不删除、不覆盖、不强推、不自动回滚。主线变动时重新评审并预演。
- GitHub 对草稿检查和公开没有跨请求的原子锁。工作流串行只能协调本流程，审批期间须禁止并行人工或其他工作流写入。公开响应丢失、公开后复核失败时先检查远端标签、Release、不可变状态与摘要，切勿盲重试。发现错误暂停分发，按安全流程通报，使用新版本修正。
