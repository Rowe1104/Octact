# 在本机更新 Octact 便携版

更新针对 [Rowe1104/Octact 正式发布](https://github.com/Rowe1104/Octact/releases) 的单一用户便携目录。首次安装请先核验来源、版本和平台，按发布校验表复核下载文件，完整解到本人独占写权限的新目录。保留根目录的清单和 desktop 子目录。系统安装包、服务、开发树和单独复制的程序应使用原部署工具维护。不要给更新命令提权。

## 检查与安装

在便携目录打开本机终端。Windows PowerShell 使用 `.\octact.exe`，Linux 和 macOS 使用 `./octact`。以下示例中的 `octact` 代表相应路径。

```sh
octact version
octact update check
octact update apply
octact version
```

1. `version` 只读本机构建信息。`update check` 查询公开正式版，显示当前版本、目标版本和发布说明摘要。已是最新时直接结束。开发构建 `dev` 只允许检查。未发布和仓库不可访问都可能返回 404。
2. 先在本机暂停访问，停止这份安装启动的 Daemon、指示器、MCP 和其他客户端，关闭使用这些资源的程序。保留配置和备份。更新不会强杀进程、自动提权、重开入站或重启服务。
3. `update apply` 重新检查。核对版本和说明后，在终端键入目标标签（含小写 v，不回显）并回车。直接回车取消。确认后才下载校验表和当前平台的压缩包。没有无人值守确认选项。请保留成功回执中的回滚命令。
4. 再次执行 `version`，核对版本、平台及提交。复核策略后按[运行指南](runtime.md)手动启动。更新不迁移或还原用户数据。

Windows 还可运行 `.\octact.exe update dialog`。独立原生窗口先询问是否联网，发现新版再展示说明并单独确认安装，默认选“否”。窗口不占用 Daemon 的急停线程。三端工作台的“本机更新”页保留安全栏和急停。离线原型禁用更新按钮，列出本机命令。[原生桌面版](../desktop.md)的 `requestUpdate` 只请求原生确认和检查。桌面 CLI 仅允许 `update check`，拒绝 apply、dialog、rollback 和 recover。桌面先核验官方便携 latest，再按其版本读取 `/releases/tags/desktop-vX.Y.Z`，核对相同完整提交、不可变正式状态、五个精确桌面文件、源码包和 SHA256SUMS 的地址与摘要字段。两页未配齐或无本机架构时不会推荐便携文件。按[安装指南](../install.md)人工核验桌面包，另解到新目录。静态预览不加载原生宿主。

## 回滚与中断恢复

```sh
octact update rollback <backup-id>
octact update recover
```

- 回滚只接受成功回执中的 24 位小写十六进制编号。核对提示，再输入旧标签。当前安装、记录和备份必须匹配，不能指定任意文件、URL 或降级标签。保留 `.octact-backup-<编号>` 及其对应的 `.octact-<编号>/`，回滚全程离线。
- 若出现 `ERR_UPDATE_ROLLED_BACK`，旧版已复核。若出现 `ERR_UPDATE_PENDING` 或安装被打断，退出占用进程，确认有足够空间，执行 `update recover`，按提示确认恢复到事务开始前的版本。若在两次重命名之间中断导致主程序缺失，读取根目录 `.octact-pending` 的首个字段，人工核对它是 24 位小写十六进制，再从 `.octact-<编号>/old/` 运行该目录的 `octact.exe update recover` 或 `./octact update recover`。不要将记录内容当作脚本执行。
- 恢复后重新核对版本。记录损坏、文件归属不明或恢复失败时保持停机，保留完整目录，用已验证的正式包另建干净目录，人工检查后再迁移自有资料。不要直接删除待恢复标记。
- 每次安装使用独立事务目录。已中止的事务可能保留 `.octact-aborted-<编号>` 和对应暂存目录，准备阶段失败也可能留下未启用的暂存文件。确定没有更新在运行、没有待恢复标记且不再需要该次备份后，人工核对归属再清理。升级器不递归删除所在目录。

| 提示 | 处理 |
| --- | --- |
| `ERR_UPDATE_NOT_FOUND` | 核对仓库可见性，等待正式发布 |
| `ERR_LIMIT`、`ERR_TIMEOUT`、`ERR_UNAVAILABLE` | 检查网络或等待限流解除，手动重试 |
| `ERR_UPDATE_INVALID` | 核对发布、不可变标记、版本、平台、摘要和可执行权限，禁止跳过校验 |
| `ERR_BUSY`、`ERR_UPDATE_CONFLICT` | 检查实例占用、同名文件、当前清单、链接、目录权限和空间 |
| `ERR_CANCELLED` | 未获得本机交互确认，不安装 |
| `ERR_UPDATE_UNCERTAIN` | 最后一次目录写入未确认，请先核对版本和备份，禁止盲目重试 |

## 边界与验收

本机命令在建立节点客户端之前分派。更新不注册业务 RPC、管理 RPC 或 MCP 工具。非更新路径不会查询发布。只在明确操作后发起 HTTPS GET，使用系统信任链和固定 User-Agent，不读取 GitHub 凭据，不提交节点标识、配置或遥测。GitHub 可见正常请求的来源 IP，下载文件名包含所选系统和架构。

- 元数据固定为 `https://api.github.com/repos/Rowe1104/Octact/releases/latest`。按 [GitHub Releases API](https://docs.github.com/en/rest/releases/releases) 检查正式、非草稿、不可变和 [资产摘要](https://docs.github.com/en/rest/releases/assets)。标签为 `vMAJOR.MINOR.PATCH`，三段各至多 18 位十进制，拒绝前导零、预发布和在线降级。发布说明以纯文本显示，移除控制符并限制长度。
- 只接受官方仓库对应标签的精确资产地址。资产下载允许一次 HTTPS 跳转到 `release-assets.githubusercontent.com` 的发布资产路径。无镜像、授权头、脚本或降级来源。元数据最多 1 MiB，检查限时 20 秒，单次下载限时 3 分钟。
- 六个 `octact_<tag>_<goos>_<goarch>` 包与一份 `SHA256SUMS` 必须齐全。系统为 windows、linux、darwin，架构为 amd64、arm64。Windows 用 ZIP，其余用 tar.gz。逐个比对六条 SHA-256 与 API，实测下载长度并校验两个下载文件。每个压缩包最多 96 MiB，解包总量最多 160 MiB，至多 65 个普通文件。归档只含文件条目。
- 包内 `OCTACT-MANIFEST.sha256` 覆盖除自身外所有文件。两份校验表均按 ASCII 文件名升序，每行由小写 64 位摘要、两个空格、文件名和 LF 组成。仅允许根目录主程序、LICENSE、THIRD_PARTY_NOTICES.txt、SBOM.json、包内清单及 `desktop/index.html`、`desktop/octact-mark.svg`、`desktop/assets/` 单层 JS 和 CSS。拒绝路径别名、链接、重复、额外文件及摘要不符。安装前检查 Go 目标信息，在暂存目录运行已校验程序的 `version` 核对实际版本。
- 在本人管理的本地文件系统上操作。不要放在不可信共享目录，更新期间禁止其他程序改写文件。Unix 目录和文件需本人所有，组和其他用户无写权限。默认安装无后台更新进程。使用共享运行锁和排他安装锁、同卷暂存、不覆盖的重命名和待恢复记录。变更旧版独有文件前先验归属和内容，只迁入备份。原目录内其他文件保留。多文件切换期间通过标记阻止常规入口启动，无法保证外部程序读到一致快照。

离线回归执行 `go test -count=1 ./core/internal/update ./checks` 和本机平台测试，桌面按[前端验证说明](../../desktop/README.md)执行。发版验收还需用隔离副本复验实际发布的不可变字段、两个下载、目标平台原生启动、占用、回滚和中断恢复，避免把交叉编译或离线演示记作实机升级。
