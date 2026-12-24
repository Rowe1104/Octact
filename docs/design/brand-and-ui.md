# Octact 品牌资产规范（VI）

> 文档状态：v1.0 设计基线 · 视觉概念：**Deep-Sea Precision（深海精密美学）**

## 1. 品牌基因与定位

- **品牌名称**：`Octact`（`Octo` 章鱼 + `Tact` 触觉/接触 + `Act` 行动执行）
- **品牌标语**：
  - 英文：`One Node. Eight Arms. Reach Every OS.`
  - 中文：`一端起念，八触即达。`
- **视觉气质**：介于现代开发者基础设施（Linear / Raycast / Tailscale）与精密仪器控制台之间——克制、高对比、低噪点、零装饰性废话。

---

## 2. 标志与图标体系（Logo & Iconography）

所有矢量与光栅资产保存在 [assets/brand/](../../assets/brand/)：

| 资产文件 | 用途 | 视觉规范 |
| :--- | :--- | :--- |
| `octact-icon.svg` / `octact-app-icon.jpg` | macOS `.icns` / Windows `.ico` / Linux 桌面图标、应用商店与文档主徽标 | 深海渊黑圆角方形（22% 圆角比例）+ 微妙玻璃高光描边 + 对称 8 触电路章鱼神经徽标（青蓝到电光靛渐变） |
| `octact-mark.svg` | 界面左上角品牌徽标、Favicon、徽章、PPT | 纯几何双环中枢 + 左右对称 4+4 八触电路臂，透明底 |
| `octact-wordmark-dark.svg` / `octact-wordmark-light.svg` | README、官网顶栏、文档封面 | 左侧标志 + 右侧无衬线几何字标 `Octact`（字重 700，字距 `-0.03em`）+ 副标语 |
| `octact-tray-template.svg` | Windows 任务栏 / macOS 菜单栏常规态 | 32×32 单色线条模板（自动随系统深浅栏反转），16px 下仍清晰辨认八触轮廓 |
| `octact-tray-controlled.svg` | 正在被远端控制时的托盘提醒态 | 青靛微亮 + 右下角 **珊瑚红 `#F43F5E`** 高对比安全状态点 |
| `octact-hero-banner.jpg` | GitHub Social Preview（1280×640+）与 README 头图 | 深海径向网线 + 发光章鱼徽标 + Linux/macOS/Windows 三端悬浮节点连线 |

### 安全留白与禁用规范
- 标志四周最小安全留白不得小于中心圆环直径的 `1/2`。
- 禁止拉伸变形、禁止在低对比度杂色背景上无底板放置、禁止把 8 触改为卡通眼睛/拟人化表情。

---

## 3. 品牌与工作台

品牌图形保留青色 #22D3EE 至靛色 #6366F1 的识别色，受控点固定 #F43F5E。渐变和光效限品牌资产。工作台按 [ui-style](ui-style.md) 的中性背景、语义色、焦点与密度规范实现。布局与状态可打开[离线演示](ui-prototype.html)核对。托盘和系统集成为规划中。
