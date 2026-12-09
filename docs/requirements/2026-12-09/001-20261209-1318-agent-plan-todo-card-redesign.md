# #001 TodoList / Agent Plan 卡片视觉样式与全链路微动效重构（深度对齐 Arc Agent Plan）

| 字段 | 内容 |
|---|---|
| 编号 | `#001` |
| 创建时间 | `2026-12-09 13:18` |
| 调研完成时间 | `2026-12-09 13:26` |
| 代码基线 | `HEAD=27e83929` / `github.com/egoist/mygo@v1.0.0-beta.8` / `satin-mygo@v0.2.1` |
| 优先级 | **P1（核心体验升级，与 `#009`–`#011` 协同推进）** |
| 需求状态 | `[x] 已实现并验收 PASS`（`d8839e6d` + 联动 `117f7997`） |
| 参考标杆 | Arc UI `Agent plan`（`https://uiarc.dev/components/agent-plan`，官方规范 `https://uiarc.dev/components/agent-plan/markdown`）及用户提供设计截图 |
| 关联缺陷 | 与 `docs/issues/2026-12-09/009-20261209-1254-approval-card-exit-ghost-drag.md`（审批卡退场与内联待办接力）、`010`（统一 `DropdownChevron`）、`011`（无叠字短语切换）直接协同 |

---

## 一、背景与需求目标

Plume 当前的待办清单卡片（`internal/app/chat/transcript/cards/todo_card*.go`）仍沿用旧版单行 36px 灰条标题 + 朴素列表样式，存在以下明显体验短板：
1. **视觉层次平淡**：缺少计划品牌头部、目标副标题与二合一进度底线，没有每步耗时、Agent 中途新增标记、进行中子活动明细、失败原因与内联 `Retry / Skip` 操作，也没有底部状态摘要栏。
2. **微动效被整卡重建打断**：现行 `todo_card.go:233` 使用 `ui.DynamicOn(contentKeyFn, ...)`，只要 `todo_write` 刷新一次就会把整个 Header + `PlumeCollapseDynamic` + 所有列表行销毁重建，导致无法播放平滑进度条推进、单步完成勾选绘制、新步骤临界阻尼滑入与强调底色微光。
3. **跨落位体验割裂**：缺乏一套零业务耦合的 L2 通用 `AgentPlan` 原子组件，导致 Todo 实时执行卡与计划审批态无法共用统一设计语言。

**核心目标**：彻底学习并落地截图及 Arc `AgentPlan` 官方规范中的视觉设计、信息层级、六态图形编码、键盘/无障碍语义与全套细腻微动效，结合 Plume 明暗双主题、四落位布局（`Floating` / `Docked` / `Inline` / `Transcript`）、`todo_write` 真实消息流与 MyGo 1.0 零 `clipMasker` 性能红线，沉淀为 L2 通用组件 `internal/ui/molecules/agentplan/` 并接入全部 Todo 挂载点。

---

## 二、标杆视觉与交互逐项拆解（对齐截图 + Arc 官方规范）

### 1. 整体卡片容器与响应式适配
- **容器材质**：圆角 `p.RDialog`（约 `14px`）、底色 `p.Float`、1px 描边（`Floating`/`Docked` 用 `p.LineFloat` + 柔和 `PopoverShadowAttr`；`Inline`/`Transcript` 用 `p.LineSoft` 零浮影，契合 Satin 视觉克制原则）。
- **四落位响应式尺寸与留白（对齐 Arc 420px 容器断点）**：
  - **舒展态（宽 ≥ `420px`，`Inline` / `Transcript`）**：Header 内边距 `12px 16px`、列表区 `8px 16px`、Footer `10px 16px`；展示完整双行 Header（含计划目标副标题）、步骤标题可优雅换至 2 行（或清晰单行）、完整展开当前步子活动与失败内联按钮；
  - **紧凑态（宽 `< 420px`，`Floating` `320px` / `Docked` `280px`）**：Header 内边距 `10px 12px`、列表区 `6px 12px`、Footer `8px 12px`；保持固定 `16px` 左状态列与固定右耗时列，标题单行省略或紧凑双行，绝不挤乱错位。
- **折叠与展开**：保留 Plume 既有的点击 Header 展开/收起列表能力（`openSig` + `PlumeCollapseDynamic`），点击头部独立动作钮时绝不误触折叠；右侧折叠箭头统一复用 `#010` 的 `DropdownChevron`（0°↔180° 对称旋转）。

### 2. 顶栏 Header + 二合一进度底线（标志性设计）
- **左侧两行结构**：
  - 第 1 行：`16×16` 当前会话模型品牌图标（优先复用 `kit.DrawModelBrandMark`，如 Claude 暖红星芒或当前厂商彩标；未命中时回退 `icons.Sparkles`）+ 粗体 **`计划`** / **`Plan`** + `·` + 淡灰 **`N 步`** / **`N steps`**；
  - 第 2 行（副标题 / 目标）：展示当前任务目标（优先级：当前会话已批 `PlanTitle` → 触发待办的用户首句摘要 / 会话标题 `view.Title` → 无则优雅折叠为单行头部不留空行），`theme.FontCaption`、`p.InkMuted` 单行省略。
- **右侧顶对齐指标与控制**：
  - 等宽数字进度计数 **`X / N`**（英文 `X of N`，`s.FontFeatures("tnum")` 预留固定宽度，数字变更平滑滚替不抖动）；
  - 紧邻左侧提供安静的头部快捷动作钮（运行中「暂停」/ 暂停态「继续」/ 失败态「重试」），最右侧配统一折叠箭头 `DropdownChevron`。
- **二合一进度底线（Header Bottom Hairline Progress Bar）**：
  - 直接将 Header 下方分隔线升级为 `2px` 进度条：底轨 `1px` `p.LineSoft` 贯通全宽，前景填充层 `2px` 高（正常推进为高对比 `p.Ink`，全部完成切 `p.Ok`，失败态切 `p.Danger`），宽度按 `done / total` 经 **`260ms` 临界阻尼弹簧（`Bounce: 0`）** 丝滑推进，零额外垂直占高。

### 3. 步骤列表 Body（六态图形编码 + 耗时 + Agent 新增标 + 活动明细 + 失败重试/跳过）
每行采用三列稳定网格：**固定 `16px` 左状态列 + `Grow(1)` 中间主内容列 + 固定右对齐等宽耗时列**，任何状态切换零横向跳动：

| 步骤状态 | 左列 `16×16` 专属图形（不依赖颜色） | 标题样式 | 附带明细与交互 |
|---|---|---|---|
| **已完成 `completed`** | **实心深绿圆盘（`p.Ok`）+ 白色对勾**（完成瞬间 `220ms` 圆盘淡入 + 对勾路径描边绘制） | 沉稳次级色（浅色 `p.Ink.Alpha(0.82)` / 深色 `p.InkMuted`），常规字重 | 右侧 `tnum` 淡灰单步耗时（如 `21s`、`48s`、`1m 12s`）；若中途动态新增，下方显示小标 `[12px 模型/星芒] 由 Agent 新增` |
| **进行中 `in_progress`（运行）** | **旋转进度弧**（`16px` 精致旋转弧线，主墨色/主题色） | **加粗 `p.Ink`** + 纯 GPU 文本扫光（`anim.PlumeGlideText`，仅当前激活项且在屏可见时运行） | 标题下方经 `260ms` 临界阻尼弹簧平滑展开最近 **2–3 条子活动痕迹行**（动词自动匹配 Lucide 小图标：`FileText` 读取、`FilePlus`/`Edit` 编辑创建、`SquareTerminal` 运行命令/测试、`Search` 搜索） |
| **暂停中 `in_progress`（暂停）** | **双竖杠暂停图形**（`p.InkMuted`），立即停转停扫光 | 中等字重 `p.Ink` | 保留已有子活动痕迹；支持行内或底栏一键「继续」 |
| **失败态 `in_progress`（失败，100% 还原截图 Step 6）** | **实心玫红/深红圆盘（`p.Danger`）+ 白色感叹号 `!`** | **加粗 `p.Ink`** | 下方依次缩进展示：① 该步已产出的子活动痕迹行；② 错误行（红色加粗 **`失败`** + 灰字失败原因摘要）；③ **内联动作按钮行**：高对比实心主钮 **`[RotateCw] 重试`**（浅色黑底白字 / 深色白底黑字）+ 轻量描边次钮 **`[SkipForward] 跳过`** |
| **已跳过 `skipped`** | **虚线圆环**（`icons.CircleDashed`，`p.InkFaint`） | 柔和淡化 `p.InkFaint` + 旁侧 `已跳过` 标签 | 无耗时或显示已跳过标记 |
| **待执行 `pending`** | **细描边空心圆环**（`1.25px` `p.Line` / `p.IconMuted`） | 常规字重 `p.Ink.Alpha(0.88)` | 安静等待，悬停极淡高亮 |

- **Agent 中途动态插入标记（还原截图 Step 4）**：
  - 凡在首轮 `todo_write` 建表之后由 Agent 运行中途新插入的步骤，在标题下方渲染紧凑微标行：`[12px 品牌微标/Sparkles] 由 Agent 新增`（英文 `Added by agent`），且插入首现时伴随 **`260ms` 临界阻尼高度滑入 + 约 `1.6s` 极淡强调色底光（`p.Accent.Alpha(0.08 → 0)`）自然淡出**。

### 4. 底部轻量状态 Footer
- `1px` `p.LineSoft` 顶分隔线，紧凑高度（约 `34–38px`），高度随内容变化沿 `260ms` 临界阻尼弹簧平滑过渡：
  - **运行中**：左侧展示当前状态（如 `正在执行第 3 步`），右侧配极简透明 `暂停` 钮；
  - **暂停中**：左侧展示 `已暂停于第 3 步`，右侧配 `继续` 钮；
  - **失败态**：左侧精准展示 **`第 6 步失败`**（对齐截图 `Step 6 failed`，英文 `Step 6 failed`）；
  - **全部完成**（收尾态 / `Transcript` 保留态）：左侧展示 **`已完成 · 总耗时 4m 35s`**（所有已完成步耗时汇总）。
- 状态文案切换采用 `#011` 无叠字短交叉过渡，避免双句糊字。

---

## 三、数据模型与真实消息流零破坏推导方案

无需强迫 LLM 改变现有 `todo_write` 必填参数即可立刻呈现截图级完整信息：

### 1. 向后兼容扩展 `internal/core/agent/workflow/todo.go`
- 在 `TodoStatus` 中向后兼容增加可选态 `TodoSkipped TodoStatus = "skipped"`（`HasOpenTodos` 视 `completed` 与 `skipped` 为已完结；`tool_workflow.go` JSON Schema enum 同步允许 `"skipped"`）。
- 在 `TodoItem` 上增加**全 `omitempty` 可选字段**（旧会话与旧模型 0 破坏）：
  - `Note string`（如 `"Added by agent"` 或自定义注释）
  - `Error string`（单步显式失败说明）
  - `DurationSec int`（单步显式耗时秒数）
  - `Substeps []string`（单步显式子活动行）

### 2. 真实会话消息流自动推导引擎（`internal/app/chat/transcript/cards/todo_card_extract.go`）
遍历当前会话 `view.Messages` 中历次成功的 `todo_write` 工具调用及其间发生的真实工具调用，一次性构建带签名缓存的 **`TodoTimelineSnap`**（渲染热路径零重复扫描）：
1. **单步真实耗时 `DurationSec`**：记录每个 `TodoItem.ID` 首次变为 `in_progress` 的时间戳 `tStart` 与首次变为 `completed` 的时间戳 `tDone`（取对应 `ToolCallEntry.FinishedAt`/`StartedAt` 或消息时间戳），若 `TodoItem.DurationSec == 0` 自动填充 `int(tDone.Sub(tStart).Seconds())`；
2. **动态新增识别 `AddedByAgent`**：记录本轮首次非空 `todo_write` 的初始 ID 集合 `initialIDs`，后续轮次 `todo_write` 新增的不在 `initialIDs` 内的 ID 自动标记 `AddedByAgent = true`；
3. **当前步/失败步子活动痕迹 `Substeps`**：收集当前 `in_progress` 步骤启动后至当前时刻（最多最近 3 条）的非 `todo_write` 真实工具调用，通过现有工具摘要格式化出简短过去/进行式动词行（例如 `读取 router.go`、`编辑 todo_card.go`、`运行测试`）并映射语义类型 `SubstepKind`（`read` / `edit` / `create` / `search` / `run` / `other`）驱动对应 Lucide 图标；
4. **失败原因 `Error`**：当步骤处于 `Failed` 态时，自动取最后一条失败助手消息 `lastAssistant.Failed` 或最后一个 `IsError` 工具调用的紧凑错误摘要；
5. **内联「跳过」动作协议**：在 `todo_card_mark.go` 新增合成提示词 `todoSkipStepPrompt`（如 `"跳过刚才失败的那一步，在待办清单里将其标记为 skipped，然后继续执行下一步。"`），通过既有 `Host.CarryOnSession` 发送，零新增跨层协议。

---

## 四、架构分层与硬红线约束（严守 AGENTS.md）

> **关键容量发现**：`internal/app/chat/transcript/cards` 目前已恰有 **12 个生产 `.go` 文件**（达到单包 `≤ 12` 硬上限）；`internal/ui/molecules/` 当前仅 **6 个直接子目录**（上限 `≤ 7`）。

因此采用以下零违例、高内聚分层落位：
1. **新建 L2 通用分子组件包 `internal/ui/molecules/agentplan/`**（零 `*app`、零业务包、零 `plugin` 依赖，全部 ≤ 400 行/文件）：
   - `plan_types.go`：导出纯视觉数据类型 `Spec`、`Step`、`StepState`（`Pending`/`Active`/`Paused`/`Done`/`Failed`/`Skipped`）、`Substep`、`SubstepKind`、`Status`、`Callbacks` 与本地化文案结构 `Labels`；
   - `plan_card.go`：常驻卡片壳、420px 响应式内边距判定、顶栏 Header + 二合一 `2px` 弹簧进度底线、折叠列表容器与底部状态 Footer（**零整卡销毁重建**）；
   - `plan_step_row.go`：按 `step.ID` 稳定挂载的步骤行组件（260ms 临界阻尼入退/子活动展开、Agent 新增 1.6s 强调底光、进行中扫光、失败态明细 + 实心 `Retry` / 描边 `Skip` 按钮、键盘聚焦与无障碍标签）；
   - `plan_glyphs.go`：6 态 `16×16` 纯 GPU 矢量图形绘制（含 `220ms` 绿色圆盘淡入 + 白色对勾路径描边动画、精致旋转弧、双杠暂停、红底感叹号、虚线跳过环、空心待办环）；
   - `agentplan_test.go`：独立无头真渲染单测（覆盖全部 6 态渲染、完成勾绘制多帧过渡、动态插入滑入与 1.6s 微光、失败态 Retry/Skip 回调、420px 窄宽响应式、明暗双主题与 `ReduceMotion` 瞬切）。
2. **业务装配层 `internal/app/chat/transcript/cards/`**（维持现有 3 个 `todo_card*.go` 文件，绝不新增第 13 个文件）：
   - `todo_card_extract.go`：升级缓存结构为 `TodoTimelineSnap`，自动推导耗时/Agent新增/子活动/失败原因/计划标题；
   - `todo_card_mark.go`：保留并扩展步骤状态判定、`todoSkipStepPrompt` 与合成续跑分发；
   - `todo_card.go`：保持 4 落位（`Floating`/`Docked`/`Inline`/`Transcript`）架构互斥不变，将壳内渲染委托给 `agentplan.Card(p, spec)`，并移除 `todo_card.go:233` 的全卡 `ui.DynamicOn` 重建（改为响应 `TodoTimelineSnap` 信号局部增量更新）！
3. **性能与 MyGo 1.0 红线（全部强制执行）**：
   - 严禁在卡片或滚动区使用 `el.Mask(LinearGradient)`；
   - 严禁在大卡片/含 `Overflow(Clip)` 滚动列表上使用持续 `Scale` 变换（将现有 `todo_card_extract.go:155` 的一次性弹出也统一评估为纯 GPU `Y(+8→0) + Opacity(0→1)` 保证 0 `clipMasker`）；
   - 仅当前 `Active` 且处于运行态、卡片展开可见时启用扫光与旋转弧（`painter.AnimationFrameRate(anim.DecorativeFrameRate)`），暂停或收起后立即停帧零 CPU 占用；
   - 全面支持中英双语（在 `internal/infra/locales` 补充新增文案 key 并生成 `catalog_gen.go`）与浅/深双主题自适应。
4. **演进规划（Phase 2 预留）**：
   - 本期（Phase 1）聚焦彻底重塑全部 4 落位 TodoList 实时执行卡片；`internal/ui/molecules/agentplan` 的接口同步预留 `Draft` 模式扩展钩子（步骤编辑/拖拽/`Alt+↑/↓` 调序/批准回调），后续可零阻力复用于 `submit_plan` 结构化计划草稿审批。

---

## 五、实施与验收任务清单

- [x] **领域与数据层**：扩展 `internal/core/agent/workflow/todo.go` 与 `internal/core/agent/tools/tool_workflow.go` 支持可选 `skipped` 状态及可选元数据字段（100% 向后兼容旧会话）；在 `todo_card_extract.go` 实现消息流自动推导耗时、`AddedByAgent`、子活动行与失败摘要（带签名缓存零热路径开销）。
- [x] **L2 通用组件层**：新建 `internal/ui/molecules/agentplan/`（零 `*app` 依赖、每文件 ≤ 400 行），落地双行计划头、二合一 `2px` 进度底线、6 态矢量绘制与微动效、420px 响应式适配、键盘可达性与 `ReduceMotion` 瞬切。
- [x] **业务接入与去重建**：改造 `todo_card.go` / `todo_card_mark.go` 接入 `agentplan.Card`，消除 `todoSig` 变动引发的整卡重建，打通模型品牌图标、内联 `Retry` / `Skip` 续跑提示词与 4 落位互斥，同步接入 `DropdownChevron` 与 `PlumeSwapText` Footer 并补齐中英 i18n 文案。
- [x] **测试与真机验收**：`agentplan_test.go`、`todo_card_test.go`、全量 `make check`、`-race` 与双主题舒展/紧凑（300px）/折叠态 2x PNG 逐项视觉审验全部 **PASS**（零截断/叠字/错位，真机 Metal `clipMasker == 0`）。

---

## 六、标杆精细交互、微动效与多态 UI 硬核验表（防简陋实现）

| 核验维度 | 必须落实的精细细节 | 验收结论 |
|---|---|---|
| **多显示形态（4 落位 + 420px 断点）** | ① 宽容器（≥420px，`Inline`/`Transcript`）舒展排版、完整双行头、展开子活动与内联按钮；② 窄浮卡（<420px，`Floating`/`Docked`）紧凑内边距但保持固定左 16px 状态列与右 `tnum` 耗时列，状态切换标题零横向跳动；③ 折叠态收口为紧凑顶栏 + 进度底线 + 计数，展开平滑回弹 | `[x] PASS`（双主题舒展/紧凑 300px/折叠 2x 视觉核验零错位） |
| **微动效精雕** | ① 进度底线/行增删/子活动展开/Footer 高度统一 `260ms` 临界阻尼弹簧（`Bounce: 0`）；② 完成态 `220ms` 绿盘淡入 + 白勾矢量路径绘制 + 标题色沉稳过渡；③ 进行中 `PlumeGlideText` 扫光 + 旋转弧（暂停/离屏即停）；④ Agent 中途插入步骤带 `1.6s–1.8s` 强调底色微光洗入后自然淡出；⑤ 计数 `tnum` 保留宽防抖、Footer 状态切换零叠字 | `[x] PASS`（含 `PlumeSwapText` Footer 无叠字与统一 `DropdownChevron`） |
| **高保真失败与收尾态** | ① 失败步：红盘白感叹号 + 加粗标题 + 子活动动词图标行（`Read/Edited/Created/Searched/Ran`）+ 红色 `Failed` 说明 + 实心 `Retry` 按钮 & 描边 `Skip` 按钮；② 全部完成态展示总耗时汇总；③ 全程键盘可达与 `ReduceMotion` 完整瞬切 | `[x] PASS`（双主题失败步子活动与实心 Retry / 描边 Skip 按钮核验通过） |
