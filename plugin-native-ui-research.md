# Plume 插件架构、重型模块外拆与原生 UI 路线调研记录

> 记录日期：2026-12-21（路径与 `mygo-tsx` 落地进展同步于 2026-12-22）
> 调研覆盖：
> 1. 重型内置功能（以 `plume.ssh` 为样本）走纯原生终端 + 声明式工作台外拆的源码深度调研与审计结论；
> 2. MyGo 上游原生插件讨论与 [`egoist/mygo-tsx`](https://github.com/egoist/mygo-tsx) 纯 Go 原生 UI 路线评估；
> 3. 现阶段架构决策、高收益局部清债项与未来迁移防耦合守则。

---

## 0. 阶段性架构决策（2026-12-21 拍板，2026-12-22 同步进展）

- **当前决策**：**暂缓外拆重型内置插件（如 SSH）**，先在本体内把核心功能与产品体验做扎实，同时收口本次调研挖出的局部架构债；外部原生 TSX 宿主（`presentation: "tsx"`）已于 2026-12-22 完成受控接入与 9 槽位契约统一，待 `egoist/mygo-tsx` 稳定发版并补齐死循环打断等准入条件后，再评估部分内置模块外拆。
- **暂定留存与潜在外拆分组（2026-12-22 讨论口径，尚未最终定案）**：
  - **倾向保留在本体**：`subagents`、`sidechat`、`spawnsession`、`sessions`、`web/browser`（涉及高频核心主链路与深度上下文协同，功能耦合度高）；
  - **可能按 `mygo-tsx` 逐步外拆（待定）**：其余独立能力模块（如 `ops/ssh` 等重型工具工作台），须待阶段三准入条件全部满足后再按维护总账逐项评估，当前不启动外拆。
- **2026-12-22 落地进展同步**：
  - 主仓已引入 `github.com/egoist/mygo-tsx`（`v0.0.0-20261220093749-6f10f026489e`，`MoeForge/moejs v0.1.1`）并建成 `internal/app/shell/pluginui/tsxhost/` 受控 TSX 宿主（当前放行 `market`/`local`/`env` 来源）；
  - `pkg/pluginapi.SupportsUISlotPresentation` / `TSXSupportedSlots()` 已作为唯一契约事实源统一清单校验与宿主挂载分发：`html` 与显式 `declarative` 覆盖 9 个 `IsMountableViewSlot`（含 `document_viewer`，不含 `modal`），`tsx` 覆盖 9 个槽位（含 `modal`，显式排除 `document_viewer`），`modal` 仅接受省略 `presentation` 的默认声明式或显式 `tsx`；对话流 4 类 TSX 卡片离屏卸载（`MarkCardVisible(false)`）与 `request_card` 清理均已打通；
  - `go.mod` 仍保留临时 `replace github.com/egoist/mygo => github.com/kittors/mygo` 且 `mygo-tsx` 尚无稳定 tag，重型内置模块暂缓外拆的总判断保持不变。
- **决策依据（两轮调研交叉印证）**：
  1. **走声明式 JSON 外拆成本与体验双承压**：为拆出单个重型终端工作台，需在主仓心脏位置永久维护一套高复杂度的跨进程二进制终端流与工作台声明式协议（多处核心文件已逼近 648–649/650 行红线），且声明式 UI 仍存在 5 处固有微交互差距；在尚未确定会承载多个同类市场插件前，按“降低维护成本”算总账不划算。
  2. **走 HTML WebView 会造成未来双倍返工**：隔离 WebView 虽已补齐官方 Satin 基础样式表（`internal/app/shell/pluginui/`），但多开内存成本与 macOS WebKit 显存问题（`#3344`/`#3381`）仍在，且若将来转向原生方案，当前为复杂功能写的 HTML 界面仍需重写。
  3. **上游原生路线已进入受控试点但尚未满足重型外拆准入门槛**：`egoist/mygo-tsx` 长期看能彻底解决“不塞本体 + 真 GPU 原生 + 复用 Satin 组件”，但目前仍无稳定 tag、上游死循环中断 Issue（`#2`）待关闭且 Plume `go.mod` 尚未切回上游 MyGo 主线。

---

## 1. 重型内置模块外拆深度调研（以 `plume.ssh` 为样本）

本节汇总对内置 `plume.ssh` 迁往插件市场仓库（`plume-plugins`、`com.plumeai.ssh`）的完整源码核查与独立审核结论。

### 1.1 现状盘点与核心边界

- **代码体量与跨层分布**：当前 `plume.ssh` 横跨 5 层，约 **55 个生产文件 / 20,826 生产行**（含测试 81 个文件 / 31,231 行）；其中手写 MyGo 原生 UI 约 7,000 行（已归口至 `internal/app/pluginviews/ops/ssh`，18 个生产文件），并向公共契约 `pkg/pluginapi` / `pkg/pluginsdk` 写入约 1,100 行 SSH 专属定义；是 `pluginops/` 中唯一一个单功能专属叶子。
- **右侧本地终端的边界结论**：`internal/app/panel/terminal` **应保留为主仓核心，不建议拆为外部市场插件**；无状态的纯终端色板与 `DarkMix` 插值工具函数已抽入 L2 `internal/ui/tokens/theme/terminal.go` 供本体与内置 SSH 共享，不下沉终端实例与页签生命周期。

### 1.2 若走“纯原生终端 + 声明式工作台”外拆，本体必须新增的 4 块底座能力

如果要在零 WebView 前提下用现有声明式架构承接重型终端工作台，Plume 主仓必须补齐以下 4 大块（其中第 1 块是唯一的高复杂度新重底座）：

1. **跨进程原生终端流与代际托管（核心重底座）**
   - 协议升至 `v2.9`，新增 `CapUITerminal` 能力与 `NodeTerminal`（仅限 `SlotPage` / `SlotPanel`）。
   - 控制面（stdio JSON-RPC：`OpTerminalAttach` / `OpTerminalReadTail`）与数据面物理隔离：采用本机回环 TCP（`127.0.0.1:0`）+ 256-bit 单次 token + 5B 二进制帧（`DATA` / `RESIZE` / `EXIT` / `CLOSE`），保持 `pkg/` 纯标准库零三方零 cgo。
   - **关键生命周期约束**：Attach 回调仅做准入与挂载绑定并立即返回，流生命周期绑定插件 `Server` 实例而非单次请求 `ctx`；存在活跃终端流时豁免 `onDemand` 60 秒空闲回收（保证切页不断连）；托管终端按 `pluginID + generation + streamID` 代际隔离回收，设单插件（16）与全局（32）活跃流配额，淘汰旧 `ptyRelay` / `io.Pipe` 层。
   - **安全与只读文本读回**：外部插件终端强制默认禁用剪贴板读写（OSC 52/5522）、压低 Kitty 图像缓存上限、输入层硬拦截 `ReadOnly`（插件无权放宽）；提供有界行数/字节上限的 `OpTerminalReadTail` 直接读取 MyGo `curTerm.Text()` 已解析可见末尾文本（避免原始 PTY ANSI 光标/进度条乱码），再经插件凭据脱敏后供 AI 使用。
2. **声明式工作台 UI 积木**
   - `Document.Layout: "workbench"`（取消外层 `NativeScroll` 与 880px 宽限，高度贯通至内部面板与终端）、`NodeSplit`（水平/垂直分割、比例与折叠）、`TabSpec`（`CloseActionID` 与状态色点 `Tone`）、`Node.ContextMenu`（≤ 12 项，复用既有动作与手势校验），并同步补齐 `pkg/uischema` 与 `pluginsurface` 全链路 9 处节点递归遍历。
3. **受控本地文件选择与拖放授权**
   - 以 `HostActionPickPaths`（文件/目录单多选，逐项手势授权与取消回收）直接替换旧 `HostActionPickDirectory`（需跨仓协同升级 `com.plumeai.screenshot`）。
   - `NodeFileDrop` 新增 `Mode: "paths"` 并支持包裹子节点（与现有受控图片导入 `image_ref` 严格隔离，校验真实 OS 拖拽手势、规范化路径、拒绝非常规设备/越界符号链接与 `DataDir` 等敏感路径、限 64 文件、按代际授权）。
4. **独立页专属 AI 助手与本体审批收敛**
   - 清单 `UISlotDecl.Assistant`（`Placeholder` / `DisableLocalShell` / `LockPermissionAsk`）复用宿主本体 `chattranscript.ChildPane`（`ClaimApprovals: true`、`HidePermission: true`）。
   - 利用既有 `session.CreateOptions.PermissionMode = "ask"` 单向收紧机制，确保专属助手在任意全局权限档位（含「完全访问」「帮我批准」）下均锁定「请求批准」档，每条远端执行工具调用经 `approval.request(ForceHuman: true)` 必弹宿主受保护原生审批卡与桌面通知。
   - `ToolDef.OwnedSessionOnly` 接入 `ToolMeta` 及动态 `tools.sync`（禁止动态同步放宽静态约束）；新增严格受限的 `target: "owned"` 投递通道（6 项硬校验，解析失败直接报错、严禁回落主对话）。

### 1.3 源码审计暴露的工程现实与认知纠偏

- **主仓热点包门禁水位**：`pkg/pluginapi`（已于 2026-12-22 压松至 19/20 文件并冻结单插件设备契约上限）、`pkg/uischema/slots.go`（648/650 行）、`internal/plugin/runtime/ui_bridge.go`（649/650 行）、`internal/ui/engines/pluginsurface`（19/20 文件，另含 `widgets/` 5 文件）、`internal/app/shell/pluginui`（20/20 文件，多个核心文件贴近 650 行上限），强行往现有声明式链路上堆大型能力仍需大量腾挪。
- **加密持久化载荷上限**：插件私有主机库若外迁，不可将整库一次序列化加密（受宿主 `Seal/Unseal` 256 KiB 上限约束），必须按单条记录或敏感凭据字段分条加密。
- **安全与信任边界纠偏**：
  - 现有内置 `RunCommand` 的核心防护是强制人审与发前复核（租约、活动连接、主机身份、公钥指纹，结果未知绝不自动重试），**并不存在**独立的“危险命令分类拦截器”。
  - SSH 引擎迁入独立外部进程后，宿主只能在 Agent 调度层与 `approval.request` 把关，无法在进程外物理拦截拥有网络权的外部进程绕过，需依靠官方市场代码审计与能力清单透明兜底。

### 1.4 改成声明式市场插件后的真实 UI 与交互差距（源码核实）

声明式 `pluginsurface` 底层渲染的是 Plume 同一套原生 `atoms`/`molecules` 组件和主题，核心体验（原生终端画布、主题/字体、右侧本体 AI 助手、5 秒监控条、本地搜索过滤、分组折叠、SFTP 建目录与拖拽上传、弹窗测试连接、整体视觉风格）基本一致。

**源码核实真正会存在的交互差异仅 5 处：**

| # | 差异项 | 根因与取舍性质 |
| :--- | :--- | :--- |
| 1 | 密码/口令框缺少“眼睛显隐”切换按钮 | **【已于 2026-12-22 补齐】** `internal/ui/engines/pluginsurface/render_controls.go` 已为 `Secret: true` 输入框补齐眼睛显隐切换按钮及中英动态多语提示，零协议改动，所有声明式插件受益 |
| 2 | 主机列表缺少悬停右侧滑出 3 按钮动效与上下方向键 + Enter 导航 | `pkg/uischema` 仅有静态 `Row` + `Button`，缺乏 `ListBox` 焦点管理与 hover-actions 原语 |
| 3 | SFTP 抽屉缺少 `F2` 行内原位改名与 `Delete` 快捷键 | 通用声明式 `Table` 刻意不做行内变输入框和自定义行热键（避免与全局热键及同页原生终端按键冲突），改为右键菜单/按钮触发 |
| 4 | AI 命令审批卡无法在卡内直接编辑修改命令文本 | 统一走宿主本体 `ApprovalRequest` / `chat_tools_approval.go` 的主动取舍（仅预览 + 批准本次 / 拒绝，不另造第二套审批卡） |
| 5 | 超大数据量依赖搜索、分组折叠与分页 | 跨进程 JSON 序列化防卡顿护栏：`page_sidebar` 128 节点、表格 200 行、最多 12 个终端页签 |

### 1.5 维护总账结论

如果 Plume 短期内并不会在市场里承载多个重型原生终端/工作台插件，仅为了搬走 1 个边界清晰且稳定运行的 SSH，在主仓最核心的运行时永久多背数千行跨进程二进制流与工作台声明式协议，还要重写约 7,000 行 UI 并长期维护双仓协同发版——**按“降低维护成本”来算，这笔账是亏的**。

---

## 2. MyGo 上游原生插件与 `egoist/mygo-tsx` 调研（已验证事实）

> 注：`egoist/mygo` 未开启 GitHub Discussions，以下全部核对自 Issues 与相关仓库源码。

### 2.1 第三方 Go 原生插件：官方明确不做运行时隔离

- **Issue**：[`egoist/mygo#1422`](https://github.com/egoist/mygo/issues/1422)（*Proposal: a trust model for third-party plugins with native UI*，已关闭）
- **定调**：Go 代码编译进同一进程拥有同等权限，MyGo 不会在运行时构造 Go 插件信任边界；依赖审查靠 `go.sum` 和代码审阅。MyGo 唯一划出的运行时隔离边界是 WebView 的 `PageOptions.Untrusted` + 自定义协议 + 显式绑定方法。

### 2.2 关键突破：纯 Go JS/TS 虚拟机直驱 MyGo 原生控件（`egoist/mygo-tsx`）

- **Issue**：[`egoist/mygo#3227`](https://github.com/egoist/mygo/issues/3227)（已关闭，于 2026-12-20 拆分为官方独立仓库）
- **仓库**：[`github.com/egoist/mygo-tsx`](https://github.com/egoist/mygo-tsx)（核对提交 `6f10f02`，MIT 协议，约 1.47 万行，纯基于 MyGo 公开 API，尚无正式 tag）
- **底层引擎**：[`github.com/MoeForge/moejs`](https://github.com/MoeForge/moejs)（`v0.1.1`），纯 Go、零 cgo（`CGO_ENABLED=0`）的 JS/TS 字节码虚拟机。

**已验证核心能力与实测数据：**

1. **真 GPU 原生渲染，非 WebView**：直接驱动 MyGo retained `package ui` 控件树，无 WebView、无虚拟 DOM、UI/状态路径无 JSON 序列化、运行时无需 Node/Bun。
2. **响应式直连原生**：`createSignal` / `createMemo` / `createEffect` 直接映射 MyGo `ui.Signal` / `ui.Memo` / `ui.Effect`，Go 与 TSX 可通过 `tsx.BindSignal` 共享同一个信号；hover/pressed/布局/滚动/渲染 100% 跑在 Go 侧，滚动与静止帧零 JS 执行。
3. **实测性能与内存**：
   - 作者在 Apple M5 上测试按钮点击更新约为纯 Go 速度的 **93%**，TS 调 Go 约 **13–19 ns**。
   - 社区开发者 `@xueelf` 在 Apple M4 上实测创建 **50 个隔离 `moejs` 运行时**：总物理内存仅增 **1.89 MiB**（对比 Lua 5.5 为 1.38 MiB），总加载耗时 **2.20 ms**，轮询调用全部 50 个耗时 **1.83 µs**（对比 Lua 12.71 µs）；但单次跨界传递 4 KiB 中英混合字符串偏慢（272 µs vs Lua 74 µs）。
4. **完整原生控件 + 自定义 GPU 绘制 + 嵌入宿主 Go 控件**：
   - 内置布局与交互控件：`Column`、`Row`、`Box`、`ZStack`、`ScrollView`、虚拟列表 `List`、`Show`、`For`、`Spacer`、`Divider`、`Text`、`Button`、`PrimaryButton`、`Badge`、`Link`、`Spinner`、`ProgressBar`、`Meter`、`Avatar`、`TextInput`、`SearchField`、`NumberInput`、`EditableText`、`Checkbox`、`Switch`、`Toggle`、`Radio`、`RadioGroup`、`Slider`、`StepSlider`、`Stepper`、`Rating`、`Select`、`Segmented`、`Tabs`、`TabPanels`、`Accordion`、`Dialog` 等；支持完整 `Style`、`BoxShadow`、指针/键盘/滚轮事件与 `<Canvas>`（直调 `ui.Painter`）。
   - 支持 `app.Component` / `tsx.TypedComponent`：可将 Plume `internal/ui` 已打磨好的 Satin 原生引擎（`markdown`、`codeview`、`diffstream`、`table`、`overlay`、`richinput`、`annotate` 等）封装为强类型 JSX 标签暴露给插件复用。
5. **插件会话模型、动态加载与开发体验**：
   - `app.Start()` 运行常驻后台 `main.ts`（独立事件循环至 `app.Close()`），每个 `app.View("panel.tsx")` 拥有独立隔离上下文并在面板关闭时释放，经 Go 侧共享状态。
   - 支持运行时加载 `.tsx` / `.ts` 源码或 `.moebc` 字节码；默认无 `fetch` / `WebSocket` 等全局权限，只能调宿主显式绑定函数，支持 `MemoryLimit`。
   - 开发模式支持毫秒级原生热重载（免重启 Go，报错以内联错误面板展示并自动恢复）；`mygo-tsx generate` 自动导出宿主全部绑定 API 与自定义组件的 `.d.ts` 类型定义。

### 2.3 编译期模板语法与其他相关 Issue

- **编译期语法不适用运行时插件**：[`#1457`](https://github.com/egoist/mygo/issues/1457)（`.view`，OPEN `reconsider-later`）与 [`#4177`](https://github.com/egoist/mygo/issues/4177)（JSX 编译到 Go，已关闭）均属编译期代码生成，无法用于外部动态插件。
- **macOS WebView 内存问题（与当前 `html` 路线直接相关）**：
  - [`#3344`](https://github.com/egoist/mygo/issues/3344)（OPEN，修复推进中）：macOS 下 `ScrollToContainer: true` 的长 WebView 会让 WebKit 整页铺 tile，图形内存可飙至 ~581 MB（Plume 在 `internal/app/shell/pluginui/theme_sync.go` 对 `settings` 与卡片位启用了该项，需跟进上游修复）。
  - [`#3381`](https://github.com/egoist/mygo/issues/3381)（OPEN，修复推进中）：macOS 隐藏态 `ui.WebView` 因仅设 `setHidden:` 未移出视图树导致 WebKit 不回收内存；上游正推进 `removeFromSuperview` 修复。

### 2.4 `mygo-tsx` 在 Plume 中的定位与已落地契约边界

- **双层混合架构**：保留现有受控 Go 子进程后端（`runtime: "native-bin"` + `ProcessLauncher` + `CapabilityRouter`）守住文件/网络/命令安全隔离，前端已新增 `presentation: "tsx"` 真原生视图层（`internal/app/shell/pluginui/tsxhost/`），通过绑定 RPC 与 Signal 通信。
- **三档插件 UI 分工与唯一契约矩阵（`pkg/pluginapi.SupportsUISlotPresentation`）**：
  - `declarative`（声明式 JSON，显式声明覆盖 9 个 `IsMountableViewSlot`，含 `document_viewer`，不含 `modal`；`modal` 省略 `presentation` 时默认走声明式）：简单设置页、开关表单、轻量信息卡片；
  - `tsx`（`mygo-tsx` 原生视图，覆盖 9 个槽位：`page`/`panel`/`settings`/`modal`/`tool_card`/`request_card`/`code_block`/`agent_delivery`/`conversation_card`，显式排除 `document_viewer`）：主力业务插件，要求原生质感、精细交互、复用 Satin 引擎、低内存；
  - `html`（隔离 WebView + Satin CSS，覆盖 9 个 `IsMountableViewSlot`，含 `document_viewer`，不含 `modal`）：需要复用现成重型 Web 生态（PDF/只读本地文件流预览、白板、成熟图表库等）的插件。
- **能力边界**：插件 UI 层写 TypeScript/TSX 而非 Go；不替代后端进程与能力网关隔离。

### 2.5 当前可用性与上生产的 4 个硬门槛

> 核查 `MoeForge/moejs` 源码（`runtime.go`、`context.go`）已证实：底层虚拟机**已原生支持** `Runtime.Interrupt(...)`、`Runtime.RunContext(ctx, fn)` 协作式超时中断、`MemoryLimit` 和 `DisableDynamicCode`（禁 `eval`），底座无先天硬伤。

当前仍存在 4 项阻断直接上生产的已验证门槛：

1. **0 个正式版本（无 tag）**：2026-12-20 刚拆仓，作者明确提醒首版前 API 仍会变动。
2. **死循环中断尚未接通（实锤 Bug）**：[`egoist/mygo-tsx#2`](https://github.com/egoist/mygo-tsx/issues/2)（OPEN）已复现 `App.Close()` 无法打断 `App.Call()` 中的 `while (true) {}` 死循环，导致单核 100% 占满、调用永不返回；且 TSX 事件回调跑在 UI 主线程，开放给第三方插件前必须具备超时打断保护。
3. **MyGo 依赖版本未对齐**：`egoist/mygo-tsx` 依赖上游 `v1.0.0-beta.14.0.20261220081142-cd3ee57cb873`（12-20），而 Plume 当前 `go.mod` 通过 `replace` 临时指向 `github.com/kittors/mygo v1.0.0-beta.14.0.20261218153539-a1b22b435909`（12-18）。
4. **分发与打包限制**：`.moebc` 预编译字节码严格绑定宿主构建时的 `moejs` 版本（跨版本拒载，市场分发大概率需发 `.tsx` 源码并保留 ~1 MB 编译器）；且 [`egoist/mygo-tsx#3`](https://github.com/egoist/mygo-tsx/issues/3)（OPEN）暂不支持按包名直接解析 `node_modules`，第三方 npm 依赖目前须插件侧先打包（bundle）。

---

## 3. 现阶段高收益“局部清债”清单（不拆插件也能立刻做）

本次调研在主仓与市场仓挖出了 5 项不依赖大拆分、投入小收益高的具体缺陷与收敛项，可在完善功能期间按优先级逐个落地：

1. **【高优安全 Bug · 已完成】修复本机 Shell 隔离漏拦**：`internal/app/shell/pluginops/collab/role_policy.go` 已改为按真实内置工具元数据（`Builtin: true` 或 `Plugin: "plume.tools"`）拦截 `bash`、`powershell`、`monitor`、`bash_output`，并补齐基于真实注册表的回归单测。
2. **【契约解耦与镜像守门 · 已完成】剥离被 Web/Browser 误复用的公共校验函数**：已将通用校验原语抽入 `pkg/internal/manifestcheck/view_validate.go`，消除 `views_device_{web,browser}.go` 对 SSH 校验文件的跨文件引用，合并 `errors.go` 至 `wire.go` 将 `pkg/pluginapi` 压松至 19/20 文件，并新增 `pkg/pluginapi/views_boundary_test.go` 与 `internal/app/shell/builtin_dto_parity_test.go` 守门契约解耦与跨层镜像 DTO 对齐。
3. **【内部收敛 · 已完成】抽离纯终端主题工具**：已将无状态终端色板与 `DarkMix` Oklab 插值抽入 L2 `internal/ui/tokens/theme/terminal.go`（修正原笔记中的 `state/kit` 路径，零放宽导入白名单），由 `internal/app/panel/terminal` 与 `internal/app/shell/pluginops/ssh` 共用，并删除 `internal/app/pluginviews/ops/ssh/term_theme.go` 中的重复派生逻辑。
4. **【内部收敛 · 待评估】SSH AI 审批收口到本体能力**：评估将内置 SSH 的 AI 命令审批直接收敛到宿主本体 `approval.request` + 会话单向锁 `ask` 档（需先拍板“卡内原位改命令”与“复用统一审批卡”的交互取舍）。
5. **【零风险顺手补齐】**：
   - **【已完成】** 在 `internal/ui/engines/pluginsurface/render_controls.go` 为 `Secret: true` 的声明式输入框补齐密码显隐切换按钮、卸载复位与动态切语支持（零协议改动）；
   - **【待外部仓跟进】** 清理外部市场仓 `plume-plugins/tools/market` 中已失效的 `RuntimeNode` 死代码分支（不属当前主仓范围）。

---

## 4. 暂缓外拆期间的防耦合守则（确保将来拆得动）

在本体内继续完善功能期间，守住以下 3 条低成本边界，避免功能与本体长死、导致将来切 `mygo-tsx` 时拆不动：

1. **领域逻辑与 UI 分离，状态走清晰接口**：每个要完善的功能尽量收在独立子包内，通过明确的服务接口、事件或 Signal 与外部协作，**严禁顺手读取或修改 `internal/app/state` 及其他业务域的内部私有字段**——确保将来外拆时 Go 业务逻辑几乎可直接迁成插件后端，只需替换前端展示层。
2. **通用精细控件沉淀进 `internal/ui/`**：完善功能时打磨出的可复用原生交互组件（工具条、表格、Diff、批注、复杂输入等），按规范零业务依赖沉淀进 `internal/ui/{atoms,molecules,engines}`——将来接入 `mygo-tsx` 时直接通过 `TypedComponent` 零改造暴露给插件复用。
3. **守住仓库既有门禁与体积红线**：在既有核心模块与存量内置插件内完善功能，不新开旧形态内置插件突破 `maxLegacyBuiltinPlugins` 等冻结上限；严格控制单包 ≤ 20 文件、单文件 ≤ 650 行。

---

## 5. 未来重启拆插件的推进路线与准入清单

### 阶段一：当下（本体完善 + 局部清债）
- 在本体内按第 4 节防耦合守则完善核心功能，并落地第 3 节现网安全 Bug 修复与高收益收敛。
- 现有轻中度外部插件继续按 `declarative` 与隔离 `html`（官方 Satin 基础样式表）推进，同时跟进 MyGo 上游 `#3344` / `#3381` 修复。

### 阶段二：受控 TSX 宿主初版落地与验证（已完成）
- 已在主仓接入 `egoist/mygo-tsx`（`internal/app/shell/pluginui/tsxhost/`，15 个生产文件），完成主题/语言/减动效 Signal 同步、表单/弹窗/基础原生组件封装、9 槽位契约矩阵统一、4 类对话流卡片离屏卸载与零外部目录契约矩阵测试。

### 阶段三：全面放开 `presentation: "tsx"` 并评估重型外拆（Go / No-Go 准入条件）
全部满足后再作为重型内置模块外拆与第三方市场默认主力形态开放：
- [ ] `egoist/mygo-tsx#2` 修复，实测异常死循环（后台调用与 UI 事件回调）可在可控时间内安全打断、不卡死 Plume 主窗口。
- [ ] `egoist/mygo-tsx` 发布首个稳定 tag，Go/TSX 核心绑定 API 冻结。
- [ ] Plume `go.mod` 已同步回上游 MyGo（移除临时 `github.com/kittors/mygo` replace 偏差）。
- [ ] 明确外部插件分发规范（源码 vs bundle、版本兼容策略及 `.d.ts` SDK 自动生成与发布流程）。
