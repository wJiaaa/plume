# Issue #014：默认毛玻璃态下左侧边栏上下边缘与右侧顶栏横向标签左右边缘虚化全部丢失

- **序号**：`#014`
- **创建时间**：`2026-12-09 15:25`
- **优先级**：**P1**（视觉退化 / 回归缺陷：用户两张真机截图连续实锤，默认开启毛玻璃下左右两处核心滚动区域均呈生硬直角裁切）
- **状态**：`[x] 已修复并验收 PASS`（`ac407d5a`）
- **核验结论**：**已核实（100% 真回归）**——确由 `#005`/`#006` 性能修复提交 `a20e1ea8` 在移除 CPU `Element.Mask(LinearGradient)` 时，为避免在 `VibrancyHUD` 毛玻璃底上直接覆盖实色补丁造成色差白块，对全部 4 处落在毛玻璃外框上的边缘渐隐加了 `if vibrancy { 跳过 }` 短路逻辑所致。
- **用户实测证据**：
  - 截图 1（真机复现截图）：左侧边栏「聊天」滚动列表顶部与底部两个红箭头指向硬截断边缘，列表首尾项直接生硬切齐，原本平滑的上下边缘渐隐虚化完全消失。
  - 截图 2（真机复现截图）：右侧面板顶部横向标签栏（多个文档/轨迹/侧边聊天标签溢出）左右两侧两个红箭头指向硬截断边缘，最左标签文字直接被硬切劈半，原本平滑的左右边缘渐隐虚化完全消失。

---

## 一、全站 6 处原 `Element.Mask` 逐一清点（零遗漏排查）

提交 `a20e1ea8`（修复 `#005` CPU `clipMasker` 30fps 卡顿与 `#006` 侧栏 500% CPU）共移除了全站 6 处生产 `Element.Mask(LinearGradient)`，逐一核对现状如下：

| 编号 | 位置 | 底色类型 | `a20e1ea8` 当前处理方式 | 现状 |
|---|---|---|---|---|
| 1 | 中栏主对话流上下渐隐 `internal/app/chat/transcript/chat_transcript.go:236` → `cards/entry.go:65` | 不透明 `p.Shell` | 纯 GPU `FillGradient(p.Shell)` | **正常保留**（截图可见中栏顶部渐隐柔和） |
| 2 | 子代理详情滚动底部渐隐 `internal/app/shell/builtin/collab/subagents/panel_detail.go:121` | 不透明 `pal.Card` | 纯 GPU `FillGradient(pal.Card)` | **正常保留** |
| 3 | 左侧边栏滚动列表**顶部 & 底部**渐隐 `internal/app/sidebar/rail/sidebar.go:281-296` | 默认开启 `VibrancyHUD` 毛玻璃 | `opaqueFade()` 判 `vibrantOuter.Get() == true` 返回 `false` 直接隐藏 | **回归丢失（截图 1 实锤）** |
| 4 | 左侧边栏 **L1 / L2 吸顶槽顶缘**渐隐 `internal/app/sidebar/rail/sidebar.go:346, 350` | 默认开启 `VibrancyHUD` 毛玻璃 | 同上，复用 `paintFade` 在毛玻璃态直接隐藏 | **回归丢失** |
| 5 | 左侧边栏滚动区原 `Mask` 挂点 `internal/app/sidebar/rail/sidebar_shell.go:85-179` | 默认开启 `VibrancyHUD` 毛玻璃 | 改为纯硬件 `ClipInset` 无羽化 | **回归丢失（与第 3/4 项同根）** |
| 6 | 右侧面板顶栏**横向标签条左/右边缘**渐隐 `internal/app/panel/frame/panel_header_tabs.go:75-108` | 默认开启 `VibrancyHUD` 毛玻璃（非卡内顶栏 `inCardHeader == false`） | `fadeMemo` 判 `!inCardHeader && vibrancy.Get()` 直接返回 `[2]float32{}` | **回归丢失（截图 2 实锤）** |

> **关键补充**：Plume 缺省偏好 `VibrancyEnabled() == true`（`internal/app/state/prefs/preferences.go:119-120`），因此绝大多数用户默认全部命中上述第 3–6 项缺失分支；仅当用户手动关闭毛玻璃或在窄窗浮层抽屉/卡内顶栏（不透明底）下才看得到渐隐。

---

## 二、精确源码根因

1. **左侧边栏上下边缘与 L1/L2 吸顶边缘（`internal/app/sidebar/rail/sidebar.go:281-296, 346-350`）**：
   ```go
   opaqueFade := func() bool {
       return stickyBg.IsSet() && stickyBg.A > 0 && (vibrantOuter == nil || !vibrantOuter.Get())
   }
   ...
   paintFade := func(key string, posAttr s.Attr, hSig *ui.Signal[float32], z int, grad ui.LinearGradient) {
       ui.Show(func() bool { return opaqueFade() && hSig.Get() > 0.5 }, func() { ... })
   }
   ```
   当 `vibrantOuter.Get() == true` 时，`sidebar-scroll-fade-top`、`sidebar-scroll-fade-bot`、`sidebar-sticky-l2-fade`、`sidebar-sticky-outer-fade` 四个渐隐条被彻底跳过。

2. **右侧顶栏横向标签条左右边缘（`internal/app/panel/frame/panel_header_tabs.go:86-102`）**：
   ```go
   fadeMemo := ui.NewMemo(func() [2]float32 {
       if !inCardHeader && vibrancy != nil && vibrancy.Get() {
           return [2]float32{}
       }
       ...
   })
   ```
   在默认毛玻璃顶栏（`!inCardHeader && vibrancy.Get()`）下直接清零左右渐隐宽度，导致 `layout.HorizontalEdgeFade("panel-tabs-edge", ...)` 不绘制任何渐隐。

3. **为什么不能回退到 `Element.Mask(LinearGradient)`**：
   经源码核查 `mygo@v1.0.0-beta.8/internal/gpu/gpu.go:466-467`：
   ```go
   c.masks = top.masks || shape.Masks()
   c.masked = c.moved || c.masks || b.cuts[i] || b.encloses[i] && (top.masked || c.radii != [4]float32{})
   ```
   `beta.8` 下任意 `Element.Mask(LinearGradient)` 仍会触发 `c.masked = true` → CPU 8 核软件光栅 `raster.(*clipMasker)` + Metal `r.waitLast()` 管线阻塞，将立即导致 `#005`（30fps 拖拽卡顿）和 `#006`（侧栏展开 500%+ CPU）全面回归，且会被 AST 门禁 `TestNoProductionMaskLinearGradient` 拦截。

---

## 三、修复红线与纯 GPU 实现方案（严禁回归 `#001` / `#005` / `#006`）

### 核心工程约束（四条不可违背）
1. **严格零 `Element.Mask` / 零 CPU `clipMasker` / 零 Metal `waitLast()`**：所有方案必须 100% 走纯 GPU 管线，保持 `TestNoProductionMaskLinearGradient` 全绿、真机 `sample` `clipMasker == 0`，拖拽与滚动 60/120fps 零退化；
2. **严格零 `#001` 水平白切 / 色差硬块**：在开启 `VibrancyHUD` 毛玻璃时，渐隐区域绝不可在窗口上形成生硬的白色/灰色色块边界（尤其是深色主题及彩色壁纸透出背景时）；
3. **不阻断点击、滚轮与悬停**：所有边缘虚化层必须 `IgnoreInput(true)`，不吃掉首末会话行与边缘标签芯片的点击/关闭/悬停事件；
4. **全站一致性排查**：除左侧边栏上下/吸顶与右侧顶栏横向标签左右外，顺带复查全仓其他毛玻璃容器（如导航胶囊区、工作区头部等）是否存在同类被 `vibrancy` 跳过的横向/纵向滚动硬切。

### 候选纯 GPU 技术方案（实现时按视觉真机效果择优落地）

- **方案 A（首选：纯 GPU 真 Alpha 柔化，毛玻璃零色差、零叠白）**：
  - 思路：模仿仓库已有纯 GPU 零 `clipMasker` 标杆 `internal/app/state/anim/motion_scroll_text.go:16-49`（`plumeEdgeFadeTextShader` + `p.ShaderFill`）或利用 MyGo `ui/shader` 纯 GPU 片段着色器，对**滚动视口边缘区域内的元素内容自身**执行逐像素/逐项纯 GPU Alpha 衰减，而不往底层 `NSVisualEffectView` 上叠盖任何不透明背景矩形：
    1. **右侧顶栏横向标签条（`panel_header_tabs`）**：横向芯片数量少、高度固定 `26px`。可依据每个芯片相对 `panel-tabs-scroll` 左右视口边界的重叠区间，为越界标签芯片叠加纯 GPU `ShaderFill`（字形/图标按视口 `x` 坐标在 `[0, fadeW]` 与 `[viewW-fadeW, viewW]` 做平滑 `smoothstep` alpha 淡出）+ 芯片圆角底色按同比例梯度渐变；芯片完全位于安全区时零额外 shader 开销，越界时 100% 真实透出底层毛玻璃，**零白块、零色差、零 `clipMasker`**。
    2. **左侧边栏上下边缘与 L1/L2 吸顶边缘（`sidebar.go` / `sidebar_shell.go`）**：
       - **首选组合（若 `mygo/ui/shader` 可覆盖或行级纯 GPU 透明衰减平滑无闪烁）**：结合列表项相对可视顶底边（含 `sticky.TopClear`）的距离，对跨越顶部/底部虚化带的 1–2 个边缘项应用纯 GPU 逐像素 `ShaderFill` / 行级平滑渐隐，彻底不叠背景色层；
       - **备选纯 GPU 融合渐隐（若行内含复杂多图标/彩色徽章难以逐像素 `ShaderFill` 全覆盖）**：在确认彩色壁纸透出下无肉眼可见色块断层的前提下，使用 **与 `p.WindowOuterColor(true)` 精准同色相的极柔多段 ease-out 渐变条**（仅在确实存在滚动溢出 `TopFade > 0.5` / `BotFade > 0.5` / `leftPx > 0.5` / `rightPx > 0.5` 时按需显现，端点 alpha 与实际 `NSVisualEffectView` + `WindowTint` 合成视觉曲线精调，并避开侧栏收起动画期以防回归 `#001`）。
  - **决策判据**：必须在真机 macOS（开启 `VibrancyHUD`、窗口背后放置**高对比度彩色/深浅混合壁纸**，避免纯白桌面掩盖色差）下截取 **浅色+毛玻璃 / 深色+毛玻璃 / 浅色+实底 / 深色+实底** 四组合真实 Retina 帧对比验证：
    - 边缘文字/图标/胶囊底色均呈丝滑羽化淡出，无生硬半截切字；
    - 渐隐条末端与相邻未滚动背景区肉眼 0 接缝、0 白切条、0 灰暗条；
    - 侧栏展开/收起动画全程无 `#001` 水平色差断层。

---

## 四、验收标准

- [x] **左侧边栏上下虚化**：新增 L2 原子包 `internal/ui/atoms/edgefade`（纯 GPU `ui.ElementEffect` + `ColorEffect` 真 Alpha 边缘柔化着色器）并接入 `sidebar_shell.go`；开启与关闭 `VibrancyHUD` 的浅/深 4 组合下上下边缘平滑渐隐、滚至首尾自动收起释放离屏层。
- [x] **左侧边栏 L1/L2 吸顶槽顶缘虚化**：`sidebar.go` 移除实色 `opaqueFade`/`paintFade` 补丁，改由 `edgefade` 真 Alpha 柔化驱动 `sidebar-sticky-slot` 与 `sidebar-sticky-l2-clip`，顶推过渡柔和无硬切。
- [x] **右侧顶栏横向标签左右虚化 & 顺查补齐**：`panel_header.go` / `panel_header_tabs.go` 移除毛玻璃短路改接 `edgefade.Attach`（左右上限 `20px`），并顺查补齐 3 处毛玻璃插件侧栏滚动列表（`ops/ssh/left_hosts.go`、`vcs/pullrequests/page_list.go`、`pluginsurface/render_sidebar.go`）。
- [x] **性能与防回归红线**：
  - `TestNoProductionMaskLinearGradient`、`TestVibrancyEdgeFadesSidebarAndPanelTabsAllModes` 4/4、`TestSidebarToggleVibrancyNoWhiteClipAndSmoothSlide` 4/4 与全量 `make check`（56s）、`-race` 全部 **PASS**；
  - 真机默认毛玻璃并发 4 路高频驱动（侧栏滚动 + 侧栏收起/展开动画 + 顶栏标签横滚 + 长对话流滚动）Metal `sample` 2 轮并集实测：**`raster.(*clipMasker) == 0`、`waitLast == 0`、`syncAtlas == 0`**，CPU 均值 **`22.2%`** / 峰值 **`28.6%`**；
  - 浅/深双主题 × 毛玻璃开/关 4 组合高对比背景实机 Retina 截图核验零硬切、零叠白、零 `#001` 水平白切，边缘渐隐带点击与悬停穿透实测 4/4 **PASS**。

---

## 五、验收记录（`2026-12-09 16:35`）

- **关联提交**：`ac407d5a`
- **关键落位**：新增 `internal/ui/atoms/edgefade`（纯 GPU `ColorEffect` 真 Alpha 柔化）并更新 `sidebar_shell.go`、`sidebar.go`、`panel_header.go`、`panel_header_tabs.go`、`ops/ssh/left_hosts.go`、`vcs/pullrequests/page_list.go`、`pluginsurface/render_sidebar.go` 与 `scripts/ci/lib/check_imports.py`。
- **120FPS 性能复测**：`SuperLongContextScroll120FPS avg=0.15ms p95=0.29ms max=0.60ms`、`HeavyHighResImagesScroll120FPS avg=0.14ms p95=0.30ms max=1.70ms`、`HeavyContextAndImagesDragResize120FPS avg=0.93ms p95=4.82ms max=10.23ms`。
