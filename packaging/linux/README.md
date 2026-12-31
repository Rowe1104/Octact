# Linux 软件包

正式入口为 packaging/release/build_installers.py，输出 amd64 和 arm64 的 Debian 二进制软件包和静态 CLI tar.gz。归档不含图形组件，校验后可直接运行其中的 octact。octact-cli 安装静态 /usr/bin/octact。octact-desktop 安装 /usr/lib/octact-desktop 下的独立程序、资源和应用菜单项，另将 gui-helper、portal.py 与目标架构 x11.so 安装到 /usr/libexec/octact。桌面包单独声明 Python 3、GTK 4、WebKitGTK 6、AT-SPI、X11 和 Portal 等运行依赖。安装时不写 /etc/octact/gui.json，不改变系统授权。两版可共存，不自动启用服务。

桌面 deb 的 postinst 创建登录入口链接，postrm 在 remove 或 purge 时删除链接。链接随本次安装保留，只有用户在桌面设置中开启登录启动才创建 XDG 条目。CLI 不附带这些脚本。详见[登录启动和桌面偏好](../../docs/development/updates.md#登录启动和桌面偏好)。

debian/、RPM spec 和用户服务模板是独立部署参考，不进入正式发布。安装与卸载见[安装指南](../../docs/install.md)。
