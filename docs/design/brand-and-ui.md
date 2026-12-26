# Octact 品牌规范 v2.0

**Borderless reach. Explicit trust.** 无界触达，跨域即行。

## 无界触达 · Borderless Reach

Octact 通过已有私网连接 Windows、macOS 与 Linux 节点。方案 1「破界之环」（Open Horizon O）以两道右上开放的圆弧构成字母 O。中心实点代表本机 Agent，开口处的实点代表远端。一次配对只建立一个方向的信任。工作台用箭头明确发起方和目标，反向访问必须另行授权。

## 几何与配色

标志使用 128 × 128 基准坐标。以 (64, 64) 为圆心，两环均为 270°，开口 90°，端点为圆头。所有母版等比缩放，保留视图框内留白。

| 元素 | 几何 | 深底 | 浅底 |
| --- | --- | --- | --- |
| 外环 | `M 102 64 A 38 38 0 1 1 64 26`，线宽 11 | #F4F7FA | #111827 |
| 内环 | `M 84 64 A 20 20 0 1 1 64 44`，线宽 9 | #7C8B9E | #64748B |
| 本机核心 | 圆心 (64, 64)，半径 6.5 | #22D3EE | #0891B2 |
| 远端节点 | 圆心 (92, 36)，半径 10.5 | #22D3EE | #0891B2 |

小尺寸需做光学校正。侧栏 24 px 标志线宽为 13 和 10.5，两点半径为 7.5 和 11.5。16 px 托盘省略内环，外环线宽 14，核心半径 11，远端点移至 (93, 35)，半径 13。

## 资产与用途

[资产目录](../../assets/brand/) 内文件名保持稳定。UI 版本与程序、协议版本独立。

| 文件 | 规格与用途 |
| --- | --- |
| [octact-icon.svg](../../assets/brand/octact-icon.svg) | 512 × 512 应用图标，#10141B 底板，1 px #232A36 边，圆角半径为边长的 22% |
| [octact-app-icon.jpg](../../assets/brand/octact-app-icon.jpg) | 1024 × 1024，按 SVG 等比光栅化，透明区域合成在 #101318 上 |
| [octact-mark.svg](../../assets/brand/octact-mark.svg) | 256 × 256 透明标志，深底版。与 [桌面副本](../../desktop/public/octact-mark.svg) 保持字节一致 |
| [octact-wordmark-dark.svg](../../assets/brand/octact-wordmark-dark.svg) | 深底横排字标，左标志、右 Octact，副标语「无界触达，跨域即行」 |
| [octact-wordmark-light.svg](../../assets/brand/octact-wordmark-light.svg) | 浅底横排字标，英文副标语。两版均使用无衬线，字重 700，字距 -0.03em |
| [octact-tray-template.svg](../../assets/brand/octact-tray-template.svg) | 32 × 32 模板，按栏背景设置 currentColor，缩至 16 px 使用 |
| [octact-tray-controlled.svg](../../assets/brand/octact-tray-controlled.svg) | 32 × 32 受控态，两点 #22D3EE，右下角 #F43F5E。暂停预览改用警告色与文字 |
| [octact-hero-banner.jpg](../../assets/brand/octact-hero-banner.jpg) | 1280 × 640，#101318 底，左侧标志和双语标语，右侧 Agent · MCP / CLI 指向三端 |

禁止拉伸、透视、渐变、光晕、径向照明、玻璃描边、具象章鱼或触手。避免低对比背景。珊瑚点专用于受控警示，必须配合文字和可操作的急停入口。详见[工作台规范](ui-style.md)与[离线原型](ui-prototype.html)。托盘图标和预览仅说明设计，独立系统托盘仍需原生宿主实现和实机验收。
