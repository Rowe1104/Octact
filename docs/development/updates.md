# 升级、回滚与恢复

<!-- octact:upgrade:start -->
> [!IMPORTANT]
> **从 v0.4.0 升级** · 备份实例数据和客户端配置，退出 Octact 并停止 MCP 进程。选相同版型和架构，核对 SHA256SUMS 后安装。Linux 静态版需手动替换。使用 OCR 请升级两端。在「连接 AI」补装可选 Skills，修改过的指南会保留并报错。
<!-- octact:upgrade:end -->

## 登录启动和桌面偏好

仅支持默认实例的正式桌面安装。登录启动默认关闭，`--instance-dir` 和 `OCTACT_HOME` 实例不注册。开关直接读写当前用户的系统登记，写完再读，不提交尚未保存的网络选项。登录启动只在“关闭到托盘”且托盘可用时隐藏。找不到托盘时显示工作台，运行中丢失托盘也会恢复窗口。普通二次启动仍唤醒工作台，登录启动遇到已运行的实例则退出。

- Windows 读取 HKCU 中本架构桌面安装路径，登记 `Run\Octact`，只运行带双引号的安装根目录 `Octact.exe` 加 `--autostart`。尊重任务管理器的禁用状态，不覆盖同名外部命令。原位升级保留登记，桌面卸载程序只删除本安装匹配的值。
- Linux 正式 deb 在首次配置时创建随机命名的符号链接，原位升级保留。当前用户的 `$XDG_CONFIG_HOME/autostart/Octact.desktop`（默认在 `~/.config` 下）通过 `TryExec` 和 `Exec` 使用该链接。关闭开关移除自有条目。卸载时包脚本只删除系统安装目录中的链接，用户文件可能保留，旧入口失效，重装不会复活。非正式包不提供该开关。

节点在持有实例锁时判断是否新建配置。新实例首次由桌面创建时默认自动检查，已存在配置但没有桌面偏好时沿用手动模式，提供一次开启提示。显式选择后不再询问。偏好保存在实例目录的 `desktop-preferences.json`，采用私有文件原子替换。读取失败或格式异常时保留原文件并暂停自动检查和提示，仍可读取活动状态、管理系统登录启动和打开固定仓库。修复文件后点击“重新读取”即可恢复。写入失败时显示 ERR_PREFERENCES_WRITE，自动检查和主动提示暂停。活动状态、系统登录项和固定仓库入口继续可用。待保存的计数、检查结果和已点击邀请在本次会话中保留，后台每 30 秒至多重试一次，也可手动重新读取。恢复写入不会重放失败的设置操作或再次打开浏览器。自启动状态不在该文件中缓存。

## 检查正式版

仅桌面调度自动检查。启动延迟随机 60 至 120 秒，距离上次成功检查（含手动）满 24 小时才检查。失败从 15 分钟起指数退避，最长 16 小时，并尊重更晚的限流恢复时间。自动检查不下载安装包，不覆盖已就绪的包。自动检查期间仍显示“检查更新”，点击即可接管原请求，不会重复发起检查。关闭开关会取消尚未被接管的自动请求并丢弃迟到结果。关闭提示卡与“稍后再说”均按正式版标签延后 24 小时，跨重启生效，新版本重新判断，手动入口不受影响。

桌面版在「设置 → 版本与在线更新」手动检查，命令行使用 `octact update check`。检查和下载仅在本机发起，远端和 MCP 不能触发安装。桌面通过原生桥接收更新事件，切换页面或隐藏到托盘后任务继续。发现可下载或已就绪的版本时，设置入口显示提示点。

1. 请求官方仓库的 `/releases/latest`，要求 HTTP 302 指向同仓库的正式版标签页。只接受规范的 `v主版本.次版本.修订号`。当前正式版等于或高于线上版本时直接返回结果，不再请求元数据。开发版显示可用正式版。
2. 有新版本时按标签查询 GitHub API，要求非草稿、非预发布且不可变。桌面进程可使用同一标签已验证响应的 ETag，只有命中该缓存才接受 304。客户端只要求匹配本机版本类型、系统、架构的安装包和 `SHA256SUMS`。核对上传状态、官方 URL、大小、摘要和清单内对应项，忽略其他附加资产。发布流程本身的完整目录检查仍然保留。
3. 仅在标签元数据接口返回 403 或 429 时，允许从同一官方标签读取 `SHA256SUMS`。界面提示本次未复核 immutable 标志，并在已知时显示限流重置时间。没有有效的重置时间时，桌面暂缓元数据请求一分钟。此时可能没有发布说明，文件大小也可能要开始下载后才能获取。文件摘要通过仅表示与该清单一致，无法替代发布不可变性验证。若探测、清单或安装包请求也受限，请待限流解除后重试。
4. Windows 每次请求重新读取环境代理，尊重 NO_PROXY，未指定代理时通过 WinHTTP 查找当前用户的系统代理、自动发现或 PAC 配置，再按结果使用代理或直连。切换 VPN 后可直接重试。Linux 使用 Go 的 `http.ProxyFromEnvironment`，读取进程环境。修改外部环境变量后需以新环境启动。

## 桌面下载与安装

点击「下载更新」后界面按进度显示已下载字节、总量、百分比和平均速率。安装包进入当前实例目录下的 `updates`，下载过程中独占创建同名 `.part` 文件，边写边计算 SHA-256。取消或失败会尝试删除临时文件。核对大小及摘要、同步并关闭文件后原子改名。已存在的同名文件必须重新通过校验才可复用。校验失败时不要打开该文件，请先排查本地文件和官方发布信息。

- Windows 桌面版可选择稍后重启，或点击「立即安装并重启」再确认。有入站设备时会说明断开影响。启动前重新校验安装包并在启动期间禁止替换和写入。启动参数为 `/SILENT /SP- /SUPPRESSMSGBOXES /NORESTART /NOCLOSEAPPLICATIONS /OCTACT_RELAUNCH=1 /OCTACT_INSTANCE=<当前实例绝对目录> /OCTACT_PARENT=<本次桌面进程号>`。仅在进程启动成功后，工作台才绕过关窗隐藏和退出确认，移除托盘图标并正常关闭节点、WebView 和安装锁。安装成功后安装程序尝试以普通用户身份重启桌面。启动安装程序不代表安装已完成，请核对重启后的版本。若未自动打开，请从开始菜单启动。
- Linux 桌面版打开安装包目录，复制界面给出的 `sudo apt install ./文件名.deb` 命令。先退出运行中的 Octact，再在该目录的终端中执行命令，安装后手动启动。工作台不代为提权。
- 「打开所在目录」只打开已就绪安装包所在的实例更新目录。「查看发布页」只打开官方发布列表或正式标签页。更新日志以纯文本显示。

### Windows 提示文件占用或桌面无法启动

新版 Setup 保留安装根目录的启动器和 MCP 命令。用原路径的 `octact-cli.exe version` 核实当前版本，固定启动器的文件版本不代表当前运行版本。已启动的 MCP 继续使用原版本。更新成功后，新进程使用新版本。待当前任务完成再重载客户端即可使用新功能。

- 桌面发起安装前检查本机正在处理的请求、分块传输、受管进程、终端和隧道。有任务时显示等待状态，继续处理现有任务。可随时取消等待，已下载的安装包会保留。空闲后只启动一次安装程序。若等待期间出现新的入站设备，会返回待安装状态，请检查后重新确认。旧工作台无法获得新检查，首次迁移请主动等待任务完成。
- 已安装版本的日常更新只写入独立版本目录并切换受保护的记录。首次从平铺安装迁移时会替换根目录入口，正在运行的旧 CLI 可继续使用原映像，迁移窗口内的新连接可能需要重试。旧版连接到已退出节点的 MCP 可能需要手动重载。独立 CLI 和桌面版必须安装到不同目录。
- 遇到文件占用时，先等任务结束。仅在需要更换入口且无法重命名时才需要正常退出使用该目录的客户端。校验安装包并在原目录重试。可加 `/LOG="日志路径"` 保留诊断记录。禁止选择忽略文件错误。勿手动修改版本目录或从其他机器复制版本选择记录。
- 查看 `resources/update.log` 区分暂存、切换、首次工作台就绪和回退。若新工作台在就绪前明确失败且有可用的回退版本，固定入口会恢复选择并退出。核对版本后手动启动一次。45 秒未收到就绪事件也会撤销尚未确认的版本选择，并通知对应的迟到工作台自行退出。不会强杀进程或自动重放操作。请先检查是否还有桌面进程，避免重复启动。全新安装、混版或无法验证旧版时没有可信回退点，启动失败后请核实日志并重试已校验安装包。

已发布的 v0.5.0 安装包不含该修复。从 v0.4.0 升级时若桌面打不开，先比较 `Octact.exe`、`octact-cli.exe` 的文件版本、`resources\metadata\INSTALL.json` 和系统卸载记录。若版本不同，先备份实例和客户端配置，按上面的退出步骤重新安装，核对四处版本一致后再启动客户端。桌面入口会校验 CLI 摘要，请勿单独替换其中一个文件。

如果安装程序已经退出但仍有 `.octact-pending`，请保留现场和该目录，参阅[安装程序恢复说明](../../packaging/windows/README.md)。不要直接删除标记后启动。

## 本地提示与安装互斥

原生桥只允许认证的顶层工作台调用 `window:preferences-status`、`window:set-autostart`、`window:set-auto-check`、`window:snooze-update`、`window:claim-prompt` 和 `window:open-github`，不增加 MCP、CLI 或远端方法。变更事件为 `window:preferences`，与动作响应共享递增的 `revision`。前端忽略旧快照，只有本次领取成功的调用方可展示一次性提示。读取或持久化失败返回 `ERR_PREFERENCES`，系统登记失败返回 `ERR_AUTOSTART`，打开外部目标失败返回 `ERR_UPDATE_OPEN`，失效或重复领取返回 `ERR_BUSY`。

工作台负责判断前台、编辑、操作和弹窗状态。节点跟踪双向业务请求、分块传输、托管进程、PTY 和隧道，忽略空闲连接和状态探测。安装确认时在同一把锁下复查并暂停接收新业务，校验或启动失败后释放，成功后保持到节点退出。范围限于当前运行节点。确认后仅建立一次可取消的安装请求，等待期间不阻止现有业务。任务状态未知时不会启动安装。

新版优先，其次是老用户开启自动检查的邀请，再次是 Star。每次桌面会话至多领取一项一次性邀请。以首次记录桌面使用为起点，超过 72 小时且完成至少 5 次成功的跨节点业务后才有资格领取 Star 提示。只持久化截止到 5 的计数，不追溯旧日志，不记录业务内容，不上传使用统计。领取或点击常驻入口会永久停止主动邀请，外部打开失败仍可手动重试。固定目标为 [Octact 仓库](https://github.com/Rowe1104/Octact)，不发起 OAuth，也不检查标星状态。

### Desktop preferences and update handoff

Login startup is opt-in for the default installed desktop. A tray icon must be available before the workbench can stay hidden. A manual second launch restores it. On Linux, removing the package invalidates the per-installation XDG target without touching home directories.

Fresh desktop instances check stable releases automatically after a 60–120 second delay, then once per day. Existing instances keep manual checks until explicitly enabled. Automatic checks never download or install packages. A reminder can be deferred for 24 hours per version. On Windows, confirmation starts one cancelable wait. Installation proceeds only when the node is idle and no new inbound session needs approval. Linux installation remains manual.

The optional Star invitation uses only local usage counters. It appears at most once after more than three days and five successful cross-node operations. Opening the repository uses the system browser. Octact never checks whether you starred it.

## 从 v0.2.0 迁移

协议升级为 v2，两端均需备份、换新目录并重新配对。以下 Windows 改名步骤仅针对旧便携版。

本文命令中的 `octact` 在 Windows 上用 `.\octact-cli.exe`。旧包的命令行 `octact.exe` 与新桌面入口 `Octact.exe` 在 Windows 上同名。跨这次改名请退出旧实例，用安装程序安装到空的新目录，禁止覆盖旧目录或混用两包。旧便携包更新器无法识别新清单，不能用原地升级或手动改名跨越此变更。旧事务仍使用旧程序恢复。

新桌面入口仅启动工作台。已配置的脚本、快捷方式和 MCP 客户端不会自动切换。备份并核对原配置，把 CLI 和 stdio 命令指向新目录的 `octact-cli.exe` 绝对路径，保留 `mcp` 参数和原实例选项。也可在核对 `.\octact-cli.exe setup --list` 后按需重新安装指定客户端。重载并验证后再停用旧目录，回退时恢复旧路径。

## 安装包升级与回退

从 v0.3.0 跨到含静态归档的版本时，请按 [v0.4.0 迁移说明](https://github.com/Rowe1104/Octact/releases/tag/v0.4.0) 手动升级。Linux 在线下载选择 deb，静态版请按[安装指南](../install.md)停用、校验并替换原路径的程序，回退时恢复备份。

桌面版内的命令行和独立 CLI 均支持 `octact update check` 和 `octact update download <已存在的目录>`。命令行下载会核对发布清单和文件摘要，拒绝覆盖同名文件，不会执行安装程序。桌面版内的命令行选择桌面安装包。旧便携版的 apply、rollback、recover、dialog 命令不能管理已安装版本。

1. 备份实例配置、身份、主机记录和审计。退出相关窗口、节点与 MCP 进程。
2. Windows 运行同架构、同版本系列的 Setup.exe，沿用原安装目录。Linux 使用 apt 安装已校验的同名软件包。桌面和 CLI 独立版各自维护，不要把它们安装到同一个目录。
3. 启动后验证 version、主机、客户端路径与日志。用户目录独立保留。需要回退时，先核对数据格式兼容性，再通过系统卸载程序移除对应版本并安装已校验的旧版本。不要混用不同版本的文件。
