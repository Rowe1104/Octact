---
name: octact-setup
description: 为 AI 客户端配置 Octact stdio MCP、安装或导出内置技能并验证连接。
---

# 接入 Octact

1. 找到 CLI 的绝对路径。以下命令在 Linux 上使用 octact，在 Windows 上将命令名换成 octact-cli.exe。运行 `octact setup --list`。确认当前客户端 ID、配置文件及技能目录。
2. 运行 `octact setup --agent codex`，将 codex 换成当前客户端的 ID。检查逐项结果和备份路径。手动接入时将 octact 服务器的 command 设为该绝对路径，args 设为 ["mcp"]，使用 stdio。
3. 自定义技能目录使用 `octact setup --skills-dir <dir>`。重载客户端后调用 `hosts_list {"ping":true}`，至少应看到 local。没有已保存主机时由用户在本机添加，连接码留在本机。
4. 如需撤回，运行 `octact setup --remove codex`，参数替换为原客户端 ID。
