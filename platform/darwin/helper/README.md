# macOS GUI Helper

目标为 macOS 14 及以上，使用 Swift、AppKit、ApplicationServices、ScreenCaptureKit、Vision 和 CryptoKit。需用原生 Xcode SDK 编译验证。本机 Windows 的 darwin 交叉构建只产出 Go 节点。

```sh
xcrun swiftc -parse-as-library -O -strict-concurrency=complete -target arm64-apple-macos14.0 OctactGUI.swift -o OctactGUI
shasum -a 256 OctactGUI
```

Intel 构建将目标替换为 x86_64-apple-macos14.0。分发需单独签名授权。签名完成后再固定 Helper 摘要，Go 链接参数为 `-X main.helperSHA256=已核验摘要`。安装在 /Applications/Octact.app/Contents/Helpers/OctactGUI，节点路径为 /Applications/Octact.app/Contents/MacOS/octact。父目录及程序均由 root 持有且普通账号不可写，进程以非 root 登录用户运行。未配置摘要则拒绝启动。

[私有握手](../../../docs/architecture/gui-helper.md) 使用继承 fd 4 与 fd 3。不得在参数和环境中放置 nonce。TCC 授权须由登录用户在系统设置确认，缺失时返回权限错误。测试需覆盖 AX 与录屏授权分别缺失、撤权、升级签名、锁屏、同名多窗口、Retina 坐标、Primary 到 Cmd、Vision 区域与 JPEG 摘要。无法验证窗口归属、动作或系统接受状态时须停止，不能替换为整屏捕获或猜测焦点。
