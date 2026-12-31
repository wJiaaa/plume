# Plume 四级原生 UI 原子体系与设计规范（`internal/ui/`）

本目录参考 [Satin](https://github.com/kittors/Satin) 的产品级视觉哲学与 **Atomic Design 四级原子设计** 构建，作为 Plume 桌面端与声明式插件 UI 共享的**唯一权威原生组件体系**（ADR-0005）。

---

## 一、四级原子目录铁律（严格单向递增，CI 强制）

> **完整设计系统与七大子系统封装蓝图**：五层单向拓扑、原语底座、双轨 SVG 与部件微动效、五级弹窗、Satin 表单与三级输入控件、双轨表格、流式 Markdown 与双声明式 UI 协议、Canvas 与纯 GPU 着色器管线的完整架构规范详见 [docs/features/ui-ux-design-system.md](../../docs/features/ui-ux-design-system.md)。

`internal/ui/` 下严格划分为 **4 个递增层级**，共 **34** 个原子包（单包均 ≤ 20 生产文件、单文件均 ≤ 650 行）：

| 层级 | 包路径 | 定位与职责 | 核心导出组件 |
| :--- | :--- | :--- | :--- |
| **L2-0 Tokens** | `tokens/theme/` | 唯一色彩/圆角/字阶/间距/高度令牌源、Hex 色彩工具、基于 `ui.ThemeKey` 的零重建窗口主题绑定、Oklab 插值与模态渲染效果 | `Palette`、`Compute`、`Mix`、`ParseHex`/`ParseHexOr`、`Bind`、`StaticReader`、`Reader`、`Peek`、`ThemedBox`、`Color`/`ColorOf`、`Style`/`StyleOf`、`Reduced`/`ReducedOf`、`HoverOf`、`RepaintOn`、`DialogMotionTrack`、`DialogScaleFadeEffect`、`AnimateToOrJump`、`JumpOrAnimate` |
| **L2-0 Tokens** | `tokens/motion/` | 标准动效时长、Satin 缓动与弹簧规格、浮层锚点微缩、双沿差速轨迹与共享元素飞行解算 | `EdgeTrack`、`ComputeSeenPart`、`InterpolateFlightPose`、`InteractiveTransition`、`OverlayMenu`、`OverlayDialog`、`FieldFocusSpec` 等 |
| **L2-0 Tokens** | `tokens/icons/` | 统一 24×24 Lucide 单色线形 SVG 图标库（218 枚，stroke-width 1.85）、双主题多色品牌徽标（28 枚）与文件视觉映射 | `ArrowLeft`、`Search`、`Settings`、`BrandBadge`、`ResolveColoredToolBadge`、`FileLookFor` 等 |
| **L2-0 Tokens** | `tokens/codetheme/` | 19 款浅/深代码高亮主题与 WCAG AA 行内代码对比度引擎 | `SyntaxColors`、`SingleModeTheme`、`ReadableInk`、`ResolveInlineColors` |
| **L2-0 Tokens** | `tokens/markdownstyle/` | 全站统一阅读排版参数契约、内置预设、浅深双模式表面合成、WCAG AA 对比度保护与每窗口零重建 Profile 绑定 | `Profile`、`Parameters`、`Preset`、`Attach`、`Reader`、`Peek`、`Resolve`、`EnsureContrast` |
| **L2-1 Atoms** | `atoms/primitive/` | 全站可点击交互状态机与表面/毛玻璃/文本元原语底座（默认焦点环统一由 `theme.BuildUITheme` 提供） | `ClickableBox`（13 `BoxTone` × 8 `RadiusToken` + `HostElement`）、`Surface`、`BackdropBlur`、`Text`（含 `Glide` 安全流光） |
| **L2-1 Atoms** | `atoms/action/` | 扁平动作按钮、纯图标按钮、复制反馈按钮、下拉旋转箭头、单选芯片与 **Lucide Animated** 部件级弹簧微动效（120 枚图标） | `Button`（9 色调 × 5 尺寸）、`IconButton`、`CopyButton`/`CopyPillButton`、`DropdownChevron`、`AnimatedIcon`/`AnimatedIconGroup`、`Chip` |
| **L2-1 Atoms** | `atoms/display/` | 实面卡片、徽标、明暗双图原语、智能体头像与叠堆、形象选择器、代码改动统计、内联芯片、分段进度条与平滑折叠 | `Card`、`Badge`、`ThemedImage`、`AgentAvatar`、`AvatarPile`、`MascotPicker`、`DiffStat`、`DividerRow`、`InlineChips`、`SegmentedBar`、`Collapse` |
| **L2-1 Atoms** | `atoms/feedback/` | 空状态占位、轻量恢复/状态提示条、状态圆点、语义横幅与标准化 Toast 卡片 | `EmptyState`、`NoticeBar`、`StatusDot`、`Banner`、`ToastCard` |
| **L2-1 Atoms** | `atoms/layout/` (+`viewport`/`graph`) | 全站原生滚动物理引擎（3 包）、橡皮筋横滑惯性、独立 Overlay 滚动块、分栏调宽器、纯几何可视窗口计算，以及内置图表与 Mermaid 共用的节点连线排版 | `NativeScroll`、`AttachNativeListPhysics`、`AttachNativeHorizontalPhysics`、`EdgeResizer`、`SplitPaneToggle`、`OverlayScrollbar`、`viewport.VisibleRange`、`graph.Arrange` |
| **L2-1 Atoms** | `atoms/edgefade/` | 纯 GPU Kage `ColorEffect` 四边预乘 Alpha 边缘渐隐与吸顶透明挖空原语（零 `ClipMask`） | `Spec`、`New`、`Attach`、`AttachVerticalScroll` |
| **L2-1 Atoms** | `atoms/mascot/` | Arc 四大家族（Pebble / Ghost / Cube / Pixel）× 7 连续表情态纯 GPU 矢量骨骼角色引擎（终态 `0fps` 停钟） | `View`、`Variant`、`State`、`Options`、`ResolveColors`、`BlendPose` |
| **L2-2 Molecules** | `molecules/form/` | Satin 零弹窗内联校验字段容器、单行输入、搜索框、草稿隔离数字框、液态分段器、开关、滑杆、下拉、颜色与日期区间选择 | `Field`、`TextField`、`SearchBox`、`PopoverSearchBar`、`NumberField`、`Switch`、`Segmented`、`Slider`、`Select`、`ColorField`、`DateRangePicker` |
| **L2-2 Molecules** | `molecules/overlay/` (+`lightbox`) | 两层零蒙版锚点浮层套件、上下拉/命令补全菜单、模态与确认框，以及单层共享元素飞入看图灯箱（2 包） | `Popover`、`PopoverHost`、`PointerHoverGate`、`MenuItem`、`MenuItemShell`、`CommandMenu`、`BindDialogHost`、`ModalDialog`、`ConfirmDialog`、`lightbox.View` |
| **L2-2 Molecules** | `molecules/table/` | 设置分组块、设置行、环境卡片行、0 竖线 + `tnum` + `ui.For` 零重建重排数据表格与横向滚动滑块 | `SectionBlock`、`SettingRow`、`EnvironmentRow`、`EnvironmentSplitRow`、`Table`、`HorizontalScrollThumb` |
| **L2-2 Molecules** | `molecules/docgrid/` | 百万格双向虚拟化只读办公文档与数据库网格（Excel/ODS/SQLite 多表标签切换、列宽缓存与截断统计条） | `Build`、`NewState`、`State`、`TableData`、`ComputeColumnWidths` |
| **L2-2 Molecules** | `molecules/codeview/` | 零内部滚动条的命令行执行卡片、工具输出卡片与代码框（紧凑截断预览 + 一键原地展开） | `ExecCard`、`OutputCard`、`CodeBox`、`ClipSpansForPreview`、`BuildExpandToggleBar` |
| **L2-2 Molecules** | `molecules/diffstream/` | 统一 Diff 视图工具栏、单文件增删统计行、行段评论栏与图片对比组件 | `Toolbar`、`FileItem`、`StatRow`、`CommentsBar`、`CommentComposer`、`ImageDiff` |
| **L2-2 Molecules** | `molecules/agentplan/` (+`status`) | Arc 6 态统一计划卡片（Draft 拖拽编辑 / Running 多步轨迹）与主会话多智能体灵动岛状态胶囊（2 包） | `agentplan.Card`、`status.StatusIsland` |
| **L2-3 Engines** | `engines/annotate/` | 双向像素映射 8 工具标注画布引擎（实时马赛克分块缓存、按需挂载行内文字框、纯 Go CJK 导出与撤销栈） | `Document`、`CanvasState`、`BuildCanvasWithOptions`、`ViewportMapping`、`ExportPNG` |
| **L2-3 Engines** | `engines/backdrop/` | 首页背景图 7 滤镜纯 Go 离屏烘焙缓存、GIF 动效保留与无偏色微噪点引擎 | `Cache`、`BakeEffect`、`BuildBackdropOverlay`、`DrawGrain` |
| **L2-3 Engines** | `engines/thinking/` | 9 种 Mood 3D 球面点阵思考球几何投影与帧缓冲复用绘制引擎 | `ResolvePreset`、`BuildFrameInto`、`PaintFrameWithScratch` |
| **L2-3 Engines** | `engines/pluginsurface/` | 编译期隔离的插件 v2 原生轻槽位 60Hz 快照渲染引擎与本地草稿隔离（零 IPC 工具行与回复改写规则已归口 `internal/plugin/runtime/rules`） | `State`、`NewState`、`SetSurfaces`、`BuildSurfaceCard` |
| **L2-3 Engines** | `engines/richinput/` (+`composer`) | 实时 Markdown 富文本对话输入器、Markdown↔`@` 胶囊双向编解码、双代际 IME 守卫、`:followup` 幽灵续写与 `2..8` 行增高；`composer` 子包把卡片、@ 候选、工具栏与发送/停止键拼成主对话、群聊和插件页共用的完整输入框 | `State`、`View`、`ParseMarkdownWithChips`、`SerializeMarkdown`、`InlineChip`、`composer.View`、`composer.SendButton`、`composer.ToolButton`、`composer.CardSurface` |
| **L2-3 Engines** | `engines/nativeui/` | ```` ```ui ```` 声明式智能界面 DSL 解析求值器（联动、本地动作、边写边显示）、8 项硬门限守卫与复制转 Markdown | `Render`、`BlockState`、`RenderOptions`、`RenderMarkdownForCopyAtLine` |
| **L2-3 Engines** | `engines/markdown/` (+4 子包) | 单 `ViewElement` 跨流式零闪白增量排版引擎（主包 + `diagram`/`tail`/`syntax`/`spans` 共 5 包，含纯离线 LaTeX 公式与 Mermaid 六类图表） | `View`、`Stream`、`StreamFrom`、`Options`、`diagram.RenderMath`、`diagram.RenderMermaid` |

---

## 二、严格单向无环依赖（`scripts/ci/check-imports.sh` 强制校验）

```text
Tier 0 · tokens (5)    : motion (0) | icons (0) | theme (-> motion) | codetheme (-> theme, infra/locales) | markdownstyle (-> theme)
                             ▲
Tier 1 · atoms (9)     : layout/{viewport (0), graph (0)} | edgefade (0) | mascot (-> theme)
                         primitive (-> motion, theme) | layout (-> primitive, motion, theme)
                         feedback (-> primitive, theme) | display (-> edgefade, mascot, primitive, motion, theme)
                         action (-> primitive, icons, motion, theme)
                             ▲
Tier 2 · molecules (9) : overlay/lightbox (-> primitive, motion, theme) | table (-> layout, primitive, icons, motion, theme)
                         codeview (-> action, primitive, icons, motion, theme)
                         overlay (-> action, layout, primitive, icons, motion, theme)
                         form (-> action, primitive, overlay, icons, motion, theme)
                         docgrid (-> feedback, layout, primitive, table, icons, theme)
                         diffstream (-> action, primitive, form, icons, theme)
                         agentplan (-> action, display, layout, primitive, icons, theme) | agentplan/status (+mascot, motion)
                             ▲
Tier 3 · engines (12)  : thinking (0) | backdrop (0)
                         annotate (-> primitive, icons, theme) | richinput (-> theme)
                         richinput/composer (-> action, primitive, overlay, richinput, icons, theme)
                         markdown/{tail (0), syntax (0), spans (-> syntax), diagram (-> layout/graph, theme), . (-> layout, spans, syntax, tail, theme)}
                         nativeui (-> action, display, primitive, form, table, icons, theme) | nativeui/figure (-> action, layout/graph, icons, theme)
                         pluginsurface (-> action, display, layout, primitive, form, icons, motion, theme, pkg/uischema)
```

**三条架构红线**：
1. 严格满足 `tokens < atoms < molecules < engines` 单向依赖，任何下层包严禁反向导入上层包（CI 机械校验）。
2. 全部 `internal/ui/**` 原子包 **零 `*app` 耦合、零业务领域包（`core/*`）依赖**，且**严禁引用 `internal/plugin/host` 或 `pkg/pluginsdk`**。
3. 全部 `internal/ui/**` 包均纳入全深度 `mygo vet`、Windows 交叉编译校验（`make check`）与 `-race` 竞态校验（`make race`）。

---

## 三、对标 Satin 的 7 条视觉与交互铁律

1. **令牌唯一源**：颜色取自 `theme.Palette`，字号/字重/间距/控件高度取自 `theme.Font*` / `theme.Weight*` / `theme.Space*` / `theme.Height*`，禁止业务层硬编码 `#hex` 与魔法尺寸。
2. **颜色只表达状态**：`p.Ok` / `p.Warning` / `p.Danger` / `p.Accent` 只用于明确状态和主焦点，不做大面积彩色装饰块或渐变堆砌。
3. **主题过渡零撕裂与零重建（CI 强制）**：除 `internal/ui/tokens/theme/` 外，严禁裸写 `.Transition(...)`、`.Cache()`、`el.AnimateColor(...)`、`p.Dark` 布尔硬切或 `theme.DynamicPalette`；统一经 `theme.Bind` / `theme.Reader()` / `theme.ColorOf` / `theme.StyleOf` / `s.Palette.*`、`theme.HoverAttr` / `theme.HoverOf` / `theme.LiveHover`、`theme.MotionAttr` / `theme.ApplyMotion`、`theme.AnimateColorTo` 与连续 `cur.DarkMix` 驱动。
4. **全站统一原生滚动**：除 `atoms/layout/native_scroll*.go` 底层实现外，生产代码严禁裸写 `ui.Scroll(...)`；竖向容器统一走 `layout.NativeScroll`，虚拟列表统一挂 `layout.AttachNativeListPhysics`，横向容器统一挂 `layout.AttachNativeHorizontalPhysics`（仅真实触控板手势触发边界回弹，鼠标滚轮含平滑滚轮一律零回弹），内嵌编辑器与多行输入由应用层 `kit.GuardNestedEditorScroll` 防止外层抢跑与滚透。
5. **扁平克制与层级分明**：卡片只靠明度微阶差 + 1px 细边界定（无浮层阴影、悬停不上浮）；阴影仅用于浮层（`theme.LivePopoverShadow`）与模态弹窗（`theme.LiveDialogShadow`）。
6. **键盘与无障碍内建**：所有动画控件必须接受 `reduced bool` 并走 `theme.AnimateToOrJump` / `Jump`（严禁传零时长 `ui.Animation{}`）；所有纯图标按钮提供清晰 `Label`；表单与浮层支持 Escape 退出。
7. **新增组件准入清单**：放对四级目录、单文件 ≤ 650 行、单包 ≤ 20 文件、附独立无头单测，日常开发跑通 `make check-fast`，推送合并前跑通 `make check && make merge-parity` 后合入。

---

## 四、应用域原生视图常用组件速查

各业务应用域（`internal/app/{chat,desktop,panel,settings,sidebar}/**`）编写原生界面时先在下表找现成组件，找不到再组合 `primitive.ClickableBox` 与令牌，不要在业务层手写第二套（已退役的 `internal/app/pluginviews/**` 与内置原生插件视图已清零，外部插件 UI 统一通过 TSX / HTML / 声明式槽位接入）。

| 需求 | 组件 | 包 | 说明 |
| :--- | :--- | :--- | :--- |
| 页面空状态 | `EmptyState` | `atoms/feedback` | 图标、标题、副标题和操作按钮一次给齐 |
| 文字按钮 | `Button`（`Tone*` × `Size*`） | `atoms/action` | 主操作用 `TonePrimary`，次要用 `ToneSecondary` / `ToneGhost` |
| 图标按钮 | `IconButton` | `atoms/action` | 必须给 `Label`；带下拉时设 `HasExpanded` / `Expanded` |
| 可点的行、胶囊、卡片 | `RowSurface`、`ClickableBox` | `atoms/action`、`atoms/primitive` | `ToneGhost` 自带悬停浅底和按下加深 |
| 悬停与按压动效 | `HoverOf`、`HoverWithOf`、`ClickableBoxSpec.PressScale` | `tokens/theme`、`atoms/primitive` | 统一走 `ClickableBox` 受控单轨，禁止裸写 `Transition` 或 `s.Pressed(s.Scale(...))`；展开/浮层锚点自动外层静止、内层弹性按压 |
| 新建、编辑弹窗 | `ModalDialog` | `molecules/overlay` | 标题、表单、底部按钮放进 `Body` |
| 删除等确认 | `ConfirmDialog` | `molecules/overlay` | 危险操作把 `ConfirmTone` 设成危险色调 |
| 「…」菜单 | `PopoverHost` + `Popover` + `MenuItem` / `MenuSeparator` | `molecules/overlay` | 锚到 `IconButton` 的 `Ref` 上 |
| 右键菜单 | `ContextMenu` | `molecules/overlay` | |
| 下拉选择 | `Select`、`Dropdown` | `molecules/form`、`molecules/overlay` | |
| 单行输入、搜索 | `TextField`、`SearchBox` | `molecules/form` | 校验错误用 `Field` 内联展示 |
| 分段切换、开关 | `SegmentedOptions`、`Switch` | `molecules/form` | |
| 对话输入框 | `composer.View` | `engines/richinput/composer` | 与主对话同一外观；调用方给草稿信号、@ 候选、发送/停止回调，工具栏留 `Leading` / `Trailing` 插槽 |
| @ 候选、命令补全 | `CommandMenu` | `molecules/overlay` | `composer.View` 已内置，单独用时自己管选中行 |
| 头像与头像叠堆 | `AgentAvatar`、`AvatarPile` | `atoms/display` | 自带图片时直接 `ui.Image` 并固定宽高 |
| 提示条、横幅 | `NoticeBar`、`Banner` | `atoms/feedback` | |
| Markdown 正文 | `View`、`Stream` | `engines/markdown` | 流式回复用 `Stream` |
| 代码块、命令输出 | `CodeBox`、`ExecCard`、`OutputCard` | `molecules/codeview` | |
| 滚动区 | `NativeScroll` | `atoms/layout` | 禁止裸 `ui.Scroll` |
| 选模型 | 宿主注入的 `Deps.ModelPicker` | 各视图自己的 `Deps` | 模型菜单由宿主画，视图只传当前值和回调 |
