# Windows 打包

官方 zip 支持 x64 和 ARM64。桌面构建从锁定摘要的 Microsoft.Web.WebView2 1.0.3537.50 SDK 提取对应架构的 Loader 和许可，运行时需要系统 WebView2 Runtime。启动 OctactDesktop.exe，命令行使用同目录 octact.exe。

WiX 与 webview2.json 仅为离线部署参考，不进入 Release。若另行分发运行库，先核验版本、签名、架构和摘要。升级前先退出实例，卸载保留用户配置、密钥、审计和共享运行库。
