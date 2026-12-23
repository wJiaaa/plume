# Plume 内置插件现状、UI 实现机制与 `mygo-tsx` 演进路线调研报告

> **记录日期**：2026-12-23（基线：宿主协议 `v2.11`，11 个纯契约内置插件 / 21 项 Go 原生视图绑定）  
> **文档定位**：完整盘点当前留在主仓的 11 个内置插件的实现方式（契约 vs 本体耦合）、UI 双轨现状、能否改用 `mygo-tsx` 的可行性评估，以及后续收敛/演进的三条可选路线与代价对比，供后续架构拍板参考。  
> **关联文档**：[`plugin-native-ui-research.md`](plugin-native-ui-research.md)、[`architecture-evolution-roadmap.md`](architecture-evolution-roadmap.md)、[`plugin-tsx-toolchain-todo.md`](plugin-tsx-toolchain-todo.md)

---

## 核心结论速览

1. **当前形态定性**：现有 11 个内置插件是 **「后端业务纯契约 + 前端 Go 原生视图 / 声明式引擎双轨 + 宿主侧少量定向特判」** 的混合形态，合计约 **243 个生产文件 / 89,992 行**（已无旧式 legacy 内置插件）。
2. **为什么体感“不三不四”**：源于早期尚未引入 `mygo-tsx` 时的历史演进夹层——为了让内置功能具备未来外置条件，后端按外部进程协议写成纯契约、重 UI 留在本体 `pluginviews/` 靠镜像 DTO 与 JSON-RPC 硬接、部分轻界面/设置页又在后端拼 `uischema` 声明式文档。如今真正适合外置的 11 款插件已靠 `mygo-tsx` 迁往市场仓，剩下这 11 个决定留仓的功能反而悬在半空。
3. **内置插件能不能直接切 `mygo-tsx`**：**技术上可改通，但对留仓插件总体是亏的。** `mygo-tsx` 解决的是“外部插件无法把 Go 编译进主程序又不想背 WebView”的矛盾；留在主仓的模块强塞 JS 虚拟机，既**消除不了“两套 UI”**（轻数据槽位仍必须走声明式），又会在槽位覆盖、复杂宿主组件、双工具链和上游稳定性上付出额外代价。
4. **后续三条干净路线**：
   - **路线 1（止血收敛，低成本）**：划清“独立界面全归 `pluginviews/` Go 原生，后端只输出逻辑与纯数据扩展点”，收口 3 个混写声明式的设置页；治界面分裂，不治同仓 JSON-RPC/镜像 DTO。
   - **路线 2（二分切割，去暧昧）**：将少数低耦合模块（如 `usage`，视产品取舍含 `image` / `session-status-cards`）经 `mygo-tsx` 彻底外置，其余核心模块永久锁死留仓不再为外置妥协。
   - **路线 3（彻底去插件化，最纯粹但最贵）**：对确定永不外置的核心模块撕掉内置插件契约壳，消除进程内 JSON-RPC 与镜像 DTO，回归普通 Go 模块直调（代价是改动极大且失去统一热启停与契约隔离护栏）。

---

## 一、存量 11 个内置插件全景盘点（已验证事实）

全部 11 个纯契约内置插件统一在 `internal/app/shell/plugin_runtime_wire.go` 的 `RegisterBuiltinContractPlugins` 中静态登记，不含测试的生产代码体量统计如下：

| 分类 | 插件名称 | 插件 ID | 激活方式 | 后端（`internal/plugin/builtin/`） | 原生视图（`internal/app/pluginviews/`） | 核心职责 |
| :--- | :--- | :--- | :--- | :---: | :---: | :--- |
| 协作 | **拍档** | `plume.bots` | 启动激活 | 20 文件 / 7,026 行 | 20 文件 / 7,766 行 | 独立拍档私聊与拉群协作，各自独立指令、模型、权限、记忆与技能 |
| 协作 | **子智能体** | `plume.subagents` | 启动激活 | 18 文件 / 8,407 行 | 17 文件 / 7,863 行 | 独立上下文子智能体并行探索/审阅/规划/验证、右侧面板与结构化回报 |
| 协作 | **侧边聊天** | `plume.side-chat` | 启动激活 | 19 文件 / 7,672 行 | 11 文件 / 3,685 行 | 多标签旁路子会话（`/side`、`/btw`）、主对话增量同步与队列交办 |
| 协作 | **开新会话与移交** | `plume.spawn-session` | 启动激活 | 16 文件 / 6,181 行 | 12 文件 / 3,668 行 | 建议/开启关联顶层会话、fork 移交任务、阶段回传与完成后归档 |
| 协作 | **会话互通** | `plume.sessions` | 启动激活 | 8 文件 / 2,364 行 | 3 文件 / 759 行 | 同项目/同 Git 仓/派生链未归档顶层会话互查、只读与单向发信回执 |
| 网页 | **内置浏览器** | `plume.browser` | 启动激活 | 13 文件 / 5,176 行 | 20 文件 / 8,729 行 | 多标签内置浏览器面板、Agent 页面自动化与审批守卫、外链接管 |
| 网页 | **交互预览** | `plume.preview` | 启动激活 | 6 文件 / 2,553 行 | 8 文件 / 2,636 行 | 对话卡片与右侧面板运行沙箱 HTML/JS/CSS 预览、离屏预检与调参 |
| 版本控制 | **工作树** | `plume.worktree` | 按需激活 | 8 文件 / 2,201 行 | 7 文件 / 2,493 行 | 会话级隔离 Git worktree、分支状态芯片、同步合并与脏树删除提示 |
| 工具 | **AI 生图** | `plume.image` | 按需激活 | 7 文件 / 2,043 行 | 7 文件 / 2,291 行 | 对话内调用 `image_generate` 生图及基于参考图轻量改图 |
| 统计 | **使用统计** | `plume.usage` | 按需激活 | 9 文件 / 1,887 行 | 10 文件 / 3,552 行 | 多维分析 Token、费用、缓存命中率、吐字速度、53 周热力图与导出 |
| 外观 | **会话状态卡片** | `plume.session-status-cards` | 启动激活 | 4 文件 / 1,040 行 | 0 文件 / 0 行 | 侧栏待审批会话琥珀色卡片、已完成会话绿色卡片与耗时胶囊 |
| **合计** | **11 个插件** | — | 8 启动 / 3 按需 | **128 文件 / 46,550 行** | **115 文件 / 43,442 行** | **总计 243 个生产文件 / 89,992 行** |

**两个容易混淆的非插件项：**
- `internal/plugin/builtin/documents/` 虽然位于 `builtin/` 目录下，但它只是纯 Go 办公文档（Word/Excel/PPT/ODF）与 SQLite 只读预览解析库（唯一引用了 `internal/infra/doctext` 的包），并未注册为独立插件。
- `plume.tools`、`plume.skills`、`plume.web`、`plume.mcp`、`plume.memory` 属于 `internal/core/agent/tools` 下的核心 Agent 工具/上下文归属标识，不属于插件目录。

---

## 二、后端耦合度审计：契约边界 vs 宿主耦合

### 1. 插件自身代码：严格纯契约（零 `internal/` 依赖）
- `internal/plugin/builtin/` 下 11 个插件的非测试代码，**没有任何一处 `import "plume/internal/..."`**，全部仅依赖 Go 标准库与独立契约子模块 `github.com/wJiaaa/plume/pkg/{pluginapi,pluginsdk,uischema}`。
- 运行方式与外部进程插件协议同构：走进程内 `RunStream` 内存流、JSON-RPC、权限声明（`Capabilities`）与事件订阅，所有底层宿主操作经 `internal/plugin/runtime/capext` 网关鉴权调用。

### 2. 真实耦合集中在宿主本体侧（3 处）

1. **底层重型执行引擎在本体中维护**
   - 插件侧主要负责状态机、Prompt 注入、工具 Schema 与 UI RPC 编排；真正重的底层引擎位于宿主侧，再通过 Capability 暴露给插件，包括：
     - `internal/app/shell/pluginops/web/` 与 `internal/app/desktop/bridge/web/`（WebView 生命周期、浏览器步骤执行与预览管理）；
     - `internal/plugin/runtime/capext/subsessions/`（子会话与协作任务协调）；
     - `pkg/pluginapi/views_device_web.go`、`views_device_browser.go`（剩余 2 个单领域设备/视图契约文件）。
2. **宿主非测试代码中存在约 30 个文件、40+ 处直接点名内置 `plume.*` ID 的特判**
   - **设置固定路由**：`internal/app/settings/dialog/settings_extensions.go` 将 `plume.subagents`、`plume.worktree`、`plume.browser`、`plume.usage` 固定挂载为设置侧栏一级页面。
   - **主聊天 / 侧栏 / 开始页联动**：主对话流按 `FromPlugin == "plume.side-chat"` / `Owner == "plume.subagents"` 决定气泡或紧凑投递行样式；开始页和环境区按这两个 ID 聚合子会话；文件链接菜单查 `plume.browser` 启停态；项目侧栏查 `plume.worktree` 启停态。
   - **能力网关特权**：如 `internal/plugin/runtime/capext/resources_git.go` 将 `agent://` 信任来源限定为 `plume.subagents`；`internal/plugin/runtime/capext/peer_sessions.go` 对 `plume.side-chat` 放行借道父会话发信。
   - **面板与骨架屏特判**：`internal/app/shell/pluginui/surface_skeleton.go` 特判 `plume.usage`；`internal/app/shell/pluginui/panel_close_modal.go` 识别 `browser` / `preview` 面板关闭。
3. **同仓 JSON-RPC 与镜像结构体（DTO）双份维护摩擦**
   - 由于架构硬性禁止 `internal/plugin/builtin/*` 与 `internal/app/pluginviews/*` 互相直接引用，同一仓库、同一进程内的业务与界面代码必须像跨网络服务一样通信：
     - 两边各自复制一份字段和 JSON 标签一致的镜像结构体（例如 `plume.bots` 在 `internal/app/pluginviews/collab/bots/deps.go` 中重新定义 `botRecord`、`groupRecord`、`groupMessage`、`replyRound` 等）；
     - 界面取数据时走「请求 `json.Marshal` → `v.Call` 经宿主路由送进内存管道 → 插件 `json.Unmarshal` 处理并 `json.Marshal` 返回 → UI 线程 `json.Unmarshal` 回镜像结构体」整套链路；
     - 改字段时 Go 编译器无法跨边界提示漏改，仓库不得不额外维护 400 行的 `internal/app/shell/builtin_dto_parity_test.go` 做 AST 字段对齐与 JSON 往返防漂移守门。
   - **定性权衡**：如果插件准备外置到市场，这层隔离是必要投入；但如果确定永久留仓，这层“进程内自己给自己发 JSON-RPC + 维护双份结构体”就会持续带来维护摩擦。

---

## 三、UI 实现机制拆解与“割裂感”根因

内置插件**不使用**外部插件的隔离 HTML WebView（`plume-plugin-ui://`）或 TSX 引擎——宿主在 `internal/plugin/host/inproc.go` 和 `internal/app/shell/pluginui/native_views.go` 中明确禁止内置插件声明 `uiAssets` 或静态 HTML `Entry`。

当前全部内置 UI 运行在 MyGo 原生渲染上，分为两条通道：

### 通道 A：Go 原生视图（21 项，位于 `internal/app/pluginviews/`）
- **绑定机制**：全部 21 项在 `internal/app/shell/wire_builtin_views.go` 按 `(PluginID, SlotKind, SlotID)` 静态注册到 `pluginui.Manager`，启动时经 `ValidateBuiltinViewBindings` 双向核验。
- **依赖边界**：`internal/app/pluginviews/*` 仅依赖 `internal/ui/*` 原生组件库与 `internal/infra/locales`，**不直接 import 其他 `internal/app/*` 业务包**。
- **双通道交互**：
  - 与插件通信走 `pluginsurface.View`（`Call` 调 `ui.rpc`、`Subscribe` 收 `ui.publish` 推送、`Gesture` 签发手势令牌）；
  - 复用宿主能力走壳层注入的窄 `Deps` 回调（`pluginops/collab/native_deps.go`、`pluginops/actions/native_deps.go`、`wire_builtin_views.go`），包括共享模型选择器、嵌入式聊天流/输入框、图片位图与批注、系统目录选择器、动物头像等。
- **受控 WebView 特例**：`plume.browser` 与 `plume.preview` 的工具栏、起始页、调参条与卡片外壳均为 Go 原生视图，仅网页内容视口通过 `Deps`（如 `BuildViewportStack`）嵌入宿主托管的原生 WebView。

### 通道 B：声明式协议（`pkg/uischema` 与轻槽位）
- 插件直接通过 `ui.publish` 推送结构化声明文档、条目或规则，由宿主 `pluginsurface` 通用引擎渲染。

### 11 个插件的 UI 实现对照表

| 插件 ID | Go 原生视图（共 21 项，`pluginviews/`） | 声明式 / 轻契约槽位（`builtin/`） | 含 WebView 视口 |
| :--- | :--- | :--- | :---: |
| `plume.session-status-cards` | 无（**唯一 100% 纯声明式**） | `session_mark`、`native_settings`（表单） | 否 |
| `plume.worktree` | 2 项：`composer_chip`、`native_settings` | `delete_note`（脏树警告提示） | 否 |
| `plume.sessions` | 1 项：`tool_card`（发信回执） | `native_settings`（统计与规则页） | 否 |
| `plume.spawn-session` | 3 项：`request_card`、`tool_card`、`composer_above` | `native_settings`、`general_settings`、`environment_section` | 否 |
| `plume.side-chat` | 3 项：`panel`、`tool_card`、`native_settings` | `quote_action`、`queue_action`、`start_pane_item` | 否 |
| `plume.subagents` | 4 项：`panel`、`tool_card`、`agent_delivery`、`native_settings` | `start_pane_item`、`mentions`、`environment_section` | 否 |
| `plume.bots` | 2 项：`page`、`page_sidebar` | 无 | 否 |
| `plume.image` | 1 项：`tool_card`（生图卡片） | `tool_line`（工具摘要规则） | 否 |
| `plume.usage` | 1 项：`settings`（统计页） | 无 | 否 |
| `plume.preview` | 2 项：`tool_card`、`panel` | `start_pane_item` | **是** |
| `plume.browser` | 2 项：`panel`、`native_settings` | `start_pane_item`、`link_opener` | **是** |

### 关键拆解：真正造成“不三不四”的是哪一半？

把“声明式”一分为二看，会发现两类东西性质截然不同：
1. **纯数据扩展点（合理存在，不属于第二套 UI）**：`start_pane_item`、`mentions`、`quote_action`、`queue_action`、`tool_line`、`session_mark`、`link_opener`、`environment_section`、`delete_note`。它们只是往宿主既有列表、菜单、侧栏行或确认弹窗里塞数据条目/提示文本，任何架构下都是“插件喂数据、宿主负责渲染”。
2. **同类独立界面写法分裂（真正造成混乱的根因）**：同样是 `native_settings` 设置页，`worktree`、`side-chat`、`subagents`、`browser`、`usage` 在 `pluginviews/` 写 Go 原生视图，而 `sessions`、`spawn-session`、`session-status-cards` 却在后端 `builtin/` 里拼 `uischema.NodeStack`/`NodeToggle`/`NodeBadge`。导致同一个插件的卡片在 `pluginviews/`、设置页却躲在后端拼 JSON 节点树。

---

## 四、可行性评估：内置插件能不能也用 `mygo-tsx`？

### 结论：技术上可行，但对留仓内置插件得不偿失

首先要打破一个误区：**即使把全部 21 项 `pluginviews/` 改写成 `mygo-tsx`，也消除不了“两套 UI”。** 上述轻数据槽位（菜单项、侧栏角标、开始页条目、`@提及`、删除提示、工具摘要行）不可能也不应该各自启动 JS 虚拟机，切完后只是从 **「Go 原生 + 声明式」** 变成 **「TSX + 声明式」**。

### 若强行给内置插件上 `mygo-tsx`，需跨越的 4 个实测门槛

1. **槽位矩阵缺失（3 类内置高频槽位不支持 TSX）**
   - `pkg/pluginapi/native_and_peer.go` 中 `TSXSupportedSlots()` 当前支持 10 类槽位（`page`、`page_sidebar`、`panel`、`settings`、`modal`、`tool_card`、`request_card`、`code_block`、`agent_delivery`、`conversation_card`）。
   - 现有内置插件使用的 `native_settings`（4 个插件）、`composer_chip`（`worktree`）、`composer_above`（`spawn-session`）**均不支持 `presentation: "tsx"`**。
2. **重型宿主组件缺口大，硬迁会反向污染公共契约**
   - `tsxhost` 目前已注册 32 个 `Plume*` 原生组件与 21 个 `PlumeHost` 桥接方法，但仍缺少以下内置高频依赖：
     - **受控 WebView 视口栈**（`browser`、`preview` 核心能力，且不应暴露给通用插件）；
     - **共享模型选择器与思考档位联动**（`spawn-session`、`side-chat`、`subagents`、`bots` 全部重度依赖）；
     - **动态切换父子/群成员会话的嵌入式聊天流**（现有 `PlumeChatPane` 仅按 `scopeKey` 绑定插件专属会话，不适用于多标签侧聊、子智能体实时审批与群聊时间线）；
     - **自定义 GPU 图表绘制**（`usage` 的甜甜圈图与 53 周热力图依赖 `ui.Painter`，`tsxhost` 尚无对应图表/受控 Canvas 封装）。
   - 若为单个内置插件把这些私有原语塞进公共 `tsxhost` / `PlumeHost`，会直接违反“跨 `≥ 2` 个不同插件复用价值才进公共契约”的架构红线。
3. **加载通道与门禁需改造**
   - 需放开 `inproc.go` 与 `native_views.go` 对内置插件 `uiAssets`/`Entry` 的禁令，并为 `tsxhost/controller.go`（当前只读取外部磁盘 `StagedUIAssets` 并有 `MaxActiveTSXSurfaces` 实例上限）新增 `embed.FS` 资产加载链路。
4. **工程维护与运行代价**
   - **主仓引入双语言双工具链**：失去 Go 编译器对 `internal/ui` 与 `pluginviews/` 的全仓静态类型检查与一键重构能力，主仓需同时维护 Go 编译、`tsc` 校验、`embed` 打包与跨界协议。
   - **上游尚未冻结**：据 `plugin-native-ui-research.md` 记录，`egoist/mygo-tsx` 尚无正式稳定 tag，死循环中断（`egoist/mygo-tsx#2`）仍待上游收口。
   - **高频对话卡片的额外开销**：单次会话里频繁出现的 `task` / `send_message` / `image_generate` 工具卡，Go 原生视图零额外运行时开销；改 TSX 后每张卡需管理独立 `moejs` 上下文与跨界序列化（既有基准实测 `moejs` 跨界传递 4 KiB 文本耗时约 272 µs）。

### 11 个插件对 `mygo-tsx` 的适配分档

- **不适合 / 负优化（8 个）**：
  - `plume.session-status-cards`（已是 0 行自定义 UI 的纯声明式）；
  - `plume.browser`、`plume.preview`（核心是宿主托管 WebView 栈）；
  - `plume.subagents`、`plume.side-chat`、`plume.spawn-session`、`plume.bots`（深度耦合主会话树、模型选择器、子会话实时流与群聊重交互）；
  - `plume.worktree`（核心入口 `composer_chip` / `native_settings` 不在 TSX 槽位矩阵内，且深度联动 diff 评论与会话归档）。
- **技术上最接近可行，但“留仓改 TSX”依然无架构收益（3 个）**：
  - `plume.image`（仅剩 1 张 `image-card`，`tsxhost` 已有 `PlumeImageRef`/`PlumeImageFlight`/`annotateMedia`）；
  - `plume.sessions`（仅剩 1 张回执卡）；
  - `plume.usage`（独立 `settings` 页，零 `pkg/pluginapi` 私有契约；但按既有路线图已作为开箱高频能力定调留仓）。

---

## 五、后续演进的三条可选路线与决策矩阵

建议明确放弃 **“留在主仓内用 Go 后端 + embed `mygo-tsx` 前端”** 这种两头不讨好的中间态，而在以下三条边界清晰的路线中按团队真实诉求择一推进：

### 路线 1：止血收敛——“独立界面全 Go 原生，声明式只喂纯数据”（最低成本）

- **具体动作**：
  1. 将目前在后端拼 `uischema` 表单的 **3 个设置页**（`plume.sessions`、`plume.spawn-session`、`plume.session-status-cards` 的 `native_settings`）迁至 `internal/app/pluginviews/` 用 Go 原生视图实现（`native_views.go` 原生支持绑定 `native_settings`，无需改动宿主底座）。
  2. 确立清晰规范并封盘：留仓内置插件的所有独立界面（页面、面板、卡片、设置页、芯片/联动条）**100% 归 `pluginviews/` Go 原生实现**；`builtin/` 后端严禁再拼 `uischema` 表单树，仅提供逻辑、RPC 与纯数据扩展点（`start_pane_item`/`mentions`/`quote_action`/`queue_action`/`tool_line`/`session_mark`/`environment_section`/`delete_note`）。
  3. 声明式 UI 表单引擎（`uischema.Document`）与 `mygo-tsx` 彻底收口为**面向外部市场插件**的技术栈。
- **解决什么**：彻底消除“同一个内置插件界面写法分裂、改页面不知道找后端还是找前端”的混乱，改动极小、零架构震荡，完整保留统一热启停与契约防污染红线。
- **不解决什么**：**不消除**同仓内 `builtin/` 与 `pluginviews/` 之间的进程内 JSON-RPC 与镜像 DTO 维护摩擦。

### 路线 2：二分切割——“能拆的彻底外置走 `mygo-tsx`，其余永久留仓封盘”

- **具体动作**：
  1. 将剩余耦合最轻、无深核心依赖的模块（最干净候选为 `plume.usage`，其次按产品是否接受预装/外置评估 `plume.image` 与 `plume.session-status-cards`）按 `architecture-evolution-roadmap.md` 的 5 步闭环**彻底迁出至 `plume-plugins`**，走纯 Go 后端 + `mygo-tsx` 前端，主仓物理删清前后端代码（必要时配套随包预装机制保证开箱可用）。
  2. 对剩余 8–10 个深度核心模块（协作 5 个 + 网页 2 个 + `worktree`）正式封盘为“永久留仓模块”，叠加路线 1 的 UI 收口规范，不再为假想的“未来外置”支付架构妥协成本。
- **收益**：主仓与外部市场的边界最清晰，外置模块彻底摆脱主仓体量，还能给外置 `mygo-tsx` 生态继续积累实战样本。
- **代价**：需要解决官方市场插件随包预装、版本同步、首次冷启体验与双仓联调成本；此前 `architecture-evolution-roadmap.md` 评估 `usage` 与 `image` 外置性价比有限，需重新权衡产品取舍。

### 路线 3：彻底去插件化——“永久留仓模块撕掉内置插件壳，回归普通 Go 模块”

- **具体动作**：
  - 将确定永不外置的协作、网页、工作树等模块从 `RegisterBuiltinContractPlugins` 中剥离，取消进程内 JSON-RPC 管道、镜像结构体与 `builtin_dto_parity_test.go`，改为常规分层 Go 模块直接接口调用与原生 UI 渲染。
- **收益**：彻底消灭“同仓自己给自己发 JSON-RPC + 抄两份镜像 DTO”的别扭感，代码结构最直接，编译期类型检查 100% 贯通，预计可削减大量协议胶水与镜像 DTO 代码。
- **真实代价（高风险）**：
  1. 牵动近 9 万行生产代码与海量集成/契约测试，改动面巨大，违背当前“非业务驱动不发起全仓大重构”的治理基线；
  2. 会丧失目前由插件体系免费提供的**统一设置页启停开关、资源生命周期回收、权限隔离与强制 `pluginviews` 零依赖 `internal/app/state` 的机械防线**——一旦撤掉隔离墙，核心业务很容易重新与主壳层状态长死。

---

### 路线对比总表

| 维度 | 路线 1：止血收敛（Go 视图 + 纯数据槽） | 路线 2：二分切割（轻模块外置 + 核心封盘） | 路线 3：彻底去插件化 |
| :--- | :--- | :--- | :--- |
| **改动规模** | 极小（仅收口 3 个设置页） | 中等（1–3 个模块外迁 + 预装机制） | 极大（牵连数万行与全套测试） |
| **消除 UI 写法割裂** | 是 | 是（配合路线 1） | 是 |
| **消除同仓 JSON-RPC / 镜像 DTO** | 否 | 仅对迁出模块消除 | 是 |
| **保留设置页统一热启停与防腐化隔离** | 是 | 是 | 否（需另造开关与隔离机制） |
| **是否依赖 `mygo-tsx` 成熟度** | 否 | 是（需先补齐工具链 P0 体验更佳） | 否 |

---

## 六、后续拍板前建议先回答的 3 个核心问题

后续重新评审内置插件演进方向时，先明确以下 3 个优先级，路线自然唯一确定：

1. **当前最痛的是哪一层？**
   - 如果主要是 **“UI 写法分裂，改界面时 Go 视图和声明式混在一起很乱”** → 选 **路线 1**，成本最低、立竿见影。
   - 如果主要是 **“同仓代码被强拆成 `builtin/` 和 `pluginviews/`，改个字段还要维护双份镜像 DTO 走 JSON-RPC”** → 只能从 **路线 2（拆出去）** 或 **路线 3（撕掉插件壳）** 之间权衡，路线 1 和换 `mygo-tsx` 都治不了这个病。
2. **这批内置功能到底需不需要“设置里单独开关停用”？**
   - 需要保留按插件启停、停用即卸载工具与槽位 → 保留契约壳（路线 1 / 2）比另造一套功能开关更省心。
   - 核心功能（如 `bots`/`subagents`/`browser`）本质上就是产品标配能力、不需要当插件开关 → 才具备考虑路线 3 的前提。
3. **如果继续外置，是否愿意引入“随包预装官方外置插件”机制？**
   - 愿意 → `usage`、`image`、`session-status-cards` 可干净外置走 `mygo-tsx`（路线 2），且建议先完成 [`plugin-tsx-toolchain-todo.md`](plugin-tsx-toolchain-todo.md) 中的 P0 工具链项。
   - 不愿意维护预装/升级链路 → 维持现行 11 个留仓边界，执行路线 1 止血即可。
