# Octact 桌面工作台

此目录只交付离线静态前端。构建工具使用 Node 24.18.0 和 pnpm 12.26.0。页面没有 Node 接口、持久存储、通用 RPC、自动剪贴板访问或配置写入能力。仅在没有原生宿主的浏览器中使用内存演示数据。刷新会重置演示。

## 构建与验证

在本目录执行以下命令。Windows 上先将 TEMP、TMP、COREPACK_HOME、PNPM_HOME、PNPM_STORE_DIR、PNPM_CONFIG_STORE_DIR、PNPM_CONFIG_CACHE_DIR、PNPM_CONFIG_STATE_DIR、npm_config_cache、OCTACT_EVIDENCE 设为非系统盘仓库外的独立目录。

```sh
pnpm install --frozen-lockfile --ignore-scripts
pnpm check
pnpm test
pnpm build
pnpm visual
```

已准备对应平台的 pnpm 存储后，安装可加 `--offline`。构建从仓库根读取 LICENSE，使用 public 下的品牌标志副本。验证 dist 的 CSP、脚本入口与本地资源，附带第三方许可、文件清单和 SHA-256。清单记录负载，SHA256SUMS.txt 还覆盖清单。分发时需由签名宿主认证清单并逐文件复核。

`pnpm visual` 使用 CHROME_PATH 指定的已安装浏览器，默认 Windows Chrome。脚本仅在测试期间启用随机回环端口，临时配置位于 TEMP，PNG 位于 OCTACT_EVIDENCE/screenshots。缩放由逻辑视口和 DPR 联合模拟。跨平台 WebView、独立托盘、系统权限及读屏需分别实测。

## 宿主接入约定

[ADR-001](../docs/architecture/adr-001.md) 规定操作与信任边界。以下为本前端选定的具体映射。类型和运行时 Schema 同源，见 [schema.ts](src/bridge/schema.ts) 和 [native.ts](src/bridge/native.ts)。

- 宿主只在受信主框架加载前注入只读 `window.octact = {origin, nonce, api, stop}`。两个窄通道各提供 `postMessage(jsonString)`。固定应用源选用 `https://octact.invalid`（虚拟映射）或 `octact://app`（独占资源 scheme）。必须与 location.origin 和回传事件 origin 完全相等。拒绝不透明源、子框架、缺失或不完整的原生绑定。若内核不能可靠报告独占源，需要在宿主阶段解决，禁止放宽为通配符。
- 每次文档加载由宿主生成至少 128 位随机 nonce，编码为 22 至 128 个 Base64URL 字符，不复用。单文档只绑定一次。请求为 `{v:1,nonce,id,op,args}`，id 是本页递增的十进制字符串，不代替 admin request_id。宿主必须核对实际发送框架、来源、nonce、版本、大小、唯一 id、并发和操作参数，重新读取权限与策略。渲染器校验只用于提前拒绝错误。
- 宿主通过主窗口 message 事件回传 JSON 字符串，source 必须是当前窗口。信封为 `{v:1,nonce,id,result}` 或 `{v:1,nonce,id,error}`。标准错误按 [接口表](../docs/architecture/interfaces.md) 匹配数字与机器码，页面不显示原始消息。每帧最多 65536 UTF-8 字节。只接收在途 id 的首个有效响应。普通等待上限 30 秒，管理与导出面板 300 秒。超时请回查，禁止自动重试。
- `listNodes` 返回出站缓存及匿名审计主体。只有本轮放行的别名能申请 `readStatus` 和 `runDoctor`。体检不接受任意地址。`readIdentity` 合并本机身份与安全摘要，每两秒刷新。独立原生托盘必须直接订阅受控状态，失联闭锁。页面的键盘急停仅在页面内有效。
- `listPending`、`listPeers`（仅 inbound）只给出摘要和不透明 id。真实指纹摘要至多 20 字符。申请改权携带设备 id、世代和整组期望作用域，发生冲突后重新读取。完整指纹、配对 URI、秘密、邀请显示和确认都在原生面板处理。`previewPolicy` 仅返回固定策略摘要。
- `readAudit` 使用 UTC 毫秒区间 [from,to)，结果限匿名字段和 100 条。宿主按 UTC、序号降序，从跨轮转快照读取，并将游标绑定主体、条件与快照。过期必须报错。同一操作的 `export:true` 分支只申请打开本机脱敏导出确认面板，禁带 cursor 或路径。宿主核定范围和目的地，渲染器不接收导出文件。
- 所有 `request*` 仅打开受信面板，返回 `{panel:"closed"}` 或 `{panel:"cancelled"}`。面板关闭不代表操作成功，页面回查状态。宿主负责鉴权、差异、后果与现场确认，并生成幂等关联号。恢复后不续旧会话。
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
