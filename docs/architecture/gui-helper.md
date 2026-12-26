# GUI Helper 与交互启动边界

本分支在 M1.5 入口增加六个 GUI RPC 和五个 MCP 工具，权限和本机策略默认值不变。远程句柄绑定控制连接、授权世代、主体和窗口，MCP 桥为每个 stdio 进程另发别名。窗口租约 30 秒，元素随窗口到期，重拍、控件树或窗口几何变化使旧引用失效。操作成功只表示系统接受，用户操作后须重新读取状态。

## 数据与授权

- 使用 `gui windows` 枚举并显式选窗口。标题等待无窗口参数，控件等待必须有窗口。截图默认 JPEG 78、长边至多 1280。策略或请求可以缩小尺寸，调用方可按 v1 显式指定质量。编码只执行一次，超过 204800 字节报 ERR_LIMIT。CLI 输出须在控制端 allowed_write_roots 内，仅独占新建。MCP 只在成功终态展示图像。
- `gui.act` 在执行端登记 request_id 后才能进入原生输入。手动恢复和重新授权不续期旧句柄。拒绝不可确认的桌面、焦点、权限、输入活动和失效引用。写操作未决时先查 request-status。
- Windows 使用同一可执行文件的独立 gui-helper 子进程，校验可执行路径、文件身份、用户、会话和父 PID。子进程监视父进程退出。每次派发前向父进程请求复核。超时终止卡住的 Helper，1、2、4 秒退避后须人工重启，不重发调用。Windows 尚无授权 OCR 后端，显式返回 ERR_UNAVAILABLE。
- `daemon --indicator` 的独立原生提示进程登记托盘和常驻条，二者直连 stop。闩锁先阻止新工作并清队列。持久化线程先同步写入实例私有 pause.audit。Windows 使用预分配、非缓存、写穿的 4096 字节槽保存最近一次记录，再写常规链式审计及暂停标记。急停记录写失败则审计失效并保持闭锁。磁盘或调度延迟仍可导致超时，须对每个环境实测。

## 私有原生端口

使用与 C 链路相同的九字节大端帧头。控制帧至多 1 MiB，二进制块至多 64 KiB。Session、Window、Element 与 Action 对应 core/ports/gui.go，不向 A 或 Yamux 暴露。该原生投影与通用 B/C RPC 消息桩不可混接。

Windows 私有管道先由父进程发送一次性 hello，子进程校验父身份后回显并改角色为 gui。原生像素为有尺寸上限的 RGBA，按长度与 SHA-256 校验，使用结束帧。Unix 由 fd 4 继承启动参数，fd 3 为 socketpair，子进程先发 hello，父进程按 nonce、实例和代次复核后回显。Unix 用受限 PNG 作为内部无损格式。两端均由 Provider 最终编码 JPEG，经 A / Yamux 验长度、摘要与成功终态。Unix 安装见 [macOS](../../platform/darwin/helper/README.md) 和 [Linux](../../platform/linux/helper/README.md)。

## v1.1 独立扩展

v1.0 原样封闭。两个 hello 均要求 protocol_version 为 1.1、capabilities 仅含 gui.interactive_launch、methods 含 process.launch，node_id 匹配已认证的端点。扩展请求必须含 interactive=true，其余字段严格复用 v1 process.launch，程序与可选 cwd 均须绝对路径。交互目标不得由远端指定。

guiprov.Launch 要求受监管平台实现、执行端实时授权检查和持久化预约。检查 exec、gui.inspect、独立开关、镜像固定清单、在场确认、隔离身份及非管理员活动会话。复核可见窗口所属 PID、process_id、账号、镜像与代次。失败报告清理残留。当前 M1.5 基线缺少受管进程登记和可信在场确认实现，常规传输仍仅公告 v1.0，不能将模拟宿主测试计作真实交互启动。

## Windows 验收边界

在 Windows amd64 运行 `go test -count=1 -v ./platform/windows -run ^TestGUI`。可指定 OCTACT_GUI_BIN 为已构建客户端绝对路径，OCTACT_GUI_SAMPLE 为新的样本路径。测试桌面由 CreateDesktopW 创建，从不切换输入桌面。测试适配器只枚举指定窗口，只允许向该窗口发送 BM_CLICK 和 WM_SETTEXT。控制路径使用测试身份和回环网络。实际托盘点击、真实会话授权、SendInput、UIPI、UAC、多屏缩放和第三方应用仍须专用登录会话验收。
