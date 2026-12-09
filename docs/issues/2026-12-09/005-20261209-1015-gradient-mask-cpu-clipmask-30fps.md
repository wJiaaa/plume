# #005 全站 6 处 `el.Mask(LinearGradient)` 触发 CPU 软件 `ClipMask` 与 Metal 管线停顿致 30fps 卡顿

| 字段 | 内容 |
|---|---|
| 编号 | `#005` |
| 创建时间 | `2026-12-09 10:15` |
| 核验时间 | `2026-12-09 10:28`（最终验收：`2026-12-09 12:20`） |
| 代码基线 | `HEAD=2f455a5b` / `mygo@v1.0.0-beta.4` → 集成验收 `HEAD=a8c4fe9e` / `mygo@v1.0.0-beta.8` |
| 优先级 | **P0** |
| 核验状态 | 已核实（真问题） |
| 修复状态 | `[x] 已修复`（提交 `a20e1ea8` / `a8c4fe9e`，验收时间 `2026-12-09 12:20`） |
| 来源 | Plume 桌面端真实 Metal 进程性能采帧/火焰图与 `auditor-perf` 源码核验（新增性能问题） |

---

## 现象与量化实测证据

1. **拖拽分栏调整器跌至 30fps 严重卡顿**
   - 拖拽 `panel-resizer` 调整主对话区与右侧面板宽度时，真实 Metal 进程采帧仅 **`30.3 FPS`**，帧耗时 **`avg 33.0ms`** / **`p95 61.2ms`** / **`max 136.4ms`**（远超 60Hz `16.67ms` 预算，最坏单帧卡顿超 8 帧）。
2. **中栏与侧栏稳态滚动 74%–84% CPU 耗在软件光栅化**
   - 中栏主对话流与左侧边栏滚动时，CPU 火焰图显示 **`74%–84%`** 的 CPU 采样时间耗在 MyGo 内部 CPU 软件光栅化 `raster.(*clipMasker)` 中。
3. **侧边栏收起/展开动画 500%+ CPU 主放大器（关联 `#006`）**
   - 在侧边栏收起/展开动画期间，侧栏 3 处 `el.Mask` 与 `sidebar-content` 逐帧平移叠加导致 CPU 飙升 **`500%+`**，其中 **`91.2%`** CPU 样本耗在 `raster.(*clipMasker)`（详见 [`#006`](006-20261209-1018-sidebar-toggle-500pct-cpu-transform-clip.md)）。

### 实测基线与渲染路径 A/B 对照表

> 说明：下表 A 组为 `HEAD=2f455a5b`（`mygo@v1.0.0-beta.4`）真实 Metal 进程实测基线；B 组为集成完成 `HEAD=a8c4fe9e`（`mygo@v1.0.0-beta.8`，全站 6 处 `el.Mask` 清零）后的同机真实 Metal 进程实测结果（`1322×923` Retina `2644×1846` + `VibrancyHUD`，`sample <pid> 3 1`）。

| 场景 | A 组（现状：`el.Mask(LinearGradient)` 启用，实测） | B 组（修复后真机实测：`HEAD=a8c4fe9e`） | 核心差异机理 |
|---|---|---|---|
| 拖拽 `panel-resizer`（100 步） | **`30.3 FPS`** / **`avg 33.0ms`** / **`p95 61.2ms`** / **`max 136.4ms`**（`~8,740` 样本 99% 在 `clipMasker`） | 紧连续：**`78.3 FPS`**（`avg 12.77ms / p95 20.02ms / max 21.74ms`）；60Hz：**`avg 10.09ms / p95 15.20ms / max 16.23ms`**（`0/100 > 16.67ms`），`clipMasker = 0` / `waitLast = 0` | 移除 `el.Mask` 后全程走 GPU `analyticClip()`，0 缓存击穿、0 8核软件光栅化、0 Metal `waitLast()` 阻塞（max **-84.1%**、FPS **2.58×**） |
| 中栏对话流 / 侧边栏滚动（60Hz） | **`74%–84%` CPU** 耗在 `raster.(*clipMasker)`（中栏 `326` 样本 `max 27.84ms`；侧栏 `186` 样本） | 中栏 180 步：**`avg 1.52ms / p95 4.59ms / max 8.84ms`**（`0/180 > 16.67ms`）；侧栏 160 步：**`avg 1.10ms / p95 3.52ms / max 16.00ms`**（`0/160 > 16.67ms`）；`clipMasker` 均为 **`0`** | 全站不再触发 `c.masks=true` 传染，纯 GPU 渐变叠加条 + 侧栏硬件整数 `ClipInset` 零软件光栅化 |
| 侧边栏收起/展开动画（联动 `#006`） | **`500%+` CPU**，**`91.2%`** 样本在 `raster.(*clipMasker)` | 连续 7 次收起↔展开大窗 CPU **`avg 4.2% / max 9.9%`**，`clipMasker = 0` / `waitLast = 0` | 移除侧栏 3 处 `el.Mask` 并协同 [`#006`](006-20261209-1018-sidebar-toggle-500pct-cpu-transform-clip.md) 消除逐帧分数平移，CPU 尖峰 **-98%** |

---

## 已核实的源码根因

### 1. MyGo `v1.0.0-beta.4` 底层精确链路
1. **Shader 不求值 Mask，且 `c.masks` 向整棵子树无条件传染**
   - `github.com/egoist/mygo@v1.0.0-beta.4/internal/gpu/gpu.go:440-445`：`moved, masks bool` 注释明确指出 `masks` 代表本 clip 或祖先带有渐变/图片遮罩（`scene.ClipShape.Masks`），`which the shaders don't evaluate`。
   - `internal/gpu/gpu.go:455-467`（`pushed`）：
     - `:456` 提取 `scene.ClipShapeOf(op, s.Stops)`；
     - `:465` `c.moved = top.moved || transform.Set`；
     - `:466` `c.masks = top.masks || shape.Masks()` **向整棵后代所有 `OpPushClip` 无条件传染**；
     - `:467` `c.masked = c.moved || c.masks || b.cuts[i] || b.encloses[i] && (top.masked || c.radii != [4]float32{})`。
2. **绕过纯 GPU 解析裁切，滚动/拖拽必然 100% Cache Miss**
   - `internal/gpu/transform.go:60-65`：`analyticClip()` 纯 GPU 解析裁切快路径要求 `if !c.moved && !c.masks`，被 `c.masks == true` 直接绕过。
   - `internal/gpu/transform.go:76-95`：仅「无圆角且无 mask」的直角子 clip 可复用父级 `parent.maskTexture`（`:80` `c.shape.Radii == [4]float32{} && !c.shape.Masks()`）；**凡滚过视口内的圆角子裁剪（消息气泡、工具卡、代码块、圆角行、Tab 芯片等）全部落入 `:94` `b.clipTexture(c, b.clipShapes)` 生成独立 mask**。
   - `internal/gpu/transform.go:248-285`（`clipTexture`）：`:261` 缓存命中要求 `area.In(m.area)` 且整条祖先 `shapes` 切片 `a.Same(&b)` 完全相等（`internal/scene/transform.go:57-61` 逐字段比较 `Rect` / `Radii` / `Transform` / `Gradient` / `Stops`）。
   - **彻底推翻 Plume 现有注释假设**：`internal/ui/atoms/layout/scroll.go:226, 239` 声称「离散量化键可保证滚动稳态 100% 命中 ClipMask 缓存」不成立——稳态滚动时子圆角裁剪的 `Rect.Y` 每帧变化，拖拽 `panel-resizer` 时容器 `Rect.W`/`Rect.X` 每帧变化，缓存 **100% Miss**，帧帧落入 `:277` `raster.ClipMask`。
3. **禁用 `fillAlpha` 快路径 + 多核 CPU 拉满 + Metal 同步阻塞停顿**
   - `internal/raster/clipmask.go:45`：`m.transformed = m.transformed || c.Transform.Set || mc.masked`，只要裁剪栈中任一层带 Mask 即置 `m.transformed = true`。
   - `internal/raster/clipmask.go:111-134`：`m.transformed == true` 直接禁用 `:111-117` 的 `fillAlpha` 整行快路径，迫使区域内**每一个像素**进入 `:118-133` 逐像素计算 `transformedCoverage` + `c.mask.atFrame`（渐变 Stops 插值）。
   - `internal/raster/clipmask.go:47-56` + `internal/raster/raster.go:127-128`：`workers := max(min(runtime.GOMAXPROCS(0), w*h/workArea, maxWorkers), 1)`（`workArea = 128<<10 = 131,072 px`，`maxWorkers = 8`），大面积 mask 直接经 `team.run` 拉满多核 CPU，并在 `:57` 调用 `dst.Changed()`。
   - `internal/gpu/metal/metal.go:1117-1124`（`imageTexture`）：一旦纹理版本变化，**`:1119` 同步调用 `r.waitLast()` 阻塞等待前一帧在飞 GPU command buffer 完成，直接制造 GPU-CPU Pipeline Stall**，随后 `:1120` `msgReplaceRegion` 全量上传 RGBA 纹理。

### 2. Plume 底层封装与 CI 门禁漏检根因
- **底层唯一 2 处 `el.Mask(` 实现**：
  - `internal/ui/atoms/layout/scroll.go:235`（`ApplyHorizontalFadeMask` `:227`）
  - `internal/ui/atoms/layout/scroll.go:257`（`ApplyVerticalFadeMask` `:240` → `ApplyVerticalFadeMaskWithBottomCutout` `:245`）
  - 封装透传位于 `internal/ui/atoms/layout/sticky_stack.go:199, 204-221`、`internal/app/state/anim/motion_scroll.go:107, 131, 136`、`internal/app/chat/transcript/cards/entry.go:69-117`（已核实 `satin-mygo` 无 `.Mask(` 调用）。
- **回归门禁 `TestNoProductionMaskLinearGradient` 漏检根因**：
  - `internal/app/shell/model_menu_perf_test.go:26-61`：第 **`L33`** 行仅检测旧版 API 字符串 `bytes.Contains(data, []byte(".MaskLinearGradient("))`。升级 MyGo 1.0 后遮罩 API 改为 `el.Mask(ui.Mask{Image: ...})`（`scroll.go:235, 257`），导致全部 6 处生产回归彻底绕过该自动化门禁。

---

## 同类波及面排查（全仓 6 处生产挂载点穷举清单）

经全仓扫描 `.Mask(` / `*FadeMask*`（含 `satin-mygo` 复核，零遗漏），全部 **6 处生产业务挂载点** 均 **真触发 CPU `ClipMask` + Metal `waitLast()`**：

| # | 业务挂载点 | 精确调用链（`file:line`） | 估算像素面积与并发核数 | 触发场景与裁决 |
|---|---|---|---|---|
| 1 | **主对话流视口 `selectHost`** | `internal/app/chat/transcript/chat_transcript.go:241` → `internal/app/chat/transcript/cards/entry.go:114` → `internal/ui/atoms/layout/scroll.go:257` | Retina 2x 约 `1400×1400 ≈ 200 万 px`（**直接满 8 核**） | **P0 最大爆点**：拖拽 `panel-resizer` 每帧改宽 Miss；稳态滚动时内部圆角气泡/工具卡/代码块/表格子裁剪每帧 Y 变 Miss；靠顶/底 4px 量化变更全屏重算 |
| 2 | **侧边栏主滚动区 `sidebar-scroll`** | `internal/app/sidebar/rail/sidebar_shell.go:68, 84-87` → `internal/ui/atoms/layout/sticky_stack.go:264, 355` → `scroll.go:257` | Retina 2x 约 `500×1400 ≈ 70 万 px`（**5–6 核**） | **P0 高频爆点**：侧栏滚动时子圆角行/徽章每帧 Miss；且在侧栏收起/展开动画期间被 `sidebar-content` 平移每帧全量击穿缓存（`#006` 500%+ CPU 主推手） |
| 3 | **侧边栏一级吸顶槽 `sidebar-sticky-slot`** | `internal/app/sidebar/rail/sidebar.go:286-297`（`:292` `ApplyStickyFadeMask` → `scroll.go:257`） | 约 `230×(28–60)` DIP（2x 约 `5.5 万 px`） | **真问题**：L1 推挤上移期间 `OuterTopFade` 与 `GroupPushY`（`:301-306`）连续变化，每帧触发 CPU `ClipMask` + `r.waitLast()` 管线停顿 |
| 4 | **侧边栏二级吸顶槽 `sidebar-sticky-l2-clip`** | `internal/app/sidebar/rail/sidebar.go:312-320`（`:317` `ApplyStickyFadeMask` → `scroll.go:257`） | 约 `230×32` DIP（2x 约 `3 万 px`） | **真问题**：L2 项目头推挤期间 `L2TopFade` 与 `L2PushY`（`:324-329`）逐帧变化，触发 CPU `ClipMask` + `r.waitLast()` |
| 5 | **右侧面板顶栏标签条 `panel-tabs-wrap`** | `internal/app/panel/frame/panel_header.go:154, 191` → `internal/app/panel/frame/panel_header_tabs.go:87-118`（`:114` `ApplyHorizontalFadeMask` → `scroll.go:235`） | 约 `(300–800)×36` DIP（2x 约 `6–12 万 px`） | **真问题**：多标签横向溢出时激活；拖拽 `panel-resizer` 或横向滚动/橡皮筋回弹（`panel_header.go:169`）期间每帧触发 CPU `ClipMask` + `r.waitLast()` |
| 6 | **子代理详情任务简报折叠正文 `subagents-brief-*-body`** | `internal/app/shell/builtin/collab/subagents/panel_detail.go:117-131`（`:130` `ApplyStickyFadeMask` → `scroll.go:257`） | 约 `(350–700)×148` DIP（2x 约 `20–41 万 px`，超 `workArea` 启 **2–3 核**） | **真问题**：长简报折叠态下滚动详情面板或拖拽 `panel-resizer` 每帧 100% Cache Miss + `r.waitLast()`；且外层卡片 `panel_detail.go:112` 底色为不透明 `pal.Card`，本无需 Alpha Mask |

---

## `VibrancyHUD` 毛玻璃区替换约束附注

> 经 `auditor-perf` 核验，`internal/app/shell/run.go:202-204` 默认开启 `VibrancyHUD`（`internal/app/state/prefs/preferences.go:119-120, 189-190` 缺省 `true`，设置页 `internal/app/settings/appearance/settings_appearance_theme.go:251-255` → `run.go:223-229` 提供热开关）属于产品有意的视觉特性，**不单列为独立缺陷**，但直接决定本 Issue 的替换约束：
> - MyGo `internal/gpu/metal/metal.go:578` 无论是否开启 Vibrancy 均调用 `send(ml, "setOpaque:", 0)`；开启 `VibrancyHUD` 后 `internal/darwin/window.go:1650-1695` 插入全窗 `NSVisualEffectView`（`material=13`, `BlendingModeBehindWindow`），窗口根层 `internal/app/shell/view.go:64` 为半透明 `WindowOuterColor(true)`（`palette.go:295-304`），仅主工作区 `main-frame`（`view.go:322`）为不透明 `p.Shell`。
> - **替换约束**：
>   1. **不透明背景区域**（`#1` 主对话流 `p.Shell`、`#5` 右面板顶栏标签条、`#6` 子代理详情 `pal.Card`）：可直接替换为纯 GPU 渐变叠加条（如 `internal/ui/atoms/layout/scroll.go:260` `renderEdgeFadeStrip` 范式），彻底零 `ClipMask` 且视觉完全一致。
>   2. **毛玻璃透明背景区域**（`#2` `sidebar-scroll`、`#3` `sidebar-sticky-slot`、`#4` `sidebar-sticky-l2-clip`）：**严禁直接叠加不透明底色渐变补丁**，否则在默认 `VibrancyHUD` 开启状态下会出现明显的白条/色差切边（参见 [`#001`](001-20261209-0934-sidebar-toggle-white-clip.md)）；须采用不触发 `ClipMask` 的毛玻璃兼容边缘方案（如干净裁切 + 极淡结构分隔线，或仅在不透明模式叠加渐变条）。

---

## 建议修复方向

1. **全量移除 6 处生产 `el.Mask(ui.Mask{Image: LinearGradient})`**：
   - 对 3 处不透明底色区域（`selectHost`、`panel-tabs-wrap`、`subagents-brief-*-body`）改用纯 GPU 渐变叠加条（`EdgeFadeGradient` / `renderEdgeFadeStrip`）；
   - 对 3 处毛玻璃侧栏区域（`sidebar-scroll`、`sidebar-sticky-slot`、`sidebar-sticky-l2-clip`）结合 `#001` 与 `#006` 采用毛玻璃兼容的无 Mask 边缘过渡方案；
   - 清理 `scroll.go:225-258` 中不再需要或易被误用的 `Apply*FadeMask*` 生产导出函数（或在静态门禁禁止生产代码调用 `.Mask(` / `ui.Mask{`）。
2. **加固 CI 自动化性能防回归门禁**：
   - 升级 `internal/app/shell/model_menu_perf_test.go:26-61` 的 `TestNoProductionMaskLinearGradient`，同时扫描并禁止生产代码引入 `.Mask(`、`ui.Mask{` 与 `.MaskLinearGradient(`，杜绝未来再次引入 CPU `ClipMask` 回归。

---

## 修复与验收任务清单

- [x] 移除主对话流视口 `selectHost`（`chat_transcript.go:241` → `cards/entry.go:114`）的 `el.Mask`，替换为纯 GPU 渐变叠加条（同时与 `#003` 浮动卡底部遮罩方案衔接）。
- [x] 移除左侧边栏 3 处 `el.Mask`：`sidebar-scroll`（`sidebar_shell.go:86` / `sticky_stack.go:355`）、`sidebar-sticky-slot`（`sidebar.go:292`）、`sidebar-sticky-l2-clip`（`sidebar.go:317`），保证在 `VibrancyHUD` 开启/关闭与明/暗主题下均无色差切边。
- [x] 移除右侧面板顶栏标签条 `panel-tabs-wrap`（`panel_header.go:191` / `panel_header_tabs.go:114`）与子代理详情折叠正文 `subagents-brief-*-body`（`panel_detail.go:130`）的 `el.Mask`，替换为纯 GPU 渐变叠加条。
- [x] 升级 `internal/app/shell/model_menu_perf_test.go:26-61`，在禁止 `.MaskLinearGradient(` 基础上同步禁止生产代码使用 `.Mask(` 与 `ui.Mask{`。
- [x] 在真实 Metal 进程下补测修复后 B 组性能指标：拖拽 `panel-resizer` 帧率恢复至近 60 FPS（`p95 < 16.7ms`）、滚动与侧栏动画火焰图中 `raster.(*clipMasker)` 采样归零，并完成明暗 × 毛玻璃后台 E2E 视觉截图核验。

---

## 修复落盘与实测验收结果

- **修复提交**：`a20e1ea8`（主修复；辅以集成微调 `a8c4fe9e`），验收基线 `HEAD=a8c4fe9e` / `mygo@v1.0.0-beta.8`，验收时间 `2026-12-09 12:20`。
- **核心改动**：删除 `scroll.go` / `sticky_stack.go` / `motion_scroll.go` 中全部 `Apply*FadeMask*` 封装，全站 6 处生产挂载点清零——不透明区域（主对话流 `BuildTranscriptEdgeFadesWithDock`、右面板实底标签栏 `HorizontalEdgeFade`、子代理详情折叠正文）全部改用纯 GPU `FillGradient` 叠加条，毛玻璃侧栏区改用硬件整数 `s.ClipInset`（非毛玻璃态叠加 GPU 渐隐）；同步将 `TestNoProductionMaskLinearGradient` 升级为 `go/ast` 门禁禁止生产代码出现 `.Mask(`、`.MaskLinearGradient(` 与 `ui.Mask{`。
- **自动化门禁与基准（`#33`）**：`TestNoProductionMaskLinearGradient`、`TestTranscriptFloatingDockGPUEdgeFadeAndZeroBottomLeak` 与 `PLUME_PERF_STRICT=1 TestPerf120FPSBudgetsGate` 全绿；5 轮基准中位数 `BenchmarkHeavyContextAndImagesDragResize120FPS` 为 `avg=0.7245ms / p95=3.581ms / max=9.822ms`；`make check` 与 `make race-changed` 全绿。
- **真机 Metal 性能与双主题视觉验收（`#34`）**：全部 6 项真机场景中 `raster.(*clipMasker)` / `raster.ClipMask` / `waitLast` 样本全部严格为 **`0`**；拖拽 `panel-resizer` 60Hz `0/100 > 16.67ms`（紧连续 `78.3 FPS`，`max -84.1%`），拖拽 `sidebar-resizer` 紧连续 `avg 1.40ms / 716.0 FPS`（`avg -91.9%`）；浅/深双主题主界面对话流 72px 底缘渐隐柔滑、底缝 0 漏字、0 白边硬切，侧栏吸顶 `ClipInset` 0 压字 0 白边，视觉审计 **100% PASS**。
