# 需求 #004：Agent Plan 卡片精细复刻升级（全量多行执行细节轨迹流 + Arc 原版交互视觉打磨）

| 字段 | 内容 |
|---|---|
| 编号 | `#004` |
| 创建时间 | `2026-12-09 16:55` |
| 代码基线 | `HEAD=e7e7f8f1` / `github.com/egoist/mygo@v1.0.0-beta.8` / `satin-mygo@v0.2.1` |
| 优先级 | **P1（核心体验精细打磨：当前 `#001` 首版执行细节严重缺失、控件重复且与 Arc 原版质感差距明显）** |
| 状态 | `[x] 已实现`（提交 `d275553c`，2026-12-09 验收 PASS） |
| 参考标杆 | Arc UI `Agent plan`（`https://uiarc.dev/components/agent-plan`）官网实时预览、官方规范与真机对比截图 |
| 关联记录 | 迭代精修需求 `#001`（`d8839e6d`） |

---

## 一、现状实测差距（对照真机截图与 Arc 原版）

1. **执行细节（Substeps）严重丢失，并行多步骤几乎空白**：
   - 真机运行第 2 步「并行派发 7 个智能体编写各模块（等待结果中）」时，步骤下方竟只孤零零展示 1 行 `🔍 搜索 src`，完全看不到 7 个子智能体派发、文件读写、测试运行等真实执行轨迹；
   - 对照 Arc 原版截图：当前执行步骤下方应清晰逐条浮现多行带精准动词图标的执行明细（如 `📄 Read 4 files`、`🔍 Searched for router.get and router.post`、`🔍 Found 23 public routes`），并随执行实时流式追加。
2. **源码 5 层截断与丢数据根因**：
   - `internal/app/chat/transcript/cards/todo_card_mark.go:314-348`（`buildSubstepFromToolCall`）：`switch tc.Name` 仅硬编码 5 类基础工具，**完全不识别 `task` / `subagent` / `mcp__plume*__task` / `spawn_session` 等多智能体工具**，也不回退读取已解析的 `pa.Description` 与 `subagent_type`（进行中或外部引擎 `tc.Summary == ""` 时直接 `return false` 静默丢弃全部 7 条智能体调用！）；
   - `todo_card_extract.go:16, 224-226, 353-355`：`todoMaxSubsteps = 3` 硬截断仅留末 3 条，丢弃并发多路轨迹；
   - `todo_card_extract.go:73-122`（`computeTodoTimelineSignature`）：逆序扫到最后 1 个非 `todo_write` 工具就 `break`，并行 7 路工具中前 6 路状态/摘要变化时直接命中旧缓存漏刷；
   - `todo_card_extract.go:184-188, 227-229` + `internal/ui/molecules/agentplan/plan_step_row.go:89-95`：数据层只记录当前唯一 `activeID` 游标，步骤切 `completed` 后历史轨迹瞬间蒸发，UI 层也硬屏蔽非 active 步骤的 `Substeps`。
3. **视觉与交互控件粗糙，偏离 Arc 原版**：
   - **暂停按钮重复堆砌 3 处且样式粗糙**：Header 右侧 `22×22` 透明双竖线图标（`plan_card.go:256-258`）、Footer 右侧纯灰文字 `暂停`（`plan_card.go:359-386`）、步骤行悬停替换图标（`plan_step_row.go:195-225`）；而 Arc 原版 Header 极度清爽（仅左侧模型/Plan 图标 + `Plan · N steps` + 目标副标题 + 右侧 `X of N` 与折叠箭头），底部右侧是一个精致带 **`1px` 浅描边圆角 + 双竖线 `|| Pause` / `▶ Resume` 图标**的独立轻按钮；
   - **卡片圆角与层级**：`plan_card.go:65` 写了 `p.RCard` 而非需求规格的 `p.RDialog`（14px 柔和圆角），进度条在执行第 1 步时 `settled/total == 0` 毫无进度反馈，整体留白、字色层级（进行中标题扫光对比已完成柔灰）与细节图标质感仍有提升空间。

---

## 二、精细复刻规格与改造清单

### 1. 数据层：全量、多步、实时并发执行轨迹引擎（`todo_card_extract.go` + `todo_card_mark.go`）
1. **完整工具覆盖与智能描述提取（`buildSubstepFromToolCall`）**：
   - 显式识别多智能体/派生工具：`task`、`subagent`、`mcp__plume*__task`、`spawn_session` → 归类 `SubstepAgent`（专用图标），提取 `@subagent_type · description`（或实时状态/进度），**绝不因 `tc.Summary == ""` 静默丢弃**；
   - 细分测试/构建/浏览器/网络工具：`bash` 命中测试/构建关键词归类 `SubstepTest` / `SubstepRun`；`browser_*` / `web_*` 归类搜索/浏览图标；
   - 通用工具优雅兜底：按 `pa.Description` → `tc.Summary` → `SummarizeToolInput` → 友好动词标题逐级回退，保证任意真实工具调用都能生成可读、精炼的短活动句（对齐 Arc 规范：短动词开头，如 `读取 4 个文件`、`搜索 router.get`、`派发 @general · 编写路由模块`、`运行单测 12/12`）。
2. **每条 Substep 带独立状态与并发计数刷新**：
   - 为 `TodoSubstepMeta` 与 `agentplan.Substep` 增加 `State`（`running` / `done` / `failed`）与可选简洁元信息（如耗时/结果计数），使进行中的子动作带微妙活跃态、完成后柔灰沉淀、失败标红；
   - 修复 `computeTodoTimelineSignature`：聚合当前会话内该步全部非 `todo_write` 工具的 `(count, doneCount, errCount, summaryHash)`，彻底解决并行多工具前几路更新漏刷。
3. **保留每一步完整历史轨迹 & 解除过窄 3 条截断**：
   - `buildTodoTimelineSnap` 为**每个步骤**记录进入 `in_progress` 到切换/完结的 `(startMsg, startCall, endMsg, endCall)` 区间轨迹，步骤完成后**完整保留其历史 `Substeps`**；
   - 提高展示上限：当前进行中/失败步骤默认展示最多 **6 条**（超过时底部附轻量可点击 `展开全部 N 条执行记录` 或平滑展示最近关键轨迹），确保并行多智能体与多步工具调用细节一览无余。

### 2. UI 与微动效层：1:1 精细复刻 Arc Agent Plan（`internal/ui/molecules/agentplan/`）
1. **清爽 Header + 精致 Footer `Pause` 按钮（去重、提质感）**：
   - **移除 Header 右侧重复的 `||` 暂停小图标**，Header 仅保留左侧 16px 模型/计划标志 + `计划 · N 步`（及下方精炼目标副标题）+ 右侧 `tnum` 等宽滚数 `X/N` + 统一 `DropdownChevron` 折叠按钮；
   - **精雕 Footer 右侧 `Pause` / `Resume` 按钮**：对齐 Arc 截图 2 样式——独立圆角矩形按钮（`Radius: p.RSM`, `1px` `p.Line` 浅描边, `p.Float` / `p.Shell` 微抬底色, 水平 `Padding(10, 5)`, 内置 `12px` Lucide `Pause` / `Play` 线形图标 + `暂停`/`继续` 文案, 悬停柔亮 + 按下微缩），并移除步骤行悬停 1s 替换图标的冗余暂停入口；
   - 卡片圆角统一使用 `p.RDialog`，分割线与 `2px` 弹簧进度条紧贴 Header 下沿（执行第 1 步且 `settled == 0` 时展示优雅的进行中微进度指示，不再死停 0px）。
2. **多行 Substeps 临界阻尼滑入 + 已完成步骤按需展开**：
   - 每条 Substep 遵循 Arc 网格：固定缩进对齐父步骤标题左缘 + `12px` 类型图标（文件/编辑/新建/搜索/终端/测试/子智能体/错误）+ 单行清晰柔灰文案（`12px`，进行中略深带微呼吸，已完成 `p.InkMuted`，失败 `p.Danger`）；
   - 新 Substep 到达时按 Arc 规范以 **临界阻尼弹簧（~260ms, 无过冲）** 优雅增长滑入，绝不跳闪；
   - 已完成步骤若有历史执行明细，支持点击该步骤行平滑展开/收起其历史 `Substeps`（默认折叠保持列表紧凑，右侧耗时旁可显克制的轨迹计数提示或在悬停时揭示）。
3. **保持完整 Arc 6 态动效与架构红线**：
   - 完成态绿盘白勾 `220ms` 描边绘制、进行中态旋转弧 + 标题流光（暂停时冻结为暂停符）、代理新增步 `Added by agent` 1.8s 浅光洗入、失败态红盘感叹号 + 原因 + 内联 `Retry` / `Skip` 按钮；
   - 严守零 `Element.Mask` / 零 `clipMasker`、L2 零 `*app` 依赖、单文件 ≤ 400 行、单包 ≤ 12 文件。

---

## 三、验收标准与实测结果（`d275553c`）

- [x] **多智能体与多工具全量明细回归测试**：新增 `internal/app/state/workflow/todo_substep_test.go` 与 `internal/app/chat/transcript/cards/todo_card_substeps_test.go`，覆盖并行派发 7 路 `task`/`subagent` 工具 + 混排基础工具（含 `tc.Summary == ""` 进行中态与提前完成态），验证全量 Substeps 0 漏采、并发签名 0 缓存漏刷。
- [x] **历史步骤可查验测试**：`todo_timeline.go` 与 `agentplan/plan_substeps.go` 完整保留已完成步骤历史轨迹；2x 双主题逐帧审计实测新 Substep 约 100ms 平滑滑入、历史轨迹约 200ms 错拍展开与平滑折叠、完成画勾 32→176ms 渐进描边。
- [x] **Arc 视觉 1:1 核验**：`agentplan_polish_test.go` 与双主题 2× 逐帧审计确认 Header 无重复暂停钮、Footer 右侧仅保留唯一带 `1px` 描边与图标的 `Pause`/`Resume` 按钮（暂停后冻结转圈与扫光）、圆角统一 `p.RDialog`、全量多行 Substeps 零裁切。
- [x] **门禁全绿**：`make check`、`make check-sdk`、改动包 `-race`、120FPS 严格预算门禁与真机 Metal `sample`（`waitLast=0` / `syncAtlas=0`）全部 PASS。
