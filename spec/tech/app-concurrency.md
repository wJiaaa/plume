# L3 应用解耦与并发所有权

本规范约束 `internal/app/**` 的状态所有权归属、五大垂直业务域解耦边界与主线程/后台协程并发所有权，由 `scripts/ci/check-app-concurrency.sh`（Go AST 硬规则，零盲区）与 `scripts/ci/check-imports.sh` 强制保障。

## 开发准则

### 1. 五大垂直域解耦与单轨 `Host`

- `internal/app/{panel,settings,desktop,sidebar,chat}/**` 五大垂直业务域严禁横向 `import`（且 `panel/*` 五个叶子面板包彼此零互引，仅 `panel/frame` 单向组合）。
- 跨大域联动统一经「各包最小显式单轨 `Host` / 窄动作接口（由 `internal/app/shell/wire*.go` 单点装配）+ 共享 `*state.App` 及 `HostBridgeState` OS/窗口宿主原语」两条显式通道协作；严禁新增 `Foo/FooFunc` 或 `Foo/FooFor` 双轨字段，严禁回添 `Bus` 文件/类型。
  - **多动作窄接口契约与壳层单点方法**：跨业务域高频能力仅在单个 Host 实际消费 `≥ 2` 项动作时收敛为 `internal/app/state/workflow` 窄接口（单动作消费者与存在语义分叉的 `OpenFilePreviewAtLine` 继续保留最小显式回调，零生产 `Nop*`）：
    - `SessionActions`（`OpenSession` / `ShowSession` / `SessionTitleByID` / `ReloadSessions` / `DiscardDraft`，`*sessionctl.Controller` 唯一生产实现）：注入 **5 个**多动作 Host（`sidebar/projects.Host`、`desktop/windows.SessionPopoutHost`、`chat/composer.SessionSyncHost`、`desktop/stage.Host`、`chat/tools.Host`）。
    - `WorkspaceNavigator`（`OpenFilePreview` / `OpenPlanPanel` / `OpenURL`，由 `shell/app_actions.go` 极薄实现）：注入 **4 个**多动作 Host（`panel/frame.Host`、`chat/tools.Host`、`chat/transcript/cards.Host`、`desktop/overlays.OverlayCoreHost`）。
    - `OverlayStateReader`（`HasModalBackdropOpen` 非追踪瞬时读 / `WatchModalBackdropOpen` 响应式订阅 / `WatchAnyOverlayOpen` 响应式订阅，由 `shell/app_actions.go` 极薄实现）：注入 **3 个**多动作 Host（`panel/preview.Host`、`chat/tools.Host`、`chat/transcript.Host`），同时单动作消费方按真实响应性命名（`sidebar/rail.Host.WatchModalBackdropOpen`、`sidebar/sessions.Host.WatchAnyOverlayOpen`、`panel/frame.Host.HasModalBackdropOpen`）。
    - 窗口宿主原语 `NotifyPopoutWindows` 归位 `state.App.Host`（`HostBridgeState`，经 `a.NotifyPopoutWindows()` 调用），`internal/app/shell/app_actions.go` 在私有 `*app` 上提供单点编排方法（`notifyPopoutWindows`、`hasModalBackdropOpen`、`watchModalBackdropOpen`、`openFilePreview`、`openFilePreviewAtLine`、`openChatFilePreviewAtLine`、`openPlanPanel`、`openSplitSession`、`onSessionPermissionApplied`、`isProtectedPendingRequest`、`setDefaultPermission`、`workspaceNav`、`overlayState`），取代 `wire*.go` 重复匿名闭包，且 `panel/frame` 不保留双轨回退。
  - **有状态 `Host` / 控制器统一 `Deps` 单点装配（零 `PreserveRuntimeStateFrom`）**：全仓 **24** 个携带私有运行态的 `Host`（`settings/{appearance,providers,storage,dialog}`、`sidebar/{projects,sessions,rail}`、`desktop/{overlays,annotate,windows}`、`chat/{tools,markdown,transcript,filelink}`、`panel/{browser,files,git,plan,preview,sidechat,subagents,terminal,webpreview}`、`shell/hosts/appearance`）与 `sessionctl.Controller`/`turnctl.Controller` 统一采用「匿名嵌入导出 `Deps` + 顶层非导出私有运行态」形态；`shell/wire*.go`（及 `hosts/web/panels_wire.go`）只对 `.Deps` 单点赋值，物理清零 `PreserveRuntimeStateFrom` 与 `prev*` 拷贝补丁（并由 Rule 6 永久禁止回添）。无私有运行态的纯依赖 `Host` 保持扁平不套壳；`sessionctl`/`turnctl` 构造期依赖（`App`/`Worktree`/`Sessions`/`ApprovalTimeout`）、运行期内部状态与动态生命周期钩子（`OnSessionLoaded`/`WakeCollabSession`/`EngineRunner`）留在顶层不进 `Deps`。静态装配完整性与重复 `wireHosts()` 保留 24 个有状态 `Host` 运行态不变性由 `wire_test.go`（`TestWiringCompleteOnNewApp`、`TestWireHostsPreservesAll24StatefulHostsRuntimeState`）反射校验守护。
- 业务实现落入对应垂直域原子包，单域私有 UI 状态归属对应垂直域 `Host`/`Controller`，跨业务域共享状态按第 2 节决策树精准落位，通用无业务辅助落入 `internal/app/state/kit`，严禁把单域状态或业务逻辑堆回 `internal/app/state` 根包与 `internal/app/shell`。
- **主壳宿主资源与回调唯一所有权（零互斥锁）**：`internal/app/shell/pluginops/{capabilities,actions,collab}` 与 `internal/app/shell/hosts/{appearance,web,collab}` 属于 `internal/app/**`，严禁新增任何 `sync.Mutex`/`sync.RWMutex` 或扩大 `allowedStructMutexFields` 白名单；跨线程可见句柄统一使用 `atomic`/`sync.Map` 或下层线程安全服务，UI 状态变更统一经受控调度器回到主线程：
  - `capabilities`：独占插件纯后端/桌面能力装配、`SessionManageHost` 审批与人工请求决议、以及单次提交 `Bind` 的 LIFO 清理栈。解绑时从注册表删除本次引擎监听，并拦截已入队的回调。
  - `actions`：独占命令/提及缓存（按单调 `gen` 屏蔽迟到结果）、可见卡片/代码块追踪、HostAction 路由与 PR/图库/用量导出动作。异步执行捕获发起时的 `state.DraftTarget`，回写核对插件身份、启停代际与实例代际。
  - `hosts/collab` / `pluginops/collab`：`hosts/collab` 独占 `*turncollab.Service`（单实例 `RolePolicyStore` 经 `infra/storage/actor` 增量落盘）、四个原生协作模块及 `AttachRuntime` 过滤器组合（解绑恢复原过滤器）；`pluginops/collab` 仅作为零 GUI 外部插件 `capext` 适配器委托给 `*turncollab.Service`。
  - `hosts/web`：独占 `deskweb.Service`、`panelctrl.Controller`、`webtools.Toolkit` 与外部插件 Web 后端适配器（零互斥锁）。
  - 组合根 `shell` 的 `wirePluginRuntimeV2` 重复接线先幂等摘除旧接线，并确保目录变更触发的后台 MCP 同步先排空退出再还原 `rt.Ext` 钩子；控制器内部严禁经组合根或 UI 回调绕回自身执行同一操作。
  - 父队列转交在 UI 线程按父会话和队列项 ID 独占受理，读库后复核视图与操作代际。受理后清理失败只能补清原消息，数据库读写经同一条 FIFO 保序。

### 2. 唯一状态落位决策树与五条状态所有权铁律

新增任意运行期或界面状态前，必须自上而下按以下 7 步决策树确定唯一落点，严禁先临时塞进 `internal/app/state` 根包：

```text
新增状态归属判断路径：
├─ 1. 属于可独立外置的扩展功能？         ──► 外置插件自身运行态与私有存储
├─ 2. 属于零 GUI 规则 / DB / 网络 / 引擎？ ──► internal/core/* 或 internal/infra/*
├─ 3. 只在组件单次挂载期间存活？           ──► 组件局部 ui.Signal / ui.Memo / OnCleanup
├─ 4. 只有 1 个垂直业务域拥有并读写？      ──► 该业务域的 Host / Controller / 私有 State
│     （同域多子包共用、shell 仅接线、其他域仅查 Has*Modal 均不算跨域）
├─ 5. 跨 ≥2 个垂直业务域共享，且不需要认识 *App / *WindowScope？
│     ├─ 用户持久化偏好 / 恢复数据         ──► state/prefs/
│     ├─ 聊天窗格 / 输入框 / 分屏状态机    ──► state/kit/pane/
│     ├─ 环境卡片与工作区投影              ──► state/environment/
│     ├─ 扩展中心与插件目录纯值 DTO        ──► state/extensions/{.,plugins}/
│     ├─ 审批 / 计划 / 交付 / 协作纯值投影 ──► state/workflow/{.,collabdata}/
│     ├─ 通用工具 / 修订号 / 浏览器与网页原语 ──► state/kit/{.,browserdata,modelpicker,pane,webpage}/
│     ├─ 纯 GPU 动效原语                   ──► state/anim/
│     └─ 跨业务域交互状态模型              ──► state/interaction/{transcript,overlay,navigation,diagnostics,update,welcome}/
├─ 6. 必须由 App / Runtime / SessionView / WindowScope 同时协调多个生命周期？
│     └─► 放入 state 根包对应职责的既有文件（受 ALLOWED_STATE_ROOT_FILES 18 文件封闭清单约束，不得新建根文件）
└─ 7. 尚未明确创建者、写入边界与销毁时机？ ──► 先理清生命周期，严禁临时塞进 state 根包
```

**五条状态所有权铁律**：

1. **状态跟随所有者，信号跟随状态，资源跟随生命周期**：单域私有 UI 状态及其响应式信号留在所属垂直业务域的 `Host`/`Controller`/私有 `State`，不寄存于 `internal/app/state`。
2. **同域多子包共享与主壳接线不构成跨域共享**：同一业务域内多个子包共用状态、`internal/app/shell` 仅承担装配接线，或其他域仅查询 `Has*Modal` 等只读模态谓词，均不是迁入 `state` 的理由。
3. **定义包直出类型，零透明转导出别名**：所有共享类型、常量与构造函数由真实定义包直接对外暴露，严禁在 `internal/app/state` 根包或子包建立跨包转导出别名壳。
4. **`kit` 严禁退化为杂物抽屉**：`internal/app/state/kit` 仅收容无业务所有权的纯工具、修订号原语与跨多域复用的底层数据/微控件（`browserdata`/`modelpicker`/`pane`/`webpage`），不得堆放归属不清的业务状态。
5. **根包生产文件与 `App` 顶层字段双封闭**：`internal/app/state` 根包受 `ALLOWED_STATE_ROOT_FILES`（18 文件）封闭清单与全仓统一 `≤ 20` 上限约束，`state.App` 顶层具名字段受 `allowedStateAppFields` 封闭清单硬守卫，删除自由、新增须经架构评审。

### 3. 主线程零锁与后台协程隔离（Go AST 硬规则）

所有 `internal/app/**` 生产与测试代码必须遵守：

1. **禁止外挂 UI 指针 `map`**：严禁在包级以 UI 指针（含 import 别名、命名 map 类型与嵌套结构体包装键，覆盖 `*state.WindowScope` / `*state.PaneScope` / `*frame.Controller`）建外挂 `map`，严禁在全文件任意位置以顶层 UI 宿主指针（`*state.App`、`*frame.Controller`、`*stateplugins.Registry`，含导入/类型别名与嵌套结构体包装键）声明 `map`（包级函数值内的局部非禁键 `map` 除外）。
2. **禁止白名单外私加锁**：覆盖全 `internal/app/**`（含 `state` 与 `shell` 子包；已退役的 `state/extensions/plugins/registry.go` 已从白名单物理移除，文件级锁白名单收紧至 8 个），主线程状态收敛在 `state.App` 及 UI 视图（**零互斥锁**），并发状态收敛在 `state.Runtime`；严禁白名单外私加 `sync.Mutex`/`sync.RWMutex`（含类型别名、多字段同声明、`new(sync.Mutex)`）、严禁 `uiMu`/`prefsMu`/`syncersMu` 或新增包级锁。跨线程宿主服务（`pluginui.Manager`、`screenhost.Service`）采用精确结构体私有字段白名单（逐文件、结构体名、非导出字段名与锁类型严格匹配，禁止目录通配、导出字段、匿名嵌入及包级/局部锁）。
3. **禁止 `sync.Cond`**：严禁声明 `sync.Cond` 值/指针或调用 `sync.NewCond`；异步队列与串行化统一使用 `internal/infra/storage/actor`。
4. **后台协程严禁越界碰 UI 状态与主线程动作接口（含真实包路径可变 UI 状态追踪）**：后台 `go func`、`Spawn`、`AfterFunc` 沿调用链（含局部闭包、同包函数与方法接收者）严禁在受控 UI 调度器回调（`RT.Dispatch` / `Window.Update` / `c.Post`）之外读写 `*state.App`、`*state.SessionView`、`*state.WindowScope`、`*state.PaneScope`、`*frame.Controller`（`panel/frame.Controller`）以及真实定义包路径下的可变 UI 状态，或调用其 UI 方法与 `Prefs().Load`/`Save`：
   - **真实包路径可变 UI 状态覆盖**：显式追踪 `internal/app/state/kit/pane`（如 `pane.ComposerAutocompleteState`、`pane.ChatPane`、`pane.WorkspaceFileRefCache` 等窗格/输入/分屏可变状态）、`internal/app/state/interaction/*`（`diagnostics`/`navigation`/`overlay`/`transcript`/`update`/`welcome` 各交互子包登记的可变 UI 状态，如 `transcript.{ChatMessage,ToolCallEntry,TranscriptViewport}`、`overlay.*` 等），以及各垂直业务域/主壳有状态 `Host{Deps; <private state>}` 持有、通过匿名嵌入 `Deps` 提升或由只读访问器返回的私有可变 UI 状态（含窄 `view`、包装结构体字段、对 Host 值字段取址如 `&h.Scripts`，以及持有 `ui.Element`/`*ui.ScrollState`/`*markdown.Theme` 的私有状态如 `chat/markdown.markdownCacheState`、`sidebar/projects.ViewState`、`settings/dialog.DialogUIState`、`chat/filelink.fileRefCache`、`shell/turnhost.extensionsHub`），确保清零别名并退回业务域后不留任何并发盲区；
   - **主线程动作接口追踪**：对 `state/workflow.{SessionActions,WorkspaceNavigator,OverlayStateReader}` 三个主线程动作/状态契约接口建立独立值类别 `kindUIActionIface`（**不复用 `kindUISubstatePtr` 向匿名嵌入外层结构体传播的语义，避免对含上述接口的外层 Host 无关字段产生误报**），完整拦截全部 4 类后台调用形式：① 后台闭包与 `else` 回退分支内调用（`go func()` / `rt.Spawn(func())` / `time.AfterFunc(d, func())`）；② 直接后台启动与调度入口（`go h.SessionActions.OpenSession(id)`、`go h.WorkspaceNav.OpenPlanPanel(...)`、`rt.Spawn(h.SessionActions.ReloadSessions)`、`time.AfterFunc(d, h.SessionActions.ReloadSessions)`）；③ 方法值中转与未核实回调透传（`fn := h.SessionActions.OpenSession; go fn(id)` / `fn := h.OverlayState.WatchAnyOverlayOpen; go fn()` / `rt.Spawn(fn)` / `time.AfterFunc(d, fn)`）；④ 经匿名嵌入子 Host 提升的字段调用（如 `Host` 嵌入 `SessionSyncHost`/`SessionPopoutHost`/`OverlayCoreHost` 后的接口方法调用），主线程直接调用以及经 `RT.Dispatch`/`Window.Update`/`ui.Context.Post`（含 `RT.Dispatch(fn)`）调度回主线程的调用均合法放行。慢 I/O 放后台，状态变更统一经受控调度器回到主线程。
5. **`state.App` 形状、业务域使用边界、核心共享字段写入边界与顶层字段封闭守卫**：
   - **形状与业务域使用边界**：`state.App` 严禁匿名嵌入及回添 `Bus`。五大业务域通过入口参数或短生命周期 `view{app, host}` 直接使用 `*state.App`；后台访问由 Rule 4 约束，核心字段写入由 Rule 5d 约束；禁止把 `*state.App` 拆成闭包字段转发。
   - **六项核心共享字段 Route B 终态锁死与单点写入边界**（仅对生产代码生效，测试夹具不受限；缺失 `state.App`、缺失任一受保护字段、回流旧导出名 `Draft`/`History`/`HistoryIdx`、或导出任一受保护槽位可写 `*ui.Signal`/`*ui.Store` 均直接报错）：
     - `App.CurrentID`（导出只读）：仅允许 `internal/app/state` 的 `(*App).CommitActiveSession` 对当前接收者赋值，唯一响应式触发器为 `StageNavSnap`。调用方先绑定目标窗格再提交会话；后台只读 `Runtime.CurrentSessionID()`；同 ID 不重复通知插件，定向更新草稿不得切焦。
     - `App.draft`（包内私有，导出只读访问 `DraftView()`）：视图指针只允许 `CreateDraftView` 和 `DetachDraftView` 写入；禁止重新导出 `App.Draft` 或暴露 `&a.draft`。转正及拒启回滚须按实例摘除，主动丢弃通过 `DiscardDraftView` 先摘除再释放。
     - `App.history` 与 `App.historyIdx`（包内私有，导出只读快照 `HistorySnapshot()`）：仅通过 `PushHistory`、`StepHistory`、`ReplaceCurrentHistory` 和 `RemoveHistorySessions` 维护；禁止重新导出 `App.History`/`App.HistoryIdx`。导航按钮通过 `CanStepHistory` 复用实际跳转规则。
     - `SessionView.Queue` 由 `turnctl` 负责入队、编辑和出队。草稿转正先校验视图归属并提交待发快照，受理后再发布正式会话和投递插话。拒收保留原队列与代际，已受理的编辑落库失败按视图实例和代际复核后对账。由 `go test` 中的草稿接管、投递和队列回归用例校验。
     - `App.Sessions`（导出只读，响应式触发器为 `SidebarSignals().WatchSessions()`）：仅允许 `internal/app/state` 的 `(*App).ReplaceSessionList`、`InsertSessionSummary`、`PatchSessionSummary`、`RemoveSessionSummaries` 修改当前接收者的切片与摘要字段；其中 `(*App).ReplaceSessionList` 的生产直接调用仅限 `internal/app/shell.Run` 与 `internal/app/shell/sessionctl.(*Controller).ReloadSessions`，且严禁作为方法值或方法表达式传递/缓存。禁止在其余位置整表赋值、字面量初始化、取址（`&a.Sessions` / `&a.Sessions[i]` / `&a.Sessions[i].Field`）、索引/字段写入（含后续动态新增的 `session.Summary` 字段）、调用 `Summary` 指针接收者方法（如 `UnmarshalJSON`），或以 `append` 首参、`copy` 目的、`clear`、`slices.{Delete,DeleteFunc,Insert,Replace,Compact,CompactFunc,Reverse,Sort,SortFunc,SortStableFunc}`、`sort.{Slice,SliceStable}` 等原地修改。
     - `App.Views`（导出只读，响应式触发器为 `WatchViewsRev()`）：仅允许 `internal/app/state` 的 `(*App).AttachSessionView`（登记与按需空初始化）、`(*App).DetachSessionView`（`delete` 按实例摘除），以及 `internal/app/shell.newApp` 构造期空 `Views: map[string]*state.SessionView{}` 字面量（`EnsureSessionView` 复用 `AttachSessionView`，新建拒受回滚通过 `DiscardNewSessionView` 处置并复用 `DetachSessionView`）。禁止在其余位置重绑、非空初始化、按键写入、直接 `delete`/`clear` 或 `maps.{Copy,DeleteFunc,Insert}` 原地修改；`v := a.Views[id]` 后操作 `v.Loading` 等视图内部字段仍按主线程与业务规则放行。
   - **细粒度状态写入纪律与模态单源派生**：
     - 共享高频多写热点在编译期用 Go 非导出私有字段 + 单点写口封口并内聚对应信号递增：`App.{errorText,projects,models,modelIdx,lastChosenThinkingEffort}`（`SetErrorText`、`ReplaceProjects`/`AppendProject`/`RemoveProjectAt`/`UpdateProject`/`UpdateProjects`、`ReplaceModels`/`SetModelIdx`、`SetLastChosenThinkingEffort`）、`SettingsUIState.{open,section,openAtLogin,openAtLoginLoaded}`（`SetOpen`/`SetSection`/`SetOpenAtLogin`/`SetOpenAtLoginLoaded`/`CacheOpenAtLoginQuiet`）、`SessionListState.{rename,confirmDelete,projDrag,sessDrag}`（`OpenRename`/`CloseRename*`/`OpenDeleteConfirm`/`CloseDeleteConfirm*`/`CloseDialogsForWindow`/`CancelAllDrags` 保留 3 路 `DragY` 信号指针并同步清 `Groups.Drag`）、`AgentRuntimeState.approvals`（`EnqueueApproval`/`ReplaceApproval`/`RemoveApproval*`/`ClearApprovals`）、`ChatSplitState.{stageW,stageH}`（`SetStageSize`/`SetStageWidth`/`SetStageHeight`）、`AppearanceState.view`（`View()`/`SetView()`，仅留视图快照与 3 个修订信号）及 `pane.ComposerDraftState.{nextAttachmentID,nextQuoteID}`（`AllocAttachmentID()`/`AllocQuoteID()`）。`SharedComposerCaches` 仅保留跨多域真共享的 3 项缓存（`MediaBitmaps`/`VideoThumbs`/`MarkdownImages`），其余单域缓存留在所属 `Host`；其余已有 `Set*` 写口的状态（含 `prefs.Store`、跨窗确认框/浮层及业务域 Host 懒信号字段）一律经 `Set*` 提交，**严禁绕过 `Set*` 直接裸写导出字段**（否则对应信号静默失步）。
     - 原地修改切片、映射或复杂结构体成员后，因全局粗域广播已拆除、无兜底整树刷新，**必须显式调用对应的细粒度 `Bump*()` 或 `Touch()`** 唤醒订阅者，严禁新增镜像信号或 `Sync*Signal()` 拷贝壳。
     - **模态单源派生**：新增或调整弹窗统一在所属模态判断函数内直接读取响应式 `Watch*` 信号（MyGo 每次重跑重新收集依赖，允许 `||` 短路且不漏订阅），严禁回添 FNV 浮层版本聚合器（`Watch*OverlayVersion`）或跨包手工复制第二份模态清单。
   - **持久化根禁止持有 `*ui.Memo[T]`**：全仓跨包结构可达性校验严禁从持久化根（`state.App`、`state.WindowScope`、`state.PaneScope`、`state.SessionView` 与各面板叶子 `panel/*.TabState`）沿任意结构体/指针/容器/类型别名链路持有 `*ui.Memo[T]` 或 `ui.Memo[T]`；`ui.Memo` 必须绑定具体视图组件的渲染作用域生命周期。
   - **合法读取与别名覆盖边界**：主线程直接读取、`len`、比较、遍历、`session.Summary` 值接收者方法（`IsChild` / `SessionKind` / `SpawnOriginID` / `ParentID` / `TopLevelAncestor` / `IsSubsession`）、`copy` 来源、`append([]session.Summary(nil), a.Sessions...)` 展开源、`slices.Clone`/`maps.Clone` 独立副本排序/修改、独立同名结构体（含引用外部包字段）、同名遮蔽与重绑定局部变量、以及同包纯只读辅助函数均直接放行。AST + `go/types` 精确覆盖函数内别名链、解引用、类型别名、保留底层存储的类型转换、子切片、闭包捕获、分支汇合、以及仓库同包 `sessions()`/`views()` 读回调、借用字段与同包写辅助函数（带递归已访守卫）；普通同名函数、值接收者、嵌套匿名闭包、授权方法内写其他 `*App` 实例均不继承授权。跨包间接借用、容器再包装、嵌套指针（如 `Summary.Stop` / `SpawnedFromMeta`）写入、反射与 `unsafe` 列入人工评审，严禁借此绕过所有权。
   - **`Rule 5e`：`state.App` 顶层字段显式封闭清单硬守卫**：`app_concurrency_ast.go.tmpl` 以显式封闭白名单 `allowedStateAppFields` 校验 `internal/app/state/app.go` 中 `type App struct` 的全部顶层具名字段——删减既有字段自由放行，新增任何未登记在白名单内的顶层字段直接阻断报错，防止在根包文件数封顶后继续把单域私有字段塞进 `state.App`；确需新增跨多生命周期共享字段时，须先按第 2 节状态落位决策树确认并经架构评审同步更新白名单。
   - **跨窗共享状态**：会话窗和面板窗统一经 `state.App.EnqueuePopoutToast` 与 `DrainPopoutToasts` 管理提示，计数与代次由 `state` 私有持有，外部通过 `ToastCount` 读取。丢弃未转正的草稿统一调用 `sessionctl.Controller.DiscardDraft`。主窗和独立窗提交规则的回归入口为 `TestComposerSubmitGuardsAcrossWindows`。
6. **禁止回添已退役桥接与清旧符号**：生产与测试严禁回添 `ensureBus`、`EnsureCollabRuntime`、`RenderPopout`、`PreserveRuntimeStateFrom`，以及已物理退役的 `MygoUpdaterAdapter`、`ChatSplitRatio`/`chatSplitRatio`/`ResolvedChatSplitRatio`、`WatchSideChatModel`/`SetSideChatModel`、`IsSessionVisibleWith`、`BuildPanel`、`BuildSingleStackedLayout`、`FlushPendingPanelHeaderActions`、`EnsureLocalExtensionsLoaded`、`EnsureWorkspaceFilesLoaded`、`ApplyAutocompleteFromClick`、`ActiveCommandArgHint`。
7. **禁止回添旧测试壳**：严禁回添 `shell/compat_*_test.go`、`compat_bridge_*`、`compat_state_*` 文件及 `shell/*_test.go` 裸 `&app{}`。
8. **`DispatchFn()` 必须逐点判空**：调用 `DispatchFn()` 前必须在当前作用域与控制流上显式判空，严禁直接链调 `DispatchFn()()` 或用 `HasDispatch`/同名遮蔽掩盖。
9. **禁止 `internal/app/state/**` 生产代码跨包转导出别名**：`check-app-concurrency.sh` 扫描 `internal/app/state` 根包及其全部子包的非 `_test.go` 生产文件，硬拦截两类透明转发壳（普通结构体/常规变量定义与 `*_test.go` 放行）：
   - 跨包类型别名：`type X = pkg.Y`（指向任意导入包的别名声明）；
   - 跨包符号/构造函数透传转导出：包级 `var X = pkg.X`（右侧直接引用项目内导入包 `plume/...` 或 `github.com/wJiaaa/plume/pkg/...` 导出符号，如 `var NewFoo = pane.NewFoo`、`var DefaultX = prefs.DefaultX`）。

### 4. Rule 5 读写正反例速查

| 场景 | 合法写法（放行） | 禁止写法（拦截） |
| :--- | :--- | :--- |
| 列表读取与排序 | `list := slices.Clone(a.Sessions); sort.Slice(list, ...)` 或 `for _, s := range a.Sessions { _ = s.IsChild() }` | `sort.Slice(a.Sessions, ...)`、`sub := a.Sessions[1:]; slices.Reverse(sub)` |
| 摘要字段变更 | `a.PatchSessionSummary(id, func(s *session.Summary) { s.Pinned = true })` | `a.Sessions[i].Pinned = true`、`&a.Sessions[i]`、`a.Sessions[i].UnmarshalJSON(raw)` |
| 列表增删与全量发布 | `a.InsertSessionSummary(sum, 0)`、`a.RemoveSessionSummaries(removed)`；全量发布仅在 `shell.Run` / `sessionctl.(*Controller).ReloadSessions` 调 `a.ReplaceSessionList(list)` | `_ = append(a.Sessions, sum)`、`slices.DeleteFunc(a.Sessions, ...)`、其他入口调用或取 `a.ReplaceSessionList` 方法值 |
| 视图登记、摘除与内部状态 | `v, _ := a.EnsureSessionView(id); v.Loading = true`、`a.AttachSessionView(id, v)`、`a.DetachSessionView(id, v)`、`a.DiscardNewSessionView(id, v)` | `a.Views[id] = v`、`delete(a.Views, id)`、`clear(a.Views)`、`maps.Copy(a.Views, src)` |

## 检查点

- 改动 `internal/app/**` 未引入五大业务域间横向 `import`，新增状态已按第 2 节「唯一状态落位决策树」归位（单域私有 UI 状态留在对应业务域 `Host`），未在 `internal/app/state/**` 生产代码中添加跨包转导出别名，未把新逻辑直接塞进 `internal/app/shell`。
- 后台协程均在启动前捕获 `c := ui.Current()`（或受控调度器）并通过 `c.Post` / `Window.Update` 回到主线程修改 UI 状态（含 `state/kit/pane`、`state/interaction/*` 与各业务域 `Host` 持有的可变 UI 状态），运行时生命周期上下文统一取自 nil 安全的 `(*state.Runtime).LifeContext()`，并支持取消或忽略过期回调（如递增世代号 `gen`/`OpGen`）。`OwnsSharedConfirm` 严格要求非空且匹配的 `WindowID`；`ExtractPopoutWebViewFactory` 单轨保留 `(*mygo.WebView, error)`；`chat/**` 业务数据源统一从传入的 `ChatPane` 单轨读取；`PlanReply` 单轨使用 `Action` 枚举（保留 `workflow.HumanResponse.Declined`）；`ConfigureDocumentMarkdownOptions` 不再携带无用 `theme.Palette` 参数。
- 生产代码修改 `state.App.{CurrentID,Sessions,Views,draft,history,historyIdx}` 全部经 `internal/app/state` 唯一授权原语提交；未向 `state.App` 添加封闭清单 `allowedStateAppFields` 之外的新顶层字段（确需新增须先经架构评审）。
- 校验命令：`GOWORK=off bash scripts/ci/check-app-concurrency.sh`、`PLUME_RACE_INCLUDE_SHELL=1 make race-changed`；改动门禁脚本或模板时补跑 `GOWORK=off bash scripts/ci/check-app-concurrency.sh --self-test`。

## 事实来源

- `scripts/ci/check-app-concurrency.sh`、`scripts/ci/lib/app_concurrency_ast.go.tmpl`
- `internal/app/state/`、`internal/app/shell/wire*.go`
- `docs/features/backend-data-and-pure-mygo10-architecture.md`（第五、六、九章）
- 相关 rule：[`architecture-layout.md`](./architecture-layout.md)、[`mygo-runtime.md`](./mygo-runtime.md)、[`verification-e2e.md`](./verification-e2e.md)
