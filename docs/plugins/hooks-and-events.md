# Plume 插件钩子、回调、事件与实时流架构指南（v2.15）

本文档面向两类读者：

1. **插件开发者与架构读者**：理解 Plume `v2.15` 插件钩子与事件体系的**四轨正交分层架构**、端到端数据流、出站权限隔离、最小读/命名空间隔离 `model.context` 契约、保序与背压机制、优雅退出排空顺序以及默认 Harness 与外置执行引擎的能力边界。
2. **插件编写 Skill 与 AI 编程助手**：在设计与生成 Plume 插件代码时，快速完成「该用哪条轨道」的选型决策，直接对照经过代码核验的 `manifest.json` 声明、能力依赖、JSON 载荷 Schema、`pkg/pluginsdk` 注册签名、`plugintest` 单测模板与必避陷阱。

> **定位与关联文档**：完整线协议帧格式、五级发现信任、双层 UI（TSX / HTML / 原生轻槽位）与 `plume-plugin` CLI 见 [Plume 插件体系 v2 规范](./v2.md)；面向外部插件作者的保留模式 TSX 铁律、手势门控与 Go 后端并发范式见 [Plume v2 插件开发最佳实践与避坑指南](./best-practices.md)；分层架构决策背景见 [ADR-0006](../adr/0006-plugin-v2-architecture.md)。

---

## 1. 设计目标与总览架构

Plume `v2.15`（宿主 `HostAPIRange = V2_15Range = [2.15, 2.15]`，零兼容壳清旧，包含 `subsession/start` 的 `displayText`；握手阶段直接以 `incompatible` 拒载 `maxMinor < 15` 旧插件）沿用 v2.12 确立的 **4 条单一职责、互不重叠的正交契约**，并在 v2.13 新增声明式 `roles` 角色契约及将 `model.context` 升级为最小必要只读视图（`ModelContextView`）与命名空间隔离补丁（`ModelContextPatch`），辅以 **2 条按需历史数据面拉取能力**（`sessions.read/messages` 与 `telemetry.observe/list`）：

```mermaid
flowchart LR
    Core["Core Agent / Harness / External Engine"]
    Shell["Shell UI Main Thread (Lockless Sampler)"]
    DB["sessions.db v9 (records + trace_events)"]

    Core -->|"1. 同步阻断 / 改写"| HA["agentbridge.HookAdapter"]
    Core -->|"2. 轻量元数据默认落盘"| DB
    Core -->|"3. 离散事实 / 遥测 / 步骤增量"| RT["plugin/runtime (Lifecycle / Telemetry / SessionLiveHub)"]
    Shell -->|"UI 状态头差量 + 生命周期"| RT

    HA -->|"hook.intercept (request)"| Host["plugin/host (出站 Scope 鉴权 / 代际 / 有界队列)"]
    RT -->|"host.callback (request)"| Host
    RT -->|"hook.event (notify)"| Host
    RT -->|"session.live (notify)"| Host

    Host --> Plugin["Builtin & External Plugin (pkg/pluginsdk v2.15)"]
    Plugin -.->|"按需分页拉取正文 / 历史轨迹"| DB
```

### 一表完成轨道选型（Skill 决策树）

设计新插件需求时，**严格按以下决策树选择唯一轨道**，禁止混用：

| 你想做什么？ | 选哪条轨道 / 能力 | 通信模式 | 能否冷启动休眠插件 | 典型场景 |
| --- | --- | --- | --- | --- |
| 同步拦截、阻断、改写提示词/上下文/工具入参/工具白名单/审批裁决/压缩策略 | **`hook.intercept`** | `request`（严格超时） | 是 | 安全门控、上下文注入、`allowTools` 工具裁剪、自定义压缩 |
| 响应宿主定向业务回调并确认回执（闹钟、通知点击、快捷键、崩溃恢复、退出前保存 KV） | **`host.callback`** | `request`（有界确认） | 除 `app.quitting` 外均可定向唤醒 | 定时任务触发、点通知跳转、热键触发、崩溃续接、退出前落盘 |
| 订阅离散会话生命周期或脱敏遥测摘要（只读旁路，不阻断主链路） | **`hook.event`** | `notify`（纯异步，必带 `sessionId`） | 仅对可信归属/业务唤醒目标有界异步唤醒（`telemetry.event` 永不唤醒） | 工作树按会话刷新、子会话终态汇报、侧聊归档清理、Trace 实时观察 |
| 追踪会话实时运行态（运行中/审批等待/工具槽位/重试/完成态）或节流正文预览流 | **`session.live`** | `notify`（强类型帧，带 `seq`/`gap`/`reset`） | 否（仅投 Ready 观察者，新 Ready 自动补发初态） | 侧栏状态卡、子会话实时进度灯、代管观察者实时预览 |
| 读取完整历史对话消息或合并投影后的历史调用轨迹 | **`sessions.read/messages`** / **`telemetry.observe/list`** | 插件主动 `capability.request` | — | 回合结束后拉取完整回复正文、打开历史 Trace 分页回放 |

---

## 2. 轨道一：`hook.intercept`（同步分阶段洋葱拦截）

### 2.1 核心语义与唯一 `(hook, phase)` 矩阵

`hook.intercept` 只保留 **6 个真正能同步阻断或改写主链路的控制闸门**（已物理删除只读 `tool.approve(after)` 与 `context.compact(after)`，对应终态观察统一归入遥测源 `approval` 与 `compaction`）。

执行模型为**分阶段洋葱模型**：按 `order`（默认 `0`，小值在外层，范围 `-10000..10000`）稳定正序跑完所有 `before` → 宿主核心操作 → 逆序跑完所有 `after`。

清单解析（`manifestcheck`）、JSON Schema（`manifest-v2.schema.json`）、Go SDK（`srv.OnIntercept`）、线协议解码（`DecodeHookInterceptRequest`）、宿主分发（`Host.Intercept`）与运行时桥接（`SyncPluginInterceptors`）共同遵循 `pkg/pluginapi` 中唯一的 `ValidInterceptorDeclPhase` / `ValidInterceptorWirePhase` 矩阵：

| `hook` 枚举 | 清单/SDK 允许 `phase`（`Decl`） | 线协议实际 `phase`（`Wire`） | 默认超时 | 熔断与失败降级 |
| --- | --- | --- | --- | --- |
| `prompt.submit` | `before` | `before` | `500ms` | 超时/出错放行原文；超 `256 KiB` 回退仍超限时拒绝提交 |
| `model.context` | `before` | `before` | `800ms` | 超时/出错跳过本层变换；超 `256 KiB` 自动走截断回退载荷保留 `allowTools` 裁剪 |
| `tool.approve` | `before` \| `prompt` | `before` \| `prompt` | `1500ms` | 超时/出错交由下一层或宿主默认矩阵裁决；受保护操作绝不放行 |
| `tool.execute` | `before` \| `after` \| `both` | `before` \| `after` | `1000ms` | `before` 超时放行；超 `256 KiB` 回退禁改 `input`；`after` 绝不篡改 `changes` |
| `step.end` | `after` | `after` | `1000ms` | 超时/出错按原步骤结果结束；续轮次数受 `MaxStepEndContinues = 8` 硬顶限制 |
| `context.compact` | `before` | `before` | `2000ms` | 非法 `keep` 或空摘要/空 `head` 回退本体压缩器 |

**去重与超时预算规则**：

- **按展开后的具体 `(hook, phase)` 原子判重**：同一插件**可以**同时声明并注册 `tool.approve(before)` 与 `tool.approve(prompt)`，但禁止重复覆盖同一具体阶段（例如同时声明 `tool.execute(both)` 与 `tool.execute(before)` 会被清单校验与 SDK 注册直接拒绝）。
- 清单可通过 `timeoutMs` 在 `100..65000` ms 之间覆盖默认超时（最大 `65s` 为长脚本留出编解码与调度余量）；单插件在 `30s` 窗口内累计 `3` 次非 `busy` 失败将触发 `30s` 隔离熔断（`CodeBusy` 并发槽排队繁忙不计入熔断）。

### 2.2 各拦截器精确入参、响应与硬安全不变量

所有 `hook.intercept` 响应均使用 `pluginapi.HookInterceptResponse`：

```json
{
  "action": "next | allow | deny | block | ask | continue | done | stop",
  "block": false,
  "reason": "可选拒绝或停止说明",
  "patch": {},
  "shortCircuit": null
}
```

| 拦截点 | 入参核心字段（`req.Payload`） | 允许的 `action` / `patch` / `shortCircuit` | 宿主硬安全不变量 |
| --- | --- | --- | --- |
| `prompt.submit` (`before`) | `{sessionId, turnId, cwd, permissionMode, text, continue}`（超 256 KiB 时回退截断 `text` 并置 `inputTruncated: true`） | `block: true` / `action: "block"\|"deny"`；`patch: {appendContext, overrideCwd}` | **`continue: true` 续轮语义**：v2.12 统一回调 `prompt.submit`，允许 `appendContext`，**硬禁止** `overrideCwd` 与 `block` |
| `model.context` (`before`) | `ModelContextView{sessionId, turnId, scope, readOnly, toolNames, ownSections, sections?, messages?, inputTruncated?}`（默认仅暴露本插件自有命名空间 `plugin/<pluginID>/<key>` 下的 `ownSections` 与当前 `toolNames`；仅在非隔离且未绑定协作角色的主会话中向获授 `prompt.rewrite` 的插件下发可改写段 `sections`——仅限人格风格 `identity`/`guidelines`/`operationalRules`/`tone`/`markdown` 与工程语境 `environment`/`isolation`/`gitSafety`/`workspace` 及既有改写段；仅非隔离会话且持有匹配作用域 `sessions.read`——全局或 `scope="owned"` 命中归属会话——才附带只读 `messages` 副本；超 `256 KiB` 自动回退省略 `messages` 并置 `inputTruncated: true`） | `ModelContextPatch{upsert, remove, sections?, allowTools}`（`upsert` 每条 `{key, lifetime: "epoch"\|"turn"\|"step", text}` ≤ 8 KiB，外置单插件总预算 ≤ 32 KiB / 内置 ≤ 96 KiB；`remove` 仅限自身命名空间；获授 `prompt.rewrite` 的插件可通过三态 `sections`（≤ 64 段、单段 ≤ 32 KiB、总计 ≤ 64 KiB）按洋葱顺序删改或替换上述可改写段，严禁使用受保护保留段 ID；**物理拒绝**旧 `messages`/`addSections`/`removeSections`/`removeCategories`） | 1) **极薄 S0 与运行协议段锁定保护**：S0 安全底线（`charter`）、`userInstructions`、`personalProjectInstructions`（本机「仅自己」项目规范，存于 `<DataDir>/prompt/project-instructions/<projectKey>/PERSONAL.md`，内置对话排在项目共用规范 `projectInstructions:*` 之后、按 100 KiB 截断，外部引擎由核心提示词携带且在隔离态或 `PersonaPolicy` 为 `none`/`replace` 时抑制）、`role:*`、`planMode`、`choices`、`resources`、`deferred_tools`、`projectInstructions:*`、`memory`/`skills` 及他插件命名空间段永不对 `prompt.rewrite` 暴露且永不可被删改，且隔离会话与绑定角色会话自动禁用 `prompt.rewrite`；未授 `prompt.rewrite` 插件的 `epoch` 贡献经 `<plume:plugin-context>` 进入 S3、`turn`/`step` 进入 H2（`community` 锁死 `untrusted_data`），出站剥离 `view.sections` 且入站拒收 `patch.sections`；获授 `prompt.rewrite` 插件改写的段以授权指令级直接进入系统提示词（仍转义伪造 `<plume:*>` 标签）；2) **历史读作用域隔离**：宿主与 `agentbridge` 双重校验 `sessions.read` 作用域，非归属会话绝不向 `scope="owned"` 插件泄露 `messages`；3) **单向交集裁剪**：`有效集 = 宿主基线 ∩ 角色上限 ∩ 插件1 allowTools ∩ 插件2 allowTools`，区分省略（不裁剪）与显式 `allowTools: []`（清空工具表）；4) `Kernel.RunSingleTool` 在任何可短路 `BeforeTool` 之前硬拦非本步工具 |
| `tool.approve` (`before` \| `prompt`) | `{sessionId, turnId, callId, cwd, permissionMode, readOnly, request, isEscalation, isDataDirWrite, protected}` | `action: "allow"\|"deny"\|"block"\|"ask"`；`patch: {appendReason, appendDetail}` | 1) `protected` / `isEscalation` / `isDataDirWrite` 任何时候绝不允许 `allow` 自动放行（强制降级为 `ask`）；2) `appendReason`/`appendDetail` 只能追加，不可覆盖宿主原始风险说明；3) `prompt` 阶段仅在确定即将唤起人工审批卡前触发 |
| `tool.execute` (`before`) | `{callId, tool, sessionId, turnId, cwd, permissionMode, readOnly, input}`（超 256 KiB 时 `input: {}` + `inputPreview` + `inputTruncated: true`） | `block` / `action: "allow"\|"deny"\|"ask"`；`patch: {input, readOnly, askReason}`；`shortCircuit: ToolResult` | 1) `readOnly` 只能 `false -> true` 单向收紧；2) `inputTruncated: true` 时禁止通过 `patch.input` 覆写大入参；3) `patch.input` 须通过宿主受保护路径与畸形 JSON 复核；4) `shortCircuit` 结果的 `changes` 强制置空 |
| `tool.execute` (`after`) | 同 `before` 外加 `output: {content, isError, status, summary, details}` | `patch: {appendContent, details, summary}` | 宿主原始 `ToolOutput.changes` 最终强覆写，外层插件不可篡改文件变更记录 |
| `step.end` (`after`) | `{sessionId, turnId, cwd, permissionMode, step, continueCount, maxContinues, reply, hadToolCalls, naturalFinish}` | `action: "continue"\|"done"\|"stop"`；`patch: {guidance}` | `continueCount >= MaxStepEndContinues (8)` 时强制转为 `done` |
| `context.compact` (`before`) | `{sessionId, manual, idleOnly, note, reason, windowTokens, messages, effective, prevKeptFrom, prevHeadLen, record}` | `patch: {keep, summary, head, via, views}`（**禁止**用 `shortCircuit` 伪装 `patch`） | `keep` 须通过 `ValidateCompactKeep`（禁拆散 `tool_use`/`tool_result` 配对、禁早于 `prevKeptFrom`），非法则回退本体压缩器 |

### 2.3 默认 Harness 与外置执行引擎的真实能力边界

编写依赖同步钩子的插件（尤其是 `model.context` `allowTools`）时，**必须清楚默认 Harness 与外置执行引擎的差异**：

| 能力 | 默认 Harness | 外置执行引擎（`engines`） |
| --- | --- | --- |
| `prompt.submit` | 完整支持（含权限重算与续轮守卫） | 完整支持（含权限重算与续轮守卫） |
| `model.context` 贡献与消息视图 | 每步经 `ContextCompiler` 隔离编译 `epoch`（S3）与 `turn`/`step`（H2）；仅对非隔离会话且持有对应 `sessions.read` 作用域的插件提供只读 `messages` 副本 | 经统一 `CompileExternalContextPlan` 投影至宿主附加系统段，不向插件透传引擎原生消息历史 |
| `model.context` `allowTools` | **每步**硬生效：同时裁剪发给模型的工具表并在 `Kernel.RunSingleTool`（`BeforeTool` 之前）硬拦执行 | **回合级宿主 MCP 生效**：先执行 `CompileExternalContextPlan` 再 `BindTurnMCP`，同步约束宿主 MCP `tools/list`、`tools/call`、`executeDirectWithHooks` 与提示词；**不承诺拦截外置引擎自身原生工具** |
| 外置引擎顶层 Plan 同回合解锁 | 不涉及（默认 Harness 每步重算） | 非永久策略/隔离只读会话在 `planMode` 下按解锁后候选工具集与 `allowTools` 求交；解锁前只读仍由 `mcpbridge` 动态 `effectiveReadOnly()` 拦截；同回合批准 `submit_plan` 后，仅解锁 `allowTools` 允许的写工具，未列入 `allowTools` 的写工具仍保持硬拦截 |
| `tool.execute` | 全部工具 | 仅宿主 MCP 桥接工具可控；外置引擎原生工具仅事后上报 |
| `step.end` / `context.compact` | 完整支持 | 外置引擎拥有独立回合循环与独立压缩协议 |

---

## 3. 轨道二：`host.callback`（宿主定向回调）

`host.callback` 仅允许 `KindRequest`（走界面与事件通道），专门承载需要宿主定向投递与明确回执的 5 类回调（每份清单 `callbacks` 数组上限 **16** 项，已从 `hook.event` 与 `state.sync` 彻底剥离）。

### 3.1 五类回调清单、配套能力与可靠性语义

| `callbacks` 枚举 | 必需能力 | `HostCallbackRequest` 顶层约束 | `Payload` 结构体 | 唤醒与可靠性语义 | Go SDK 注册方法 |
| --- | --- | --- | --- | --- | --- |
| `alarm.fired` | `alarms.manage` | 可选 `sessionId`；禁 `turnId` | `AlarmFiredPayload{alarmId, scheduledForUnixMs, firedAtUnixMs, catchUp?, payload?}` | 宿主按 `pluginID + alarmID + scheduledFor` 生成 ≤128B 确定性幂等 `eventId`，先持久化待确认状态，按需单飞唤醒插件；成功或永久错误后推进/删除，临时失败重启可重试 | `srv.OnAlarm` |
| `notification.clicked` | `ui.notifications` | 可选 `sessionId`；禁 `turnId` | `NotificationClickedPayload{notificationId, actionId?, sessionId?, pageSlotId?, payload?}` | 用户点击顶栏通知时按需唤醒并有界等待回执 | `srv.OnNotificationClicked` |
| `shortcut.triggered` | `global.shortcut` | 可选 `sessionId`；禁 `turnId` | `ShortcutTriggeredEvent{id, accelerator?, gestureToken?}` | 宿主先 `EnsureReady` 取得 `instGen`，签发绑定该代际的一次性 `gestureToken` 后经 `host.callback` 投递（旧 `state.sync(scope="shortcut")` 已物理删除） | `srv.OnShortcut` |
| `turn.recovered` | `sessions.read` | **必填** `sessionId` 与 `turnId` | `TurnRecoveredPayload{stopReason, cwd?, permissionMode?}` | 启动恢复崩溃中断回合时仅投递给具备该会话读取权的订阅者（遵循 `sessions.read` `scope=owned` 隔离）；按 `sessionID + turnID` 稳定幂等键追踪各订阅者确认，全部确认后清理 | `srv.OnTurnRecovered` |
| `app.quitting` | 无 | 可选 `sessionId`；禁 `turnId` | 空 | **仅投递给退出前已处于 Ready 态的实例快照（严禁退出期冷启动休眠插件）**；总预算 `2s`，期间允许执行最终 `host.Store().Set` 等出站 KV 写入 | `srv.OnAppQuitting` |

### 3.2 `app.quitting` 与 `OnShutdown` 的职责分工及退出排空顺序

`Runtime.Close` 执行严格的 4 步幂等排空，彻底消除“退出回调写 KV 与 `state.sync` 竞态”和“退出期误唤醒”：

```mermaid
sequenceDiagram
    participant App as Runtime.Close
    participant Host as plugin/host
    participant Plugin as Ready Plugin

    Note over App: 第 1 步：BeginDrain 停新闹钟/事件入队/唤醒池/重启队列
    App->>Host: DeliverCallbackToReadyInstances(2s 预算, app.quitting)
    Host->>Plugin: host.callback("app.quitting") [锁定已捕获 instGen，零冷启]
    Plugin->>Host: capability.request(store.write / KV 落盘)
    Plugin-->>Host: app.quitting 响应回执
    Note over App: 第 3 步：取消 baseCtx、停闹钟与 SessionLiveHub、等待后台 WG 排空
    App->>Host: host.Close() -> OpShutdown
    Host->>Plugin: shutdown 通知 -> 触发本地 OnShutdown(ctx) [严禁出站 RPC]
    Note over App: 第 4 步：回收租约、UI 挂载表与桌面设备服务
```

> **编写规则**：需要在应用关闭前持久化 KV / 远端收尾时，用 `srv.OnAppQuitting`（并声明 `"callbacks": ["app.quitting"]`）；需要在进程停止（含停用、热更新、空闲回收、熔断、退出）时关闭本地文件句柄或子进程时，用 `srv.OnShutdown`，且 **`OnShutdown` 回调内严禁调用任何 `*Host` 出站 RPC**。

---

## 4. 轨道三：`hook.event`（纯异步会话与遥测事件）

`hook.event` 仅允许 `KindNotify`（入站与出站均显式拒绝作为 `KindRequest`），**100% 强制必填合法非空 `sessionId`**，不再承载全局系统回调，也不再向实时观察流做镜像双投递。

### 4.1 全部 10 类合法事件与强类型载荷

| `events` 枚举 | 必需能力 | 顶层扩展字段 | 强类型 `Payload` 与 SDK 解码器 | 说明与常见陷阱 |
| --- | --- | --- | --- | --- |
| `session.opened` | 无 | 无 | `SessionPathPayload{cwd?}`（`DecodeSessionPathPayload`） | 有该会话路径读权时携带 `cwd`，无权时载荷为空 |
| `session.closed` | 无 | 无 | 空 | 会话关闭 |
| `session.deleted` | 无 | 无 | `SessionPathPayload{cwd?}`（`DecodeSessionPathPayload`） | 宿主在删库提交**前**捕获 `trustedOwner` 与 `cwd` 快照，提交成功后异步派发 |
| `session.archived` | 无 | 无 | `SessionArchivedPayload{archived, cwd?}`（`DecodeSessionArchivedPayload`） | **`archived` 必填布尔值**：`true` 归档、`false` 取消归档；无路径读权时宿主仅剥离 `cwd`、完整保留 `archived` |
| `session.truncated` | 无 | 无 | `SessionTruncatedPayload{cutoffMs}`（`DecodeSessionTruncatedPayload`） | 撤回/编辑历史导致截断；不刷新空闲回收计时，收到后应作废旧历史分页缓存 |
| `session.workspace_changed` | `sessions.read` | 无 | `SessionWorkspaceChangedPayload{previousCwd?, cwd}`（`DecodeSessionWorkspaceChangedPayload`） | 仅投递给对该会话具备读取权的订阅者（`scope=owned` 时严格校验归属） |
| `session.focus_changed` | 无 | 无 | `SessionFocusChangedPayload{paneId?}`（`DecodeSessionFocusChangedPayload`） | 替代旧野字符串 `pane.focus_changed`，**刻意不含 `cwd`** 防止路径泄露 |
| `turn.started` | 无 | 必填 `turnId` | `TurnStartedPayload{turnId?, parentId?, timestampMs?}`（`DecodeTurnStartedPayload`） | 与 `prompt.submit`、`session.live`、`turn.finished` 共享宿主权威 `turnId` |
| `turn.finished` | 无 | 必填 `turnId`、`outcome`（`completed`\|`cancelled`\|`failed`），可选 `error`（脱敏 ≤1024 runes） | `TurnFinishedPayload{stopReason?}`（`DecodeTurnFinishedPayload`） | **真实失败文案在顶层 `ev.Error`**，绝不在 `ev.Payload` 中；宿主已先经 `redact.Text` 脱敏再截断 |
| `telemetry.event` | `telemetry.observe` | 无 | `TelemetryEvent`（`DecodeTelemetryEvent`） | 仅投递给已 Ready 订阅者，**永不冷启动**，且实时载荷已瘦身（见第 6 节） |

> 已物理删除的旧事件：`session.stopped`、`context.reset`（原零生产发射点）以及已迁入 `host.callback` 的 4 类回调事件。

### 4.2 出站统一授权、归属与唤醒分离、SDK 端保序

1. **出站统一 `Scope` 授权（`authorizeOutboundHookEventLocked`）**：
   - 宿主同时校验插件**当前清单**与**实际运行实例清单（`inst.manifest`）**的订阅与能力授权；
   - 严格区分全局 `sessions.read`（`scope == ""`）与受限 `sessions.read`（`scope == "owned"`）：后者仅当 `trustedOwner == pluginID` 时拥有该会话路径读取权；
   - **字段级路径剥离**：缺乏当前会话路径读取权时，对 `session.archived` **只清零 `cwd`、完整保留 `archived`**（绝不整块置 `Payload = nil`）；对 `session.workspace_changed` 直接不投递。
2. **持久化归属与业务唤醒彻底分离**：
   - `ownedSessCache` 只记录持久化 `Summary.Owner`，**绝不把普通会话创建者或通知发布者视为 `owned` 数据读取权归属**；
   - 仅允许 `turn.finished`、`session.opened`、`session.deleted` 触发有界后台唤醒池（4 workers / 64 queue / 15s 单次预算），在唤醒池内执行单飞 `EnsureReady`、复核实例授权后投递一次纯 `hook.event` notify，绝不阻塞全局事件转发协程，也不会为未安装插件启动唤醒池。
3. **SDK 端单会话 FIFO 保序（`orderedHookQueue`）**：
   - 全部 8 类有因果依赖的事件（`session.{opened,closed,archived,deleted,truncated}`、`turn.{started,finished}`、`telemetry.event`）在 `pkg/pluginsdk` 内按 `sessionId` 隔离 FIFO 串行派发（跨会话并发）；
   - 容量上限为单会话 `256` / 全局 `2048`，其中 `telemetry.event` 独享 **75% 子预算**（`192` / `1536`），保证高频遥测洪峰绝不会挤掉预留给 `turn.finished` / `session.deleted` / `session.truncated` 等关键终态的 25% 槽位。

---

## 5. 轨道四：`session.live`（强类型实时运行态与节流增量流）

`session.live`（仅 `KindNotify`）物理替换了旧的 `session.event` 与 `ObservationHub`，用于承载高频会话状态头、工具槽位、重试退避以及受权节流正文预览流。

### 5.1 清单声明与权限分层

| 场景 | `manifest.json` 必需声明 | 收到的数据内容 |
| --- | --- | --- |
| 仅观察自己归属会话的状态头 | 能力 `{"name": "session.observe", "scope": "owned"}` | 仅 `Summary.Owner == pluginID` 会话的 `SessionLiveFrame`（宿主强制清空 `textDelta`） |
| 观察全部会话的状态头（如状态卡、子会话进度） | 能力 `{"name": "session.observe", "scope": "all"}`（或省略 `scope`） | 全部会话的 `SessionLiveFrame`（宿主强制清空 `textDelta`） |
| 观察归属会话状态头 + 正文预览流 | 能力 `{"name": "session.observe", "scope": "owned-drafts"}` + `sessions.read`/`session.manage`（全局或 `scope="owned"`） | 归属会话状态头 + 50ms 节流 `textDelta` |
| 观察全部会话状态头 + 正文预览流 | 能力 `{"name": "session.observe", "scope": "all-drafts"}` + 全局 `sessions.read`/`session.manage` | 全部会话状态头 + 50ms 节流 `textDelta` |

> **安全硬边界**：已物理移除顶层 `observe` / `observeDrafts` / `manage` 字段、`session.observe.all` 与全局独占 Steward 锁；宿主侧 `EmitSessionLiveTo` 无条件复核实例代际 `instGen`、持久化 `trustedOwner` 与 `ResolveSessionObserve` 结果，未授权时一律剥离 `TextDelta`；任何观察流回调均**绝不授予审批响应权限**，`session.manage`（仅开放 `respond`/`answer`）需按插件在详情页独立授权后生效并严格遵循 Plume 原本权限与自保护红线。

### 5.2 `SessionLiveFrame` 精确字段与顺序/重置/缺口协议

```go
type SessionLiveFrame struct {
    SessionID        string           `json:"sessionId"`
    Seq              uint64           `json:"seq"`                        // 每会话单调递增序列号（用于初态与更新屏障）
    TurnID           string           `json:"turnId,omitempty"`           // 宿主权威回合 ID
    StepIndex        int              `json:"stepIndex,omitempty"`        // 同回合内多模型步骤序号
    StreamGen        uint64           `json:"streamGen,omitempty"`        // 流式代际（OnReset 重置时递增）
    Reset            bool             `json:"reset,omitempty"`            // true 表示清除当前未提交步骤预览，保留已完成步骤
    Gap              bool             `json:"gap,omitempty"`              // true 表示发生队列溢出丢帧，禁止静默拼接残缺正文
    Phase            SessionLivePhase `json:"phase"`                      // 主阶段（6 选 1）
    Running          bool             `json:"running"`                    // 独立状态位：是否运行中
    Done             bool             `json:"done"`                       // 独立状态位：是否未读完成态
    Active           bool             `json:"active"`                     // 独立状态位：是否当前激活/可见窗格
    WaitingCount     int              `json:"waitingCount,omitempty"`     // 独立状态位：待审批计数
    ActiveTools      []LiveToolSlot   `json:"activeTools,omitempty"`      // 最多 16 项；每项 {callId, name, status, summary<=256 runes}
    ActiveToolsTotal int              `json:"activeToolsTotal,omitempty"` // 实际活跃工具总数（超 16 项时体现真实总数）
    Retry            *LiveRetryState  `json:"retry,omitempty"`            // {attempt, maxAttempts?, delayMs?, reason<=256 runes}
    StartedAtMs      int64            `json:"startedAtMs,omitempty"`
    FinishedAtMs     int64            `json:"finishedAtMs,omitempty"`
    ObservedAtMs     int64            `json:"observedAtMs,omitempty"`
    TextDelta        string           `json:"textDelta,omitempty"`        // 仅 session.observe(*-drafts) 授权者可见；每帧 <= 32 KiB 原始字节
}
```

**四个核心运行不变量**：

1. **主阶段冲突优先级固定**：`waiting_approval(5) > compacting(4) > tools(3) > streaming(2) > thinking(1) > idle(0)`；`Running`、`Done`、`Active`、`WaitingCount` 保持独立布尔/计数语义，状态卡类插件可同时精确渲染「运行中 + 待审批」。
2. **四层零锁/无阻塞边界**：
   - **Shell UI 主线程**：扫描 `state.App` 前先执行 `rt.HasReadyLiveObservers()` O(1) 短路，无就绪观察者时零遍历；
   - **Runtime `SessionLiveHub`**：仅处理不可变值，维护每会话 `emitMu` 单调 `seq`、`50ms` `strings.Builder` 缓冲（单帧上限 `32 KiB` 以防 JSON 6 倍转义超 `256 KiB` 线限）、外置引擎 `OnToolCallIDReconcile`、删会话立刻作废旧 50ms 定时器、结束回合先刷末段增量再发终态；新 Ready 观察者（`all` 与 `owned` 均支持）自动补发初态快照且不吞已有观察者 diff；
   - **Host `liveQueue`（容量 64）**：队满优先淘汰无 `textDelta` 且非 `reset` 的旧纯状态帧，并将被淘汰会话的首条存活帧标 `Gap = true`；
   - **SDK `peer_dispatch_ui`**：按 `"session:" + frame.SessionID` 串行派发，确保同会话帧绝不并发乱序。
3. **正文流定位为可丢失实时预览**：本轮不暴露 `thinkingDelta`；收到 `Reset: true` 时丢弃当前步骤缓冲；收到 `Gap: true` 时清除残缺预览，等待下一步骤或回合结束后经 `sessions.read/messages` 读取持久化终稿。
4. **跨通道终态防复活约定（极重要）**：`hook.event("turn.finished")` 与 `session.live` 走独立队列，消费方若同时订阅两者，**必须**维护每会话 `lastLiveSeq` 与 `lastFinishedTurnID`（详见第 7.2 节代码范式），避免迟到的在途 `SessionLiveFrame{Running: true}` 把已结束回合复活回运行态。

---

## 6. 遥测体系与历史数据面（14 类来源、落盘完整、实时瘦身）

Plume 复用 `sessions.db v9` 的 `trace_events` 轻量旁路表，**无论是否安装遥测插件均默认落盘**（随会话级联删除与截断回滚），同时向插件提供「实时轻通知 + 历史分页查询」双入口：

1. **14 类 `TelemetrySource`**：
   - `system`、`context`（**保留**，用于历史查询中将合成消息 `Synthetic` 投影为 `context`）、`user`、`thinking`、`assistant`、`tool-call`、`tool-result`、`compaction`、`request`、`retry`、`lifecycle`、`notice`、`approval`、`hook`；
   - 已物理删除零引用的 `subagent`。
2. **落盘完整 vs 实时出站瘦身**：
   - `runtime/telemetry.go` 先将完整脱敏事件写入 `trace_events`（**完整保留 `system.Input` 去重**）；
   - 随后仅对实时推送的 `hook.event("telemetry.event")` 副本执行 `projectLiveTelemetryEvent`：**清空 `Input` 与 `Output`**、对 `Detail` 经 `redact.Text` 脱敏并限幅至 **`≤ 4 KiB`**，保留全部定位与统计元数据（`Seq`、`RecordSeq`、`EngineID`、`Turn`、`Source`、`Status`、`Summary`、`ToolName`、`CallID`、`RequestID`、`Provider`、`Model`、`Usage`、`HookTrace`、`Request`）。
3. **三套序号与关联定位规则**：
   - 实时 `TelemetryEvent.Seq` 仅用于当前运行时实时排序与缺口检测，**禁止直接当作历史分页 `offset`**；
   - `TelemetryEvent.RecordSeq` 为 `*int`（指针类型保留合法 `0` 值），指向 `sessions.db` `records.seq`；`assistant` / `thinking` 落盘后透传真实 `RecordSeq`，工具结果因在工具批结束后才写入 `records` 存在延迟可见性，应结合 `callId` + `requestId` + `source` + `recordSeq` 共同定位；
   - 历史分页接口 `telemetry.observe/list`（默认每页 `500`、上限 `2000`）按实际扫描索引推进 `NextOffset` 并跳过尾部不可投影项，确保含 `context` 合成消息或过滤项位于任意页时 `HasMore` 正常收敛不死循环；收到 `session.truncated` 时须立即清空并重拉本地缓存。

---

## 7. 插件开发标准范式与测试模板（面向 Skill / 开发者）

### 7.1 `manifest.json` 四轨组合最小示例

```json
{
  "manifestVersion": 2,
  "id": "com.example.guard-observer",
  "version": "1.0.0",
  "displayName": "Guard & Observer",
  "description": "演示 v2.13 四轨契约与 model.context 隔离补丁的最小完整清单。",
  "api": { "major": 2, "minMinor": 13, "maxMinor": 13 },
  "runtime": "native-bin",
  "artifacts": {
    "darwin-arm64": {
      "path": "bin/darwin-arm64/plugin",
      "sha256": "<64位小写hex>"
    }
  },
  "activation": { "mode": "onDemand" },
  "interceptors": [
    { "hook": "model.context", "phase": "before", "order": 10 },
    { "hook": "tool.approve", "phase": "before", "order": 10 },
    { "hook": "tool.approve", "phase": "prompt", "order": 20 }
  ],
  "callbacks": [
    "alarm.fired",
    "shortcut.triggered",
    "app.quitting"
  ],
  "events": [
    "session.opened",
    "session.archived",
    "session.deleted",
    "turn.started",
    "turn.finished"
  ],
  "capabilities": [
    { "name": "session.observe", "scope": "all", "reason": "读取跨会话实时状态头" },
    { "name": "alarms.manage", "reason": "触发定时巡检" },
    { "name": "global.shortcut", "reason": "响应快捷键" },
    { "name": "store.write", "reason": "退出前保存插件状态" }
  ]
}
```

### 7.2 Go SDK（`pkg/pluginsdk`）防竞态参考实现

```go
package main

import (
	"context"
	"encoding/json"
	"log"
	"sync"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

type sessionTracker struct {
	mu                 sync.Mutex
	lastLiveSeq        map[string]uint64
	activeTurnID       map[string]string
	lastFinishedTurnID map[string]string
	running            map[string]bool
	archived           map[string]bool
}

func newTracker() *sessionTracker {
	return &sessionTracker{
		lastLiveSeq:        map[string]uint64{},
		activeTurnID:       map[string]string{},
		lastFinishedTurnID: map[string]string{},
		running:            map[string]bool{},
		archived:           map[string]bool{},
	}
}

func registerAll(srv *pluginsdk.Server, tr *sessionTracker) error {
	// 1. hook.intercept：model.context 命名空间贡献与单向工具裁剪（显式空数组 [] 表示禁用全部工具）
	if err := srv.OnIntercept(pluginapi.InterceptModelContext, pluginapi.PhaseBefore, func(
		ctx context.Context,
		req pluginapi.HookInterceptRequest,
		host *pluginsdk.Host,
	) (pluginapi.HookInterceptResponse, error) {
		view, err := pluginapi.DecodeModelContextView(req.Payload)
		if err != nil {
			return pluginapi.HookInterceptResponse{}, err
		}
		_ = view.ToolNames
		allow := []string{"read_file"}
		patch, _ := json.Marshal(pluginapi.ModelContextPatch{
			Upsert: []pluginapi.ContextContribution{{
				Key:      "guard-note",
				Lifetime: pluginapi.ContextLifetimeEpoch,
				Text:     "Only use read_file in this guarded mode.",
			}},
			AllowTools: &allow,
		})
		return pluginapi.HookInterceptResponse{Action: "next", Patch: patch}, nil
	}); err != nil {
		return err
	}

	// 2. host.callback：退出前写 KV（严禁把出站 KV 写入放进 OnShutdown）
	if err := srv.OnAppQuitting(func(ctx context.Context, host *pluginsdk.Host) error {
		return host.Store().Set(ctx, "clean_exit", true)
	}); err != nil {
		return err
	}

	// 3. hook.event：强类型解码，区分 archived=true/false，读取顶层 ev.Error
	if err := srv.OnHook(string(pluginapi.EventSessionArchived), func(ctx context.Context, ev pluginapi.HookEvent) error {
		p, err := pluginapi.DecodeSessionArchivedPayload(ev)
		if err != nil {
			return err
		}
		tr.mu.Lock()
		tr.archived[ev.SessionID] = p.Archived
		tr.mu.Unlock()
		return nil
	}); err != nil {
		return err
	}
	if err := srv.OnHook(string(pluginapi.EventTurnStarted), func(ctx context.Context, ev pluginapi.HookEvent) error {
		p, err := pluginapi.DecodeTurnStartedPayload(ev)
		if err != nil {
			return err
		}
		tr.mu.Lock()
		if p.TurnID != "" && p.TurnID != tr.lastFinishedTurnID[ev.SessionID] {
			tr.activeTurnID[ev.SessionID] = p.TurnID
			tr.running[ev.SessionID] = true
		}
		tr.mu.Unlock()
		return nil
	}); err != nil {
		return err
	}
	if err := srv.OnHook(string(pluginapi.EventTurnFinished), func(ctx context.Context, ev pluginapi.HookEvent) error {
		_, err := pluginapi.DecodeTurnFinishedPayload(ev)
		if err != nil {
			return err
		}
		tr.mu.Lock()
		if cur := tr.activeTurnID[ev.SessionID]; cur == "" || cur == ev.TurnID {
			delete(tr.activeTurnID, ev.SessionID)
			tr.lastFinishedTurnID[ev.SessionID] = ev.TurnID
			tr.running[ev.SessionID] = false
		}
		tr.mu.Unlock()
		// 失败错误统一读取顶层 ev.Error（已由宿主 redact.Text 脱敏）。
		_ = ev.Error
		return nil
	}); err != nil {
		return err
	}

	// 4. session.live：按每会话单调 Seq + lastFinishedTurnID 防止旧帧覆盖与终态复活
	return srv.OnSessionLive(func(ctx context.Context, frame pluginapi.SessionLiveFrame) error {
		tr.mu.Lock()
		defer tr.mu.Unlock()
		if frame.Seq > 0 && frame.Seq <= tr.lastLiveSeq[frame.SessionID] {
			return nil
		}
		if frame.Seq > 0 {
			tr.lastLiveSeq[frame.SessionID] = frame.Seq
		}
		if frame.TurnID != "" && frame.TurnID == tr.lastFinishedTurnID[frame.SessionID] && (frame.Running || frame.WaitingCount > 0) {
			return nil // 忽略已结束回合迟到的运行态帧，绝不复活
		}
		tr.running[frame.SessionID] = frame.Running
		return nil
	})
}

func main() {
	srv := pluginsdk.New(pluginapi.Identity{
		ID:      "com.example.guard-observer",
		Version: "1.0.0",
		API:     pluginapi.V2_15Range,
	})
	if err := registerAll(srv, newTracker()); err != nil {
		log.Fatal(err)
	}
	if err := srv.Run(context.Background()); err != nil {
		log.Fatal(err)
	}
}
```

### 7.3 `plugintest` 四轨闭环单测骨架

```go
h := plugintest.New(t, srv, plugintest.WithCapabilities(pluginapi.CapStoreWrite))

// 1) 测试 hook.intercept
resp, err := h.Intercept(pluginapi.HookInterceptRequest{
	Hook:      pluginapi.InterceptModelContext,
	Phase:     pluginapi.PhaseBefore,
	SessionID: "sess-1",
	Payload:   json.RawMessage(`{"sessionId":"sess-1","turnId":"turn-1","toolNames":["read_file","write_file"]}`),
})

// 2) 测试 host.callback
err = h.InvokeHostCallback(ctx, pluginapi.HostCallbackRequest{
	Name:    pluginapi.CallbackAppQuitting,
	EventID: "cb-quit-1",
})

// 3) 测试 hook.event（含取消归档且 CWD 已剥离）
err = h.EmitHook(pluginapi.HookEvent{
	Name:      pluginapi.EventSessionArchived,
	EventID:   "ev-unarchive-1",
	SessionID: "sess-1",
	Payload:   json.RawMessage(`{"archived":false}`),
})

// 4) 测试 session.live
err = h.EmitSessionLive(pluginapi.SessionLiveFrame{
	SessionID: "sess-1",
	Seq:       1,
	TurnID:    "turn-1",
	Phase:     pluginapi.LivePhaseTools,
	Running:   true,
	ActiveTools: []pluginapi.LiveToolSlot{
		{CallID: "call-1", Name: "read_file", Status: "running"},
	},
})
```

---

## 8. 插件开发与 Skill 生成代码的 10 条必避红线

1. **禁止使用已物理删除的旧符号**：以下符号在 `v2.13` 中均已彻底清除，生成代码或文档时绝对不可引用：
   - 协议与 SDK：`V2_0Range`–`V2_14Range`、`pluginsdk.NewV2`、`OpSessionEvent`、`SessionEventBody`、`OnSessionEvent`、`EmitSessionEvent`、`DeliverHookEvent`、`EmitShortcutTriggered`、`StateScopeShortcut`、`EventSessionStopped`、`EventContextReset`、`EventAlarmFired`、`EventNotificationClicked`、`EventTurnRecovered`、`EventAppQuitting`、`TelemetrySourceSubagent`、`AfterToolApprove`、`AfterCompact`、`BeforePromptSubmitOnContinue`，以及旧 `model.context` 全量覆写补丁字段（`sections`、`messages`、`addSections`、`removeSections`、`removeCategories`）。
   - 运行时内部：`ObservationHub`、`PublishObservation*`、`SessionStatusEmitter`、`SessionLifecyclePayload`。
2. **`session.archived` 必查 `p.Archived`**：永远用 `pluginapi.DecodeSessionArchivedPayload(ev)` 解码并显式判断 `p.Archived`；`archived == false` 为取消归档，绝不可按归档误删子任务、侧聊绑定或状态，也不得假设无 `sessions.read` 插件能拿到 `cwd`。
3. **`turn.finished` 错误读顶层 `ev.Error`**：失败文案由宿主脱敏后放在 `ev.Error`，不要从 `ev.Payload` 里猜 `error`/`text`/`resultText`/`timestampMs` 等弱类型旧字段；如需完整回复正文，在回合结束后调用受权的 `sessions.read/messages`。
4. **跨通道终态防复活**：同时消费 `turn.finished` 与 `session.live` 的插件必须记录 `lastFinishedTurnID` 与 `lastLiveSeq`，丢弃同 `TurnID` 迟到的运行态实时帧，并在收到 `!Running && WaitingCount == 0` 时主动收敛残留运行态。
5. **`allowTools` 区分省略与空数组 `[]`**：不裁剪时不要输出 `"allowTools"` 键；要禁用本步所有工具时显式返回 `"allowTools": []`；且 `model.context` 在 `inputTruncated: true` 回退模式下仍会收到 `turnId` 与 `toolNames`，应照常执行工具裁剪而非放弃处理。
6. **`hook.intercept` 严守阶段白名单**：切勿注册 `tool.approve(after)`、`context.compact(after)`、`prompt.submit(after)`、`model.context(after)`、`step.end(before)` 或在线协议上发送 `both`；需要审批前后双阶段控制时，为 `tool.approve` 分别注册 `before` 与 `prompt`。
7. **`app.quitting` 与 `OnShutdown` 绝不混用**：退出前需要调用 `host.Store().Set` 等出站能力必须写在 `OnAppQuitting`（并声明 `callbacks: ["app.quitting"]`）；`OnShutdown` 仅做进程内资源清理，禁止出站 RPC。
8. **`session.observe` 按需最小声明**：状态卡、进度条类插件只需 `{ "name": "session.observe", "scope": "all" }`，**切勿顺手声明 `"all-drafts"`**，避免平白要求全局 `sessions.read` 权限并承担不必要的文本增量反序列化开销。
9. **遥测实时流不要逐条反查历史**：实时 `telemetry.event` 已刻意剥离 `Input`/`Output`，仅在用户展开详情或首次打开历史会话时按需分页调用 `telemetry.observe/list`，禁止把实时 `Seq` 直接当历史 `offset`，并务必处理 `RecordSeq == 0`（判 `!= nil` 而非 `> 0`）。
10. **严格遵守单行 LF-JSON 帧与脱敏边界**：绝不向 `stdout` 打印调试日志（统一写 `os.Stderr`）；大文件/图片经 `media.save` / `artifact.spill` 传递引用；市场分发与本地验证统一走 `plume-plugin test` → `build` → `check` → `install` 闭环（`GOWORK=off CGO_ENABLED=0`）。
