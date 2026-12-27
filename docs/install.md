# 安装与首次运行 · Install and run

[中文首页](../README.md) · [English home](../README.en.md) · [GitHub Releases](https://github.com/Rowe1104/Octact/releases)

## 桌面版 · Native app

[桌面下载 / Desktop v0.2.0](https://github.com/Rowe1104/Octact/releases/tag/desktop-v0.2.0) · [启动条件与使用说明](desktop.md)

| 系统 | 文件名 |
| --- | --- |
| Windows x64 | `Octact-desktop-v0.2.0-windows-amd64.zip` |
| Linux x64 / ARM64 | `Octact-desktop-v0.2.0-linux-amd64.tar.gz` / `Octact-desktop-v0.2.0-linux-arm64.tar.gz` |
| macOS Intel / Apple silicon | `Octact-desktop-v0.2.0-darwin-amd64.tar.gz` / `Octact-desktop-v0.2.0-darwin-arm64.tar.gz` |

Windows ARM64 桌面版仍待实机验收。核对桌面发布的不可变标记，下载同页的 SHA256SUMS 和所需文件。用 PowerShell `Get-FileHash -Algorithm SHA256 文件名`、Linux `sha256sum 文件名` 或 macOS `shasum -a 256 文件名`，逐位比对清单内唯一同名行的摘要。匹配后完整解压到本人私有的新目录。Windows 和 Linux 未提供应用发行签名，macOS 仅 ad hoc 签名且未经公证。遇系统拦截时停止，不关闭系统防护。

Use the checksum list from the **desktop** release, verify the exact filename and SHA-256, then extract into a new private folder. Start OctactDesktop.exe, Octact.app or Octact.desktop. There is no Windows ARM64 desktop build. No publisher signature or Apple notarization is provided. Keep system protections enabled.

## 便携版 · Portable CLI and MCP

只从官方发布页下载同一版本的 `SHA256SUMS` 和一个压缩包。将示例标签 `v0.2.0` 换成实际发布标签。没有对应资产时请[从源码构建](development/build.md)。

Get one archive and `SHA256SUMS` from the same official release. Replace the example tag `v0.2.0` with the published tag. If no asset is available, [build from source](development/build.md).

**x86-64 · amd64**

```text
octact_v0.2.0_windows_amd64.zip
octact_v0.2.0_linux_amd64.tar.gz
octact_v0.2.0_darwin_amd64.tar.gz
```

**ARM64 · arm64**

```text
octact_v0.2.0_windows_arm64.zip
octact_v0.2.0_linux_arm64.tar.gz
octact_v0.2.0_darwin_arm64.tar.gz
```

macOS 请选 `darwin`。For macOS, choose `darwin`.

在私人下载目录中操作，核对官方仓库、不可变发布标记和版本。以下脚本在用户主目录中新建独立安装目录。先确认只有本人能写入该位置，不要用共享、同步或临时目录。校验失败或目标已存在时停止，切勿覆盖旧安装。解压中断时不要运行残留程序。

Run the examples from a private download directory. Check the official repository, immutable release marker and tag. The scripts create a new installation under your home directory. Make sure only you can write there. Avoid shared, synced or temporary locations. Stop on a checksum mismatch or an existing destination. Never run a partial extraction.

[桌面版](desktop.md)提供独立图形入口。以下是便携核心包的说明。

完整保留程序、`LICENSE`、`THIRD_PARTY_NOTICES.txt`、`SBOM.json`、`OCTACT-MANIFEST.sha256` 和 `desktop/`。便携包不安装系统服务，静态工作台只供预览。

Keep the executable, license, notices, SBOM, manifest and `desktop/` together. No system service is installed. The static workbench is a preview.

## Windows · PowerShell

按实际架构修改 `$arch`，在下载目录执行整个代码块。Set `$arch` and run the whole block in the download directory.

```powershell
& {
    $ErrorActionPreference = 'Stop'
    $tag = 'v0.2.0'
    $arch = 'amd64'
    $file = "octact_${tag}_windows_${arch}.zip"
    $dest = Join-Path $HOME "octact-$tag"
    $lines = @(Get-Content -LiteralPath SHA256SUMS | Where-Object { $_.EndsWith("  $file") })
    $hash = (Get-FileHash -Algorithm SHA256 -LiteralPath $file).Hash.ToLowerInvariant()
    if ($lines.Count -ne 1 -or $lines[0] -cne "$hash  $file") { throw 'SHA256SUMS mismatch' }
    New-Item -ItemType Directory -Path $dest | Out-Null
    Expand-Archive -LiteralPath $file -DestinationPath $dest
    & (Join-Path $dest 'octact.exe') version
    if ($LASTEXITCODE -ne 0) { throw 'Version check failed' }
}
```

## Linux / macOS · sh

按系统和架构修改 `os`、`arch`。macOS 若阻止启动，请停止并核对来源与签名要求。

Set `os` to `linux` or `darwin` and select `arch`. If macOS blocks launch, stop and check provenance and signing requirements.

```sh
(
    set -eu
    umask 077
    tag=v0.2.0
    os=linux
    arch=amd64
    file="octact_${tag}_${os}_${arch}.tar.gz"
    dest="$HOME/octact-$tag"
    case "$os" in
        linux) sum=$(sha256sum "$file") ;;
        darwin) sum=$(shasum -a 256 "$file") ;;
        *) exit 1 ;;
    esac
    line=$(awk -v name="$file" '$2 == name { print }' SHA256SUMS)
    [ "$line" = "${sum%% *}  $file" ] || { echo "SHA256SUMS mismatch" >&2; exit 1; }
    mkdir "$dest"
    tar -xzf "$file" -C "$dest"
    "$dest/octact" version
)
```

<a id="local"></a>

## 本机只读体验 · Local check

在两个终端分别运行 `cd "$HOME/octact-v0.2.0"`，按实际标签调整。程序、实例、数据根和密钥目录彼此独立。Windows 使用当前用户的 DPAPI，按[首页示例](../README.md#快速体验)操作。

Run `cd "$HOME/octact-v0.2.0"` in both terminals, adjusting the tag as needed. Keep the installation, instance, data roots and keys separate. Windows uses per-user DPAPI. Follow the [Windows example](../README.en.md#quick-start).

Linux 和 macOS 需要 32 字节二进制随机密钥，文件归运行用户所有，权限为 0600。以下仅供首次创建，目录已存在时停止。后续启动须沿用原密钥。

On Linux and macOS, provision a 32-byte random binary key owned by the runtime user with mode 0600. This one-time example stops if the directory exists. Protect and reuse the same file.

```sh
(
    set -eu
    umask 077
    mkdir "$HOME/.octact-lab-keys"
    head -c 32 /dev/urandom > "$HOME/.octact-lab-keys/master"
    [ "$(wc -c < "$HOME/.octact-lab-keys/master")" -eq 32 ] || exit 1
    chmod 600 "$HOME/.octact-lab-keys/master"
)
```

两个终端使用同一账号、程序和实例绝对路径。保持第一个终端运行，结束时按 Ctrl+C。

Use the same account, executable and absolute instance path in both terminals. Leave the first running until done, then press Ctrl+C.

```sh
# Terminal 1
export OCTACT_KEY_FILE="$HOME/.octact-lab-keys/master"
./octact daemon --instance-dir "$HOME/.octact-lab" --name lab
```

```sh
# Terminal 2
export OCTACT_KEY_FILE="$HOME/.octact-lab-keys/master"
./octact inspect --instance-dir "$HOME/.octact-lab" --json
./octact status --instance-dir "$HOME/.octact-lab" --target local --json
./octact doctor --instance-dir "$HOME/.octact-lab" --target local --json
```

新实例应显示 `enabled: false`、`listening: false`。未配置探测地址时 `tcp: "skipped"` 是正常结果。MCP 使用相同程序、实例及密钥路径，环境变量只存路径。

Expect `enabled: false` and `listening: false` on first launch. Without a probe address, `tcp: "skipped"` is expected. Use the same executable, instance and key path for MCP. Only the path goes in the environment.

<a id="troubleshooting"></a>

## 排障 · Troubleshooting

| 现象 / Symptom | 处理 / Action |
| --- | --- |
| `SHA256SUMS mismatch` | 停止解压，核对版本、架构和来源。Stop and check the tag, architecture and source. |
| `ERR_UNAVAILABLE` | 核对实例权限、密钥与程序路径。执行与 PTY 还需要隔离助手。Check paths, ownership and the key file. Process launch and PTY require an isolation helper. |
| `ERR_TARGET_DENIED` | 检查出站别名、策略和目标入站授权。Check the outbound alias, policy and inbound grant. |
| `ERR_REMOTE_PAUSED` | 由目标机管理员用 `inspect` 核查策略、审计和急停后决定是否恢复。Have the target operator inspect policy, audit and stop readiness before resuming. |
| 写入未决 / Unknown write outcome | 用原身份和请求 ID 在原目标[回查](cli/SKILL.md#判读与停止条件)。Keep the ID and check `request-status` under the same identity on the original target. Never replay blindly. |

[更新与回滚 / Updates and rollback](README.md#maintenance) · [漏洞私密报告 / Private reports](../SECURITY.md)
