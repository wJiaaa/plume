# 内置插件架构与原生/声明式边界后续跟进方案

> 本文档记录「上线前声明式 UI 瘦身」完成后**暂缓处理的第二项架构议题**：剩余 **11 个内置插件** 的长期归属（继续保留内置插件壳 vs 收归本体核心）以及它们在「静态 Go 原生视图 vs 精简声明式轻槽位」之间的边界收敛，供后续专项讨论与排期实施。

---

## 1. 背景与已完成的基线

### 1.1 本轮已完成：声明式 UI 瘦身

上线前已将 `pkg/uischema` 与 `internal/ui/engines/pluginsurface` 彻底收口为**纯轻量微控件体系**：

- **外置插件第一层视图（大页 / 面板 / 设置 / 卡片 / 弹窗 / 独立页侧栏）**：收敛为 `presentation: "tsx"`（10 个槽位，零 WebView 原生渲染，含 `modal` 与 `page_sidebar`，排除 `document_viewer`）与 `presentation: "html"`（9 个可挂载视图槽位）双轨，彻底退役声明式大页/弹窗/侧栏（`presentation: "declarative"`）。
- **外置与内置共用的第二层声明式轻槽位**：`pkg/uischema` 收敛至 **16 个原生轻槽位**、**13 种轻量节点**、统一 **64 KiB** 单一文档预算；物理删除 `pkg/pluginsdk/uibuild`、`internal/ui/engines/pluginsurface/widgets` 以及所有声明式大页/弹窗/媒体上传渲染器。
- **兼容性**：官方市场 `plume-plugins` 下现有外置插件零引用任何已移除节点或槽位。

### 1.2 已确认的业务前提

- 可独立演进的功能（`scheduled`、`ssh`、`hooks`、`review`、`pull-requests`、`gallery`、`skin-studio`、`code-index`、`trace`、`daily-quote`、`screenshot` 等）已迁出至官方插件市场。
- **剩余 11 个内置插件不再继续向外拆分**，它们属于桌面工作台的核心内置能力。

---

## 2. 当前 11 个内置插件全景盘点

目前仓库保留 **11 个纯契约内置插件**（`internal/plugin/builtin/**`），对应 **10 个静态 Go 原生视图包**（`internal/app/pluginviews/**`，115 个生产文件，共 **43,442 行** Go 代码）与 **21 项静态原生绑定**（集中注册于 `internal/app/shell/wire_builtin_views.go`）：

| 分组 | 插件 ID | 静态 Go 原生视图绑定（21 项） | 声明式 / 零 IPC / 动作槽位 | 与本体核心耦合度 |
| :--- | :--- | :--- | :--- | :--- |
| `collab` | `plume.bots` | `page/bots`、`page_sidebar/bots-sidebar`（2） | 无 | **高**：独占主侧栏/主舞台与专属助手会话生命周期 |
| `collab` | `plume.subagents` | `panel`、`tool_card`、`agent_delivery`、`native_settings`（4） | `start_pane_item`、`mentions`、`environment_section` | **高**：深度绑定子会话调度、角色策略与交付聚合 |
| `collab` | `plume.side-chat` | `panel`、`tool_card`、`native_settings`（3） | `quote_action`、`queue_action`、`start_pane_item` | **高**：深度绑定对话引文、队列动作与父子会话 |
| `collab` | `plume.spawn-session` | `request_card`、`tool_card`、`composer_above`（3） | `environment_section`、`native_settings`、`general_settings` | **高**：跨会话派发、主输入框联动条与全局设置开关 |
| `collab` | `plume.sessions` | `tool_card`（1） | `native_settings`（声明式统计与限流配置） | **高**：直接操作本体会话库与跨会话消息路由 |
| `web` | `plume.browser` | `panel`、`native_settings`（2） | `link_opener`、`start_pane_item` | **高**：独占主壳 `deskweb.Service`、单顶栏浏览器与外部链接接管 |
| `web` | `plume.preview` | `tool_card`、`panel`（2） | `start_pane_item` | **高**：共用 `deskweb.Service` 与元素检视轮询 |
| `vcs` | `plume.worktree` | `composer_chip`、`native_settings`（2） | `delete_note`（删除会话提示条） | **高**：深度耦合会话创建、Git worktree 与删除收尾 |
| `ops` | `plume.usage` | `settings`（1，固定挂载至设置 `SecUsage`） | 无 | **中**：相对独立，仅消费宿主 usage 扫描与导出能力 |
| `ops` | `plume.image` | `tool_card/image-card`（1，已切 `onDemand`） | `tool_line`（零 IPC 工具行摘要） | **低–中**：对话内简约生图，仅依赖通用 `model.image` / `media.rw` |
| `ops` | `plume.session-status-cards` | 无（0） | `session_mark`、`native_settings`（纯声明式） | **中**：仅读取会话状态并向侧栏会话行推送角标/计时器 |

> 注：`internal/plugin/builtin/documents` 为纯后端文档解析工具库，不走插件契约也不挂载 UI 槽位。

---

## 3. 核心待决问题：为什么需要二次审视？

当前 11 个内置插件仍沿用「**纯契约内置插件后端（`InMemoryTransport` JSON-RPC）+ `internal/app/shell/pluginops/*` 宿主桥接 + `internal/app/pluginviews/*` 静态原生 Go 视图 + 声明式轻槽位**」架构。

这套结构在「随时准备把某个内置功能迁出到市场」阶段很有价值；但一旦确认**剩余 11 个不再外置**，它持续带来以下真实维护税（定性判断）：

1. **双份契约与序列化中转**：一个永远运行在同进程里的核心视图（如 `bots`、`browser`、`subagents`），每次读写状态仍要经过 Go struct → JSON 序列化 → `InMemoryTransport` → 协议反序列化 → `ui.rpc` → 再组装回视图状态。
2. **三处分散修改**：新增或调整一项内部交互，往往同时要改 `internal/plugin/builtin/<x>`、`internal/app/shell/pluginops/<x>` 与 `internal/app/pluginviews/<x>`，外加 `wire_builtin_views.go` 与 `check_builtin_views.py` 静态绑定表。
3. **视图模式混用**：部分内置插件的 `native_settings` 使用精简声明式文档（如 `sessions`、`spawnsession`、`session-status-cards`），另一些则用静态 Go 原生视图（如 `worktree`、`sidechat`、`subagents`、`browser`），缺乏统一的选型准绳。

反过来，内置插件壳也确实保留了三项现实收益：
- 统一的「设置 › 插件」展示、热启停与独立 `store.json` 配置持久化；
- 统一的工具/命令/钩子/槽位注册入口，不把业务逻辑直接堆回 `internal/app/shell`；
- 像 `plume.image`、`plume.usage` 这类边界清晰的能力，仍可被第三方/市场插件按统一契约覆盖或按需启停。

---

## 4. 可选演进路线对比

### 方案 A：维持 11 个纯契约内置插件不变，仅落盘边界规范（成本最低）

- **做法**：不改代码结构；把「11 个核心内置插件留在本仓 + 21 项原生专属视图不再外置」写成正式边界文档/ADR，仅做轻量梳理。
- **优点**：零重构风险，不影响现有 21 项门禁与测试基线。
- **缺点**：上述「同进程绕 JSON-RPC + 三层分散修改」的长期维护税永久留存。
- **适用前提**：如果这 11 个内置功能进入稳定维护期、后续很少大改，或仍希望在「设置 › 插件」里把它们全部作为统一插件条目热启停。

### 方案 B：按“是否真的需要插件形态”分层收口（长期维护成本最低，推荐优先评估）

将 11 个内置插件按耦合度拆成两类处理：

1. **高耦合工作台核心功能 → 评估收归本体垂直域（去掉 `InMemoryTransport` 插件壳）**：
   - **第一优先候选（最重度耦合、最不可能外置）**：
     - `plume.browser` + `plume.preview`（与 `desktop/bridge/web`、`panel/preview`、单顶栏控制器强绑定）；
     - `plume.worktree`（与 `core/workspace/gitutil/worktree`、会话创建/删除强绑定）；
     - `plume.bots`、`plume.subagents`、`plume.side-chat`、`plume.spawn-session`、`plume.sessions`（构成完整的多会话/多智能体协作内核，已高度内聚于 `core/agent` 与 `capext/subsessions`）；
     - `plume.session-status-cards`（极轻的侧栏会话行状态装饰，留在本体偏好开关下仅几十行代码即可直连，无需经 `UIBatch` + 内存 RPC）。
   - **保留用户可控开关**：即便去掉插件壳，功能开关仍可保留在设置页对应分组（类似此前 `nativeui` 指令底座与 `desktop/stage` 双分屏从内置插件收归本体的先例）。
2. **低耦合/可替代能力 → 保留纯契约内置插件（或按需外置）**：
   - `plume.image`（已切 `onDemand`，仅 1 张 `image-card` + `tool_line`，天然适合与第三方生图插件同构）；
   - `plume.usage`（独立统计设置页，与对话主链路解耦）。

- **优点**：消除大量同进程假 RPC、双份 DTO、`pluginops/*` 胶水与静态视图绑定表，后续改协作/浏览器/Worktree 只需改一处。
- **缺点**：属于跨模块一次性重构，需分批迁移并在每批同步收缩 `APPROVED_BUILTIN_CONTRACT_PLUGIN_PKGS` 与 `check_builtin_views.py` 冻结清单；且需明确「设置 › 插件」里是否还要展示这些收归本体的核心能力。

### 方案 C：保留 11 个插件壳，仅统一「简单设置走声明式，复杂页面走 Go 原生」（折中方案）

- **做法**：保留 11 个内置插件后端与 `InMemoryTransport`；仅将 `worktree`、`sidechat`、`subagents`、`browser` 中交互简单的 `native_settings` 评估是否下沉至精简版 `pkg/uischema`（13 节点），让 `internal/app/pluginviews/` 只保留真正高密度交互的面板、独立页与复杂工具卡。
- **优点**：改动面小，统一了内置插件的设置页形态，减少一部分 `pluginviews` 样板代码。
- **缺点**：没有消除核心功能绕 JSON-RPC 的根本维护成本；且部分复杂设置（如 `browser` 的 Cookie 同步、子智能体角色列表编辑）本就超出 13 种轻量声明式节点表达能力，强塞反而违背本轮瘦身初衷。

---

## 5. 关联云舟任务 `#80` 的剩余闭环项

在决定上述路线时，顺带可以一并收口云舟任务 `#80` 剩下的两项验收目标：

1. **明确「原生专属视图边界」正式文档**：
   - 在 `docs/adr/` 或 `spec/domain/plugin-system.md` 中固化硬边界：哪些复杂/高密度视图允许作为本体原生视图保留，哪些外置扩展一律走 `tsx`（10 槽位）/ `html`（9 槽位）或精简 `uischema`（16 轻槽位 / 13 节点 / 64 KiB），杜绝以后再把复杂大页需求塞回声明式 Schema。
2. **验证外置插件基于瘦身后 `pkg/` 的完整独立升级闭环**：
   - 在仓库外（如 `plume-plugins` 独立模块）针对瘦身后的 `pkg/` 执行一次真实的跨版本构建、签名、本地/市场安装与热替换验证，确保外部插件独立升级链路完全不受影响。

---

## 6. 下次启动前的拍板清单

准备推进本议题时，只需先明确以下 3 个决策点即可直接出分批实施计划：

1. **总路线选择**：选 **方案 A**（保持现状、仅补边界规范与独立升级验证）、**方案 B**（把高耦合核心能力分批收归本体，去掉内置插件壳），还是 **方案 C**（仅收敛视图混用）？
2. **若选方案 B，首批范围与用户开关口径**：
   - 是否按 **批次 1：`session-status-cards` + `worktree`** → **批次 2：`browser` + `preview`** → **批次 3：`collab/*` 五件套** 的顺序低风险推进？
   - 收归本体后，功能开关统一放进「设置 › 常规 / 对话 / 功能」中，还是在「设置 › 插件」里不再出现？
3. **保留清单**：`plume.image` 与 `plume.usage` 是否继续作为仅剩的纯契约内置插件保留（或保持 `onDemand` 供外部同类插件替换）？
