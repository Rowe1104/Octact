<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/brand/octact-wordmark-dark.svg">
  <img src="assets/brand/octact-wordmark-light.svg" alt="Octact" width="324">
</picture>

[![Octact CI](https://github.com/Rowe1104/Octact/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/Rowe1104/Octact/actions/workflows/ci.yml)
[![Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-0891B2)](LICENSE)

[简体中文](README.md) · English · [Download](https://github.com/Rowe1104/Octact/releases) · [Install and verify](docs/install.md) · [Documentation](docs/README.md)

# Octact

**Borderless reach. Explicit trust.** Use the same program on Windows, Linux and macOS to check a build machine, read an approved log or sync a directory over your existing private network. Developers use the CLI. AI clients reach the same nodes through stdio MCP. Each target grants access separately, with inbound connections off by default.

## Quick start

Get the [portable archive](https://github.com/Rowe1104/Octact/releases) for your OS and CPU and the matching `SHA256SUMS`. [Verify and extract the entire archive](docs/install.md). If no asset is available yet, follow the [source build guide](docs/development/build.md). The version command needs no pairing and starts no service.

| Platform | From the extracted directory | From the repository root |
| --- | --- | --- |
| Windows PowerShell | `.\octact.exe version` | `go run ./platform/windows version` |
| Linux | `./octact version` | `go run ./platform/linux version` |
| macOS | `./octact version` | `go run ./platform/darwin version` |

Look for the version, platform, protocol and registered methods. To query your first node on Windows, open two PowerShell windows in the extracted directory. Choose a fresh private path for this instance.

```powershell
# Terminal 1, keep this running
.\octact.exe daemon --instance-dir "$HOME\OctactLab" --name lab
```

```powershell
# Terminal 2
.\octact.exe inspect --instance-dir "$HOME\OctactLab" --json
.\octact.exe status --instance-dir "$HOME\OctactLab" --target local --json
```

On a fresh instance, expect `ok: true` in both responses, `enabled: false` from `inspect` and `listening: false` with `scopes: ["readonly"]` from `status`. Press Ctrl+C in terminal 1 when finished. Linux and macOS require a separate key first. See [local setup and troubleshooting](docs/install.md#local).

![The offline workbench shows the direction of access from this machine to a selected node](assets/screenshots/nodes.png)

Browser capture of the [desktop workbench](desktop/README.md) using built-in sample nodes and addresses. [See the paused state](assets/screenshots/paused.png). This offline preview cannot control devices. Use the CLI or MCP for live queries.

## Reach another machine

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
- **Updates** · Use only [official releases](https://github.com/Rowe1104/Octact/releases). Review the release notes, retain the previous installation and keep state and keys separate. See [updates and rollback](docs/README.md#maintenance).

## Community

[Contributing](CONTRIBUTING.md) · [Code of conduct](CODE_OF_CONDUCT.md) · [Open an issue](https://github.com/Rowe1104/Octact/issues/new/choose) · [Report a vulnerability privately](SECURITY.md) · [Architecture and protocol](docs/README.md#产品与技术) · [Apache-2.0](LICENSE)
