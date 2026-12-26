# Plume 后续架构演进路线图（按需演进与插件外置主线）

> **文档定位**：本文件记录 Phase 1–3 与 P0/P1/P2 架构治理收官后的长期按需演进主线，供后续迭代查阅与排期。集中式底座重构阶段已经结束，**后续不再以“清理架构债”为由发起全仓重构，而是由真实业务与插件外置迁移驱动按需演进**。  
> **关联文档**：现行分层与新增功能速查表见 [`ARCHITECTURE.md`](../../ARCHITECTURE.md)；原生插件 UI 技术调研见 [`plugin-native-ui-research.md`](plugin-native-ui-research.md)；日常评审与硬红线见 [`spec/loop.md`](../../spec/loop.md) 与 [`spec/domain/plugin-system.md`](../../spec/domain/plugin-system.md)。

---

## 0. 已收官的底座基线（无需返工）

以下结构性问题已在既有提交中完成治理并纳入 CI 防回潮门禁，后续保持不回退即可：

- **Phase 2（`141600dd`）**：原生内置视图整体迁出 `internal/app/state/` 独立为 `internal/app/pluginviews/`；零 UI 规则求值器（`reply_transform` / `toolline`）从 L2 `pluginsurface` 迁回 L1 `internal/plugin/runtime/rules/`；`capext` 拆松出 `media` / `webhost` / `worktree` 等子包；`desktop/bridge/web` 拆出单向子包 `chromesync/`；已退役路径全部写入 `scripts/ci/lib/check_package_layout.py` 永久防回潮。
- **Phase 3（`1c63cbd4`）**：`sessionctl` / `turnctl` 消除多阶段散写，收口至 `internal/app/shell/wire.go` 的 `wireControllerDeps()` 单点装配；抽出 `internal/app/state/workflow.SessionActions` 与 `internal/app/shell/app_actions.go`；清零 `panel/frame/entry.go` 死参数与冗余双轨回调，补齐 CI AST Rule 4 追踪盲区。
- **P0 / P1 / P2 专项治理（`9a622f8a`）**：建立 `pkg/pluginapi.SupportsUISlotPresentation` 唯一呈现契约并打通初始 TSX 9 类槽位挂载与对话流卡片离屏卸载；拆出 `internal/plugin/runtime/capext/subsessions/` 并统一 `Launch` / `Start` 单一 `LaunchPolicy`；收紧 `pluginsurface.NativeHost` 边界；加固 `internal/plugin/runtime` 确定性并发关停与 5 项 `-race` 合同测试；清零 `pluginsurface` 硬编码中文并补齐 `ARCHITECTURE.md` 新增功能速查表。
- **内置 SSH 彻底剥离与 TSX 跨插件原语沉淀（`ade2653a` / `833a0ab5`）**：将原内置 `plume.ssh` 全量迁出至官方市场插件 `com.plumeai.ssh`，物理清退 `internal/plugin/builtin/ops/ssh`、`internal/plugin/runtime/capext/sshhost`、`internal/app/pluginviews/ops/ssh`、`internal/app/shell/pluginops/ssh`、`pkg/pluginapi/views_device_ssh*.go`、`CapSSH` 及专属词条（零双轨、零旧保险库迁移壳）；同步沉淀 4 项跨插件通用原语（`page_sidebar` TSX 与受控文件/剪贴板交互、`PlumeChatPane` 与清单动态会话工具隔离、`human.request` 权威 `ToolName`/`Meta` 精准审批卡、`terminal.stream` 与 `PlumeTerminal`），拆分 `tsxhost/{basic,embedded,form,interaction,media}`，并将 CI 门禁基线收紧至 13 内置插件 / 26 视图绑定 / 12 视图包 / 4 `pluginops` 叶子 / 15 条 Shell 同域边。
- **上游 MyGo 主线对齐与多批次外置收官（`v2.8`–`v2.11`）**：`go.mod` 已切回上游正式发布的 `github.com/egoist/mygo v1.0.0-beta.15`（无 `kittors/mygo` 本地/fork `replace`）；主仓已完成 `scheduled`（`v2.8`）、`ssh`（`v2.8`）、`trace` 与 `diagnostics.db`（`v2.9`）、`code-index`（原符号索引 + LSP + 托管 `noderuntime`，`v2.10`）、`hooks`（9 生命周期事件脚本钩子，`v2.10`）、`review`（多路 `/review` 代码审阅与 `review_brief` 原生 TSX 工具卡片）、`pull-requests`（GitHub / GitLab / Gitee / Gitea 四平台 PR 审查工作台，含 `DiffWorkspace*` 私有契约、`SecHosting`、`net.fetch` 动态域名后门清零及 `<PlumeDiff>` 原生 TSX 组件沉淀）以及**媒体画廊解耦外置（`v2.11`）**的物理剥离——`sessions.db` 升至 **v8** 建立中立媒体元数据表 `media_assets`（含可扩展 `extra_json`）与血缘表 `media_lineage`，`pkg/pluginapi` 升至 **`v2.11`** 并清退 `views_device.go` / `MediaGallery*` / `DispatchMediaGalleryRPC`，沉淀 `media.rw/{upsert_asset,query_assets,lineage,delete_asset}`、`files.export/reveal`、`HostActionOpenSession`/`DraftInSession`/`Send` 媒体附件投递与 TSX 通用媒体桥接（`PlumeImageRef` `media://` 缩略图与 `PlumeHost.annotateMedia`），主仓移除 V17 `plume.image/page/gallery`、开始页摘要卡、私有 KV 索引、旧 `image-gallery/index.json` 启动种子与 `SidebarShortcutGallery`（内置原生绑定收紧至 **21** 项，本体 `plume.image` 切 `onDemand` 专注对话内简约生图与 V18 `image-card`）；官方插件市场 `plume-plugins` 已同步完成 `daily-quote`、`skin-studio`、`scheduled`、`ssh`、`trace`、`code-index`、`hooks`、`review`、`pull-requests`、`gallery`（`com.plumeai.gallery`，`onDemand` 纯 Go + `mygo-tsx`）与 `screenshot` 的 `mygo-tsx` 化演进。
- **MyGo `v1.0.0-beta.16` 清旧重构与 `v2.13` 协议定型（`50ce8701b` / `9003d0ea4`）**：`go.mod` 升级至上游 `MyGo v1.0.0-beta.16`，`pkg/pluginapi` 与 `sessions.db` 演进至 **`v2.13`** 与 **Schema v9**（新增 `trace_events` 轻量遥测旁路、声明式 `roles` 与最小读/命名空间隔离 `model.context`）；彻底拆除历史 `UISignals`/`UIDomain` 粗粒度刷新总线、`activePopoverHost`、独立 `engines/backdrop/liquidglass` 包及 `theme.AnimatePoseOrInstant`/`anim.*Scroll*` 等过渡壳层；完成拍档群聊时间线虚拟化、常驻可复开弹窗统一 `DialogHost` 与三端 WebView `covers()` 遮挡收口、Win11 隐藏创建 + DComp 材质探测与皮肤底色融合、主线程窗外安全探针 `theme.TryCurrentUI()`，并将防回流规则沉淀为 25 条 AST 门禁（`P1–P27`）。

---

## 1. 主线一：以 `mygo-tsx` 驱动的「内置功能外置 + `pkg/pluginapi` 瘦身」（新版 Phase 4）

### 现状基线

- 主仓 `internal/app/pluginviews/` 当前承载 **10 个**内置原生视图子包、**21 项**静态原生绑定（原 `ops/ssh`、`collab/review`、`vcs/pullrequests` 与 `ops/image` 独立画廊页已迁至官方市场插件 `com.plumeai.ssh`、`com.plumeai.review`、`com.plumeai.pull-requests`、`com.plumeai.gallery`；主仓 `ops/image` 仅保留对话流生图卡片 `image-card`）。
- 独立契约模块 `pkg/pluginapi/` 当前为 **17/20** 生产文件（SSH、`DiffWorkspace*` 与 `MediaGallery*` 专属契约均已清退，原 `views_device.go` 已移除并由通用 `media_assets.go` 取代），剩余服务于单个内置功能的垂直设备/视图契约文件由 3 个降至 **2 个**：
  - `pkg/pluginapi/views_device_web.go` → 主要服务 `web/preview` 与合并状态
  - `pkg/pluginapi/views_device_browser.go` → 仅 `web/browser`

此前这类重功能无法真正外置，核心瓶颈在于外部插件不能编写原生 MyGo UI。随着 `mygo-tsx` 宿主（`internal/app/shell/pluginui/tsxhost/` 及 5 个子包）、10 类槽位契约（含 `page_sidebar`）以及多批次外置沉淀出的流式终端、内嵌聊天窗格、媒体资产/血缘底座与审批原语打通，重型功能外置路径已经过实战验证。

### 推进策略：逐个迁移倒逼底座成熟，严禁一次性大拆

建议按“宿主耦合从轻到重、视觉组件复用价值从高到低”的顺序逐个推进，而非停下业务统一掀翻：

1. **已完成外置闭环**：主仓已物理剥离 `scheduled`（`v2.8`）、`ssh`（`v2.8`，`ade2653a`）、`trace` 与 `diagnostics.db`（`v2.9`）、`code-index`（原符号索引 + LSP + 托管 `noderuntime`，`v2.10`）、`hooks`（9 生命周期事件脚本钩子，`v2.10`）、`review`（`com.plumeai.review`）、`pull-requests`（`com.plumeai.pull-requests`）与独立媒体画廊（`com.plumeai.gallery`，`v2.11`，本体 `plume.image` 瘦身为 `onDemand` 对话生图与 `image-card`）；并在 `plume-plugins` 完成 `daily-quote`、`skin-studio`、`scheduled`、`ssh`、`trace`、`code-index`、`hooks`、`review`、`pull-requests`、`gallery` 及 `screenshot` 的 `mygo-tsx` 化演进。
2. **保留在主仓 / 审慎评估（不强求外置）**：
   - **产品基础能力保留**：`ops/usage`（使用统计）与 `ops/image` 对话内简约生图（`image-card`）经评估确定留在主仓——前者查看 Token 消耗与费用属高频开箱需求、零 `pkg/pluginapi` 私有契约且外迁收益有限；后者提供零切换成本的对话配图与轻改图，通过通用 `media.rw` 资产底座与外置画廊（及未来多功能生图工作台插件）彻底解耦。
   - **强耦合模块审慎评估**：强绑定宿主 WebView 租约或深度耦合主对话/多代理编排的模块（如 `web/browser`、`web/preview`、`collab/bots`、`collab/subagents`）。如果外置后反而要在 `pkg/pluginapi` 长期维持大量单插件专属 RPC 与宿主镜像，**允许评估后长期留在主仓，不以“外置率 100%”作为目标**。

### 单功能迁出标准闭环（每迁完 1 个走完 5 步）

1. **沉淀通用组件**：盘点该功能在 `internal/app/pluginviews/` 中依赖的原生界面原语，**仅将具备跨 `≥ 2` 个插件复用价值的组件**沉淀至 `internal/app/shell/pluginui/tsxhost/` 与 L2 公共原语；单功能专属组件留在插件自身 TSX 代码中。
2. **独立外部运行验真**：将前后端迁出至独立插件仓库，通过 `presentation: "tsx"` 与通用 `pkg/pluginsdk` 能力独立运行，验证挂载、切语、热重载、离屏回收与断链恢复无回归。
3. **主仓同步做减法**：确认外部替代稳定后，同步清理主仓对应的 `internal/app/pluginviews/<group>/<name>`、`internal/plugin/builtin/<group>/<name>` 及 `internal/app/shell/wire_builtin_views.go` 静态绑定，避免主仓与市场长期双份维护。
4. **同步裁剪私有契约**：若该功能独享的 `pkg/pluginapi/views_device*.go` 类型与宿主桥接已无消费者（且未对第三方外部插件做出兼容承诺），同步清理出 `pkg/pluginapi`，让公共契约逐步收敛回真正的跨插件通用能力。
5. **门禁验收**：跑通 `make check-sdk`、`python3 scripts/ci/check_builtin_views.py`、`make check-fast` 与受影响包 `make race-changed`。

---

## 2. 主线二：由高频业务触发的「局部边界维护」（不预支，撞到再治）

不在没有真实需求时预先拆包或抽象，只针对以下 3 个现实热点按触发条件顺手治理：

### 2.1 `bots`（拍档）与主对话共用交互收口

- **现状**：`internal/app/pluginviews/collab/bots`（20/20 文件，7,766 行）与 `internal/plugin/builtin/collab/bots`（20/20 文件，7,026 行）均已达到单包文件上限，且是全仓变更最密集的业务区。
- **做法**：
  - 当主对话与拍档群聊的同一交互（消息正文/附件渲染、工具卡/审批展示、流式编辑/吸底滚动、消息操作栏）出现“同一改动需同步修两处”或发生行为分歧时，参照 `eb7f6f91`（抽出共用滚动区上下渐隐组件）沉淀到 L2 通用组件或共享原语。
  - 保留群聊独有语义（成员归属、消息合并、项目关联与原地撤回），不为统一而强行合并。
  - 严守 `internal/ui/engines/pluginsurface/view.go` 中 `NativeHost` 准入红线，拍档专属能力落入 `internal/app/pluginviews/collab/bots` 自身 `Deps`。

### 2.2 贴顶重包撞墙时的最小单向拆分

当前需要留意文件余量的重点包：

| 包路径 | 当前生产文件数 | 触发拆分时的优先切口 |
| :--- | :---: | :--- |
| `internal/app/desktop/bridge/web` | 18/20（已含 `browser_tabs_store.go`） | 优先拆出独立性最高的 `search/`（搜索策略、结果解析与后台抓取），其次再评估 `preview/`；保留 `Service` 统一的 WebView 生命周期与租约撤销，不为拆包制造循环依赖壳。 |
| `internal/plugin/runtime/capext` | 16/20（根包仍有 4 个 `≥ 600` 行文件） | 仅当后续大幅修改同伴会话协议或来信账本时，再独立拆出 `capext/peer/` 并清理 `helpers.go` 中剩余同伴回执逻辑。 |
| `internal/ui/engines/pluginsurface` | 19/20（另含 `widgets/` 5 文件） | 仅当新增渲染节点撞顶时，优先把独立重控件继续下沉至 `widgets/`，不横向硬拆渲染核心。 |

### 2.3 新增通用宿主能力的准入闸门

未来面对外部插件新场景（如受控网络/联机能力、双模型编排模式、新原生设备能力等），进入 `pkg/pluginapi` 或宿主核心层前须同时过三条门槛：

1. **通用复用门槛**：具备跨 `≥ 2` 个不同插件的真实复用价值；单插件业务数据与专属交互留在插件自身业务与 `ui.rpc`，禁止污染 `pkg/pluginapi` / `pkg/uischema` 或借无关字段（如 `DraftText`）偷渡载荷。
2. **单一事实源门槛**：权限、安全路径、策略规整与呈现矩阵只维护一份权威定义，禁止跨网关/协调器/视图复制同一规则。
3. **生命周期与并发契约门槛**：新宿主能力须明确线程归属、取消上下文（`ctx`）与退出排空屏障，并配零 `time.Sleep` 的 `-race` 行为契约测试。

---

## 3. 决策标尺：何时动手 vs 明确不再做的事

### 仅在命中以下 3 条硬信号之一时启动架构改动

1. **同一条业务规则被迫在 `≥ 2` 处反复补修**（或线上已出现双路径行为分歧）。
2. **契约声明与宿主实际实现出现分歧**（清单放行但宿主漏接，或校验口径前后矛盾）。
3. **实际推进某个内置功能外置迁移，或新需求真实撞上 20 文件 / 650 行硬上限**。

### 明确封箱、不再折腾的清单（沿用 Phase 2/3 收官共识）

- 不为追求接口形式感新造 `PanelActions` / `DesktopActions`，也不将仅消费 1–2 个动作的 `Host` 强行迁入 `SessionActions`（单点编排已由 `internal/app/shell/app_actions.go` 兜底）。
- 不新增“包文件数 `≥ 18` 且平均行数 `> 500`”或“`helpers.go > 350` 行”类 CI 软告警，避免反向诱导机械拆文件与改名。
- 不在无真实业务驱动下预先拆散 `desktop/bridge/web` 中共享 `Service` 租约的 `preview` 与 `browser` 生命周期。
- 日常迭代中若发现零星旧债（如测试跳过的并行冲突项），统一在合入/推送前的集中 `make check && make merge-parity` 闭环核验，不单独停下业务开清债冲刺。
