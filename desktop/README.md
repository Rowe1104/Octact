# Octact 桌面工作台

Windows 和 Linux 的 amd64、arm64 桌面和 CLI 安装程序以及 Linux 静态 CLI 归档在[同一版本](../docs/development/releasing.md)发布。主机、连接 AI、审计日志与设置共用一个工作台。从侧栏底部切换到设置页。浏览器预览使用内存演示数据，刷新后重置。演示中的客户端和主机操作不会修改本机配置。

## 构建与验证

使用 Node 24.18.0 和 pnpm 12.26.0。在 Windows 上将 TEMP、TMP、COREPACK_HOME、PNPM_HOME、PNPM_STORE_DIR、PNPM_CONFIG_STORE_DIR、PNPM_CONFIG_CACHE_DIR、PNPM_CONFIG_STATE_DIR、npm_config_cache、OCTACT_EVIDENCE 指向非系统盘的仓库外目录。运行以下命令时以本目录为工作目录。

```sh
pnpm install --frozen-lockfile --ignore-scripts
pnpm check
pnpm test
pnpm build
pnpm visual
pnpm native
pnpm test:workbench
```

- `build` 构建浏览器预览并核对 CSP、本地资源、许可和散列清单。`visual` 在随机回环端口加载构建结果，将截图保存到 `OCTACT_EVIDENCE/screenshots`。可用 `CHROME_PATH` 指定浏览器路径。
- `native` 重新构建并生成单文件 `dist/workbench.html`，排除演示数据。宿主在加载前校验文档及原生资源的 SHA-256。
- `test:workbench` 在 Chromium 中模拟 Windows WebView2、Linux WebKitGTK 两种宿主，检查消息、安装失败、旧版响应和窗口动作。补充检查五个客户端图标的原始字节、四档缩放、部分成功、重复点击和拒绝剪贴板。实际窗口拖动、系统剪贴板、显示缩放及跨机操作需要分别在目标系统验证。

## 原生桥接

工作台在启动及有效语言变化时调用绑定到当前文档的 `setLocale`，通过窗口通道同步 `locale:zh-CN` 或 `locale:en-US`。接入页另用当前语言读取 `integration_status`（可选 `locale` 参数）。切换时立即停用旧提示词的复制，忽略过期响应，不重复安装。详见[本机接口](../docs/architecture/protocol-and-mcp.md)。

Windows 通过 WebView2 显示无边框窗口。Linux 使用 Python、GTK4、WebKitGTK 6，桌面依赖仅由辅助程序加载。主进程启动内嵌引擎，有托盘时默认关窗隐藏，直接退出模式或无托盘时关窗退出。实际退出时引擎关闭预算为三秒。

[原生客户端](src/bridge/native.ts) 仅接受本次文档的随机 nonce 与运行时回环地址。页面无直接网络权限。宿主验证请求编号、地址、Bearer 和操作名后，通过本地 HTTP 客户端调用 `/v2/*`。窗口控制只处理当前窗口。更新由工作台持有的管理器异步执行，使用带 nonce 的 `window:update` 推送和递增的 revision 同步快照。仅用户主动点击后才启动安装流程，桥不接受页面提供的安装路径或外部链接。

[响应结构](src/bridge/schema.ts) 兼容仅提供 `mcp_tools` 的引擎。接入页读取 `integration_status`，安装和移除分别调用 `setup_apply`、`setup_remove`，按客户端 ID 核对结果并重新读取状态。试调只允许宿主向 `/v2/mcp` 发送固定的 `hosts_list` 探测。联调时用独立的 `OCTACT_HOME` 和 `OCTACT_SETUP_HOME` 隔离实例与客户端配置。审计查询和导出使用相同的时间界限，最多 2,000 条。原生导出在私有实例目录新建文件并显示路径，预览则下载演示数据。

[客户端图标来源及归属](client-icons.md)随构建写入第三方通知。客户端图标原样内联到单文件工作台，生产宿主不请求外部资源。
