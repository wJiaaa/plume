# Plume 架构（MyGo 原生原子化架构）

Plume 现已全面切换为基于 Go 与 [MyGo](https://github.com/egoist/mygo) `v1.0.0-beta.20` 的原生 GPU 渲染桌面架构并成为 `main` 默认基线：整个应用是单进程原生 Go 程序，无 Electron 或内嵌浏览器（原 Electron 实现保留在历史提交 `1f220b04`，如需追溯可执行 `git show 1f220b04:ARCHITECTURE.md`）。

全仓原子化分层架构与硬红线决策见 [docs/adr/0005-atomic-modular-architecture.md](docs/adr/0005-atomic-modular-architecture.md)，原生 UI/UX 五层原子封装与七大渲染子系统规范见 [docs/features/ui-ux-design-system.md](docs/features/ui-ux-design-system.md)，后端运行时内核、L0 统一持久化数据底座与纯血 MyGo 1.0 零双轨架构规范见 [docs/features/backend-data-and-pure-mygo10-architecture.md](docs/features/backend-data-and-pure-mygo10-architecture.md)，插件 v2 架构、Go 原生单轨、双层 UI 与纯标准库契约子模块边界见 [docs/adr/0002-native-plugin-boundary.md](docs/adr/0002-native-plugin-boundary.md)、[docs/adr/0006-plugin-v2-architecture.md](docs/adr/0006-plugin-v2-architecture.md)、[docs/plugins/v2.md](docs/plugins/v2.md) 与 [docs/features/plugins-and-market.md](docs/features/plugins-and-market.md)。

## 架构关键决策

| 维度 | 旧 Electron 实现 | 现行 MyGo 原生架构 |
| --- | --- | --- |
| 进程模型 | 渲染、Agent、主进程三进程经 `@plume/rpc` 通信 | 单进程主体：Agent 主循环、后台任务、协作调度与文件/网络 I/O 均在 goroutine 执行，结果与审批经 `Window.Update` 回到主线程；外部第三方插件以独立子进程经宿主不可变 staging 与受控启动器运行 |
| 插件体系 | JS 插件同时侵入 Agent 与 React 渲染进程 | 彻底外置纯契约双层分离（**0 内置契约插件 / 0 内置原生视图 / 零生产内存回环**）：① 原内置功能已全部收敛为两类清晰形态——核心主链路能力（`sidechat`/`spawnsession`/`subagents`/`sessions`、`web/{browser,preview}`、`ops/usage`、`vcs/worktree`、双会话分屏舞台与原生界面指令底座）直连本体核心或原生内置模块；独立扩展能力（`com.plumeai.image`、`com.plumeai.bots`、`com.plumeai.gallery`、`festival`、`scheduled`、`ssh`、`code-index`、`hooks`、`review`、`pull-requests` 等）全部移出主仓改由官方插件市场外置提供，原纯 Go 文档解析库已迁至 L0 `internal/infra/doctext/documents`，`internal/app/pluginviews/`、`internal/plugin/builtin/`（含 `ops/`）、`wire_builtin_views.go`、`builtin_contract.go`、`NativeView*`、`pluginsurface.NativeHost`、`registerRailPageHeader`、`BotsHomeRoot` 与内置动物头像均已物理退役；② `internal/plugin/runtime` 是全仓唯一的插件目录、热启停、设置 KV、实时运行态（`SessionLiveHub`）与单轨生命周期（`PublishLifecycle` / `PublishSessionDeleted`）事实源（零 IPC 工具行与回复改写规则独立归口 Tier A `internal/plugin/runtime/rules`；`test_inproc.go` 仅供 `*_test.go` 测试夹具使用并由 CI 静态门禁强制零生产调用），`internal/app/shell/pluginui` 维护统一 `MountSeq`/`InstanceGeneration` 挂载表、宿主单次手势登记表、外置 `mygo-tsx`（10 槽位，含通用 `UISlotToolCard` 实时 `host.tool_card.updated` / `host.session.deleted` 推送）与隔离 `html`（8 槽位）视图宿主及按版本与来源预编译的不可变槽位快照，与声明式轻槽位（15 类，走 `pkg/uischema` + `pluginsurface`）单槽单所有者排他协作，`internal/app/state/extensions/plugins` 收敛为纯值 DTO 包；③ 外部插件采用纯标准库契约子模块 `pkg/`（当前 **`v2.15`** `V2_15Range`，零兼容壳：已移除 `RelayNotice`、3 项旧 Feature 降级、`minEnginePluginAPIMinor` 与 `canMarketSupersedeBuiltin`，`OpUIUnmount` notify 保留 `mountSeq >= 1` 校验，向 `v2.15` 外部插件透传 `ApprovalScope`；含四轨正交 `hook.intercept`/`host.callback`/`hook.event`/`session.live` 契约、声明式 `roles`、最小读/命名空间隔离 `model.context`、通用 `session://` 独立会话深链 `handlesOwnedSessionLinks`、宿主隔离插件数据目录 `<DataDir>/plugin-data/<pluginID>`、只读上下文脱敏查询 `projects.list`/`models.list`（含独立 `imageModels`/`defaultImageModel`/`imageOutput` 图像模型目录）/`permissions.read` 与 `SubsessionStartRequest.DisplayText`）+ `internal/plugin/host/` + `internal/plugin/launcher/`（不可变 staging 校验、注入类环境变量净化、单 PGID / Job Object 进程树回收）+ 零 GUI 外部执行引擎编排层 `internal/plugin/engine/` |
| 数据目录 | `~/.plume` | 独立 `~/.plume-mygo`（支持 `PLUME_MYGO_HOME` 覆盖），隔离 SQLite 会话库、0600 偏好队列、加密 Vault 密钥库、插件目录与 5MiB 轮转日志 |
| 模型配置 | 单独表单或 Magpie 插件 | 统一多服务商管理（Anthropic / OpenAI / Gemini / ChatGPT OAuth / 自定义端点）+ Magpie 双向网关编辑 + 共享 `modelpicker` 选择器 |
| 动效与滚动 | `motion.css` 与浏览器滚动 | 主题/动效统一经 `internal/ui/tokens/motion` 与 `internal/ui/tokens/theme` 门面封装（CI 强制防裸调）；全站滚动统一走 `internal/ui/atoms/layout.NativeScroll` 与 `AttachNativeListPhysics`（原生滚动物理 + 独立统一 Overlay 滚动块） |

## 目录全景（双模块共 263 个生产包：根 `plume` + 256 个 `internal/` 原子包 + 6 个 `pkg/` 契约包；`check_package_layout.py` 统计 262 个 `internal/` + `pkg/` 原子包）

> 硬性工程红线：根目录仅 2 个 `.go` 文件；`internal/` 仅 5 个顶层大域，`internal/app/` 精确受控于 **7** 个已登记应用域白名单 `ALLOWED_APP_DOMAINS`（`chat`/`desktop`/`panel`/`settings`/`shell`/`sidebar`/`state`，不纳入 `EXACT_RELAXED_FANOUT_DIRS`）；代码目录默认直接子目录扇出 **≤ 7**（仅精确非递归集合 `EXACT_RELAXED_FANOUT_DIRS` 放宽 **3** 个容器目录：`internal/app/desktop`、`internal/app/panel`、`internal/app/settings/dialog`）；历史 `internal/app/shell/builtin`、`internal/app/state/extensions/views`、`internal/app/state/diagnostics`、`internal/app/state/{common,shared,misc}`、`internal/app/pluginviews` 与 `internal/plugin/builtin`（含 `ops/`、`wire_builtin_views.go`、`builtin_contract.go`、`native_views*.go`）均由 CI 永久拦截出现或回潮；全仓任意 Go 包手写生产 `.go` 文件数严格统一 **≤ 20**（零单包文件数特批），且 `internal/app/state` 根包受 `ALLOWED_STATE_ROOT_FILES`（18 文件）封闭清单与 `state.App` 顶层字段封闭守卫双重约束、`internal/app/state/interaction` 为 0 平铺 `.go` 纯容器目录；所有手写生产 `.go` 文件 **≤ 650 行**（零压行 AST 违规）。

| 位置 | 层级 | 包数 | 职责与核心子包 |
| :--- | :---: | :---: | :--- |
| `main.go`、`automation_e2e.go` | L3 入口 | 1 | 极薄根目录入口（≤ 30 行，仅调 `shell.Run()`）与唯一 `-tags=e2e` 自动化构建桩；`resources/icon.png` 仅留安装包图标源 |
| `pkg/{pluginapi,uischema,pluginsdk,internal/*}` | L0 契约 | 6 | 独立纯标准库 Go 契约子模块（`module github.com/wJiaaa/plume/pkg`，`go 1.22.0`，协议 **`v2.15`** `V2_15Range`，含 `pluginapi`、`uischema`、`pluginsdk/{.,plugintest}`、`internal/{manifestcheck,strictjson}`，零第三方依赖与 cgo；收敛四轨正交契约、14 项遥测源、声明式 `roles`、最小读/命名空间隔离 `model.context`、通用独立会话深链 `HandlesOwnedSessionLinks`、宿主隔离插件数据目录 `PluginDataDir`/`Host.DataDir()`、只读上下文脱敏查询 `projects.list`/`models.list`/`permissions.read` 与 `SubsessionStartRequest.DisplayText`；物理清零 `parent.enqueue`、`ChildSession*` 视图 DTO、Offer 私有动作、中立化 `CollabTaskOrigin`（`local`/`provider_native`/`plugin`）、移除 `SpawnSubsession` 与 `ModelCompleteRequest.Temperature`、清零 `general_settings`/`queue_action`/`agent_delivery` 3 退役槽位；`pluginapi` 冻结 ≤ 17 个生产文件；`uischema` 收敛至 15 个原生轻槽位、13 种轻量节点与 64 KiB 单一预算） |
| `internal/infra/` | L0 底座 | 22 | 零业务、零 GUI 基础设施原子层：`assets/`、`doctext/{.,documents}`（纯 Go 办公文档与 SQLite 只读预览解析内核，零 `pkg/pluginsdk`，公式解析单源复用 `ooxml.ReadMathText`）、`locales/`、`netguard/`（封禁 Teredo `2001::/32` 并提供单源 `IsLoopbackHost`）、`platform/{.,ota/{.,otagen},screencap}`（含下沉的 `cli_link.go` 使桌面主程序零 `esbuild`；`ota` 解压基于 `os.OpenRoot` 防软链逃逸，`screencap` 为无状态 L0 原生抓屏与窗口枚举原语）、`redact/`、`storage/{actor,applog,atomicfile,jsonstore,prefs,sqlitedb,vault}` |
| `internal/core/` | L1 领域 | 46 | 零 GUI 核心业务领域层：`llm/*`、`providers/`、`workspace/{.,approval,filechanges,gitutil/{.,worktree},project/{.,scripts},resources,sandbox,scratch}`（含工作区脏路径追踪器 `WorkspaceDirtyTracker` 及覆盖工作区/ScratchDirs/插件数据目录的全路径 `.plume/config.json` 与 `.plume/skills/` 硬审批围栏）、`session/`（Schema **v10** 关系投影，含 `media_assets`、`media_lineage`、`trace_events` 与 `records_fts` 全文检索虚表 + RO 无锁并发读）、`agent/*`（内聚原生界面 `ui_help`、`NativeUIDiagnostics`、受保护目录守卫、审批钩子错误保守降级 `ToolApproveAsk` 与每步 `allowTools` 前置硬拦）、`commands/*`（用户记忆单轨 `user_entries.json`）、`appearance/*` |
| `internal/plugin/` | L1/L3 插件 | 24 | 外部原生插件微内核（`internal/plugin/builtin/` 已整体物理退役，0 内置契约插件）：`engine/`（零 GUI 无头外部执行引擎编排）、`host/*`（纯标准库 + 契约包，含握手隔离 `<DataDir>/plugin-data/<pluginID>` 下发与 `v2.15` 外部插件 `ApprovalScope` 透传）、`launcher/`（不可变 staging 启动、环境净化与进程树回收）、`runtime/*`（全仓唯一插件目录/启停/设置 KV/通用闹钟与通知中心/类型化生命周期事实源，含 `serviceLifecycleWG` 确定性关停排空（纳管 `WatchPluginDirs`）、`AlarmManager` 锁内 `wg.Add`、仅测试夹具可用的 `test_inproc.go`（CI 强制零生产调用）、Tier A 零 GUI 规则包 `rules`、`capimpl` 公共能力底座、`capext/{.,appearancehost,media,subsessions,webhost}` 无环能力叶子——补齐 `projects.list`/`models.list`（含独立脱敏图像模型目录 `imageModels`/`defaultImageModel`）/`permissions.read` 与瘦身 `web.browser`(5)/`web.preview`(8)）、`harness/`、`cli/{.,plume-plugin}` |
| `internal/ui/` | L2 UI | 43 | 四级原子设计原生 UI 体系（零 `*app`、零业务依赖）：`tokens/*` → `atoms/*` → `molecules/*` → `engines/*`（含 `nativeui/{.,figure,followup,quiz}`、`markdown`（`Options.LoadImage(ctx, url)` 取消贯通）与 `pluginsurface`，聚焦 15 类声明式原生轻槽位、13 种轻量节点与 `<PlumeListRow>` 纯值类型 `ListRow*`，零 `pluginapi` 依赖、零 `NativeHost`、零 `View`/`ViewCache` 与零硬编码语种；零 IPC 规则独立归口 `internal/plugin/runtime/rules`） |
| `internal/app/state/` | L3 状态内核 | 19 | 应用状态与跨生命周期协调内核：根包 `state` 收敛为 **18 个封闭核心文件**（`ALLOWED_STATE_ROOT_FILES`，主线程 `App` 零锁 + `Runtime` 并发隔离，`App` → `WindowScope` → 持久 `PaneScope`/`ChatPane` 三级非重叠生命周期与细粒度信号，零跨包转导出别名）；顶层精确 **7/7** 子目录：`anim`、`environment`、`extensions/{.,plugins}`（扩展中心交互态、插件域信号与纯值 DTO）、`interaction/{diagnostics,navigation,overlay,transcript,update,welcome}`（0 平铺 `.go` 纯容器，承接 6 类跨业务域交互状态模型）、`kit/{.,browserdata,modelpicker,pane,webpage}`、`prefs`（已移除 `ChatSplitRatio` 与 `(*Store).IsSpawnOffersEnabled`）、`workflow/{.,collabdata}`（含 `PanelTabKind`、面板域信号、单轨 `Action` 的 `PlanReply` 与协作纯值投影）；单域私有 UI 状态归属各垂直业务域 `Host` |
| `internal/app/panel/` | L3 右侧面板 | 12 | `frame.Controller`（主线程零锁，纳入并发 AST 守护）唯一掌管面板布局、页签生命周期、拖拽松手单点落盘与契约面板 `MountSeq` 重挂；零互引原生标签叶子面板包按 `TabRef.ID` 自治持有活资源并统一实现 `LeafPanel`（`Restore`/`Snapshot`/`SetVisible`/`Dispose`），由 `frame/{.,diagnostics,startpane}` 单向组合；`panel/browser` 单轨使用 `BuildViewportStack`（`panel/webpreview` 保留 `BuildViewport`） |
| `internal/app/settings/` | L3 设置中心 | 21 | `providers`、`appearance`、`storage`、`commands` → `catalog` → `models` → `dialog/*`（`collab` 合并原 `sessioncards`/`sessions`/`spawnsession`/`sidechat`，`usage` 与 `worktree` 等原生内置模块直连本体，经 `actions.NativeBuiltinSpec` 接入「设置 › 插件 › 内置」统一开关；保留「设置 › 默认模型 › 图像模型」配置底座供外置生图插件消费） |
| `internal/app/desktop/` | L3 桌面宿主 | 20 | `annotate`、`bridge/{.,web/{.,chromesync,page,panelctrl,preview/{.,pagekit},search,storage,tools}}`（`web` 根包维持 ≤ 20 文件与 7/7 扇出，`web.Service` 唯一掌管租约/`MountSeq`/晋升、预览与后台搜索权威；`page` 承接纯 URL/Origin/导航策略，`preview/pagekit` 承接网页预览展平/测量/主题辅助，`storage` 承接 `browser.json`/`tabs.json` 持久化，`search` 承接 2 槽后台搜索与动态页渲染池，`chromesync`/`page`/`preview`/`preview/pagekit`/`search`/`storage` 均零反向依赖）、`media`、`onboarding/{.,foxintro}`、`overlays/{.,environment}`、`stage`（内建双会话分屏舞台）、`updater`（已移除 `MygoUpdaterAdapter`，单轨直连 `ota.Engine`）、`windows`（独立会话副窗与纯身份化 `PanelPopoutWindow`） |
| `internal/app/sidebar/` | L3 侧栏与市场 | 7 | `sessions` → `projects`（含直连 `*worktree.Coordinator` 的原生工作树胶囊与菜单） → `rail/{.,meters,sessioncards}` + `extensions/{.,market}` |
| `internal/app/chat/` | L3 对话引擎 | 15 | 无环 DAG：`filelink`、`modelmenu` → `markdown`（通用 `session://` 独立会话深链按目录 `HandlesOwnedSessionLinks` 路由，零 `plume.bots` 硬编码；`ConfigureDocumentMarkdownOptions` 已移除无用 `theme.Palette` 参数） → `tools` → `running` → `composer` → `transcript/{.,cards}`（业务数据源单轨读取传入的 `ChatPane`） |
| `internal/app/shell/` | L3 应用主壳 | 27 | 唯一全仓组合根与宿主分层：`shell` 根包当前 **17/20** 个生产文件（启动/退出、分域装配 `wire_domains`/`wire_desktop`/`wire_chat`、主窗组合、`rail_panel.go` 承接通用 `openHiddenStandaloneSession` 深链路由、全局 LIFO 生命周期，0 内置契约插件与 0 内置原生视图登记）；`hosts/` 容器目录（无 Go 文件）下设封闭白名单受控的 **3** 个零互引、零互斥锁运行期宿主包（`appearance`、`web`、`collab`，各自最小跨域权限；其中 `hosts/collab` 直接持有 `*turncollab.Service` 与原生协作面板编排，零 `pluginops/collab` 依赖）；`pluginops/` 容器目录（无 Go 文件）下设 **3** 个零互引、零互斥锁的插件宿主叶子包（`capabilities`、`actions`、`collab`，9 条精确同域 DAG 边；其中 `pluginops/collab` 收敛为零 GUI 纯外部插件 `capext` 适配，仅直连 `turnctl/collab`）；`pluginui/{.,nativeslots,tsxhost/*}`（统一 `MountSeq`/`InstanceGeneration` 挂载表、宿主单次手势登记表、不可变槽位快照与 `HandlesOwnedSessionLinks`/`FocusRailPageSession` 通用聚焦路由、外置隔离 HTML WebView 宿主覆盖 8 槽位、受控 TSX 宿主覆盖 10 槽位含 `page_header` 与通用 `UISlotToolCard` 实时推送 `host.tool_card.updated` / `host.session.deleted`）；`screenhost`；`sessionctl`；`turnctl/{.,collab/*}`（仅通过通用 `pluginapi.PluginWorkDir` 向归属会话放行所属插件数据工作子目录，严禁特判 `plume.bots` 或全局注入）；`turnhost/{.,marketops,sessionops}` |
| `scripts/ci/`、`.github/workflows/` | 工程治理 | — | 并发静态红线（含 Darwin/Linux/Windows 三端并发采集与 Tier A/B 两级默认拒绝依赖门禁 `check-imports.sh`、零内置契约插件与零内置原生视图防回流及进程内测试夹具零生产调用守卫 `check_builtin_views.py`、以及共用 `lib/run_ast_checker.sh` 构建的 `check-code-readability.sh` R1–R7、`check-ui-composition.sh` U1–U7 与 `check-backend-contracts.sh` B1–B8 零豁免 AST 门禁）、`shell` 多进程分片、`race-changed.sh` 定向竞态与仓库外 SDK 反例 |

## 严格单向无环依赖边界（由 `scripts/ci/check-imports.sh` 机械强制）

```text
L3 入口与主壳装配：
plume (main.go + automation_e2e.go)
  └──→ internal/app/shell (唯一组合根，17 生产文件，严禁直引 plugin/host 或 pkg/pluginsdk)
        ├──→ internal/app/shell/hosts/{appearance,web,collab}
        │         (封闭 3 叶子零互引、零互斥锁运行期宿主包，容器目录无 Go 文件；各自最小跨域白名单，严禁回引根包或 pluginops/collab)
        ├──→ internal/app/shell/pluginops/{capabilities,actions,collab}
        │         (封闭 3 叶子零互引、零互斥锁宿主叶子，容器目录无 Go 文件；9 条同域 DAG 边单向指向 pluginui/turnctl/collab/turnhost{,/sessionops}，pluginops/collab 零 GUI 仅直连 turnctl/collab，严禁反向引用根包或 hosts/*)
        ├──→ internal/app/shell/{pluginui/{.,nativeslots,tsxhost/{.,basic,embedded,form,interaction,media}},screenhost,sessionctl,turnctl/{.,collab/*},turnhost/{.,marketops,sessionops}}
        ├──→ internal/app/{panel,settings,desktop,sidebar,chat}/*
        │         (五大垂直业务域彼此零横向 import；跨域协作经 shell/wire*.go 装配的显式 Host / 窄动作接口与共享 *state.App 窗口宿主原语；internal/app 共精确 7 应用域，0 内置原生视图域)
        ├──→ internal/app/state/{.,anim,environment,extensions/{.,plugins},interaction/{diagnostics,navigation,overlay,transcript,update,welcome},kit/{.,browserdata,modelpicker,pane,webpage},prefs,workflow/{.,collabdata}}
        ├──→ internal/plugin/{engine,runtime} ──→ internal/plugin/{host/*,launcher} ──→ P/{pluginapi,uischema}
        │         └──→ internal/ui/engines/pluginsurface ──→ L2 atoms/molecules/tokens, P/uischema
        ├──→ L2 UI 四级原子体系 (43 包，零 *app、零业务依赖，严格 tokens < atoms < molecules < engines)：
        │         tokens/{theme,motion,icons,codetheme,markdownstyle}
        │         atoms/{action,display,edgefade,feedback,layout/{.,viewport,graph},mascot,primitive}
        │         molecules/{agentplan/{.,status},codeview,diffstream,docgrid,form,overlay/{.,lightbox},table}
        │         engines/{annotate,backdrop,thinking,pluginsurface,richinput/{.,composer},nativeui/{.,figure,followup,quiz},markdown/{.,diagram,tail,syntax,spans}}
        ├──→ L1 核心领域 (全部零 GUI 依赖)：
        │         core/{llm/*,providers,workspace/*,session,agent/*,commands/*,appearance/*}
        └──→ L0 基础设施与契约底座 (零业务、零 GUI)：
                  infra/{assets,doctext/{.,documents},locales,netguard,platform/*,redact,storage/{actor,applog,atomicfile,jsonstore,prefs,sqlitedb,vault}}
                  P (github.com/wJiaaa/plume/pkg: pluginapi, uischema, pluginsdk/*, internal/* — 6 包纯标准库零 cgo)
```

- **两级默认拒绝依赖门禁与三端校验**（`scripts/ci/check-imports.sh` 在 Darwin/Linux/Windows 三端并发采集根模块、`pkg/`、`internal/plugin/host/...` 与普通/`-tags=e2e` 桌面构建）：
  - **Tier A（精确白名单 + 双向紧致）**：覆盖 `pkg/**`、`plume`、`internal/plugin/{host,launcher}/**`、`internal/plugin/runtime/rules`（仅允许 Go 标准库与 `pkg/uischema`）、`internal/infra/**`、`internal/ui/**` 与 `internal/app/state` 根包，拦截未授权边、幽灵包与过期未用边。
  - **Tier B（默认拒绝显式规则 + 同域 DAG）**：未知包与已永久退役的 `internal/app/shell/builtin/...`、`internal/app/state/extensions/views/...`、`internal/app/pluginviews/...`、`internal/plugin/builtin/ops/...` 直接拒绝；对 `core/**`、`plugin/{engine,harness,cli,runtime}/**`（除已归入 Tier A 的 `runtime/rules` 外；纯文档解析库已归入 Tier A `internal/infra/doctext/documents`）、`app/state/*`（全部子包严禁反向导入 `state` 根包，受显式单向无环同域 DAG 约束）、`app/{chat,desktop,panel,settings,sidebar,shell}/**` 按显式允许目标域集合默认拒绝其余边（`desktop/bridge/web` 分层单向依赖 `chromesync`/`page`/`preview`/`search`/`storage`），保留 `app/state/*`、`settings`/`chat`/`sidebar`/`desktop`/`panel`/`shell`（含封闭 3 叶子 `hosts/*` 与 `pluginops/*` 容器）与 `plugin/runtime` 同域无环 DAG，并对 `APPROVED_BUILTIN_CONTRACT_PLUGIN_PKGS`（终态精确为空 `frozenset()`，全仓 0 内部生产包允许导入 `pkg/pluginsdk`，同时在桌面普通/E2E 传递依赖中拦截 `pkg/pluginsdk`）执行双向紧致集合校验。
- 任何包不得反向引用根 `plume`；除根 `main.go` 外，任何包不得反向引用 `internal/app/shell`；应用层严禁直引 `internal/plugin/host` 或 `pkg/pluginsdk`。
- **桌面端零 `esbuild`**：`DefaultDataDir` 与 `EnsureCLILink` 已下沉至 L0 `internal/infra/platform/cli_link.go`，三端普通与 `-tags=e2e` 桌面构建严禁直接或传递引入 `github.com/evanw/esbuild`。
- `internal/infra/**`、`internal/core/**`、`internal/plugin/builtin/**`、`internal/plugin/engine/**`、`internal/plugin/host/**`、`internal/plugin/launcher/**`、`internal/plugin/cli/**` 严禁依赖 `mygo/ui`、`mygo/markdown`、`mygo/shader`（仅白名单 SQLite 包允许 `mygo/plugins/sqlite`、`infra/locales` 允许 `mygo/i18n`）。
- `internal/ui/**` 严格单向递增（`tokens → atoms → molecules → engines`），与 `internal/plugin/host` 和 `pkg/pluginsdk` 编译期隔离。

### `internal/app/state` 模块结构与防再膨胀边界

`internal/app/state` 仅承载跨多生命周期核心协调与跨业务域共享状态，顶层严格维持 `7/7` 目录扇出，根包收敛为 **18 个封闭核心文件**，全部子包严禁反向导入 `state` 根包：

```text
internal/app/state/                  [18 封闭核心文件] App / Runtime / SessionView / WindowScope / PaneScope 与跨生命周期协调内核（ALLOWED_STATE_ROOT_FILES）
├── anim/                            共享 GPU 动效原语、文字交换与播尾节拍
├── environment/                     会话环境卡片投影与共享卡片/浮层组件
├── extensions/                      扩展中心交互态与插件域信号
│   └── plugins/                     插件目录与槽位纯值 DTO
├── interaction/                     [纯容器，0 平铺 .go] 跨 ≥2 业务域共享交互状态模型（零 *App/*WindowScope 依赖）
│   ├── diagnostics/                 多域任务面板、初始化等待条与上下文清单诊断投影
│   ├── navigation/                  纯标量舞台导航快照、侧栏共享菜单/信号与设置导航元数据
│   ├── overlay/                     跨窗确认请求（含代际）、CmdK 与灯箱状态模型
│   ├── transcript/                  ChatMessage、ToolCallEntry、流式缓冲/播尾门控、TranscriptItem、TranscriptViewport、划词引用
│   ├── update/                      跨桌面更新器与设置关于页共享的 OTA 更新状态与格式化
│   └── welcome/                     跨对话/侧栏/开场的欢迎页与 3D 狐狸开场交接状态
├── kit/                             无业务所有权的纯工具、修订号原语与独立微控件
│   ├── browserdata/                 内置浏览器共享数据、起始页与快照
│   ├── modelpicker/                 共享模型选择弹层组件
│   ├── pane/                        聊天窗格、输入框草稿/补全、媒体缓存与分屏状态机
│   └── webpage/                     对话内网页卡片与预览共用数据模型与交互原语
├── prefs/                           持久化偏好模型、历史归一化与响应式 prefs.Store
└── workflow/                        审批、计划、待办、交付与面板/会话动作契约（含 PanelTabKind 与面板域信号）
    └── collabdata/                  协作任务、子会话与面板纯值投影
```

- **唯一状态落位与防再膨胀门禁**：新增状态统一按 [spec/tech/app-concurrency.md](spec/tech/app-concurrency.md) 中的「唯一状态落位决策树」与「五条状态所有权铁律」归位（单域私有 UI 状态留在对应垂直业务域 `Host`/`Controller`，严禁塞回 `state`）；机械门禁由全仓统一 `MAX_PKG_PROD_FILES = 20`（零单包文件数特批）、`ALLOWED_STATE_ROOT_FILES`（18 文件封闭清单）、`interaction/` 纯容器禁平铺、`RETIRED_FORBIDDEN_DIRS`（永久拦截 `state/diagnostics` 与 `state/{common,shared,misc}`）、`state/**` 生产代码零跨包转导出别名、`state.App` 顶层字段封闭清单 `allowedStateAppFields` 以及 `Rule 4` 真实包路径可变 UI 状态并发追踪共同守卫（详规则见 [spec/tech/architecture-layout.md](spec/tech/architecture-layout.md) 与 [spec/tech/app-concurrency.md](spec/tech/app-concurrency.md)）。

### 跨域动作契约与主壳单点装配

五大垂直业务域在编译期零横向导入，跨域协作由两条显式通道承担：**① 各包显式 `Host` / 窄动作接口（由 `shell/wire*.go` 单点装配）；② 共享 `*state.App` 及 `HostBridgeState` OS/窗口宿主原语（含剪贴板、窗口焦点、主题源、面板菜单与 `NotifyPopoutWindows`）**。

- **主线程窄动作与浮层状态契约（`internal/app/state/workflow`）**：仅当单个 Host 实际消费 `≥ 2` 项动作时收敛为接口，单动作消费者继续保留最小显式回调，严禁新增生产 `Nop*` 空实现，三者均由并发 AST Rule 4（`kindUIActionIface`）禁止在后台协程调用：
  - `SessionActions`（`OpenSession`、`ShowSession`、`SessionTitleByID`、`ReloadSessions`、`DiscardDraft`）：由 `*sessionctl.Controller` 唯一生产实现，注入 **5 个**多动作 Host（`sidebar/projects.Host`、`desktop/windows.SessionPopoutHost`、`chat/composer.SessionSyncHost`、`desktop/stage.Host`、`chat/tools.Host`）。
  - `WorkspaceNavigator`（`OpenFilePreview`、`OpenPlanPanel`、`OpenURL`）：由 `shell/app_actions.go` 极薄实现，注入 **4 个**多动作 Host（`panel/frame.Host`、`chat/tools.Host`、`chat/transcript/cards.Host`、`desktop/overlays.OverlayCoreHost`）；存在语义分叉的 `OpenFilePreviewAtLine`（终端直开 vs 聊天切项目打开）显式排除在外。
  - `OverlayStateReader`（`HasModalBackdropOpen` 非追踪瞬时读、`WatchModalBackdropOpen` 响应式订阅、`WatchAnyOverlayOpen` 响应式订阅）：由 `shell/app_actions.go` 极薄实现，注入 **3 个**多动作 Host（`panel/preview.Host`、`chat/tools.Host`、`chat/transcript.Host`），并以方法前缀硬性区分响应性；单动作消费者按真实响应性命名（`sidebar/rail.Host.WatchModalBackdropOpen`、`sidebar/sessions.Host.WatchAnyOverlayOpen`、`panel/frame.Host.HasModalBackdropOpen`）。
- **主壳单点编排方法（`internal/app/shell/app_actions.go`）**：直接在私有 `*app` 上定义共享编排方法（`notifyPopoutWindows`、`hasModalBackdropOpen`、`watchModalBackdropOpen`、`openFilePreview`、`openFilePreviewAtLine`、`openChatFilePreviewAtLine`、`openPlanPanel`、`openSplitSession`、`onSessionPermissionApplied`、`isProtectedPendingRequest`、`setDefaultPermission`、`workspaceNav`、`overlayState`），以方法值取代 `wire*.go` 中的重复匿名闭包；保持普通行号预览（`openFilePreviewAtLine`）与聊天来源跟随项目预览（`openChatFilePreviewAtLine`，先调 `followRailPanelToFile`）的显式行为分离；`panel/frame` 彻底移除 `OpenFilePreview` / `OpenPlanPanel` 双轨回退，浏览器/网页预览面板由 `shell/hosts/web` 单一最终装配者构造。
- **有状态 `Host` 与控制器统一 `Deps` 单点装配（零 `PreserveRuntimeStateFrom`）**：全仓 **24** 个携带私有运行态的 `Host`（`settings/{appearance,providers,storage,dialog}`、`sidebar/{projects,sessions,rail}`、`desktop/{overlays,annotate,windows}`、`chat/{tools,markdown,transcript,filelink}`、`panel/{browser,files,git,plan,preview,sidechat,subagents,terminal,webpreview}`、`shell/hosts/appearance`）与 `sessionctl.Controller` / `turnctl.Controller` 统一采用「匿名嵌入导出 `Deps` + 顶层非导出私有运行态」形态——① 静态跨域回调与子宿主指针收敛进 `Deps`，由 `wire*.go`（及 `hosts/web/panels_wire.go`）只对 `.Deps` 单点赋值，彻底消除重装配冲零与 `PreserveRuntimeStateFrom` / `prev*` 拷贝补丁（并由 AST Rule 6 永久禁止回添）；② 无私有运行态的纯依赖 `Host` 保持扁平不套壳；③ `sessionctl`/`turnctl` 构造期依赖（`App`/`Worktree`/`Sessions`/`ApprovalTimeout`）、运行期内部状态与动态生命周期钩子（`OnSessionLoaded`/`WakeCollabSession`/`EngineRunner`）留在顶层不进 `Deps`。静态装配完整性与重复 `wireHosts()` 保留全部 24 个有状态 `Host` 私有运行态由 `internal/app/shell/wire_test.go`（`TestWiringCompleteOnNewApp`、`TestWireHostsPreservesAll24StatefulHostsRuntimeState`）反射校验守护。

## 新增功能快速入口（Add New Feature Quick Entry）

先按需求性质选唯一落点，默认优先纯契约插件，不绕过分层边界把功能塞进 `shell` 或无关业务域：

| 你要加什么 | 首选落点 | 接线方式与硬约束 |
| :--- | :--- | :--- |
| 独立工具、自动化工作流或外部服务集成 | **外置纯契约插件**（官方/第三方市场插件消费 `pkg/pluginsdk`） | 仅依赖标准库与 `pkg/`；零 `plume/internal/...` 依赖；主仓 0 内置契约插件与 0 内置原生视图，严禁恢复 `internal/plugin/builtin/ops` 或 `internal/app/pluginviews` |
| 外部插件自定义 UI（页面/面板/设置/卡片/微控件） | 第一层槽位选 `presentation: "tsx"` / `"html"`；高频微控件走第二层原生轻槽位 | `tsx` 按 `pkg/pluginapi.SupportsUISlotPresentation` 覆盖 10 个槽位（含 `modal`、`page_sidebar`、`page_header` 与支持 `host.tool_card.updated`/`host.session.deleted` 实时推送的 `tool_card`，显式排除 `document_viewer`），`html` 覆盖 8 个可挂载视图槽位；微控件经精简版 `pkg/uischema`（15 轻槽位 / 13 轻量节点 / 64 KiB 预算）+ `pluginsurface` 零 WebView 渲染 |
| 跨 `≥ 2` 插件复用的公共宿主能力原语 | `pkg/pluginapi` + `internal/plugin/host/capgate` + `internal/plugin/runtime/{capimpl,capext/*}` | 新增公共能力或协议字段前须证明 `≥ 2` 插件复用价值；单插件私有交互统一走该插件自己的 `ui.rpc` |
| 核心对话 / 面板 / 设置 / 侧栏 / 桌面窗口能力 | `internal/app/{chat,panel,settings,sidebar,desktop}/` 对应垂直域 | 先确认缺少它无法完成核心主链路；五大域零横向互引，单域私有 UI 状态留在本域 `Host`，跨业务域共享状态按 [spec/tech/app-concurrency.md](spec/tech/app-concurrency.md) 决策树归位，跨域回调由 `shell/wire*.go` 单点装配，文案统一走 `internal/infra/locales` |
| 跨页面复用的通用 UI 组件或排版/渲染引擎 | `internal/ui/{tokens,atoms,molecules,engines}/` | 严格单向递增 `tokens → atoms → molecules → engines`；零 `*app`、零业务、零 `internal/infra/locales` 直连，文案经参数或 `TextResolver` 注入 |
| 零 GUI 核心业务领域或通用基础设施底座 | `internal/core/*`（L1）或 `internal/infra/*`（L0） | 严禁导入 `mygo/ui`、`mygo/markdown`、`mygo/shader`；外部输入与持久化落盘经 `internal/infra/storage/*` 与 `netguard` 守卫 |

## 主窗口状态归属

| 状态 | 写入边界 | 约束 |
| :--- | :--- | :--- |
| 活跃会话 | 导航或分屏先绑定窗格，`App.CommitActiveSession` 再同步 `CurrentID` 和 `Runtime.CurrentSessionID()` | ID 变化才通知插件。点击、拖放、提交可切焦，后台定向写入不切焦。 |
| 输入草稿 | `sessionctl.ApplyComposerDraft` 将空 ID 解析为活跃会话；`App.UpdateSessionDraft` 统一提交快照、同步窗口并通知。切换前 `SavePaneDraft`，重新绑定后 `RestorePaneDraft` | `DraftTarget` 区分会话和项目空白页，异步附件沿用发起时的目标。读取与追加优先主窗可见窗格，其次独立窗、已保存快照。附件和引文不共享切片。`/clear` 只清理来源会话。 |
| 面板 | `panel/frame.Controller` 唯一掌管面板布局、生命周期（`ActivateScope`/`AdoptDraft`/`Open`/`Select`/`Close`/`Detach`/`Dock`/`DeleteSession`/`ReconcileCatalog`）与拖拽松手单点落盘；五大零互引原生标签叶子面板按 `TabRef.ID` 自治持有活资源并统一实现 `LeafPanel`；`desktop/windows` 的 `PanelPopoutWindow` 纯身份化，仅持 `WindowID`、`PanelTabRef` 与 OS 窗口句柄 | 运行期活句柄与持久化 `SavedPanelTab.RestoreBlob`/`ActiveKey` 彻底分离（`LoadPreferences` 读取边界一次性归一化历史扁平字段与 `ActiveIdx`）；`state.App.Panels` 与 `state/panel_views.go` 已物理退场；切换会话或隐藏经 `SetVisible(false)` 暂停轮询与媒体而不销毁后台终端，弹出/回停靠保持同一 `TabRef{ID, Key}` 并对跨窗契约面板递增 `MountSeq`，`*frame.Controller` 纳入 AST 并发所有权守护。 |
| 删除 | 侧栏和设置页保留各自的写库时序，经 `shell/sessionctl` 统一清理 | 关闭独立窗和处理分屏事件后再释放草稿，归档不取消运行中的轮次。 |
| 插件宿主与资源 | 组合根 `shell` 在发布内置目录前校验整批清单与视图，通过 `wirePluginRuntimeV2` 单次接线。具体运行态与资源分别由 `pluginops/{capabilities,actions,collab}`、`hosts/{appearance,web,collab}`、`pluginui`、`screenhost` 各自唯一持有 | 重复调用 `wirePluginRuntimeV2` 先幂等摘除旧接线再注册新接线；启动或绑定中途失败按 LIFO 逆序回滚（`rollbackPluginUIManager`、`capabilities.Bind` 清理栈）；由 `newApp` 绑定唯一关停入口，依次关闭插件运行时、解除接线、关闭 UI 挂载管理器和设备宿主，重复关闭幂等。 |
| 设置与外观 | `App.OpenSettings` / `CloseSettings` 管理浮层互斥和信号，`SettingsUIState`（`open`/`section`/`openAtLogin`/`openAtLoginLoaded`）编译期私有封口；`settings/dialog.Host` 独占 `DialogUIState` 与各分组生命周期；`state.AppearanceState` 仅保留私有不可变 `view` + 3 个修订信号，底层 `Service` 与色板覆写缓存归属 `shell/hosts/appearance.Host` | `SetOpenAtLogin` 在信号未对齐时强制同步；命令、插件详情和项目脚本入口由对应分组初始化。 |
| 共享缓存、侧栏与审批热点 | `pane.SharedComposerCaches` 仅保留跨多域共享的 `MediaBitmaps` / `VideoThumbs` / `MarkdownImages`（Markdown 主题/表格缓存归 `chat/markdown.Host`，多槽文件签缓存归 `chat/filelink.Host`，扩展中心状态归 `shell/turnhost.Host`）；`App.{errorText,projects,models,modelIdx,lastChosenThinkingEffort}`、`SessionListState`（弹窗/拖拽）、`AgentRuntimeState.approvals`、`ChatSplitState.{stageW,stageH}` 与 `ComposerDraftState` ID 分配器全部编译期私有封口 | 写口内聚对应 `Bump*` 信号递增；`CancelAllDrags()` 保留 3 路 `DragY` 信号指针并同步清 `Groups.Drag`；所有迁回业务域 `Host` 的私有 UI 状态（含 `ui.Element`/`*ui.ScrollState`/`*markdown.Theme`/`WorkspaceFileRefCache`）均纳入 AST Rule 4 后台协程隔离追踪。 |
| 窗口与窗格浮层 | `App` 经 `MainWindow` / `EnsureWindow` / `DisposeWindow` 对称管理三类窗口（主窗 `main`、独立面板副窗、独立会话副窗）的 `WindowScope`，窗格经 `EnsurePane` / `DisposePane` 绑定持久 `PaneScope`/`ChatPane` | 窗口级 `CmdK`/`Confirms`/`Lightbox`/`EnvCard` 与窗格级 `ModelMenu`/补全/思考/权限/上下文弹层零重叠、各持独立细粒度信号；`*WindowScope`/`*PaneScope` 纳入 AST 并发所有权守护。 |

## 核心能力全景

- **多窗格与多窗口工作台**：侧栏导航与合体圆角卡片（侧栏、对话主区、双会话分屏、右侧多标签面板、双层插件 UI 槽位），窄窗口自动切换侧栏抽屉与上下堆叠面板；按 `App` → `WindowScope` → 持久 `PaneScope`/`ChatPane` 三级非重叠生命周期隔离主窗、独立会话副窗与独立面板副窗的浮层与响应式信号，独立会话窗复用主窗 `BuildChatPaneFor` / `BuildComposerFor` 与独立 `TranscriptViewport`，双分屏隔离焦点、模型菜单、补全与思考/权限/上下文弹层。
- **Agent 主循环与插件生态**：支持 200 步自愈、S0–S3 确定性分层编译与 Persona 首句冻结（双断点缓存保护）、步骤边界 Steer 插话、分档 90% 自动/手动上下文压缩、轨迹与请求体去重落库、7 类 `scheme://` 统一只读资源路由、Git/Worktree 全套防 RCE 隔离、文档预览远程图抗 SSRF、全路径 `.plume/config.json` 与 `.plume/skills/` 硬审批围栏、内建双会话分屏舞台/协作编排与原生界面指令底座（`desktop/stage` + `turnctl/collab/*` + `core/agent`），以及直连本体的可热启停原生内置模块（`usage`、`worktree`、`browser`、`preview` 等，均通过 `actions.NativeBuiltinSpec` 接入统一内置列表与开关；主仓 **0 内置契约插件 / 0 内置原生视图**，同时完整保留 `model.image`、`media.rw`、`models.list` 图像模型目录与「设置 › 默认模型 › 图像模型」通用生图/媒体底座）；官方插件市场 `plume-plugins` 现已承接并完成 `mygo-tsx` 化演进的代表性外置插件包括 `image`（`com.plumeai.image`，对话内 `image_generate` 生图/改图与实时 TSX `ImageCard`）、`bots`（`com.plumeai.bots`，拍档协作工作台）、`festival`（节日氛围首页背景）、`daily-quote`（每日一句）、`skin-studio`（换肤工坊）、`trace`（观测追踪）、`scheduled`（定时任务）、`ssh`（SSH 运维台）、`code-index`（代码符号索引与本机 LSP）、`hooks`（9 类生命周期事件脚本钩子与待审指纹审批）、`review`（多路 `/review` 代码审阅与审阅简报卡片）、`pull-requests`（四平台拉取请求审查工作台）、`gallery`（`com.plumeai.gallery`，`onDemand` 通用全站媒体画廊与衍生血缘工作台）及 `screenshot`（全局截屏），由宿主通用 `alarms.manage` / `ui.notifications` / `terminal.stream` / `model.image` / `media.rw` 资产与血缘原语 / `files.export` / `projects.list` / `models.list` / `permissions.read` / TSX（含 `host.tool_card.updated` 与 `host.session.deleted`）与声明式 UI 原语支撑。
- **扩展生态与发布更新**：插件市场、Skills、MCP（含 OAuth 取消与世代防竞态、`.mcp.json` 变量槽）与长期记忆自动整理；目录热重载、v2 协议、Go 原生单轨、单轨受控启动器、Ed25519 验签与按插件独立会话管理授权及 `plume-plugin` CLI；独立更新弹窗支持断点暂停/继续、多语更新日志与签名发布。
- **数据目录**：`~/.plume-mygo`（可用 `PLUME_MYGO_HOME` 覆盖），不读写旧 Electron 版的 `~/.plume`。

## 验证体系

- **日常默认档（2–8s）**：`make check-fast`（全部 9 项静态/AST 规范门禁 + 全仓 `mygo vet .` 与 `i18n` + 冒烟 + 改动子包增量单测）；改动并发、插件或共享状态时补 `make race-changed`（改 `pkg/` 或 `internal/plugin/` 时补 `make check-sdk`）。
- **推送 / 合并主干前全量档（25–50s，集中执行 1 次）**：`make check`（阶段 1 全静态门禁并发 + 阶段 2 双模块全量单测、`shell` 多进程分片并发与 Windows 一次性交叉编译）+ `make merge-parity`；大重构按需补全仓 `make race`、`make snapshots` 与 `GOFLAGS="" make build`（细则见 [spec/tech/verification-e2e.md](spec/tech/verification-e2e.md)）。
