# Plume 缺陷与性能问题修复总清单（TodoList）

> **最后更新时间**：`2026-12-09 12:20`  
> **最新基线**：`HEAD=a8c4fe9e` / `github.com/egoist/mygo@v1.0.0-beta.8`（初始排查基线：`HEAD=2f455a5b` / `mygo@v1.0.0-beta.4`）  
> **目录与命名规范**：按日期分目录归档，独立 Issue 详情统一存放于 `docs/issues/YYYY-MM-DD/NNN-YYYYMMDD-HHMM-<slug>.md`（连续序号 + 创建日期时间 + 语义短名）  
> **问题统计**：共 **8 项已核实任务**（7 项已核实真问题 + 1 项核心依赖升级；`P0 × 5` / `P1 × 2` / `P2 × 1`）—— **8/8 全部已修复并验收通过**（全量门禁 + 严格 120FPS 基准 + 真机 Metal 6 场景火焰图 + 浅/深双主题 E2E 像素审计 100% PASS）；另有 **1 项**（`VibrancyHUD` 默认毛玻璃）经源码核验排除单列，转入文末性能背景附注。

---

## 总览索引表

| 序号 | 日期时间 | 优先级 | 状态 | 修复提交 | 问题标题 | 核验结论 | 详情文档 |
|---|---|---|---|---|---|---|---|
| `#001` | `2026-12-09 09:34` | **P1** | `[x] 已修复` | `a20e1ea8` / `a8c4fe9e` | 左侧边栏展开/收起毛玻璃「白切」与水平色差断层 | 已核实并验收 PASS（明暗 × 毛玻璃 4 组合零白切断层） | [001-20261209-0934-sidebar-toggle-white-clip.md](2026-12-09/001-20261209-0934-sidebar-toggle-white-clip.md) |
| `#002` | `2026-12-09 09:34` | **P0** | `[x] 已修复` | `206f9b08` | 模型选择菜单及全仓 5 处弹层 Hover 选择态失效 | 已核实并验收 PASS（5 处弹层零冒泡门控 + 双主题真机实证） | [002-20261209-0934-model-menu-hover-highlight.md](2026-12-09/002-20261209-0934-model-menu-hover-highlight.md) |
| `#003` | `2026-12-09 09:34` | **P1** | `[x] 已修复` | `8ee91684` | 输入框上方浮动交互卡入退场 0 动效、稳态闪动与压盖 | 已核实并验收 PASS（常驻宿主微动效 + 0 重建 + 留白联动） | [003-20261209-0934-floating-approval-card-motion-flicker.md](2026-12-09/003-20261209-0934-floating-approval-card-motion-flicker.md) |
| `#004` | `2026-12-09 09:34` | **P0** | `[x] 已修复` | `056ae4cd` | 对话流式输出整段白闪重淡、跨步闪跳与 `\uXXXX` 错解 | 已核实并验收 PASS（行身份 0 重建 + 前缀护栏 + `\uXXXX` 根治） | [004-20261209-0934-stream-output-flash-jump.md](2026-12-09/004-20261209-0934-stream-output-flash-jump.md) |
| `#005` | `2026-12-09 10:15` | **P0** | `[x] 已修复` | `a20e1ea8` / `a8c4fe9e` | 全站 6 处 `el.Mask(LinearGradient)` 触发 CPU 软件 `ClipMask` 与 Metal 管线停顿致 30fps 卡顿 | 已核实并验收 PASS（6 处清零 + AST 门禁 + 真机 `clipMasker=0`） | [005-20261209-1015-gradient-mask-cpu-clipmask-30fps.md](2026-12-09/005-20261209-1015-gradient-mask-cpu-clipmask-30fps.md) |
| `#006` | `2026-12-09 10:18` | **P0** | `[x] 已修复` | `a20e1ea8` / `a8c4fe9e` | 侧边栏收起/展开动画 CPU 飙升 500%+ 及全仓大容器逐帧 `LivePose(Transform)` 裁剪退化 | 已核实并验收 PASS（CPU 峰值 -98% + 全仓大容器治理与守卫） | [006-20261209-1018-sidebar-toggle-500pct-cpu-transform-clip.md](2026-12-09/006-20261209-1018-sidebar-toggle-500pct-cpu-transform-clip.md) |
| `#007` | `2026-12-09 10:18` | **P2** | `[x] 已修复` | `056ae4cd` | 右侧 150KB 超大 Markdown 预览高速首次滚动 CoreText/ICU 断行尖刺 | 已核实并验收 PASS（超帧 3→0、`max -48.2%`、ICU 样本 -61.5%） | [007-20261209-1018-markdown-preview-icu-break-spike.md](2026-12-09/007-20261209-1018-markdown-preview-icu-break-spike.md) |
| `#008` | `2026-12-09 10:55` | **P0** | `[x] 已修复` | `d3cb92f0` | 升级 `github.com/egoist/mygo` 从 `v1.0.0-beta.4` 至 `v1.0.0-beta.8` | 已核实并验收 PASS（全仓 `vet`/单测/Windows 编译/真机全绿） | [008-20261209-1055-upgrade-mygo-v1-beta8.md](2026-12-09/008-20261209-1055-upgrade-mygo-v1-beta8.md) |

---

## 真机 Metal 性能前后总对比表（`HEAD=a8c4fe9e` / `mygo@v1.0.0-beta.8`）

> **验收环境与口径（`2026-12-09 12:20`）**：隔离后台隐藏 `-tags=e2e` 原生 App Bundle（含最新 `beta.8` dylibs 与完整 Go 符号表，`1322×923` Retina `2644×1846` 大窗、默认开启 `VibrancyHUD`），加载真实 `5万字人性研究论文写作请求` + 右侧 150KB `人性研究论文.md`，经 `sample <pid> 3 1` 与 60Hz 实测采帧，全 6 项场景 `raster.(*clipMasker)` / `raster.ClipMask` / `waitLast` 均严格归零；同期 `GOWORK=off make check`（407 项 `shell` 单测 + Windows 双模块交叉编译）、`make check-sdk`、`make race-changed`（32/32 改动子包）、`PLUME_PERF_STRICT=1 TestPerf120FPSBudgetsGate` 与浅/深双主题 Retina 逐帧视觉审计全部 **100% PASS**。

| 场景 | 优化前基线（`2f455a5b` / `beta.4`） | 优化后真机实测（`a8c4fe9e` / `beta.8`） | `clipMasker` / `waitLast` | 改善幅度 |
|---|---|---|---|---|
| **1. 右分割线 `panel-resizer` 100 步大幅往复拖拽** | `avg 33.0ms / p95 61.2ms / max 136.4ms / 30.3 FPS`；`~8,740` 样本 99% 在 `clipMasker` | 紧连续：`avg 12.77ms / p95 20.02ms / max 21.74ms / 78.3 FPS`；60Hz：**`avg 10.09ms / p95 15.20ms / max 16.23ms`**（`0/100 > 16.67ms`，CPU `31.1%/41.2%`） | **`0` / `0`** | max **-84.1%**、FPS **2.58×**、60Hz 零掉帧 |
| **2. 左分割线 `sidebar-resizer` 120 步拖拽** | `avg 17.3ms / p95 33.8ms / max 59.0ms`；`5,174` 样本 99% 在 `clipMasker` | 紧连续：**`avg 1.40ms / p95 3.75ms / max 6.27ms / 716.0 FPS`**；60Hz：`avg 3.40ms / p95 9.75ms / max 17.09ms`（CPU `11.3%/26.7%`） | **`0` / `0`** | 紧连续 avg **-91.9%** / max **-89.4%** |
| **3. 侧边栏连续 7 次收起/展开** | `91.2%` CPU 在 `clipMasker`，大窗 `500%+` CPU 尖峰 | 7 次交替收起↔展开实证，大窗+毛玻璃 CPU **`avg 4.2% / max 9.9%`** | **`0` / `0`** | CPU 尖峰 **-98%**，多核风暴根除 |
| **4a. 中栏长对话 180 步滚动（60Hz）** | `326` 样本 84% 在 `clipMasker`，`max 27.84ms` | **`avg 1.52ms / p95 4.59ms / max 8.84ms`**（`0/180 > 16.67ms`，CPU `6.4%/13.9%`） | **`0` / `0`** | max **-68.2%**，零掉帧 |
| **4b. 左侧边栏 160 步滚动（60Hz）** | `186` 样本 74% 在 `clipMasker` | **`avg 1.10ms / p95 3.52ms / max 16.00ms`**（`0/160 > 16.67ms`，CPU `5.5%/17.7%`） | **`0` / `0`** | 零掉帧、零 `clipMasker` |
| **4c. 右侧 150KB Markdown 180 步高速首次滚动（60Hz 冷启动）** | `max 21.54ms`，`3/180 > 16.67ms`，`ICU ubrk_open` 39 样本 | **`avg 3.43ms / p95 6.54ms / max 11.15ms`**（**`0/180 > 16.67ms`**），`ICU ubrk_open` 降至 **`15` 样本**（CPU `13.1%/25.0%`） | **`0` / `0`** | max **-48.2%**、超帧 `3→0`、ICU 样本 **-61.5%** |

---

## 分项摘要与验收清单

### `#001` 左侧边栏展开/收起毛玻璃「白切」与水平色差断层（`2026-12-09 09:34`｜P1｜`[x] 已修复`）
- **详情文档**：[001-20261209-0934-sidebar-toggle-white-clip.md](2026-12-09/001-20261209-0934-sidebar-toggle-white-clip.md)
- **核心现象**：展开/收起中途顶栏 42px（`RGB(233,233,229)`）与下方主体（发白至 `RGB(242,242,241)`，浅色白度最高叠至 96%、深色不透明度最高叠至 94.24%）出现明显水平色差断层；侧栏文字几乎原地不动被 `main-frame` 硬裁切。
- **关键定位**：`internal/app/sidebar/rail/sidebar_shell.go:254-283`（`body.DrawOver` 漏掉类似 `internal/app/shell/stage_view.go:93` 的 `!vibrancy.Peek()` 保护，`sidebar-content` 仅 `LivePose{X: -12*(1-op)}` 且与 `#006` 同处改动点）、`internal/ui/tokens/theme/palette.go:123, 177, 295-304`、`internal/app/shell/view.go:63-64`。
- **修复与验收（`a20e1ea8` / `a8c4fe9e`）**：
  - [x] 移除 `sidebar_shell.go:260-265` 在毛玻璃态的二次叠色 `DrawOver`。
  - [x] 联动 `#005`、`#006` 重构 `sidebar_shell.go:254-283` 展开/收起过渡，消除硬白切与水平断层，补明暗 × 毛玻璃四组合核验（`TestSidebarToggleVibrancyNoWhiteClipAndSmoothSlide` 4/4 PASS + 真机双主题 E2E 审计 PASS）。

### `#002` 模型选择菜单及全仓 5 处弹层 Hover 选择态失效（`2026-12-09 09:34`｜P0｜`[x] 已修复`）
- **详情文档**：[002-20261209-0934-model-menu-hover-highlight.md](2026-12-09/002-20261209-0934-model-menu-hover-highlight.md)
- **核心现象**：模型选择菜单（≥ 8 个模型开启搜索框时）鼠标悬停行时 `272K` 可切为 `☆` 但行背景透明无高亮，高亮永久锁死在第 0 行；同根缺陷实锤波及全仓 **5 处高频弹层**（模型菜单、通用模型选择器、`/` 命令菜单、`@`/`$` 补全、`Cmd+K` 命令面板）。
- **关键定位**：`mygo@v1.0.0-beta.4/ui/input.go:684-693`（`OnPointerMove` 不向上冒泡）+ `internal/ui/atoms/layout/native_scroll.go:104-109` + `internal/ui/molecules/overlay/popover.go:314`；5 处业务点为 `model_menu_view.go:302-312`、`kit/modelpicker/view.go:280-290`、`overlay/command_menu.go:250-260, 345`、`composer_autocomplete_ui.go:306-320, 347-358`、`overlays_cmdk.go:143-156, 232-238`。
- **修复与验收（`206f9b08`）**：
  - [x] 改用不依赖祖先 `OnPointerMove` 冒泡的统一键鼠防抢焦机制（`PointerHoverGate`），一次性修复全部 5 处弹层（含修复 `command_menu.go:250` 局部状态复位）。
  - [x] 补全 5 处弹层的 `ui.NewTester` 先红后绿回归测试（6 个新测试文件）与后台 E2E 双主题 hover 像素核验（模型菜单与 `Cmd+K` 均 PASS）。

### `#003` 输入框上方浮动交互卡入退场 0 动效、稳态闪动与压盖（`2026-12-09 09:34`｜P1｜`[x] 已修复`）
- **详情文档**：[003-20261209-0934-floating-approval-card-motion-flicker.md](2026-12-09/003-20261209-0934-floating-approval-card-motion-flicker.md)
- **核心现象**：审批/提问/插件浮动卡出现与消失均为 1 帧（`16.7ms`）硬切，退场伴随 2–4 帧残影回闪，稳态展示期间因插件刷新或排队变化原地闪动重建，且直接压盖对话流最末消息与工具胶囊。
- **关键定位**：`internal/app/chat/transcript/chat_follow_release.go:374-399`、`internal/app/chat/tools/chat_tools_approval.go:152-195, 211, 368-382`、`internal/ui/atoms/display/collapse.go:77-87`、`mygo@v1.0.0-beta.4/ui/transition.go:1155-1190, 1195-1219`、`internal/app/chat/transcript/cards/entry.go:101-114, 153-158`；同类波及 `chat_tools_ask.go:102`、`spawnsession/offer_card.go:55`、`chat_tools_plan.go:110`、`chat_composer.go:177-179`。
- **修复与验收（`8ee91684`）**：
  - [x] 浮动卡外层宿主改为常驻布局并配置专属底部轻浮上入 + `HasExit: true` 退场微动效（`FloatCardTransition`）。
  - [x] 从 `approvalBannerKey` 剥离 `pluginRev` 与 `extraCount`，改为卡片内部响应式订阅消除稳态重建闪动。
  - [x] 平滑衔接 `Bottom` 定位与对话流底部留白/遮罩联动，补多帧入退场与零重建回归测试（`floating_approval_card_regression_test.go`、`offer_card_motion_regression_test.go` 全绿）。

### `#004` 对话流式输出整段白闪重淡、跨步闪跳与 `\uXXXX` 错解（`2026-12-09 09:34`｜P0｜`[x] 已修复`）
- **详情文档**：[004-20261209-0934-stream-output-flash-jump.md](2026-12-09/004-20261209-0934-stream-output-flash-jump.md)
- **核心现象**：流式收尾瞬间已显示正文像素从 `10,146` 归零白闪并在 `233ms` 内整段重淡；正文切出工具调用时上方用户气泡单帧上跳 `12px`（Retina `24px`），且工具标题短暂露出吞掉反斜杠的 `2026u5e7412u6708...`。
- **关键定位**：`mygo@v1.0.0-beta.4/ui/virtual.go:536-540`、`flow.go:281-297`、`internal/app/chat/transcript/chat_reply_chunks.go:384-395`（漏剥离 `HasTail`、`ShowActions`/`IsTurnTail`/`IsLastRound`/`TurnStats`、`ThinkingLive`、`IsLastUser`）、`chat_reply_blocks.go:48-54`、`markdown/syntax/reveal.go:205-223`、`chat_follow_release.go:51-159`、`display/collapse.go:317`；`\uXXXX` 元凶位于 `internal/app/state/kit/helpers.go:336-382` 及同类点 `internal/app/shell/builtin/web/preview/bridge.go:85-127`。
- **修复与验收（`056ae4cd`）**：
  - [x] 在 `chat_reply_chunks.go:384-395` 完整剥离全部 4 类易变字段并改 `chat_transcript.go:316, 336` 为响应式读取，实现流式全周期行实例 0 重建。
  - [x] 为 `markdown.Stream` 增加已展示前缀防 `At = 0` 重淡兜底（`RevealState.SeedShown` / `StreamFrom`），并平滑新工具组首帧高度接入（`RevealEntrance`）。
  - [x] 同步修复 `kit/helpers.go:336-382` 与 `web/preview/bridge.go:85-127` 的 `\uXXXX` 流式反转义，补齐 5 组先红后绿回归测试。

### `#005` 全站 6 处 `el.Mask(LinearGradient)` 触发 CPU 软件 `ClipMask` 与 Metal 管线停顿致 30fps 卡顿（`2026-12-09 10:15`｜P0｜`[x] 已修复`）
- **详情文档**：[005-20261209-1015-gradient-mask-cpu-clipmask-30fps.md](2026-12-09/005-20261209-1015-gradient-mask-cpu-clipmask-30fps.md)
- **核心现象**：拖拽 `panel-resizer` 跌至 **`30.3 FPS`**（`avg 33.0ms` / `p95 61.2ms` / `max 136.4ms`）；中栏与侧栏稳态滚动 **`74%–84%` CPU** 耗在 `raster.(*clipMasker)`；全仓共 6 处生产挂载点均真触发 8 核软件光栅化与 Metal `r.waitLast()` 同步阻塞，且旧门禁 `TestNoProductionMaskLinearGradient` 漏检新 API `.Mask(`。
- **关键定位**：`mygo@v1.0.0-beta.4/internal/gpu/{gpu.go:440-467,transform.go:60-95,248-285}`、`internal/raster/clipmask.go:45-57,111-134`、`internal/gpu/metal/metal.go:1117-1124`；Plume 6 处业务挂点：`chat_transcript.go:241`、`sidebar_shell.go:84-87`、`sidebar.go:292`、`sidebar.go:317`、`panel_header.go:191`（`panel_header_tabs.go:114`）、`subagents/panel_detail.go:130`；漏检门禁 `internal/app/shell/model_menu_perf_test.go:26-61`（`L33`）。
- **修复与验收（`a20e1ea8` / `a8c4fe9e`）**：
  - [x] 移除全站全部 6 处生产 `el.Mask(LinearGradient)`：不透明底色区改纯 GPU 渐变叠加条，毛玻璃侧栏区改硬件整数 `s.ClipInset` 无 Mask 兼容方案。
  - [x] 升级 `model_menu_perf_test.go:26-61` 为 AST 门禁同步禁止生产代码使用 `.Mask(` 与 `ui.Mask{`，并完成真机 B 组性能复测（全部 6 场景 `clipMasker=0 / waitLast=0`，拖拽 60Hz 零掉帧 / 紧连续 `78.3 FPS`）与明暗 × 毛玻璃截图核验 PASS。

### `#006` 侧边栏收起/展开动画 CPU 飙升 500%+ 及全仓大容器逐帧 `LivePose(Transform)` 裁剪退化（`2026-12-09 10:18`｜P0｜`[x] 已修复`）
- **详情文档**：[006-20261209-1018-sidebar-toggle-500pct-cpu-transform-clip.md](2026-12-09/006-20261209-1018-sidebar-toggle-500pct-cpu-transform-clip.md)
- **核心现象**：侧边栏展开/收起动画期间 CPU 飙升 **`500%+`**，火焰图 **`91.2%`** CPU 样本耗在 `raster.(*clipMasker)`；虽纯平移本身不置 `c.moved=true`，但逐帧浮点平移与 `#005` 侧栏 Mask 叠加击穿缓存，且移除 Mask 后仍存在多层分数裁剪破 `analyticClip()` 与全仓多处真 `Scale` / 尾部退回 flat 大容器隐患。
- **关键定位**：`internal/app/sidebar/rail/sidebar_shell.go:254-283`（`:268-275`）；全仓 Sibling 真隐患含真 `c.moved=true` 缩放容器（`overlays_lightbox.go:248-252`、`chat_composer_fit.go:381-385`、`motion.go:353-366`）、尾部退回 flat 滑切（`sidebar_body_slide.go:244, 325-346`、`market_tab_slide.go:201, 260-280`）及橡皮筋越界（`native_scroll.go:170-179, 255-261`、`docgrid_viewport.go:78-98`、`panel_header.go:167-176`）。
- **修复与验收（`a20e1ea8` / `a8c4fe9e`）**：
  - [x] 联动 `#005` 与 `#001` 移除/重构 `sidebar_shell.go:268-275` 的整树逐帧分数 `LivePose{X}`（连续 7 次收起/展开大窗 CPU 降至 `avg 4.2% / max 9.9%`，`clipMasker=0`）。
  - [x] 治理 `overlays_lightbox.go`、`chat_composer_fit.go` 等真 `c.moved=true` 缩放容器，以及 `sidebar_body_slide` / `market_tab_slide` / `native_scroll` / `docgrid_viewport` / `panel_header` 等大容器逐帧分数平移隐患并补 `TestNoLargeContainerTransformClipDegradation` AST 防回归守卫。

### `#007` 右侧 150KB 超大 Markdown 预览高速首次滚动 CoreText/ICU 断行尖刺（`2026-12-09 10:18`｜P2｜`[x] 已修复`）
- **详情文档**：[007-20261209-1018-markdown-preview-icu-break-spike.md](2026-12-09/007-20261209-1018-markdown-preview-icu-break-spike.md)
- **核心现象**：150KB 超大 Markdown 预览高速首次滚动时，180 帧中有 **3 帧出现 `16–21.5ms` 掉帧尖刺**，火焰图 **39 samples** 落在 macOS CoreText/ICU `ubrk_open` → `icu::RuleBasedBreakIterator`。
- **关键定位**：`internal/app/panel/preview/panel_preview_text.go:21-36`、`internal/app/panel/preview/entry.go:192, 215-246`（`WrapCode = true` + `Overscan(1)`）、`internal/ui/engines/markdown/chunks.go:39-107, 168-192, 243-293`、`mygo@v1.0.0-beta.4/internal/text/coretext_darwin.go:1071-1168, 1406, 1493-1496`。
- **修复与验收（`056ae4cd`）**：
  - [x] 补齐 `RowStyle`/`Box` `s.Width(s.Fill)` 与 `style.Basis(0)` 短路 75% 冗余 CoreText 扫描，并调优超大文档（`>= 48KB`）`Overscan(3)` 与 `WrapCode = false`。
  - [x] 用真实 150KB 中英文混排 + 多代码块文档完成真机冷启动 180 帧复测（`avg 3.43ms / p95 6.54ms / max 11.15ms`，`0/180 > 16.67ms`，ICU 样本 39→15）与无头回归测试。

### `#008` 升级 `github.com/egoist/mygo` 从 `v1.0.0-beta.4` 至 `v1.0.0-beta.8`（`2026-12-09 10:55`｜P0｜`[x] 已修复`）
- **详情文档**：[008-20261209-1055-upgrade-mygo-v1-beta8.md](2026-12-09/008-20261209-1055-upgrade-mygo-v1-beta8.md)
- **核心收益**：跨 `beta.5`~`beta.8` 带来布局引擎提速 ~37× 且 0 分配（`#3088`）、`ui.List` 流式测量 3→1 次且分配降 ~85%（`#3159`/`#3160`）、修复 macOS `AnimationFrameRate` 拖慢滚动/输入（`#3018`）、修复 `el.Size()`/`Truncated()`/`InView()`/`Transitioning()` watch 泄漏（`#3037`）与滚区移动鼠标多余重绘（`#3126`）、虚拟列表 `KeepOffset(v)` / 滚轮不倒退 / `Selectable` 跨行选字 / 动画 `ScrollTo` 自动让位（`#2994`/`#3043`/`#3123`/`#3153`），以及 macOS 15 WebKit JSC GC 崩溃修复（`#3141`）、元素绑定释放（`#3055`）、`Dynamic`/`FocusBind`/`RichText`/`ObserveInput`(IME)/`terminal`/`ShapeText` 多项稳定性修复。
- **边界约束**：`beta.5`~`beta.8` **并未**解决 `#005`/`#006` 的 `el.Mask(LinearGradient)` 与 `Transform` 传染 CPU `clipMasker`，也未改变 `#002` 的 `OnPointerMove` 不冒泡；Plume 侧 `#001`–`#007` 均已独立根治。
- **关键定位**：`go.mod:5, 9-10`（`mygo v1.0.0-beta.4` → `v1.0.0-beta.8`，保持 `satin-mygo v0.2.1` 且 `pkg/go.mod` 零第三方依赖）；全仓 `s.Tracks`/`TrackList` 0 引用零破坏；核心适配 `beta.5` `#3017` 新增的 `mygo vet` / `Tester.Untracked` 视图构建体直读窗口响应式值检查。
- **修复与验收（`d3cb92f0`）**：
  - [x] 升级 `go.mod` / `go.sum` 至 `v1.0.0-beta.8`，逐处规范修复 `beta.5` `#3017` 新增的 `mygo vet` 与 `Tester.Untracked` 告警及 2 处真实行为回归（`ext_hub_plugins.go`、`resize_anchor.go`）。
  - [x] 与 `#001`–`#007` 并行合入后跑通全量 `make check`、`make check-sdk`、`make race-changed`、`TestPerf120FPSBudgetsGate` 与真机 Metal + 双主题 E2E 联合验收（150KB 预览缩放 `0.0px` 漂移，全部 PASS）。

---

## 核验说明与性能背景附注

### 1. 排除单列项：`VibrancyHUD` 默认毛玻璃（归入性能背景与视觉约束附注）
- **源码实证**：
  - `internal/app/state/prefs/preferences.go:119-120, 189-190` 中 `VibrancyEnabled()` 缺省返回 `true`，`internal/app/shell/run.go:202-204` 据此默认启用 `options.Vibrancy = mygo.VibrancyHUD`；设置页已提供热开关（`internal/app/settings/appearance/settings_appearance_theme.go:251-255` → `run.go:223-229`）。
  - MyGo `internal/gpu/metal/metal.go:578` 无论是否开启 Vibrancy 均调用 `send(ml, "setOpaque:", 0)`；开启 `VibrancyHUD` 的实际增量开销来自 `internal/darwin/window.go:1650-1695` 插入底层全窗 `NSVisualEffectView`（`material=13`, `BlendingModeBehindWindow`）引起的 `WindowServer` 实时背景模糊合成，且窗口根层 `internal/app/shell/view.go:64` 为半透明 `WindowOuterColor(true)`（`palette.go:295-304`，使根级跳过 `opaqueBox`，而主工作区 `main-frame` `view.go:322` 仍为不透明 `p.Shell`）。
- **核验裁决**：属于产品有意的默认原生毛玻璃体验且用户可自主关闭，**并非 30fps 卡顿或 500%+ CPU 的主因，因此不单列为独立缺陷**。
- **对 `#001` 与 `#005` 的硬约束**：
  - 修复 `#005` 移除左侧栏 3 处 `el.Mask` 时，毛玻璃区域严禁简单覆盖不透明底色渐变补丁，避免开启 `VibrancyHUD` 时产生色差切边或白条；
  - 修复 `#001` 移除 `sidebar-body` 的 `DrawOver` 二次叠色时，须在明暗双主题 × `VibrancyHUD` 开/关全部 4 种组合下核验底色连续性。

### 2. 落地批次与集成提交记录（全部已完成并验收 PASS）

| 批次 | 包含 Issue | 集成提交 | 协同落盘与验收说明 |
|---|---|---|---|
| **并行底座升级** | **`#008`** | `d3cb92f0` | 升级 `mygo` 至 `v1.0.0-beta.8`（保持 `satin-mygo v0.2.1` 与 `pkg/go.mod` 零依赖），完成 `beta.5` `#3017` `mygo vet`/`Tester.Untracked` 适配与 2 处行为回归修复，与 `#001`–`#007` 在 `a8c4fe9e` 联合全绿验收 |
| **批次 1（渲染与侧栏大一统）** | **`#005` + `#006` + `#001`** | `a20e1ea8` / `a8c4fe9e` | 移除全站 6 处 `el.Mask` 并升级 AST 防回归门禁；消除 `sidebar_shell.go` 毛玻璃二次叠白与整树逐帧分数平移，治理全仓大容器 `Transform` 隐患；真机 6 场景 `clipMasker=0 / waitLast=0`，侧栏 CPU 峰值 -98%、拖拽 `panel-resizer` 60Hz 零掉帧 |
| **批次 2（高频主路径 P0 清零）** | **`#002` + `#004`** | `206f9b08` / `056ae4cd` | `#002` 经 `PointerHoverGate` 一次性修复全仓 5 处弹层 Hover 高亮并获双主题 E2E 实证；`#004` 实现流式全周期行身份 0 重建、`markdown.StreamFrom` 前缀护栏、新工具组平滑展开与全仓 2 处 `\uXXXX` 解码修复 |
| **批次 3（浮动卡微动效收口）** | **`#003`** | `8ee91684` | 浮动交互卡改常驻宿主 + 专属底部轻浮入退场微动效，从 `approvalBannerKey` 剥离易变字段实现稳态 0 重建，平滑联动对话流底部留白与毛玻璃折叠底边 |
| **批次 4（P2 专项打磨）** | **`#007`** | `056ae4cd` | 补齐 `RowStyle`/`Box` `s.Width(s.Fill)` 与 `style.Basis(0)` 短路 75% 冗余 CoreText 扫描，调优 `>=48KB` 文档 `Overscan(3)` 与 `WrapCode=false`，真机 150KB 冷启动 180 帧超帧 `3→0`、`max -48.2%`、ICU 样本 `-61.5%` |
