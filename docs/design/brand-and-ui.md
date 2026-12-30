# Octact 品牌规范 v2.0

**Every machine, within your AI agent's reach.**

你的每一台电脑，皆在 AI Agent 触及之内。

## 标志与主标语

中英文主标语分别使用上方文案，在字标下方独立排版。字标本身只包含图形标志和 Octact 名称。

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
| [octact-icon.svg](../../assets/brand/octact-icon.svg) | 1024 × 1024，四周透明 64 px，896 px 底板，圆角半径 202 px，#10141B 底色与 #2A3444 内描边 |
| [octact-icon-small.svg](../../assets/brand/octact-icon-small.svg) | 16–40 px 光学版，约 4% 留白，加粗外环和双点，弱化内环 |
| [标准 PNG](../../assets/brand/octact-app-icon-1024.png) · [小尺寸 PNG](../../assets/brand/octact-app-icon-small-128.png) | 1024 和 128 px 无损 RGBA 母版，打包时按目标尺寸选择 |
| [octact.ico](../../assets/brand/octact.ico) | 应用和安装程序图标，16、20、24、32、40、48 px 为 32 位 DIB 加 AND 掩码，64、96、128、256 px 为 PNG |
| [空闲托盘](../../assets/brand/octact-tray-template.svg) · [被连接托盘](../../assets/brand/octact-tray-controlled.svg) | 省略内环，连接状态点与外环留透明间隔。Windows 使用四帧 ICO，Linux 使用 128 px PNG |
| [octact-mark.svg](../../assets/brand/octact-mark.svg) | 256 × 256 透明标志，深底版。与 [桌面副本](../../desktop/public/octact-mark.svg) 保持字节一致 |
| [octact-wordmark-dark.svg](../../assets/brand/octact-wordmark-dark.svg) · [octact-wordmark-light.svg](../../assets/brand/octact-wordmark-light.svg) | 352 × 128，分别用于深色和浅色背景。左侧为标志，右侧为 Octact，使用无衬线字体，字重 700，字距 -0.03em |
| [octact-social-preview.png](../../assets/brand/octact-social-preview.png) | 1280 × 640，供 GitHub 仓库社交分享预览使用 |

禁止拉伸、透视、渐变或光晕。避免低对比背景。状态提示配合文字，不只依赖颜色。详见[工作台规范](ui-style.md)。

## 重新生成图标

在独立 Python 环境安装 `resvg-py==0.2.6` 和 `Pillow==11.0.0`，从仓库根目录运行 `python -B packaging/brand/generate_icons.py`。脚本以 4 倍尺寸渲染 SVG，再用 Lanczos 缩小。将 SVG、PNG 和 ICO 一同提交。常规打包只用 Pillow 读取已入库的 PNG，安装程序直接使用 ICO。

Windows 图标组 1 用于应用。托盘文件中的 dark 和 light 指任务栏背景色。组 2、3 依次对应 `octact-tray-dark`、`octact-tray-dark-active`，组 4、5 对应 `octact-tray-light`、`octact-tray-light-active`。Linux 桌面包将同名 PNG 安装到 `/usr/lib/octact-desktop/`，应用图标安装到 `/usr/share/icons/hicolor/`。

## 客户端标识

[五个客户端图标](../../desktop/client-icons.md)仅用于识别兼容对象，归属各自权利人。列表、折叠项与弹层使用相同 PNG 原始字节，深浅主题均保持原色、原边界和比例。禁止重绘、加框、套底或在运行时下载。对外分发前应核实相应授权。
