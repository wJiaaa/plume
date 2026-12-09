# #003 输入框上方浮动交互卡入退场 0 动效、稳态闪动与压盖

| 字段 | 内容 |
|---|---|
| 编号 | `#003` |
| 创建时间 | `2026-12-09 09:34` |
| 核验时间 | `2026-12-09 10:28`（最终验收：`2026-12-09 12:20`） |
| 代码基线 | `HEAD=2f455a5b` / `mygo@v1.0.0-beta.4` → 集成验收 `HEAD=a8c4fe9e` / `mygo@v1.0.0-beta.8` |
| 优先级 | **P1** |
| 核验状态 | 已核实（真问题） |
| 修复状态 | `[x] 已修复`（提交 `8ee91684`，验收时间 `2026-12-09 12:20`） |
| 来源 | 桌面端录屏 `iShot_2026-12-09_09.34.11.mp4`、浮动审批卡界面截图与源码核验（既有 `#3`） |

---

## 现象与量化实测证据

1. **入场与退场均只有 1 帧硬切（录屏 `43.083s/46.667s`、`62.517s/64.517s/66.533s`）**
   - 提问卡与审批卡的出现和消失在 60fps 录屏中均仅耗时 **1 帧（16.7ms）**，完全没有入场和退场过渡微动效。
2. **退场瞬间底层出现 2–4 帧残影回闪**
   - 提问卡 1 帧蒸发消失后，紧邻 2–4 帧内底层工具行出现半透明回闪与文字短暂重影。
3. **稳态展示期间原地无故闪动**
   - 卡片稳态显示期间，后台插件刷新或排队数变更会触发整张卡片原地从 `Opacity 0 -> 1` 闪动重建，同时丢失内部 DiffView 滚动位置与输入焦点。
4. **绝对定位硬压盖对话流最末消息（界面截图实证）**
   - 浮动卡片直接压盖在对话流最末消息与工具胶囊上方（例如「询问你 >」下方半露灰边被硬压切过），且对话流滚动到底部后无法继续向上滚出被遮挡内容。

---

## 已核实的源码根因

1. **入场动画被 MyGo 引擎跳过**
   - `internal/app/chat/transcript/chat_follow_release.go:374-399`：外层通过 `ui.Show`（`L379-398`）在展示时临时现建 `approval-float-slot`（`ui.Row`，`L383`）与内层 `ui.Column()`（`L396`），而真正挂 `p.Motion(card, anim.PlumeCollapseTransition())` 的是孙节点 `card`（`internal/app/chat/tools/chat_tools_approval.go:211, 368-382`，具体挂点 `L211`、`L377`）。
   - `github.com/egoist/mygo@v1.0.0-beta.4/ui/transition.go:1155-1190`（`engine.enters`）：第 `L1173` 行要求直接非 group 父节点已布局（`laid == true`）才触发 `Enter` 过渡。首次弹出时新建的父 `Column` 尚未布局（`laid == false`），导致首帧入场动效直接被跳过。
2. **退场动画被双重斩断**
   - `internal/ui/atoms/display/collapse.go:77-87`：`CollapseTransition()` 仅定义了 `Enter: s.Of(s.Y(-4), s.Opacity(0)), HasEnter: true`，**未定义 `Exit`（`HasExit: false`）**，且 `Enter` 的 `Y(-4)` 是向下坠落方向，不符合底部浮卡轻浮上入的直觉。
   - `github.com/egoist/mygo@v1.0.0-beta.4/ui/transition.go:1195-1219`（`engine.leave`，已校正闭合行号至 `L1219`）：第 `L1217` 行对非 `kindGroup` 的 `approval-float-slot`（`ui.Row`）直接调用 `e.remove`，不等内部孙节点完成任何退场过渡。
3. **`approvalBannerKey` 含易变全局状态，诱发稳态销毁重建闪动**
   - `internal/app/chat/tools/chat_tools_approval.go:152-195`：`approvalBannerKey` 将排队数量 `extraCount`（`L156`）与全局插件修订号 `pluginRev`（`L158`）纳入重建键；`targetMemo`（`L189-193`）订阅了 `kit.DomainPlugins`。
   - 卡片稳态展示后父 `Column` 已满足 `laid == true`，此后任意插件心跳或排队数更新都会迫使 `ui.DynamicOn`（`L195`）销毁重建整张 `card`，反而反常触发 `Enter(Opacity 0 -> 1)` 造成原地闪动并丢失 DiffView 滚动位与焦点。
4. **浮动定位与对话流底部留白/遮罩缺乏高度联动**
   - `internal/app/chat/transcript/chat_follow_release.go:386`：`s.Bottom(dockHSig.Get()+8)` 在输入框高度变化时无过渡直接硬跳。
   - `internal/app/chat/transcript/cards/entry.go:101-114, 153-158`：对话流底部羽化遮罩与底部留白函数 `TranscriptBottomInsetWithDock` 均仅感知输入框高度 `dockH`（与 `AgentsBar`），完全未感知浮动审批/提问卡的实时高度。

---

## 同类波及面排查（Sibling Sweep）

| 源码位置 | 交互卡片 / 挂载点 | 裁决 | 影响说明 |
|---|---|---|---|
| `internal/app/chat/tools/chat_tools_approval.go:152-195, 211, 368-382` | 通用工具审批浮动卡 | **主症真问题** | 受全部 4 条根因影响 |
| `internal/app/chat/tools/chat_tools_ask.go:102` | 提问卡（`ask-card-*`） | **100% 同根真问题** | 复用 `styleComposerFloatCard` + `approval-float-slot`，受全部根因波及 |
| `internal/app/shell/builtin/collab/spawnsession/offer_card.go:55` | 开新会话插件询问卡 | **100% 同根真问题** | 经 `chat_tools_approval.go:230` 挂载于同一 `approval-float-slot` 与 `approvalBannerKey` 下，并调用 `PlumeCollapseTransition()` |
| `internal/app/chat/tools/chat_tools_plan.go:110` | 计划审批卡 | **部分同根真问题** | 空会话时走浮动分支同受全部根因波及；非空会话走内联 `ItemPlanApproval`（无 `Exit` 退场动效，但不受 `approvalBannerKey` 重建闪动） |
| `internal/app/chat/composer/chat_composer.go:177-179` | `!FloatingApprovalHost` 回退挂载点 | **部分同根真问题** | 外层 `composer-stack` 常驻故无首帧入场跳过，但共享 `BuildApprovalBannerFor`，仍受 `approvalBannerKey` 稳态闪动与无 `Exit` 影响 |

---

## 建议修复方向与待确认点

- **架构修复方向**：
  1. 将浮动卡外层宿主动效容器改为**常驻挂载**（保证首次弹出前父节点已满足 `laid == true`），并把出入场 `Motion` 提升至受控直接子节点（避免 `ui.Row` 瞬移移除）。
  2. 为底部浮动交互卡定义专属微动效：入场轻浮上入（`Y(+10..12)` + `Opacity 0 -> 1`）、退场轻落淡出（显式 `HasExit: true`），并遵守 `ReduceMotion` 瞬切规范。
  3. 从 `approvalBannerKey` 中彻底剥离 `pluginRev` 与 `extraCount`，改为卡片内部按需响应式读取队列角标与插件卡片数据，保证同一审批/提问卡片生命周期内 **0 重建**。
- **待确认设计点**：
  - **压盖处理方案**：弹出浮动卡时是同步平滑抬高对话流底部留白与底栏联动（确保最末消息可完整滚出至浮卡上方），还是保持纯悬浮覆盖但强化层级区隔与底部背景渐隐。

---

## 修复与验收任务清单

- [x] 改造 `chat_follow_release.go:374-399` 使浮卡外层宿主常驻布局（`laid == true`），并为审批/提问/插件/计划浮卡配置专属底部上入 + `HasExit: true` 轻落退场动效。
- [x] 从 `chat_tools_approval.go:152-195` 的 `approvalBannerKey` 中剥离 `pluginRev` 与 `extraCount`，改为卡片内部响应式订阅，消除稳态闪动与 DiffView 滚动位/焦点丢失（同步覆盖 `chat_tools_ask.go:102`、`offer_card.go:55`、`chat_tools_plan.go:110`、`chat_composer.go:177-179`）。
- [x] 平滑衔接输入框高度变化时的 `Bottom` 跟随，并按确认方案联动对话流底部留白与遮罩（注意与 `#005` 去除对话流 `el.Mask` 后的纯 GPU 边缘方案协同）。
- [x] 补充 `ui.NewTester` 多帧回归测试（覆盖首帧入场过渡、多帧退场动画、触发 `kit.DomainPlugins` 与排队数更新时 `card` 零重建且滚动/焦点保留）+ 后台 E2E 逐帧截图核验。

---

## 修复落盘与实测验收结果

- **修复提交**：`8ee91684`，验收基线 `HEAD=a8c4fe9e` / `mygo@v1.0.0-beta.8`，验收时间 `2026-12-09 12:20`。
- **核心改动**：
  - 在 `internal/app/state/anim/motion_reveal.go` 新增底部轻浮上入 + `HasExit: true` 轻落退场过渡 `FloatCardTransition(reduced)`（兼顾 `ReduceMotion` 负时长瞬切）；
  - 在 `internal/app/chat/transcript/chat_follow_release.go` 将 `approval-float-slot` 与 `approval-float-col` 改为常驻 `.PassThrough(true)` 宿主并实时回写 `cp.SetApprovalFloatH`，同步覆盖审批卡、提问卡、计划卡、`spawnsession` 询问卡与 `!FloatingApprovalHost` 回退挂载点；
  - 从 `approvalBannerKey` 彻底剥离 `pluginRev` 与 `extraCount`，排队角标与 Steward 代管控件改由卡片内部响应式订阅，实现稳态 0 重建、0 闪动、保焦点与 DiffView 滚动位；
  - 新增 `ApprovalFloatHSig` / `EffectiveFloatingDockHeight` / `SmoothFloatingDockBottom` 平滑抬高对话流底部留白并衔接 `CollapseDynamicWithFadeBg`（深色毛玻璃浮卡底边使用 `p.Float`）。
- **自动化门禁与验收结果（`#33`、`#34`）**：新增 `floating_approval_card_regression_test.go` 与 `offer_card_motion_regression_test.go` 全面覆盖多帧入退场、零重建保焦点/滚动位、底部留白联动与 `ReduceMotion` 瞬切；`GOWORK=off make check`（全静态门禁 + 407 项 `shell` 单测）与 `make race-changed` 全绿；后台 E2E 双主题对话流底缘审计 **PASS**（底缝 0 漏字、0 硬切层）。
