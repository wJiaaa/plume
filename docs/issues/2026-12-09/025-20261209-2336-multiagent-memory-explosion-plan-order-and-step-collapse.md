# Issue #025：多智能体并发 7.3GB 内存/365% CPU 崩溃、计划卡与胶囊倒置压盖、过度设计蓝框违背 Arc 原版、步骤明细未默认收起及胶囊撞字

- **创建时间**：`2026-12-09 23:36`（合并上游 `#021`–`#024` 后顺延单号至 `#025`）
- **优先级**：**P0**（实机启动 3 分钟内内存暴涨至 7.3GB、CPU 飙至 365.8% 卡死崩溃 + 核心视觉严重过度设计违背 Arc 原版与默认收起约定）
- **状态**：`[x] 已修复并验收通过`（已通过 8 并发压测、全量门禁、浅/深双主题 2× Retina 实渲染亲审与 3 组零干扰后台真机 Metal `sample` 终验 PASS）
- **核验基线**：`HEAD=289aeaf9` / `github.com/egoist/mygo@v1.0.0-beta.8`
- **修复提交**：`b7b4c316` / `ac54d029` / `cba0d3fa` / `4f3973e2` / `17539794` / `fadaa0de` / `f25649ac`

---

## 一、实机复现现象（活体进程采样 + 真机复现截图实锤）

1. **【P0 核弹】并发派发多智能体 3 分钟内内存飙升 `7.3 GB`、CPU `365.8%` 卡死崩溃**：
   - 在多智能体协作会话发起新一轮并发 7–8 子智能体任务后，桌面端仅运行 3 分钟即出现严重卡死；
   - 实时 `vmmap` 与 `sample` 采样铁证：进程 `Physical footprint` 飙至 **`6.5G`（峰值 `7.3G`）**、`Untagged`（Go 堆）达 **`9.4G virtual / 6.1G swapped_out`**，CPU 冲至 **`365.8%`**，Go GC（`runtime.scanObject` 3,000+ 样本）与系统 `madvise` 剧烈抖动。
2. **【P0 布局倒置与压盖】计划卡片与子智能体胶囊位置彻底颠倒、劈开操作栏且底部被输入框压死一半**：
   - 在回合结束后呈现畸形顺序：`回复正文 → 计划卡片 → 📋↻👍👎 操作栏 → 子智能体胶囊`，操作栏被强行夹在计划卡片与子智能体胶囊中间，视觉逻辑完全相反；
   - 在生成运行中，位于最底部的子智能体胶囊下半截直接被悬浮输入框压盖截断；且宽屏单栏下历史纯 `todo_write` 会话仍漂浮右上角压盖正文、展开多条子项被裁切。
3. **【P0 过度设计违背 Arc 原版 + 未默认收起 + 右侧残留转圈 Spinner 与假「已完成」】**：
   - **严重过度设计的刺眼蓝框**：选中某个步骤时，把整行连同展开的多条子记录全包进一个巨大的 **蓝色描边 + 淡蓝底矩形盒**，并堆砌多余的右箭头 `>`、满屏误标的 `由 Agent 新增` 蓝章，彻底背离 `https://uiarc.dev/components/agent-plan` 极致克制、白底无框纯文字行的原生美学；
   - **违背默认收起需求**：计划卡片展开后，进行中步骤默认仍自动摊开子项明细，未遵守「所有步骤子项默认全部收起，仅用户手动点击才展开看细节」；
   - **右侧「计划」面板过度套娃 + 漏改转圈 Spinner + 假完成态**：右侧「总览」与「节点」两处进行中步骤仍残留旧版转圈 spinner（未替换为 3×2 六点脉冲点阵），面板内多层卡片套卡片过度设计，且「关联子智能体」把仍在运行的活跃子智能体错标为 **`● 已完成 · 42ms`**。
4. **【P1 视觉重叠】子智能体胶囊活动短语越界撞入右侧耗时读数**：
   - 胶囊内活动短语尾端直接与右侧 `29s` / `05s` 耗时文本重叠相撞并被渐隐条叠成重影。
5. **【P1 跨轮脏数据】新一轮计划沿用旧回合 `Goal` 副标题且全员误标「由 Agent 新增」**：
   - 同一会话开启新一轮全新计划后，卡片副标题仍死锁第 1 轮旧目标文案，且新计划的全部步骤均被误标上 `由 Agent 新增` 蓝色徽章；同时卡片上方多出与卡片重复的 `计划还有 N 项未完成 · ↻` 提示行。
6. **【P1 瞬态空文案】工具胶囊与流式状态行出现空白文字帧**：
   - 并发运行期出现仅有图标和箭头、文字全空的工具胶囊，以及星标后状态词空白的流式状态行。
7. **【P1 奇葩刷屏调用条】正文工具流中为每只子智能体平铺 7 张重复大边框长条且标题被挤成 `V...` / `Vue...`**：
   - 已在对话流尾区拥有聚合展示多智能体的「子智能体灵动岛胶囊」的前提下，正文工具流里仍为每一次派发单独平铺一整张带边框的大卡片，右侧 `@general 已完成 · 运行了 1m 07s · 15 次调用` 强行 `NoShrink(true)` 把任务名挤成截断短串。

---

## 二、源码级根因定位

1. **7.3GB Go 堆爆炸 + 365.8% CPU + 主线程 `lstat`**：
   - `internal/core/agent/runtime/diagnostics/store.go` (`RecordRequest`) + `internal/infra/redact/redact.go` (`SanitizeDiagnosticMap`)：多智能体每轮将膨胀历史 `messages[]` 全量深拷贝与正则脱敏，造成 $O(N^2)$ 堆垃圾与 GC 风暴；
   - `internal/plugin/builtin/collab/subagents/store.go` (`ListTasks`)：高频重绘反复全量深拷贝 `TaskRecord`；
   - `internal/app/chat/filelink/` 与 `internal/core/workspace/chat_workspace.go`（经 `stage_view.go` `topTitleKey()` → `IsChatWorkspacePath`）：主线程同步执行 `lstat` / `EvalSymlinks`。
2. **计划卡片与子智能体胶囊顺序写反 + 宽屏历史 `todo_write` 漂浮右上角**：
   - `chat_dividers.go`、`chat_reply_chunks.go`、`contracts_v2_slots.go` 拼接顺序倒置；`todo_card_mark.go` (`ResolveTodoPlacement`) 宽列 `>=772px` 分裂走右上角 `TodoPlacementFloating`；`todo_card.go` 旧式非统一槽位点击步骤行误调 `ensurePlanLoaded()` 反转 `!HasActiveUnifiedPlan` 卸载当前卡片。
3. **过度设计蓝框、未默认收起、右侧监控后台与转圈 Spinner**：
   - `plan_step_row.go` 给含子项整块挂蓝框/淡蓝底且 `subsVisibleMemo` 默认展开进行态步骤；`panel/plan` 保留三 Tab 流水账、转圈 spinner 与派发即完成的假状态。
4. **胶囊撞字、跨轮脏数据、瞬态空文案与正文刷屏大卡片**：
   - `status_text.go` / `status_island.go` 裁剪与留白不足；`todo_card_extract.go` 未按跨新用户回合重置周期边界；`motion_swap.go` / `chat_running_view.go` / `chat_tools_*.go` 存在串行切换空窗与 pending 空路径帧；`subagents/cards.go` 正文平铺大边框长条且多回合共享 `lastActiveCount` 触发循环重绘。

---

## 三、最终根治落地

1. **【P0】彻底根治 8 并发内存/CPU 爆炸与主线程 `lstat`（`b7b4c316` / `fadaa0de` / `f25649ac`）**：
   - `internal/core/agent/runtime/diagnostics/{part_cache,write_queue,store,store_cache,store_gc}.go` + `internal/infra/redact/{redact,diagnostic_map}.go`：落地两级 LRU 内容哈希去重缓存 + 硬体积截断 + 异步有界批量落盘队列，并融合独立只读 WAL 查询句柄与按会话版本号隔离；
   - `internal/plugin/builtin/collab/subagents/store.go`：维护不可变任务快照缓存，稳态 `ListTasks` 零分配；
   - `internal/app/chat/filelink/chat_markdown_index_probe.go` + `internal/core/workspace/chat_workspace_cache.go` + `internal/app/state/session_quote.go`：工作区外路径纯词法拦截+异步后台探测；`ResolveChatWorkspaceRoot` / `Canonical` 建立 30s TTL 线程安全有界缓存，UI 热路径 `IsChatWorkspacePathFast` 纯内存词法零磁盘 `lstat`（写/删安全路径仍强制实盘 `os.Lstat` 防软链逃逸）。
2. **【P0】修正尾区顺序、统一底部停靠计划卡与极简胶囊 Popover（`cba0d3fa` / `4f3973e2` / `17539794` / `fadaa0de`）**：
   - 严格固定每回合为 `正文/工具/运行行 → ItemAgentStatus → ItemFooter`，执行/暂停/收起态计划卡（含宽屏历史纯 `todo_write` 会话）统一收口至底部输入框正上方停靠区（默认收起、居中齐平 `760px`/`960px` 对话列、实时计入 `ComposerDockH`、`0px` 压盖正文），Draft 草案审核与 Done 带报告在对话流自然展开且两者互斥；
   - 胶囊保持恒高 `36px` 文档流，点击经 `ui.AttachTo(SideTop)` 在正上方弹出极简纯列表浮层（`[小精灵] 名字`，展开/收起上下文位移严格 `0.0px`，超长中英文短语 `painter.Clip` 硬裁剪 + `10 DIP` 留白零撞字）。
3. **【P0】回归 Arc 原版极简美学、双重默认收起与右侧 `panel/plan` 极简化（`cba0d3fa` / `4f3973e2`）**：
   - 计划卡永久删除 `2px` 黑粗进度条、蓝色大边框/淡蓝底矩形盒、行尾 `>` 与内部横分隔线；所有非 Draft 步骤（含 `StepActive`）子项默认全收起、点击平滑展开，并修复旧式纯 `todo_write` 槽位点击步骤展开子项误卸卡片问题；
   - 右侧 `panel/plan` 删除 `panel_plan_trace.go` 及三 Tab 监控后台、工具流水账、重复子智能体与转圈 spinner，保留极简单行顶栏 + 纯净节点查看/Draft 双向编辑 + 3×2 六点呼吸脉冲点阵；
   - 正文并发子智能体改为 `24px` 透明无边框轻量单行 `[小精灵] 名字 · 做了啥`（标题完整零截断）；落地跨回合计划周期重置（`internal/app/state/workflow/todo_cycle.go` + `todo_card_extract.go`）、隐藏重复未完成提示行、连续并行交叉换词 `PlumeSwapTextContinuous` 与 pending 兜底消除空白文案帧。

---

## 四、实机与门禁终验记录（全部 PASS）

1. **8 并发内存压测与零分配回归（`TestDiagnostics8ConcurrentSubagentsMemoryBounded` / `TestStoreListTasksSnapshotReuseAndConcurrentSafety` / `TestChatWorkspaceCacheAndFastPathZeroDiskStatUnderConcurrency`）**：
   - 8 并发 × 25 轮（含 `Flush`）：`elapsed = 134.65ms`、`TotalAlloc = 28.11MB`（较优化前 597MB 降 **-95.3%**）、`HeapAlloc(afterGC) = 2.83MB`（净增量 `+2.12MB`）、`repeatHit = 99.8%`、`overallHit = 92.7%`、`dropped = 0`；
   - `ListTasks` 2000 次稳态读取 `TotalAlloc = 0B, Mallocs = 0`；
   - `IsChatWorkspacePathFast` 冷缓存高频 1000 次调用 `rootMisses = 0, parentMisses = 0`，8 并发 × 500 轮 `-race` 零竞态。
2. **零干扰后台 `-tags=e2e` 真机 Metal `sample` 3 组对照全零**：
   - 会话内高频滚动/悬停/交互 23 轮：`waitLast = 0`、`syncAtlas = 0`、`clipMasker = 0`、`main_thread_lstat = 0`、`Physical footprint = 289.0M`、CPU `37.5%`、RSS `231MB`；
   - 高频切会话 37 轮：`waitLast = 0`、`syncAtlas = 0`、`clipMasker = 0`、`main_thread_lstat = 0`、`Physical footprint = 297.7M`、CPU `29.0%`、RSS `283MB`；
   - 散聊临时工作区高频 `/plan` 压测 91 轮：`waitLast = 0`、`syncAtlas = 0`、`clipMasker = 0`、`main_thread_lstat = 0`、RSS 稳定 `283MB`（零泄漏）。
3. **浅/深双主题 2× Retina 真机逐项亲审与全量门禁**：
   - 全部 7 大硬指标（胶囊正上方 Popover `0.0px` 不顶飞与 `leaked=0` 防撞字、正文无边框轻量单行、宽屏 `760px/960px` 居中对齐、历史 `todo_write` 底部居中齐平停靠 + 19 子项展开零裁切、右侧 `panel/plan` 极简化与 3×2 六点脉冲、斜杠菜单通栏去盒套盒 + `/plan` 纯蓝字、Metal 性能全零）全部 **VERDICT: PASS**；
   - 融合上游 `2964a156` 后全量 `GOWORK=off make check`、`make check-sdk`、`audit_mygo10_leftovers.py`、严格 120FPS 预算门禁 4/4（`0.16ms / 0.17ms / 0.88ms / 1.02ms`）、重点包 `-race` 与 `make merge-parity` 全部绿灯通过。
