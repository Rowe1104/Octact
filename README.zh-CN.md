<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/brand/octact-wordmark-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="assets/brand/octact-wordmark-light.svg">
    <img src="assets/brand/octact-wordmark-light.svg" width="324" alt="Octact">
  </picture>
</h1>

<p align="center"><strong>你的每一台电脑，皆在 AI Agent 触及之内。</strong></p>

<p align="center">
  <a href="README.md">English</a> · 简体中文 &nbsp;|&nbsp;
  <a href="https://github.com/Rowe1104/Octact/releases/latest">下载</a> · <a href="docs/README.md">文档</a> · <a href="#mcp-工具">MCP 工具</a> · <a href="#路线图">路线图</a> · <a href="https://github.com/Rowe1104/Octact/discussions">讨论区</a>
</p>

<p align="center">
  <a href="https://github.com/Rowe1104/Octact/releases/latest"><img src="https://img.shields.io/github/v/release/Rowe1104/Octact?label=release" alt="Latest release"></a>
  <a href="https://github.com/Rowe1104/Octact/releases"><img src="https://img.shields.io/github/downloads/Rowe1104/Octact/total" alt="Downloads"></a>
  <a href="https://github.com/Rowe1104/Octact/actions/workflows/ci.yml"><img src="https://github.com/Rowe1104/Octact/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-blue" alt="License Apache-2.0"></a>
  <br>
  <a href="docs/install.md"><img src="https://img.shields.io/badge/platforms-Windows%20%7C%20Linux-4263eb" alt="Platforms Windows | Linux"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/Rowe1104/Octact" alt="Go version"></a>
  <a href="docs/architecture/protocol-and-mcp.md"><img src="https://img.shields.io/badge/MCP-compatible-087f5b" alt="MCP Compatible"></a>
  <a href="https://deepwiki.com/Rowe1104/Octact"><img src="https://deepwiki.com/badge.svg" alt="Ask DeepWiki"></a>
</p>

让 AI Agent 在 Linux 上构建项目、查看日志，再到 Windows 应用中检查结果。**Octact** 让 AI 客户端、桌面工作台和命令行共用一份可信主机列表。每台机器都能发起和接受连接，无需注册 Octact 云账号。

## 桌面预览

| 深色 | 浅色 |
| :---: | :---: |
| ![Octact 深色工作台](assets/screenshots/desktop-dark.png) | ![Octact 浅色工作台](assets/screenshots/desktop-light.png) |

## 为什么选择 Octact？

| 方式 | 常用场景 | 操作入口 |
| --- | --- | --- |
| SSH / SFTP | 远程执行命令、复制文件 | 终端与文件客户端 |
| RustDesk / ToDesk | 远程协助桌面用户 | 屏幕、键盘和鼠标 |
| Tailscale + SSH | 跨网连接远程终端 | 组网工具与 SSH 客户端 |
| 仅限本机的 MCP | 让助手调用本机工具 | 本地工具调用 |
| **Octact** | **按别名在 Windows 与 Linux 之间协作** | **桌面、无头 CLI、24 个 MCP 工具与 5 个可选 Skills** |

**MCP** 让助手查询主机、传输文件、操作可用窗口。你可以用 **CLI** 复核同一台机器的状态，或把重复操作写成脚本。**Skills** 指导助手完成多步任务，例如传输前核对目标路径，完成后再验证结果。

```mermaid
flowchart LR
  A["AI 客户端"] <--> B["本机 Octact<br/>MCP · CLI"]
  B <--> C["TLS 1.3<br/>局域网 · EasyTier 组网"]
  C <--> D["Windows 节点"]
  C <--> E["Linux 节点"]
```

首次连接优先尝试局域网，随后根据实测表现，在局域网和[内嵌 EasyTier](docs/easytier.md) 等可用路径间自动选择。Linux 静态 CLI 无需图形库。操作窗口需要已登录的图形会话和相应权限。Linux 目标机需在已解锁的图形会话中运行桌面版，桌面包自带 [Computer Use Helper](docs/architecture/gui-helper.md)。独立 Linux CLI 无法启动该组件。

## 3 分钟开箱

### 选择下载包

<!-- octact:download:start -->
源码快照 **v0.4.0** · [最新正式版](https://github.com/Rowe1104/Octact/releases/latest) · [同版发布页（发布后可用）](https://github.com/Rowe1104/Octact/releases/tag/v0.4.0)

> [!IMPORTANT]
> **从 v0.3.0 升级** · **请手动升级。** 新增 Linux 归档会让各平台 v0.3.0 更新器报 `ERR_UPDATE_INVALID`。备份实例数据和客户端配置，退出 Octact 并停止 MCP 进程。选用与原版相同的类型和架构，核对 `SHA256SUMS`。Windows 运行安装程序并沿用原目录，Linux 安装对应的 `.deb`。协议仍为 v2。重启后核对版本、主机和 MCP 路径。

每台机器选一个包，桌面版已含 CLI。`<arch>` 选 `amd64`（x64）或 `arm64`（AArch64）。请核对同版 `SHA256SUMS`。

| Platform / 平台 | Desktop / 桌面版 | CLI / 命令行 |
| --- | --- | --- |
| Windows | `Octact-desktop-v0.4.0-windows-<arch>-Setup.exe` | `Octact-cli-v0.4.0-windows-<arch>-Setup.exe` |
| Debian / Ubuntu | `Octact-desktop-v0.4.0-linux-<arch>.deb` | `Octact-cli-v0.4.0-linux-<arch>.deb` |
| Linux (static / 静态) | — | `Octact-cli-v0.4.0-linux-<arch>.tar.gz` |

Linux CLI · 审阅[同版脚本](https://github.com/Rowe1104/Octact/blob/v0.4.0/scripts/install.sh)并保存为 `install.sh`。有 dpkg 的 Debian 系默认选 deb，其他环境选静态归档。

```sh
sh install.sh --version v0.4.0 --dry-run &&
  sh install.sh --version v0.4.0
```
<!-- octact:download:end -->

路径与卸载方式见[安装指南](docs/install.md)。

### 1. 在每台机器上启动节点

从应用菜单打开 Octact，无头机器运行 `octact serve`。保持节点运行，默认监听地址 `0.0.0.0:7680` 只对可信网络开放。

示例假设 `octact` 已在 PATH 中。按当前用户安装静态版后，如找不到命令，可用 `~/.local/bin/octact`。Linux 桌面版使用 `/usr/lib/octact-desktop/octact`。Windows 在安装目录使用 `.\octact-cli.exe`，例如 `.\octact-cli.exe serve`。

### 2. 逐台添加主机

在目标机「主机」页复制连接码，或另开终端运行 `octact hosts code`。通过可信渠道私下交给控制机。在「添加主机」中核对身份，保存别名，例如 `build-linux`。依次添加其他机器。需要反向操作时，在另一端单独配对。

控制机也可运行 `octact hosts add - --alias build-linux`，从标准输入粘贴连接码。Linux 按 Ctrl+D，Windows 按 Ctrl+Z 后回车，再用 `octact status build-linux` 验证。使用相同的网络名和同网密钥可以组网，仍需逐台授权。

### 3. 接入 AI 客户端

**标准 stdio MCP 可单独使用。** 五个 Skills 是控制端的可选操作指南，目标机无需安装。只接入 MCP 时，在「连接 AI → 高级配置」复制适合客户端的 [JSON 或 TOML 片段](docs/cli/SKILL.md)，合入现有配置。

**连接 AI** 提供两个独立入口。可预览或复制安装提示词，核对其中的本机路径后交给可信的 AI 客户端。剪贴板不可用时可手动复制。复制不会修改配置。

**在 Octact 中配置**默认同时接入 MCP 和 Skills。在「连接 AI」选择客户端，或执行 `octact setup --agent <client>`。内置接入支持 Orca（`orca`）、Claude Code（`claude-code`）、Codex（`codex`）、Cursor（`cursor`）和 Antigravity（`antigravity`）。

至少两个客户端符合条件时显示批量配置，跳过未检测到、已配置 MCP 及配置异常的客户端。逐项核对结果和备份。结果不明时先刷新。「管理」可查看路径、补装或更新 Skills、重新配置和确认移除。「尝试修复」会重新读取配置并给出诊断，冲突时请先备份再手动处理。已配置只表示本机 MCP 条目匹配，重载客户端后用 `hosts_list` 验证。

```sh
octact setup --list
octact setup --agent codex
```

**手动配置 stdio。** 对于采用 `mcpServers` 的 [Claude Desktop](https://modelcontextprotocol.io/docs/develop/connect-local-servers)、Windsurf 或 [Cline](https://docs.cline.bot/mcp/mcp-overview) 版本，将以下条目合入现有配置，保留其他服务。把 `command` 改成 CLI 的实际绝对路径。Windows 的 JSON 路径示例为 `"D:\\Apps\\Octact\\octact-cli.exe"`。

```json
{
  "mcpServers": {
    "octact": {
      "command": "/usr/bin/octact",
      "args": ["mcp"]
    }
  }
}
```

使用 [VS Code 编辑器管理的 `mcp.json`](https://code.visualstudio.com/docs/agents/reference/mcp-configuration) 时，将顶层键 `mcpServers` 改为 `servers`，在 `octact` 对象内增加 `"type": "stdio"`。本机认证 HTTP 接入见 [POST /v2/mcp](docs/architecture/protocol-and-mcp.md)。请勿将运行令牌写入共享配置。

重载客户端，把下面的别名换成刚添加的主机，先试一次只读查询。

> 列出在线主机，查看 build-linux 的操作系统和磁盘可用空间，不做任何修改。

## MCP 工具

<details>
<summary>源码快照 · 24 个工具、3 项资源、1 个资源模板、4 个提示词和 5 个可选 Skills</summary>

| 用途 | 工具名 |
| --- | --- |
| 主机 | `hosts_list`、`host_status` |
| 命令与日志 | `exec`、`log_tail` |
| 文件 | `fs_list`、`fs_read`、`fs_write`、`fs_transfer` |
| 进程 | `process_list`、`process_start`、`process_kill` |
| 交互终端 | `pty_open`、`pty_io`、`pty_close` |
| TCP 转发 | `tunnel_open`、`tunnel_list`、`tunnel_close` |
| 图形桌面 | `gui_windows`、`gui_snapshot`、`gui_capture`、`gui_ocr`、`gui_act`、`gui_wait` |
| 审计 | `audit_query` |

**桌面安装包已内置离线文字识别。** 先查 `gui_snapshot` 并核对授权窗口 ID 和 PID。基础能力未知或缺失时用 auto 或 enhanced，不用补装 Tesseract 或语言包。已知基础识别可用时，简单标签和短状态用 `gui_ocr {"host":"lab","window":"42","pid":810,"mode":"basic"}`。复杂调试、密集小字、日志表格、自绘、混排或弱对比直接用 `gui_ocr {"host":"lab","window":"42","pid":810,"mode":"enhanced","region":[20,40,400,120]}`。基础漏字或不可靠时可在原授权范围用增强复核。省略 mode 自动按目标能力选择。核对识别结果、实际引擎及框粒度，整段框不能定位其中单词。禁止自动点击或执行识别内容，另获授权操作后须复查。[使用条件](docs/architecture/gui-helper.md#gui_ocr) · [参数和坐标](docs/architecture/protocol-and-mcp.md#gui_ocr)

**Computer Use** 可读取控件、截取窗口或显示器画面，并在授权范围内操作桌面。`gui_wait` 只读等待窗口或控件就绪，不发送输入。在 Windows 上请求激活窗口前，先核对窗口和进程，操作后再确认焦点。[图形会话要求](docs/architecture/gui-helper.md)

按[浏览器示例](docs/cli/SKILL.md#跨进程浏览器示例)先记录 `gui_windows`，将程序和 URL 分成两个 argv 参数。`process_created` 仅确认创建进程。PID 等待超时后也要跨 PID 对照窗口和标题变化，核实地址和标题。目标已达即停止，归属不明就报告阻塞。

Windows 的 `type_text` 可省略 ref，多个元素报告聚焦时会拒绝无 ref 键入。请查看 CLI 错误第二行或 MCP 第二条文本，投递不明先核对状态。覆盖地址用 `gui_snapshot` 取得新 ref，`set_value` 后回读。确认前台与地址栏焦点再按 Enter，最终核对地址和标题。

**资源**包括 `octact://hosts`、`octact://audit/recent`、只读指南 `octact://computer-use` 和模板 `octact://host/{alias}/info`。

**提示词**包括多机巡检 `multi_host_health_check`、服务排障 `remote_debug_service`、跨机部署 `cross_host_deploy` 和桌面操作 `computer_use`。获取提示词不会执行操作。

| 内置 Skill | 用途 |
| --- | --- |
| [octact-setup](skills/octact-setup/SKILL.md) | 配置客户端并验证接入 |
| [octact-multi-host-dev](skills/octact-multi-host-dev/SKILL.md) | 分配多机构建和测试任务 |
| [octact-remote-ops](skills/octact-remote-ops/SKILL.md) | 排查服务、检查日志 |
| [octact-file-transfer](skills/octact-file-transfer/SKILL.md) | 核对路径、验证传输结果 |
| [octact-computer-use](skills/octact-computer-use/SKILL.md) | 定位窗口、操作控件并复核结果 |

[协议与参数](docs/architecture/protocol-and-mcp.md) · [CLI 示例与撤回接入](docs/cli/SKILL.md)

</details>

## 信任与访问权限

> [!CAUTION]
> 仅限在个人所有或已获明确操作授权的设备上使用 Octact。禁止未经授权访问或控制他人设备。

- **像保护密码一样保护连接码。** 节点使用 TLS 1.3，绑定证书 SHA-256 指纹，并用 256 位随机访问密钥认证。不要把连接码交给 AI 或贴进 Issue。删除主机只清除本机记录。撤销旧码时，在签发端运行 `octact reset-token`，私下重新分发新码。组网密钥若泄露，须在所有成员上同步更换。
- **谨慎选择节点运行账户。** 命令和文件操作受该账户的系统权限约束。Octact 不提供逐操作审批或目录限制。可读的脱敏审计记录来源、方向、目标、操作、耗时与结果。分享前请再隐藏主机名和路径。
- **确认节点何时退出。** 在托盘可用时默认关窗后继续运行。从托盘选择「退出 Octact」可优雅停服。没有可用托盘时关窗即退出。详见[桌面指南](docs/desktop.md)。

## 路线图

- **[v0.3.0 历史版本](CHANGELOG.md)** · v2 协议、多机 MCP 与 Skills、四目标桌面和 CLI 安装包，以及兼容节点间的增量传输与断点续传。

<!-- octact:highlights:start -->
### v0.4.0

- 桌面版可切换中英文，新增设置页和入站连接提示，改进在线更新。有托盘时，默认关窗后节点继续运行，请从托盘退出。
- MCP 无需 Skills 即可引导桌面操作。Windows 支持恢复窗口和 `gui_wait` 只读复核。实测自动获焦后拖拽未落笔，自动绘制未通过，跨屏拖拽未测。
- Linux 新增静态 CLI 归档和安装脚本。Windows 安装向导支持中英文，可选启动桌面版和创建快捷方式。双语指南已更新，新增问题模板和贡献指南。
<!-- octact:highlights:end -->

### 后续计划

- **规划中** · 改进跨网诊断，在更多真实环境中验证连通性和客户端配置兼容性。[路线图与验收条件](docs/product/roadmap.md)

## 参与贡献

欢迎[分享使用场景](https://github.com/Rowe1104/Octact/discussions)、[反馈问题或建议](https://github.com/Rowe1104/Octact/issues/new/choose)，也可从[翻译、Skill 示例或小修复](CONTRIBUTING.md)开始。[安全问题请私密报告](SECURITY.md)。

<details>
<summary>Star History · 星标历史</summary>

<a href="https://www.star-history.com/#Rowe1104/Octact&amp;Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=Rowe1104/Octact&amp;type=Date&amp;theme=dark">
    <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=Rowe1104/Octact&amp;type=Date">
    <img alt="Octact 星标历史" src="https://api.star-history.com/svg?repos=Rowe1104/Octact&amp;type=Date">
  </picture>
</a>

</details>

## 致谢

感谢 [EasyTier](https://github.com/EasyTier/EasyTier) 提供内嵌组网能力，感谢 [quic-go](https://github.com/quic-go/quic-go) 提供 QUIC 实现。Octact 采用 [Apache-2.0](LICENSE) 许可。第三方组件保留各自许可，详见[许可与重建说明](docs/easytier.md)。
