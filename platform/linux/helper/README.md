# Linux 可选图形组件

仅用于专用、已获授权的登录会话。核心节点不加载任何桌面动态库。源码目标为 Python 3、PyGObject、GDK 3、AT-SPI2、Pillow、libsecret、GStreamer 1.0、PipeWire 插件、X11、Xext、Xtst 和 Xss。原生包版本与签名须在目标发行版固定。当前未做 Linux 真机编译或运行。

在目标机离线构建可选共享库。

```sh
cc -std=c17 -O2 -Wall -Wextra -Werror -fPIC -shared x11.c -o x11.so -lX11 -lXext -lXtst -lXss
sha256sum gui-helper
```

安装目录固定为 /usr/libexec/octact，gui-helper 0755，portal.py 与 x11.so 0644。所有上层目录和组件须由 root 持有，非 root 不可改写。节点安装在 /usr/bin/octact，构建使用 `-ldflags "-X main.helperSHA256=已核验摘要"`。缺少摘要时不开启 Helper。父进程仅传入会话环境，通过继承描述符校验[握手](../../../docs/architecture/gui-helper.md)。运行账号不能是 root。

默认拒绝 X11。本机管理员在 /etc/octact/gui.json 设置 x11 为 true 后才允许该后端。Wayland 不会退回 X11。X11 需要 AT-SPI 可读窗口 ID、可核验进程身份、前台归属、空闲检测和 XShm。未支持的按键、分数缩放、OCR 或不具备可靠目标绑定的操作明确拒绝。Wayland 只接受 Portal 授权的单窗口源。必须有可信合成器提供可与 AT-SPI 窗口核验的 mapping_id，否则拒绝捕获与指针注入。标准后端不保证此能力。

只有用户明确同意、管理员配置 remember 为 true 且后端版本支持时才启用令牌持久化。ScreenCast 与 RemoteDesktop 分开按 UID 存入 Secret Service。恢复前取出并删除旧令牌，成功后仅保存新返回值。拒绝、撤销、令牌失效或后端要求交互时返回权限错误，下次由用户显式重新授权。禁止写日志、通过命令行传递或在失败后改走其他后端。

验收按 headless、X11、Wayland 分别检查会话、锁屏、语义读取、授权取消、重启恢复、失权和隔离窗口点击。分别检查核心 ELF 无动态节、桌面包缺失时非 GUI 方法仍可用。
