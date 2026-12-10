# 需求 #014 全仓原子化、高聚合低耦合深度审计与长效维护收口方案

- **创建时间**：`2026-12-10 17:15`
- **优先级**：**P1**（架构洁净度与长期演进维护基线）
- **当前状态**：`[ ] 待实施（已完成全仓 223 包 / 1,719 生产文件 AST 深度审计建档）`
- **核验基线**：`HEAD=d3ef47fa` / `mygo@v1.0.0-beta.8`
- **关联前置**：[ADR-0005 原子分层](../../adr/0005-atomic-modular-architecture.md) · [#009 反恶意压行门禁](009-20261210-0030-anti-line-cramming-clean-abstraction-and-lint.md) · [#011 MyGo 1.0 收口](011-20261210-0942-mygo10-cleanup-zero-compat-plan.md) · [#012 重复实现封装与可维护性](012-20261210-0954-cohesive-abstractions-and-maintainability.md) · [#013 原子化组合式 UI 底座](013-20261210-1510-unified-ui-primitives-motion-and-ux-polish.md)

> **一句话目标**：基于 `HEAD=d3ef47fa` 全仓 **223 个生产 Go 包、1,719 个手写生产 `.go` 文件、1,003 个测试文件** 的逐包 AST 深度审计，固化已达标的硬红线基线，并分批收口目前残留的 **7 类细粒度耦合、未闭环原语复用、过期导入白名单边、容量满载预警与文档脱节问题**，确保后续功能迭代零阻力、易定位、好维护。

---

## 一、全仓现行硬红线遵守情况（基线 `d3ef47fa` 实测 PASS）

经静态门禁与全仓 AST 扫描核验，项目核心架构硬红线均保持 **100% 绿灯零豁免**：

| 审计维度 | 对照规范与 `docs` 依据 | 全仓实测数据与结论 |
|---|---|---|
| **薄根入口与目录扇出** | `ADR-0005`、`AGENTS.md §1.2` | 根目录仅 `main.go` 与 `automation_e2e.go`；`resources/` 仅 `icon.png`；`internal/` 仅 5 大顶层域；全部非叶子目录扇出 `≤ 7`（最大 `7/7`，**0 违规**） |
| **叶子包原子规模** | `ADR-0005`、`check-package-layout.sh` | 双模块共 **223 个生产包**（根 `plume` + 216 个 `internal/*` + 6 个 `pkg/*`），单包手写生产 `.go` 文件全部 `≤ 12`（最大 `12/12`，**0 违规**） |
| **单向分层与零环依赖** | `ADR-0002/0005/0006`、`check-imports.sh` | 全仓 **0 循环依赖**；L0/L1/`plugin/host` 零 GUI 依赖；L2 `tokens → atoms → molecules → engines` 零逆向/零 `*app`；L3 五大垂直业务域零横向互引 |
| **文件规模与反恶意压行** | `AGENTS.md §2`、`#009`、`#024` | 1,719 个手写生产文件全部 `≤ 650` 行（当前最大 `630` 行）；Go AST 5 条反压行规则（R1–R5）**0 违规、基线 0 豁免** |
| **并发隔离与主题/MyGo 契约** | `AGENTS.md §1.3 / §3`、`#005`、`#015` | `check-app-concurrency` 1,242 文件 8 规则全过；`check-theme-transitions` 982 UI 文件零裸 `Transition`/`Cache`/`p.Dark` 硬切；`check-mygo-pitfalls` 1,672 文件零高危陷阱；`audit_mygo10_leftovers` 4 项禁止反模式计数全 `0` |
| **跨六域公共逻辑单一事实源** | `需求 #012`（E1–E17） | `infra/storage/atomicfile`、`core/llm.CanonicalToolArguments`、`atoms/layout/viewport`、`netguard.SameOriginStrict`、`tokens/motion` 值读取器、`state.DraftQuotesEqual` 等 **16/17 组（94.1%）** 已收口 |
| **`docs/` 组织与零敏感信息** | `AGENTS.md §6` | `docs/` 根目录零平铺 `.md`；本机绝对路径、密钥凭据、私网 IP、原始录屏/截图缓存名正则扫描 **0 命中** |

---

## 二、深度审计发现的 7 类维护缺口与源码证据

### G1. L2 `atoms/primitive` 组合收口尚未全覆盖，多处分子仍手写交互态机（对照 `#013 §2.2 / §3.2`）

`#013` 建立了 `internal/ui/atoms/primitive`（`ClickableBox` / `Surface` / `BackdropBlur` / `Text` / `FocusRing`），但全仓目前**仅有 13 个生产文件**导入了 `atoms/primitive`，L2 `internal/ui/` 内部仍有 **32 个生产文件**直接调用 `ui.ButtonBase(...)` 自行拼装悬停/按下/禁用样式：

1. **半收口的通用菜单项 `internal/ui/molecules/overlay/menu.go:105-352`**：
   - `MenuItem` 单函数长达 **248 行**，仅调用了 `primitive.ResolveBoxColors` 与 `primitive.ApplyFocusRing`，底层仍手写 `ui.ButtonBase()` + 自定义 `s.Hover`/`s.Pressed` + 图标/文字变色分支，未直接组合 `primitive.ClickableBox` + `primitive.Text`。
2. **`#013` 规格点名但未实际迁入 `ClickableBox` 的分子**：
   - `internal/ui/molecules/overlay/command_menu.go:292-360`（`renderCommandMenuRow` 仍手写 `ui.ButtonBase` 与按压/激活背景逻辑）；
   - `internal/ui/molecules/agentplan/plan_step_row.go:219-280`（`buildPlanStepRowInner` 仍用 `headerWrap := ui.Box()` + `hoveredSig` + `buildRowSelectBackdrop` 双层叠放维护悬停/选中底色）；
   - `internal/ui/molecules/form/{color_field,number_field,date_range,date_range_calendar,search}.go`、`internal/ui/atoms/action/copy_button.go`、`internal/ui/molecules/table/{env_row,env_split_row,table}.go` 仍各自直接拼装 `ui.ButtonBase`。

### G2. L2 双轨控件已清零，但 L3 应用层 `Host` / `Spec` 仍残留 **52 对**双轨字段（对照 `#011 T3`）

`#011 T3` 已将 43 个通用控件结构体的 `Foo / FooFunc` 双轨清零（`43 → 0`），但 AST 扫描发现 `internal/app/` 层的业务 `Host` 与市场组件 `Spec` 仍残留 **52 对**静态值与函数并存字段，增加了 `shell/wire*.go` 接线歧义：

| 所在包与文件 | 结构体 | 残留双轨字段对数与代表项 |
|---|---|---|
| `internal/app/sidebar/extensions/ext_hub_host.go:30-35, 139-168` | `RailNavHost`、`HubHost` | **10 对**：`SettingsOpen/SettingsOpenFunc`、`ExtensionsBadge/ExtensionsBadgeFunc`、`Projects/ProjectsFunc`、`SkillResult/SkillResultFunc`、`Connectors/ConnectorsFunc`、`PluginSources/PluginSourcesFunc`、`PluginMeta/PluginMetaFunc`、`StewardDisplayName/StewardDisplayNameFunc` 等 |
| `internal/app/sidebar/extensions/market/market_{chrome,grid_window,catalog,detail}.go` | `KindHeaderSpec`、`CardGridWindowSpec` 等 | **14 对**：`SearchPlaceholder/SearchPlaceholderFunc`、`ShowRefresh/ShowRefreshFunc`、`ShowProject/ShowProjectFunc`、`OutdatedCount/OutdatedCountFunc`、`Cols/ColsFunc`、`Count/CountFunc`、`ViewHeight/ViewHeightFunc` 等 |
| `internal/app/panel/frame/diagnostics/{tasks_host,trace_host}.go` | `TasksHost`、`TraceHost` | **10 对**：`SessionID/SessionIDFunc`、`Jobs/JobsFunc`、`Subagents/SubagentsFunc`、`Entries/EntriesFunc`、`Loading/LoadingFunc`、`PanelWidth/PanelWidthFunc` 等 |
| `internal/app/settings/dialog/defaultmodels/doc.go:45-52` | `Host` | **8 对**：`ChatModels/ChatModelsFunc`、`ImageModels/ImageModelsFunc`、`AutoTitleEnabled/AutoTitleEnabledFunc`、`Reduced/ReducedFunc` 等 |
| `internal/app/state/environment/state.go:387-402` | `Host` | **3 对**：`Prefs/PrefsFunc`、`HasOpenSubMenu/HasOpenSubMenuFunc`、`GitBranches/GitBranchesFunc` |
| 其余零散点（`startpane`、`settings/commands`、`dialog/memory`、`extensions/plugins`、`ext_chat_*`） | 各包 `Host` / `Req` | **7 对**：`IconColor/IconColorFn`、`Projects/ProjectsFn`、`WorkspaceDir/WorkspaceDirFunc`、`CloseTip/CloseTipFunc`、`ExtraCount/ExtraCountReader` 等 |

### G3. `ALLOWED_MATRIX` 累积了 **43 个包 / 125 条过期幽灵依赖边**（对照 `ADR-0005`、`#012 A3`）

`scripts/ci/lib/check_imports.py` 目前只做单向包含检查（`actual_imports ⊆ ALLOWED_MATRIX`），未校验白名单紧致性（`ALLOWED_MATRIX ⊆ actual_imports`）。经历多轮解耦重构后，矩阵中滞留了 **125 条生产代码已不再使用的过期允许边**，削弱了防退化保护：

- **典型高危过期边**：
  - `plume/internal/app/panel/frame -> plume/internal/app/panel/skinstudio`（已解耦却仍留在白名单，存在回退耦合风险）；
  - `plume/internal/app/desktop/windows -> core/session, ui/atoms/display, ui/engines/markdown, ui/engines/richinput`（4 条）；
  - `plume/internal/app/shell/turnctl/engine` 滞留 **19 条**已迁出的 UI/业务包白名单边（`chat/composer`、`chat/modelmenu`、`desktop/windows`、`sidebar/sessions` 等）；
  - `plume/internal/plugin/harness` 滞留 **9 条**未使用的 `core/workspace/*` 与 `runtime/*` 边；
  - `settings/{catalog,dialog/hooks,dialog/memory,dialog/personalization,dialog/scripts}`、`panel/frame/{diagnostics,startpane}`、`sidebar/extensions`、`shell/builtin/scheduled` 批量滞留未使用的 `ui/atoms/mascot` 与 `ui/molecules/agentplan/status` 边。

### G4. 共享浮层状态与大域 `Host` 结构体膨胀，内聚边界松动（对照 `AGENTS.md §2.3`、`#012 SD-2/SD-3`）

1. **`state.OverlayUIState` 混装 60+ 字段（`internal/app/state/desktop.go:20-95`）**：
   - 单个扁平结构体同时承载模型菜单（12 字段）、`Cmd+K`（5 字段）、通知/上下文/思考菜单（9 字段）、7 类独立业务确认框指针、看图器、工具审批队列、多窗格锚点以及跨线程原子焦点集合（`focusedPopouts sync.Map` + `focusedPopoutCnt atomic.Int32`）。任何一处弹窗状态增删均集中修改同一结构体。
2. **大域 `Host` 平铺 30–58 个回调字段**：
   - `sidebar/extensions.HubHost`（`58` 字段）、`desktop/windows.Host`（`50` 字段）、`shell/builtin.Host`（`48` 字段）、`shell/turnhost.Host`（`44` 字段）、`desktop/overlays.Host`（`41` 字段）、`state/environment.Host`（`39` 字段）、`chat/composer.Host`（`32` 字段，含主/分屏 `Foo` 与 `FooFor` 成对字段及全仓 27 处 `IsLegacyPrimaryPane` 分支）。
   - 虽然保持了跨大域零直接 `import`，但过度扁平的大 `Host` 让阅读 `shell/wire*.go` 和构造单测桩的成本显著上升，应按子职责拆分为组合式嵌入子契约。

### G5. 插件市场与部分扩展面板存在绕过 `infra/locales` 的硬编码中文 / 内联双语串（对照 `AGENTS.md §3.3`、`#011 T4`）

- **纯中文硬编码（切英文界面仍显示中文）**：
  - `internal/app/sidebar/extensions/ext_hub_host.go:265, 292, 326-328`：直接传入 `"已安装"`、`"全部分类"`、`"更多"`、`"其他"`、`"添加技能"`、`"个人技能"`、`"让 Agent 写一个"`、`"打开个人技能目录"` 等字面量；
  - `internal/app/sidebar/extensions/ext_hub_plugins.go:59, 69, 106, 113, 126-131, 179-181, 191, 211, 232-234`：硬编码 `"OS 沙箱已就绪"`、`"已安装 v2 插件"`、`"默认状态"`、`"破坏性"`、`"只读注解"`、`"卡片内编辑"`、`"完整编辑弹窗"` 等。
- **包内自建双语内联分支（游离于统一词表之外）**：
  - `internal/app/sidebar/extensions/ext_hub_server_dialog.go` 与 `ext_hub_plugins.go` 使用 `pickExtText(c, ..., "中文", "English")` 内联维护双语文案，未纳入 `internal/infra/locales/` 单一词表与 `mygo i18n check` 静态覆盖范围。

### G6. 目录扇出 `7/7` 与单包 `12/12` 大面积满载预警（影响后续扩展空间）

虽然当前 `0` 超限，但大量高频演进节点已处于硬上限临界点：

- **18 个非叶子目录已达 `7/7` 扇出上限**（无法再直接新增同级子目录）：
  - 顶层与核心域：`internal/infra`、`internal/core`、`internal/core/agent`、`internal/core/agent/runtime`、`internal/core/workspace`、`internal/plugin/builtin`、`internal/plugin/runtime`；
  - UI 层：`internal/ui/atoms`、`internal/ui/molecules`、`internal/ui/engines`；
  - 应用层：`internal/app`、`internal/app/state`、`internal/app/chat`、`internal/app/desktop`、`internal/app/panel`、`internal/app/settings`、`internal/app/settings/dialog`、`internal/app/shell/builtin`。
- **20+ 个核心原子包已达 `12/12` 生产文件上限**（无法再在包内拆新文件）：
  - `internal/app/shell`、`internal/app/state`、`internal/app/state/kit`、`internal/core/llm`、`internal/ui/tokens/theme`、`internal/ui/atoms/{display,layout}`、`internal/ui/molecules/form`、`internal/app/chat/{composer,markdown,tools,transcript,transcript/cards}`、`internal/app/panel/{frame,frame/diagnostics,git,preview}`、`internal/app/settings/{dialog,models}`、`internal/app/desktop/overlays`、`internal/app/shell/builtin/{collab/sidechat,collab/spawnsession,collab/subagents,ops/image,ops/ssh,vcs/pullrequests,web/browser}`。
- **擦边高行数生产文件预警**：`ext_hub_server_dialog.go`（`630/650`）、`state/app.go`（`598/650`）、`chat_transcript.go`（`590/650`）、`composer_queue_strip.go`（`570/650`）、`sidebar_session_card.go`（`565/650`）。

### G7. 函数粒度、注释规范、`doc.go` 职责越界与架构文档滞后（对照 `AGENTS.md §2.3–2.5`）

1. **函数长度、嵌套深度与超大测试文件**：
   - 全仓有 **420 个函数**超过软目标（业务 `≤ 80` 行 / UI `≤ 120` 行），其中 12 个函数 `≥ 300` 行（首位：`panel_plan_detail_draft.go:buildDraftNodeDetail` 377 行、`scroll_thumb.go:OverlayScrollbar` 361 行、`chat_transcript_items.go:buildTranscriptItemsInternal` 357 行、`scheduled/card.go:buildTaskCard` 352 行、`richinput/view.go:View` 348 行）；
   - **112 个函数**控制流嵌套深度 `> 4`（最深 7–8 层集中在 `plugin/builtin/documents/{ods,xlsx,ppt_html}.go` 与 `infra/doctext/{odf,xlsx}.go`）；
   - **59 个测试文件**超过 `AGENTS.md §2.1` 建议的 600 行（如 `internal/app/shell/chat_alignment_test.go` 达 **3,277 行**、`main_test.go` 1,420 行、`composer_commands_test.go` 1,150 行）。
2. **包注释、文件头注释缺失与 `doc.go` 堆放实现代码**：
   - **2 个包缺包级 GoDoc**：`internal/infra/locales`、`internal/infra/storage/prefs`；
   - **14 个生产文件缺顶部中文职责注释**：`internal/app/desktop/updater/updater.go`、`internal/app/state/anim/stream_pace.go`、`internal/core/providers/magpie/icon.go`、`internal/infra/locales/wrap.go`、`internal/infra/storage/prefs/store.go`、`internal/plugin/host/trust/{verify_dev,verify_release}.go`、`internal/plugin/host/uibatch/ui_batch.go`、`internal/ui/engines/markdown/syntax/{alert_icons,code_language,l10n,reveal,theme}.go`、`internal/ui/tokens/theme/palette.go`；
   - **`doc.go` 职责混用**：`panel/frame/diagnostics/doc.go`、`panel/frame/startpane/doc.go`、`settings/dialog/{defaultmodels,hooks,memory,scripts,searchindex}/doc.go`、`sidebar/extensions/doc.go`、`state/environment/registry/doc.go` 在 `doc.go` 中堆放了 150–340 行结构体、词条默认值与业务逻辑，未按 `<领域>_<子职责>.go` 拆分命名。
3. **架构文档数字滞后与本地未跟踪测试二进制残留**：
   - `ARCHITECTURE.md` 与 `internal/ui/README.md` 仍停留在“双模块共 185 个生产包 / `internal/ui/` 共 24 个包（5 个 molecules）”旧口径，未同步 `#012` / `#013` 落地后的 **223 个生产包 / L2 UI 32 个包**（含 `atomicfile`、`atoms/primitive`、`atoms/mascot`、`atoms/edgefade`、`atoms/layout/viewport`、`molecules/agentplan`、`molecules/codeview`、`molecules/overlay/lightbox` 等）；`docs/adr/0005-atomic-modular-architecture.md` 亦需加注单文件上限已由 `#009` 演进为 `650` 行；
   - 仓库根目录存在历史遗留的本地测试编译产物 `shell.test`（83.3 MiB）与 `markdown.test`（16.5 MiB）待清理。

---

## 三、分批治理路线与可验证验收标准

> 执行原则：按 **M1 → M4** 四个独立可回退批次推进，每批严守 `AGENTS.md §5` 对应 L1/L2/L3 门禁与 `#012` A1–A8 复核清单。

### 批次 M1（P0 · 极速卫生、导入矩阵紧致化与文档同步）
- [ ] **M1-1 导入白名单紧致门禁**：在 `scripts/ci/lib/check_imports.py` 增加反向未使用边校验（排除 `//go:build e2e` 等条件构建标签差异后强制 `ALLOWED_MATRIX == actual_project_imports`），一次性清除全部 **43 包 / 125 条过期白名单边**。
- [ ] **M1-2 注释与 `doc.go` 规范化**：补齐 `infra/locales`、`infra/storage/prefs` 2 个包注释与 14 个生产文件顶部职责注释；将承载重度实现的 `doc.go` 重命名为 `<领域>_<子职责>.go` 并保留精炼 `doc.go`（注意严守单包 `≤ 12` 文件上限）。
- [ ] **M1-3 架构文档与工作区同步**：更新 `ARCHITECTURE.md`、`internal/ui/README.md` 与 `docs/adr/0005-atomic-modular-architecture.md` 的包拓扑与 650 行演进说明；清理本地根目录残留 `*.test` 二进制。

### 批次 M2（P1 · L2 原子原语全量收口与插件市场 i18n 统一）
- [ ] **M2-1 分子层全面组合 `atoms/primitive`**：重构 `overlay/menu.go`（`MenuItem` 瘦身至 `≤ 120` 行）、`overlay/command_menu.go`、`agentplan/plan_step_row.go`、`action/copy_button.go` 及剩余 `molecules/form/*`、`molecules/table/*` 交互行统一复用 `primitive.ClickableBox` + `primitive.Text`，消除重复五态色机。
- [ ] **M2-2 插件市场词条收归 `infra/locales`**：将 `internal/app/sidebar/extensions/`（`ext_hub_host.go`、`ext_hub_plugins.go`、`ext_hub_server_dialog.go` 等）的硬编码中文与 `pickExtText` 内联双语串全部迁入 `internal/infra/locales` 双语词表，补齐中→英→中零重建热切回归测试。

### 批次 M3（P1 · L3 应用层零双轨契约与大 `Host` / `OverlayUIState` 高内聚拆分）
- [ ] **M3-1 应用层 52 对双轨字段清零**：将 `sidebar/extensions`、`panel/frame/diagnostics`、`settings/dialog/defaultmodels`、`state/environment` 等处的 52 对 `Foo / FooFunc` 统一收敛为单一响应式读取入口（与 `#011 T3` L2 标准对齐）。
- [ ] **M3-2 `OverlayUIState` 与大 `Host` 按职责子域聚合**：将 `state.OverlayUIState` 拆分为 `ModelMenuUI`、`CmdKUI`、`ConfirmDialogsUI`、`PaneAnchorUI`、`PopoutFocusTracker` 等内聚子结构体；将 `HubHost`（58 字段）、`windows.Host`（50 字段）、`overlays.Host`（41 字段）、`composer.Host`（32 字段）拆分为清晰的嵌入式子职责契约，并按计划收口 `IsLegacyPrimaryPane`。

### 批次 M4（P2 · 满载包结构腾挪与超长函数/超大测试文件精简）
- [ ] **M4-1 满载域容量释放**：针对 `7/7` 扇出目录与 `12/12` 满载高频包（如 `chat/composer`、`chat/transcript`、`sidebar/extensions`、`panel/*`），通过下沉通用 UI 到 L2、合并碎片辅助文件或二级子域归组，为高频迭代目录预留至少 `1–2` 个槽位的演进余量。
- [ ] **M4-2 超长函数与超大测试拆分**：将 12 个 `≥ 300` 行的长函数按子职责拆解至 `≤ 120` 行（纯解析逻辑嵌套降至 `≤ 4` 层）；将 `shell/chat_alignment_test.go`（3,277 行）等超 1,000 行的巨型测试按业务场景拆分为 `≤ 600` 行的独立测试文件。
