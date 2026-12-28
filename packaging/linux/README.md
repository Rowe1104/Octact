# Linux 打包

官方分发为两类 tar.gz，均由同一 tag 构建。桌面包保留整个 Octact 目录，运行 `./octact desktop`。桌面宿主依赖系统 Python 3、PyGObject、GTK 4 和 WebKit 6.0。无头入口为 `./octact serve`。

Debian、RPM 文件仅是内部离线模板。预备经核验的便携程序、用户单元和完整桌面目录（Debian 的 payload/desktop 或 RPM 的 desktop.tar.gz 根层）。分别保留两个程序及其许可证，按目标发行版核实依赖、安装位置和权限后另行验收。用户单元默认不启用，启动会监听网络。升级前退出实例，保留用户数据。
