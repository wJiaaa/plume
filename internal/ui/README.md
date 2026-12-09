# Plume 四级原生 UI 原子体系与设计规范（`internal/ui/`）

本目录参考 [Satin](https://github.com/kittors/Satin) 的产品级视觉哲学与 **Atomic Design 四级原子设计** 构建，作为 Plume 桌面端与声明式插件 UI 共享的**唯一权威原生组件体系**（ADR-0005）。

---

## 一、四级原子目录铁律（严格单向递增，CI 强制）

`internal/ui/` 下严格划分为 **4 个递增层级**，共 **24** 个原子包（单包均 ≤ 12 生产文件、单文件均 ≤ 400 行）：

| 层级 | 包路径 | 定位与职责 | 核心导出组件 |
| :--- | :--- | :--- | :--- |
| **L2-0 Tokens** | `tokens/theme/` | 唯一色彩/圆角/字阶/间距/高度令牌源、Hex 色彩工具、零重建窗口主题绑定、Oklab 插值与安全过渡门面 | `Palette`、`Compute`、`Mix`、`Bind`、`Reader`、`Peek`、`With`、`ThemedBox`、`Color`/`ColorOf`、`Style`/`StyleOf`、`Reduced`/`ReducedOf`、`LiveHover`/`HoverOf`、`LiveDialogShadow`/`LivePopoverShadow`、`RepaintOn`/`RepaintOnTheme`、`MountModalGuardLayer`、`AnimateToOrJump`、`AnimatePoseOrInstant` |
| **L2-0 Tokens** | `tokens/motion/` | 标准动效时长、8 条缓动曲线、MyGo 1.0 过渡样式规格与双沿差速液态轨迹器 | `Duration*`、`Ease*`、`Spec`、`StripColorLag`、`SanitizeSpec`、`FieldFocusSpec`、`ButtonTransitionSpec`、`PopoverSpec`、`DialogSpec`、`ToastSpec`、`EdgeTrack` 等 |
| **L2-0 Tokens** | `tokens/icons/` | 统一 24×24 Lucide 线形 SVG 图标库（202 枚，stroke-width 1.85）与官方彩色品牌图标 | `ArrowLeft`、`Search`、`Settings`、`Store`、`Blocks`、`MessageCircle`、`ThumbsUp`、`BrandBadge` 等 |
| **L2-0 Tokens** | `tokens/codetheme/` | 19 款浅/深代码高亮主题与 WCAG AA 行内代码对比度引擎 | `LightThemes`、`DarkThemes`、`SyntaxColors`、`ReadableInk`、`ResolveInlineColors` |
| **L2-1 Atoms** | `atoms/layout/` | 全站原生滚动物理引擎、独立统一 Overlay 滚动块、内嵌滚动保护、分栏调宽器、分栏开关与边缘渐隐遮罩 | `NativeScroll`、`AttachNativeListPhysics`、`ProtectInnerScroll`、`EdgeResizer`、`SplitPaneToggle`、`ScrollbarStyle`、`VerticalScrollThumb`、`EdgeFadeGradient` |
| **L2-1 Atoms** | `atoms/action/` | 扁平动作按钮、纯图标按钮、复制反馈按钮、单选芯片与全站 **Lucide Animated** 原生部件级分段微动效引擎（70 枚专属分段图层 + 全站默认启用） | `Button`（8 语义 × 5 尺寸）、`IconButton`、`CopyButton`、`AnimatedIcon`、`Chip` |
| **L2-1 Atoms** | `atoms/feedback/` | 空状态占位、状态圆点、内联语义横幅、标准化 Toast 卡片 | `EmptyState`、`StatusDot`、`Banner`、`ToastCard` |
| **L2-1 Atoms** | `atoms/display/` | 实面卡片、克制徽标、角色头像、分隔行、分段进度条、内联芯片、代码改动 +N/−M 统计、平滑折叠与行露出 | `Card`、`Badge`、`AgentAvatar`、`AssignAvatars`、`DiffStat`、`DividerRow`、`SegmentedBar`、`Collapse`、`RevealRows` |
| **L2-2 Molecules** | `molecules/form/` | 字段容器、单行输入框、搜索框、开关、液态分段器、滑杆、下拉选择框、日期区间选择器 | `Field`、`TextField`、`SearchBox`、`Switch`、`Segmented`、`Slider`、`Select`、`DateRangePicker` |
| **L2-2 Molecules** | `molecules/table/` | 设置分组块、设置行、环境卡片行、零竖线数据表格与横向滚动滑块 | `SectionBlock`、`SettingRow`、`EnvironmentRow`、`EnvironmentSplitRow`、`Table`、`HorizontalScrollThumb` |
| **L2-2 Molecules** | `molecules/overlay/` | 锚点弹出面板、通用菜单套件、右键菜单、模态与确认弹窗 | `Popover`、`MenuItem`、`ContextMenu`、`ModalDialog`、`ConfirmDialog` |
| **L2-2 Molecules** | `molecules/diffstream/` | 统一 Diff 视图工具栏、单文件增删统计行与吸顶文件头组件（供 Git/审核/交付卡复用） | `Toolbar`、`FileItem`、`StatRow`、`FormatStatCount` |
| **L2-2 Molecules** | `molecules/docgrid/` | 虚拟化只读办公文档表格视图（Excel/ODS/SQLite 工作表切换、数字右对齐与溢出裁切） | `View`、`State`、`Sheet` |
| **L2-3 Engines** | `engines/annotate/` | 8 工具看图标注画布引擎（画笔/箭头/直线/矩形/椭圆/步骤/文字/马赛克、纯 Go OpenType CJK 导出与撤销栈） | `Document`、`CanvasState`、`Canvas`、`RenderExport` |
| **L2-3 Engines** | `engines/backdrop/` | 首页背景图 7 滤镜离屏烘焙 LRU 缓存、Cover/Tile 防卡死绘制、GIF 动效保留与无偏色磨砂层 | `Cache`、`LayerSpec`、`BuildBackdropOverlay`、`DrawGrain` |
| **L2-3 Engines** | `engines/thinking/` | 9 种 Mood 单色点阵思考球几何、路径与像素光栅绘制引擎 | `ResolvePreset`、`BuildFrameInto`、`PaintFrameWithScratch` |
| **L2-3 Engines** | `engines/pluginsurface/` | 编译期隔离的插件 v2 原生轻槽位渲染引擎与零 IPC `ToolLineRule` 求值器 | `State`、`NewState`、`BuildSlot`、`BuildEnvSections`、`BuildNativeSettings`、`EvalToolLine` |
| **L2-3 Engines** | `engines/richinput/` | 实时 Markdown 富文本编辑器、双向 Markdown 编解码、`@`/URL 高亮、IME 安全 `:followup` 幽灵提示与内联附件芯片 | `State`、`View`、`ComposerTheme`、`ParseMarkdownWithChips`、`SerializeMarkdown`、`InlineChip` |
| **L2-3 Engines** | `engines/nativeui/` | ```` ```ui ```` 22 组件声明式原生界面块 DSL 求值器、硬上限守卫、窗格隔离渲染器与 Markdown 复制转换 | `Render`、`BlockState`、`RenderOptions`、`RenderMarkdownForCopy`、`StripInterfaceValues` |
| **L2-3 Engines** | `engines/markdown/` | 本地深度定制 Markdown 渲染引擎（拆为 `diagram`/`tail`/`syntax`/`spans` 四原子子包 + 主渲染包，含离线矢量公式与 Mermaid） | `View`、`Stream`、`Options`、`Theme`、`LocalFileImages`、`SplitFilePathAndLine` |

---

## 二、严格单向无环依赖（`scripts/ci/check-imports.sh` 强制校验）

```text
Tier 0 · tokens    : theme (0) | icons (0) | codetheme (-> theme, infra/locales)
                         ▲
Tier 1 · atoms     : layout (-> theme) | feedback (-> theme) | display (-> theme) | action (-> theme, icons)
                         ▲
Tier 2 · molecules : table (-> icons, theme) | form (-> action, icons, theme)
                     overlay (-> action, layout, icons, theme)
                     diffstream (-> action, form, icons, theme)
                     docgrid (-> action, layout, icons, theme)
                         ▲
Tier 3 · engines   : thinking (0) | backdrop (0) | annotate (-> action, form, icons, theme)
                     richinput (-> theme) | nativeui (-> action, display, form, layout, table, icons, theme)
                     markdown/{diagram,tail,syntax,spans,.}
                     pluginsurface (-> action, display, layout, form, theme, pkg/uischema)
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
4. **全站统一原生滚动**：除 `atoms/layout/native_scroll*.go` 底层实现外，生产代码严禁裸写 `ui.Scroll(...)`；竖向容器统一走 `layout.NativeScroll` / `anim.NativeScroll`，虚拟列表统一挂 `layout.AttachNativeListPhysics` / `anim.AttachNativeListPhysics`，横向容器统一挂 `layout.AttachNativeHorizontalPhysics` / `anim.AttachNativeHorizontalPhysics`（仅真实触控板手势触发边界回弹，鼠标滚轮含平滑滚轮一律零回弹），内嵌多行 `TextAreaBase` 统一加 `ProtectInnerScroll` 防止外层抢跑与滚透。
5. **扁平克制与层级分明**：卡片只靠明度微阶差 + 1px 细边界定（无浮层阴影、悬停不上浮）；阴影仅用于浮层（`theme.LivePopoverShadow` / `kit.ApplyPopoverShadow`）与模态弹窗（`theme.LiveDialogShadow` / `kit.ApplyDialogShadow`）。
6. **键盘与无障碍内建**：所有动画控件必须接受 `reduced bool` 并走 `theme.AnimateToOrJump` / `theme.AnimatePoseOrInstant`（严禁传零时长 `ui.Animation{}`）；所有纯图标按钮提供清晰 `Label`；表单与浮层支持 Escape 退出。
7. **新增组件准入清单**：放对四级目录、单文件 ≤ 400 行、单包 ≤ 12 文件、附独立无头单测，跑通 `make check && make race` 后合入。
