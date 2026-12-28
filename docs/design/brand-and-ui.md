# Octact 品牌规范 v2.0

**Borderless reach. Explicit trust.** 无界触达，跨域即行。

## 无界触达 · Borderless Reach

Octact 连接 Windows 和 Linux 节点。「破界之环」（Open Horizon O）以两道右上开放的圆弧构成字母 O。中心实点代表本机 Agent，开口处的实点代表远端。工作台明确显示本机和目标主机。

## 几何与配色

标志使用 128 × 128 基准坐标。以 (64, 64) 为圆心，两环均为 270°，开口 90°，端点为圆头。所有母版等比缩放，保留视图框内留白。

| 元素 | 几何 | 深底 | 浅底 |
| --- | --- | --- | --- |
| 外环 | `M 102 64 A 38 38 0 1 1 64 26`，线宽 11 | #F4F7FA | #111827 |
| 内环 | `M 84 64 A 20 20 0 1 1 64 44`，线宽 9 | #7C8B9E | #64748B |
| 本机核心 | 圆心 (64, 64)，半径 6.5 | #22D3EE | #0891B2 |
| 远端节点 | 圆心 (92, 36)，半径 10.5 | #22D3EE | #0891B2 |

小尺寸需做光学校正。侧栏 24 px 标志线宽为 13 和 10.5，两点半径为 7.5 和 11.5。16 px 使用时优先保证核心与开口可辨。

## 资产与用途

[资产目录](../../assets/brand/) 内文件名保持稳定。UI 版本与程序、协议版本独立。

| 文件 | 规格与用途 |
| --- | --- |
| [octact-icon.svg](../../assets/brand/octact-icon.svg) | 512 × 512 应用图标，#10141B 底板，1 px #232A36 边，圆角半径为边长的 22% |
| [octact-app-icon.jpg](../../assets/brand/octact-app-icon.jpg) | 1024 × 1024，按 SVG 等比光栅化，透明区域合成在 #101318 上 |
| [octact-mark.svg](../../assets/brand/octact-mark.svg) | 256 × 256 透明标志，深底版。与 [桌面副本](../../desktop/public/octact-mark.svg) 保持字节一致 |
| [octact-wordmark-dark.svg](../../assets/brand/octact-wordmark-dark.svg) | 深底横排字标，左标志、右 Octact，副标语「无界触达，跨域即行」 |
| [octact-wordmark-light.svg](../../assets/brand/octact-wordmark-light.svg) | 浅底横排字标，英文副标语。两版均使用无衬线，字重 700，字距 -0.03em |

禁止拉伸、透视、渐变或光晕。避免低对比背景。状态提示配合文字，不只依赖颜色。详见[工作台规范](ui-style.md)。
