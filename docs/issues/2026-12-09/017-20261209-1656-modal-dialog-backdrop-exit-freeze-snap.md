# #017 主设置弹窗及全站 3 处常驻模态窗关闭退场毛玻璃/遮罩死锁与末帧断崖硬切

| 字段 | 内容 |
|---|---|
| 编号 | `#017` |
| 创建时间 | `2026-12-09 16:56` |
| 核验时间 | `2026-12-09 17:07` |
| 代码基线 | `HEAD=e7e7f8f1` / `github.com/egoist/mygo@v1.0.0-beta.8` |
| 优先级 | **P1（高频核心模态弹窗关闭生硬僵硬，相对 MyGo 0.x 基线明显体验回退）** |
| 核验状态 | 已核实（真机 60fps 复现录屏 8 轮关闭 100% 稳定复现 + Retained Mode 源码链路实锤，波及全站 3 处常驻模态窗） |
| 修复状态 | `[x] 已修复`（提交 `b5e0ef24`，2026-12-09 验收 PASS） |
| 来源 | 真机 60fps 复现录屏（`2732×1636`, 9.15s, 549 帧，8 轮开/关完整采帧）+ 源码与提交历史核验 |

---

## 一、真机现象与 60fps 像素量化实锤

对比打开入场（11–12 帧 / ~200ms 卡片与毛玻璃背景 100% 同步丝滑渐变）与关闭退场（全部 8 轮 100% 复现同一故障）：

1. **退场前 5–6 帧（83–100ms），全屏毛玻璃虚化背景 100% 死锁纹丝不动**：
   - 取远离卡片阴影的纯遮罩区测得 `BotBgA` 连续 6 帧钉死在 `1.0008–1.0015`（与稳态全开像素差仅 `0.11`，**淡出进度 = 0%**）；
   - 与此同时设置大卡片自身在变淡微缩（`1.000 → 0.970 → 0.935 → 0.827 → 0.696 → 0.509 → 0.285`），导致卡片视觉上融进一层纹丝不动的死白浓雾里，透不出底层清晰界面。
2. **末帧（16.7ms）整屏断崖蒸发**：
   - 倒数第 2 帧卡片仍残留 **`16.5%–29.9%`** 不透明度，且背后毛玻璃仍停留在 **100% 满浓度**；
   - 下一帧（16.7ms 后）100% 毛玻璃连同 28.5% 卡片残影凭空 1 帧切零，底层边缘锐度瞬间暴增 **9.2×**（`0.200 → 1.845`）、全屏亮度单帧骤降 ~30 阶，观感极其僵硬突兀。

---

## 二、精确源码根因（MyGo 1.0 Retained Mode 回退）

1. **核心根因：常驻模态遮罩 `backdrop.Draw` 在关闭退场时从未被唤醒 `Repaint()`（引入于 MyGo 1.0 迁移 `0a1cda97` / `d94511d6`）**
   - MyGo 0.x Immediate Mode 每帧重建视图，退场首帧必调 `backdrop.Draw` 并续期 `AnimationFrame()`；
   - MyGo 1.0 Retained Mode 下，入场收敛后 `backdrop` 节点进入干净缓存稳态（`n.painted=true, n.dirty=0`）；
   - 点击关闭触发退场时，`theme.BindDialogMotion`（`internal/ui/tokens/theme/scale_fade.go:359-373`）调用 `track.Sync(now, false, ...)` 并将 `animatingSig.Set(true)`：
     - `card` 通过 `ui.Effect` 重新绑定 `card.Effect(...)` → 标记 `dirtyRedraw`，成功持续重绘淡出；
     - **但 `backdrop` 仅绑定了 `.IgnoreInput(leavingReader).AccessHidden(leavingReader)`**（经查 `mygo@v1.0.0-beta.8/ui/accessprops.go:41-84` 仅标 `dirtyAccess`，绝不标 `dirtyPaint`/`dirtyRedraw`），**没有任何响应 `openReader` / `animating` 调用 `backdrop.Repaint()` 的观察器**；
     - 于是 MyGo Retained Painter（`ui/paint.go:381`）在退场 120ms 全程直接 `p.copy` 复用满浓度 `OpEffect(Opacity=1.0, BackdropBlur=4)`，直到定时器卸载 Overlay 瞬间 1 帧硬切！
2. **全仓同根受灾点（共 3 处常驻模态窗全部中招）**：
   1. `internal/app/settings/dialog/settings.go:139-170`（`settings-backdrop`，毛玻璃 `DrawFrostedSurfaceOpacity` — 本次录屏复现点）
   2. `internal/app/desktop/overlays/overlays_cmdk.go:101-118`（`cmdk-backdrop`，半透明遮罩 `painter.Fill`）
   3. `internal/app/panel/skinstudio/panel_skin_studio.go:115-141`（`skin-studio-backdrop`，半透明遮罩 `painter.Fill`）
3. **次级叠加：退场未做 `startPending` 首帧对齐 + 加速曲线末帧断崖（`internal/ui/tokens/theme/scale_fade.go:178`）**
   - `t.startPending = open && cur <= dialogEffectEpsilon` 仅保护入场；关闭瞬间重挂全卡离屏效果 + VSync 等待会吃掉 `15–30ms` 预算，叠加 `EasePlumeIn` 前缓后极陡特性，使 60Hz 倒数第 2 帧仍残 `20%–30%` 透明度时即被卸载切零，放大了关闭的生硬顿挫感。

---

## 三、修复方案

1. **P0 — 统一唤醒全部 3 处常驻模态窗 `backdrop.Repaint()`**：
   - 在 `internal/ui/tokens/theme/scale_fade.go` 封装 `BindDialogBackdropRepaint(backdrop ui.Element, openReader func() bool, animating *ui.Signal[bool])`（稳态期间零开销，状态进入退场或半途折返瞬间立刻调 `backdrop.Repaint()` 唤醒 `backdrop.Draw` 接力 `painter.RepaintNext()` 同步逐帧淡出）；
   - 一次性接入全部 3 处：`settings.go`（`settings-backdrop`）、`overlays_cmdk.go`（`cmdk-backdrop`）、`panel_skin_studio.go`（`skin-studio-backdrop`），并顺查全仓是否还有其他 `BindDialogMotion` 调用点遗漏。
2. **P1 — 补齐退场首帧对齐与自然消散收尾**：
   - 在 `internal/ui/tokens/theme/scale_fade.go` 为稳态全开触发的退场补齐首帧起点对齐（确保不因 `BindDialogMotion` 的 `c.After` 提前消费首帧或抢跑卸载，保证卡片与毛玻璃同步播完柔和尾帧归零后再卸载）；
   - 调优关闭退场曲线与时长（避免倒数第 2 帧残留 `>20%` 不透明度被一刀切零），让弹窗关闭与毛玻璃散开如水雾般自然顺滑（同时保持 `ReduceMotion` 瞬切零拖沓、严守零 `Element.Mask` / 零 `clipMasker`）。

---

## 四、验收标准与实测结果（`b5e0ef24`）

- [x] **先红后绿无头回归测试（覆盖 `Settings` / `Cmd+K` / `SkinStudio` 3 处）**：新增 `settings_backdrop_exit_regression_test.go`、`overlays_cmdk_backdrop_exit_regression_test.go`、`panel_skin_studio_backdrop_exit_regression_test.go` 并扩展 `theme_test.go`，实证 3 处常驻模态遮罩退场逐帧平滑衰减且 `-race` 全绿。
- [x] **半途折返与 16ms×18 帧逐帧审计**：2x 双主题 16ms 序列实测设置弹窗遮罩 `1.000→0.797→0.608→0.437→0.301→0.197→0.125→0.064→0.027→0.008→0`，卡片同步 `1.000→0.896→0.750→0.587→0.427→0.294→0.187→0.102→0.043→0.010→0`；`Cmd+K` 与皮肤工坊同曲线收敛；0 连续多帧死锁、末帧 0.7–1.1%（远低于 15%）、约 160ms 归零。
- [x] **真机后台 E2E 逐帧核验**：明暗双主题下三处模态窗关闭收敛后遮罩归零（0.000 无残雾），中段帧平滑衰减，真机 Metal `sample` `waitLast=0` / `syncAtlas=0`。
