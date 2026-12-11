# `#031` 切换会话时出现明显拖影及不自然的跨帧内容排版跳变状态

> **创建时间**：`2026-12-11 03:53`  
> **优先级**：**P0**  
> **状态**：`[x] 已修复`  
> **完成进度**：**`12 / 12`（`100.0%`）**  
> **关联模块**：`internal/app/chat/transcript`、`internal/app/chat/transcript/cards`、`internal/app/chat/composer`、`internal/app/shell`、`internal/app/panel/frame`、`internal/ui/engines/richinput`

> **进度维护要求（Agent 必读）**：每完成并验证通过下方 TodoList 中的一项，必须立即勾选 `[x]`、同步更新上方「完成进度」计数与百分比；全部完成后必须同步更新 `docs/issues/todolist.md` 总览表与分项摘要状态。

## 1. 问题现象

在左侧边栏点击不同会话进行来回切换（特别是两个会话在「是否有底部停靠 Agent Plan 计划卡 / 排队消息卡」「右侧面板宽度或开合状态 / 标签组合」「输入框占位符 vs 幽灵跟进建议词」上存在差异时），主工作区出现两类非常明显的视觉缺陷：
1. **明显的残影与叠字拖影（Ghosting）**：切换瞬间底部输入框内部与正上方停靠区出现旧会话文字/提示词与新会话幽灵建议词重叠、旧卡片残影滞留淡出；
2. **不自然的跨帧分段变形与排版跳动**：新会话正文虽然已切上屏，但随后数帧至 `180–320ms` 内，对话流底部留白与防漏字遮罩条继续缓慢滑落、正文气泡与悬浮输入框发生二次左右缩进跳变、右侧面板宽度或开合状态异步滑移挤压主舞台。

## 2. 源码级根因定位

经逐帧比对会话切换渲染管线与源码，定位到 **5 条相互叠加的根因链**：

1. **主窗格跨会话共享 `*pane.ChatPane` 的 `ComposerDockH` / `ApprovalFloatH` 未在切会话时同步重置，触发 `180ms` 跨会话假缩回动画**：
   - `internal/app/chat/transcript/chat.go:108-123, 155`：`stageMemo` 的 `chatPaneStageKey` 包含 `sessionKey: sv.UiKey()`，每次切会话整棵 `buildChatStageWithDock` 被 `ui.DynamicOn` 销毁重建；但传入的 `cp` 是同一个主 `*pane.ChatPane` 实例。
   - 当从带有底部停靠 Agent Plan 卡/排队条的会话 A（`cp.ComposerDockH ≈ 290px`）切到无停靠卡的会话 B（目标 `dockH ≈ 116px`）时，`cp.ComposerDockH` 首帧仍残留着会话 A 的 `290px`！
   - 新挂载的 `SmoothEffectiveFloatingDockHeight`（`internal/app/chat/transcript/cards/entry.go:221-244`）在首帧 `initH := readRaw()` 读到旧值 `290px` 并置 `measured = true`；第 2 帧新输入框测出 `116px` 时，因 `target (116) < cur (290)` 判定 `instant = false`，**在会话 B 中错误播放了 `180ms` 的 `shrinkAnim` 高度回落动画**，连带驱动对话流底部留白与底部实底遮罩 `botClear = dockH - 6`（`cards/entry.go:82`）在切入后持续滑移！
2. **右侧面板开合与环境/计划停靠栏未区分「用户手动开关」与「切会话状态恢复」，误触发 `280–320ms` 弹簧挤压动画**：
   - `internal/app/shell/sessionctl/session_nav.go:111` 调用 `deskwin.RestoreSessionPanelState` 恢复目标会话保存的 `PanelOpen`、`Maximized` 与面板宽度（`panel_view.go:236` `sessionPanelPreferredWidth`）。
   - `internal/app/shell/view.go:164` 的 `panelOpenAnim`（`320ms` Spring）与 `internal/app/chat/transcript/chat.go:332-338` 的 `dockProgress`（`280ms` Spring）无视此次变化是由 `CurrentID` 会话切换引起的，在新会话内容已上屏后仍执行长达 `280–320ms` 的横向滑入/滑出与半透明遮罩渐变（`panel_view.go:163`），造成主对话列与底部悬浮输入框逐帧横向挤压重排。
3. **`paneW` / `MainColWidth` 依赖 `DrawOver` + `c.Post` 异步滞后 1–2 帧回写，导致首帧与次帧宽度二次跳变**：
   - `internal/app/chat/transcript/chat.go:97-105` 在 `DrawOver` 中通过 `c.Post(func() { paneW.Set(r.W) })` 延后一帧更新宽度；`chat.go:370-374` 又通过 `ui.Watch(stageSize.Get().Width, curDockWMemo.Get())` 延后写入 `cp.SetMainColWidth(...)`。
   - 当会话 A 与会话 B 拥有不同的右侧面板宽度（`SessionPanelState.Width`）或右侧停靠态时，`buildComposerFor`（`chat_composer.go:46, 115` `ChatColumnInsets`）与消息列表在切入首帧先按旧宽度排版，第 2 帧才跳到新宽度，产生肉眼可见的水平抽动。
4. **`HasExit: true` 退场动效与输入框空态提示层在切会话/销毁瞬间产生跨会话残影叠绘（Ghosting）**：
   - `internal/app/chat/composer/composer_queue_strip.go:142`（`queue-strip` 挂 `theme.MotionAttr(motion.CollapseSpec())`）、`internal/app/chat/transcript/chat.go:223, 263`、`internal/app/chat/transcript/chat_transcript.go:564`（`BackToLatestTransition()`）以及 `internal/app/chat/transcript/cards/todo_card.go:295-332`（`exitProg`）：当会话切换或父容器重挂时，带退场过渡的层进入 `flagExiting` 半透明驻留 `160–220ms`，与新会话的新卡片/输入框同屏叠印成拖影。
   - 同时在 `internal/ui/engines/richinput/ghost.go:54-112` 中，切换会话瞬间 `Placeholder`（自绘 `ph.Draw`）与 `GhostSuggestion`（`ui.Show` 切换 `ui.Text` + `Tab` 徽标）在同一绝对定位行内切换，若外层经历退场重挂或同帧信号未原子对齐，旧提示文本与新幽灵建议词在输入框内出现瞬态重影。
5. **`mode == 2` 会话间切换全树销毁重建 `buildChatStageWithDock` 与 `richinput.View`**：
   - 两个均已加载完成的普通对话（同为 `mode == 2`）之间切换时，因 `chatPaneStageKey` 绑定了 `sessionKey`（`chat.go:118-123`），连带整个 `composer-float-host`、`composer-card`、工具栏与 `richinput` 全部被销毁重建，不仅放大了首帧未测量跳变，还触发无谓的焦点重绑与子树 GC。

## 3. 修复方案与设计准则

**核心交互铁律：会话切换（Session Switch）属于「上下文空间瞬切」，而非「当前会话内局部控件开合」——切会话那 1 帧必须干净利落、零跨会话拖影、零多帧布局蠕动。**

1. **引入会话切换瞬切门控（Session-Switch Instant Snap）**：
   - 在 `shell/view.go`（`panelOpenAnim`、`panelMaxAnim`）与 `transcript/chat.go`（`dockProgress`）中追踪当前激活会话 ID（`lastSessionID`）：凡是与 `CurrentID`（或 `cp.SessionID`）变更同帧发生的 `panelOpen` / `wantPanelMax` / `dockWant` 变化，一律走 `Jump` 单帧瞬切到位，仅在同一会话内用户主动点击面板开关或计划卡自然生成/完结时播放弹簧过渡。
2. **切会话同步预置几何与重置跨会话高度缓存**：
   - 在 `sessionops.PrepareSessionSwitch` / `commitSessionSwitch` 切换窗格 `SessionID` 时，同步根据目标会话的预知面板开合与宽度预置 `ChatSplit.StageW` / `cp.StageW` 与 `MainColWidth`，并将 `cp` 上跨会话复用的瞬态高度信号（`ComposerDockH`、`ApprovalFloatH`、`ApprovalExiting`）重置为未测量初态（或 `SmoothEffectiveFloatingDockHeight` 感知 `sessionID` 变更立即重置 `measured = false` 并首帧 `Jump`），彻底消灭 `180ms` 跨会话底栏回落蠕动。
3. **阻断切会话路径上的一切 `flagExiting` / `exitProg` 幽灵残影**：
   - `todo_card.go:295-332`（`buildTodoSlot`）、`composer_queue_strip.go:142`、`FloatCardPresence` 等所有输入框上方内联/浮动卡：一旦检测到所属 `sessionKey` 切换或窗格会话易主，强制 `instantExit = true` / `exitProg.Jump(0)` 单帧干净卸载，严禁旧会话的计划卡、排队卡、审批卡、回到底部按钮在新会话画面上残留任何 1 帧半透明退场幽灵。
4. **底部输入框跨会话稳态复用与幽灵建议层零叠字切换**：
   - 将底部 `composer-float-host` 从按 `sessionKey` 销毁重建的 `stageMemo` 中解耦（或在 `mode == 2` 间保持输入框外壳常驻、仅响应式切换绑定会话草稿与上方会话插槽），并确保 `richinput/ghost.go` 在切换会话草稿、`Placeholder` 与 `GhostSuggestion` 时同帧原子互斥重绘、零新旧文字叠影。

## 4. 逐项执行 TodoList（共 12 项 · 当前 `12 / 12` · `100.0%`）

### Phase A：切会话面板/停靠栏单帧瞬切与首帧精确几何预置（4 项）
- [x] **A1**：修改 `internal/app/shell/view.go` 中 `panelOpenAnim` 与 `panelMaxAnim`，记录上次渲染的 `CurrentID`；当检测到会话 ID 切换引起 `panelOpen` 或 `wantPanelMax` 变更时，当帧强制 `Jump` 到目标值（`0` 或 `1`），禁止切会话触发 `320ms` 右侧面板横向滑移动画。
- [x] **A2**：修改 `internal/app/chat/transcript/chat.go` 中 `dockProgress`（`:332-338`），当 `cp.SessionID` 发生切换时立即 `Jump` 至新会话 `dockWantMemo` 目标值，消除 `280ms` 右侧环境/计划停靠栏跨会话挤压动画。
- [x] **A3**：优化 `internal/app/chat/transcript/chat.go` 中 `paneInitialWidth`、`readRawW` 与 `cp.SetMainColWidth` 同步时机：在会话切换同帧直接基于 `vs.stageW()`（已知目标会话 `PanelOpen` 与 `sessionPanelPreferredWidth`）同步算出首帧精确 `MainColWidth` 与 `ChatColumnInsets`，消除 `DrawOver` `c.Post` 导致的第 2 帧水平缩进跳动。
- [x] **A4**：在切换会话恢复 `RestoreSessionPanelState`（`internal/app/desktop/windows/windows.go` 与 `session_nav.go`）时同步刷新舞台目标几何，确保左右面板与中栏对话区在第 1 帧一次性对齐终态宽度。

### Phase B：根治跨会话 `ComposerDockH` 高度污染与残影拖影（5 项）
- [x] **B1**：在窗格切换 `SessionID` 时重置或隔离 `cp.ComposerDockH` / `cp.ApprovalFloatH` 测量世代，并修改 `internal/app/chat/transcript/cards/entry.go` 中 `SmoothEffectiveFloatingDockHeight` 与 `SmoothFloatingDockBottomWithFreeze`：会话切换后首次测量无论增高还是变矮一律 `instant = true`（`smooth.Jump(target)`），根除 `180ms` 底栏留白与实底遮罩滑落。
- [x] **B2**：修改 `internal/app/chat/transcript/cards/todo_card.go`（`buildTodoSlot`），当 `cp.SessionID` != 卡片绑定的 `sid` 时强制 `exitProg.Jump(0)` 单帧卸载，严禁旧会话的 Agent Plan / Todo 卡片在新会话上播放退场动画。
- [x] **B3**：审查并收敛 `internal/app/chat/composer/composer_queue_strip.go:142`、`chat_transcript.go:564` 等处的 `theme.MotionAttr` 退场条件：在同一会话内折叠/消隐保持柔和过渡，在会话切换时禁止 `flagExiting` 跨会话残留拖影。
- [x] **B4**：重构 `internal/app/chat/transcript/chat.go` 与 `internal/app/chat/composer/chat_composer.go` 的挂载粒度：在 `mode == 2`（普通对话态）跨会话切换时复用常驻底部输入框外壳（响应式切换草稿同步、模型标签、工具栏与上方会话扩展槽），避免整棵 `composer-card` 与 `richinput` 销毁重建造成闪烁。
- [x] **B5**：加固 `internal/ui/engines/richinput/ghost.go` 中 `buildGhostSuggestionOverlay`：确保 `GhostSuggestion` 与 `Placeholder` 严格互斥且在会话草稿切换同帧立即同步 `Repaint()`，消除旧运行态占位符（或旧步骤文本）与新会话幽灵提示词 `Tab 填入` 的瞬态重影。

### Phase C：逐帧无拖影回归测试与真机录屏级审计（3 项）
- [x] **C1**：在 `internal/app/shell/` 新增 `ui.NewTester` 逐帧会话切换回归单测（先红后绿）：构造「会话 A（含运行中 Agent Plan 停靠卡 + 宽右侧双面板 + 运行态占位符）↔ 会话 B（无停靠卡 + 窄右侧面板 + 幽灵跟进建议词）」来回切换，断言切换后第 1 帧（`t=0ms`）至第 15 帧（`t=240ms`）期间：① `stageW`、`MainColWidth`、`composer-card.Bounds()` 与 `effDockH` 全程恒定 **`0.0px` 跨帧蠕动**；② 零旧会话残留文本节点（`HasText` 旧计划/旧提示词在第 1 帧即严格为 `false`）。
- [x] **C2**：验证同一会话内手动点击右侧面板开关、同一会话内计划卡完成自动收起、审批卡弹出/关闭的丝滑微动效 100% 完好无退化，且 `TestPerf120FPSBudgetsGate` 4/4 达标。
- [x] **C3**：全量静态/竞态门禁与后台隐藏 `-tags=e2e` 2× Retina（`2480×1520`）浅/深双主题连续多会话切换（含 5 次连点快切）逐帧审图全部 PASS：切入即时帧与稳态帧 0 旧会话正文/旧子代理/旧计划卡拖影残留、0 新旧标题叠字、0 跨帧横向跳动，底部常驻输入框稳态无闪烁；文档进度已更新至 `12 / 12 (100.0%)`。
