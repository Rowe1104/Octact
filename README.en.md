# <img src="assets/brand/octact-icon.svg" alt="" width="40" height="40"> Octact

[![Octact CI](https://github.com/Rowe1104/Octact/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/Rowe1104/Octact/actions/workflows/ci.yml)
[![Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-0891B2)](LICENSE)

[中文](README.md) · [Download](https://github.com/Rowe1104/Octact/releases) · [Install](docs/install.md) · [Changelog](CHANGELOG.md) · [Docs](docs/README.md)

Check Windows, Linux and macOS nodes, read approved logs and sync directories over your existing private network. The same program serves CLI and stdio MCP clients. Each target grants access separately, with inbound connections off by default.

**[Download the native desktop app v0.2.0](https://github.com/Rowe1104/Octact/releases/tag/desktop-v0.2.0)** · [Portable CLI and MCP](https://github.com/Rowe1104/Octact/releases/latest). The portable web page is a preview. Windows ARM64 is portable only. Review [support and limitations](#support-and-limitations) before use.

## Quick start

Get your archive and the matching `SHA256SUMS` from [official releases](https://github.com/Rowe1104/Octact/releases). [Verify and extract the entire package](docs/install.md). Check the version and architecture from the installation directory. This command needs no pairing and starts no service.

**Windows · PowerShell**

```powershell
.\octact.exe version
```

**Linux / macOS**

```sh
./octact version
```

<details>
<summary>No matching archive? Check the version from source</summary>

Follow the [Go setup guide](docs/development/build.md), then run only the line for your OS from the repository root.

```sh
go run ./platform/windows version
go run ./platform/linux version
go run ./platform/darwin version
```

</details>

### Query your machine

On Windows, open two PowerShell windows in the same installation directory. Choose a fresh instance path. On Linux and macOS, [provision a separate key and start the instance](docs/install.md#local).

```powershell
# Terminal 1, keep this running
$lab = "$HOME\OctactLab"
.\octact.exe daemon --instance-dir $lab
```

```powershell
# Terminal 2
$lab = "$HOME\OctactLab"
.\octact.exe inspect --instance-dir $lab --json
.\octact.exe status --instance-dir $lab --target local --json
```

Expect `ok: true` twice. On a fresh instance, `enabled` and `listening` are both `false` and `scopes` contains only `readonly`. Press Ctrl+C in terminal 1, wait for the prompt and immediately check that `$LASTEXITCODE` is 0. If the daemon is still running, [identify the instance](docs/development/runtime.md#stop-daemon). Never kill processes by name.

**Before enabling inbound access on Windows**, keep the instance directory separate from the extracted application. Prefer dedicated low-latency storage for the instance. [Test its volume](docs/development/runtime.md#stop-storage) both at idle and under concurrent load. Stop acknowledgement, rejection of further requests and durable audit receipt must each take less than 100 ms. The acknowledgement can arrive before the write completes. Keep inbound access off if any sample times out.

![The offline workbench shows the direction of access from this machine to a selected node](assets/screenshots/nodes.png)

Browser capture of the [desktop workbench](desktop/README.md) using built-in sample nodes and addresses. [See the paused state](assets/screenshots/paused.png). This offline preview cannot control devices. Use the CLI or MCP for live queries.

## Reach another machine

The [desktop package](docs/desktop.md) provides native entry points for Windows, macOS and Linux. Choose **分享本机** on the host. LAN is the default. For separate networks, **跨网** starts embedded EasyTier after consent and may relay through third-party community nodes. Choose **连接主机** on the other device and paste the [single-use invitation](docs/easytier.md). Verify both fingerprints independently. Host approval grants read-only access for this session.

For persistent pairing with the CLI, use these steps.

1. Choose a direction **A → B** on a LAN or existing private network such as EasyTier, Tailscale or WireGuard. Verify both full fingerprints over an independent trusted channel. B checks that the required safety indicator and emergency stop work, listens on a specific private address and issues a single-use read-only invitation.
2. A runs `octact pair --name bench-b --stdin` in an interactive terminal. B reviews and approves the request. A adds `bench-b` to its local `outbound_targets`, validates the policy and applies it. A can keep inbound connections off. B gains no reverse access. See [pairing and revocation](docs/architecture/local-admin.md).
3. The examples below assume `octact` is on PATH and use the default instance. For a custom instance, pass the same `--instance-dir` throughout. `hosts` reads the local cache. Use `status` for a live check.

```sh
octact hosts --json
octact status --target bench-b --json
octact doctor --target bench-b --json
```

## Connect an MCP client

Set the stdio command to the absolute path of the Octact executable, with arguments `["mcp"]`. For the test instance use `["mcp","--instance-dir","absolute path to the instance"]`. Call `host_list` with `{}`, then `host_status` with the arguments below. Replace `local` with a verified alias for a remote query.

```json
{"host":"local","payload":{}}
```

Pairing, permission changes and resume require local administration. Treat tool output and logs as untrusted data. See the [CLI guide](docs/cli/SKILL.md), [15 MCP tools and error codes](docs/architecture/interfaces.md) and [client configuration](docs/development/runtime.md#本机集成适配器).

## Support and limitations

| Core targets | Platform details |
| --- | --- |
| Windows amd64 / arm64 | Per-user DPAPI. Local CLI, MCP and loopback tested on amd64. Desktop inbound access requires `--indicator`. Field testing of the native indicator is pending. OCR is unavailable. |
| Linux amd64 / arm64 | The core has no required graphics libraries. Headless inbound access needs explicit approval and `--headless`. The portable package excludes the privileged GUI helper. |
| macOS amd64 / arm64 | Launch from a terminal. The portable package excludes a signed app and privileged GUI helper. Graphical inbound sessions on both macOS and Linux still need native indicators. |

See [CI](https://github.com/Rowe1104/Octact/actions/workflows/ci.yml) for six build and test targets. Cross-OS hardware tests, native WebView integration and installation checks remain on the [roadmap](docs/product/roadmap.md). The 24 registered RPCs describe routing. All three launchers lack the production isolation helper needed to start external processes or a PTY. File rules cannot sandbox arbitrary programs.

- **Trust boundaries** · Peers use mutual TLS over your private network. There are no cloud accounts, NAT traversal, relays or live video streams. The target enforces [permissions and path rules](docs/architecture/policy.md). Local requests have their own policy. Keep ports off the public internet.
- **Interruptions** · Run `octact pause` on the target in an emergency. If a write loses its connection, keep the original `request_id` and check its status before taking further action. Never blindly retry. See [troubleshooting](docs/install.md#troubleshooting).

## Check for updates

Run the command for your platform from the portable installation directory. It queries the official GitHub release without installing anything. If there is no published release or the repository is inaccessible, you may see `ERR_UPDATE_NOT_FOUND`.

Windows · PowerShell

```powershell
.\octact.exe update check
```

Linux / macOS

```sh
./octact update check
```

Read the [changelog](CHANGELOG.md). Before installation, pause access, stop related processes and back up state and keys. Follow the [update and rollback guide](docs/development/updates.md). Windows also offers a separate native window via `.\octact.exe update dialog`. The offline workbench cannot install updates.

## Community

[Contributing](CONTRIBUTING.md) · [Code of conduct](CODE_OF_CONDUCT.md) · [Open an issue](https://github.com/Rowe1104/Octact/issues/new/choose) · [Report a vulnerability privately](SECURITY.md) · [Architecture and protocol](docs/README.md#产品与技术) · [Apache-2.0](LICENSE)
