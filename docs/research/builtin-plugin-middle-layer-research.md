# 内置插件「五层中间路线」现状复盘与去留调研

> **文档定位**：面向团队讨论与架构拍板的专题调研。复盘自 `v2.8`–`v2.11` 多批次插件外置收官后，Plume 主仓剩余 **11 个内置插件 / 10 个 `pluginviews` / 21 项静态绑定** 的真实形态，重点剖析仍处于「五层中间路线」的 `web/browser`、`web/preview` 以及新晋顶格重包 `collab/bots`，给出可选方案对比与待拍板议题。  
> **关联文档**：现行架构总览见 [`ARCHITECTURE.md`](../../ARCHITECTURE.md)；长期演进路线图见 [`architecture-evolution-roadmap.md`](architecture-evolution-roadmap.md)；原生 UI 技术调研见 [`plugin-native-ui-research.md`](plugin-native-ui-research.md)；插件边界规范见 [`spec/domain/plugin-system.md`](../../spec/domain/plugin-system.md)。  
> **统计基准**：基于当前仓库手写生产 Go 代码（不含 `*_test.go` 与机器生成的 `catalog_gen.go`），含工作区当前未提交改动快照。

---

## 一、调研结论速览（TL;DR）

1. **原批判中的「五层怪物路线」已解决一半，且外置 TSX 路径被实战跑通**
   - 原点名的 5 个最重标杆中，**`SSH`、`Pull Requests` 与 `Image` 独立画廊页已彻底物理剥离出本体**，连同 `review`、`scheduled`、`hooks`、`lsp`、`symbols`、`skinstudio`、`trace` 一并迁出至官方市场 `plume-plugins` 并完成 `mygo-tsx` 化演进。
   - 原 `internal/app/state/extensions/views` 已永久退役并迁出为独立域 `internal/app/pluginviews/`；`capext`、`pluginsurface`、`sessionctl`/`turnctl` 装配与 `pkg/pluginapi` 均已完成大幅瘦身（原 `views_device_ssh*.go`、`views_device.go` 全部清零）。
2. **但「五层中间路线」并未终结，当前集中暴露在两处**
   - **存量硬骨头（`web/browser` & `web/preview`）**：仍是全仓唯二使用原生 `mygo.WebView` 的内置插件，也是 `pkg/pluginapi` 里**仅剩的 2 个单插件垂直契约文件**（`views_device_browser.go` 589 行 + `views_device_web.go` 614 行 = **1,203 行**）的唯一来源。改动一个浏览器交互，依然需要同步穿透 **6 个物理层**（实证见第三节）。
   - **增量反潮信号（`collab/bots`）**：在 `tsxhost` 已支持 `page` 与 `page_sidebar` 且已扛起 SSH / PR / Gallery 的背景下，新功能「拍档」仍沿用旧模式落入 `builtin/collab/bots`（**20/20 文件，7,026 行**）+ `pluginviews/collab/bots`（**20/20 文件，7,766 行**），合计 **14,792 行**、双双顶死单包文件上限。
3. **当前核心矛盾已经从“能不能外置”转变为“留仓模块到底该怎么定性”**
   - 剩余留仓的 11 个内置插件 + 10 个 `pluginviews` 合计仍占 **~9.8 万行**手写生产代码（全仓手写 Go 生产代码约 65.95 万行）。如果不明确 **`internal/app/pluginviews` 是“只减不增的历史过渡区”还是“长期常驻区”**，以及**确定长期留仓的模块是否还要继续支付“同进程 JSON 序列化 + 两端镜像 DTO”的维持税**，五层穿透与双胞胎膨胀还会反复出现。

---

## 二、全量基线盘点：剩余 11 个内置插件与 10 个 `pluginviews`

按底层依赖形态与维护特征，当前留仓的 11 个内置插件明显分化为 **3 类**：

| 分类 | 模块 | `builtin` 规模 | `pluginviews` 规模 | 原生 WebView | 独占 `pkg/pluginapi` 文件 | 声明的核心槽位 | 关键耦合与镜像特征 |
| :--- | :--- | :---: | :---: | :---: | :---: | :--- | :--- |
| **Type I：重宿主 WebView 六层链路** | `web/browser` | 13f / 5,176L | **20f / 8,729L** | 是 | `views_device_browser.go`（589L） | `panel`, `native_settings`, `link_opener`, `start_pane_item` | 真业务在 `desktop/bridge/web` + `pluginops/web` + `capext/webhost`；`browserdata/helpers.go`（523L）与 `builtin/.../policy.go`（650L）双份并存；`pluginviews` 顶死 20/20 |
| **Type I：重宿主 WebView 六层链路** | `web/preview` | 6f / 2,553L | 8f / 2,636L | 是 | `views_device_web.go`（614L） | `panel`, `tool_card`, `start_pane_item` | 与 `browser` 共享 `desktop/bridge/web`、`pluginops/web` 及联合状态 `WebSurfaceStateResponse` |
| **Type II：零私有契约但重型双胞胎** | `collab/bots` | **20f / 7,026L** | **20f / 7,766L** | 否 | 无 | `page`, `page_sidebar` | 双双顶死 20/20 文件（共 14,792L）；只用通用能力与 `NativeHost` + `AvatarHost`；视图侧维护 24 个私有 RPC/Topic 魔法串与全套镜像 JSON DTO |
| **Type II：零私有契约但重型双胞胎** | `collab/subagents` | 18f / 8,407L | 17f / 7,863L | 否 | 无 | `panel`, `tool_card`, `agent_delivery`, `native_settings`, `mentions`, `environment_section`, `start_pane_item` | 合计 16,270L；深度嵌入主对话流与协作交付；`builtin/.../report.go`（327L）与 `pluginviews/.../panel_messages.go`（639L）双份镜像报告解析器 |
| **Type II：零私有契约但重型双胞胎** | `collab/sidechat` | 19f / 7,672L | 11f / 3,685L | 否 | 无 | `panel`, `tool_card`, `native_settings`, `queue_action`, `quote_action`, `start_pane_item` | 合计 11,357L；紧嵌主对话引用/队列交互；`builtin` 逼近 20/20 上限 |
| **Type II：零私有契约但重型双胞胎** | `collab/spawnsession` | 16f / 6,181L | 12f / 3,668L | 否 | 无 | `request_card`, `tool_card`, `composer_above`, `environment_section`, `general_settings`, `native_settings` | 合计 9,849L；两端镜像维护流式残缺 JSON 解析与 5+ DTO（`state.go` 553L ↔ `types.go` 555L） |
| **Type III：轻体量开箱基础能力** | `ops/usage` | 9f / 1,887L | 10f / 3,552L | 否 | 无（仅用通用 `CapUsageScan`） | `settings` | 路线图已定保留主仓；两端镜像 14 个统计 DTO（`types.go` 239L ↔ `dto.go` 449L） |
| **Type III：轻体量开箱基础能力** | `ops/image` | 7f / 2,043L | 7f / 2,291L | 否 | 无（已迁通用 `media.rw`） | `tool_card`, `tool_line` | 画廊已外置为 `com.plumeai.gallery`，本体瘦身为 `onDemand` 对话内生图卡 |
| **Type III：轻体量开箱基础能力** | `vcs/worktree` | 8f / 2,201L | 7f / 2,493L | 否 | 无（`CapWorktree` 跨 2 插件复用） | `composer_chip`, `native_settings`, `delete_note` | 紧嵌输入框与会话删除提示，体量克制 |
| **Type III：轻体量开箱基础能力** | `collab/sessions` | 8f / 2,364L | 3f / 759L | 否 | 无 | `tool_card`, `native_settings` | 轻量跨会话通信回执卡片 |
| **Type III：轻体量开箱基础能力** | `ops/sessioncards` | 4f / 1,040L | 0 | 否 | 无 | `session_mark`, `native_settings` | 纯声明式轻槽位标杆，无原生视图包 |

> 另注：`internal/plugin/builtin/documents`（20f / 7,755L）为纯后端文档提取工具库，不消费 `pkg/pluginsdk`，不在上述 11 个插件计数内。  
> 契约层现状：`pkg/pluginapi` 共 17 个生产文件 / 8,360 行，其中 `views_device_browser.go`（589L）与 `views_device_web.go`（614L）合计占 **14.4%**，为当前仅剩的单插件垂直设备契约文件。

---

## 三、两大焦点深度解剖

### 焦点 A：`web/browser` & `web/preview` — 为什么仍在支付六层穿透税？

#### 1. 真实数据流与物理分层
一条完整的浏览器交互（例如地址栏导航、权限/安全提示、元素检视或设置更新），当前需要穿过 **6 个分散目录**：

```text
internal/app/pluginviews/web/browser/     (20/20 文件, 8,729L)   原生工具栏/起始页/安全弹窗 UI
        │  经 StartPageDeps + 10+ 魔法主题/RPC 串
        ▼
internal/app/shell/pluginops/web/         (14 文件, 5,594L)      壳层面板控制器/生命周期/事件桥
        │  经 InMemoryTransport JSON-RPC
        ▼
internal/plugin/builtin/web/browser/      (13 文件, 5,176L)      中间插件：策略校验、工具注册、转发 RPC
        │  经 pkg/pluginapi/views_device_browser.go (589L)
        ▼
internal/plugin/runtime/capext/webhost/   (2 文件, 480L)         能力路由封装
        │
        ▼
internal/app/desktop/bridge/web/          (20 文件*, ~1.2万L)    真正的 WebView 驱动、五元组租约、标签页与搜索池
        ▲
        └── 旁路共享：internal/app/state/extensions/browserdata/ (helpers.go 523L / startpage.go)
```

#### 2. 现场实证：当前工作区一次浏览器改动触及的真实波及面
当前工作区围绕浏览器安全提示与面板交互的 **50 个未提交改动文件**，正好完整复现了六层穿透的日常维护税：
- `internal/app/desktop/bridge/web/`（改 10 文件 + 新增 `browser_security_prompts.go`、`browser_surfaces.go`）
- `pkg/pluginapi/views_device_browser.go`（同步扩公共契约字段）
- `internal/plugin/builtin/web/browser/`（改 7 文件，`policy.go` 触及 650 行硬顶）
- `internal/app/shell/pluginops/web/`（改 9 文件）
- `internal/app/pluginviews/web/browser/`（改 4 文件 + 新增 `security_prompts.go`，直撞 **20/20** 文件硬顶）
- `internal/app/state/extensions/browserdata/`（改 2 文件）
- 再叠加 `panel/frame`、`desktop/windows`、`shell/plugin_slots_wire.go`、`state/extensions/plugins` 与多语文件。

#### 3. 为什么 `browser` / `preview` 比 `SSH` / `PR` / `Gallery` 难外置得多？
- **强绑定原生 `mygo.WebView` 与五元组租约**：标签页句柄生命周期、弹出窗口接管、主窗/副窗跨窗 `MountSeq` 移交、无头后台搜索抓取池、以及 `plume-preview://` / `plume-local://` 协议沙箱深度缠绕在桌面窗口与面板控制器中。
- **重宿主安全边界与系统集成**：Chrome Profile 发现与 macOS 完全磁盘访问（FDA）引导、`chromesync` Cookie 同步、拦截外链导航（`link_opener`）均由宿主权威裁决。
- **双份同步摩擦未根除**：`state/extensions/browserdata/helpers.go`（523L）与 `builtin/web/browser/policy.go`（650L）仍各自维护一份搜索引擎/规范化辅助逻辑；`pluginviews/web/browser/deps.go`（531L）内手写 15+ 个常量与注释明写“与 `bridge/web` / `browserdata` 保持 1:1 一致”。

---

### 焦点 B：`collab/bots`（拍档）— 为什么新功能又走回了双胞胎老路？

核查 `internal/app/pluginviews/collab/bots/deps.go`、`internal/app/shell/wire_builtin_views.go` 与 `internal/plugin/builtin/collab/bots/` 后，得到以下一手事实：

1. **它并不依赖任何单插件私有 `pkg/pluginapi` 契约，也不使用 WebView**：
   - 后端仅消费 7 项通用能力：`CapModelComplete`、`CapSessionsSubsession`、`CapSessionsWrite`、`CapStoreRead`、`CapStoreWrite`、`CapToolsSync`、`CapUIPublish`。
   - 界面只挂载了 2 个槽位：`UISlotPage`（主页）与 `UISlotPageSidebar`（左栏）——**这两个槽位目前均已在 `tsxhost` 的 10 类支持清单内**（且 `com.plumeai.ssh`、`com.plumeai.pull-requests` 已实战验证 `page` + `page_sidebar` + `PlumeChatPane`）。
2. **它留在 `pluginviews` 的真实原因（事实 + 推断）**：
   - **已验证依赖**：在 `wire_builtin_views.go:108-118` 中，`bots` 视图注入的依赖只有 `pluginsurface.NativeHost`（内嵌聊天窗格、模型菜单、会话元信息等）和 `AvatarHost`（内置动物头像位图与本地化名）。
   - **推断原因**：① 拍档处于高速高频迭代期，用 Go 原生 `pluginviews` 复用主对话区组件/交互手感、避免反复改 TSX 桥接原语的开发效率短期更高；② 群聊多成员编排、原地撤回、动态项目确认通知、技能草稿审批等高密度定制 UI 尚未沉淀到 `tsxhost` 原语中。
3. **当前已显现的维护代价**：
   - `builtin/collab/bots`（**20/20 文件，7,026 行**）与 `pluginviews/collab/bots`（**20/20 文件，7,766 行**）均已触及 20 文件硬天花板；
   - `pluginviews/collab/bots/deps.go` 内手写维护了 **24 个私有 RPC/Topic 魔法字符串**与整套镜像 JSON DTO（`botRecord`、`botPatch`、`groupRecord`、`groupMember` 等），每次改字段需双边人工对齐；
   - 正如 `architecture-evolution-roadmap.md` 第 2.1 节已指出的，拍档群聊与主对话区存在大量相近交互（消息渲染、流式吸底、工具/审批卡、操作栏），容易出现同一交互需改两处的同步成本。

---

## 四、可选演进方案对比（供团队讨论拍板）

建议把决策拆成 **两条相互解耦的讨论轴**，避免混为一谈导致全盘僵局：

### 轴 1：`web/browser` & `web/preview` 怎么处理？（唯一仍污染 `pkg/pluginapi` 的两块）

| 方案 | 核心做法 | 收益 | 代价与风险 | 适用前提 |
| :--- | :--- | :--- | :--- | :--- |
| **方案 A1：退回主程序原生能力（推荐优先评估）** | 承认内嵌浏览器与网页预览是桌面工作台基础能力（与 `panel/terminal`、`panel/files`、`panel/git` 同级）：取消中间 `builtin/web/{browser,preview}` JSON 转发层，将工具定义与面板视图改为强类型内部 Go 接口直连 `desktop/bridge/web`；同步从 `pkg/pluginapi` 清零 `views_device_browser.go` 与 `views_device_web.go`（1,203 行），消除 `browserdata`/`policy.go` 双份代码 | ① 6 层穿透立刻降为 **2–3 层**；② `pkg/pluginapi` 单插件私有契约彻底 **归零（0%）**；③ 删掉数千行同进程 JSON 翻译、桥接 DTO 与双份策略代码；④ 解除 `pluginviews/web/browser` 20/20 贴顶压力 | ① 放弃“把内置浏览器/预览原样拆到外部插件市场”的可能性；② 浏览器/预览热启停改为原生偏好开关而非插件目录项（产品侧需确认是否接受） | 团队判断未来不会有第三方通过 `views_device_browser` 替代内置浏览器，且优先降低浏览器高频迭代维护税 |
| **方案 A2：抽象通用 `webview` 原语走外置 TSX** | 在宿主沉淀通用受控 `PlumeWebView` / `web.surface` 能力与 TSX 桥接，将 `browser` 与 `preview` 像 `SSH`/`PR`/`Gallery` 一样彻底外置到 `plume-plugins` | ① 保持“一切非核心皆外置插件”架构纯洁度；② 外部插件也能用原生受控 WebView 能力 | ① **工程投入极大**：需把五元组租约、弹出窗同步、Chrome Cookie 同步、安全提示弹窗、搜索池与外链路由全部抽象成稳定跨进程协议；② `pkg/pluginapi` 可能反而被迫长期承载更复杂的浏览器控制协议 | 团队有明确规划需要对外开放受控原生 WebView 浏览器能力给多个外部插件复用 |
| **方案 A3：冻结现状，局部止血** | 保留现有六层形态，仅合并 `browserdata` 与 `policy.go` 重复逻辑（收口单一事实源），并拆出 `desktop/bridge/web/search` 等子包缓解 20/20 压力 | 改动最小、短期零回归风险 | 六层穿透与 `pkg/pluginapi` 1,203 行单插件专属契约长期存在，后续每次改浏览器功能仍需同步改 5–6 层 | 短期无精力动浏览器架构，但需接受持续维护税 |

---

### 轴 2：`collab/bots` 与其余 Type II / III 内置插件怎么定性？

核心问题是：**`internal/app/pluginviews/` 的长期定位是什么？**

| 方案 | 核心做法 | 收益 | 代价与风险 |
| :--- | :--- | :--- | :--- |
| **方案 B1：明确「原生核心 vs 外部 TSX」两极分家，冻结 `pluginviews` 增量（推荐）** | ① **硬规则**：`internal/app/pluginviews/` 定性为只减不增区，**禁止任何全新功能再进 `pluginviews`**（新扩展一律走外置 `mygo-tsx`，新核心一律走原生业务域）；<br>② 对 **`collab/bots`**：先决定它是“产品核心主能力”（若是，则逐步去除同进程 JSON 转发与双份 DTO，并与主对话区深度复用组件），还是“独立场景插件”（若是，则补齐 `tsxhost` 缺失原语后像 SSH/PR 一样外置，释放 1.48 万行主仓代码）；<br>③ 对 **`subagents`/`sidechat`/`spawnsession`/`usage`/`image`/`worktree`**：若确认为长期留仓核心能力，优先通过共享内部纯协议包或契约单测消除双份 DTO/解析器漂移，不再盲目追求全部外置 | ① 彻底回答“加一个新功能往哪加”，堵死老路复发；② `bots` 20/20 顶死问题获得根本解法；③ 不对稳定的 `subagents`/`sidechat` 做无收益大搬家 | 若把 `bots` 转外置，需补若干 `tsxhost` 群聊交互原语；若把 `bots` 或 `subagents` 转原生强类型，需放弃其“零 `internal/` 依赖独立二进制”属性 |
| **方案 B2：全员走向外置 TSX（仅留极薄核心对话）** | 将 `bots`、`usage`、甚至 `subagents`/`sidechat` 排期分批迁入 `plume-plugins`，最终让 `internal/app/pluginviews` 与 `internal/plugin/builtin` 整体归零 | 主仓极致纤薄，代码体量可再降 8–10 万行，所有扩展彻底同构 | `subagents`/`sidechat`/`spawnsession`/`worktree` 紧嵌主对话流微槽位（`composer_above`、`composer_chip`、`queue_action`、`quote_action`、`agent_delivery`），强行外置需把大量高频微槽位暴露给 `tsxhost` 并承受跨进程 RPC 延迟与联调复杂度，得不偿失 |
| **方案 B3：接受「纯契约内置 + `pluginviews`」为长期合法形态** | 保留 `builtin/*` + `pluginviews/*` 架构不变，仅允许按子域拆包（打破 `bots`/`browser` 20/20 贴顶）并增加跨端 DTO/RPC 契约对齐单测 | 不颠覆既有 `check_builtin_views.py` 体系 | 同进程双份 DTO、魔法 RPC 串与两端手工对齐将永久成为 Plume 的常态研发成本 |

---

## 五、建议团队讨论的 5 个决策问题（可直接逐条拍板）

为了避免讨论发散，建议下次评审直接按顺序拍板以下 5 个问题：

1. **`pkg/pluginapi` 要不要追求「0% 单插件私有契约」？**
   - 目前离 0% 只差最后 2 个文件（`views_device_browser.go` + `views_device_web.go`，1,203 行）。如果不打算给第三方开放内置浏览器控制协议，是否同意以“清零最后 2 个单插件契约文件”为目标？
2. **`web/browser` 和 `web/preview` 选方案 A1（退回原生能力，6 层变 2–3 层）、A2（抽象通用 WebView 走外置 TSX），还是 A3（暂不动）？**
   - 需要产品侧同时确认：浏览器与网页预览是否必须保留在「插件管理页」里作为可卸载/可热启停插件展示，还是普通功能开关即可？
3. **`internal/app/pluginviews/` 的准入红线怎么定？**
   - 是否立下硬约束：**自本次决议起，不再允许新增任何第 11 个 `pluginviews` 包**——新独立功能一律走 `mygo-tsx` 外置插件，新核心主链路一律走原生垂直域？
4. **`collab/bots`（拍档，双双顶死 20/20 文件）的产品定位是什么？**
   - 它是 Plume 未来核心卖点（与主对话同等地位，应作为原生核心能力与主对话共享组件、摆脱双份 DTO 和 20/20 限制），还是一个可插拔的独立插件形态（应作为下一批 `tsxhost` 外置标杆迁出本体）？
5. **明确长期留在主仓的协作/基础模块（`subagents`、`sidechat`、`spawnsession`、`usage`、`image`、`worktree`），是否保留“零 `internal/` 依赖的纯契约内置形态”？**
   - 保留它换来的是“后端与主仓编译解耦 + 随时可拷贝外置的期权”；代价是长期维持双份 DTO/解析器与同进程 JSON 往返。团队更看重“外置期权”，还是更看重“单一 Go 类型 + 低日常维护成本”？

---

## 附：当前量化对照（5 天前 vs 今日）

| 观测维度 | 5 天前基线 | 今日现状 | 变化说明 |
| :--- | :---: | :---: | :--- |
| 手写 Go 生产代码总规模 | ~66.6 万行 | ~65.95 万行 | 迁出 SSH/PR/Gallery/Hooks/LSP/Review/Scheduled/Trace 的减量，基本被 `tsxhost` + `collab/bots` + `browser` 增量抵消 |
| 内置纯契约插件数 | 14 个 | **11 个** | 迁出 `ssh`、`pull-requests`、`review`、`scheduled`；新增 `bots` |
| 主仓原生视图包 / 绑定数 | 13 包 / 27 项（藏于 `state/extensions/views`） | **10 包 / 21 项**（独立为 `internal/app/pluginviews`） | 迁出 `state/` 并清退 4 个重视图包与独立画廊页，新增 `bots`（2 绑定） |
| `pkg/pluginapi` 单插件垂直契约文件 | 5 个（~2,631 行，~36%） | **2 个**（1,203 行，~14.4%） | 已清零 SSH、`DiffWorkspace`、`MediaGallery`、`Scheduled`；仅剩 `browser` 与 `preview` |
| 20/20 顶格重包（插件链路相关） | `capext`、`pluginapi`、`bridge/web`、`pluginsurface` 等 | `pluginviews/web/browser`（20/20）、`builtin/collab/bots`（20/20）、`pluginviews/collab/bots`（20/20）、`bridge/web`（20/20*） | 旧贴顶包大部分已拆松，但 `browser` 与新 `bots` 已顶死 20/20 |

*\*注：`internal/app/desktop/bridge/web` 在工作区新增 2 个未提交文件后触及 20/20（提交前为 18/20）。*
