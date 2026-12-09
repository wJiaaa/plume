# Issue #027：侧边栏悬停卡片点击瞬间左上角闪屏复活、160ms 退场误杀隔壁行与点击后原行无响应

- **创建时间**：`2026-12-10 06:26`
- **优先级**：**P0**（高频侧边栏交互存在严重左上角闪屏、幽灵复活与 Hover 偶发失效体验缺陷）
- **状态**：`[x] 已修复并验收通过`（协同需求 `#010-A` 落地；已通过 6 项先红后绿回归单测、`-race` 竞态校验、完整 `shell` 1240×760 整窗 2× 双主题 6 步全交互实测审图与全量 `make check` 验收 PASS）
- **核验基线**：初始复现 `HEAD=69d9dcd3` → 终验闭环 `HEAD=dba311ee` / `github.com/egoist/mygo@v1.0.0-beta.8`
- **修复提交**：`4d14db51`

---

## 一、实机复现现象（桌面端 30fps 复现录屏逐帧实锤）

1. **MouseDown 瞬间左上角 `(9, 72)` 闪屏与已淡出旧卡死灰复燃**：
   - 在悬停卡片已展示或刚退场淡出时点击某条会话行，鼠标按下瞬间（MouseDown）卡片突然瞬移至窗口左上角 `(9, 72)` 闪现 1–2 帧；
   - 已处于淡出透明过程中的旧悬停卡片在点击瞬间被瞬间拉回不透明复活闪屏。
2. **Hover 卡片「时有时无」与快速换行被扼杀**：
   - 光标从会话行 A 移开并在 `160ms` 退场窗口内移入隔壁会话行 B 时，行 B 的卡片被莫名扼杀，静止悬停再久也不出现；
   - 点击切换会话收起卡片后，光标留在原行不动或仅微幅移动，长时间停留在原行卡片不再弹出。
3. **底部边界行首帧垂直跳动**：
   - 首次悬停靠近侧边栏底部的会话行时，因定位计算采用硬编码假高度 `224px`（远大于极简卡片真实高度），首帧先被过度顶高、测量完成后再下坠跳动。

---

## 二、源码级根因定位

1. **MouseDown 左上角闪屏与幽灵复活**：
   - `internal/app/sidebar/rail/sidebar_rows.go` 中会话行按下事件调用 `a.DismissSidebarHoverCard()`，但未同步调用 `a.Signals.Notify(kit.DomainOverlays)` 通知外层重算；
   - `internal/app/state/sidebar.go` 中的 `DismissSidebarHoverCard()` 直接将 `hc.ShownRect` 清零、`hc.MeasuredHSig.Set(0)` 并把 `hc.LeavingSig` 反转置回 `false`——在外层 `ui.DynamicOn` 尚未卸载旧卡的帧间隙，卡片基于 `(0, 0)` 与高度 `0` 被 clamp 到左上角 `(9, 72)`，同时已淡出中的旧卡因 `LeavingSig` 翻转为 `false` 被拉回 `Opacity=1` 复活闪现。
2. **160ms 退场定时器无条件清空新行悬停意图**：
   - `internal/app/sidebar/sessions/sidebar_session_card.go` 中的 `leaveSidebarHoverCard` 在 160ms 退场回调到期后无条件调用 `a.DismissSidebarHoverCard()`，直接抹掉了用户已移入的新行 B 的 `hc.HoverKind` / `hc.HoverID`，扼杀了行 B 正在计时的 420ms 打开定时器。
3. **点击后 `OnHover` 边沿锁死与硬编码假高度 `224`**：
   - 点击清态后光标仍位于原行内部，MyGo `OnHover` 仅在 `false → true` 边沿触发，因此无法重新调度弹卡；
   - 卡片首帧定位在未完成首次布局测量前使用硬编码 `224px` 假高度参与底部边界 clamp，与精简后 `~42–105px` 的真实卡片高度落差过大导致首帧垂直跳动。

---

## 三、状态机根治与动效升级（`4d14db51`）

1. **三层状态机严格隔离与无损退场（`internal/app/state/sidebar.go`）**：
   - 将 `SidebarHoverCardState` 彻底隔离为三层：
     - **悬停意图层**：`HoverKind` / `HoverID` / `HoverRect` / 单调递增 `HoverGen`；
     - **光标驻留与点击抑制层**：`Pointer*` / `ClickSuppressed*`（150ms 点击保护窗）；
     - **展示与退场层**：`ShownKind` / `ShownID` / `ShownRect` / `Leaving` / `LeaveGen` / `MeasuredHSig` / `LeavingSig`。
   - `DismissSidebarHoverCard()` 仅清空展示与待开身份并同步通知 `DomainOverlays`，**严禁清零 `ShownRect`、严禁重置 `MeasuredHSig` 为 `0`、严禁将 `LeavingSig` 反转回 `false`**；
   - 新增 `PressSidebarHoverCard` 供会话/项目行 `PointerPress`/`OnPress`/`OnClick` 统一调用（`internal/app/sidebar/rail/sidebar_rows.go`、`internal/app/sidebar/projects/sidebar_projects.go`、`internal/app/sidebar/sessions/entry.go`）：稳态卡片保持原锚点原地平滑淡出（140ms，`ReduceMotion` 瞬卸），若已处于 `Leaving=true` 淡出态则严格保持 `Leaving=true` 绝不复活。
2. **旧行退场零误杀 + 60ms 跨行顺滑接力 + 点击保护窗微移恢复（`internal/app/sidebar/sessions/sidebar_session_card.go`）**：
   - `finishHoverCardLeave` 到期时仅执行 `clearShownHoverCardOnly()` 卸载旧卡，**严禁触碰新行 B 的 `HoverKind` / `HoverID` / `HoverGen` 与待开定时器**；
   - 卡片已展示或处于退场窗口内移入隔壁行时启用 **`60ms` 短防抖原地接力切换**，单卡外壳按 `SidebarHoverCardKind` 原地复用（`Position: true` + `Opacity`/`Pose` 平滑过渡，实时热响应 `a.ReduceMotion() || theme.ReducedOf(r)()`，严守 `theme.MotionAttr` / `theme.AnimatePoseOrInstant` 契约）；
   - 行级 `shell.OnPointerMove` 接入极轻量 O(1) 早退 `MoveSidebarHoverCard`：点击后 **150ms 保护窗**内绝不回弹遮挡点击反馈，保护窗结束后行内轻微移动（`≥ 3px`）或离行再入即可恢复 420ms 弹卡。
3. **动态估算高度消除首帧假高度 `224` 垂直跳动**：
   - 使用 `estimateSessionCardHeight`（按实际展示行数估算 `~42–105px`）取代硬编码 `224`，从源头消除底部行首帧垂直大跳动；同步清理废弃子插件网格死代码文件 `internal/app/sidebar/sessions/sidebar_session_card_plugins.go`（-181 行）。

---

## 四、回归测试与 2× 整窗实测验收（全部 PASS）

### 1. 新增与对齐先红后绿回归单测（6 项核心回归）
- `TestDismissSidebarHoverCardPreservesRectAndLeavingSignal`（`internal/app/state/sidebar_hover_card_test.go`）
- `TestHoverCardMouseDownKeepsAnchorAndNoGhostRevival`（`internal/app/sidebar/sessions/sidebar_hover_card_regression_test.go`）
- `TestHoverCardLeaveADoesNotKillRowBAndRelaysSmoothly`（`internal/app/sidebar/sessions/sidebar_hover_card_regression_test.go`）
- `TestHoverCardClickSuppressionAndMoveWakeUp`（`internal/app/sidebar/sessions/sidebar_hover_card_regression_test.go`）
- `TestHoverCardBottomRowInitialHeightNoLargeJump`（`internal/app/sidebar/sessions/sidebar_hover_card_regression_test.go`）
- `TestMinimalSessionHoverCardContentAndWorkspaceFilter` / `TestSessionHoverCardOmitsPluginGridAndShowsMinimalSummary`（`internal/app/sidebar/sessions/`，同步覆盖 `#010-A` 极简 2–3 行内容与中英文零重建切换）

### 2. 完整 `shell` 1240×760 整窗 2× 浅/深双主题 6 步全交互实测审图
1. **悬停行 A（真实项目 + 真实费用）**：仅渲染 3 行（完整标题+相对时间、项目名、轻量摘要+价格），零冗余字段；
2. **160ms 内从行 A 快速切入行 B（临时工作区 + 未定价）**：跨过 230ms 后行 B 顺滑接力显示、隐藏项目行，绝无旧行退场误杀；
3. **显示态按下 MouseDown**：逐帧保持原行锚点原地淡出，**0 左上角 `(9, 72)` 闪屏**，MouseUp 后干净卸载；
4. **点击后原行恢复**：过 150ms 保护窗后在原行微移 `+8px` 正常唤醒弹卡，绝不永久锁死；
5. **刚淡出态按下 MouseDown**：保持 `Leaving=true` 完成退场，**0 闪屏、0 旧卡幽灵复活**；
6. **底部边界行定位**：行 `Y=687.0` 对应卡片首帧 `Y=715.4` → 收敛 `Y=715.2`（垂直跳动仅 **`0.2px`**，零大跳动、零裁切）。

### 3. 全量门禁与竞态验收
- `bash scripts/ci/check-code-readability.sh --no-baseline`（1,704 手写生产文件 **0 违规**）、`--self-test`（**36/36 PASS**）、`audit_mygo10_leftovers.py`（4 项全 **0**）；
- `GOWORK=off make check` 全绿、`PLUME_FAST_BASE=origin/main make race-changed`（含 `state`、`sidebar/sessions`、`sidebar/rail`、`sidebar/projects` 等 11 改动子包 0 race）、`PLUME_PERF_STRICT=1 TestPerf120FPSBudgetsGate` 4/4 PASS、`TestRegressionSmoke`（8 项）+ `TestRegressionLocaleSwitchKeepsWindowView`（9 项）全绿。
