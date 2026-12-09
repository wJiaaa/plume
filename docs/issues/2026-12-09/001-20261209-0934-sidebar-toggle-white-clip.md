# #001 左侧边栏展开/收起毛玻璃「白切」与水平色差断层

| 字段 | 内容 |
|---|---|
| 编号 | `#001` |
| 创建时间 | `2026-12-09 09:34` |
| 核验时间 | `2026-12-09 10:28`（最终验收：`2026-12-09 12:20`） |
| 代码基线 | `HEAD=2f455a5b` / `mygo@v1.0.0-beta.4` → 集成验收 `HEAD=a8c4fe9e` / `mygo@v1.0.0-beta.8` |
| 优先级 | **P1** |
| 核验状态 | 已核实（真问题） |
| 修复状态 | `[x] 已修复`（提交 `a20e1ea8` / `a8c4fe9e`，验收时间 `2026-12-09 12:20`） |
| 来源 | 桌面端录屏 `iShot_2026-12-09_09.34.11.mp4`（60fps 逐帧核验）与源码核验（既有 `#1`） |

---

## 现象与量化实测证据

1. **浅色毛玻璃水平「白切」断层（录屏 `0.85s–1.85s`、`2.85s–5.12s`）**
   - 稳态下顶栏毛玻璃与下方侧栏底色一致，均为 `RGB(224,226,222)`。
   - 点击收起/展开中途，顶部 42px 顶栏仍保持毛玻璃灰 `RGB(233,233,229)`，下方侧栏主体则发白冲至 `RGB(242,242,241)`，在顶栏下沿形成一条突兀的水平色差切线。
   - 经公式实证，浅色毛玻璃二次叠色使主体区白度叠加至最高 `0.80 + 0.20 * 0.80 * (1 - op) <= 96%`。
2. **深色毛玻璃同理存在水平色差断层**
   - 深色毛玻璃底色 `windowBg.Alpha(0.76)` 叠加二次 `DrawOver` 后，总不透明度按 `0.76 + 0.24 * 0.76 * (1 - op)` 最高叠至 **`94.24%`**，在顶栏 42px 下沿同样形成明显水平色差断层。
3. **侧栏文字原地被白卡片硬白切**
   - 收起过程中，侧栏导航文字与会话标题几乎原地不动，被右侧纯白圆角卡片 `main-frame` 从右向左直接拦腰硬裁切。

---

## 已核实的源码根因

1. **毛玻璃底色已在窗口根层铺底，且 `Color.Alpha` 为相乘叠色**
   - `internal/ui/tokens/theme/palette.go:177` 定义浅色毛玻璃 `WindowTint = bg.Alpha(0.80)`；同文件 `L123` 定义深色 `windowBg.Alpha(0.76)`；`L295-304` `WindowOuterColor` 返回毛玻璃半透明底色（自定义主题同构见 `internal/ui/tokens/theme/palette_custom.go:64, 120`）。
   - `internal/app/shell/view.go:63-64` 已在窗口根元素 `rootEl` 上铺满一层 `WindowOuterColor(vibrancy.Get())`。
   - `github.com/egoist/mygo@v1.0.0-beta.4/style/color.go:102-105` 实证 `Color.Alpha(a)` 为通道相乘，因此再叠一层 `WindowOuterColor(true).Alpha(1-op)` 会在浅色下把不透明度推高到 `96%`、深色推高到 `94.24%`。
2. **`sidebar-body` 的 `DrawOver` 在毛玻璃态未关闭，且未覆盖顶部 42px**
   - `internal/app/sidebar/rail/sidebar_shell.go:254-283`：
     - `L254-256`：`sidebar-shell` 外框按 `SplitShellWidth` 定宽并启用 `s.Overflow(s.Clip)`；
     - `L257-259`：`sidebar-top-spacer`（顶部 42px 区域）未挂 `DrawOver`；
     - `L260-265`：`sidebar-body` 定宽 `metricsMemo[0]`，并在 `body.DrawOver` 中对整个主体无条件再叠一层 `p.WindowOuterColor(vibrancy.Peek()).Alpha(1-op)`，未像 `stage_view.go:93` 那样在毛玻璃态跳过，直接制造顶栏与主体间的水平断层。
3. **侧栏内容仅 12px 微移，95% 行程靠硬裁切完成（且与 `#006` 同处改动点）**
   - `internal/app/sidebar/rail/sidebar_shell.go:268-275`：`sidebar-content` 仅用 `ui.LivePose` 左移 `X: -12 * (1 - op)`（总位移 12px 对比约 260px 收缩宽度），视觉上文字几乎静止被右侧 `main-frame` 硬裁切。
   - **关键协同关联（`#006` & `#005`）**：此处的 `sidebar-content` 逐帧分数 `ui.LivePose{X: -12*(1-op)}` 同时也是 [`#006`](006-20261209-1018-sidebar-toggle-500pct-cpu-transform-clip.md) 侧边栏收起/展开动画期间 CPU 飙升 500%+ 的直接触发点（与 [`#005`](005-20261209-1015-gradient-mask-cpu-clipmask-30fps.md) 侧栏 `el.Mask` 及多层嵌套分数裁剪叠加）。三者共享 `sidebar_shell.go:254-283` 改动面，应合并设计、协同落地。

---

## 同类波及面排查（Sibling Sweep）

| 源码位置 | 组件 / 场景 | 裁决 | 依据 |
|---|---|---|---|
| `internal/app/sidebar/rail/sidebar_shell.go:260-275` | 左侧边栏主体 `sidebar-body` / `sidebar-content` | **真问题（唯一命中）** | 毛玻璃态仍叠 `WindowOuterColor(true).Alpha(1-op)` 且未覆 `sidebar-top-spacer` |
| `internal/app/shell/stage_view.go:93` | `buildStageTopSlot` 顶部过渡槽 | **安全（直接反证）** | 已显式通过 `!vibrancy.Peek()` 在毛玻璃态关闭 `DrawOver` 叠色，反证 `sidebar_shell.go:263` 遗漏保护 |
| `internal/app/panel/frame/panel_view.go:164-168` | 右侧面板展开/收起遮罩 | **安全** | 运行在不透明 `p.Shell` 上叠 `p.Shell.Alpha(...)`，无毛玻璃二次叠白断层 |
| `internal/app/panel/frame/panel_stacked.go:179-184, 234-238` | 堆叠子面板过渡遮罩 | **安全** | 同为不透明 `p.Shell` 叠色，无毛玻璃断层 |
| `internal/app/shell/stage_view.go:90` | 舞台容器过渡叠层 | **安全** | 不透明 `p.Shell` 叠色，无毛玻璃断层 |
| `internal/app/sidebar/rail/sidebar_body_slide.go` | 侧栏内部主体切页过渡 | **安全** | 使用真透明度淡入淡出，无 `DrawOver` 叠底色 |

结论：`internal/app/sidebar/rail/sidebar_shell.go:261-275` 为全仓唯一毛玻璃二次叠白断层点。

---

## 建议修复方向与待确认点

- **视觉与架构约束（关联 `VibrancyHUD` 背景附注与 `#005` / `#006`）**：
  - 由于默认启用 `VibrancyHUD`（`internal/app/shell/run.go:202-204` / `internal/app/state/prefs/preferences.go:189-190`），侧栏背景为半透明实时模糊，**严禁使用纯色 `DrawOver` 伪造淡隐**，也严禁在重构动画时对整棵 `sidebar-content` 保留逐帧分数 `LivePose{X}` 或引入新的 `el.Mask(LinearGradient)`。
- **待确认交互方案（需与用户拍板后实现）**：
  - **方案 A**：去掉 `DrawOver` 二次叠色，改为侧栏内容随容器同步平滑滑出/滑入 + 真透明度淡隐（若走离屏 `Effect` 需校验尺寸与毛玻璃合成，并确保不触发 `#006` 的分数裁剪回退）。
  - **方案 B**：去掉 `DrawOver` 二次叠色，侧栏内容贴合左缘保持整数像素稳定布局，配合轻量右缘视觉过渡消除硬白切与水平色差断层（同时天然规避 `#006` 的逐帧分数平移）。

---

## 修复与验收任务清单

- [x] 移除 `sidebar_shell.go:260-265` 在毛玻璃模式下的二次叠色 `DrawOver`（参考 `stage_view.go:93`），彻底消除明/暗毛玻璃下顶栏 42px 与主体的水平色差断层。
- [x] 与 `#005`、`#006` 协同重构 `sidebar_shell.go:254-283` 的 `buildSidebarLive` 过渡实现，消除文字被白卡片硬白切，且同步消除整树逐帧分数 `LivePose{X}` 导致的 500%+ CPU 退化。
- [x] 补齐明暗双主题 × 毛玻璃开关（`Vibrancy` 开/关）四组合无头测试与后台 E2E 展开/收起逐帧截图核验。

---

## 修复落盘与实测验收结果

- **修复提交**：`a20e1ea8`（主修复；辅以集成微调 `a8c4fe9e`），验收基线 `HEAD=a8c4fe9e` / `mygo@v1.0.0-beta.8`，验收时间 `2026-12-09 12:20`。
- **核心改动**：在 `internal/app/sidebar/rail/sidebar_shell.go`（`buildSidebarLive`）中，毛玻璃态（`vibrancy.Peek() == true`）彻底关闭 `sidebar-body` 的 `DrawOver` 二次叠色（对齐 `stage_view.go:93`），并移除 `sidebar-content` 的逐帧分数 `ui.LivePose{X}`，改为外框整数宽 + `s.Align(s.End)` 靠右贴合纯布局整数滑出（零 `Transform`、零全栏 `.Opacity`）。
- **自动化门禁与回归测试（`#33`）**：新增 `TestSidebarToggleVibrancyNoWhiteClipAndSmoothSlide`（明/暗 × 毛玻璃/实底 4/4 PASS，`0.13s`）；`GOWORK=off make check`（全静态门禁 + 407 项 `shell` 单测 + Windows 交叉编译）与 `make race-changed`（32/32 改动子包）全绿。
- **真机 Metal 与双主题 E2E 视觉审计（`#34`）**：1322×923 Retina（2644×1846）默认 `VibrancyHUD` 后台隐藏进程抓帧核验 **PASS**——浅/深双主题下侧边栏收起与展开中途帧均整体平滑滑移、无文字原地硬切，顶栏 42px 与下方主体色泽连续 0 水平白切断层；连续 7 次收起/展开 `raster.(*clipMasker)` 与 `waitLast` 均降至 `0`，大窗 CPU 峰值由 `500%+` 降至 `avg 4.2% / max 9.9%`。
