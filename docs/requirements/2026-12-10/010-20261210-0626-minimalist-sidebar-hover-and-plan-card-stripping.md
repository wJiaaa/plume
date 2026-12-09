# 需求 #010：侧边栏悬停卡片与计划卡片「极致极简再减法」（2–3 行悬停摘要、去计划总报告并完结自动消失、去执行底栏与去右侧栏自动联动）

- **创建时间**：`2026-12-10 06:26`
- **优先级**：**P0**（高频主工作流交互降噪与极致克制极简体验）
- **状态**：`[x] 已实现`（`2026-12-10 07:22` 批次 10 协同 P0 缺陷 `#026` / `#027` 全部落地，实机后台 `-tags=e2e` Metal 2× 双主题 + 完整 `shell` 2× 双主题验收与全量门禁 100% PASS）
- **核验基线**：初始基线 `HEAD=69d9dcd3` → 终验闭环 `HEAD=dba311ee` / `github.com/egoist/mygo@v1.0.0-beta.8`
- **交付提交**：`4d14db51`（`#010-A`）/ `c76f1b22`（`#010-B/C/D`）/ `dba311ee`（清理 `cards.Host.OpenPlanPanel` 死字段与旧测对齐）

---

## 一、需求目标与四项极简减法规格

在批次 8 需求 `#008` 完成首轮去过度设计后，结合高频真机使用反馈进一步做极致减法，去除所有与主对话流心智相悖的冗长报表、多余操作栏和打断式侧栏联动：

### `#010-A` 侧边栏会话悬停卡片极致极简化（仅留 2–3 行）
- 彻底删除 `未定价`、`主会话缓存命中`、`读缓存`、`输入/输出拆分`、`主会话/侧边聊天` 子插件网格以及 `chat-<uuid>` 临时工作区 UUID 乱码；
- 仅保留清爽的 2–3 行（严格遵守零重建中英文 `locales.Messages` 契约，不在构建体直读 `c.Locale()`）：
  1. **第 1 行（主信息）**：完整会话标题（最多 2 行折行）+ 相对更新时间（如 `1 天前`）；
  2. **第 2 行（条件展示）**：已注册真实所属项目名（严密屏蔽任何 `chat-*` 临时工作区路径/目录名；无真实项目时整行隐藏不留空白）；
  3. **第 3 行（条件展示）**：单行轻量统计摘要（如 `1 轮 · 28 步 · 265.2k tokens`，仅当真实计费金额 `> 0` 时末尾轻带价格，未定价绝不展示占位文案，全零则省略）。

### `#010-B` 彻底删除计划总报告 + 计划全部完成后自动平滑消失
- 彻底删除计划卡片灰底总报告区块、绿框「验证结论」、「已完成，耗时… / 查看完整报告 ↗ / 核心产出」及右侧 `panel/plan` 冗余完成总报告视图；
- 当统一计划（`UnifiedPlan`）进入 `PhaseDone`（即使携带完整 `PlanReport`）或纯 `todo_write` 全部步骤完成时，计划卡片自动平滑退场并彻底卸载停靠槽位节点，不再常驻占据对话流或输入框上方空间，底部停靠区高度 `dockH` 精准回落为纯输入框高度（`0.0px` 空白占位、零多余 8px gap）。

### `#010-C` 彻底取消计划卡片执行/暂停态底栏（仅保留 Draft 草案审核操作栏）
- 删除执行态与暂停态底部 Footer（无「正在执行第 X 步 / 停在第 X 步 / 已暂停于第 X 步」、无「暂停 / 继续」按钮与底部留白），最后一行步骤直接清爽收底；
- 仅在 `Draft` 草案审核态保留 `+ Add step` / `Keep planning` / `Approve plan` 三操作底栏，批准进入 `Running` 后优雅折叠为 0 高度。

### `#010-D` 彻底取消点击计划步骤弹出右侧「计划」侧边栏 & 取消草案/执行自动弹出右侧计划栏
- 点击计划卡片任意步骤（Running 态展开/折叠子项明细、Draft 态原地编辑）仅在卡片内原地完成（Draft 行尾移除冗余 `›` 详情箭头），**绝不打开或切换右侧「计划」侧边栏**；
- 计划草案到达（`submit_plan`）及批准进入执行态全过程，**绝不自动弹出右侧计划侧边栏**；同时彻底清理卡片层死字段 `cards.Host.OpenPlanPanel`，保留显式手动入口不受破坏。

---

## 二、代码落地与死代码净删清单

1. **`#010-A` 侧边栏极简悬停卡片（`4d14db51`，协同 `#027`）**：
   - **删除死代码文件（1）**：`internal/app/sidebar/sessions/sidebar_session_card_plugins.go`（-181 行，彻底移除子插件统计网格与子会话汇总查询）；
   - **生产改动**：`internal/app/sidebar/sessions/{sidebar_project_card.go,session_cost.go,sidebar_session_card.go,entry.go}`、`internal/app/state/sidebar.go`、`internal/app/sidebar/rail/sidebar_rows.go`、`internal/app/sidebar/projects/sidebar_projects.go`；
   - **单测新增与对齐**：`internal/app/sidebar/sessions/sidebar_hover_card_regression_test.go`、`sessions_hover_running_test.go`、`internal/app/state/sidebar_hover_card_test.go`、`internal/app/shell/{regression_ui_smoke_test.go,sidebar_session_test.go}`。
2. **`#010-B/C/D` 计划卡片极致减法与死字段收口（`c76f1b22` + `dba311ee`，净删 948 行代码）**：
   - **删除死代码文件（2）**：
     - `internal/ui/molecules/agentplan/plan_report.go`（-288 行）；
     - `internal/app/panel/plan/panel_plan_detail_report.go`（-308 行）；
   - **L2 `internal/ui/molecules/agentplan/`**：`plan_card.go`、`plan_footer.go`、`plan_model_helpers.go`、`plan_types.go` 移除 `ReportData`、`Snapshot.Report`、`Options.ReportOpen`、`Callbacks.OnOpenReport`、`buildExecFooterBar`、`OnPause`/`OnResume`/`Hooks.StatusText`/`HasHeadAction`/`ActiveStepNum`/`formatFooterStatusText` 等死结构与分支；`buildPlanFooter` 改为仅 Draft 态 `springCollapse` 渲染，`StatusCompleted` 自动平滑退场至 0 高度；
   - **L3 `internal/app/chat/transcript/cards/`**：`entry.go` 彻底删除死字段 `Host.OpenPlanPanel`；`todo_card.go`、`todo_card_mark.go`、`group_merge.go` 实现 `isUnifiedPlanDone` / `ShouldEmbedPlanInTranscript` / `HasDockedComposerPlan` / `buildTodoSlot` 完成态平滑退场归零，移除 `openRightPlanPanel` / `onSelectStep` / `OnOpenReport` / `triggerTodoPause`；
   - **L3 `internal/app/panel/plan/` 与 `internal/app/shell/`**：删除 `computePlanCounts`、`collectAllPlanFiles`、`planSmoothCollapse`、`EnsureUnifiedPlanPanel`、`ensureUnifiedPlanPanel`、`showReport` 分支与 `turnhost/human_request.go` 草案到达自动调 `OpenPlanPanel` 逻辑，删除 `wire_desktop_chat.go` 冗余接线；
   - **回归单测新增与对齐**：新增 `internal/ui/molecules/agentplan/minimal_strip_010_test.go`、`internal/app/chat/transcript/cards/todo_card_010_regression_test.go`，并同步更新 `todo_card_substeps_test.go`、`todo_card_test.go`、`panel_plan_detail_test.go`、`turnhost_races_test.go`、`unified_plan_006_e2e_test.go`（Draft/Running 双态真实点击步骤强断言 `Panels.PanelOpen == false && FindPanelTabByKind(state.PanelPlan) == nil`）及 `internal/app/chat/transcript/approval_ghost_drag_regression_test.go`（对齐 `#010-C` 取消执行底栏后的步骤与禁止文案断言）。

---

## 三、实机 Metal 2× 双主题与全量门禁验收结果（全部 PASS）

1. **零干扰后台 `-tags=e2e` 实机 Metal 2× 双主题 + 完整 `shell` 2× 双主题审图**：
   - **`#010-A` 侧边栏极简悬停**：真实项目行（含正费用）仅 3 行、无任何冗余报表字段；临时工作区（未定价）自动隐藏项目行且 0 泄露 `未定价`/`chat-*`/`主会话缓存命中`/`读缓存`/`$0.00`；
   - **`#010-B` 删总报告与完结归零**：实机 Metal 2× 打开全完成 `todo_write`（含遗留 `report`）会话 `done_todo_slots=0`；`PhaseDone` 携带完整 `PlanReport` 完结后 `baseInputY=663.0 == doneInputY=663.0`（`0.0px` 多余占位），全仓生产代码 0 总报告与绿框验证结论残留；
   - **`#010-C` 取消执行底栏**：浅/深双主题 2× 确认 `Running` / `Paused` 态彻底无底栏、无按钮、无空留白、末步清爽收底；`Draft` 态完整保留 `+ 添加步骤` / `继续规划` / `批准执行`，批准后折叠归 0；
   - **`#010-D` 取消自动与点击弹右侧栏**：实机 Metal 2× 确认点击步骤原地展开子项（`Edited plan_card.go` / `Deleted plan_report.go`）且 `right_plan_panel_opened=0`；整窗 2× 实证草案到达与执行点击步骤全程 `Panels.PanelOpen == false`、`FindPanelTabByKind(state.PanelPlan) == nil`，且 Draft 行尾无冗余箭头。
2. **全量硬核门禁、竞态与性能验收（100% 全绿）**：
   - `bash scripts/ci/check-code-readability.sh --no-baseline`：1,704 手写生产 Go 文件 **0 违规 / 0 豁免**；`--self-test`：**36/36 PASS**；
   - `python3 scripts/ci/lib/audit_mygo10_leftovers.py`（979 文件）：4 项禁止项全 **0**；
   - `GOWORK=off make check`：阶段 1 全部 7 项静态红线（含 `check-file-size` 1,704 文件 ≤ 650 行 0 豁免、`check-app-concurrency` 1,216 文件 + 51/51 自测）+ `pkg` 全量单测 + 非 `shell` 212 包无头单测 + `shell` **416 单测**（含 `TestWiringCompleteOnNewApp` 全绿）+ Windows 双模块交叉编译 **100% PASS**；
   - `GOWORK=off PLUME_FAST_BASE=origin/main make race-changed`：**11 个改动子包**并发 `-race` **11/11 PASS（0 race）**；
   - `GOWORK=off PLUME_PERF_STRICT=1 TestPerf120FPSBudgetsGate`：**4/4 PASS**（`0.17ms / 0.13ms / 1.06ms / 1.14ms`，`previewDrift=0.0px`）；
   - `TestRegressionSmoke`（8 项）+ `TestRegressionLocaleSwitchKeepsWindowView`（9 项）：**100% PASS**。
