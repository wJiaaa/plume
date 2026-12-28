# Plume 架构（MyGo 原生原子化架构）

Plume 现已全面切换为基于 Go 与 [MyGo](https://github.com/egoist/mygo) 的原生 GPU 渲染桌面架构并成为 `main` 默认基线：整个应用是单进程原生 Go 程序，无 Electron 或内嵌浏览器（原 Electron 实现保留在历史提交 `1f220b04`，如需追溯可执行 `git show 1f220b04:ARCHITECTURE.md`）。

全仓原子化分层架构与硬红线决策见 [docs/adr/0005-atomic-modular-architecture.md](docs/adr/0005-atomic-modular-architecture.md)，原生 UI/UX 五层原子封装与七大渲染子系统规范见 [docs/features/ui-ux-design-system.md](docs/features/ui-ux-design-system.md)，后端运行时内核、L0 统一持久化数据底座与纯血 MyGo 1.0 零双轨架构规范见 [docs/features/backend-data-and-pure-mygo10-architecture.md](docs/features/backend-data-and-pure-mygo10-architecture.md)，插件 v2 架构、Go 原生单轨、双层 UI 与纯标准库契约子模块边界见 [docs/adr/0002-native-plugin-boundary.md](docs/adr/0002-native-plugin-boundary.md)、[docs/adr/0006-plugin-v2-architecture.md](docs/adr/0006-plugin-v2-architecture.md)、[docs/plugins/v2.md](docs/plugins/v2.md) 与 [docs/features/plugins-and-market.md](docs/features/plugins-and-market.md)。

## 架构关键决策

| 维度 | 旧 Electron 实现 | 现行 MyGo 原生架构 |
| --- | --- | --- |
| 进程模型 | 渲染、Agent、主进程三进程经 `@plume/rpc` 通信 | 单进程主体：Agent 主循环、后台任务、协作调度与文件/网络 I/O 均在 goroutine 执行，结果与审批经 `Window.Update` 回到主线程；外部第三方插件以独立子进程经宿主不可变 staging 与受控启动器运行 |
| 插件体系 | JS 插件同时侵入 Agent 与 React 渲染进程 | 纯契约同构双层分离：① **10** 个内置协作/运维/浏览插件后端全部归口 `internal/plugin/builtin/**`（零 `plume/internal/...` 依赖，消费 `pkg/pluginsdk` 经 `InMemoryTransport` 运行，彻底移除内嵌 `embed.FS` HTML 资产与通用 `host_native` 渲染器；`internal/plugin/builtin/documents` 保留为纯后端工具库；双会话分屏舞台与原生界面指令底座分别内建于 `desktop/stage` 与 `core/agent`；原内置 `ops/usage` 与 `vcs/worktree` 已收归本体 `settings/dialog/{usage,worktree}` 与 `sidebar/projects`，经 `actions.NativeBuiltinSpec` 保留统一开关）；复杂与专属原生界面归口 `internal/app/pluginviews/` 下 **7** 个原生视图叶子包，经主壳静态登记 **17** 个 `(PluginID, Slot, SlotID)` 原生视图绑定（含 `subagent-delivery` `plume.subagents/agent_delivery/subagent-delivery` 与 `V26`–`V27` `plume.bots` 主页与左栏；原 `V05` `plume.sessions/send-message-card` 已退役改走零 IPC `UISlotToolLine` 与正文极简 `session://` 链接；原 `scheduled`、`ssh`、`review`、`pull-requests` 与独立画廊页均已迁出至官方市场插件，本体 `plume.image` 切为 `onDemand` 仅留对话流生图卡片 `image-card`），与保留声明式轻槽位（`session_mark`、`environment_section`、`native_settings` 等，走 `pkg/uischema` + `pluginsurface`）按单槽单所有者排他协作；② `internal/plugin/runtime` 是全仓唯一的插件目录、热启停、设置 KV、实时运行态（`SessionLiveHub`）与单轨生命周期（`PublishLifecycle` / `PublishSessionDeleted`）事实源（零 IPC 工具行与回复改写规则独立归口 Tier A `internal/plugin/runtime/rules`），`internal/app/shell/pluginui` 维护静态 `(PluginID, Slot, SlotID)` 绑定与 `ValidateBuiltinViewBindings` 双向核验、统一 `MountSeq`/`InstanceGeneration` 挂载表、宿主单次手势登记表及按版本与来源预编译的不可变槽位快照，`internal/app/state/extensions/plugins` 收敛为纯值 DTO 包；③ 外部插件采用纯标准库契约子模块 `pkg/`（当前 **`v2.13`** `V2_13Range`，含四轨正交 `hook.intercept`/`host.callback`/`hook.event`/`session.live` 契约、声明式 `roles` 与最小读/命名空间隔离 `model.context` 契约）+ `internal/plugin/host/` + `internal/plugin/launcher/`（不可变 staging 校验、注入类环境变量净化、单 PGID / Job Object 进程树回收）+ 零 GUI 外部执行引擎编排层 `internal/plugin/engine/` |
| 数据目录 | `~/.plume` | 独立 `~/.plume-mygo`（支持 `PLUME_MYGO_HOME` 覆盖），隔离 SQLite 会话库、0600 偏好队列、加密 Vault 密钥库、插件目录与 5MiB 轮转日志 |
| 模型配置 | 单独表单或 Magpie 插件 | 统一多服务商管理（Anthropic / OpenAI / Gemini / ChatGPT OAuth / 自定义端点）+ Magpie 双向网关编辑 + 共享 `modelpicker` 选择器 |
| 动效与滚动 | `motion.css` 与浏览器滚动 | 主题/动效统一经 `internal/ui/tokens/motion` 与 `internal/ui/tokens/theme` 门面封装（CI 强制防裸调）；全站滚动统一走 `internal/ui/atoms/layout.NativeScroll` 与 `AttachNativeListPhysics`（原生滚动物理 + 独立统一 Overlay 滚动块） |

## 目录全景（双模块共 229 个生产包：根 `plume` + 222 个 `internal/` 原子包 + 6 个 `pkg/` 契约包；`check_package_layout.py` 统计 228 个 `internal/` + `pkg/` 原子包）

> 硬性工程红线：根目录仅 2 个 `.go` 文件；`internal/` 仅 5 个顶层大域，`internal/app/` 精确受控于 8 个已登记应用域白名单 `ALLOWED_APP_DOMAINS`（`chat`/`desktop`/`panel`/`pluginviews`/`settings`/`shell`/`sidebar`/`state`，不纳入 `EXACT_RELAXED_FANOUT_DIRS`）；代码目录默认直接子目录扇出 **≤ 7**（仅精确非递归集合 `EXACT_RELAXED_FANOUT_DIRS` 放宽宽度：`internal/plugin/builtin` 及其 3 个显式分组目录、`internal/app/desktop`、`internal/app/panel`、`internal/app/settings/dialog`）；历史 `internal/app/shell/builtin` 与 `internal/app/state/extensions/views` 已永久退役并由 CI 拦截回潮；全仓任意 Go 包手写生产 `.go` 文件数默认 **≤ 20**（仅 `EXACT_RELAXED_PKG_FILES` 精确非递归特批 `internal/app/state` 与 `internal/app/pluginviews/collab/bots` 放宽至 **30**）；所有手写生产 `.go` 文件 **≤ 650 行**（零压行 AST 违规）。

| 位置 | 层级 | 包数 | 职责与核心子包 |
| :--- | :---: | :---: | :--- |
| `main.go`、`automation_e2e.go` | L3 入口 | 1 | 极薄根目录入口（≤ 30 行，仅调 `shell.Run()`）与唯一 `-tags=e2e` 自动化构建桩；`resources/icon.png` 仅留安装包图标源 |
| `pkg/{pluginapi,uischema,pluginsdk,internal/*}` | L0 契约 | 6 | 独立纯标准库 Go 契约子模块（`module github.com/wJiaaa/plume/pkg`，`go 1.22.0`，协议 **`v2.13`** `V2_13Range`，含 `pluginapi`、`uischema`、`pluginsdk/{.,plugintest}`、`internal/{manifestcheck,strictjson}`，零第三方依赖与 cgo；收敛 `hook.intercept`/`host.callback`/`hook.event`/`session.live` 四轨正交契约、14 项遥测源、声明式 `roles` 与最小读/命名空间隔离 `model.context`，`pluginapi` 冻结 ≤ 17 个生产文件；已清除 `views_device.go` / `MediaGallery*` 与 `pluginsdk/uibuild`，沉淀通用 `media.rw/{upsert_asset,query_assets,lineage,delete_asset}`、`files.export/reveal` 与 `HostActionSend` 媒体附件原语；`uischema` 收敛至 16 个原生轻槽位、13 种轻量节点与 64 KiB 单一预算） |
| `internal/infra/` | L0 底座 | 16 | 零业务、零 GUI 基础设施原子层：`assets/`、`doctext/`、`locales/`、`netguard/`、`platform/{.,ota/{.,otagen},screencap}`（`platform` 12/20 生产文件，含下沉的 `cli_link.go` 使桌面主程序零 `esbuild`；`screencap` 为无状态 L0 原生抓屏与窗口枚举原语）、`redact/`、`storage/{actor,applog,atomicfile,jsonstore,prefs,sqlitedb,vault}` |
| `internal/core/` | L1 领域 | 43 | 零 GUI 核心业务领域层：`llm/{.,catalog,transfer,anthropic,openai,ops,images}`（7）、`providers/`（1）、`workspace/{.,approval,filechanges,gitutil/{.,worktree},project/{.,scripts},resources,sandbox,scratch}`（10，含工作区脏路径追踪器 `WorkspaceDirtyTracker`）、`session/`（1，Schema **v9** 关系投影，含中立媒体元数据表 `media_assets`、衍生血缘表 `media_lineage` 与轻量遥测旁路表 `trace_events` + RO 无锁并发读）、`agent/{.,compaction,delivery,guard,prompt,workflow,tools/{.,ext,runtime},runtime/{bgjobs,telemetry,mcp/{.,content,oauth,store,transport},wakeups,websearch}}`（18，根包内聚原生界面 `ui_help` 工具、`NativeUIDiagnostics` 与每步 `allowTools` 前置硬拦）、`commands/{.,market,memory,skills}`（4）、`appearance/{.,background}`（2） |
| `internal/plugin/` | L1/L3 插件 | 35 | 内置与外部原生插件微内核：`builtin/*`（11：10 个零内部依赖纯契约内置插件 + `documents` 纯后端工具库，全部零 GUI）、`engine/`（1，零 GUI 无头外部执行引擎编排与 4 动作同步屏障）、`host/*`（7，纯标准库 + 契约包）、`launcher/`（1，不可变 staging 启动、环境净化与进程树回收）、`runtime/*`（12，全仓唯一插件目录/启停/设置 KV/通用闹钟与通知中心/类型化生命周期事实源，含 `serviceLifecycleWG` 确定性关停排空、Tier A 零 GUI 规则包 `rules`、`capimpl` 公共能力底座、`capext/{.,appearancehost,media,subsessions,webhost}` 无环能力叶子——其中 `capext/subsessions` 统一子会话协作与 `LaunchPolicy` 策略事实源且零反向依赖 `capext`）、`harness/`（1）、`cli/{.,plume-plugin}`（2） |
| `internal/ui/` | L2 UI | 34 | 四级原子设计原生 UI 体系（零 `*app`、零业务依赖）：`tokens/{theme,motion,icons,codetheme,markdownstyle}`（5）→ `atoms/{action,display,edgefade,feedback,layout/{.,viewport},mascot,primitive}`（8）→ `molecules/{agentplan/{.,status},codeview,diffstream,docgrid,form,overlay/{.,lightbox},table}`（9）→ `engines/{annotate,backdrop,thinking,pluginsurface,richinput/{.,composer},nativeui,markdown/{.,diagram,tail,syntax,spans}}`（12；其中 `pluginsurface` 提供零 `pluginapi` 依赖的 `pluginsurface.View` 与严格守住跨 `≥ 2` 插件公共准入边界的 `NativeHost`、经 `SetTextResolver` 注入动态多语解析器实现零重建切语与零硬编码中文、精确 `SurfaceID` 文档身份、6 元组草稿隔离与 5 参 `ActionCallback`，聚焦 16 类原生轻槽位与 13 种轻量节点，已物理移除整页/模态声明式渲染器与 `pluginsurface/widgets`；零 IPC 规则已抽离至 `internal/plugin/runtime/rules`） |
| `internal/app/state/` | L3 状态内核 | 12 | 共享状态内核与动作契约：`state`（主线程 `App` 零锁 + `Runtime` 并发隔离，建立 `App` → `WindowScope` → 持久 `PaneScope`/`ChatPane` 三级非重叠生命周期与每窗口/每窗格独立细粒度信号，持有强类型 `SplitStage` 与 `NativeUIDiags`；`App.Panels` 与 `state/panel_views.go` 已物理退场，零面板活资源句柄）、`anim`、`diagnostics`、`environment`、`extensions/{.,browserdata,plugins}`（`plugins` 收敛为纯值 DTO 包）、`kit/{.,modelpicker,pane}`、`prefs`（`SavedPanelTab.RestoreBlob`/`SavedPanelState.ActiveKey` 单轨持久化与 `LoadPreferences` 边界一次性历史归一化）、`workflow`（轻量身份契约 `PanelOwnerKey`/`PanelTabRef`、叶子生命周期接口 `LeafPanel` 与主线程会话动作契约 `SessionActions`） |
| `internal/app/pluginviews/` | L3 原生视图 | 7 | 独立内置插件原生视图域（目录根不建 Go 包，零互引、零互斥锁、仅允许直接导入 MyGo、`internal/ui/**`、`pkg/pluginapi`、单包 `internal/infra/locales` 与纯计算标准库，零核心域/存储/网络/IO/状态底座直连，由 `check_imports.py` 与 `check_builtin_views.py` 双重强制隔离）：`collab/{bots,sidechat,spawnsession,subagents}`、`ops/image`、`web/{browser,preview}`，承接全部 **17** 个静态原生绑定（`ops/usage` 与 `vcs/worktree` 已收归本体 `settings/dialog/{usage,worktree}` 与 `sidebar/projects`；`plume.sessions` V05 回执卡已退役改走零 IPC `UISlotToolLine`；`ops/image` 仅保留对话流生图卡片 `image-card`，原独立画廊页已外置为 `com.plumeai.gallery`） |
| `internal/app/panel/` | L3 右侧面板 | 8 | `frame.Controller`（主线程零锁，纳入并发 AST 守护）唯一掌管面板布局、页签生命周期、拖拽松手单点落盘与契约面板 `MountSeq` 重挂；5 个零互引原生标签叶子面板包（`terminal`、`files`、`preview`、`git`、`plan`；原 `skinstudio` 已外置）各自按 `TabRef.ID` 自治持有活资源并统一实现 `LeafPanel`（`Restore`/`Snapshot`/`SetVisible`/`Dispose`），由 `frame/{.,diagnostics,startpane}`（3 包）单向组合 |
| `internal/app/settings/` | L3 设置中心 | 18 | `providers`、`appearance`、`storage`、`commands` → `catalog` → `models` → `dialog/{.,defaultmodels,memory,motion,personalization,plugins,reading,scripts,searchindex,streaming,usage,worktree}`（`usage` 与 `worktree` 为直连本体的原生内置模块，经 `actions.NativeBuiltinSpec` 接入「设置 › 插件 › 内置」统一启停开关） |
| `internal/app/desktop/` | L3 桌面宿主 | 11 | `annotate`、`bridge/{.,web/{.,chromesync}}`（`web.Service` 唯一掌管租约/`MountSeq`/晋升/预览与搜索权威，`chromesync` 为零反向依赖的 Chrome Profile 发现与 Cookie 同步叶子）、`media`、`onboarding`、`overlays/{.,environment}`、`stage`（内建双会话分屏舞台与顶行渲染）、`updater`、`windows`（独立会话副窗与纯身份化 `PanelPopoutWindow`，仅持 `WindowID`、`PanelTabRef` 与 OS 窗口句柄，经窄回调与 `frame.Controller` 协同 `Detach`/`Dock`/`MountSeq` 跨窗移交） |
| `internal/app/sidebar/` | L3 侧栏与市场 | 6 | `sessions` → `projects`（含直连 `*worktree.Coordinator` 的原生工作树胶囊与菜单） → `rail/{.,meters}` + `extensions/{.,market}` |
| `internal/app/chat/` | L3 对话引擎 | 8 | 无环 DAG：`filelink`、`modelmenu` → `markdown` → `tools` → `running` → `composer` → `transcript/{.,cards}` |
| `internal/app/shell/` | L3 应用主壳 | 20 | 唯一全仓组合根与宿主分层：`shell` 根包保留 18 个生产文件（启动/退出、构造/分域装配、主窗组合、`wire_builtin_views.go` 唯一 **17** 项内置原生视图静态注册与全局 LIFO 生命周期）；`pluginops/` 容器目录（无 Go 文件）下设 4 个零互引、零互斥锁的插件宿主叶子包（`capabilities` 纯后端/桌面/Steward 与单次提交 `Bind`、`actions` 动作路由/原生内置模块目录投影 `NativeBuiltinSpec`/命令提及缓存/通用通知中心/生图卡片动作及 `HostActionOpenSession`/`DraftInSession`/`Send` 媒体附件投递、`collab` 动态清单策略/角色策略/父子协作/任务投影、`web` `deskweb.Service`/单顶栏浏览器控制器/预览/元素检视轮询）；`appearancehost`（外观与壁纸缓存）；`pluginui/{.,nativeslots,tsxhost/{.,basic,embedded,form,interaction,media}}`（静态 `(PluginID, Slot, SlotID)` 绑定与 `ValidateBuiltinViewBindings` 双向核验、统一 `MountSeq`/`InstanceGeneration` 挂载表、宿主单次手势登记表、不可变槽位快照、受管流式终端读泵、外置隔离 HTML WebView 宿主，以及按 `pluginapi.SupportsUISlotPresentation` 覆盖 10 槽位（含 `page_sidebar`）的受控 TSX 宿主与 `tsxhost/adapter_bridge.go` 媒体（含 `PlumeImageRef`/`PlumeImageFlight` `media://` CAS 缩略图与 `PlumeHost.annotateMedia` 受控批注）/交互/聊天窗格/流式终端/Diff 视图/抽屉与动作桥接，私有 `RWMutex` 锁外调 WebView/RPC）；`screenhost`（跨线程有状态原生采屏、热键与 `files.export/reveal` 定位服务）；`sessionctl`（会话导航/草稿/归档恢复/删除收尾/工作树异步）；`turnctl`（消息受理/队列/轮次/编辑器直调与 Diff 评论统一投递）；`turnhost/{.,marketops,sessionops}`（Agent 运行环境/工作目录准备与写库/媒体资产与血缘存储/只读面板快照） |
| `scripts/ci/`、`.github/workflows/` | 工程治理 | — | 并发静态红线（含 Darwin/Linux/Windows 三端并发采集与 Tier A/B 两级默认拒绝依赖门禁 `check-imports.sh`、内置原生视图清旧与直接导入隔离门禁 `check_builtin_views.py`、以及共用 `lib/run_ast_checker.sh` 构建的 `check-code-readability.sh` R1–R5、`check-ui-composition.sh` U1–U7 与 `check-backend-contracts.sh` B1–B7 零豁免 AST 门禁）、`shell` 多进程分片、`race-changed.sh` 定向竞态与仓库外 SDK 反例 |

## 严格单向无环依赖边界（由 `scripts/ci/check-imports.sh` 机械强制）

```text
L3 入口与主壳装配：
plume (main.go + automation_e2e.go)
  └──→ internal/app/shell (唯一组合根，18 生产文件，严禁直引 plugin/host 或 pkg/pluginsdk)
        ├──→ internal/app/shell/pluginops/{capabilities,actions,collab,web}
        │         (4 个零互引、零互斥锁宿主叶子，容器目录无 Go 文件；15 条同域 DAG 边单向指向 pluginui/sessionctl/turnctl/turnhost{,/sessionops}，严禁反向引用根包)
        ├──→ internal/app/shell/{appearancehost,pluginui/{.,nativeslots,tsxhost/{.,basic,embedded,form,interaction,media}},screenhost,sessionctl,turnctl,turnhost/{.,marketops,sessionops}}
        ├──→ internal/app/{panel,settings,desktop,sidebar,chat}/*
        │         (五大垂直业务域彼此零横向 import；跨域回调由 shell/wire*.go 装配到各域 Host)
        ├──→ internal/app/pluginviews/{collab/*,ops/*,web/*}
        │         (7 个内置原生视图叶子包，仅 shell 根、turnhost 与 pluginops/{actions,collab,web} 按精确边白名单引用；零互引、零互斥锁、仅直引 MyGo/ui/locales/P:pluginapi 与纯计算标准库，由 check_imports.py 与 check_builtin_views.py 双重强制隔离)
        ├──→ internal/app/state/{.,anim,diagnostics,environment,extensions/{.,browserdata,plugins},kit/*,prefs,workflow}
        ├──→ internal/plugin/{engine,runtime} ──→ internal/plugin/{host/*,launcher} ──→ P/{pluginapi,uischema}
        │         └──→ internal/ui/engines/pluginsurface ──→ L2 atoms/molecules/tokens, P/uischema
        ├──→ L2 UI 四级原子体系 (34 包，零 *app、零业务依赖，严格 tokens < atoms < molecules < engines)：
        │         tokens/{theme,motion,icons,codetheme,markdownstyle}
        │         atoms/{action,display,edgefade,feedback,layout/{.,viewport},mascot,primitive}
        │         molecules/{agentplan/{.,status},codeview,diffstream,docgrid,form,overlay/{.,lightbox},table}
        │         engines/{annotate,backdrop,thinking,pluginsurface,richinput/{.,composer},nativeui,markdown/{.,diagram,tail,syntax,spans}}
        ├──→ L1 核心领域与内置插件内核 (全部零 GUI 依赖)：
        │         core/{llm/*,providers,workspace/*,session,agent/*,commands/*,appearance/*}
        │         plugin/builtin/{collab/*,documents,ops/*,web/*}
        └──→ L0 基础设施与契约底座 (零业务、零 GUI)：
                  infra/{assets,doctext,locales,netguard,platform/*,redact,storage/{actor,applog,atomicfile,jsonstore,prefs,sqlitedb,vault}}
                  P (github.com/wJiaaa/plume/pkg: pluginapi, uischema, pluginsdk/*, internal/* — 6 包纯标准库零 cgo)
```

- **两级默认拒绝依赖门禁与三端校验**（`scripts/ci/check-imports.sh` 在 Darwin/Linux/Windows 三端并发采集根模块、`pkg/`、`internal/plugin/host/...` 与普通/`-tags=e2e` 桌面构建）：
  - **Tier A（精确白名单 + 双向紧致）**：覆盖 `pkg/**`、`plume`、`internal/plugin/{host,launcher}/**`、`internal/plugin/runtime/rules`（仅允许 Go 标准库与 `pkg/uischema`）、`internal/infra/**`、`internal/ui/**` 与 `internal/app/state` 根包，拦截未授权边、幽灵包与过期未用边。
  - **Tier B（默认拒绝显式规则 + 同域 DAG）**：未知包与已永久退役的 `internal/app/shell/builtin/...`、`internal/app/state/extensions/views/...` 直接拒绝；对 `core/**`、`plugin/{builtin,engine,harness,cli,runtime}/**`（除已归入 Tier A 的 `runtime/rules` 外）、`app/state/*`、`app/pluginviews/**`、`app/{chat,desktop,panel,settings,sidebar,shell}/**` 按显式允许目标域集合默认拒绝其余边（其中 `app/pluginviews` 仅放行 `ui`、`pkg:pluginapi` 与单包 `infra/locales` 且零同域互引；`app/shell`、`turnhost` 与 `pluginops/{actions,collab,web}` 仅按精确边白名单消费对应视图包，`pluginops/capabilities` 零视图访问；`desktop/bridge/web` 单向依赖 `chromesync`），保留 `settings`/`chat`/`sidebar`/`desktop`/`panel`/`shell` 与 `plugin/runtime` 同域无环 DAG，并对 `APPROVED_BUILTIN_CONTRACT_PLUGIN_PKGS`（10 个纯契约内置插件包）执行双向紧致集合校验。
- 任何包不得反向引用根 `plume`；除根 `main.go` 外，任何包不得反向引用 `internal/app/shell`；应用层严禁直引 `internal/plugin/host` 或 `pkg/pluginsdk`。
- **桌面端零 `esbuild`**：`DefaultDataDir` 与 `EnsureCLILink` 已下沉至 L0 `internal/infra/platform/cli_link.go`，三端普通与 `-tags=e2e` 桌面构建严禁直接或传递引入 `github.com/evanw/esbuild`。
- `internal/infra/**`、`internal/core/**`、`internal/plugin/builtin/**`、`internal/plugin/engine/**`、`internal/plugin/host/**`、`internal/plugin/launcher/**`、`internal/plugin/cli/**` 严禁依赖 `mygo/ui`、`mygo/markdown`、`mygo/shader`（仅白名单 SQLite 包允许 `mygo/plugins/sqlite`、`infra/locales` 允许 `mygo/i18n`）。
- `internal/ui/**` 严格单向递增（`tokens → atoms → molecules → engines`），与 `internal/plugin/host` 和 `pkg/pluginsdk` 编译期隔离。

### 跨域动作契约与主壳单点装配

- **主线程会话动作契约（`internal/app/state/workflow.SessionActions`）**：封装 5 项主线程会话动作（`OpenSession`、`ShowSession`、`SessionTitleByID`、`ReloadSessions`、`DiscardDraft`），由 `*sessionctl.Controller` 唯一生产实现，严禁新增生产 `Nop*` 空实现，并由并发 AST Rule 4 禁止在后台协程调用。仅同时消费 `≥ 2` 项会话动作的 **6 个**多动作 Host 持有 `SessionActions` 字段（`sidebar/projects.Host`、`desktop/windows.SessionPopoutHost`、`chat/composer.SessionSyncHost`、`desktop/stage.Host`、`panel/frame.Host`、`chat/tools.Host`）；单动作消费者继续保留最小显式回调，不做宽接口强塞。
- **主壳单点编排方法（`internal/app/shell/app_actions.go`）**：直接在私有 `*app` 上定义共享编排方法（`notifyPopoutWindows`、`hasModalBackdropOpen`、`openFilePreview`、`openFilePreviewAtLine`、`openChatFilePreviewAtLine`、`openPlanPanel`），以方法值取代 `wire*.go` 中的重复匿名闭包，不新增多余包装结构体与缓存字段；保持普通行号预览（`openFilePreviewAtLine`）与聊天来源跟随项目预览（`openChatFilePreviewAtLine`，先调 `followRailPanelToFile`）的显式行为分离；`panel/frame` 彻底移除 `OpenFilePreview` / `OpenPlanPanel` 双轨回退，统一走显式装配回调。
- **控制器四分边界与 `Deps` 单点静态装配（`sessionctl.Deps` / `turnctl.Deps`）**：`sessionctl.Controller` 与 `turnctl.Controller` 严格区分四类字段——① 构造期依赖保留在顶层（`App`、`Worktree`、`Sessions`、`ApprovalTimeout`），严禁纳入 `Deps` 防止误覆写；② 静态跨域回调与 Host 指针收敛到匿名嵌入的 `Deps` 结构体，在 `wireHosts()` 末尾等全部域 Host 与控制器就绪后单点一次性赋值（不重建 `Controller` 实例，不增空壳 `Bind` 包装）；③ 运行期内部状态保留原位；④ 动态生命周期钩子（`OnSessionLoaded`、`WakeCollabSession`、`EngineRunner`）保留在顶层并按生命周期对称挂卸。静态依赖装配完整性由 `internal/app/shell/wire_test.go` 的反射校验（`assertAllFuncFieldsWired` 与指针非空断言）守护。

## 新增功能快速入口（Add New Feature Quick Entry）

先按需求性质选唯一落点，默认优先纯契约插件，不绕过分层边界把功能塞进 `shell` 或无关业务域：

| 你要加什么 | 首选落点 | 接线方式与硬约束 |
| :--- | :--- | :--- |
| 独立工具、自动化工作流或外部服务集成 | **纯契约插件**（外部插件消费 `pkg/pluginsdk`，或经审批归口 `internal/plugin/builtin/*`） | 仅依赖标准库与 `pkg/`；零 `plume/internal/...` 依赖；默认先走外置插件轨道，不进本体核心 |
| 10 个内置插件的专属高密度原生界面 | `internal/app/pluginviews/<group>/<plugin>/` | 在 `internal/app/shell/wire_builtin_views.go` 单点静态登记 `(PluginID, Slot, SlotID)`；单插件专属宿主能力留在各视图 `Deps` 注入，不扩 `pluginsurface.NativeHost` |
| 外部插件自定义 UI（页面/面板/设置/卡片/微控件） | 第一层槽位选 `presentation: "tsx"` / `"html"`；高频微控件走第二层原生轻槽位 | `tsx` 按 `pkg/pluginapi.SupportsUISlotPresentation` 覆盖 10 个槽位（含 `modal` 与 `page_sidebar`，显式排除 `document_viewer`），`html` 覆盖 9 个可挂载视图槽位；微控件经精简版 `pkg/uischema`（16 轻槽位 / 13 轻量节点 / 64 KiB 预算）+ `pluginsurface` 零 WebView 渲染 |
| 跨 `≥ 2` 插件复用的公共宿主能力原语 | `pkg/pluginapi` + `internal/plugin/host/capgate` + `internal/plugin/runtime/{capimpl,capext/*}` | 新增公共能力或协议字段前须证明 `≥ 2` 插件复用价值；单插件私有交互统一走该插件自己的 `ui.rpc` |
| 核心对话 / 面板 / 设置 / 侧栏 / 桌面窗口能力 | `internal/app/{chat,panel,settings,sidebar,desktop}/` 对应垂直域 | 先确认缺少它无法完成核心主链路；五大域零横向互引，跨域回调由 `shell/wire*.go` 单点装配，文案统一走 `internal/infra/locales` |
| 跨页面复用的通用 UI 组件或排版/渲染引擎 | `internal/ui/{tokens,atoms,molecules,engines}/` | 严格单向递增 `tokens → atoms → molecules → engines`；零 `*app`、零业务、零 `internal/infra/locales` 直连，文案经参数或 `TextResolver` 注入 |
| 零 GUI 核心业务领域或通用基础设施底座 | `internal/core/*`（L1）或 `internal/infra/*`（L0） | 严禁导入 `mygo/ui`、`mygo/markdown`、`mygo/shader`；外部输入与持久化落盘经 `internal/infra/storage/*` 与 `netguard` 守卫 |

## 主窗口状态归属

| 状态 | 写入边界 | 约束 |
| :--- | :--- | :--- |
| 活跃会话 | 导航或分屏先绑定窗格，`App.CommitActiveSession` 再同步 `CurrentID` 和 `Runtime.CurrentSessionID()` | ID 变化才通知插件。点击、拖放、提交可切焦，后台定向写入不切焦。 |
| 输入草稿 | `sessionctl.ApplyComposerDraft` 将空 ID 解析为活跃会话；`App.UpdateSessionDraft` 统一提交快照、同步窗口并通知。切换前 `SavePaneDraft`，重新绑定后 `RestorePaneDraft` | `DraftTarget` 区分会话和项目空白页，异步附件沿用发起时的目标。读取与追加优先主窗可见窗格，其次独立窗、已保存快照。附件和引文不共享切片。`/clear` 只清理来源会话。 |
| 面板 | `panel/frame.Controller` 唯一掌管面板布局、生命周期（`ActivateScope`/`AdoptDraft`/`Open`/`Select`/`Close`/`Detach`/`Dock`/`DeleteSession`/`ReconcileCatalog`）与拖拽松手单点落盘；五大零互引原生标签叶子面板按 `TabRef.ID` 自治持有活资源并统一实现 `LeafPanel`；`desktop/windows` 的 `PanelPopoutWindow` 纯身份化，仅持 `WindowID`、`PanelTabRef` 与 OS 窗口句柄 | 运行期活句柄与持久化 `SavedPanelTab.RestoreBlob`/`ActiveKey` 彻底分离（`LoadPreferences` 读取边界一次性归一化历史扁平字段与 `ActiveIdx`）；`state.App.Panels` 与 `state/panel_views.go` 已物理退场；切换会话或隐藏经 `SetVisible(false)` 暂停轮询与媒体而不销毁后台终端，弹出/回停靠保持同一 `TabRef{ID, Key}` 并对跨窗契约面板递增 `MountSeq`，`*frame.Controller` 纳入 AST 并发所有权守护。 |
| 删除 | 侧栏和设置页保留各自的写库时序，经 `shell/sessionctl` 统一清理 | 关闭独立窗和处理分屏事件后再释放草稿，归档不取消运行中的轮次。 |
| 插件宿主与资源 | 组合根 `shell` 在发布内置目录前校验整批清单与视图，通过 `wirePluginRuntimeV2` 单次接线。具体运行态与资源分别由 `pluginops/{capabilities,actions,collab,web}`、`appearancehost`、`pluginui`、`screenhost` 各自唯一持有 | 重复调用 `wirePluginRuntimeV2` 先幂等摘除旧接线再注册新接线；启动或绑定中途失败按 LIFO 逆序回滚（`rollbackPluginUIManager`、`capabilities.Bind` 清理栈）；由 `newApp` 绑定唯一关停入口，依次关闭插件运行时、解除接线、关闭 UI 挂载管理器和设备宿主，重复关闭幂等。 |
| 设置 | `App.OpenSettings` / `CloseSettings` 管理浮层互斥和信号，`settings/dialog` 管理分组生命周期 | 命令、插件详情和项目脚本入口仍由对应分组初始化。 |
| 窗口与窗格浮层 | `App` 经 `MainWindow` / `EnsureWindow` / `DisposeWindow` 对称管理三类窗口（主窗 `main`、独立面板副窗、独立会话副窗）的 `WindowScope`，窗格经 `EnsurePane` / `DisposePane` 绑定持久 `PaneScope`/`ChatPane` | 窗口级 `CmdK`/`Confirms`/`Lightbox`/`EnvCard` 与窗格级 `ModelMenu`/补全/思考/权限/上下文弹层零重叠、各持独立细粒度信号；`*WindowScope`/`*PaneScope` 纳入 AST 并发所有权守护。 |

## 核心能力全景

- **多窗格与多窗口工作台**：侧栏导航与合体圆角卡片（侧栏、对话主区、双会话分屏、右侧多标签面板、双层插件 UI 槽位），窄窗口自动切换侧栏抽屉与上下堆叠面板；按 `App` → `WindowScope` → 持久 `PaneScope`/`ChatPane` 三级非重叠生命周期隔离主窗、独立会话副窗与独立面板副窗的浮层与响应式信号，独立会话窗复用主窗 `BuildChatPaneFor` / `BuildComposerFor` 与独立 `TranscriptViewport`，双分屏隔离焦点、模型菜单、补全与思考/权限/上下文弹层。
- **Agent 主循环与内置插件生态**：支持 200 步自愈、S0–S3 确定性分层编译与 Persona 首句冻结（双断点缓存保护）、步骤边界 Steer 插话、分档 90% 自动/手动上下文压缩、轨迹与请求体去重落库、7 类 `scheme://` 统一只读资源路由、Git/Worktree 全套防 RCE 隔离、文档预览远程图抗 SSRF、内建双会话分屏舞台与原生界面指令底座（`desktop/stage` + `core/agent`），以及 10 个纯契约内置插件（协作 `subagents`/`side-chat`/`spawn-session`/`sessions`/`bots` + 运维浏览与体验 `browser`/`preview`/`session-status-cards`/`festival`/`image`——其中 `image` 为 `onDemand` 对话内简约生图与 `image-card`）和直连本体的可热启停原生内置模块（`usage` 归口 `settings/dialog/usage`，`worktree` 归口 `settings/dialog/worktree` 与 `sidebar/projects`，均通过 `actions.NativeBuiltinSpec` 接入统一内置插件列表与开关，移除专用 `usage.scan`、`workspace.worktree` 协议能力与单消费者 `delete_note` 轻槽位）；官方插件市场 `plume-plugins` 现已承接并完成 `mygo-tsx` 化演进的代表性外置插件包括 `daily-quote`（每日一句）、`skin-studio`（换肤工坊）、`trace`（观测追踪）、`scheduled`（定时任务）、`ssh`（SSH 运维台）、`code-index`（代码符号索引与本机 LSP）、`hooks`（9 类生命周期事件脚本钩子与待审指纹审批）、`review`（多路 `/review` 代码审阅与审阅简报卡片）、`pull-requests`（四平台拉取请求审查工作台）、`gallery`（`com.plumeai.gallery`，`onDemand` 通用全站媒体画廊与衍生血缘工作台）及 `screenshot`（全局截屏），由宿主通用 `alarms.manage` / `ui.notifications` / `terminal.stream` / `media.rw` 资产与血缘原语 / `files.export` / TSX 与声明式 UI 原语支撑。
- **扩展生态与发布更新**：插件市场、Skills、MCP（含 OAuth 取消与世代防竞态、`.mcp.json` 变量槽）与长期记忆自动整理；目录热重载、v2 协议、Go 原生单轨、单轨受控启动器、Ed25519 验签与 Steward 代管及 `plume-plugin` CLI；独立更新弹窗支持断点暂停/继续、多语更新日志与签名发布。
- **数据目录**：`~/.plume-mygo`（可用 `PLUME_MYGO_HOME` 覆盖），不读写旧 Electron 版的 `~/.plume`。

## 验证体系

- **日常默认档（2–8s）**：`make check-fast`（全部 9 项静态/AST 规范门禁 + 全仓 `mygo vet .` 与 `i18n` + 冒烟 + 改动子包增量单测）；改动并发、插件或共享状态时补 `make race-changed`（改 `pkg/` 或 `internal/plugin/` 时补 `make check-sdk`）。
- **推送 / 合并主干前全量档（25–50s，集中执行 1 次）**：`make check`（阶段 1 全静态门禁并发 + 阶段 2 双模块全量单测、`shell` 多进程分片并发与 Windows 一次性交叉编译）+ `make merge-parity`；大重构按需补全仓 `make race`、`make snapshots` 与 `GOFLAGS="" make build`（细则见 [spec/tech/verification-e2e.md](spec/tech/verification-e2e.md)）。
