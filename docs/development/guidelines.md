# Octact 工程开发与发布规范

> 沿用高标准工业软件与开源基础设施工程规范。

## 1. 代码分层与依赖边界

- **`core/` 严禁引入 OS 图形或私有 SDK**：任何 `Win32/WinRT`、`Cocoa/AppKit/ScreenCaptureKit`、`X11/Wayland/D-Bus` 调用必须隔离在 `platform/<os>/`，通过 `core/internal/providers/gui` 等抽象接口注入。
- **Linux 无桌面零依赖原则**：Linux 核心构建禁止静态/动态强链接 `libX11`、`libwayland-client`、`libgtk`；必须在运行时探测图形环境并优雅降级为 `headless`。
- **单向依赖规则**：`cli` 与 `mcp` 只能依赖 `runtime` 客户端与 `protocol`，禁止绕过 `policy` 与 `runtime` 直接调用底层 `providers`。

## 2. 编码、错误处理与安全红线

1. **禁止静默降级与伪造成功**：
   - 非法配置、路径越权、锁屏、无显示器、UIPI 权限不足、macOS TCC / Wayland 权限缺失必须显式返回对应 `error_code`，严禁静默回退默认值或吞掉错误。
2. **全链路 UTF-8 与零乱码**：
   - 源码与文档统一 UTF-8 无 BOM + LF 换行（仅 `.ps1/.bat/.cmd` 使用 CRLF）。
   - 所有跨平台命令行输出与系统 API 错误消息必须做严格 UTF-8 转换与测试，禁止非法字节和 `U+FFFD`。
3. **路径与符号链接安全**：
   - 文件同步与读写前先规范化相对路径、阻断 `..` 穿越，再通过真实路径解析校验目标仍位于 `allowed_write_roots` 之内，最后用 `protected_globs` 二次拦截。
4. **凭据与密钥隔离**：
   - 严禁把真实私钥、证书、配对码、测试机真实 IP 或现场数据写入代码、测试样例或日志；日志中的令牌与敏感字段必须脱敏。
5. **副作用幂等**：
   - 所有带副作用的 RPC 必须写入并校验 `request_id` 幂等状态，不得在不确定执行结果时自动重放。

## 3. 测试、验证与磁盘资源门禁

- **测试分层与证据分级**：
  - **单元测试**：覆盖策略拦截（路径穿越、`*.db` 保护、大小写冲突）、幂等缓存、配对指纹校验、错误码序列化、UTF-8 编码清洗。
  - **离线集成测试**：基于本机回环（`--target local` 与模拟双节点）验证 TLS 1.3 + Yamux、差量同步 SHA-256、MCP 协议合规性。
  - **跨平台实机验收**：涉及 GUI、服务安装、权限弹窗或跨 OS 互连时，须明确记录已验证平台、未测平台、界面双主题实拍图与剩余风险。
- **构建与磁盘规范**：
  - 在 Windows 开发主机上，临时构建缓存、测试输出、独立 worktree 与发布包归档优先使用非系统盘，避免占用系统盘临时空间。
  - 清理临时构建前先完成验收取证与交付物归档，清理后复核归档文件哈希一致。

## 4. Git 工作流与 GitHub 开源 PR 规范

- **分支策略**：
  - 默认基于最新远端 `origin/main` 在独立功能分支 / 独立 worktree 开发（命名如 `feat/phase1-transport`、`fix/win-uipi-detect`、`docs/protocol-v1`）。
  - 禁止直接向 `main` 强推；合并到 `main` 与发版打 Tag 须经项目维护者明确许可。
- **提交规范**：遵循 **Conventional Commits**（`feat:`、`fix:`、`docs:`、`refactor:`、`test:`、`chore:`、`ci:`）。
- **仓库纯净门禁**：
  - 构建产物、临时调试脚本、本地 `.db`/日志、一次性临时验证代码一律不得进入 Git 暂存区或 PR；
  - 提交和建 PR 前必须核对完整 `git status`、`git diff` 与 `git diff --check`。
- **PR 质量验收**：
  - PR 描述须写明变更动机、影响平台、验证清单（编译 / 单测 / 集成 / UI 实拍）、未测边界与破坏性变更说明。
  - 若由协调者派工给 worker 完成代码变更，协调者必须实质复核代码 diff、构建测试结果与验收证据，不达标直接打回返修，未过验收不得建 PR 或交付。

## 5. 跨平台 CI 与发布矩阵（Phase 1 起启用）

GitHub Actions 规划覆盖 6 个目标构建矩阵：
- `windows-amd64`、`windows-arm64`
- `darwin-amd64`、`darwin-arm64`（合并为 Universal `Octact.app` + `.dmg`）
- `linux-amd64`、`linux-arm64`（验证无图形库依赖）

每个正式 Release 附带 `SHA256SUMS.txt` 与对应 Git Commit / Tag。
