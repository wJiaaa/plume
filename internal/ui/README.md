# Plume UI 组件体系与设计规范（`internal/ui/`）

本目录参考 [Satin](https://github.com/kittors/Satin) 的分类哲学与去 AI 味产品级设计铁律构建，作为 Plume 桌面端与声明式插件 UI 共享的**唯一权威原生组件体系**。

---

## 一、组件分类与目录铁律（长期强制遵守）

所有通用 UI 组件的逻辑分类与目录层级必须严格一一对应。**新增通用控件必须归入下列分类包中，严禁散落平铺在根包或顶层**：

| 分类目录 | 中文分类 | 定位与职责 | 核心文件与导出组件 |
| :--- | :--- | :--- | :--- |
| `theme/` | **基础 · 令牌与主题** | 唯一色彩/圆角/字阶/间距/高度令牌源、Oklab 明暗插值、安全过渡与离屏缓存门面 | `palette.go`（`Palette`/`Compute`/`Mix`/`QuantizedDarkMix`）、`tokens.go`（`Font*`/`Space*`/`Height*`/`Weight*`/`AnimateToOrJump`/`AnimatePoseOrInstant`）、`animate.go`（`Resolve`/`ApplyContext`）、`transition.go`（`Hover`/`HoverWith`/`Motion`/`CacheLayer`/`AnimateColor`/`ApplyDialogShadow`/`ApplyPopoverShadow`） |
| `icons/` | **基础 · 图标库** | 统一 24×24 线形 SVG 图标资产，按 8 个语义域分区管理，严禁用 emoji 充当图标 | `icons.go`（`ArrowLeft`/`Search`/`Settings`/`Sun`/`Moon`/`Folder`/`GitBranch`/`ShieldCheck` 等 95+ 图标） |
| `thinking/` | **视觉引擎 · 思考球** | 9 种 Mood 单色点阵思考球几何、路径生成、像素光栅化与离屏缓存绘制引擎（零业务依赖） | `api.go`（`ResolvePreset`/`BuildFrameInto`/`PaintFrameWithScratch`）、`thinking_orb*.go` |
| `codetheme/` | **视觉引擎 · 代码主题** | 9 浅 + 10 深代码高亮主题目录、Oklab 明暗逐词元插值与行内代码 WCAG AA 对比度计算 | `themes.go`（`LightThemes`/`DarkThemes`/`SyntaxColors`/`SingleModeTheme`）、`inline_color.go`（`ReadableInk`/`ResolveInlineColors`） |
| `layout/` | **布局** | 分栏边界调宽、分栏开关按钮、统一滚动条样式、自绘悬停加宽竖滑块、边缘羽化遮罩 | `resizer.go`（`EdgeResizer`）、`split_toggle.go`（`SplitPaneToggle`）、`scroll.go`（`ScrollbarStyle`/`SubtleScrollbarStyle`/`VerticalScrollThumb`/`EdgeFadeGradient`/`VerticalFadeMask`） |
| `action/` | **按钮与动作** | 扁平克制动作按钮、纯图标按钮、带对勾反馈的复制按钮、可切换标签芯片 | `button.go`（`Button` 8 语义 × 5 尺寸）、`icon_button.go`（`IconButton` 4 语义）、`copy_button.go`（`CopyButton`）、`chip.go`（`Chip`） |
| `form/` | **表单** | 表单字段包装（标签+必填+内联错误）、标准单行输入框、搜索框、拨动开关、液态分段器、连续滑杆、下拉选择框、日期区间选择器 | `field.go`（`Field`）、`textfield.go`（`TextField`）、`search.go`（`SearchBox`/`PopoverSearchBar`）、`switch.go`（`Switch`/`DrawWhiteKnob`）、`segmented.go`（`Segmented`）、`slider.go`（`Slider`）、`select.go`（`Select`）、`date_range.go`（`DateRangePicker`/`ParseDateRange`） |
| `overlay/` | **浮层与弹窗** | 锚点弹出面板（自动翻边+列边界+渐隐滚动+Esc/外侧关闭）、通用菜单套件、右键上下文菜单、模态/确认弹窗 | `popover.go`（`Popover`/`PopoverMotion`/`PopoverRowRadius`）、`menu.go`（`MenuItem`/`MenuSeparator`/`MenuSection`/`MenuEmpty`）、`context_menu.go`（`ContextMenu`）、`dialog.go`（`ModalDialog`/`ConfirmDialog`/`DialogActionButton`） |
| `feedback/` | **反馈** | 空态/错误占位视图、实心/空心状态圆点、内联语义提示横幅、标准化顶部提示条卡片 | `empty.go`（`EmptyState`）、`status.go`（`StatusDot`/`Banner`）、`toast_card.go`（`ToastCard`） |
| `data/` | **数据展示与表格** | 实面卡片、设置分组列表、克制状态徽标、改动行数统计、平滑折叠与行露出、零竖线数据表格与横滚滑块 | `card.go`（`Card`/`SectionBlock`/`SettingRow`）、`badge.go`（`Badge`）、`diffstat.go`（`DiffStat`/`FormatGroupedInt`）、`collapse.go`（`CollapseTransition`/`CollapsibleBlock`/`Collapse`/`RevealRows`）、`table.go`（`Table`）、`table_scroll.go`（`HorizontalScrollThumb`） |
| `pluginsurface/` | **插件表面** | 声明式插件 card/panel/form/settings 停靠区投影（直接复用 `action`/`form`/`data`/`theme`） | `surface.go`、`render.go` |

---

## 二、严格单向无环依赖（`scripts/ci/check-imports.sh` 强制校验）

```text
theme (0 内部依赖)      icons (0 内部依赖)      thinking (0 内部依赖)
   ▲                       ▲
   ├── layout  (-> theme)
   ├── feedback(-> theme)
   ├── data    (-> theme)
   ├── action  (-> theme, icons)
   ├── form    (-> theme, icons, action)
   ├── codetheme (-> theme, form, locales)
   ├── overlay (-> theme, icons, action, layout)
   └── pluginsurface (-> theme, action, form, data, pkg/uischema)
```

**三条架构红线**：
1. 全部 `internal/ui/*` 组件包 **零 `*app` 耦合、零业务领域包（`agent`/`session`/`llm`/`tools`）依赖**，文案均通过 `Spec` 参数传入或提供中性兜底（仅 `codetheme` 允许 `internal/locales` 提供「Plume（默认）」本地化标签）。
2. 全部 `internal/ui/*` 包 **严禁引用 `internal/pluginhost` 或 `pkg/pluginsdk`**。
3. 全部 `internal/ui/*` 包均纳入 Windows 交叉编译校验（`make check` 步骤 10）与 `-race` 竞态校验（`make race`）。

---

## 三、要做什么 → 用哪个组件（开发速查表）

| 业务需求 | 直接调用的包与组件 | 设计约定 |
| :--- | :--- | :--- |
| 主/次/危险/轻操作按钮 | `action.Button(c, p, action.ButtonSpec{...})` | 一个操作区域至多一个 `TonePrimary`；弹窗主操作永远放右下角最右 |
| 工具栏/行内纯图标按钮 | `action.IconButton(c, p, action.IconSpec{...})` | 必须传 `Label`（读屏可访问），默认自动带 `Tooltip` |
| 带已复制反馈的复制钮 | `action.CopyButton(c, p, action.CopySpec{...})` | 内置 1.5s 对勾态切换与定时重绘，无需各处手写计时 |
| 筛选项/代码主题/单选芯片 | `action.Chip(c, p, action.ChipSpec{...})` | 克制圆角 `p.RSM`，拒绝高饱和粗边框塑料感 |
| 表单标签 + 必填 + 校验错误 | `form.Field(c, p, form.FieldSpec{...}, ...)` | 校验错误内联展示在字段正下方，不弹确认框打断输入 |
| 标准单行文本输入框 | `form.TextField(c, p, form.TextFieldSpec{...})` | 内置 `motion.FieldFocus()` 聚焦描边、错误红边与可选清除钮 |
| 卡片式搜索框 / 浮层搜索栏 | `form.SearchBox` / `form.PopoverSearchBar` | 空态显示占位，非空自动出现清除按钮；浮层搜索支持 Esc 先清后关 |
| 即时生效开关 / 2~5 互斥切换 / 连续滑杆 / 下拉 / 日期区间 | `form.Switch` / `form.Segmented` / `form.Slider` / `form.Select` / `form.DateRangePicker` | 开关仅用于立即生效的设置；2~5 项互斥优选 `Segmented`；日期区间自带预设与内联校验 |
| 锚点弹出菜单 / 右键菜单 | `overlay.Popover` / `overlay.ContextMenu` + `overlay.MenuItem` | 自动边界翻边、列边界约束、同心行圆角与渐隐滚动 |
| 模态弹窗 / 危险确认弹窗 | `overlay.ModalDialog` / `overlay.ConfirmDialog` | 仅在必须打断决策时使用；自动带遮罩、双层阴影与 Esc/外侧关闭 |
| 内容卡片 / 设置分组行 | `data.Card` / `data.SectionBlock` / `data.SettingRow` | 清晰实面底 + 1px 细边，不加浮层阴影、悬停不上浮、不卡片套卡片 |
| 状态徽标 / 状态圆点 | `data.Badge`（`Dot: true`） / `feedback.StatusDot` | 优先中性浅灰底 + 6px 语义彩点，颜色只表达状态 |
| 代码改动 +N/−M 统计 | `data.DiffStat` | 等宽数字 `tnum` + Unicode 负号 `−` |
| 折叠内容 / 实时行露出 | `data.CollapsibleBlock` / `data.Collapse` / `data.RevealRows` | 高度与透明度协调推进，支持 `Reduced` 无障碍瞬间切换 |
| 结构化列表表格 / 横滚条 | `data.Table` / `data.HorizontalScrollThumb` | **0 竖线 + 1px 行横线** + 数值右对齐 + 4px→6px 悬停加宽横滚滑块 |
| 空状态 / 异常占位 / 内联警告 / 顶部提示条 | `feedback.EmptyState` / `feedback.Banner` / `feedback.ToastCard` | 居中短说明 + 最多两个动作按钮；常驻待修错误用 `Banner`，瞬态提示统一走 `ToastCard` |

---

## 四、对标 Satin 的 6 条视觉与交互铁律

1. **令牌唯一源**：颜色一律取自 `theme.Palette`，字号/字重/间距/控件高度一律取自 `theme.Font*` / `theme.Weight*` / `theme.Space*` / `theme.Height*`，禁止业务层散落写死 `#hex` 与魔法尺寸。
2. **颜色只表达状态**：`p.Ok` / `p.Warning` / `p.Danger` / `p.Accent` 只用于明确状态和主焦点，不做大面积彩色装饰块、彩色阴影或渐变堆砌。
3. **主题过渡零撕裂（CI 强制）**：除 `internal/ui/theme/` 外，严禁裸写 `.Transition(...)`、`.Cache()`、`.AnimateColor(...)` 或 `p.Dark` 布尔硬切；统一经 `p.Hover` / `p.HoverWith` / `p.Motion` / `p.CacheLayer` / `p.AnimateColor` 与连续 `p.DarkMix`。
4. **扁平克制与层级分明**：卡片只靠明度微阶差 + 1px 细边界定（无阴影）；阴影仅用于浮层（`ApplyPopoverShadow`）与模态弹窗（`ApplyDialogShadow`）。
5. **键盘与无障碍内建**：所有动画控件必须接受 `reduced bool` 并走 `theme.AnimateToOrJump` / `theme.AnimatePoseOrInstant`（严禁传零时长 `ui.Animation{}`）；所有可点击纯图标必须提供清晰 `Label`；表单与浮层支持 Escape 退出。
6. **新增组件 4 步准入清单**：
   - ① 放入对应分类目录（单文件 ≤ 400 行，顶部写清中文职责注释）；
   - ② 仅依赖 `theme` 及同规范下层 UI 包（零 `*app`、零业务依赖）；
   - ③ 补齐该包的独立无头单测（覆盖浅/深色、点击/输入与禁用态）；
   - ④ 跑通 `make check && make race` 全绿再合入。
