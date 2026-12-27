# Octact 桌面工作台

[桌面开发包使用说明](../docs/desktop.md) · 本目录提供离线 UI，三端宿主位于 platform。构建工具使用 Node 24.18.0 和 pnpm 12.26.0。页面没有 Node 接口、持久存储、通用 RPC、自动剪贴板访问或配置写入能力。仅在没有原生宿主的浏览器中使用内存演示数据。刷新会重置演示。

## 构建与验证

在本目录执行以下命令。Windows 上先将 TEMP、TMP、COREPACK_HOME、PNPM_HOME、PNPM_STORE_DIR、PNPM_CONFIG_STORE_DIR、PNPM_CONFIG_CACHE_DIR、PNPM_CONFIG_STATE_DIR、npm_config_cache、OCTACT_EVIDENCE 设为非系统盘仓库外的独立目录。

```sh
pnpm install --frozen-lockfile --ignore-scripts
pnpm check
pnpm test
pnpm build
pnpm visual
pnpm native
pnpm test:workbench
```

已准备对应平台的 pnpm 存储后，安装可加 `--offline`。构建从仓库根读取 LICENSE，使用 public 下的品牌标志副本。验证 dist 的 CSP、脚本入口与本地资源，附带第三方许可、文件清单和 SHA-256。清单记录负载，SHA256SUMS.txt 还覆盖清单。分发时需由签名宿主认证清单并逐文件复核。

`pnpm visual` 使用 CHROME_PATH 指定的已安装浏览器，默认 Windows Chrome。脚本仅在测试期间启用随机回环端口，临时配置位于 TEMP，PNG 位于 OCTACT_EVIDENCE/screenshots。缩放由逻辑视口和 DPR 联合模拟。跨平台 WebView、独立托盘、系统权限及读屏需分别实测。

原生资源构建后用 pnpm test:workbench 验证 AppKit 拖动保留区、双主题会话布局、分享与取消、失败和迟到状态。测试只在隔离页面注入桥和剪贴板替身，不连接公共节点，不访问系统剪贴板。普通预览和仓库原型是演示，不能作为原生授权的验收依据。

## 原生开发包

先在本目录执行 `pnpm native`，再回到仓库根。普通 `pnpm build` 只生成浏览器预览。打包只在桌面版启用[内嵌 EasyTier](../docs/easytier.md)。原生模式移除演示入口，单文档使用 CSP nonce，启动时核验整页 SHA-256。打包使用 Go 1.27.5、Python 3.11+ 和 Pillow 11.0.0 处理仓库品牌图标。输出目录不得有同名包，提交必须对应当前构建源码。

```sh
python -B packaging/desktop.py windows amd64 dist --sha <full-commit> --sdk <webview2.nupkg>
python -B packaging/desktop.py linux arm64 dist --sha <full-commit>
python -B packaging/desktop.py darwin arm64 dist --sha <full-commit>
```

每端均可选 amd64 或 arm64。Windows 使用 [Microsoft.Web.WebView2 1.0.3537.50](https://www.nuget.org/packages/Microsoft.Web.WebView2/1.0.3537.50) 的架构匹配加载器，nupkg SHA-256 为 `5ea526bbd728adda0da4d31219267e96460494a427e4894c4e09d9f320f4b9aa`。包含 SDK 许可，Evergreen 由系统维护。禁止覆盖浏览器启动参数或启用调试。Windows 图形入口校验并无控制台启动同目录 octact.exe，保留命名管道的映像身份检查。Linux 使用系统 PyGObject 和 Gtk 4、WebKit 6 的 GI 元数据，X11 提示条动态加载 libX11，Go 仍可静态构建。macOS 仅在安装 Xcode 的 Mac 上编译 Swift，ad hoc 签名用于开发验证，不代替发布签名和公证。

`packaging/test_desktop.py` 在原生 CI 中解包检查 Windows 启动和 stop、Unix 原生内核发出的真实初始消息、Linux 静态 ELF 和无显示错误。还会通过 LaunchServices 启动实际 .app，或在 Xvfb 下通过 GIO 启动 .desktop，核对服务所有者、策略、审计、受限模式及急停后窗口回读。CI 按平台、架构和提交记录 smoke.log、开发包及可取得的 window-ready.png、window-paused.png。请核对任务结论和摘要。仅通过[托管 Windows ARM64 安全拒绝验证](../docs/development/build.md#windows-桌面包的两种-ci-结果)时只保留日志与包散列，完整桌面仍待实机验收。Windows 从 OctactDesktop.exe 进入，按启动器子进程、映像、主窗口类和 WebView2 文档标题核对。Linux 使用 Gio.DesktopAppInfo.new_from_filename 保留 %k 展开，在独立 Xvfb 中用 Tab、空格确认仅出站，Alt+Shift+S 急停，Alt+F4 退出。只截取匹配进程和标题的主窗口，等待标题和画面一致，禁止全屏回退。macOS 14+ 仅在已有屏幕采集权限时由 ScreenCaptureKit 截取对应进程的单个窗口。CAPTURE_UNAVAILABLE 表示缺少图像证据，不能按实拍通过。Xvfb 仅验证受限路径，实机登录、授权、合成器、读屏、锁屏和不同 DPI 另行验收。正式桌面候选必须完成五目标原生验收，详见[双发布流程](../docs/development/releasing.md)。

## 无边框窗口

Windows 保留系统窗口样式与系统命令，重算非客户区，WebView2 Settings9 映射 CSS 拖动区，需支持该接口的运行时。macOS 使用 AppKit 全尺寸内容区与透明标题栏，原生红黄绿按钮和限定拖动区。Linux GTK4 用 Gdk.Toplevel 当前输入事件请求窗口管理器移动和缩放。三端均保留系统窗口标题给任务切换器及辅助技术。

Windows 和 Linux 主文档的 W 消息使用独立递增序号，逐条验证来源、主框架、随机 nonce、v1 及封闭动作。窗口控制仅作用于当前主窗口，允许最小化、最大化、还原、请求关闭及匹配亮暗底色，不进入业务 IPC。系统状态回传决定最大化图标。急停仍走独立 stop。

## 宿主接入约定

[ADR-001](../docs/architecture/adr-001.md) 规定操作与信任边界。以下为本前端选定的具体映射。类型和运行时 Schema 同源，见 [schema.ts](src/bridge/schema.ts) 和 [native.ts](src/bridge/native.ts)。

- 宿主只在受信主框架加载前注入只读 `window.octact = {origin, nonce, api, stop}`。两个窄通道各提供 `postMessage(jsonString)`。固定应用源选用 `https://octact.invalid`（虚拟映射）或 `octact://app`（独占资源 scheme）。必须与 location.origin 和回传事件 origin 完全相等。拒绝不透明源、子框架、缺失或不完整的原生绑定。若内核不能可靠报告独占源，需要在宿主阶段解决，禁止放宽为通配符。
- 每次文档加载由宿主生成至少 128 位随机 nonce，编码为 22 至 128 个 Base64URL 字符，不复用。单文档只绑定一次。请求为 `{v:1,nonce,id,op,args}`，id 是本页递增的十进制字符串，不代替 admin request_id。宿主必须核对实际发送框架、来源、nonce、版本、大小、唯一 id、并发和操作参数，重新读取权限与策略。渲染器校验只用于提前拒绝错误。
- 宿主通过主窗口 message 事件回传 JSON 字符串，source 必须是当前窗口。信封为 `{v:1,nonce,id,result}` 或 `{v:1,nonce,id,error}`。标准错误按 [接口表](../docs/architecture/interfaces.md) 匹配数字与机器码，页面不显示原始消息。每帧最多 65536 UTF-8 字节。只接收在途 id 的首个有效响应。普通等待上限 30 秒，管理与导出面板 300 秒。超时请回查，禁止自动重试。
- `listNodes` 返回出站缓存及匿名审计主体。只有本轮放行的别名能申请 `readStatus` 和 `runDoctor`。体检不接受任意地址。`readIdentity` 合并本机身份与安全摘要，每两秒刷新。独立原生托盘必须直接订阅受控状态，失联闭锁。页面的键盘急停仅在页面内有效。
- `listPending`、`listPeers`（仅 inbound）只给出摘要和不透明 id。真实指纹摘要至多 20 字符。申请改权携带设备 id、世代和整组期望作用域，发生冲突后重新读取。完整指纹、配对 URI、秘密、邀请显示和确认都在原生面板处理。`previewPolicy` 仅返回固定策略摘要。
- `readAudit` 使用 UTC 毫秒区间 [from,to)，结果限匿名字段和 100 条。宿主按 UTC、序号降序，从跨轮转快照读取，并将游标绑定主体、条件与快照。过期必须报错。同一操作的 `export:true` 分支只申请打开本机脱敏导出确认面板，禁带 cursor 或路径。宿主核定范围和目的地，渲染器不接收导出文件。
- `requestFingerprint` 只在原生窗口显示本机指纹，`requestRoute` 由本机再次确认出站策略。
- 除直接取消临时组网的 `requestCancelConnect` 外，所有 `request*` 仅打开受信面板，requestPair 成功可额外返回已核对的目标别名供选中。面板返回 `{panel:"closed"}` 或 `{panel:"cancelled"}`。面板关闭不代表操作成功，页面回查状态。宿主负责鉴权、差异、后果与现场确认，并生成幂等关联号。恢复后不续旧会话。
- 工作台的 requestPair 传 temporary=true，只接受 v2 本轮只读邀请。“我的主机”的普通入口保留手动配对。readIdentity.session 由服务在管理锁内提取，签发中只给出签名时限 expires_at，批准后仅返回别名、方式、认证连接状态。跨网分享方在锁外查询路径并复核代际。没有当前业务路由时不推定直连。出站另用 readStatus 确认。模式选择不调用宿主，原生确认后才加载 EasyTier。
- `requestInvite` 的可选 mode 仅允许 lan 或 cross。readIdentity 的 network 仅表示组网与审批进度，在线状态依赖真实 readStatus。原生输入仅接受一次性邀请，原生复制按钮由用户触发，禁止页面决定共享节点、密钥或端点。
- `pause` 独占 stop 通道，立即阻止新业务，回执必须为 `{paused:true}`。八个等待位占满时优先取消一个读取等待。宿主必须独立处理急停并中止旧操作。回执丢失显示未确认，保留原生急停入口。pagehide 取消等待、计时器与订阅，宿主同步撤销文档绑定和未决面板。
- 原生宿主必须自行禁止导航、子框架、远程资源、下载、新窗口、调试端口与通用宿主对象。任何授权和急停结果都不得以演示验证替代。

## 依赖基线

| 包                             | 版本            | 许可       | 用途                                      |
| ------------------------------ | --------------- | ---------- | ----------------------------------------- |
| react、react-dom               | 19.3.1          | MIT        | 组件和 DOM 渲染                           |
| scheduler                      | 0.28.0          | MIT        | React DOM 传递依赖                        |
| valibot                        | 1.6.0           | MIT        | 封闭信封、字段与结果运行时校验            |
| @types/react、@types/react-dom | 19.3.4、19.3.0  | MIT        | React 类型                                |
| typescript                     | 6.0.3           | Apache-2.0 | strict 类型检查，匹配 lint 解析器支持范围 |
| vite                           | 8.4.6           | MIT        | 离线生产打包                              |
| eslint、typescript-eslint      | 10.17.0、8.77.0 | MIT        | JS 和 TS 静态检查                         |
| stylelint、prettier            | 18.3.0、3.10.3  | MIT        | CSS 校验与格式化                          |
| playwright-core                | 1.66.1          | Apache-2.0 | 驱动已安装 Chrome，不下载浏览器           |
| pnpm                           | 12.26.0         | MIT        | 包管理、冻结锁文件                        |

使用 npm registry 发行包，传递依赖与 integrity 见 pnpm-lock.yaml。此基线锁文件 SHA-256 为 `95253d10c6811de5a4d07632b2016f86043e75e2839b88b21885401e33dda0d5`。更新依赖时同步维护版本、许可、摘要，复查维护状态、安全公告和 pnpm audit，重跑冻结安装、检查及浏览器矩阵。仅 React、React DOM、scheduler 与 Valibot 进入页面运行包。
