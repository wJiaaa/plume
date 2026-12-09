# #009 点击同意审批后浮动审批卡下坠盖死输入框并向上拖影飘移（含对话流跳滚）

| 字段 | 内容 |
|---|---|
| 编号 | `#009` |
| 创建时间 | `2026-12-09 12:54` |
| 核验时间 | `2026-12-09 13:15` |
| 代码基线 | `HEAD=27e83929` / `github.com/egoist/mygo@v1.0.0-beta.8` |
| 优先级 | **P0** |
| 核验状态 | 已核实（真问题，100% 源码实锤；属于 `#003` 引入 `FloatCardTransition` 150ms 退场后的并发回归） |
| 修复状态 | `[x] 已修复并验收 PASS`（`6a726eb9` + 联动 `117f7997`） |
| 来源 | 桌面端 60fps 复现录屏（`1978×1846`, 9.93s, 596 帧）逐帧取证与源码深挖 |

---

## 现象与量化实测证据

场景：长文本多轮对话主会话底部输入框上方展示展开态浮动审批卡片「允许运行命令?」，底层存在 10 项「待办列表」（`0/10`，审批卡显示期间被抑制隐藏）。用户于 `f_0364`～`f_0368`（`6.050s`～`6.117s`）将鼠标移至审批卡右下角并点击「以后不再问」。

1. **点击同意瞬间（`f_0372`, `6.183s`）：审批卡整体下坠 `+296px` 盖死底部输入框**
   - `f_0371` (`6.167s`)：正常态，审批卡占据 `Y≈54%..86%`（高约 `296px`），底部输入框占据 `Y≈88%..98%`，待办卡片隐藏。
   - `f_0372` (`6.183s`，异常第 1 帧)：10 项「待办列表」卡片（`0/10`，高约 `310px`）瞬间展开于 `Y≈52.5%..86.5%`；同时**旧审批卡整张以近 100% 不透明度瞬间下坠砸到待办卡片正下方（顶边 `Y≈86%`）**，整块压盖遮死底部输入框（`f_0372`–`f_0373` 连续 2 帧输入框完全不可见）。
2. **连续 9 帧 / `150ms` 整卡半透明向上拖影横扫（`f_0372`～`f_0380`, `6.183s`～`6.317s`）**
   - 旧审批卡保留完整尺寸、白色底板、描边、代码块与三枚按钮，以高于待办卡片与输入框的层级，**从 `Y≈86%` 一路向上反向飘移回 `Y≈55.5%`** 并逐帧淡出，全程横扫叠印在输入框（`f_0374`–`f_0376`）与 10 行待办列表（`f_0373`–`f_0380`）之上，直至 `f_0381` (`6.333s`) 才彻底消失：

   | 帧号（60fps） | 时刻 | 审批卡幽灵顶边 `Y` | 估算不透明度 | 遮挡对象 |
   |---|---|---|---|---|
   | `f_0371` | `6.167s` | `54.0%` | `100%`（正常态） | 无（待办被抑制） |
   | `f_0372` | `6.183s` | **`86.0%`（暴跌）** | `~95%` | **完全盖死输入框** |
   | `f_0373` | `6.200s` | `78.5%` | `~90%` | 盖死输入框 + 压底端待办 |
   | `f_0374` | `6.217s` | `70.0%` | `~80%` | 压盖输入框上半 + 下半待办 |
   | `f_0375` | `6.233s` | `64.0%` | `~75%` | 压盖输入框顶边 + 中下待办 |
   | `f_0376` | `6.250s` | `60.5%` | `~60%` | 压盖待办列表大部 |
   | `f_0377` | `6.267s` | `57.5%` | `~45%` | 压盖待办列表主体 |
   | `f_0378` | `6.283s` | `56.5%` | `~35%` | 半透明叠印待办列表 |
   | `f_0379` | `6.300s` | `56.0%` | `~20%` | 浅灰残影叠印待办列表 |
   | `f_0380` | `6.317s` | `55.5%` | `~10%` | 极淡残影 |
   | `f_0381` | `6.333s` | 卸载 | `0%` | 画面恢复洁净 |

3. **并发对话流剧烈上跳再回弹（`f_0373`～`f_0379`）**
   - `f_0373` (`6.200s`) 上方对话消息流突然向上跳滚约 `180–200px`，随后在 `f_0374`～`f_0379` 内剧烈向下回弹回原位。
4. **同类展开压盖瑕疵（`f_0208`–`f_0210` & `f_0307`）**
   - 折叠态审批卡片点击重新展开时，审批卡顶边在 2–3 帧内短暂向上压盖截断上方「等待你的确认」状态行，随后消息流才滞后补滚露出。

---

## 已核实的源码根因（三害叠加）

### 根因 1：MyGo `flagExiting` 跳过流式占位 → 底部锚定父槽高度瞬间坍塌为 `0px`，整卡下坠 `+296px` 盖死输入框
- `internal/app/chat/transcript/chat_follow_release.go:378-397` 将 `approval-float-slot` 设为 **`s.Position(s.Absolute)` + `s.Bottom(bottomReader.Get())` + `s.ZIndex(35)`**（高于 `internal/app/chat/chat.go:332` `composer-float-host` 的 `ZIndex(28)`），且父槽未设固定高度，完全由内部 `approval-float-col` 撑开。
- 点击「以后不再问」后，审批队列清空，`internal/app/chat/tools/chat_tools_approval.go:197-200` 的 `ui.DynamicOn` 卸载审批卡片 `card`；该卡片挂载了 `anim.FloatCardTransition(reduced)`（`internal/app/state/anim/motion_reveal.go:88-112`，`ExitDuration: 150ms`, `Exit: Y(+8), Opacity(0)`）。
- MyGo 引擎 `github.com/egoist/mygo@v1.0.0-beta.8/ui/transition.go:1343` 给退场中的 `card` 打上 `flagExiting` 标记；而 **`github.com/egoist/mygo@v1.0.0-beta.8/ui/layout.go:146-150` 的 `flowFrom` 明确跳过所有 `flagExiting` 节点（退场节点不占父容器流式布局空间）**。
- **直接后果**：在 `f_0372`，`approval-float-col` 与 `approval-float-slot` 的测量高度**从 `~296px` 瞬间坍塌为 `0px`**！由于 `approval-float-slot` 按 `s.Bottom(118px)` 从底边向上定位，父槽顶边坐标 `slot.Y = H - bottom(118) - slot.H(0)` **瞬间向下暴跌 `+296px` 至 `Y≈86%`**；而退场中的 `card` 仍保持相对父槽的旧局部偏移 `y = 0`、旧高度 `296px`，结果整张完整高度的审批卡瞬间坠落到 `Y≈86%..118%`，凭 `ZIndex(35) > ZIndex(28)` 彻底盖死底部输入框！

### 根因 2：`SmoothFloatingDockBottom` 在审批卡 `150ms` 退场期内向上反拉父槽，拽着幽灵审批卡横扫整个待办列表
- 同一帧内审批队列清空后，`internal/app/chat/composer/chat_composer.go:144, 151` 的 `suppressTodo = HasVisibleApprovalBannerFor(...)` 立即变为 `false`。
- `internal/app/chat/composer/todo_card.go:130-145`（及 `todo_card_extract.go:125-175`）中的内联 10 项待办卡片在 `composer-dock` 内瞬间展开，导致 `composer-dock` 高度暴涨约 `+310px`（`chat_composer.go:111` 触发 `SetComposerDockH(110 → 420)`）。
- `chat_follow_release.go:378` 订阅的 `cards.SmoothFloatingDockBottom(dockHSig, 8, ...)`（`internal/app/chat/transcript/cards/entry.go:199-215`，`200ms EasePlumeOut`）在审批卡尚未完成 `150ms` 退场期间，持续将 `approval-float-slot` 的 `s.Bottom` 从 `118px` 平滑上推至 `428px`！
- 于是**已经坍塌为 0px 高、挂着 `ZIndex(35)` 退场审批卡的 `approval-float-slot`，在 150ms 内被向上强行拽升 `310px`**，拖着半透明的整张审批卡从输入框一路向上漂浮横扫过全部 10 行待办列表（`Y: 86% → 55.5%`），形成触目惊心的 9 帧整卡拖影！

### 根因 3：`EffectiveFloatingDockHeight` 双重计费致对话流先上跳 200px 再回弹，且展开滞后致短暂压盖
- `internal/app/chat/transcript/chat_transcript.go:66` 与 `internal/app/chat/transcript/cards/entry.go:170-176, 188-195`：`EffectiveFloatingDockHeight(dockH, floatCardH)` 直接把**实时 `dockHSig`**（待办恢复瞬间跳增 `+310px`）与 **`SmoothFloatingCardHeight`**（`200ms` 缓降的旧审批卡高度，在 `f_0373` 仍残留约 `~260px`）**直接相加**（`420 + 260 = 680px`）。
- 这造成 `ui.List` 底部留白在 `f_0373` 瞬间多撑出约 `260px`，将上方消息流狠狠顶上去 `180–200px`，随后再随 `SmoothFloatingCardHeight` 衰减在 `f_0374`～`f_0379` 剧烈回弹！
- 同理，当折叠态审批卡点击展开时（`f_0208`–`f_0210`、`f_0307`），卡片自身高度先展开，而 `SmoothFloatingCardHeight` 经过 `200ms` 缓动才逐步抬高对话流底部留白，导致卡片顶边在 2–3 帧内短暂向上压盖截断「等待你的确认」。

---

## 同类波及面排查（Sibling Sweep）

| 源码位置 | 交互卡片 / 挂载点 | 裁决 | 影响说明 |
|---|---|---|---|
| `internal/app/chat/tools/chat_tools_approval.go:197-200, 211, 368-382` | 通用工具审批浮动卡 | **主症真问题** | 命中全部 3 条根因；任何在有待办列表时同意/拒绝审批均 100% 复现下坠+向上拖影+跳滚；无待办列表时仍命中根因 1（下坠盖死输入框 150ms） |
| `internal/app/chat/tools/chat_tools_ask.go:102` | 提问浮动卡（`ask-card-*`） | **100% 同根真问题** | 复用 `approval-float-slot` + `FloatCardTransition` + `SmoothFloatingDockBottom`，提交/取消回答同样瞬间坍塌下坠盖死输入框 |
| `internal/app/shell/builtin/collab/spawnsession/offer_card.go:55` | 开新会话插件询问浮动卡 | **100% 同根真问题** | 挂载于同一 `approval-float-slot`，接受/忽略时同样受根因 1–3 波及 |
| `internal/app/chat/tools/chat_tools_plan.go:110` | 空会话计划审批浮动卡 | **100% 同根真问题** | 空会话浮动分支共用 `approval-float-slot` 与 `FloatCardTransition` |
| `internal/app/chat/composer/chat_composer.go:177-179` | `!FloatingApprovalHost` 回退路径 | **部分波及** | 位于流式 `composer-stack` 内不走 `Absolute+Bottom`，但仍需保证与待办恢复的交接不互相突跳 |

---

## 架构修复方案

遵循「根因消除、零副作用、严守 `#005`/`#006` 零 `clipMasker` 性能红线」原则，分 3 步根治：

### 1. 彻底消除「父槽坍塌下坠 `+296px`」与「退场期被 `dockH` 反向拽飞」
- **核心策略 A（受控退场占位 + 冻结锚定，根治根因 1 & 2）**：
  1. 在 `approval-float-slot`（`chat_follow_release.go:378-397`）或浮卡宿主内引入**受控显示/退场生命周期**（或把 `FloatCardTransition` 改由宿主可控的 `LivePose` + `LiveOpacity` 驱动，退场期间 `IgnoreInput(true)`，待 `110ms` 轻落淡出完毕后再真正卸载子树）：
     - 退场期间节点**不走 `flagExiting` 脱离父槽流式高度**，父槽始终维持真实高度 `cardH`，顶边坐标绝对静止、绝不下坠 `1px`！
     - 退场期间**冻结 `approval-float-slot` 的 `Bottom` 基准值**（记录退场起始帧的 `frozenBottom`），不再跟随新暴涨的 `dockHSig` 向上反拉！
     - 同时确保退场层 `ZIndex` 严格低于或被裁切在 `composer-float-host` 顶边之上（如通过父级几何区域或 `Bottom >= composerTop` 保证退场 `Y(+8)` 位移最多轻滑 `6–8px` 并淡出归零，绝不越界压盖输入框）。
  2. **审批卡与内联待办卡接力交接（消除同帧抢位冲突）**：
     - 当审批卡退出且后台存在待办列表时，`chat_composer.go:144` 的 `suppressTodo` 在审批卡处于 `exiting` 退场窗口（约 `110ms`）内保持抑制，或待审批卡退场至尾段再通过 `PlumeCollapse` 平滑展开内联待办卡，让旧审批卡轻落退场 → 待办卡平滑承接，彻底消除两张大卡同帧重叠对撞。
- **备选对照说明**：严禁通过「直接删掉审批卡退场动画」敷衍了事（否则回退 `#003` 退场 0 动效验收标准）；受控退场方案既保留 `#003` 的优雅微动效，又 100% 根除 `flagExiting` 高度坍塌。

### 2. 重构 `EffectiveFloatingDockHeight` 为单一联合高度平滑源，根治跳滚与展开压盖
- 修改 `internal/app/chat/transcript/cards/entry.go:170-215` 与 `chat_transcript.go:66`：
  1. 废除「实时 `dockH` + 独立 200ms 缓动 `SmoothFloatingCardHeight(floatH)`」的分开相加模型，改为直接追踪**联合底部占用高度 `combinedH = dockH + floatH`**（审批卡与待办卡互斥交替时 `combinedH` 差值极小，绝不发生 `420 + 260 = 680px` 的双重计费！）。
  2. 采用**非对称留白跟进策略**：当 `combinedH` 增大（例如审批卡从折叠态点击展开或弹出）时，对话流底部留白与底栏**实时跟进或极短过渡**（防止 `f_0208`–`f_0210` / `f_0307` 卡片先长高把「等待你的确认」盖住 2–3 帧）；当 `combinedH` 缩小时（例如无待办时审批卡退场收起），再随退场进度柔和同步收缩，避免对话流突跳。

### 3. 性能与 MyGo 1.0 契约自检约束
- 退场动画仅使用纯 GPU `LivePose(Y)` + `LiveOpacity`（禁用 `Scale`、禁用 `el.Mask`，严守 `#005`/`#006` 零 `raster.(*clipMasker)` 红线）。
- 遵守 `ReduceMotion` 瞬切规范：开启「减弱动态效果」时通过 `theme.AnimateToOrJump` 立即卸载并瞬时切换，绝不留任何 500ms 默认弹簧退化。
- 同步覆盖全部 4 类浮动交互卡（审批卡、提问卡、开新会话插件卡、空会话计划卡）并核验 `FloatingApprovalHost=false` 回退路径。

---

## 修复与验收任务清单

- [x] 改造 `chat_follow_release.go:378-397` 与 `chat_tools_approval.go:197-200`：改为受控退场生命周期（退场期保持槽高不坍塌、`IgnoreInput(true)`、冻结退场 `Bottom` 不随 `dockH` 反拉），并协调 `chat_composer.go:144` 待办恢复接力过渡。
- [x] 重构 `cards/entry.go:170-215` 与 `chat_transcript.go:66` 的 `EffectiveFloatingDockHeight`：改单一联合高度源，消除「待办瞬增 + 审批缓降」双重计费跳滚及展开态 2–3 帧压盖。
- [x] 核验全部同类浮动卡（`chat_tools_ask.go`、`spawnsession/offer_card.go`、`chat_tools_plan.go`）与 `ReduceMotion=true` 瞬切行为。
- [x] 补充先红后绿回归测试（`TestApprovalExitZeroGhostDropDragAndScrollJumpWithInlineTodos` 等 3 组逐帧断言退场零遮盖、无反拉飘移、对话流零跳滚、折叠→展开首 3 帧零压盖）+ 后台 E2E 浅/深双主题验收 PASS。

---

## 验收记录（`2026-12-09 16:35`）

- **关联提交**：`6a726eb9`（核心修复）+ `117f7997`（与 Agent Plan 待办卡接力联调）
- **自动化与真机验证**：`TestApprovalExitZeroGhostDropDragAndScrollJumpWithInlineTodos` 等 3 组先红后绿测试、全量 `make check`、改动包 `-race`、严格 120FPS 性能门禁与双主题后台 E2E 验收全部 **PASS**（真机 Metal `clipMasker=0 / waitLast=0`）。
