# Linux 软件包

正式入口为 packaging/release/build_installers.py，输出 amd64 和 arm64 的 Debian 二进制软件包。octact-cli 安装静态 /usr/bin/octact。octact-desktop 安装 /usr/lib/octact-desktop 下的独立程序、资源和应用菜单项，使用系统 Python 3、PyGObject、GTK 4 和 WebKitGTK 6。两版可共存，不自动启用服务。

debian/、RPM spec 和用户服务模板是独立部署参考，不进入正式发布。安装与卸载见[安装指南](../../docs/install.md)。
