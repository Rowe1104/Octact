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

## Linux 桌面构建依赖

桌面打包需要目标架构的 C 编译器及 libx11-dev、libxext-dev、libxtst-dev、libxss-dev。发布任务在 Linux 原生构建机准备这些开发包。交叉构建时可用 CC 指定含目标和 sysroot 参数的编译器命令。构建脚本不下载这些依赖。只有桌面 Helper 的 x11.so 使用动态链接，Go 节点仍以 CGO_ENABLED=0 构建。

packaging/desktop.py 对 gui-helper、portal.py、x11.so 分别计算 SHA-256 并写入 main.helperSHA256、main.portalSHA256 和 main.x11SHA256。应同时核对桌面归档、解包后的 /usr/libexec/octact 和安装包内节点的绑定。只替换其中一个文件会使启动校验失败。不要用 CLI 独立包代替目标桌面程序。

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
