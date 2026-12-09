# Issue #019：计划卡头与子智能体胶囊垂直居中对齐缺陷、全局圆角规范治理、主设置弹窗打开动效回归及计划进行态恢复 3×2 点阵脉冲加载动画

- **创建时间**：`2026-12-09 20:57`
- **优先级**：**P1**（高频核心交互视觉观感、全站设计语言统一与主设置弹窗打开手感回归）
- **状态**：`[x] 已修复`（修复提交：`b765393b` / `d86b6ee8`，已基于纯 MyGo 1.0 响应式底座完成 16ms 双向逐帧审计与全量门禁终验 PASS）
- **终验基线**：`HEAD=f49f400d` / `github.com/egoist/mygo@v1.0.0-beta.8`

---

## 一、复现现象（4 组真机截图实锤）

1. **计划卡片头右侧 `1/4 ⌄` 垂直未居中 + 卡片圆角过大**：
   - 在收起态与展开态 Agent Plan 卡片中，头部右侧计数与折叠箭头 `1/4 ⌄` 明显顶在卡片最上缘，与左侧两行内容及整个卡片头垂直失衡；
   - 整张仅 ~56px 高的内嵌计划卡片外框套用了 `22px` 大弹窗圆角（`p.RDialog`），圆角过大显臃肿，且底部 `2px` 进度条被大弯角裁切；全站缺少明确分层克制的全局圆角使用规范。
2. **子智能体运行胶囊内部元素垂直未居中 + 胶囊/展开卡圆角偏大**：
   - 对话流中「子智能体运行胶囊」（`[旋转环] [小精灵簇] 文案 · 活动短语  耗时 ⌄`）整行视觉重心明显下沉（顶部留白大于底部留白），且旋转环、小精灵、滚动短语、计时器、展开箭头 5 个元素的垂直中轴不齐；
   - 同时胶囊/展开态卡片圆角偏大，与内嵌计划卡、悬浮审批卡等视觉比例不够和谐，交互与微动效细节仍需进一步打磨。
3. **主设置弹窗修复关闭退场（`#017`）后出现「打开不自然」回归**：
   - `#017`（`b5e0ef24`）修复关闭退场毛玻璃死锁后，重新打开主设置弹窗时出现明显的生硬跳变/顿挫感（打开不再丝滑），要求**打开与关闭双向动效都必须自然丝滑**。
4. **Agent Plan 进行中步骤左侧的转圈 Spinner 观感不适**：
   - 当前进行中步骤左侧图标为旋转圆弧 spinner，观感压抑不舒服；要求换回此前旧版 TodoList 经典的 **3×2 横向六点顺时针波浪呼吸脉冲点阵加载动画**。

---

## 二、源码级根因定位

### 根因 1：计划卡头 `s.Align(s.Start)` 顶对齐 + 误用 `p.RDialog (22px)` 大圆角
- **顶对齐源码**：`internal/ui/molecules/agentplan/plan_card.go:244-252`
  - 外层 Header `ui.Row()` 设置了 **`s.Align(s.Start)`**，导致 `buildPlanHeaderTrailing` 渲染的右侧 `1/4 ⌄` 紧贴卡片头顶部，未能相对整行 Header 垂直居中；左侧 `16×16` 品牌微标容器（`plan_card.go:254-255`）同样写了 `s.Align(s.Start)`。
- **圆角过大源码**：
  - `internal/ui/tokens/theme/palette.go:63-79` 定义五档圆角令牌：`RXS=6`、`RSM=8`、`RBtn=10`、`RCard=16`、`RDialog=22`、`RBubble=20`、`RPill=999`；
  - `internal/ui/molecules/agentplan/plan_card.go:86` 误将内嵌计划卡片设置为 **`s.Radius(p.RDialog)`（`22px`）**，全仓另有若干内嵌/浮动卡片混用 `p.RDialog`（如 `chat_tools_approval.go`、`chat_tools_plan.go`、`ext_chat_elicitation.go` 等），而 `status_island.go:175-176` 的 `pillR = 18px` / `expandedR = max(p.RCard, 16px)` 也偏圆钝，缺少统一的视觉层级约束。

### 根因 2：子智能体胶囊 `headerRow` 高度溢出边框 `2px` 致整行下沉 + 5 元素基线未统一
- **核心几何溢出**：`internal/ui/molecules/agentplan/status/status_island.go:198-214, 268-277`
  - 外层 `card` 设 `s.Height(PillHeight)`（`36px`）且带 **`s.BorderWidth(1)`**（上下边框共占 `2px`，净内容高仅 `34px`）；
  - 内部 `headerRow` 却硬写 **`s.Height(PillHeight)`（`36px`）+ `s.NoShrink(true)`**，向下溢出 `2px` 并被 `card` 的 `s.Overflow(s.Clip)` 裁掉，直接把整行视觉中心向下推偏 `1px`（Retina `2px`）！
- **子元素光学中轴错位**：`status_island.go:301-342`、`status_mascots.go:156-192`、`status_text.go:92, 232`
  - `buildPillMascotCluster` 多只队列内部子盒采用 `s.Top(0)` 固定偏移，且 Mascot 自身 100×100 画布里主体中心偏低/底部预留投影空区导致小尺寸（`18px`）下视觉重心与相邻图形错位；
  - `buildRollingPhrase`（`boxH=18`, `drawY = r.Y + (r.H-lay.Height)*0.5`）、`elapsed` 原生 `ui.Text`（`11px` 自带行盒上下距）与 `DropdownChevronDynamic`（`13px`）各自垂直基准不一致，放大观察明显不在同一水平中轴线上。

### 根因 3：主设置弹窗「打开不自然」的三重叠加回归（由 `b5e0ef24` 引入）
1. **元凶 A — `DialogBackdropBlur(4, cur)` 触发 Metal `int32(radius)` 4 级离散阶跃跳变**：
   - `internal/app/settings/dialog/settings.go:168` 将原本恒定模糊半径 `4` 改为了 `theme.DialogBackdropBlur(4, cur)`（`internal/ui/tokens/theme/dialog_backdrop.go:11-19` 返回 `4 * cur`）。
   - MyGo Metal 后端将模糊半径截断为整数像素 `int32(radius)`，打开动画 `200ms` 期间 `int32(4*cur)` 会发生 **`0 → 1 → 2 → 3 → 4` 共 4 次离散硬跳**——尤其是 `cur` 跨过 `0.25`（`EasePlumeOut` 下约前 20ms）从 `0` 清晰瞬间硬切跳到 `1px` 糊屏，随后连续咔哒跳档，视觉上极其生硬！
   - 反观 `kit.DrawFrostedSurfaceOpacity` 原本的设计就是**恒定模糊半径 `4` + 连续整层不透明度 `Opacity(cur)`**，模糊核恒定无整数跳变，在配合 `BindDialogBackdropRepaint` 与 `EaseDialogExit` 退场衰减后，打开与关闭两端都能如水雾般丝滑无阶跃。
2. **元凶 B — `startPending` 推迟动画起点，但 `BindDialogMotion` 定时器未顺延导致入场尾部被提前腰斩硬跳 100%**：
   - `internal/ui/tokens/theme/scale_fade.go:164, 190-195` 在打开点击时刻 `t0` 置 `startPending = true`，同时 `BindDialogMotion` 基于 `t0` 启动 `c.After(200ms)` 定时器关闭 `animating`；
   - 主线程同步构建设置页整棵 DOM 并首次光栅化通常耗时 `40–90ms`，首帧绘制落到 `t1 = t0 + 70ms`，此时 `Sample(t1)` 将 `t.startAt` 推迟至 `t1` 且首帧返回 `cur = 0`（多白等 1 帧）；
   - 到 `t0 + 200ms` 时动画实际才跑了 `~130ms` 仍在中途，而旧定时器准时响铃把 `animating` 设为 `false`，触发 `settings.go:198-204` 立即执行 `card.Effect(nil)`——整张卡片瞬间从半透明/缩放中途**硬切 1 帧闪跳至 `scale=1, opacity=1`**，与未收敛完的遮罩撕裂错拍！
3. **元凶 C — `backdrop` 与 `card` 同帧首拍启动同步核查**：
   - 需确保打开瞬间 `backdrop.Draw` 与 `card` 的 `DialogScaleFadeEffect` 共享一致的起点与实际完成门控（仅当 `track.Sample(now)` 真正收敛 `!moving` 时才结束 `animating` 并卸载 `card.Effect(nil)`），杜绝首帧白等与中途腰斩。

### 根因 4：Agent Plan 进行中步骤采用了转圈 Spinner 而非旧版 TodoList 3×2 点阵脉冲
- **当前实现**：`internal/ui/molecules/agentplan/plan_glyphs.go:107-108` 调用 `paintActiveSpinnerGlyph`，绘制旋转圆弧 spinner；
- **原版经典实现（已从 Git 历史 `d8839e6d^:internal/app/chat/transcript/cards/todo_card_mark.go:605-632` 完整找回）**：`drawTodoPulseMatrix` —— **3×2 横向六点顺时针波浪呼吸脉冲点阵**，纯 GPU `painter.Fill` 渲染、零 `clipMasker`、`ReduceMotion` 零空转 CPU：
  - 居中于 `16×16` 槽位，水平点距 `dx = 4.2`，垂直行距 `dy = 4.2`；
  - 顺时针 6 点坐标偏移：`{-dx, -dy/2}, {0, -dy/2}, {dx, -dy/2}, {dx, dy/2}, {0, dy/2}, {-dx, dy/2}`（横向 3 列 × 2 行，与 Draft 态竖排 2×3 拖拽手柄清晰区分零混淆）；
  - 周期 `periodMs = 1200.0`，每点相位差 `π/3`：`wave = 0.5 + 0.5*math.Sin(phase - float64(i)*math.Pi/3)`；
  - 透明度 `alpha = 0.42 + 0.58*wave`、圆点半径 `rad = 1.25 + 0.30*wave`；静止/减弱动效态绘制清晰静态六点（`alpha=0.88, rad=1.38`）。

---

## 三、完整修复与规范治理方案

### 1. 建立并落地全站和谐「全局圆角规范」
- 在 `internal/ui/tokens/theme/palette.go` 与 `AGENTS.md` / 组件注释中明确并严格执行全站克制和谐的圆角梯度与适用范围（宁克制不臃肿，半径随容器高度严格匹配）：
  | 令牌 | 建议值 | 适用组件范围 | 禁止滥用 |
  |---|---|---|---|
  | `RXS` | `6px` | 微标签、状态徽章、小角标、行内短条 | 禁用于卡片外框 |
  | `RSM` | `8px` | 小图标钮、紧凑列表行、卡片内小操作按钮（如 Footer `Pause`/子行悬停底） | 禁用于大弹窗 |
  | `RBtn` | `10px` | 标准按钮、下拉菜单项、单行输入框、紧凑控制条 | — |
  | `RCard` | **`12–14px`**（收紧当前 `16px` 偏钝感或独立对齐内嵌中卡令牌） | **Agent Plan 计划卡**、**子智能体灵动岛展开态卡片**、浮动审批/提问卡、消息内嵌卡片、侧边面板卡片、下拉菜单浮层外框 | **严禁内嵌卡片误用 `RDialog (22px)`** |
  | `RDialog` | `18–20px`（克制大弹窗圆角，不夸张过圆） | 全屏大模态弹窗（设置大窗、Cmd+K、皮肤工坊）与底部多行主输入框外框 | 严禁用于矮卡片（如收起态 `56px` 计划卡） |
  | `RPill` | `999`（仅限高度 `≤ 28px` 的极矮药丸标签/工具胶囊）；对于 `34–36px` 的子智能体状态条，收起态建议用舒适柔和的 **`10–12px` 圆角（或紧凑 `32px` 胶囊平滑过渡到 `12–14px` 展开卡片圆角）**，与下方 Agent Plan 卡片视觉语言高度统一协调 |
- 立即修正 `internal/ui/molecules/agentplan/plan_card.go:86` 从 `p.RDialog` 改为统一的 `p.RCard`（并确保底部 `2px` 进度条圆角和谐贴合无硬弯裁切），同步梳理全仓所有内嵌卡片（含 `status_island.go`、浮动审批/提问/计划卡等）全面对齐全局圆角规范。

### 2. 计划卡片头与子智能体胶囊像素级垂直居中对齐 + 微动效打磨
- **计划卡片头（`plan_card.go:244-292`）**：
  - 将外层 Header `ui.Row()` 从 `s.Align(s.Start)` 改为 **`s.Align(s.Center)`**，确保右侧 `1/4 ⌄`（含 Draft 模型名与 Exec 计数）在收起态/展开态、单行/双行副标题下均相对整行 Header **严格垂直居中**；
  - 左侧品牌微标槽同样按整行视觉中轴微调居中（单行时严格居中，双行时与标题视觉平衡）；检查展开/收起过渡期间 Header 无任何垂直跳动。
- **子智能体运行胶囊（`status_island.go` / `status_ring.go` / `status_mascots.go` / `status_text.go`）**：
  - 消除 `headerRow` `Height(PillHeight)` 溢出 `card` `BorderWidth(1)` 的 `2px` 错位（统一为 `PillHeight - 2` 或由 `card` 净高匹配 `headerRow`），让整行内容在边框内上下留白 100% 均等（误差 `≤ 0.5 DIP`）；
  - 校准内部全部 5 个元素的光学垂直中轴：旋转环、小精灵簇（消除 `Top(0)` 与画布重心偏置，保证紧凑小精灵垂直居中）、滚动短语（按字体实际光学中轴绘制）、等宽计时器 `elapsed` 与展开箭头 `DropdownChevronDynamic`；
  - 进一步打磨胶囊悬停微亮、点击轻压反馈、展开/收起临界阻尼弹簧圆角平滑变形（`10–12px` ↔ `12–14px`）与内容错拍淡入微动效，杜绝生硬切变。

### 3. 主设置弹窗「打开 + 关闭」双向 100% 丝滑自然（消除 `#017` 打开回归）
- **恢复恒定模糊半径 + 连续 `Opacity(cur)`**：
  - `internal/app/settings/dialog/settings.go:168` 移除触发 Metal `int32(radius)` 4 级离散跳变的 `theme.DialogBackdropBlur(4, cur)`，恢复固定模糊半径 `4` 配合连续平滑不透明度 `cur`（`kit.DrawFrostedSurfaceOpacity(painter, r, 4, tint, tint, 0, cur)`）；在保留 `BindDialogBackdropRepaint` 与 `EaseDialogExit` 尾帧衰减的前提下，实现打开和关闭两端均零整数阶跃、零死锁白雾、零末帧断崖；
  - 同步评估并清理/标记不再用于 Metal 实时过渡的 `DialogBackdropBlur`（避免其他弹窗误踩同类整数阶跃坑）。
- **彻底修复 `startPending` 与 `BindDialogMotion` 定时器脱节腰斩**：
  - `internal/ui/tokens/theme/scale_fade.go` 中确保 `animating` 的关闭由真实 `track.Sample(now)` 完成态驱动（或当 `startPending` 校正 `startAt` 时同步顺延安全兜底定时器，绝不在 `cur < 1 - epsilon` 动画未收敛时提前 `animating.Set(false)` 卸载 `card.Effect(nil)`）；
  - 同步优化打开首帧起步策略（消除首帧 `cur=0` 白等导致的“点完顿一下再硬弹”感，保证首帧平滑起跳、卡片微缩放 `0.98→1.0` 与全屏毛玻璃不透明度 `0→1` 全程 100% 同频丝滑融合）；
  - 同步复检 `Cmd+K` 与 `SkinStudio` 两个常驻模态窗，确保全站 3 处模态窗的**打开与关闭**均同样柔和自然。

### 4. Agent Plan 进行中步骤恢复旧版 TodoList 3×2 六点呼吸脉冲点阵
- 在 `internal/ui/molecules/agentplan/plan_glyphs.go` 中，将 `StepActive` 的 `paintActiveSpinnerGlyph` 替换为原汁原味的 **`paintActivePulseMatrixGlyph`**（精准复原 `d8839e6d^:todo_card_mark.go:605-632` 的 3×2 横向六点顺时针波浪呼吸脉冲点阵：`dx=4.2, dy=4.2, period=1200ms, phase step=π/3, alpha=0.42+0.58*wave, rad=1.25+0.30*wave`，纯 GPU `painter.Fill`、`painter.AnimationFrameRate(planDecorativeFPS)`；`ReduceMotion` / 折叠隐藏时自动停钟绘清晰静态点阵零空转 CPU）；
- 同步核查 Agent Plan 中其他可能残留的旋转圈进度图标，确保进行中加载视觉语言全卡片一致舒适。

---

## 四、验收标准与实测结论（`2026-12-09 23:30` PASS）

- [x] **全局圆角分层规范**：全站圆角令牌已统一收敛为 `RXS=6 / RSM=8 / RBtn=10 / RCard=14 / RDialog=18 / RBubble=18 / RPill=999`；Agent Plan 内嵌卡片改用 `RCard`，收起态底部 `2px` 进度条左起点 `29px >= RCard*2=26px` 零弯角裁切，与子智能体胶囊/展开卡及主输入框比例和谐。
- [x] **垂直居中 2× Retina 实测**：计划卡头与子智能体胶囊内部 5 元素（`liveRing` / `mascot` / `phrase` / `elapsed` / `chevron`）2× Retina 垂直居中偏差全部落在 **`[-0.50px, +0.50px]`**（`≤ 1px`），去边框净高溢出与重心下沉彻底根治。
- [x] **3 处常驻模态窗 16ms 双向逐帧审计**：Settings 恢复恒定模糊半径 `4` + 连续 `Opacity(cur)` 并修复 `startPending` 定时器腰斩——80ms 重首帧下 `open backdrop 0.071→1.000` / `card 0.118→1.000` 零腰斩；Settings 浅/深打开首帧 `backdrop=0.072/0.075`、`card=0.114/0.119`，关闭末非零帧 `backdrop=0.8%/0.7%`、`card=1.0%/0.9%`（`<2%`）、末帧 `0.000`；Cmd+K 与 SkinStudio 打开首帧 `0.077/0.070`、关闭末非零帧 `1.1%/0.8%`，双向 100% 丝滑无阶跃、无残雾。
- [x] **3×2 六点呼吸脉冲点阵与性能门禁**：`agentplan/plan_glyphs.go` 已恢复 3×2 横向六点顺时针波浪脉冲点阵（10 相位轮动流畅、暂停与 `ReduceMotion` 零空转停钟）；`GOWORK=off make check`、23 核心包 `-race`、120FPS 严格预算与真机后台 Metal `sample`（`clipMasker == 0 && waitLast == 0 && syncAtlas == 0`）全部 PASS。
