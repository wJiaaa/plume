# 需求 #012 项目架构、重复实现封装与可维护性验收

创建于 `2026-12-10 09:54`，建议优先级 **P1**。六域全仓盘点、首批 E1 至 E3 迁移、条件候选 E4 契约裁决及全项目 E5 至 E17 迁移均已完成并经独立 Swarm 成员逐批通过 A1 至 A8 复核（覆盖率 **`16 / 17 = 94.1% > 50%`**），工程验收通过（基于 `HEAD=1b669a75` 当前工作区完整差异，未提交/未推送）；真实 Windows 运行时重试（E1/E5）与 Windows Job Object 进程树（E18）待在 Windows 宿主补验，用户人工验收待确认。

需求来源为 12 月 10 日提出的全项目封装治理。目标是让同一条产品规则有一个维护位置，修改它时，各入口经同一实现得到结果。独立变化的权限、数据所有权和交互仍由对应模块决定。已有 [#009 可读性门禁](009-20261210-0030-anti-line-cramming-clean-abstraction-and-lint.md) 管文件规模和压行，[#011 技术栈收口](011-20261210-0942-mygo10-cleanup-zero-compat-plan.md) 管 MyGo 绑定和历史兼容。本需求以一次规则变更要改多少处、能否从正式入口验证为验收依据。

## 目录与模块如何划分

本次追加需求要求明确文件落点、模块职责、依赖方向、注释和可读性。执行时用本节和后文 A1 至 A8 复核 #012 每个实施批次，也用于 #011 中改变共享边界的批次。下表是定位源码的第一步。具体包间能否导入，以现行 `AGENTS.md` 和生产依赖矩阵为准。[工程规范](../../../AGENTS.md) · [原子分层决策](../../adr/0005-atomic-modular-architecture.md) · [生产依赖矩阵](../../../scripts/ci/lib/check_imports.py)

| 目录 | 这里拥有什么 | 哪些职责留给调用方或其他层 |
|---|---|---|
| 根入口、`resources/` | `main.go` 只启动 `shell.Run()`，`automation_e2e.go` 为测试构建桩。`resources/icon.png` 为安装图标。 | 业务和测试进相应包。运行期图像进 `internal/infra/assets`，正式包和 E2E 构建保持隔离。 |
| `internal/infra/` | `storage/` 管文件与持久化原语，`platform/` 管 OS 能力，`locales/` 管词条，`netguard/` 管网络边界。 | 基础设施接收路径、字节、地址等明确输入。会话类型、提供商身份、当前选择、界面通知分别由领域或应用所有。 |
| `internal/core/` | `llm/` 管模型与工具参数，`session/` 管会话存储契约，`agent/` 管执行、压缩与重复判定，其他规则归对应业务包。 | 领域规则可独立于窗口执行。数据校验、事务和一致性在拥有数据的模块保证，展示层负责把结果呈现给用户。 |
| `internal/plugin/`、`pkg/` | `plugin/host` 管宿主执行边界，`plugin/runtime` 做应用装配。独立模块 `pkg/{pluginapi,pluginsdk,uischema}` 面向外部消费者，`pkg/internal` 只供子模块内部使用。 | 应用层通过 `plugin/runtime` 接入宿主。插件授权、签名、沙箱拒绝语义保留在可信边界。SDK 只用标准库，保持 Go `1.22.0`、零 cgo、无 `replace` 或 `tool`。 |
| `internal/ui/` | `tokens` 放语义色、间距和动效规格；`atoms` 放基础控件及其纯几何；`molecules` 组合控件；`engines` 管渲染和编辑引擎。 | 高层可引用白名单内的下层，低层不得反引高层；同级也须核对具体导入边。组件接收窄数据和回调，业务模型、`*state.App` 和插件宿主留在外层。 |
| `internal/app/{chat,sidebar,panel,settings,desktop}` | 各域拥有自己的交互与页面状态。`panel/frame` 组合面板；单个面板负责自身展示和操作。 | 五个垂直域之间零横向导入。跨域意图由调用方的最小 `Host` 表达，由 shell 的 `wire*.go` 连接。可沿聊天模型菜单和设置的现有接线定位实现。[聊天接线](../../../internal/app/shell/wire_desktop_chat.go) · [设置与面板接线](../../../internal/app/shell/wire_domains.go) |
| `internal/app/state/`、`internal/app/shell/` | `state.App` 保存 UI 主线程状态，`state.Runtime` 承担并发协调；`state/kit` 容纳应用层通用展示。`shell` 负责启动、接线及生命周期。 | 领域计算回到领域包；页面独有的状态留在页面或其所有者。不得借全局可写字段、通用事件总线或全量 Host 绕过导入边界。[应用状态](../../../internal/app/state/app.go) · [运行时状态](../../../internal/app/state/agent_runtime.go) |

**文件落点的判定顺序。** 沿真实入口找到规则的读者、写者及触发它变化的需求。同包同职责先用私有函数或类型；同包两个可独立解释的职责可分成按业务命名的文件。跨包有共同契约时先复用现有所有者，列出引入的直接导入边。只有找不到合适的现有所有者，而且新包能说清所管规则、实际消费者和独立测试时，才建窄包。形式相似但一处按行数、一处按像素，或一处须持锁、一处属于窗口线程时，先固定差异，单独评估真正相同的部分。

**目录容量。** 本次基线中 `internal/{infra,core,app}` 各有 7 个直接子目录，`internal/infra/storage` 有 4 个。`internal/core/llm` 和 `internal/ui/atoms/layout` 各有 12 个手写生产文件。新增包时核对父目录扇出和当前包文件数，`doc.go` 也计入生产文件。现行红线是扇出 ≤ 7、单包 ≤ 12、单个手写生产文件 ≤ 650 行。ADR-0005 的 400 行为历史值。达到上限时先检查职责归属和现有入口，禁止靠压行、放宽基线、伪造生成头或机械拆成 `part2` 腾位置。

## 首批可以开工的三项

### E1 MCP 配置与 OAuth 凭据的私有文件原子替换

**现状。** `internal/core/agent/runtime/mcp/oauth/store.go:216` 与 `internal/core/agent/runtime/mcp/store/config_codec.go:346` 分别实现同一套私有写盘步骤。二者同目录排他建临时文件，写入并同步，关闭、校验权限后重命名，失败回收临时文件。Windows 的重命名次数和间隔也相同。四个生产入口是 OAuth `Store.Update`、`WriteConfigFile`、`WriteProjectServers` 和延迟会话集合保存。[OAuth 落盘](../../../internal/core/agent/runtime/mcp/oauth/store.go) · [配置写入](../../../internal/core/agent/runtime/mcp/store/config.go) · [延迟会话](../../../internal/core/agent/runtime/mcp/store/deferred.go)

**归属。** 新建 `internal/infra/storage/atomicfile/atomicfile_write.go`，提供一个接收目标路径和已编码字节、返回 `error` 的私有文件写入入口。包注释放在该主文件中，契约测试放同目录 `atomicfile_write_test.go`。目录创建、路径所有权、锁、配置未知字段保真、vault 加密和诊断由原调用方负责。迁移四个入口并删除两个局部实现。将新包及 `oauth → atomicfile`、`store → atomicfile` 两条边登记到 `ALLOWED_MATRIX`；新包本身仅依赖标准库。

**验收。** 实现数 `2 → 1`，四个入口均有读回用例。验证首写、覆盖、空内容、并发写不出现截断或拼接、权限受支持的平台维持 `0600`，写入或重命名失败时保留旧目标并回收临时文件。OAuth 仍能解密读回，配置未知字段仍在，延迟会话重开后仍可恢复。涉及 Windows 重试的结论由 Windows 实际运行记录支持。`internal/core/session/backup.go` 涉及 SQLite checkpoint，`internal/app/desktop/media/attachments_media.go:74` 对权限调整失败另有日志策略，两者保留独立语义。

### E2 工具参数用于比较时的 JSON 规范化

**现状。** `internal/core/agent/compaction/prune_rules.go:257` 和 `internal/core/agent/guard/repetition.go:280` 都将对象键递归排序、保留数组顺序、把空输入转换为 `{}`、把无效输入保留为裁边后的原文，分别返回字符串和字节。前者用于合并旧工具结果，后者参与精确调用指纹。两侧已共同依赖 `core/llm`。[剪枝规则](../../../internal/core/agent/compaction/prune_rules.go) · [重复调用](../../../internal/core/agent/guard/repetition.go)

**归属。** 在 `internal/core/llm/tool_args.go` 给“用于比较的工具参数”一个纯函数入口，结果直接供两侧使用。先用原输入输出验证标准库编解码是否足以复现规则。现有 `ParseToolArguments` 与 `ReplayToolArguments` 负责发送和回放，分页字段剔除、结果哈希、窗口保护、压缩策略仍在各自消费包。`core/llm` 已有 12 个生产文件，本项可落在已有职责文件内。[工具参数处理](../../../internal/core/llm/tool_args.go)

**验收。** 独立规范化实现数 `2 → 1`。固定样本覆盖对象键换序、嵌套键、数组换序、`null`、空串、无效 JSON、指数和超出 `float64` 精确整数范围的输入。用旧版实际结果冻结本次重构的比较字节；若要改变数字精度，单列指纹语义变更。通过 `PruneForCompaction` 证明保留最新的完整结果，通过 `RepetitionWatch.Record` 证明等价参数累积至同一指纹，并验证结果、错误状态或图片变化仍能区分调用。[剪枝回归](../../../internal/core/agent/compaction/prune_rules_test.go) · [重复判定回归](../../../internal/core/agent/guard/guard_test.go)

### E3 聊天模型菜单与共享模型选择器的虚拟列表几何

**现状。** `internal/app/chat/modelmenu/model_menu_cache.go:269` 和 `internal/app/state/kit/modelpicker/layout.go:270` 都用二分查找定位与视口相交的行，并在目标行超出视口时计算滚动偏移。聊天入口有收藏、分组和键盘接管，设置等入口允许跟随默认、显示已保存但不在目录的模型，列表最小高度和视口回退规则也不同。[聊天菜单](../../../internal/app/chat/modelmenu/model_menu_cache.go) · [共享选择器](../../../internal/app/state/kit/modelpicker/layout.go)

**归属。** 在 `internal/ui/atoms/layout/viewport/viewport_geometry.go` 新建只依赖标准库的叶子包，承载不等高有序行的可见区间 `[start,end)` 和单行滚入视口的目标偏移，配同目录 `viewport_geometry_test.go`。`native_scroll_math.go` 管原生滚动物理和窗口事件认领，而 `molecules/docgrid` 的同名计算适用固定行高、按行预加载。两个菜单需要按像素处理不同高度的行，纳入两者任一都会混入不同的变化原因。[滚动物理](../../../internal/ui/atoms/layout/native_scroll_math.go) · [固定行高网格](../../../internal/ui/molecules/docgrid/docgrid_virtual.go)

几何输入限于行数、按下标读取的行上下沿、视口、偏移和预加载距离。按下标读取已有行，保持二分查找，不为转换类型逐帧复制整表。两个消费者 `chat/modelmenu` 与 `state/kit/modelpicker` 分别直接依赖新叶子包，生产白名单只登记这两条新边及叶子包自身。行身份、最小视口、选中与悬停状态、筛选、分组、主题、信号读取和 `ScrollTo` 仍归入口。与 #011 修改同一文件时由同一负责人集成。

**验收。** 同一可见区间算法 `2 → 1`；上、下边恰好相接、空表、单行、折叠组、视口短于目标行、越界偏移及可见项无需滚动均有明确期望。两个实际入口分别验证键盘导航、搜索与收缩后的高亮、滚动定位；收藏和跟随默认/已保存模型分别保留。滚动复杂度维持二分定位加可见行渲染，长表同输入对照无整表逐帧拷贝。组件外观、快捷键、持久化模型 ID 沿用各入口原约定。[聊天菜单行](../../../internal/app/chat/modelmenu/model_menu_rows.go) · [选择器交互回归](../../../internal/app/state/kit/modelpicker/modelpicker_test.go)

## 哪些相似代码应当分开

MCP OAuth 和传输各有一份完全相同的同源判断，但 `internal/infra/netguard/netguard.go:280` 对主机名尾点、空主机和协议的处理与它们有差异，三个消费者的请求处置也不同。登记为 **E4，条件候选**。先对三条路径跑契约对照；只在满足所有调用方的同源判定且维持原凭据保护时收敛公共判定。OAuth 管凭据与安全拨号，传输层管重定向与 SSE 端点，L0 客户端管凭据剥离。出现策略冲突时保留各自的显式规则并登记，单独评审任何策略变更。[OAuth 判定](../../../internal/core/agent/runtime/mcp/oauth/url_guard.go) · [传输判定](../../../internal/core/agent/runtime/mcp/transport/http_redirect.go) · [网络底座](../../../internal/infra/netguard/netguard.go)

已使用同一组件的页面也可以各自持有业务逻辑。Git 丢弃文件和删除分支都调用 `overlay.ConfirmDialog`，其操作目标和确认后的动作不同。复用现有弹窗即可；将两种变更塞进同一个带动作枚举的执行器会把文件和分支生命周期绑在一起。`state.App` 的 UI 线程状态、`state.Runtime` 的并发状态及插件沙箱/授权判定同样各有所有者。[Git 两个确认入口](../../../internal/app/panel/git/panel_git_empty.go) · [分层与并发规范](../../../AGENTS.md)

## 首批迁移顺序、输入与预期结果

E1 和 E2 的生产文件互不依赖，可独立交付。E3 先固定两套菜单的旧版结果，再接入几何包；与 #011 T3 同时触及 `modelpicker` 时，以先集成的接口重新运行两个入口的回归。E4 先做契约对照，只有等价部分进入迁移。每批按“旧版样本 → 新入口与契约测试 → 所有消费者迁移 → 删除已替代定义 → 从生产入口复测”的顺序交付。

| 工作项 | 输入或操作 | 预期结果与取证位置 |
|---|---|---|
| E1 文件替换 | 在隔离目录首写、覆盖和写空内容。另用已知旧内容的目标制造替换失败。两个写者竞争同一目标时，分别写入可识别的完整内容。 | 成功后字节与输入一致，适用平台权限为 `0600`。替换失败返回错误、旧文件仍完整、同目录临时文件清理。并发最终值可以是任一完整版本。判断配置合并是否丢更新时，应在持有业务锁的原入口另验。 |
| E1 四个消费者 | 分别经 OAuth `Store.Update`、`WriteConfigFile`、`WriteProjectServers` 及 `DeferredSessions.Add/Delete` 写入，再重建各自的数据对象读回。 | 凭据加密回读且文件不含测试明文；用户级配置保留未知字段和插件段；项目级配置保留未识别的服务条目；延迟会话集合与最后一次已完成操作一致。Windows 上分别验证暂时无法替换后成功、持续失败后原目标可读。 |
| E2 比较相等 | 输入 `{"b":2,"a":1}` 和 `{"a":1,"b":2}`；再输入含相同嵌套对象、键顺序不同的样本。 | 第一组两侧的比较表示均为 `{"a":1,"b":2}`，嵌套组比较也相等。剪枝保留最新完整输出，重复调用计数累计；只有比较入口采用此表示，回放继续使用原契约。 |
| E2 必须区分或保留 | 依次比较 `[1,2]` 与 `[2,1]`、`null` 与空白、两侧有空格的无效 JSON；另对 `1`、`1.0`、`1e0` 和超过精确整数范围的相邻数字取旧版结果。 | 数组次序保留；`null` 仍为 `null`，空白得到 `{}`，无效输入只裁去首尾空白。数字保留旧版编码结果。结果文本、错误标记或图像变化分别由指纹消费者校验，不把这些因素下放到参数比较函数。 |
| E3 区间相接与空表 | 行的纵向范围依次为 `[0,20)`、`[20,50)`、`[50,80)`，扩展后的视口为 `[20,50)`。再测无行、视口仅与最后一行相交。 | 下标区间分别为 `[1,2)`、`[0,0)`、`[2,3)`。固定有效视口高度和预加载距离后，两端输入相同几何即得同一结果。标题行能占布局高度，键盘可达行仍由各入口计算。 |
| E3 滚动定位 | 视口高 30、当前偏移 10、内容高 100。目标行分别位于 `[12,20)`、`[2,9)`、`[45,55)`。 | 目标偏移分别为 10、2、25，均在 `[0,70]` 内。另用高于视口的行与折叠组核对旧版优先顺序。长表由同一组下标读取已有行做二分定位，记录分配或读取次数，验证滚动时没有随总行数增长的整表复制。 |
| E4 同源契约 | 对三处现有实现比较同主机大小写、显式或省略的默认端口、不同协议/主机/端口、尾部点、空主机和空协议。再走 OAuth、HTTP、SSE 和通用客户端各自的实际入口。 | 将每个输入的三列旧结果与新结果并排记录。保留各入口对跨源请求的现有拒绝或剥离行为，凭据不转交给其他来源。对无法同时保持的语义记“保留差异”及样本，可独立完成 E1 至 E3。 |

**回退边界。** E1 按四个消费者和写入原语整批回退，用同一份合成配置与测试凭据验证前后可读；E2 回退共享函数和两个调用方，再比较旧版指纹与剪枝结果；E3 回退两个菜单接线和几何包并重跑同一滚动用例。E4 若只完成对照，交付物是逐样本裁决；如实施，则回退规则与所有采用该规则的入口，并重跑各入口的凭据边界测试。各批均记录独立模块或运行平台未覆盖的部分。

## 全仓盘点与封装规则

1. **建账。** 在实施批次基线对根模块 `internal/{infra,core,plugin,ui,app}` 及独立 `pkg` 逐域盘点。生成文件、依赖源码和测试夹具排除出生产重复计数，测试、build tags、Host 接线及公开协议用于识别消费者。先以 `rg` 和 Go AST 的函数体、调用序列生成候选，再人工检查同一输入、输出、失败行为、线程/存储所有者及变更原因。代码短、同名或调用现有统一入口均不足以判作重复。
2. **逐组裁决。** 每组赋一个 ID，记录归属域、代表 `path:symbol`、所有生产实现/消费者、允许差异、预期落点、已有回归和负责人角色，分类为可合并、刻意差异、已有统一入口或证据不足。相同根因只计一次。以 E1 至 E4 作首批样本；继续覆盖设置、面板、桌面、侧栏、聊天、shell 装配，以及文件存储、agent、插件、SDK 契约。对每个域留下所扫路径与裁决，即使没有合并项。
3. **就近归属。** 同包共享先放原包私有实现；跨入口业务计算归已有领域所有者，基础 I/O 归 `infra`，纯交互/视觉按 `tokens → atoms → molecules → engines` 分层。跨业务联动经最小 `Host` 由 `shell` 装配。判断独立性的标准是能否仅凭契约输入写测试，且新增消费者无需把整个 `App`、数据库、主题或插件运行时透传到底层。
4. **在边界处停下。** 保留每个调用方的默认/零值、返回错误、取消、授权、日志脱敏、磁盘及并发契约。新增布尔开关专门识别某个页面、跨业务横向依赖、需要把私有数据暴露给所有消费者，均应重新缩小封装范围。`pkg` 保持 Go `1.22.0`、纯标准库、零 cgo，只有已经公开且在独立消费者间共享的契约才进入 SDK。遵守单包最多 12 个生产文件、目录扇出最多 7 个、单文件 650 行的现行红线。
5. **分批替换。** 每批聚焦一个维护原因，先留两侧行为基线，再引入窄入口、迁完本批所有调用点、删除旧实现并检查依赖图。已知缺陷另保留先红后绿用例。新增绕开统一入口会造成可验证回归时才添加针对该原语的 CI 检查，并配合法用法和故意绕过的反例。其余由现有布局、导入、可读性、并发和主题门禁覆盖。

六域盘点还须查看**没有重复代码的结构债**。沿每个域的正式入口抽查一次“动作 → 规则 → 状态或副作用 → 可见结果”，优先选择多人需要同步修改的文件、已有回归反复涉及的入口、跨窗或跨存储边界。逐域写明遍历过的包、深入检查的路径和未检查的运行条件。将已证实的问题按“路径或命名难定位、一个模块有多个独立变化原因、依赖方向错误、状态所有者不清、注释误导”建账，附一个具体变更场景、受影响入口和处置。能随本批改正的进入本批 TODO，独立历史问题列出影响与后续批次。结构债与重复组分开计数，逐域抽查的结果不可外推为全仓零缺陷。

## 每批架构与可读性验收清单

开工时在本需求相应批次下登记一行记录，字段为 **需求项、现有入口、拟改文件/包、规则所有者、数据或副作用所有者、消费者、旧行为样本、独立复核者**。实施中补实际依赖变化、测试和偏差；收口时逐条对照 A1 至 A8。每行可以很短，证据直接指向源码符号、测试名或实际命令结果。显然没有 I/O 的纯函数可记“无 I/O”并指向函数签名。复核发现缺项时重开该批，修正后复跑相关入口。

| ID | 负责实施的人要落实什么 | 独立复核如何判定通过 |
|---|---|---|
| **A1 目录和文件** | 列旧路径、目标路径和迁移/保留/删除理由。新文件按 `<领域>_<子职责>.go` 命名。平台差异使用已有 Go 构建后缀。测试跟随契约所有者，同包放规则用例，消费包保留入口回归。 | 从目录和文件名能定位一次具体变更；逐项核查新增、改名、删除、生成来源、平台与 E2E 标签。包数、目录扇出和生产文件数按脚本口径核验，旧调用、可选 Host 接线、测试、文档引用均已盘点。 |
| **A2 高内聚** | 用一句话写出这个包拥有的决定，再举一件应由调用方独立改变的事。把必须一起改变的规则、验证和契约测试放到同一所有者。遇到“按页面名称或调用方身份切换策略”的分支，先尝试缩小共享部分。 | 从两个实际消费入口追踪相同规则，落到一个定义；从一个真实差异入口追踪，仍能单独改变。例如 E1 的 Windows 重试只改写入原语，OAuth 加密算法只改凭据模块。说明变化涉及哪些生产文件与测试，留下可复查的调用链。 |
| **A3 低耦合与接口** | 列出新增/删除的每一条内部生产导入边，以及每个新增导出的使用者。能用普通值或一个具体函数表达时直接传递；确有可替换行为时由消费者定义最小接口或 `Host`。跨域接线集中到 `shell`。 | 同时查 `import`、全局可写变量、回调、事件及隐含调用顺序。底层可脱离窗口、数据库或运行时独立测试时，测试只构造其契约所需的数据。发现为降低 import 数而引入通用服务查找、全量配置或万能 `Host` 时，退回重设边界。 |
| **A4 数据与生命周期** | 写明谁创建、谁能写、谁释放、在哪个线程、何时取消。跨协程/跨窗要说明复制或所有权移交、关闭后到达的回调和重复调用。涉及文件或数据库时写明提交点、权限、错误返回、重试和半途失败后的原数据。 | 分别验证正常路径和最有风险的失败路径。E1 验证失败后旧文件可读且临时文件被清理；E3 验证几何函数无 UI 状态、副作用归消费方；#011 验证投递后关窗与 IME 卸载。关键约束在能控制写入的边界执行。 |
| **A5 注释与契约** | 每个独立包有包说明，每个手写生产文件以 1 至 3 行中文写职责和核心入口；只有一个文件的新包可让包说明同时承担文件说明。导出类型、常量、函数和方法有以标识符开头的 GoDoc。遇到单位、半开区间、空值、所有权、锁、恢复承诺、顺序要求时，在定义处解释原因，调用点只补本地差异。 | 抽一条边界注释，和**实现、断言**三方核对。声明“保持原文件”就要说出失败发生在何时并有用例；声明“返回可见行”就要能由注释推出首尾恰好相接时的结果。删改行为的同一批更新旧注释。中文注释能直接回答维护者会问的具体问题。 |
| **A6 命名与阅读顺序** | 包、函数、参数及布尔谓词使用领域名词和动作，让读者能辨认输入、单位与输出。主路径按输入检查、核心决定、副作用的自然顺序组织；复杂回调按行为命名，错误在拥有上下文的一层处理。删除只有转发且已无契约作用的壳时同步清调用。 | 业务/算法函数目标 ≤ 80 行，UI 构建函数目标 ≤ 120 行，嵌套 ≤ 4 层，测试文件建议 ≤ 600 行。目标超出时说明具体原因并复查职责。`gofmt` 和 R1 至 R5 检查通过；复核者再检查晦涩缩写、位置布尔参数、含副作用的读取器及只把一段逻辑拆成多级跳转的 helper。 |
| **A7 行为、错误和兼容** | 记录每个受影响入口、旧版输入、可观察输出/错误及测试。按真实影响覆盖零值、空集合、边界相接、旧数据、失败重试、并发取消和平台差异。等价重构先固定旧行为；缺陷另留旧版失败、新版通过的回归。 | 从调用方运行用例，核对实际选中、非跳过、断言命中。底层单测加上消费入口测试共同覆盖契约。若平台证据缺失，标为待验。重构引起产品语义变化时拆出决策，不得靠改期待值掩盖差异。 |
| **A8 集成与可维护性复核** | 在集成后的同一版本提供改动文件、生产导入边/导出面变化、分级门禁结果和开放项。每个批次可整体回退，说明回退影响的数据、已写出的格式和外部契约。 | 独立复核者从真实入口找到规则定义、契约注释和失败用例，再演练一次“需求变化应改哪里”。如仍需在两个业务包手动同步规则、读完全部 shell 接线才知道谁写状态，或无法独立定位一条关键断言，回到 A2/A3 修订。 |

### 注释和复核记录的写法示例

这些是拟实施入口的注释样例，函数名可随仓库实情调整。凡是写入注释的承诺，都要能由本批行为支持。

- **E1 私有写入。** `WritePrivate 将完整内容写入同目录的私有临时文件，关闭后再替换目标。调用方先创建父目录，并负责业务锁与编码。` 对应复核看权限、失败清理、覆盖写入三个用例；未验证目录同步与断电耐久性时不承诺断电恢复。
- **E2 工具参数。** `CanonicalToolArguments 返回比较工具调用所用的参数表示。对象键有序，数组保留顺序，空白输入得到 {}，无效输入保留裁边后的原文。` 复核者应能仅靠这段契约写出“键换序相等、数组换序不同、null 与空输入不同”三条用例，并找到原始回放入口。
- **E3 滚动几何。** `VisibleRange 返回与扩展视口相交的行下标区间 [start,end)。行按纵向位置排序，距离使用同一布局单位；下沿等于视口起点的行和上沿等于视口终点的行均排除。` 用恰好贴上下边的两行、空表和组标题验证。读取器消费既有行位置，滚动动作留给调用方。

**E1 填表示例（设计状态）。** 所有者为拟建 `infra/storage/atomicfile`，消费者为 `mcp/oauth` 与 `mcp/store`，四个写盘入口见 E1。预期生产依赖增加两条，原有两份写盘规则收敛到一份。扣除调用点和测试，若只改变 Windows 的重命名重试策略，预期只改 `atomicfile_write.go`；若只改变 OAuth 的加密策略，预期共享包零改动。工程结果和人工验收在实施前均为空。该演练同时检验高内聚和低耦合。

### 自动门禁与人工判断的分工

| 证据 | 可以据此验收的内容 |
|---|---|
| `check-package-layout.sh`、`check-file-size.sh`、`check-imports.sh` | 根入口、资产目录、扇出、包/文件规模、生产直接导入矩阵和 SDK/构建标签隔离。每次新增叶子包都要登记包本身及必要的实际边，即使它只依赖标准库。 |
| `gofmt`、`check-code-readability.sh`、`check-app-concurrency.sh` 及 MyGo 门禁 | 排版、五类 AST 反压行规则及已有的并发/框架反模式。上述脚本随 `make check-fast` 或 `make check` 按档运行，复用同一次有效结果。[增量门禁](../../../scripts/ci/check-fast.sh) · [全量门禁](../../../scripts/ci/check.sh) |
| 入口回归、真实 UI 帧、平台运行、独立审读 | 行为等价、数据完整、稳定交互、命名与注释是否可信、修改一个规则的波及范围。格式或扫描全绿只能结清对应的机器检查项。 |

## 如何验收“大部分”及后续维护成本

| 指标 | 口径与通过条件 |
|---|---|
| 范围与分母 | 固定盘点提交及六个域，登记候选、可合并集合 `E` 和有意差异及理由。每域均完成评审。覆盖率为“已迁完并通过工程验收的可合并组数 / 固定基线的可合并组数”。后续发现分批追加，变更归类须有行为差异或依赖证据。 |
| 首批与全项目验收 | E1 至 E3 各自验收，E4 取得明确裁决。全项目收口时上述覆盖率须 **超过一半**，并逐项列出余下组的所有者、阻碍和下一批目标。若只有三个样本而尚未完成六域盘点，只能宣布试点完成。 |
| 修改成本 | 每组记录合并前后独立生产实现数、实际消费入口数、新增导出符号与依赖边。一次共同规则变更只需改一处判断，所有指定消费者的入口回归均命中。保留两处策略时写清哪一项以后可以独立改变。 |
| 行为与依赖 | 同输入输出、错误和副作用的基线均保留，无新增跨域反向依赖。L2 代码独立无头可测，L0/L1 维持 GUI 隔离。文件行数、重复文本百分比和总分均不能替代上述证据。 |
| 批次质量 | 覆盖率衡量迁移范围。每个计入完成的批次均须结清 A1 至 A8 的所有适用项。任一项缺少证据则标为待验证；有意保留的差异写明具体反例。不适用项附理由，不计作测试通过。 |
| 维护节奏 | 后续修改已入账规则时在常规 PR 写明使用的入口与覆盖的消费者。每批在本需求更新基线、处置和提交；边界不再成立时可以拆回原领域，保留共享契约测试作为比较依据。 |

## 交付 TODO 与验证

| 阶段 | 实现交付 | 工程验收 | 用户人工验收 |
|---|---|---|---|
| [x] 规格与基线 | 已核验 E1 至 E4 的生产入口、边界差异、现有测试和建议归属 | 已完成需求证据复核与既有用例基线 | [ ] 评审优先级及覆盖率口径 |
| [x] 追加规格 | 目录归属、接口和状态所有权、注释、可读性及逐批 A1 至 A8 已写入本页 | 已对照实际目录、导入矩阵及布局、规模、可读性、导入四项静态基线 | [ ] 评审架构与质量口径 |
| [x] 六域盘点 | 已冻结基线 `1b669a75` 六域 218 包 1,703 生产文件候选账与分母 `|E| = 17`，登记 7 项刻意差异与 7 项结构债 `SD-1..SD-7` | 各域复核调用方、抽查边界和未检查运行条件 | [ ] 核对首批及刻意保留的差异 |
| [x] E1 / E2 / E3 | 三个可单独回退的共享原语（`atomicfile`、`core/llm.CanonicalToolArguments`、`atoms/layout/viewport`）均实现 `2 → 1` | 原入口测试、新边界用例、导入门禁、前后计数与独立 A1–A8 复核全 PASS（E1 经 `check_imports.py` 多余边 REOPEN 整改复验转 PASS；真实 Windows 运行标待验） | [ ] 核对持久化、工具行为与两个模型菜单 |
| [x] 后续批次与 E4 | 完成 E4 25 样本三路裁决（保留 `netguard.sameOrigin` 宽松策略，收敛严格同源 `2→1` 至 `netguard.SameOriginStrict`）与 E5–E17 跨六域迁移（覆盖率 **`16 / 17 = 94.1%`**，仅余 `E18` 留待 Windows 环境） | 复核分母、覆盖率、结构债处置、每批独立 A1–A8（含 E17 REOPEN 整改复验转 PASS）及全量 `make check`/`make check-sdk`/`make merge-parity`/`make race-changed` PASS | [ ] 确认剩余范围和项目验收 |

本轮用现有测试验证了两个存储入口与传输、工具剪枝与重复判定，以及模型选择器的键盘和孤立选项基线。可重复使用下列定向入口，实施时补上每组要求的新断言。

```sh
GOWORK=off go test -trimpath=false -count=1 -run 'TestOAuthPKCEFlowVaultStorageAndSingleflightRefresh|TestConfigPreservesPluginsAndUnknownFieldsWithVaultSeal|TestProjectConfigAndMagpieLibraryTakeover|TestDeferredSessionsPersistenceAndCorruptFallback' ./internal/core/agent/runtime/mcp/oauth ./internal/core/agent/runtime/mcp/store
GOWORK=off go test -trimpath=false -count=1 -run 'TestPruneForCompactionFourRulesAndTailOnlyArtifactSpill|TestRepetitionWatchExactPagingWriteResetAndWindowSafety' ./internal/core/agent/compaction ./internal/core/agent/guard
GOWORK=off go test -trimpath=false -count=1 -run 'TestModelPickerKeyboardNavEscapeAndCollapse|TestModelPickerCompactAndDynamicOptionsWithOrphan|TestModelSwitchTriggerHasNoOverlapGhostAndMenuClosesCleanly' ./internal/app/state/kit/modelpicker ./internal/app/chat/modelmenu
```

共享底座和跨域改动按 L2 跑 `make check-fast`、`make test`、`make race-changed`，并发缺陷另对受影响包执行 `-race -count=3`。触及 `pkg`、`internal/plugin` 或 `scripts/ci` 时补 `make check-sdk`。合并/推送前跑 `make check` 和 `make merge-parity`。每组按提交整体回退，保留业务数据格式、持久化位置及公开协议；回退后用同一批入口重测。

## 可追溯实施 TODO 与批次开工登记表（基线 `1b669a75`）

> 统一协作约束：按互斥写入范围派工，相同工作树同一文件由单一负责人修改；`scripts/ci/lib/check_imports.py`、`docs/requirements/**` 等共享文件由 `coordinator` 单点集成；每批开工前登记 A1–A8 基础信息，完成后由未参与该项实现的 Swarm 成员执行 A8 独立复核。

| 批次 / 项 | 需求来源 | 负责人 | 独占写入范围 | 实际消费者 | 验收用例 | 状态 |
|---|---|---|---|---|---|---|
| 六域盘点 | `#012` 六域盘点与结构债 | `coordinator` | `docs/requirements/2026-12-10/012-*.md`（只读扫描六域） | `internal/{infra,core,plugin,ui,app}` 与 `pkg` | 固定基线 `1b669a75` 候选表、可合并集合 `E` 分母 `17`、7 项刻意差异反例、7 项无重复结构债账本、重叠文件清单 | `[x] PASS` |
| E1 | `#012` 首批 E1 私有文件原子替换 | `e1-atomicfile` | `internal/infra/storage/atomicfile/**`、`mcp/oauth/store*.go`、`mcp/store/{config_codec,config,deferred}*.go` | OAuth `Store.Update`、`WriteConfigFile`、`WriteProjectServers`、`DeferredSessions` | `atomicfile_write_test.go` + 4 消费者回归 + `-race -count=3` + Windows 交叉编译；`reviewer-e1-e2` 复核（REOPEN 清理 `check_imports.py` 多余边后复验转 PASS；真机 Windows 运行标待验） | `[x] PASS` |
| E2 | `#012` 首批 E2 工具参数比较规范化 | `e2-tool-args` | `internal/core/llm/tool_args*.go`、`compaction/prune_rules*.go`、`guard/{repetition,guard_test}.go` | `compaction.PruneForCompaction`、`guard.RepetitionWatch.Record` | 39/39 旧版样本逐字节冻结一致 + `PruneForCompaction` / `RepetitionWatch.Record` 回归；`reviewer-e1-e2` A1–A8 PASS | `[x] PASS` |
| E3 | `#012` 首批 E3 模型菜单虚拟列表几何 | `e3-viewport-picker`（与 T3 `modelpicker` 同责串行） | `internal/ui/atoms/layout/viewport/**`、`chat/modelmenu/**`、`state/kit/modelpicker/**` | `chat/modelmenu`、`state/kit/modelpicker` | `viewport_geometry_test.go`（10,000 行读取 14–28 次 `0.0 allocs/op`）+ 双菜单全套交互回归；`reviewer-e3-e4` A1–A8 PASS | `[x] PASS` |
| E4 | `#012` 条件候选 E4 同源判定 | `e4-e16-netguard` | `infra/netguard/{netguard,same_origin_test}.go`、`mcp/oauth/url_guard*.go`、`mcp/transport/http_redirect*.go` | `mcp/oauth`、`mcp/transport`、`infra/netguard` | 25 样本三路矩阵证实 7 处策略分歧：保留 `netguard.sameOrigin` 并补边界注释（结清 `SD-7`），收敛严格同源 `2→1` 至 `netguard.SameOriginStrict`；`reviewer-e3-e4` A1–A8 PASS | `[x] PASS（裁决落地）` |
| 后续批次 `E5–E17` | `#012` 六域盘点可合并组全量推进 | `e5-atomicfile-all`、`dedup-core-pkg`、`dedup-plugin`、`t3-controls-ui`、`dedup-app-e12-e17`、`t4-locale-matrix`、`e4-e16-netguard` | 严格按域与包互斥分配，共享导入边由 `coordinator` 单点集成 | 覆盖六域全部已迁移生产入口（共 16/17 组验收，余 `E18` Windows Job Object 留作下批） | 每组旧行为基线 + 唯一原语契约测试 + 全部生产入口回归 + 独立复核员 A1–A8 PASS（含 E17 REOPEN 整改复验转 PASS） | `[x] PASS（16/17 = 94.1%）` |

### A1–A8 批次登记与独立复核终验表（E1 至 E17）

| 批次 | 旧文件与目标文件 | 包职责与共享规则所有者 | 状态/副作用所有者 | 生产消费者 | 实际增删生产导入边 | 验收测试 | 独立复核者（A8） |
|---|---|---|---|---|---|---|---|
| E1 | 旧：`mcp/oauth/store.go`、`mcp/store/config_codec.go`（删 2 份）<br>目标：`internal/infra/storage/atomicfile/atomicfile_write.go` | `atomicfile` 仅拥有同目录私有临时文件写入、fsync、0600 校验、原子替换（含 Windows 重命名重试）与失败清理规则 | 父目录创建、业务锁、编码/未知字段保真、vault 加密与日志诊断归调用方 | OAuth `Store.Update`、`WriteConfigFile`、`WriteProjectServers`、`DeferredSessions` | 新增纯 stdlib 包 `atomicfile`；新增边 `mcp/oauth → atomicfile`、`mcp/store → atomicfile` | `atomicfile_write_test.go` + 4 消费者回归 + `-race -count=3` | `reviewer-e1-e2`（**PASS**，REOPEN 清理多余边后复验转 PASS；真机 Windows 运行待验） |
| E2 | 旧：`compaction/prune_rules.go`、`guard/repetition.go`（删 2 份）<br>目标：`internal/core/llm/tool_args.go`（维持 12/12） | `core/llm` 拥有用于比较的工具参数 JSON 规范化纯函数规则 `CanonicalToolArguments` | 无状态、无 I/O；分页剔除、结果哈希、窗口保护与计数归调用方 | `compaction.PruneForCompaction`、`guard.RepetitionWatch.Record` | 零新增包、零新增导入边 | `tool_args_test.go`（39/39 样本）+ 剪枝/重复回归 | `reviewer-e1-e2`（**PASS**） |
| E3 | 旧：`chat/modelmenu/model_menu_cache.go`、`state/kit/modelpicker/layout.go`（删 2 份）<br>目标：`internal/ui/atoms/layout/viewport/viewport_geometry.go` | `atoms/layout/viewport` 仅拥有不等高有序行的可见区间与目标滚动偏移纯几何算法 | 收藏、跟随默认、孤立模型、筛选分组与 `ScrollTo` 副作用归调用方 | `chat/modelmenu`、`state/kit/modelpicker` | 新增纯 stdlib 包 `viewport`；新增边 `modelmenu → viewport`、`modelpicker → viewport` | `viewport_geometry_test.go`（10,000 行 `0.0 allocs/op`）+ 双菜单回归 | `reviewer-e3-e4`（**PASS**） |
| E4 | 旧：`mcp/oauth/url_guard.go`、`mcp/transport/http_redirect.go`、`infra/netguard/netguard.go`<br>目标：`infra/netguard` 保留宽松 `sameOrigin`（补注释结清 `SD-7`）并导出 `SameOriginStrict` | 严格 RFC 同源（拒空 scheme/host、单尾点）vs 通用剥头宽松同源 | 无 I/O；重定向拦截、SSE 校验、凭据剥离归各消费方 | `mcp/oauth`、`mcp/transport`、`infra/netguard` | 新增 1 条 `mcp/transport → infra/netguard` | `same_origin_test.go`（25 样本三路对照）+ 四入口凭据边界 | `reviewer-e3-e4`（**PASS**，条件候选裁决落地） |
| E5 | 旧：`vault`/`hooks`/`websearch`/`llm`/`providers`/`magpie`/`session`/`capimpl`/`scratch`/`market`（10 处重命名重试 + 2 处 0600 原子写）<br>目标：`internal/infra/storage/atomicfile/atomicfile_write.go` | `infra/storage/atomicfile` 拥有 `WritePrivate` 与 `RenameWithRetry` | 父目录创建、业务锁、非 0600 权限、SQLite checkpoint 归调用方 | 上述 10 个核心/插件写盘消费者（保留 `backup.go` checkpoint 与 `attachments_media.go` 日志降级） | 新增 10 条指向 `atomicfile` 的单向 L0 边 | `atomicfile` 与 13 消费包 `-race -count=3` + Windows 交叉编译 | `reviewer-e5`（**PASS**，真机 Windows 运行待验） |
| E6 | 旧：`mcp/content/prompts.go`（删局部 `SplitArguments`）<br>目标：`internal/core/commands/expand.go` | `core/commands` 拥有引号感知命令行参数拆分（保反斜杠） | 无状态纯函数；模板占位符替换与 Prompt 展开归各自包 | `core/commands`、`core/agent/runtime/mcp/content` | 新增 `mcp/content → core/commands` | `core/commands` 与 `mcp/content` 全量与契约用例 | `reviewer-core-pkg`（**PASS**） |
| E7 | 旧：`core/llm/anthropic/anthropic_wire.go`（删局部排序）<br>目标：`internal/core/llm/sanitize.go`（维持 12/12） | `core/llm` 拥有 Extended Thinking 块前置排序泛型纯函数 `OrderThinkingFirst` | 无状态纯切片排序；协议块转换归 `anthropic` | `core/llm.SanitizeHistory`、`core/llm/anthropic` | 零新增包、零新增导入边 | `core/llm` 与 `core/llm/anthropic` 全量与 `0 allocs` 契约 | `reviewer-core-pkg`（**PASS**） |
| E8 | 旧：`app/desktop/media/attachments_media_path.go`（删重复 UNC 与设备名校验）<br>目标：`internal/core/workspace/fileops.go` | `core/workspace` 拥有 Windows UNC 路径解析与保留设备名判定 | 无状态纯路径校验；图片敏感正则与附件白名单归 `desktop/media` | `core/workspace`、`app/desktop/media` | 新增 `app/desktop/media → core/workspace` | `core/workspace` 与 `app/desktop/media` 契约用例 | `reviewer-core-pkg`（**PASS**） |
| E9 | 旧：`capext/helpers.go`、`capimpl/{router,storage_io}.go`、`procstdio/stream.go`（3 `contextError` + 2 `rejectSymlinkNode`）<br>目标：`internal/plugin/host/capgate/capgate_guard.go` | `plugin/host/capgate` 拥有插件能力上下文取消错误映射与拒绝符号链接节点校验 | 无状态纯检查；能力路由、文件读写与进程流生命周期归各消费包 | `plugin/runtime/capext`、`capimpl`、`procstdio` | 零新增包、零新增导入边 | `capgate` 与 3 消费包边界回归 | `reviewer-e9-e10`（**PASS**） |
| E10 | 旧：`web/browser/policy.go`、`web/preview/validate_path.go`（删 2 份）<br>目标：`internal/core/workspace/fileops.go` | `core/workspace` 拥有含未创建子目录的符号链接规范化与 Containment 校验 | 无状态路径判定；数据目录、域名/端口白名单归 `browser`/`preview` | `plugin/builtin/web/browser`、`web/preview` | 新增 `web/browser → core/workspace`、`web/preview → core/workspace` | `fileops_containment_test.go` + 双插件回归 | `reviewer-e9-e10`（**PASS**） |
| E11 | 旧：`plugin/builtin/documents/{xlsb,xls_biff8}.go`（删重复 BIFF12 基础解码）<br>目标：`internal/infra/doctext/xlsb.go` | `infra/doctext` 拥有 BIFF12 变长整数、XLWideString 与 RK 数值纯字节解码 | 无 I/O；ZIP 解压、`ctx` 取消与 30 万上限归 `documents` | `infra/doctext`、`plugin/builtin/documents` | 新增 `plugin/builtin/documents → infra/doctext` | `infra/doctext` 与 `documents` XLSB/XLS 回归 | `reviewer-core-pkg`（**PASS**） |
| E12 | 旧：`shell/builtin/web/preview/bridge.go`、`shell/pluginui/bridge.go`（删 2 份）<br>目标：`internal/app/state/kit/helpers.go`（维持 12/12） | `app/state/kit` 拥有纯 ASCII 大小写无关 HTML 标签闭合扫描辅助 | 注入脚本内容与桥接策略归 `preview` / `pluginui` | `shell/builtin/web/preview`、`shell/pluginui` | 新增 `shell/pluginui → app/state/kit` | `html_tag_scan_test.go` + 双桥接注入回归 | `reviewer-e12-e17`（**PASS**） |
| E13 | 旧：`collab/{sessions,sidechat,spawnsession,subagents}` 的 `readLocalesForUI`（4 处）与 `{sessions,sidechat,spawnsession}` 的 `uiMount`（3 处）<br>目标：`internal/app/state/kit/helpers.go`（维持 12/12） | `app/state/kit` 拥有 `ReadLocalesForUI` 与无锁 `UIMountHub`（`sync.Map` + `atomic.Bool`） | 各插件词表、`subagents` 的 `overlayOnly`+宿主 domains 合发策略归各自插件 | `collab/sessions`、`sidechat`、`spawnsession`、`subagents` | 仅新增 1 条 `collab/sessions → app/state/kit`（零反向边） | `ui_mount_hub_test.go` + 7 包 `-race -count=3` | `reviewer-e13`（**PASS**） |
| E14 | 旧：`atoms/display`、`atoms/layout`、`molecules/codeview`、`molecules/table`、`state/anim`（删 5 处）<br>目标：`internal/ui/tokens/motion/value_readers.go`（4/12） | `ui/tokens/motion` 拥有 MyGo 静态/回调/Signal/Memo 统一泛型 Reader 适配原语 | 控件默认值、动画时钟与副作用归各消费控件 | `atoms/display`、`atoms/layout`、`molecules/codeview`、`molecules/table`、`app/state/anim` | 零新增包、零新增导入边 | `value_readers_test.go` + 5 消费包全量回归 | `reviewer-e14`（**PASS**） |
| E15 | 旧：`pkg/pluginsdk/server*.go`（删重复服务名与自定义协议名校验）<br>目标：`pkg/internal/manifestcheck/basic.go` | `pkg/internal/manifestcheck` 拥有服务名与自定义协议名校验规则 | 无状态纯校验；SDK 注册错误文案与包装归 `pkg/pluginsdk` | `pkg/internal/manifestcheck`、`pkg/pluginapi`、`pkg/pluginsdk` | 新增 `pkg/pluginsdk → pkg/internal/manifestcheck`（Go 1.22.0 纯 stdlib） | `register_validation_test.go` + `make check-sdk` 12 反例 | `reviewer-core-pkg`（**PASS**） |
| E16 | 旧：`core/agent/runtime/websearch/fetch_ssrf.go`（删局部 16 禁段与非标准 IPv4 检测）<br>目标：`internal/infra/netguard/fakeip.go` | `infra/netguard` 拥有非标准数字 IPv4 识别与高危 SSRF 禁段集合 | 无状态纯判断；错误脱敏、私有域名名单与 `::1` 先判回环归 `websearch` | `infra/netguard`、`core/agent/runtime/websearch` | 零新增包、零新增导入边 | `fetch_ssrf_test.go` + `netguard` 全量单测 | `reviewer-e3-e4`（**PASS**） |
| E17 | 旧：`desktop/windows/windows_session_sync.go`、`sessionops/session_revert.go`、`chat/composer/entry.go`（`3 → 1`）<br>目标：`internal/app/state/session.go`（维持 12/12） | `app/state` 作为 `DraftQuote` 所有者拥有 `DraftQuotesEqual` 比较契约 | 双向草稿同步、撤回回滚与异步展开校验归调用方 | `desktop/windows`、`shell/turnhost/sessionops`、`chat/composer` | 零新增包、零新增导入边 | `TestDraftQuotesEqualContract`（13/13 含 `Handle`）+ 4 包 `-race -count=3` | `reviewer-e12-e17`（**PASS**，REOPEN 补 `Handle` 断言与 `3→1` 后复验转 PASS） |

## 六域全仓盘点定稿与固定分母（基线 `1b669a75`）

本轮使用 Go AST 跨包结构指纹 + 同名自由函数扫描 + 源码逐行语义核验，完整扫描 6 个生产域（排除 `*_test.go` 与 `// Code generated` 文件）：

| 域 | 扫描生产包数 | 手写生产文件数 | 抽查正式入口（动作→规则→状态/副作用→可见结果） | 本域发现可合并组 |
|---|---|---|---|---|
| `internal/infra` | 11 | 37 | `storage/vault` 加密落盘、`netguard` SSRF 校验、`doctext` XLSB 解码 | `E1`, `E5`, `E11`, `E16` |
| `internal/core` | 48 | 383 | `core/session` 建库迁移与谱系、`core/llm` 清洗与参数、`core/workspace` 路径校验、`mcp` 写盘与参数拆分 | `E2`, `E6`, `E7`, `E8`, `E18` |
| `internal/plugin` | 37 | 256 | `plugin/host/process_staging` 校验、`plugin/runtime/{capext,capimpl,procstdio}` 能力路由、`plugin/builtin/web/{browser,preview}` 路径策略 | `E9`, `E10` |
| `internal/ui` | 30 | 231 | `ui/tokens/theme` 作用域绑定、`ui/atoms/{display,layout}` 响应式 Reader、`ui/molecules/overlay` 浮层 | `E3`, `E14` |
| `internal/app` | 86 | 748 | `sidebar/extensions/ext_hub_server_dialog`、`chat/transcript`、`chat/composer`、`sidebar/sessions` 悬停卡、`shell/builtin` 协作/Web 桥接 | `E12`, `E13`, `E17` |
| `pkg` | 6 | 48 | `pkg/internal/manifestcheck` 与 `pkg/pluginsdk` 服务名/自定义协议名校验、`pkg/uischema` | `E15` |
| **合计** | **218** | **1,703** | 六域全覆盖；未检查运行条件：真实 Windows 内核重命名锁/Job Object 与外部远程 MCP OAuth 服务 | **分母 `|E| = 17` 组**（`E4` 另作条件候选裁决） |

### 1. 固定基线可合并集合 `E`（分母 = `17` 组，目标验收 `≥ 9` 组即严格 `> 50%`）

| 组 ID | 归属域 | 代表 `path:symbol`（现有独立实现数） | 生产消费者 | 允许差异 | 预期唯一落点 | 与 `#011` 重叠文件 | 状态 |
|---|---|---|---|---|---|---|---|
| `E1` | `internal/infra` | `mcp/oauth/store.go`、`mcp/store/config_codec.go`（`2 → 1`） | OAuth `Store.Update`、`WriteConfigFile`、`WriteProjectServers`、`DeferredSessions` | 父目录创建、业务锁、编码与加密归调用方 | `internal/infra/storage/atomicfile/atomicfile_write.go` | 无 | `[x] PASS`（`reviewer-e1-e2`，真机 Windows 运行待验） |
| `E2` | `internal/core` | `compaction/prune_rules.go`、`guard/repetition.go`（`2 → 1`） | `PruneForCompaction`、`RepetitionWatch.Record` | 分页剔除、结果哈希与错误/图像区分归调用方 | `internal/core/llm/tool_args.go` | 无 | `[x] PASS`（`reviewer-e1-e2`） |
| `E3` | `internal/ui` | `chat/modelmenu/model_menu_cache.go`、`state/kit/modelpicker/layout.go`（`2 → 1`） | 聊天模型菜单、共享模型选择器 | 收藏、跟随默认、孤立模型、最小视口与焦点规则归调用方 | `internal/ui/atoms/layout/viewport/viewport_geometry.go` | `modelpicker`（已同责串行集成） | `[x] PASS`（`reviewer-e3-e4`） |
| `E5` | `internal/infra` | `vault`/`hooks`/`websearch`/`llm`/`providers`/`magpie`/`session`/`capimpl`/`scratch`/`market`（`10 → 1` `RenameWithRetry` + `2 → 0` 重复 0600 原子写并入 `WritePrivate`） | 凭据/信任/配置/备份/插件存储写盘入口 | 各调用方保留自身目录创建、权限模式（如 `0644`）、SQLite checkpoint 或业务锁 | `internal/infra/storage/atomicfile`（`RenameWithRetry` + `WritePrivate`） | 无 | `[x] PASS`（`reviewer-e5`，真机 Windows 运行待验） |
| `E6` | `internal/core` | `mcp/content/prompts.go`、`commands/expand.go`（`2 → 1`） | MCP Prompt 参数解析、斜杠命令模板展开 | 占位符替换与 Prompt 格式化归各自消费包 | `internal/core/commands/expand.go`（`SplitArguments`） | 无 | `[x] PASS`（`reviewer-core-pkg`） |
| `E7` | `internal/core` | `core/llm/sanitize.go`、`core/llm/anthropic/anthropic_wire.go`（`2 → 1`） | 通用历史清洗、Anthropic 线协议编码 | `Content` 与 `anthropicContentBlock` 结构映射归各自包 | `internal/core/llm/sanitize.go`（泛型 `OrderThinkingFirst`） | 无 | `[x] PASS`（`reviewer-core-pkg`） |
| `E8` | `internal/core` | `core/workspace/fileops.go`、`app/desktop/media/attachments_media_path.go`（`2 → 1`） | 工作区文件操作路径校验、本地图片附件路径校验 | 图片敏感正则与白名单策略归 `desktop/media` | `internal/core/workspace/fileops.go`（`ParseUNCSharePath`/`IsWindowsReservedDeviceName`） | 无 | `[x] PASS`（`reviewer-core-pkg`） |
| `E9` | `internal/plugin` | `capext`/`capimpl`/`procstdio`（`contextError 3 → 1`、`rejectSymlinkNode 2 → 1`） | 插件扩展能力、内置能力路由与存储、stdio 传输 | 各自错误上下文与能力权限策略归原包 | `internal/plugin/host/capgate/capgate_guard.go`（零新增边） | 无 | `[x] PASS`（`reviewer-e9-e10`） |
| `E10` | `internal/plugin` | `plugin/builtin/web/browser/policy.go`、`plugin/builtin/web/preview/validate_path.go`（`2 → 1`） | 浏览器与本地预览插件本地路径安全校验 | 各自数据目录与域名/端口白名单策略归原包 | `internal/core/workspace/fileops.go`（`CanonicalizePath`/`IsPathWithinAny`） | 无 | `[x] PASS`（`reviewer-e9-e10`） |
| `E11` | `internal/infra` | `infra/doctext/xlsb.go`、`plugin/builtin/documents/{xlsb,xls_biff8}.go`（`2 → 1`） | 文档文本提取、文档插件 XLSB/XLS 解码 | `documents` 保留 `ctx` 取消与 30 万上限策略 | `internal/infra/doctext/xlsb.go`（`ReadBIFF12VarInt`/`ReadXLWideString`/`DecodeRKNumber`） | 无 | `[x] PASS`（`reviewer-core-pkg`） |
| `E12` | `internal/app` | `shell/builtin/web/preview/bridge.go`、`shell/pluginui/bridge.go`（`2 → 1`） | 预览桥接 HTML 注入、插件 UI 桥接 HTML 注入 | 注入脚本内容与策略归各自桥接包 | `internal/app/state/kit/helpers.go`（`FindTagEndFoldASCII`/`MatchPrefixFoldASCII`） | 无 | `[x] PASS`（`reviewer-e12-e17`） |
| `E13` | `internal/app` | `collab/{sessions,sidechat,spawnsession,subagents}`（`readLocalesForUI 4 → 1`、`uiMount 3 → 1`，`subagents` 因 `overlayOnly`+宿主合发边界保留独立） | 协作内置插件 UI 渲染与多窗刷新 | 各插件消息字典、`subagents` 的 `overlayOnly` 与业务事件归各自插件 | `internal/app/state/kit/helpers.go`（`ReadLocalesForUI` + 无锁 `UIMountHub`，保持 12/12） | 与 T4 协同完成 | `[x] PASS`（`reviewer-e13`） |
| `E14` | `internal/ui` | `atoms/display/collapse.go`、`atoms/layout/scroll.go`、`molecules/codeview/surface.go`、`molecules/table/table_scroll.go`、`app/state/anim/motion_reveal.go`（`5 → 1`） | 折叠、滚动、代码视图、表格、揭示动效 | 各自默认零值与动画时钟归原控件 | `internal/ui/tokens/motion/value_readers.go`（零新增边） | 与 T3 协同完成 | `[x] PASS`（`reviewer-e14`） |
| `E15` | `pkg` | `pkg/internal/manifestcheck/basic.go`、`pkg/pluginsdk/server*.go`（`2 → 1`） | 清单校验与插件 SDK 服务端注册校验 | 各自错误文案与包装方式归原包 | `pkg/internal/manifestcheck`（Go `1.22.0` 纯标准库零 cgo，`make check-sdk` PASS） | 无 | `[x] PASS`（`reviewer-core-pkg`） |
| `E16` | `internal/infra` | `infra/netguard/fakeip.go`、`core/agent/runtime/websearch/fetch_ssrf.go`（`2 → 1`） | 通用网络守护、Web 抓取 SSRF 防护 | `websearch` 保留独立错误脱敏与 `::1` 先判回环策略 | `internal/infra/netguard`（`IsNonStandardNumericIPv4`/`IsBlockedSSRFPrefix`，零新增边） | 无 | `[x] PASS`（`reviewer-e3-e4`） |
| `E17` | `internal/app` | `desktop/windows/windows_session_sync.go`、`shell/turnhost/sessionops/session_revert.go`、`chat/composer/entry.go`（`3 → 1`） | 独立窗草稿同步、会话撤回回滚、主窗异步展开比对 | 草稿写回、窗口推送与撤回条件归调用方 | `internal/app/state/session.go`（`DraftQuotesEqual`，零新增边） | `windows_session_sync.go` / `composer/entry.go` | `[x] PASS`（`reviewer-e12-e17` 经 REOPEN 整改复验转 PASS） |
| `E18` | `internal/core` | `workspace/sandbox/proc_windows.go`、`lsp/transport/proc_windows.go`、`hooks/proc_windows.go`（`3`） | 沙箱、LSP、Hooks Windows 进程树清理 | 各调用方进程启动参数与超时策略独立 | 规划归属 `internal/infra/platform` Windows 进程组原语 | 无 | `[ ] 留作下批`（当前 macOS 宿主无法真机验证 Windows Job Object，有证据暂缓） |

### 2. 刻意差异、已有统一入口与证据不足（不计入分母 `E`）

| 编号 | 分类 | 位置 | 保留独立实现的具体反例与理由 |
|---|---|---|---|
| `E4` / `D1` | 条件候选 → 拟保留差异（第二波逐样本矩阵终裁） | `mcp/oauth/url_guard.go:49`、`mcp/transport/http_redirect.go:13`、`infra/netguard/netguard.go:280` | `netguard.sameOrigin` 接受双空 scheme、双空 host 且用 `TrimRight` 去多尾点；`oauth`/`transport` 严格拒绝空 scheme/空 host 且仅去单尾点（第二波输出完整三列对照表并裁决 `oauth`↔`transport` 是否收敛）。 |
| `D2` | 刻意差异 | `plugin/host/process_staging.go:362` vs `plugin/runtime/noderuntime/download.go:313`（`hashRegularFile`） | `process_staging` 允许 0 字节文件（`n > maxBytes`），`noderuntime/download` 显式拒绝空下载（`n <= 0 \|\| n > maxBytes`）。 |
| `D3` | 刻意差异 | `core/session/backup.go`、`desktop/media/attachments_media.go:74` | 前者含 SQLite WAL checkpoint；后者对 `Chmod` 失败采取降级日志而非报错中止，不能静默并入 `atomicfile.WritePrivate`。 |
| `D4` | 已有统一入口 | `panel/git/panel_git_empty.go`、`settings/{commands,dialog/hooks,dialog/personalization,dialog/scripts}` 删除/重置确认弹窗 | 已统一复用 `overlay.ConfirmDialog`，各自拥有独立目标实体与确认回调，合并成带枚举分发器会耦合生命周期。 |
| `D5` | 刻意差异（双模块边界） | `plugin/host/transport/transport_{rpc,writer}.go` vs `pkg/pluginsdk/peer_{outbound,writer}.go` | `pkg` 是独立 Go `1.22.0` 纯标准库公开 SDK 模块，禁止与根模块 `internal/plugin/host` 耦合内部实现。 |
| `D6` | 已有统一模式 / 刻意差异 | `settings/*/state.go` 的 `StateFor`、`builtin/*/plugin.go` 的 `dispatchUI`、`core/agent/tools` 的 `Definition` | 分别绑定各自强类型状态字段或插件独立 `Host` 闭包，强抽通用注册表会退化为 `any` 类型擦除。 |
| `D7` | 刻意差异 | `kit.FormatByteSize`、`settings/storage.formatBytes`、`tools.formatToolFileSize`、`diffstream.formatDiffByteSize` | 面向人类 UI 展示 vs LLM 文本输出在舍入精度、负数保护和单位格式上存在消费端差异，保留独立。 |

### 3. 六域无重复代码结构债账本（与重复组分开计数）

> 说明：下表来自六域正式入口抽查，结果仅代表已证实的结构债，不外推为全仓零缺陷。

| 债 ID | 所属域 | 源码位置与分类 | 具体变更场景与影响入口 | 处置计划 |
|---|---|---|---|---|
| `SD-1` | `internal/app` | `internal/app/sidebar/extensions/ext_hub_server_dialog.go`（硬编码中文与构建期语言冻结） | 切换英文后「编辑连接器」标题仍显示中文且弹窗内多项标题不随语言热更新 | **`[x] 已结清`**（随 `#011` T4 彻底清除硬编码中文与冻结文案，经 `reviewer-e13` 独立复核 PASS） |
| `SD-2` | `internal/app` | `internal/app/chat/composer/composer_queue_strip.go:34-68`（`composer.Host` 膨胀至 31 字段，含主/分屏成对回调） | 新增输入框能力时需同步维护 `Foo` 与 `FooFor` 两套接线（`shell/wire_desktop_chat.go`） | **`[ ] 后续批次`**（已随 `#011` T5 完成全仓 27 处 `IsLegacyPrimaryPane` 分批盘点，留待独立分屏重构批次收口） |
| `SD-3` | `internal/app` | `internal/app/state/desktop.go:20-86`（`OverlayUIState` 承载 15+ 独立弹窗状态且混入 `sync.Map`/`atomic.Int32` 跨线程字段） | 独立弹窗与多窗聚焦并发变更落在同一巨型结构体，状态所有者与线程边界混杂 | **`[ ] 后续批次`**（避免与本轮 T1/T4 混改引发大规模字段迁移回归，留作后续独立状态拆分批次） |
| `SD-4` | `internal/app` | `internal/app/chat/transcript/chat_transcript.go:61-79`（挂载期 `ui.Untrack(readRed)` 冻结减弱动效给 `mdOpts.Reveal.Fade`） | 对话挂载后在设置里开启减弱动效，既有对话流仍保留渐变淡入而非瞬切 | **`[x] 已结清`**（随 `#011` T2 全仓 179 处 `reduced bool` 审查一并修复全部 15 处 C 类挂载冻结并配热切回归） |
| `SD-5` | `internal/core` | `internal/core/session/schema.go:21,149,295`（v5 迁移、热备与新库父索引 `idx_sessions_parent` 耦合在同一升级流程） | 若直接移除旧迁移代码块会连带删掉全新建库的父索引 | **`[x] 已锁定防回归`**（随 `#011` T5 保留现行迁移并补齐新建库/已有 v5/v1–v4 迁移 8 表 5 索引一致性测试） |
| `SD-6` | `internal/plugin` / `pkg` | `internal/plugin/runtime/` 与 `pkg/pluginsdk/` 之间跨模块共享校验规则（如服务名与协议名）依赖人工双写同步 | 协议命名规则变更时容易只改 `manifestcheck` 漏改 `pluginsdk` 导致运行时报错不一致 | **`[x] 已结清`**（随 `#012` E15 收口至 `pkg/internal/manifestcheck` 单一事实源并通过 `make check-sdk`） |
| `SD-7` | `internal/infra` | `internal/infra/netguard/netguard.go:280` `sameOrigin` 缺少注释说明对空 scheme/host 与多尾点的宽松处理 | 维护者易误以为其与 RFC 严格同源一致并复用到凭据授权路径 | **`[x] 已结清`**（随 `#012` E4 补齐精确边界注释、25 样本三路契约测试并导出 `SameOriginStrict`） |

## 最终覆盖率、A1–A8 独立复核汇总与未验证平台（基线 `1b669a75`）

- **全项目覆盖率公式与结果**：
  - **分子**：`16` 组已全部迁移且经独立 Swarm 成员通过 A1–A8 复核 PASS（`E1, E2, E3, E5, E6, E7, E8, E9, E10, E11, E12, E13, E14, E15, E16, E17`）。
  - **分母**：`17` 组（固定基线 `1b669a75` 六域盘点可合并集合 `E`：`E1–E3, E5–E18`）。
  - **最终覆盖率**：**`16 / 17 = 94.1%`**（严格超过 `50%` 目标）。
  - **条件候选 `E4` 独立裁决**：25 样本三路矩阵实证 7 处真实策略分歧；保留 `netguard.sameOrigin` 宽松策略（结清 `SD-7`），收敛 `mcp/oauth` 与 `mcp/transport` 严格 RFC 同源 `2 → 1` 至 `netguard.SameOriginStrict`，不计入分子/分母以免膨胀口径。
  - **唯一余项 `E18` 说明**：3 处 `proc_windows.go`（`workspace/sandbox`、`lsp/transport`、`hooks`）的 Windows Job Object 进程树清理；因当前为 macOS 宿主无法真机实测 Windows Job Object 行为，有证据留作下批在 Windows 宿主实施与验证。
- **Swarm 内部独立复核与整改复测记录**：
  - 6 位未参与对应实现的独立复核员（`reviewer-e1-e2`、`reviewer-e3-e4`、`reviewer-e5`、`reviewer-core-pkg`、`reviewer-e9-e10`、`reviewer-e14`、`reviewer-e12-e17`、`reviewer-e13`）逐组执行 A1–A8 核查与 A8 两问演练。
  - 共触发 2 次 REOPEN 并全部整改复验转 PASS：
    1. **E1**：复核抓出 `scripts/ci/lib/check_imports.py` 中 `shell` 条目多添 1 条未用 `atomicfile` 边 → `coordinator` 删除后 `reviewer-e1-e2` 复验转 PASS。
    2. **E17**：复核抓出 `state_test.go` 缺少不同非空 `Handle` 断言与 `chat/composer/entry.go` 第 3 处内联手写比对 → `dedup-app-e12-e17` 补齐 `ui.NewTester` `Handle` 断言并收敛至真正 `3 → 1` → `reviewer-e12-e17` 复验转 PASS。
- **未验证平台与边界（诚实标注）**：
  - **真实 Windows OS 运行时**：`E1`/`E5` 的 Windows 瞬时锁重命名重试与 `E18` 的 Windows Job Object 在当前 macOS 宿主上已完成 `GOOS=windows GOARCH=amd64` 全包生产与测试交叉编译及可注入策略单测；**真实 Windows 内核运行行为标为待验证**，须在 Windows CI 或 Windows 真机上补跑 `go test ./internal/infra/storage/atomicfile` 及相关写盘/进程树测试。
- **终验全量门禁**：同一最终集成版本上 `make check`、`make check-sdk`、`make merge-parity`、`make race-changed` 全部 PASS（221 个双模块生产包、1,708 手写生产文件、最大单包 12/12、最大扇出 7/7、0 可读性违规、0 MyGo 陷阱违规）。
