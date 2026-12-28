---
name: octact-gui-control
description: 使用 Octact 枚举跨机窗口、定位控件、执行操作并核验截图。
---

# 桌面语义操作

1. 通过 `host_status {"host":"win"}` 检查 has_display。无头 Linux 返回 ERR_HEADLESS_DISPLAY 时停止桌面操作，改用 `process_list {"host":"linux"}` 或命令诊断。锁屏或权限不足时报告原始错误。
2. 用 `gui_windows {"host":"win"}` 确认标题与进程，取实际窗口 ID 替换示例。用 `gui_snapshot {"host":"win","window":"42"}` 按角色、名称和 enabled 选择唯一控件。
3. 优先用当前 ref 调用 `gui_act {"host":"win","window":"42","action":"click","ref":"save"}`。遇到 ERR_ELEMENT_STALE 时重新获取控件树。仅在无法语义定位且确认坐标后才用 x 和 y。
4. 用 `gui_capture {"host":"win","window":"42"}` 核验预期变化，必要时再查控件树。结果不明时先核实状态，避免重复点击。
