# Octact

[简体中文](README.md) · [Downloads](https://github.com/Rowe1104/Octact/releases) · [Installation](docs/install.md) · [Documentation](docs/README.md)

Manage Windows and Linux hosts from one computer. The desktop, CLI and AI clients share a host list for running commands, transferring files, reading logs and interacting with available graphical sessions.

## Three-minute setup

These steps target the **complete v0.3.0 distribution**. Check the release version before downloading.

1. **Start a node on each machine.** Install the desktop edition and open Octact from the Start menu or Linux application menu. On a headless server, install the CLI edition and run `.\octact-cli.exe serve` on Windows or `octact serve` on Linux. Keep the window or process open.
2. **Add your hosts.** Copy the connection code from Hosts on the target. On the controller, choose Add Host, paste the code and assign an alias. On a headless target, run `.\octact-cli.exe hosts code` on Windows or `octact hosts code` on Linux in another terminal. Octact starts with LAN and adapts between the paired TCP address and [embedded EasyTier](docs/easytier.md) using control and directional transfer results.
3. **Connect your AI client.** Standard stdio MCP works on its own. Skills are optional guides for the controller. For MCP alone, open MCP & Skills on the controller and merge the JSON or TOML snippet for your client into its existing configuration. One-click installation adds both MCP and Skills by default. Reload the client and ask it to check free disk space on the host you just added.

**Treat connection codes as credentials.** Anyone holding a code can run commands and access files with the node account’s permissions. Share privately with trusted devices. If exposed, rotate the access token on the issuing host and replace any exposed mesh secret. By default, closing the window keeps the node running when a system tray is available. Choose Exit Octact from the tray menu to stop the node.

In Settings, check for desktop updates and download a verified installer. On Windows you can install and restart. Linux shows the download folder and an apt command. See [updates and rollback](docs/development/updates.md).

## Downloads

Choose one installer from the [same stable release](https://github.com/Rowe1104/Octact/releases/latest). Keep the v prefix in `<tag>`. Choose amd64 (x64) or arm64 for `<arch>`.

| Package | Windows | Linux |
| --- | --- | --- |
| Desktop | `Octact-desktop-<tag>-windows-<arch>-Setup.exe` | `Octact-desktop-<tag>-linux-<arch>.deb` |
| CLI and server | `Octact-cli-<tag>-windows-<arch>-Setup.exe` | `Octact-cli-<tag>-linux-<arch>.deb` |

Both include the CLI, MCP, EasyTier and five built-in skills. Verify your download against `SHA256SUMS`. `Octact-source-<tag>.zip` contains the corresponding source and rebuild instructions. The static Linux CLI needs no graphical libraries.

## CLI setup

On Windows run `.\octact-cli.exe` from the installation directory. On Debian or Ubuntu use `octact` for the CLI package or `/usr/lib/octact-desktop/octact` for the desktop edition. Never install over an extracted legacy build.

```sh
octact hosts list
octact setup --list
octact setup --agent codex
```

[23 MCP tools, resources and prompts](docs/architecture/protocol-and-mcp.md) · [Desktop](docs/desktop.md) · [Updates and rollback](docs/development/updates.md) · [Build](docs/development/build.md) · [Apache-2.0](LICENSE)
