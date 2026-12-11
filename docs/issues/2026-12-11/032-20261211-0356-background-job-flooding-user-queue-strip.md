# `#032` 模型执行过程中后台任务 (`<background_job ...>`) 涌入并刷屏用户「排队消息」列表

> **创建时间**：`2026-12-11 03:56`  
> **优先级**：**P0**  
> **状态**：`[x] 已修复`  
> **完成进度**：**`11 / 11`（`100.0%`）**  
> **关联模块**：`internal/core/agent/runtime/bgjobs`、`internal/core/agent/delivery`、`internal/plugin/harness`、`internal/app/shell/turnctl`、`internal/app/chat/composer`

> **进度维护要求（Agent 必读）**：每完成并验证通过下方 TodoList 中的一项，必须立即勾选 `[x]`、同步更新上方「完成进度」计数与百分比；全部完成后必须同步更新 `docs/issues/todolist.md` 总览表与分项摘要状态。

## 1. 问题现象

当智能体在单个长回合内执行多项耗时命令（如跑全量门禁、竞态测试、构建脚本或后台验证任务）时，用户明明没有在输入框发送任何排队消息，输入框上方却自动弹出一张 **`排队消息 N 当前任务完成后自动发送`** 卡片，里面塞满了多条形如 `<background_job id="job-7" command="set -e\n...">`、`<background_job id="job-6" command="GOWORK=off ...">` 的原始内部 XML 标签，且每行右侧还带着面向人类消息的「插进这一轮 `⚡`」「立即发送 `→`」「删除」「更多 `...`」操作按钮。

## 2. 源码级根因定位

经对 `bash_exec.go` → `bgjobs/manager.go` → `app.go` → `turnctl/queue_scheduler.go` → `composer_queue_strip.go` 全链路逐行排查，定位到 **4 环相扣的架构错位缺陷**：

1. **长耗时前台命令满 `120s` 自动转后台，退出时立即触发原始 XML 投递**：
   - `internal/core/agent/tools/runtime/bash_exec.go:27, 200-235`：未显式指定 `timeout` 的前台 `bash` 命令运行满 `DefaultAutoBackgroundDelay`（`120s`）时，自动由 `tc.BgJobs.Adopt(...)` 接管转为后台任务（如 `job-6`、`job-7`、`job-9`、`job-10`），并置 `TopLevelDeliver: tc.IsTopLevel`（`true`）；显式 `run_in_background: true` 的命令同理。
   - 当子进程结束时，`internal/core/agent/runtime/bgjobs/manager.go:390-411`（`streamAndWait`）只要看到当时 `!entry.readFinal`，便立刻构造内部协议 XML 字符串 `<background_job id=%q command=%q status=%q>...</background_job>` 调用 `m.deliver`。
2. **后台系统通知与人类待发队列混用同一个 `view.Queue`，且在运行中死等整轮结束而非步骤边界静默注入**：
   - `internal/app/shell/app.go:233-239` 将 `bgjobs` / `wakeups` 的 `deliver` 回调直接连到了 `a.turns.DeliverBackgroundMessageToView(v, payload)`（`internal/app/shell/turnctl/queue_scheduler.go:162-171`），后者以 `commands.DeliveryFollowUp` 调用 `sendMessageToViewWithDeliveryCore`。
   - 当主会话当前轮正在运行（`view.Cancel != nil`）时：
     - 不同于子智能体回报经 `CollabHub.ConsumeBoundary`（`internal/plugin/harness/step_observe.go:212-242`）在当前轮**下一个工具步边界**作为 `Synthetic: true, MidTurn: true` 静默喂给正在运行的模型，`<background_job>` 被 `queue_scheduler.go:299` 的 `enqueueToViewWithDelivery` 直接追加进 **`view.Queue` 排队列表**！
3. **`DeliverBackgroundMessageToView` 传 `deliveryMeta = nil` 导致漏标 `Origin = "background"`，被系统误认为人类手动输入**：
   - `internal/app/shell/turnctl/queue_ops.go:47-55` 中仅当 `deliveryMeta != nil` 时才写入 `item.Origin = "background"`；而 `DeliverBackgroundMessageToView` 传入的是 `nil`！
   - 结果这些 `<background_job>` 队列项的 `Origin` 为空字符串 `""`，被下游 `PromoteQueueItemToSteer`（`queue_ops.go:158`）与 UI 100% 当作**人类亲手输入的排队消息**（若用户好奇误点 `→ 立即发送`，`SendQueueItemNow` 甚至会直接 `view.Cancel()` 腰斩打断正在运行的主任务！）。
4. **模型同轮内已通过 `bash_output` 读完结果后未撤回已入队通知 + UI 未过滤系统合成消息**：
   - 模型在收到 `[still running after 120s — now background job job-7]` 后，往往在同轮几秒后主动调用 `bash_output({ job_id: "job-7" })` 读取了终态输出（`bgjobs/manager_ops.go:108` 此时才将 `entry.readFinal` 置为 `true`）；但若进程在 `bash_output` 调用前已经退出，`<background_job id="job-7">` 早已入队且**没有任何撤回（Retract）机制**，导致不仅在排队卡里刷屏，等当前 20 多分钟的长回合跑完后，还会把模型早已读过的旧任务再重新开轮唤醒一次！
   - 同时 `internal/app/chat/composer/chat_composer.go:213` 与 `composer_queue_strip.go:97, 232` 对 `view.Queue` 不分人机来源全量渲染，将内部 `<background_job ...>` 原始 XML 直接暴露给用户。

## 3. 修复方案与架构设计

1. **建立独立的系统后台通知缓冲与步骤边界静默注入通道（对齐 `CollabHub` 范式）**：
   - 在 `delivery.Bus`（或会话后台通知缓冲）中为 `bgjobs` 与 `wakeups` 建立专用**系统后台通知槽（System Background Notices，按 `sourceID/jobID` 键控）**，彻底与面向人类手动输入的 `view.Queue` 解耦；
   - **当会话正在运行（`StateRunning` / `view.Cancel != nil`）时**：在 `DefaultHarness.consumeStepBoundary`（`internal/plugin/harness/step_observe.go:303`，以及外部引擎轮次边界）紧接 `consumeCollabBoundary` 静默消费待投递后台通知，以 `Synthetic: true, MidTurn: true` 注入当前运行轮上下文——既让模型第一时间在同轮内感知后台命令完成，又**零污染用户「排队消息」UI**；
   - **当会话空闲（`StateIdle` / `view.Cancel == nil`）时**：直接经 `MarkBackgroundWakeCause` 启动后台跟进轮（消息落库标记 `Synthetic: true` 或由 `group_merge.go` 折叠为干净的后台任务状态行，绝不弹人类气泡或排队条）。
2. **`bash_output` 终态读取自动撤回待投递通知（零重复唤醒）**：
   - 当模型调用 `BgJobs.ReadOutput` 读到某个已结束任务的终态（`entry.finishedAt != nil`，`readFinal` 变为 `true`）或调用 `Kill` 终止任务时，同步调用后台通知通道的 `RetractBackgroundNotice(sessionID, jobID)`，将尚未被模型消费的同 `jobID` 通知直接撤回清零，彻底杜绝重复投递与轮末空唤醒。
3. **强制标识 `Origin: "background"` 与人类「排队消息」UI 严格隔离兜底**：
   - 任何因会话正处于 `Compacting` / `Truncating` 等临界态需暂存等待的系统后台唤醒，必须显式标记 `Origin = "background"` 且不得混入 `composer_queue_strip.go` 的人类可编辑/可拖拽/可插话队列卡片（`buildQueueStripFor` 严格只统计和渲染 `IsHumanQueueItem(it)` 的用户消息）。

## 4. 逐项执行 TodoList（共 11 项 · 当前 `11 / 11` · `100.0%`）

### Phase A：系统后台通知通道与运行中步骤边界静默注入（4 项）
- [x] **A1**：在 `internal/core/agent/delivery/` 扩展按 `(sessionID, sourceID)` 键控的后台系统通知队列（支持 `PushBackgroundNotice`、按 `sourceID` 幂等去重/`RetractBackgroundNotice`、批量合并 `DrainBackgroundNotices` 及 `BackgroundCoalescer` `400ms` 聚合接入）。
- [x] **A2**：在 `internal/plugin/harness/step_observe.go` 的 `consumeStepBoundary`（及回合收尾 `ending` 检查点）接入后台通知步骤边界消费：运行中会话在工具步完成后直接将待投递 `<background_job>` / `<background_monitor>` / `<scheduled_wakeup>` 作为 `Synthetic: true, MidTurn: true` 记录静默写入上下文并推进下一步，不再塞入 `view.Queue` 苦等整轮结束。
- [x] **A3**：核查外部引擎运行器（`internal/app/shell/turnctl/engine/`）在运行期收到系统后台通知时的暂存与轮末自动续发衔接，确保内置 Harness 与外部引擎均不污染人类排队列表。
- [x] **A4**：重构 `internal/app/shell/app.go:233-239` 与 `internal/app/shell/turnctl/queue_scheduler.go:161-172` 的后台投递接线：运行态走 `DeliveryBus` 系统后台通知槽，空闲态直接触发 `Synthetic` 后台跟进轮，仅在 `Compacting` 等不可启动临界态挂入 `Bus.OnIdle` 回调。

### Phase B：`bash_output` 已读自动撤回与 `Origin` 元数据补齐（4 项）
- [x] **B1**：修改 `internal/core/agent/runtime/bgjobs/manager_ops.go`（`ReadOutput` 与 `Kill` / `StopSession`）：当 `entry.finishedAt != nil` 被 `bash_output` 读取（置 `readFinal = true`）或任务被手动终止时，触发 `onRetract(sessionID, jobID)` 回调立即撤回总线中尚未消费的同 `jobID` 完工通知。
- [x] **B2**：修复 `internal/app/shell/turnctl/queue_ops.go:47-55`（`enqueueToViewWithDelivery`）：显式区分 `isHuman` / `origin` 参数，确保任何非人类来源项即使 `deliveryMeta == nil` 也严格写入 `item.Origin = "background"`，绝不留空冒充人类消息。
- [x] **B3**：在 `internal/app/chat/composer/chat_composer.go:211-220` 与 `composer_queue_strip.go` 增加人类排队项过滤谓词（仅统计与展示用户手动排队的条目），从 UI 层彻底杜绝 `<background_job ...>` 等内部协议 XML 出现在「排队消息」卡片中。
- [x] **B4**：核查对话流渲染侧 `internal/app/chat/transcript/cards/group_merge.go` 对 `MidTurn: true, Synthetic: true` 的 `<background_job>` 记录展示，确保其折叠归并为清爽的工具/后台输出摘要行，不裸露原始 XML 气泡。

### Phase C：先红后绿回归单测与长任务并发验证（3 项）
- [x] **C1**：新增先红后绿单测：① 模型运行中 `4` 个后台 `job` 陆续退出 → 断言用户「排队消息」UI 条目数严格为 `0`，且通知在下一个 step boundary 被模型同轮接收；② 后台 `job` 退出后、下一个 step boundary 前模型调用了 `bash_output` 读取终态 → 断言待投递通知被自动撤回，轮中与轮末均**零重复投递**。
- [x] **C2**：验证人类在模型运行期间用 `⌘/Ctrl+Enter` 正常排队的真实用户消息依然 100% 正常显示在「排队消息」卡片中，支持拖拽排序、插话、编辑与删除。
- [x] **C3**：运行 `GOWORK=off go test -trimpath=false -race ./internal/core/agent/... ./internal/plugin/harness/... ./internal/app/shell/... ./internal/app/chat/composer/...` 与 `make check-fast` 全绿，更新本文档进度至 `11 / 11 (100.0%)` 并同步 `docs/issues/todolist.md`。
