# Plume v2 插件开发最佳实践与避坑指南（v2.15）

本指南面向**不持有 Plume 宿主源码**的外部插件开发者与 AI 编程助手，汇总官方市场 20 款生产插件在多次协议演进与真机迭代中验证过的架构取舍、保留模式 TSX 铁律、Go 后端并发范式与发版检查项。

外部插件只依赖三个公开契约面：
- **Go 纯标准库 SDK**：`github.com/wJiaaa/plume/pkg`（含 `pluginapi`、`pluginsdk`、`uischema` 与内存假宿主 `pluginsdk/plugintest`，最低 Go `1.22.0`，零第三方依赖、零 cgo）。
- **原生 TSX / 隔离 HTML 视图运行时**：`mygo/ui`、`mygo/go`（`presentation: "tsx"`）或 `window.plume` Bridge（`presentation: "html"`）。
- **开发者命令行工具**：随桌面端自动释放至 `<DataDir>/bin/plume-plugin`（默认 `~/.plume-mygo/bin/plume-plugin`，支持 `PLUME_MYGO_HOME` 覆盖）。

> **关联规范**：完整线协议帧格式、能力枚举与清单字段定义见 [Plume 插件体系 v2 规范](./v2.md)；拦截器、定向回调、会话事件与实时运行态帧的详细载荷 Schema 见 [插件钩子、回调、事件与实时流架构指南（v2.15）](./hooks-and-events.md)。

---

## 1. 架构选型：激活时机与 UI 轨道

动手写代码前先定好进程激活策略和界面渲染轨道，这两项决定了插件的资源配额与审核准入边界。

### 1.1 默认 `onDemand` 懒启动，克制申请 `onStartup`

宿主全局同时常驻的 `onStartup` 插件上限默认为 **12 个**。外部插件应默认声明 `"activation": { "mode": "onDemand" }`：

- `onDemand` 插件在首次命中工具调用、`/` 命令、同步拦截钩子、UI 表面挂载、跨插件服务调用、宿主定向回调（`alarm.fired` / `notification.clicked` / `shortcut.triggered` / `turn.recovered`）或归属会话事件时由宿主自动冷启动，并在无活跃 UI 且空闲 60 秒后优雅回收。
- 定时任务不需要为了等闹钟而常驻后台，注册 `alarms.manage` 能力与 `callbacks: ["alarm.fired"]` 即可由宿主准点唤醒。
- 只有模型供应商源（`providers: true`）、全量会话实时观察（`observe: "all"`）、Steward 会话代管（`manage: "sessions"`）或必须维护外部长连接守护的场景，才申请 `onStartup` 并填写 `reason`。

### 1.2 三条 UI 轨道按职责选型

不要把所有界面都做成整页视图，也不要为简单原生列表开启重型 WebView：

| 轨道 | 适用槽位与预算 | 选型判断标准 |
| --- | --- | --- |
| **原生 TSX 轨道**<br>`presentation: "tsx"` | 覆盖 **10** 个视图槽位：`page`、`page_sidebar`、`page_header`、`panel`、`settings`、`modal`、`tool_card`、`request_card`、`code_block`、`conversation_card`（单表面 JS 堆上限 32 MiB，`ui/` 脚本总计 ≤ 4 MiB） | **常规交互界面的默认首选**。直接编译为宿主原生 GPU 保留模式节点，零 WebView 进程开销，与主界面共享 Satin 主题动画、弹性滚动物理与原生浮层守卫。注意外置 `modal`、`page_sidebar` 与 `page_header` **仅支持** `"tsx"` |
| **原生轻槽位**<br>`pkg/uischema` | 覆盖 **15** 个声明式轻槽位（`session_mark`、`rail_meter`、`sidebar_footer_item`、`composer_chip`、`native_settings` 等，单文档上限 64 KiB）及 `tool_line` / `skin` / `reply_transform` | **高频微控件首选**。状态指示灯、会话行徽标、输入框快捷胶囊、极简键值设置项直接由 Go 后端 `host.PublishDocument` 推送或静态清单求值，零前端脚本 |
| **隔离 HTML 轨道**<br>`presentation: "html"` | 覆盖 **8** 个可挂载视图槽位（含 `document_viewer`，**不含** `modal`、`page_sidebar` 与 `page_header`，单窗对话流活跃 WebView 上限 4、面板/独立页全局 LRU 上限 6） | **仅用于两类场景**：① 依赖 `/__plume_file` 本地只读文件流的 `document_viewer`（该槽位仅支持 `"html"`）；② 强依赖现成重型 Web 生态库（复杂 Canvas 图表、WebGL 编辑器）且无法用原生组件组合实现的视图 |

---

## 2. MyGo 保留模式 TSX 六条实战铁律

`mygo-tsx` 不是虚拟 DOM 框架。它只借用了 JSX 语法，底层直接把组件挂载成 Go 侧的保留模式（Retained Mode）原生节点树，响应式信号直接绑定到单个样式属性或文本节点上，**零虚拟 DOM Diff，空闲与滚动帧零 JS 执行**。用 React / Web DOM 习惯写 `mygo-tsx` 是外部插件最集中的缺陷来源。

### 铁律 1：组件函数只运行一次，动态读取必须包裹在函数闭包内

组件函数在挂载期执行一遍后就不再重跑。任何在函数顶层或 JSX 属性位置直接求值的 `sig()`，都会在首帧被拍平成静态常量；反过来，如果某个组件属性期待动态取值函数而你裸传了未加括号的 prop 函数引用，编译器又可能把它当成静态值处理。

```tsx
// ❌ 反例 1：挂载期直接求值，后续 count 或 theme 变化时界面永远停在首帧
<Text style={{ color: th().ink }}>{count()}</Text>

// ❌ 反例 2：裸传外层函数引用，跨组件透传时容易漏掉响应式求值包装
<PlumeTextField value={props.searchQuery} />
<Show when={props.hasActiveFilter}>...</Show>

// ✅ 正例：所有随信号变化的文本、样式字段与控制流条件统一写成 () => ... 内联闭包
<Text style={{ color: () => th().ink }}>{() => String(count())}</Text>
<PlumeTextField value={() => props.searchQuery()} onChange={props.onUpdateSearch} />
<Show when={() => props.hasActiveFilter()}>...</Show>
```

同样不要在 `createEffect` 同步体内无条件改写刚被外层订阅的信号引发循环触发；派生状态优先用 `createMemo(() => ...)`。

### 铁律 2：理解两阶段滚轮分发，用底层 `disabled` 级联隔离被遮挡视图

在浏览器 DOM 里，滚轮先驱动内层滚动容器，处理完才向外冒泡，因此很多开发者习惯在全屏详情层外围写 `onScroll={() => true}` 和 `onClick={() => {}}` 当遮罩挡板。

**MyGo 的滚轮分发顺序与 DOM 相反，分两轮由内向外遍历父链**：
1. **Pass 1（前置自绘抢占）**：从命中节点向根逐级调用自定义 `OnScroll`。只要路径上**任何一个祖先**返回 `true`，引擎立刻判定该控件（例如自绘缩放画布或终端）已接管滚轮并终止本轮事件，**根本不会进入 Pass 2**。
2. **Pass 2（原生滚动容器）**：Pass 1 无人拦截时，才由内向外驱动 `<PlumeScrollView>` / `<ScrollView>` 执行原生平滑滚轮滑行与触控板位移。

`<PlumeScrollView>` 在正常中段滚动时会在 Pass 1 返回 `false` 交棒给 Pass 2。如果在它的外层容器上挂 `onScroll={() => true}`，Pass 1 冒泡到外层时就会把滚轮事件直接吞掉，导致内层滚动区彻底卡死。同时，手挂 `onClick`/`onScroll` 挡板既会把整个前景背景标成伪可点击节点，也挡不住键盘 `Tab` 焦点穿透到底层不可见的输入框与卡片。

当全幅前景层（如详情页）覆盖在保活底层视图（如相册网格，为保留滚动偏移和共享元素动画坐标而未卸载）之上时，**标准解法是在状态源头让被遮挡的底层根节点 `disabled`**：

```tsx
// ❌ 反例：底层保持活跃，靠前景外层挂 onScroll={() => true} 挡事件
// 后果：Pass 1 吞掉滚轮导致详情右侧 PlumeScrollView 完全无法滚动，且按 Tab 焦点会穿透到底层列表
<Box style={{ position: "relative", width: "fill", height: "fill" }}>
  <AlbumGrid />
  <Show when={() => Boolean(openItem())}>
    <Box
      key="detail-overlay"
      onClick={() => {}}
      onScroll={() => true}
      style={{ position: "absolute", top: 0, left: 0, right: 0, bottom: 0, zIndex: 30 }}
    >
      <PlumeScrollView style={{ width: "fill", grow: 1, minHeight: 0 }}>...</PlumeScrollView>
    </Box>
  </Show>
</Box>

// ✅ 正例：被遮挡时在底层根节点挂 disabled（配 disabled: { opacity: 1 } 防过渡帧半透明），前景保持纯净
// 效果：引擎级联切断底层点击、悬停、滚轮、右键菜单与 Tab 焦点，100% 保留底层滚动偏移与元素 bounds()
<Box style={{ position: "relative", width: "fill", height: "fill" }}>
  <Column
    key="album-layer"
    disabled={() => Boolean(openItem())}
    style={{
      position: "absolute",
      top: 0,
      left: 0,
      right: 0,
      bottom: 0,
      disabled: { opacity: 1 },
    }}
  >
    <AlbumGrid />
  </Column>

  <Show when={() => Boolean(openItem())}>
    <Box
      key="detail-overlay"
      style={{
        position: "absolute",
        top: 0,
        left: 0,
        right: 0,
        bottom: 0,
        zIndex: 30,
        background: () => th().shell,
      }}
    >
      <PlumeScrollView style={{ width: "fill", grow: 1, minHeight: 0 }}>...</PlumeScrollView>
    </Box>
  </Show>
</Box>
```

如果是窗口级弹窗或确认框，直接使用 `<PlumeDialog>`、`<PlumeConfirmDialog>` 或 `<PlumeLightbox>`，宿主底层通过原生 `.Modal()`（`inertRoots`）自动冻结背景树，无需手写遮罩层。

### 铁律 3：纵向 Flex 容器与 `maxHeight` 抽屉内的滚动区尺寸写法

在纵向 `<Column>`（包括带顶栏/底栏的侧边面板，以及窄屏下仅设了 `maxHeight` 而无固定 `height` 的底部抽屉）里放置 `<PlumeScrollView>` 时，统一给滚动视图设置 `grow: 1, minHeight: 0`，并保证它的所有弹性父级容器也带有 `minHeight: 0`：

```tsx
<Column style={{ width: 340, height: "fill", minHeight: 0 }}>
  <Row style={{ width: "fill", height: 40, noShrink: true }}>...</Row>
  <PlumeScrollView
    key="inspector-scroll"
    topInset={4}
    bottomInset={4}
    style={{ width: "fill", grow: 1, minHeight: 0 }}
  >
    <Column style={{ width: "fill", padding: 16, gap: 12 }}>...</Column>
  </PlumeScrollView>
</Column>
```

不要在已有同级头部行的 `<Column>` 内给 `<PlumeScrollView>` 写 `height: "fill"`（相当于 `100%` 父内容区高度，会把底部挤出视口导致滚不到底）；也不要在对话流卡片槽位（`tool_card`、`request_card`、`conversation_card`）内部再嵌套独立纵向滚动条，卡片高度应随内容自然展开或用 `<PlumeCollapse>` 折叠。

### 铁律 4：独立页保活（`PageKeepAlive`）期间按可见性降载

宿主为主窗口的外部 TSX 独立页（`page` 及配套 `page_sidebar` / `page_header`）维护最多 4 页、空闲 5 分钟回收的 LRU 保活池。用户从你的插件页切回主对话时，**插件表面不会立刻卸载，只会把共享信号 `surfaceVisible` 置为 `false`**。

所有含定时刷新、状态轮询或高频计算的视图都必须联动 `surfaceVisible`、`windowActive` 与 `windowHidden`：
1. `surfaceVisible() === false` 或 `windowHidden() === true` 时暂停主动轮询，稳态保持 `0fps` 零空转。
2. 监听 `surfaceVisible` 从 `false` 切回 `true` 的边沿，静默触发一次增量刷新，把用户离页期间产生的新数据同步上屏。
3. 所有 `setInterval`、`setTimeout` 与 `onEvent(...)` 订阅必须在 `onCleanup` 中显式注销。

```tsx
const [surfaceVisible] = useSignal<boolean>("surfaceVisible")
const [windowHidden] = useSignal<boolean>("windowHidden")

let disposed = false
const unsub = onEvent("items.updated", () => {
  if (!disposed && surfaceVisible()) void refreshList(true)
})

let prevVisible = surfaceVisible()
createEffect(() => {
  const vis = surfaceVisible() && !windowHidden()
  const was = prevVisible
  prevVisible = vis
  if (vis && !was && !disposed) {
    void refreshList(true)
  }
})

onCleanup(() => {
  disposed = true
  unsub?.()
})
```

### 铁律 5：优先组合 `Plume*` 原生组件与共享信号，遵守静态安全红线

宿主向所有 TSX 表面暴露了完整的原生组件库与实时环境信号，切换明暗主题或系统“减弱动态效果”时由底层零重建平滑插值：

- **11 个共享信号（`useSignal<T>(name)`）**：`theme`（Satin 语义色板与圆角 token）、`darkMode`、`locale`（`"zh-Hans"` / `"en"`）、`reducedMotion`、`pointerCursor`、`sessionId`、`windowActive`、`windowHidden`、`surfaceVisible`、`surfaceWidth`、`surfaceHeight`。
- **核心 `Plume*` 原生组件（`import { ... } from "mygo/go"`）**：
  - **基础与展示（16）**：`PlumeButton`、`PlumeIconButton`、`PlumeButtonGroup`、`PlumeSegmented`、`PlumeSegmentedBar`、`PlumeSwitch`、`PlumeBadge`、`PlumeCard`、`PlumeCallout`、`PlumeIcon`（支持 `spin`、`rotate`、`brand:<id>`、`file:<path>`）、`PlumeEmptyState`、`PlumeScrollView`、`PlumeCollapse`、`PlumeSkeleton`、`PlumeMarkdown`、`PlumeGradient`（纯 GPU 线性渐变，零 CPU 遮罩）。
  - **表单输入（4）**：`PlumeTextField`（支持 `multiline`、`submitOnEnter`、`password`、`clearable`、`onEscape`/`onArrowUp`/`onArrowDown`）、`PlumeSelect`、`PlumeNumberField`、`PlumeSlider`。
  - **浮层、快捷键与分栏（6）**：`PlumeDialog`、`PlumeConfirmDialog`、`PlumePopover`、`PlumeContextMenu`、`PlumeKeyScope`（局部焦点快捷键作用域，自动避让输入框）、`PlumeResizer`（基于窗口绝对坐标的分栏拖拽条，支持贴边叠加与双击复位）。
  - **媒体与文件（5）**：`PlumeImageRef`（支持 `media://` CAS 缩略图与 `fallbackRef` 零白闪回退）、`PlumeImageFlight`（跨容器共享元素飞行过渡）、`PlumeLightbox`（全窗口缩放批注灯箱）、`PlumeFileDrop`、`PlumeFileDropZone`。
  - **重型内嵌引擎（3）**：`PlumeChatPane`（绑定插件专属子会话，支持 `<PlumeChatSlot>`）、`PlumeDiff`（原生语法高亮 unified/split 差异视图）、`PlumeTerminal`（对接 `terminal.stream` 双向流控终端）。
  - **多 Agent 工作台原语（14，v2.15）**：`PlumeComposer`、`PlumeComposerSlot`、`PlumeComposerToolButton`、`PlumeInlineConfirm`、`PlumeRequests`、`PlumeTurnTools`、`PlumeListRow`、`PlumeSentAttachments`、`PlumeAttachmentStrip`、`PlumeBackToBottom`、`PlumeSessionMarkdown`、`PlumeModelBadge`、`PlumePanelScopeHost`、`PlumePageHeader` 等（与 `UISlotPageHeader` 及局部总线配合支撑外置协作工作台）。

复用 `<PlumeDialog>`、`<PlumeConfirmDialog>`、`<PlumePopover>` 与 `<PlumeContextMenu>` 有一个关键隐性收益：它们打开时会自动向宿主登记子弹层守卫（`SetSurfaceOverlayOpen`），用户按 `Escape` 时只会关闭当前菜单或弹窗，不会误把外层侧边面板或设置页一并关掉。手写绝对定位浮层没有这层宿主联动。

同时，`plume-plugin check` 与宿主加载器执行同构的 **TSX 静态安全预检**，触碰以下任一红线会在校验与加载阶段直接拒载：
- 禁止导入 `mygo/app`，禁止从 `mygo/ui` 或 `mygo` 使用默认导入、`import *` 命名空间导入，或导入 `clipboard`、`openURL`、`openPath`、`revealInFinder`、`setTheme`、`notify`、`sendNotification`、`onShortcut`、`registerShortcut`、`unregisterShortcut`、`useWindow`、`toast`、`toastAction`、`Link`、`Dialog`、`Overlay`。
- 禁止使用内置小写高危或网页标签：`<a>`、`<link>`、`<dialog>`、`<overlay>`、`<webview>`、`<iframe>`、`<frame>`、`<frameset>`、`<object>`、`<embed>`、`<applet>`、`<script>`、`<portal>`。
- 动态 `import(...)` 仅允许无转义符的静态单/双引号相对路径字面量，禁止模板字符串或拼接表达式。

### 铁律 6：用 `loadViewCache` / `saveViewCache` 实现冷启动首帧零白闪

`onDemand` 插件在子进程休眠后重新点开时，后台冷启动握手与首轮 `ui.rpc` 通常需要几十毫秒。为了让界面在第 0 帧直接呈现出上一次的列表骨架与用户调好的分栏宽度（Stale-While-Revalidate），使用宿主提供的受限内存快照缓存（单键上限 128 字节、单条载荷上限 256 KiB、单插件最多 32 条，禁存密钥，传 `null` 删除）：

```tsx
const CACHE_KEY = "main-list-v1"
const cached = PlumeHost.loadViewCache(CACHE_KEY) as { items?: Item[]; panelW?: number } | null

const [items, setItems] = createSignal<Item[]>(Array.isArray(cached?.items) ? cached!.items! : [])
const [loading, setLoading] = createSignal<boolean>(!cached)

async function reload() {
  const res = (await PlumeHost.rpc("items.list", {})) as { items: Item[] }
  setItems(res.items || [])
  setLoading(false)
  // 切片控制在 256 KiB 预算内，只缓存首屏展示所需的非敏感字段
  PlumeHost.saveViewCache(CACHE_KEY, { items: (res.items || []).slice(0, 100) })
}
```

---

## 3. 宿主桥接与一次性用户手势门控

外部 TSX 通过 `PlumeHost` 访问宿主能力，共 **21** 个方法，严格分为「常规免手势调用」与「强用户手势门控调用」两类：

| 类别 | `PlumeHost` 方法 | 手势要求与语义边界 |
| --- | --- | --- |
| **只读元信息与内存缓存** | `info()`、`context()`、`initialState()`、`loadViewCache(key)`、`saveViewCache(key, val)` | 免手势，同步返回当前表面身份、上下文、`MountUI` 初始状态或同代际内存缓存 |
| **常规后端 RPC 与轻提示** | `rpc(method, args)`、`notify(message, tone)`、`closeModal()`、`closeSidebarDrawer()`、`setModalStyle(opts)`、`captureTerminalTail(streamId, maxLines)` | 免手势；`rpc` 自动等待当前表面完成单飞 `MountUI` 后携带真实 `(instanceGen, mountSeq)` 发往 Go 后端 |
| **高权限手势门控动作** | `rpcWithGesture(method, args)`、`openExternal(url)`、`copyText(text)`、`pickImage()`、`pickFiles(opts)`、`pickDirectory(opts)`、`annotateMedia(mediaRef)`、`resolveRequest(reqId, decision, val)`、`sendToChatPane(scopeKey, text)`、`draftToChatPane(scopeKey, text)` | **强制要求近期真实用户点击或按键激活**，单次点击仅可签发一枚令牌 |

### 手势门控的三条运行规则

1. **2 秒瞬态激活 + 单次原子消费**：宿主在捕获阶段观测容器内的真实指针按下与按键事件，打开一个 **2 秒**的瞬态激活窗口；上述任一高权限方法被调用时会立即原子清空该窗口，防止单次点击被循环盗用批量导出文件或连发外链。
2. **禁止在定时器或后台推送回调里调用手势方法**：在 `onEvent(...)`、`setInterval` 或长耗时无手势异步链末端调用 `rpcWithGesture` / `copyText` 会直接报 `user gesture required`。若点击按钮后既要让后端落盘导出（如 `files.export/save_as`、`files.export/reveal`、系统换肤），必须在点击处理函数的第一跳直接调用 `PlumeHost.rpcWithGesture("item.export", { id })`，由宿主自动将一次性 `gestureToken`（30 秒 TTL，强绑定 `(pluginID, instanceGen, surfaceID, mountSeq, actionID)`）合并进 RPC 参数传给 Go 后端。
3. **系统长耗时对话框的自动续期**：`pickFiles`、`pickDirectory`、`pickImage` 与 `annotateMedia` 弹出的原生文件框或批注编辑器可能停留数十秒；只要用户最终确认选中有效文件或保存了批注图，宿主会在回传结果前自动刷新一次瞬态手势窗口，使紧接着的 `await PlumeHost.rpcWithGesture(...)` 能够无缝衔接提交（用户点取消则不续期）。

---

## 4. Go 后端并发、代际围栏与协议边界

### 4.1 `MountUI` / `UnmountUI` 单调 `mountSeq` 围栏与锁外 I/O

用户在侧栏快速切换页面或热重载插件时，旧表面的 `ui.unmount` 与新表面的 `ui.mount` 可能并发交错。Go 后端维护活跃表面表时应遵守两条并发纪律：
- 按 `surfaceId` 记录已卸载的最大 `mountSeq` 水位，拒绝迟到的旧 `MountUI`（`req.MountSeq <= unmountedSeq[sid]`）与过期 `UnmountUI`（`body.MountSeq < cur.mountSeq`），防止旧卸载误删刚挂载的新表面。
- 互斥锁只保护内存 map 的短平快读写，**严禁持锁调用 `host.PublishUI`、`host.Store()` 或任何跨进程宿主能力**，避免双向并发通道互等死锁。

```go
type mountedSurface struct {
	surfaceID string
	mountSeq  uint64
}

type service struct {
	lifecycleMu  sync.Mutex
	surfaces     map[string]mountedSurface
	unmountedSeq map[string]uint64
}

func (s *service) onMount(_ context.Context, req pluginapi.UIMountRequest, _ *pluginsdk.Host) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if req.MountSeq > 0 && req.MountSeq <= s.unmountedSeq[req.SurfaceID] {
		return nil // 已被更新的卸载水位淘汰，忽略迟到挂载
	}
	if cur, ok := s.surfaces[req.SurfaceID]; ok && cur.mountSeq > req.MountSeq {
		return nil
	}
	s.surfaces[req.SurfaceID] = mountedSurface{surfaceID: req.SurfaceID, mountSeq: req.MountSeq}
	return nil
}

func (s *service) onUnmount(_ context.Context, body pluginapi.UIUnmountBody, _ *pluginsdk.Host) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if body.MountSeq > s.unmountedSeq[body.SurfaceID] {
		s.unmountedSeq[body.SurfaceID] = body.MountSeq
	}
	if cur, ok := s.surfaces[body.SurfaceID]; ok && (body.MountSeq == 0 || body.MountSeq >= cur.mountSeq) {
		delete(s.surfaces, body.SurfaceID)
	}
	return nil
}

func (s *service) broadcastRefresh(ctx context.Context, host *pluginsdk.Host, payload json.RawMessage) {
	s.lifecycleMu.Lock()
	targets := make([]mountedSurface, 0, len(s.surfaces))
	for _, item := range s.surfaces {
		targets = append(targets, item)
	}
	s.lifecycleMu.Unlock()

	// 锁外逐个异步发布，回填精确 MountSeq 供宿主复核实例代际
	for _, target := range targets {
		_ = host.PublishUI(ctx, pluginapi.UIPublishBody{
			SurfaceID: target.surfaceID,
			MountSeq:  target.mountSeq,
			Event:     "items.updated",
			Payload:   payload,
		})
	}
}
```

### 4.2 区分 `OnAppQuitting` 与 `OnShutdown`

很多插件把退出落盘逻辑写进了 `srv.OnShutdown`，结果发现写存储全部失败：
- **`srv.OnAppQuitting`**（对应 `manifest.json` 声明 `callbacks: ["app.quitting"]`）：应用退出前宿主在四步排空的第二步以 2 秒预算定向调用，**此时宿主存储通道仍然开放，可安全执行 `host.Store().Set(...)` 完成最终状态落盘**。
- **`srv.OnShutdown`**（对应线协议 `OpShutdown`）：子进程因空闲 60 秒回收、用户停用、热更新或应用退出即将终止前的最后通知，**仅用于关闭插件本地启动的子进程、临时文件或内存队列，严禁在 `OnShutdown` 内发起任何 `Host` 出站 RPC**。

### 4.3 线协议、大媒体与数据兼容性底线

1. **`stdout` 零日志污染**：`os.Stdout` 专供 v2 单行 LF JSON 协议帧，混入哪怕一行 `fmt.Println` 调试文本都会立刻触发宿主 `protocol_error` 断开并计入熔断器；所有日志统一输出到 `os.Stderr`（`log.SetOutput(os.Stderr)`）。
2. **控制帧 ≤ 256 KiB，大媒体一律走引用**：`tool.call`、`ui.rpc`、`ui.publish` 与钩子载荷硬上限为 `256 KiB`（嵌套深度 ≤ 16）。图片、音频或大段输出必须经 `host.Media()` / `run.Media()` 或 `run.SpillArtifact` 落为 `media://<scope>/<id>` 与 `artifact://<id>` 引用传递，前端直接交给 `<PlumeImageRef mediaRef={...} />` 渲染，禁止在 RPC JSON 中拼装 Base64 大图。
3. **跨版本 JSON 结构体未知字段无损透传**：读写模型配置或共享扩展字段（如 `provider.save`、媒体资产 `extra`）时，若插件只编辑其中几个字段，反序列化时应同时保留原始 `map[string] json.RawMessage` 未知键并在写回时原样合并，避免旧版插件把宿主新版本新增的字段（如 `supportsFastMode`）静默洗掉。
4. **敏感凭据走 `Secrets` 密封，外部请求走 `net.fetch`**：API Key 必须先经 `host.Secrets().Seal(ctx, plaintext)` 加密后再写入 `settings`/`store`；对外 HTTP(S) 请求优先声明 `net.fetch` + 精确 `domains` 白名单并走宿主代发，自动继承宿主的抗 SSRF / DNS Rebinding 校验与代理配置。
5. **四轨事件高频易错点**：
   - 订阅 `session.archived` 时必须调用 `pluginapi.DecodeSessionArchivedPayload(ev)` 检查 `Archived` 布尔值：`false` 代表**取消归档**，切勿一收到事件就清理会话关联数据。
   - 订阅 `session.live` 时按每会话单调递增的 `frame.Seq` 丢弃乱序旧快照，遇到 `frame.Gap == true` 时重置本地流式增量拼接缓冲。
   - 收到宿主返回 `pluginapi.CodeQuotaExceeded` 时，使用 `pluginsdk.RetryQuota` 或 `pluginsdk.QuotaRetry{MaxRetries: n}.Do` 按 `RetryAfterMs` 退避重试，不要无延迟死循环重打。

---

## 5. 工程目录、单测与发版检查清单

### 5.1 保持 `ui/` 目录只含纯净运行态资产

`plume-plugin build` 与 `plume-plugin pack` 会扫描 `ui/` 目录写入 `manifest.uiAssets`，而宿主加载 TSX 插件时会将全部声明的脚本文件读入 **4 MiB 上限的内存只读文件系统**：
- **零第三方 npm 依赖（推荐）**：直接把运行态 `.tsx` / `.ts` 放在 `ui/` 下；把开发期专用的 `tsconfig.json`、`plume-tsx.d.ts`、`package.json` 放在**插件根目录**或 `types/` 目录，切勿放进 `ui/`。
- **需打包第三方纯计算库**：源码放在 `ui-src/`，打包输出纯净产物到 `ui/`，不要把 `node_modules/`、`.d.ts` 或 `.map` SourceMap 输出进 `ui/`。
- `manifest.uiAssets` 中的每个脚本都必须能从 `uiSlots[].entry` 经相对路径 `import` 可达，不留未被引用却占内存配额的孤立死文件。

### 5.2 版本身份单一事实源与已发版本不可变

- **双端版本号严格对齐**：`manifest.json` 的 `"version"` 与 Go 代码 `pluginsdk.New(pluginapi.Identity{ID: ..., Version: ...})` 传入的版本号必须完全一致，失配会在启动 `hello` 握手阶段或市场静态校验时直接失败。建议在 Go 包内定义单一 `const PluginVersion = "0.1.0"` 并在单测中读取磁盘 `manifest.json` 做一致性断言。
- **已发布版本内容不可变**：插件一旦发布到市场索引（`registry-v2.json` 会记录包内容指纹），后续哪怕只改一行 TSX 样式或一句文案，**也必须递增 SemVer 版本号**，否则线上已安装用户无法收到更新，市场发布流水线也会直接拒绝打包。
- **双语词表分离**：`manifest.json` 的 `uiSlots[]` 补齐 `locales.en` 与默认中文 `title`/`description`；Go 后端与 TSX 前端的用户可见文案按 `zh-Hans` / `en` 集中收口到独立词表文件（如 `i18n.go` / `ui/i18n.ts`），确保 `plume-plugin check --strict-i18n` 零硬编码告警。

### 5.3 交付前五步自检流水线

不依赖真实桌面窗口，先在本地用内存假宿主跑通完整协议闭环，再装入桌面端热重载验收：

```bash
PLUME_CLI="${PLUME_MYGO_HOME:-$HOME/.plume-mygo}/bin/plume-plugin"

# 1. 运行基于 pkg/pluginsdk/plugintest 的无头协议单测（覆盖工具、ui.rpc、权限拒绝负例与清单一致性）
GOWORK=off "$PLUME_CLI" test . -race -count=1

# 2. 零 cgo 编译当前平台二进制，自动扫描 ui/ 并回写 manifest.json 的 artifacts / uiAssets SHA-256
"$PLUME_CLI" build .

# 3. 严格静态预检（核验 v2 清单 Schema、无软链目录树、产物哈希、TSX 安全红线与双语硬编码扫描）
"$PLUME_CLI" check --strict-i18n .

# 4. 原子安装至 <DataDir>/local-plugins/<id> 触发 Plume 桌面端无感热重载（持续联调可用 dev .）
"$PLUME_CLI" install .

# 5. 公开发行前签发 Ed25519 签名并生成确定性防穿越 .tgz 发布包
"$PLUME_CLI" sign --key /path/to/ed25519.key .
"$PLUME_CLI" pack .
```
