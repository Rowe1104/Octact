# Windows 安装程序

正式入口是 Inno Setup 6.7.1 的 setup.iss，由 packaging/release/build_installers.py 生成两个独立当前用户安装程序。桌面版使用 Octact.exe 和 octact-cli.exe，开始菜单启动 Octact.exe。独立 CLI 版只安装 octact-cli.exe 与合规文件。分别注册卸载项，CLI 不自动启动。中英文桌面安装向导完成页默认勾选启动与创建桌面快捷方式。静默安装不创建快捷方式，仅指定 `/OCTACT_RELAUNCH=1` 时尝试以普通用户启动。

桌面 resources/runtime 存放 WebView2 Loader 与工作台。resources/skills、docs、licenses、metadata 分别存放技能、说明、许可和清单。系统需 WebView2 Runtime。WiX 与 webview2.json 仅为离线参考。请阅读[升级说明](../../docs/development/updates.md)。
