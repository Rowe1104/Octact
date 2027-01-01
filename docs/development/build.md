# 本地构建与测试

从仓库根目录执行。固定 Go 1.27.5、Node.js 24.18.0、pnpm 12.26.0，建议 Python 3.12。Windows 构建前将 TEMP、TMP、GOTMPDIR、GOCACHE、GOMODCACHE、Corepack 与 pnpm 缓存指向非系统盘，创建目录并检查可写性。离线环境先准备与锁文件匹配的依赖。

## Go 和脚本

```sh
go mod download
go mod verify
go vet ./...
go test -count=1 ./...
python -B packaging/release/sync_docs.py --check
python -B packaging/validate.py
python -B -m unittest discover -s packaging -v
python -B -m unittest discover -s packaging/release -v
python -B -m unittest discover -s .github/ci -v
git diff --check
```

发布测试通过临时 Git 历史和模拟 API 验证候选、权限、草稿续传、重复触发与公开下载。安装 actionlint 后，在仓库根目录执行 `actionlint` 检查工作流。正式标签会[自动公开发布](releasing.md)，禁止用真实标签测试。

`go test ./checks` 检查 Windows、Linux 的 amd64 与 arm64 依赖图，实际构建两种 Linux ELF 并检查程序头和导入库。不依赖桌面或专用编译标签。只需 CLI 时可直接交叉构建。

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -mod=readonly -trimpath -o out/octact ./platform/linux
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -mod=readonly -trimpath -o out/octact-cli.exe ./platform/windows
```

PowerShell 通过 `$env:CGO_ENABLED='0'` 等设置环境。测试本机入口前恢复本机 GOOS 与 GOARCH。Windows 使用 `.\octact-cli.exe version`，Linux 使用 `octact version`，应列出协议 2.0 和当前动作。

## Windows 与 Linux 的原生 TCP 实验构建

默认构建保留 EasyTier WASM、旧版直连升级和现有发布参数。仅在隔离测试中显式加 `-tags=octact_native`。用独立的临时实例目录和合成主机记录，两端分别绑定回环地址即可单机验证。构建示例和回归命令如下。

```sh
go test -count=1 ./checks
go test -count=1 -tags=octact_native ./core/...
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -mod=readonly -tags=octact_native -trimpath -o out/octact-native ./platform/linux
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -mod=readonly -tags=octact_native -trimpath -o out/octact-native.exe ./platform/windows
```

- 实验入口的依赖图排除 EasyTier 和 wazero。共享模块清单与默认构建仍保留依赖。分层检查同时验证两种构建的四个目标及 Linux 静态 ELF。
- 服务和独立 stdio 都仅拨主机记录中的明确 TCP 数字地址，禁用代理、域名解析、公共发现、网卡绑定、网络变更预拨和旧 QUIC 升级。允许显式私网地址，排除文档、基准、链路本地、组播等特殊地址。仅当配置的监听地址为回环时才允许拨回环。手动添加须有指纹。旧码可导入，只有虚拟路径可达的主机在此构建中不可达。生成的 v2 码省略组网三项，仍含节点访问密钥。
- 启动不改写已有的组网偏好。`settings` 分开报告 `easytier_configured` 与始终为假的 `easytier_enabled`。桌面暂停自动检查更新。用户显式触发的更新、隧道与业务操作仍按原权限执行。网络隔离覆盖启动与节点传输，不能当作整个进程的网络沙箱。
- 本机运行记录通过 `native_only` 标明实验节点。实验客户端拒绝把操作交给缺少该标记的运行实例。回退时正常停服，改用不带标签的程序。未验收的跨机可达性、网络协助、原生 QUIC 首拨和文件恢复仍需单独验证，不能据此切换默认版本。

### 短期邀请的回环验收

[只读邀请](../architecture/protocol-and-mcp.md#原生回环实验的只读邀请)仅用于原生构建的显式回环测试。不要修改真实实例。以下用例创建独立临时目录、证书和两个节点子进程，通过本机 API 和标准输入完成 IPv4、IPv6 回环兑换、只读状态、重复消费拒绝及撤销。其他用例覆盖并发兑换、过期、身份冲突、回执丢失与旧码隔离。

```sh
go test -count=1 -run '^TestInvite' ./core/internal/node
go test -count=1 -tags=octact_native -v -run '^TestInvite' ./core/app ./core/internal/config ./core/internal/node
go test -count=3 -race -tags=octact_native -run '^TestInvite' ./core/app ./core/internal/config ./core/internal/node
```

这些用例使用模拟平台能力和真实 TCP/TLS。`TestInviteNodePersistence` 在文件改名后注入目录同步错误，并在原端口重启节点，核对单写句柄、回执和撤销结果。`TestInviteLostReceipt` 单独统计兑换与回查请求。未覆盖真实断电、局域网、跨机、UDP 首拨、休眠恢复或配置迁移。不要据此切换默认栈。

## Darwin arm64 实验 CLI

仅供 Apple Silicon 源码验证，未列入正式支持或发布矩阵。`go test ./checks` 额外检查此入口的无 CGO 依赖图。共享传输包仍编入 EasyTier 和 WASM 依赖，此入口不会启动它们，也不会执行公共发现、QUIC 升级或跨网回退。

```sh
out=$(mktemp -d)
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -mod=readonly -trimpath -o "$out/octact" ./platform/darwin
export PATH="$out:$PATH"
octact version
```

新实例默认使用 `~/Library/Application Support/octact`，可在所有终端用相同的绝对路径 `OCTACT_HOME` 隔离。实例目录须为当前用户所有、权限 0700，状态文件须为 0600、单硬链接，不接受扩展 ACL 或符号链接。身份残缺或旧目录布局不明时停止，先备份并核实，勿删除密钥重试。

1. 前台执行 `octact serve`。新实例仅绑定 `127.0.0.1:0`，可用两个独立目录进行本机验证。要与已授权的局域网设备互查，使用 `octact serve --listen <本机私网IPv4>:7680`。选择活动广播接口上的地址，只允许同一子网内的私有 IPv4 单播。拒绝域名、通配地址和公网地址。回环与局域网互不拨号。端口 0 表示临时端口，重启后可能需要换码。
2. 在可信终端用 `octact hosts code` 获取含密钥的 v2 码，勿写入日志或命令参数。在另一端用 `octact hosts add - --alias lab` 从受信标准输入读取。Darwin 签发的码省略组网字段，导入旧码仅使用 LAN 地址，验证 TLS 1.3 证书指纹、密钥及返回的节点 ID 后才保存。反向访问须独立配对。可用 `octact status lab`、`octact hosts list` 和 `octact audit` 核对。可用内存按空闲页保守估算。
3. `octact hosts rm lab` 仅删除本地记录。撤销已签发的码须在签发端执行 `octact reset-token`。Ctrl+C、SIGTERM 或 `octact v2 shutdown` 停服。监听覆盖值仅对本次启动生效，旧配置中的组网开关保留。`octact v2 settings` 区分保存值 `easytier_configured` 与运行值 `easytier_enabled`。

远端仅可查状态。本机可运行 [只读 MCP stdio](../architecture/protocol-and-mcp.md#darwin-arm64-只读-stdio) 和 [Orca 配置与 Skills 实验](../cli/SKILL.md#darwin-arm64-实验接入)。需要单文件上传或下载时，先配对，再按[主控单文件传输](../cli/SKILL.md#主控单文件传输)显式授权并重启前台节点。如需对已配对节点调用命令，按[主控命令调用](../cli/SKILL.md#主控命令调用)单独授权，与文件模式互斥。默认 stdio 和安装配置仍只读。其他文件操作、本机命令、PTY、隧道、图形与更新操作在 CLI 返回 `ERR_UNAVAILABLE`。实验入口不安装服务，不修改路由、防火墙或系统权限。

## Linux 桌面构建依赖

桌面打包需要目标架构的 C 编译器及 libx11-dev、libxext-dev、libxtst-dev、libxss-dev。发布任务在 Linux 原生构建机准备这些开发包。交叉构建时可用 CC 指定含目标和 sysroot 参数的编译器命令。构建脚本不下载这些依赖。桌面 x11.so 与独立 OCR Helper 使用动态链接，Go 节点仍以 CGO_ENABLED=0 构建。

packaging/desktop.py 对 gui-helper、portal.py、x11.so 分别计算 SHA-256 并写入 main.helperSHA256、main.portalSHA256 和 main.x11SHA256。应同时核对桌面归档、解包后的 /usr/libexec/octact 和安装包内节点的绑定。只替换其中一个文件会使启动校验失败。不要用 CLI 独立包代替目标桌面程序。

## 桌面内置离线 OCR

四个桌面目标均在相应架构的原生构建机上打包。需要 CMake 3.16+ 和 C++17 编译器。Windows 默认使用 Visual Studio，已有 MinGW-w64 工具链时也可设置 CMAKE_GENERATOR=Ninja。Windows OCR Helper 和随包 ONNX Runtime 均静态链接各自的 C/C++ 运行库，无需单独安装 VC++ Redistributable。Linux deb 依赖 libstdc++6 与 libgcc-s1。独立 CLI 不打包 OCR Helper 或模型，Linux 无头仍为静态 ELF。

[桌面打包脚本](../../packaging/desktop.py)自动构建 [OCR Helper](../../platform/ocr/README.md) 并对原生运行库执行空白帧测试。构建阶段从 [固定来源](../../packaging/release/ocr.py) 获取 Microsoft ONNX Runtime CPU 1.23.2 SDK、PaddlePaddle 检测与识别模型和字典，校验架构、大小和 SHA-256。可传 `--ocr-cache <目录>` 复用已验证输入，加 `--offline` 时缺文件即失败。构建机首次准备缓存需要联网，目标机识别不下载任何数据。

Windows 构建从校验过的 Microsoft 1.23.2 SDK 取头文件、MIT 许可及第三方声明。实际 CPU DLL 来自 [RapidAI/OnnxruntimeBuilder 1.23.2](https://github.com/RapidAI/OnnxruntimeBuilder/releases/tag/1.23.2) 的 VS2022 shared-mt 产物。其[工作流](https://github.com/RapidAI/OnnxruntimeBuilder/blob/8dc92191a90fab8bbb87f539e44f0f5e9a0a82df/.github/workflows/windows.yml)使用微软同版源码，[构建脚本](https://github.com/RapidAI/OnnxruntimeBuilder/blob/8dc92191a90fab8bbb87f539e44f0f5e9a0a82df/build-onnxruntime-win.ps1)启用静态 CRT。只用 Windows 系统 tar.exe（需支持 7z）读取指定 DLL。离线缓存还需匹配架构的 onnxruntime-v1.23.2-windows-vs2022-{x64 或 arm64}-shared-mt.7z。升级须同时复核上游来源、归档及 DLL 的固定摘要、许可与 SBOM。校验 Helper 和 DLL 的普通及延迟导入，禁止新增非系统依赖。未分发单独的 VC 运行库文件。

Windows 安装到 resources/ocr，Linux 安装到 /usr/lib/octact-desktop/ocr。程序绑定完整九个文件的集合摘要，安装包回读时检查文件名、架构、许可、SBOM 和程序内的摘要。Windows 标准安装程序、Linux desktop deb 随应用一起覆盖与移除这些文件，无单独的发布资产。升级和卸载前请退出运行中的节点，保留实例目录。

## 本地安装包构建

在目标系统上使用干净的输出目录，先在隔离 Python 环境安装 `Pillow==11.0.0`。以下示例在 Linux amd64 运行。CLI 的内部中间包使用经过双清单校验的静态文件，必须在 `pnpm native` 重建 dist 之前生成。只分发 dist/installers 内的安装程序和 Linux 静态 CLI 归档。正式流程从两份 CLI deb 的已验证载荷重新生成同格式归档。禁止将中间归档上传到 Release。

```sh
sha=$(git rev-parse HEAD)
export CGO_ENABLED=0
cd desktop
corepack pnpm install --frozen-lockfile --ignore-scripts
corepack pnpm check
corepack pnpm test
corepack pnpm build
cd ..
python3 -B packaging/release/bundle.py dist dev "$sha" linux amd64
(cd desktop && corepack pnpm native)
python3 -B packaging/desktop.py linux amd64 dist --sha "$sha"
python3 -B packaging/release/build_installers.py dist dist/installers dev "$sha" linux amd64
```

Windows 使用 Inno Setup 6.7.1 的 ISCC.exe（可设置 ISCC 绝对路径）。目标替换为 `windows amd64` 或 `windows arm64`，桌面命令再加 `--sdk <nupkg路径>`。使用 [Microsoft.Web.WebView2 1.0.3537.50 SDK](https://api.nuget.org/v3-flatcontainer/microsoft.web.webview2/1.0.3537.50/microsoft.web.webview2.1.0.3537.50.nupkg)，脚本在提取 Loader 前检查固定摘要。ARM64 原生构建必须使用对应架构的 Go 工具链。

CI 对四种原生平台运行 vet、测试、前端检查和两类安装包构建与回读，另有 Linux 与 Windows x64 race 检查。脚本核对版本、WASM、锁文件、许可证、SBOM 和归档内容。正式版额外核对标签、干净工作树、源码与资产目录。GUI 实拍和多机连通性需独立验收。

Windows 升级回归可运行 `go test -count=1 ./platform/windows/bootstrap ./platform/windows ./core/internal/node`。构建机应保留独立目录和当前用户的隔离环境，实际安装测试必须隔离注册表、实例、快捷方式及用户目录。跨平台回读保留旧安装包格式兼容，新增载荷清单同时记录固定入口的长度和摘要，提取后逐项比对。
