# Octact

[简体中文](README.md) · [Downloads](https://github.com/Rowe1104/Octact/releases) · [Installation](docs/install.md) · [Documentation](docs/README.md)

Manage Windows and Linux hosts from one computer. The desktop, CLI and AI clients share a host list for running commands, transferring files, reading logs and interacting with available graphical sessions.

## Three-minute setup

These steps target the **complete v0.3.0 distribution**. Check the release version before downloading.

1. **Start a node on each machine.** Extract the desktop archive. On Windows, open `Octact.exe`. On Linux, run `./octact desktop` from the Octact directory. On a headless server, extract the portable package and run `.\octact-cli.exe serve` on Windows or `./octact serve` on Linux. Keep the window or process open.
2. **Add your hosts.** Copy the connection code from Hosts on the target. On the controller, choose Add Host, paste the code and assign an alias. On a headless target, run `.\octact-cli.exe hosts code` on Windows or `./octact hosts code` on Linux in another terminal. Octact tries the LAN first, then [embedded EasyTier](docs/easytier.md) if the LAN dial fails.
3. **Connect your AI client.** On the controller, open MCP & Skills and install for Orca, Claude Code, Codex or Cursor. Reload the client and ask it to list online hosts and check free disk space on one of your aliases.

**Treat connection codes as credentials.** Anyone holding a code can run commands and access files with the node account’s permissions. Share privately with trusted devices. If exposed, rotate the access token on the issuing host and replace any exposed mesh secret. Closing the desktop window stops its node.

## Downloads

Choose one archive from the [same stable release](https://github.com/Rowe1104/Octact/releases/latest). Keep the v prefix in `<tag>`. Choose amd64 (x64) or arm64 for `<arch>`.

| Package | Windows | Linux |
| --- | --- | --- |
| Desktop | `Octact-desktop-<tag>-windows-<arch>.zip` | `Octact-desktop-<tag>-linux-<arch>.tar.gz` |
| CLI and server | `octact_<tag>_windows_<arch>.zip` | `octact_<tag>_linux_<arch>.tar.gz` |

Both include the CLI, MCP, EasyTier and five built-in skills. Verify your download against `SHA256SUMS`. `Octact-source-<tag>.zip` contains the corresponding source and rebuild instructions. The static Linux CLI needs no graphical libraries.

## CLI setup

Run these commands from the extracted directory on the controller. On Windows use `.\octact-cli.exe`. Keep both executables and the resources folder together in a fresh directory.

```sh
./octact hosts list
./octact setup --list
./octact setup --agent codex
```

[22 MCP tools, resources and prompts](docs/architecture/protocol-and-mcp.md) · [Desktop](docs/desktop.md) · [Updates and rollback](docs/development/updates.md) · [Build](docs/development/build.md) · [Apache-2.0](LICENSE)
