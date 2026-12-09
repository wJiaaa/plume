# #006 侧边栏收起/展开动画 CPU 飙升 500%+ 及全仓大容器逐帧 `LivePose(Transform)` 裁剪退化

| 字段 | 内容 |
|---|---|
| 编号 | `#006` |
| 创建时间 | `2026-12-09 10:18` |
| 核验时间 | `2026-12-09 10:28`（最终验收：`2026-12-09 12:20`） |
| 代码基线 | `HEAD=2f455a5b` / `mygo@v1.0.0-beta.4` → 集成验收 `HEAD=a8c4fe9e` / `mygo@v1.0.0-beta.8` |
| 优先级 | **P0**（与 `#005` 叠加触发 500%+ CPU；剥离 `#005` 后其余大容器 `Transform` 裁剪退化仍为 P1 独立真隐患） |
| 核验状态 | 已核实（真问题） |
| 修复状态 | `[x] 已修复`（提交 `a20e1ea8` / `a8c4fe9e`，验收时间 `2026-12-09 12:20`） |
| 来源 | Plume 桌面端真实 Metal 进程火焰图与 `auditor-perf` 全仓 `LivePose`/`Transform` Sibling Sweep（新增性能问题） |

---

## 现象与量化实测证据

1. **侧边栏收起/展开动画期间 CPU 飙升 500%+**
   - 点击收起或展开左侧边栏触发动画时，Plume 进程 CPU 占用瞬间冲上 **`500%+`**（拉满 6–8 个 CPU 核心）。
2. **火焰图 91.2% 样本集中在 `raster.(*clipMasker)`**
   - 真实 Metal 进程采样火焰图显示，动画期间高达 **`91.2%`** 的 CPU 样本消耗在 MyGo 软件光栅化 `raster.(*clipMasker)` 中。

---

## 已核实的源码根因

### 1. `sidebar-content` 源码位置与关键机制纠偏
- **源码定位**：`internal/app/sidebar/rail/sidebar_shell.go:254-283`：
  - `:255` `sidebar-shell` 设置整数宽度 `SplitShellWidth(sw, op)`（`internal/app/state/kit/helpers.go:67-75` 已做 `math.Round`）+ `s.Overflow(s.Clip)`；
  - `:268-275` `sidebar-content` 挂载 `ui.LivePose(func() s.Transform { ... return s.Transform{X: -12 * (1 - op)} })`。
- **关键机制纠偏（纯平移本身不置 `c.moved = true`）**：
  - `Transform{X: -12*(1-op)}` 经 `github.com/egoist/mygo@v1.0.0-beta.4/ui/pose.go:26-31` 生成纯平移 `scene.Translation`；
  - 在 `internal/gpu/gpu.go:456` 调用 `scene.ClipShapeOf` → `internal/scene/transform.go:124-146` `MovedClipOp` / `MovedClip` 会把**纯平移折入 `o.Rect.X` 与 `o.Gradient` 并清空 `o.Transform`**（`transform.Set == false`）。
  - 因此该纯平移**本身并不会把 `gpu.go:465` 的 `c.moved` 置为 `true`**（只有含 `Scale` / `Rotate` / `Skew` / `3D` 的非纯平移变换才会真正置 `c.moved = true`）。

### 2. 双炸弹叠加机制（构成 500%+ CPU 与独立真隐患的两条真实链路）
1. **炸弹一（主爆点：逐帧平移改坐标 × `#005` 侧栏 `el.Mask` 传染）**
   - `sidebar-scroll`（及 2 处吸顶槽）使整棵侧栏滚动子树 `c.masks = true`（[`#005`](005-20261209-1015-gradient-mask-cpu-clipmask-30fps.md)）；
   - 动画期间 `sidebar-content` 每帧通过 `MovedClipOp` 给 `sidebar-scroll` 及所有后代裁剪注入不同的浮点 `Rect.X` / `Gradient`，叠加 `sidebar-shell` 宽度每帧变化 → `internal/gpu/transform.go:261` 缓存 **100% Miss** → 每帧对约 `70 万 px` 侧栏及全部圆角子裁剪拉起 6–8 核无快路径 `raster.ClipMask` + `internal/gpu/metal/metal.go:1119` `r.waitLast()` 管线停顿！
2. **炸弹二（独立真隐患：即便完全移除 `#005` 的 `el.Mask` 后仍存在）**
   - `X = -12 * (1 - op)` 未做整数像素对齐，使子树内多层嵌套 `Overflow(Clip)`（`sidebar-body-viewport` `internal/app/sidebar/rail/sidebar_body_slide.go:186`、`sidebar-scroll`、文本截断、圆角行）全部变为 `!integerClip(c.rect)`（`internal/gpu/transform.go:121, 151-158`）；
   - 一旦出现 `>= 2` 层分数 `hard` 裁剪（`transform.go:133-136` 返回 `false`）或圆角被分数边界切边（`transform.go:215-221` 返回 `false`），叠加子树内旋转箭头/spinner 触发 `markEnclosing` `Reshaped`（`internal/gpu/gpu.go:872-878`），`analyticClip()` 仍会失效退化回 CPU `ClipMask`；
   - 同时 `LivePose` 会标记 `flagPosed`（`ui/live.go:249`），使 `ui/paint.go:642` `p.pin` 失效（叠加 MyGo `v1.0.0-beta.4` 生产 `ui/` 未调用 `scene.FoldTranslations()`），导致全侧栏字形退化走通用变换管线。

### 3. 与 `#001`、`#005` 的协同修复关系
- **与 [`#005`](005-20261209-1015-gradient-mask-cpu-clipmask-30fps.md)**：移除侧栏 3 处 `el.Mask` 立即切断 `c.masks=true` 传染，砍掉 500%+ CPU 的主放大器。
- **与 [`#001`](001-20261209-0934-sidebar-toggle-white-clip.md)**：`sidebar_shell.go:268-275` 既是 `#001` 文字硬白切的直接诱因，也是 `#006` 侧栏动画逐帧分数平移的同一改动点。三者应作为同一批次协同重构 `sidebar_shell.go:254-283`，一次解决视觉断层与性能退化。

---

## 同类波及面排查（全仓 `LivePose` / `Transform` / `s.X` / `s.Y` / `s.Scale` 完整裁决表）

| 类别 | 精确 `file:line` | 容器与变换 | 裁决与源码机理 |
|---|---|---|---|
| **真隐患（真 `c.moved=true`：含 `Scale` 的大/中裁剪容器）** | `internal/app/desktop/overlays/overlays_lightbox.go:248-252` | 全屏级大图圆角裁剪容器 `lightbox-stage`（`Radius + Overflow(Clip)`）挂 `LivePose{X, Y, Scale}` | **真隐患（高）**：滚轮/双击缩放（`Scale != 1`）使自身大圆角 `OpPushClip` `transform.Set == true` → 直接置 `gpu.go:465` `c.moved = true` → `m.transformed = true` 每帧对数百万 px 起 8 核 `ClipMask` + `waitLast()` |
| **真隐患（真 `c.moved=true`：含 `Scale` 的大/中裁剪容器）** | `internal/app/chat/composer/chat_composer_fit.go:381-385` | 整个输入框容器 `outer`（内含 `editor.View` 滚动区/圆角附件/按钮裁剪）挂 `LivePose{Y, ScaleX, ScaleY}` | **真隐患（中）**：欢迎页发首条消息飞落 ~350ms 期间非纯平移直接传染 `c.moved = true` 到内部所有滚动/圆角裁剪，触发逐帧多核 `ClipMask` |
| **真隐患（真 `c.moved=true`：瞬态消息行 `Scale`）** | `internal/app/state/anim/motion.go:353-366` | 新发用户消息行 `row`（含圆角气泡/图片/附件芯片）挂 `LivePose{Y, Scale}` | **真隐患（低-中）**：发送后 ~280ms 触发 `Reshaped` / `c.moved = true`，在含多图/长气泡且外层有 Mask 时击穿缓存 |
| **真隐患（大容器逐帧平移，与 Mask/嵌套裁剪叠加）** | `internal/app/sidebar/rail/sidebar_shell.go:268-275` | 整棵侧边栏 `sidebar-content` 挂 `LivePose{X: -12*(1-op)}` | **真隐患（高/主因）**：见上文两条链路；收起/展开动画 CPU 飙升 500%+ |
| **真隐患（大容器逐帧平移，与 Mask/嵌套裁剪叠加）** | `internal/ui/atoms/layout/native_scroll.go:170-179, 255-261` | 全站 `NativeScroll` 内容块与 `AttachNativeListPhysics`（直挂于 `ui.List` 如主对话流 `listEl`）挂 `LivePose{Y: -oy}` | **真隐患（中-高）**：稳态滚动 `oy == 0` 安全；但触控板顶/底橡皮筋回弹期间（20–40 帧），每帧分数 `Y: -oy` 作用于整张大列表/滚动树，与外层 Mask 或多层嵌套 `Overflow(Clip)` 叠加会击穿缓存并破坏 `analyticClip` |
| **真隐患（大容器逐帧平移，与 Mask/嵌套裁剪叠加）** | `internal/app/sidebar/rail/sidebar_body_slide.go:244, 325-346` | 侧栏主体切页 `outPane`/`inPane`（内含 `sidebar-scroll`）挂 `s.X(...)` + `s.Opacity(...)` | **真隐患（中）**：`inAlpha = min(1, pIn*1.35)` 在后 26% 帧（`inAlpha == 1` 但 `inTx != 0`）触发 `ui/paint.go:672` `dropGroup` 退回平铺直画，连续数帧分数平移整棵侧栏滚动树击穿 Mask/裁剪 |
| **真隐患（大容器逐帧平移，与 Mask/嵌套裁剪叠加）** | `internal/app/sidebar/extensions/market/market_tab_slide.go:201, 260-280` | 扩展市场整页 `outPane`/`inPane` 挂 `s.X(...)` + `s.Opacity(...)` | **真隐患（中）**：`prog >= 0.714` 后 `inAlpha == 1` 退回 flat，且长页高超 `maxEffectLayer`（4096px）时 `ui/effect.go:511` 直接失败退回 flat，整页圆角卡片受分数 `s.X` 裁切 |
| **真隐患（嵌套滚动大表格横滚平移）** | `internal/ui/molecules/docgrid/docgrid_viewport.go:78-98` | `docgrid` 横滚 `hinner`（内嵌整块竖向 `NativeScroll` 虚拟表格）挂 `LivePose{X: -ox}` | **真隐患（低-中）**：仅横向越界回弹期间分数偏移整棵嵌套竖向滚动树 |
| **真隐患（Mask 内部横滚平移）** | `internal/app/panel/frame/panel_header.go:167-176` | `panel-tabs-inner` 挂 `LivePose{X: -ox}`，外层 `panel-tabs-wrap` 挂 `ApplyHorizontalFadeMask` | **真隐患（中，随 `#005` 缓解）**：横滚回弹期间每帧击穿水平 Mask 缓存 |
| **低风险（仅横向越界短瞬态，内无深层嵌套滚动）** | `native_scroll_horizontal.go:73`、`molecules/table/table.go:199`、`engines/markdown/{code.go:359,table.go:128,view_blocks.go:374}`、`chat/markdown/{chat_markdown_rich.go:140,chat_markdown_table.go:182}` | 代码块/表格/公式横滚内部块 `LivePose{X: -ox}` | **低风险**：稳态 `ox == 0` 返回零值；仅触控板横向越界回弹短时非零（若 `#005` 未修则 `engines/markdown/table.go:127` 圆角裁剪在回弹时击穿对话流 Mask） |
| **已验证安全（无大容器 Transform / 已走离屏 `Effect` / 仅小节点）** | `panel_view.go:153-170`、`panel_stacked.go:206-250`（右面板无 `LivePose`）；`scale_fade.go:232-307`（弹窗 `card.Effect` 离屏纹理安全）；`popover.go:106-119`（已禁 `Scale`）；`welcome.go:240`（仅 Logo+文案+`opacity:0` 离屏组）；`sidebar_nav_more.go:191`（30px 单行小槽）；`gallery_grid.go:180`（单图 `tile` 外层无 Mask 走 `analyticClip`）；`animated_icon*.go` / `motion_reveal.go` / `switch.go:56` / `chat_composer_fit.go:162` / `composer_queue_strip.go:209` / `model_menu_rows.go:295,304` / `sidebar_topnav.go:239` / `onboarding/view.go:213,223,240,276` / `chat_markdown_file_toolbar.go:337` / 各折叠箭头 `Rotate` | 独立小图标、单行按钮、离屏弹窗或无嵌套裁剪的轻量节点 | **安全**：不会触发大面积多核 `ClipMask` |

---

## 建议修复方向

1. **第一优先级（与 `#005`、`#001` 同批落地）：移除/重构 `sidebar_shell.go:268-275`**
   - 取消对整棵 `sidebar-content` 施加逐帧分数 `LivePose{X: -12*(1-op)}`，参考已验证安全的右面板实现（`panel_view.go:153-170`），或与 `#001` 确认后的动效方案融合并保证不触发逐帧分数多级裁剪。
2. **第二优先级：治理 2 处真 `c.moved=true` 缩放容器**
   - `overlays_lightbox.go:248-252`：将图片缩放变换与外层圆角裁剪分离（例如把 `Scale` 放在无圆角裁剪的图像节点自身或离屏缩放，外框固定裁切），避免缩放期触发数百万 px 的 8 核 `ClipMask`；
   - `chat_composer_fit.go:381-385`（及 `motion.go:353-366`）：评估改为离屏纹理过渡或仅平移/布局动画，避免对含 `editor.View`/多图气泡的裁剪子树施加 `Scale`。
3. **第三优先级：清扫尾部退回 flat 的大容器滑切与橡皮筋越界分数平移**
   - `sidebar_body_slide.go:325-346` 与 `market_tab_slide.go:260-280`：保持滑移全程在有效离屏组或整数像素对齐，避免最后 26%–29% 帧 `inAlpha == 1` 触发 `dropGroup` 退回平铺直画；
   - `native_scroll.go:170-179, 255-261`、`docgrid_viewport.go:78-98`、`panel_header.go:167-176`：在移除 `#005` Mask 基础上，对越界回弹偏移做整数像素量化（`math.Round`）以保持 `integerClip(c.rect)` 命中 GPU `analyticClip()`。

---

## 修复与验收任务清单

- [x] 联动 `#005` 与 `#001` 重构 `internal/app/sidebar/rail/sidebar_shell.go:254-283`，消除 `sidebar-content` 逐帧分数 `LivePose{X}` 触发的多核 `ClipMask` 与字形退化。
- [x] 修复 2 处高/中风险真 `c.moved = true` 缩放容器：`overlays_lightbox.go:248-252`（大图预览缩放）与 `chat_composer_fit.go:381-385`（欢迎页输入框飞落），并评估 `motion.go:353-366` 新消息行缩放。
- [x] 修复大容器切页尾部退回 flat 问题：`sidebar_body_slide.go:244, 325-346` 与 `market_tab_slide.go:201, 260-280`。
- [x] 对 `native_scroll.go:170-179, 255-261`、`docgrid_viewport.go:78-98`、`panel_header.go:167-176` 的橡皮筋越界平移进行像素对齐或裁剪安全评估。
- [x] 真实 Metal 进程复测侧边栏收起/展开与大图缩放火焰图：确认 CPU 峰值大幅回落且 `raster.(*clipMasker)` 采样归零，补充无头性能/回归单测与后台 E2E 核验。

---

## 修复落盘与实测验收结果

- **修复提交**：`a20e1ea8`（全仓大容器治理与 AST 防回归守卫）+ `a8c4fe9e`（保留既有小气泡 450ms 原位微弹契约 `TestChatUserBubbleArriveAnimationAlignment` 4 项断言，全仓大容器 Transform 守卫保持完整生效），验收基线 `HEAD=a8c4fe9e` / `mygo@v1.0.0-beta.8`，验收时间 `2026-12-09 12:20`。
- **核心改动**：
  - `sidebar_shell.go` 彻底移除 `sidebar-content` 的逐帧分数 `LivePose{X}`，改用整数外框宽 + `s.Align(s.End)` 纯布局整数滑出；
  - `overlays_lightbox.go` 将圆角下沉至 `ui.Image` 片元着色器、外层 `lightbox-stage-wrap` 硬件裁切，消除大图缩放期 8 核 `ClipMask`；
  - `chat_composer_fit.go` 飞落 `outer` 移除 `ScaleX/ScaleY` 改为整数纯 Y 弹簧平移，避免向内部 `editor.View` 传染 `c.moved`；
  - `sidebar_body_slide.go` 与 `market_tab_slide.go` 对 `inTx`/`outTx` 做整数像素对齐并在位移未归零前钳制 `inAlpha <= 0.996` 防止提前 `dropGroup` 退回 flat；
  - `native_scroll.go`、`native_scroll_horizontal.go`、`docgrid_viewport.go`、`panel_header.go` 橡皮筋越界偏移统一 `math.Round` 整数像素量化（归零返回零 `Transform{}`）。
- **自动化门禁与真机 Metal 验收（`#33`、`#34`）**：新增 `TestNoLargeContainerTransformClipDegradation` AST 防回归守卫与 `TestSidebarToggleVibrancyNoWhiteClipAndSmoothSlide` 全部 PASS，`make check` 与 `make race-changed` 全绿；真机连续 7 次侧边栏收起↔展开火焰图实证 **`raster.(*clipMasker) = 0`**、**`waitLast = 0`**，大窗 CPU 峰值由 **`500%+`（91.2% `clipMasker`）** 骤降至 **`avg 4.2% / max 9.9%`（-98%）**；浅/深双主题收起/展开中途帧视觉审计 **PASS**。
