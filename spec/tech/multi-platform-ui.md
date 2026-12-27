# 多端界面统一布局、顶行避让与动画规范

本规范约定 macOS、Windows 与 Linux 三端主窗口及副窗口（独立会话窗、独立面板窗）的单一顶行布局、窗口按钮避让、动态过渡不变量与发版前人工验收边界，适用于所有触及顶栏、侧栏、面板、副窗口及插件独立页页头的改动。

## 开发准则

### 1. 三端共用一套布局

- 主窗口与两种副窗口在 macOS、Windows、Linux 上共用同一套组件结构与布局算法。
- 平台差异仅允许出现在三处：
  1. 窗口按钮占位纯函数 `kit.ResolveWindowChrome(goos string, bar ui.TitleBar)`（`internal/app/state/kit/chrome.go`）；
  2. 创建窗口时的平台参数（如 `TitleBarHeight`、透明标题栏、隐藏菜单栏等）；
  3. 系统能力适配（快捷键文案、打开目录/文件管理器、系统权限等）。
- 业务与外壳布局代码禁止直接判断 `runtime.GOOS`，也禁止按平台另建一套顶栏或卡片内页头（不保留 `window-header`、`chat-top-row`、`InCardHeader` 等双轨分支）。
- 平台标识须可由测试显式传入（默认回退 `runtime.GOOS`），禁止使用包级可变平台开关，以便在任意宿主系统上并行验证三端几何。

### 2. 单条 40px 顶行与控件顺序

- 主窗口、独立会话窗与独立面板窗统一使用单条 **40px** 顶行（`TitleBarHeight` 与 `kit.MainToolbarHeight` 保持一致），主卡片顶边三端对齐 `y = 40`。
- 主窗口顶行从左到右固定为：
  `[左侧窗口按钮让位] [侧栏、后退、前进、搜索] [标题或页面页头] …… [页面按钮] [更新] [面板开关] [右侧窗口按钮让位]`
- 页面若要在顶部展示头像、标题、成员数或齿轮等操作按钮，统一经主壳顶行页头机制登记到顶行（与页面共享同一份状态与侧栏开合左边距动画），**不在主卡片内部再画第二条页头**。空态、加载中、加载失败时不向顶行展示页头。
- 右侧面板打开时，面板标签行落在顶行右段，右端为「面板开关 + 窗口按钮」留出位置；面板最窄宽与上下堆叠阈值必须计入右侧窗口按钮让位，上下堆叠时标签行回到卡片内不再重复避让。
- 借用面板页面在顶行空间不足以同时放下项目切换器与标签区时，标签区至少留出一个完整标签的宽度（标签总宽更小时按总宽，上限为文字上限 144 加固定占位），放不下时先连续缩短项目切换器文字（最窄仅留图标与箭头，悬停提示与读屏描述保留完整项目名），仍不够才压标签；切换标签时切换器宽度不变；空间充足时切换器保持自然宽度。标签区放不下一个完整标签时，标签缩短文字，保留图标和关闭按钮。标签宽和滚动位置必须出自同一份同帧几何，不用画完才更新的尺寸。连固定占位都放不下时，以左缘为准，只露图标。
- 拖动时布局不能依赖 `Size()` 信号（画完才更新，会晚一帧），测试要检查动作自带的那一帧。
- 更新按钮遵循单一位置规则：有面板开关时在其左侧 8px，无面板开关的页面在窗口按钮左侧 8px，面板最大化时在面板标签行内、面板开关左侧；无更新时独立页顶行内容也不得伸进窗口按钮区。
- 顶行空白处保持可拖拽移动窗口与双击最大化；Windows 自绘三枚按钮钉在右上角（高 40、各宽 46），保留弹窗压暗、最大化/还原状态同步（监听 `OnMaximize` / `OnUnmaximize`）与 `MaximizeButton()` 贴靠布局区域。

### 3. 窗口按钮避让规则（统一读函数，禁止写死）

- 所有顶行起点、左右留白与面板最窄宽均从 `kit.ResolveWindowChrome(goos, bar)` 返回的 `WindowChrome`（`LeftInset`、`RightInset`、`NavStartX`、`CustomButtons`）读取，**严禁在布局代码里硬编码 `72`、`86`、`110`、`138` 等平台像素数**。
- 四类场景的占位来源与取值约定如下（`kit.WindowCaptionButtonWidth = 46`）：
  - **macOS（普通态）**：左让位取框架 `bar.Left`，首个导航按钮 `NavStartX = bar.Left + 10`；右让位为 `0`。
  - **macOS（全屏态）**：框架 `bar.Left == 0` 即全屏，左让位为 `0`，`NavStartX` 收回到 `12`；右让位为 `0`。
  - **Windows**：应用自绘三枚等宽控制按钮（`CustomButtons = true`），左让位为 `0`，`NavStartX = 12`，右让位为 `WindowCaptionButtonWidth * 3`（即 138）。
  - **Linux（及其他）**：左右让位直接取框架 `bar.Left` 与 `bar.Right`（由桌面配置决定，任意一侧可能为 0）；`bar.Left > 0` 时 `NavStartX = bar.Left + 10`，否则为 `12`。

### 4. 动画与过渡不变量

- **不重叠**：任一帧内可见按钮两两不重叠，按钮不与顶行文字重叠，且不侵入窗口按钮区。
- **不来回反转**：单次开合、切全屏或更新胶囊状态变化期间，元素横向移动方向不反转（回头 ≤ 0.5px），顶行按钮纵向保持不动。
- **不突跳**：单帧位移不超过该次行程的 24%（随侧栏、面板或抽屉边缘移动的元素以对应边缘本帧位移为准；最大化、还原时，面板顶栏左缘自身也不超过行程的 24%，不跟边缘走的按钮不适用）。涉及「侧栏宽 + 左边距」复合位移时，先按统一进度计算绝对位置并取整，再减去已取整的容器宽。
- **停稳后不再动**：动画结束后继续推进 3 秒，控件位置变化不超过 0.5px。
- **可中途反向**：开合侧栏、开合面板、最大化/还原在途再次触发或反向时，必须从当前几何无缝接力，不能瞬移、重复闪出或残留双份按钮。
- **新旧内容不同时显示**：侧栏切换、更新胶囊切换归属、独立页切换（含常驻 TSX 独立页）等双层过渡，旧层退完后再显新层（任意帧较淡层透明度 ≤ 0.05），防止文字重影与双份操作按钮同时可见；独立页借用右侧面板最大化/还原时须复用冻结容器与淡出遮罩（`panelframe.BuildFrozenStageSlot`），切走后隐藏、不可点且读屏不可见。
- **减弱动效直达终点**：开启 `ReduceMotion` 或首帧初始化时直接跳到目标状态，不播放位移或宽度过渡。更新按钮占位过渡、Mac 进出全屏左上按钮与副窗口标题起点共用 `anim.NavStartXAnimation()`（180ms smoothstep，峰值斜率 1.5、零过冲）。

### 5. 必跑回归测试

改动顶部、侧栏、面板、副窗口或独立页页头时，按影响面运行以下测试（统一加 `GOWORK=off` 与 `-trimpath=false`）：

| 测试函数 | 所在文件 | 检查内容 |
| :--- | :--- | :--- |
| `TestResolveWindowChrome` | `internal/app/state/kit/chrome_test.go` | Mac、Mac 全屏、Windows、Linux（按钮在左/在右）窗口占位返回值。 |
| `TestMainWindowChromeLayoutMatrix` | `internal/app/shell/window_chrome_layout_test.go` | 三端（含 Mac 全屏、Linux 左右按钮）× 多页面（对话、新对话、群聊、市场、分屏，含侧栏逻辑分组）× 侧栏/面板/更新状态 × 宽窄窗：主卡片顶边 `y = 40`、顶行按钮零重叠、零侵入窗口按钮区、中心点不被拖动区遮挡、Windows 三按钮与 `MaximizeButton()` 区域。 |
| `TestTSXRailKeepAliveChromeLayoutMatrix` | `internal/app/shell/window_chrome_layout_test.go` | 常驻 TSX 插件独立页（借用右侧面板 + 3 个长标题标签）× 三端全矩阵：内容从 `y = 40` 下开始、标签不溢出且文字宽受上限约束、切走后不可见/不可点/读屏不可读、切回首帧不闪不移位且保活零重建。 |
| `TestPanelMinWidthHeaderControlsVisibleAndClickable` | `internal/app/shell/window_chrome_layout_test.go` | Windows 与 Linux 在 1240/1000/900 宽下面板拖到最窄（对话与群聊页）：页签区宽 ≥ 24，「＋」、弹出、最大化完整可见可点且零重叠、不越界；上下堆叠时在卡片内。 |
| `TestScopeSwitcherKeepsNaturalWidthWhenTabsOverflow` | `internal/app/shell/window_chrome_layout_test.go` | 宽度充足时项目切换器保持自然宽度；不足时先收缩切换器，标签区按总宽（上限单个最宽标签）预留且切换标签时切换器宽度不变。 |
| `TestActiveTabPinnedWhileResizing{Mac,Windows,LinuxRight}` | `internal/app/shell/panel_tab_resize_test.go` | 三端 4 个长名标签依次选中 1–4，逐帧 1px/7px 拖分隔条、拖窗口边与拖侧栏：当帧标签与关闭按钮不越界、宽度单调且松手 3s 不漂移。 |
| `TestAudibleInlineTabFitsWithScopeSwitcher` | `internal/app/shell/panel_tab_resize_test.go` | Mac 群聊页长名可关闭且带声音内联标签在首/中/末位均完整落于标签区内，切换声音前后项目切换器宽度不变。 |
| `TestPanelTabGeomMatchesLayout` / `TestPanelTabAlignX` | `internal/app/panel/frame/panel_header_tabs_test.go` | 估宽与实际布局误差 ≤ 0.5px（覆盖 8 短标签及图标/声音/关闭组合）；同帧对齐公式表格测试。 |
| `TestMainWindowFrames{MacWindows,Linux}` | `internal/app/shell/chrome_frames_test.go` | 四平台全场景逐帧（16ms）：收放侧栏（含分组）、开合/最大化/还原面板（含中途反向与「环境」显隐次数）、拖分隔条与缩放窗口、更新按钮全生命周期（含群聊页与下载 1%–100% 定宽）、页面切换、常驻 TSX 独立页冻结与切回、Mac 进出全屏、窄窗抽屉及四态悬停/按下；检验不重叠、单向不反转、单帧不突跳、停稳 3s 无尾跳、悬停按下稳固。 |
| `TestPopoutWindowChromeLayoutMatrix` | `internal/app/desktop/windows/windows_chrome_layout_test.go` | 两种副窗口 × 三端（含 Mac 全屏、Linux 左右按钮）× 默认宽/最小宽：40px 顶栏几何、零重叠、避让窗口按钮、Toast 偏移与 Windows 最大化状态联动。 |
| `TestPopoutWindowsFramesAllPlatforms` | `internal/app/desktop/windows/windows_chrome_frames_test.go` | 两种副窗口 × 四平台逐帧：拖宽拖窄、Mac 进出全屏、顶栏每个按钮悬停与按下。 |

### 6. 自动测试查不到、发版前需人工核验

无头测试与逐帧测试只能覆盖逻辑几何与合成渲染，以下真机表现须在发版前人工过一遍：

1. **Windows 125% / 150% DPI 缩放**：顶行 1px 细线、窗口自绘三按钮、面板标签与图标是否发虚或半像素错位。
2. **中文字体回退**：Windows 与不同 Linux 发行版回退中文字体后，顶行标题、群成员数、更新按钮、面板标签与副窗口标题是否被裁切或垂直偏心。
3. **Linux 不同桌面环境按钮位置**：GNOME / KDE / 常见窗口管理器下，按钮在左、在右、双侧或动态切换时 `ui.TitleBar` 回报是否准确。
4. **Windows 11 贴靠布局（Snap Layouts）**：悬停自定义最大化按钮时是否正常弹出系统贴靠菜单，拖动贴靠与双击最大化后图标与文案是否同步切换。
5. **Windows 11 原生材质与皮肤融合**：确认窗口隐藏创建 + DComp 探测生效，Mica / Tabbed / Acrylic 材质在明暗切换、自定义皮肤底色混合与窗口失焦时无闪白或标题栏断层，且主窗保持 `TitleBarHidden + HideWindowButtons`（绝不启用 `Frameless`）。
6. **三端内嵌 WebView 放置与弹窗遮挡**：确认浏览器与外置插件 HTML 视图在切页、滚动、窗口缩放以及主壳弹窗覆盖（`DialogHost` + `covers()` 遮挡）下坐标对齐、点击不穿透，后台极微透明度槽位不进入读屏无障碍树。

## 事实来源

- `internal/app/state/kit/chrome.go`、`internal/app/state/anim/motion.go`
- `internal/app/shell/view.go`、`internal/app/shell/rail_panel.go`、`internal/app/shell/stage_view.go`
- `internal/app/panel/frame/`、`internal/app/sidebar/rail/sidebar_body_slide.go`
- `internal/app/desktop/{windows,stage,bridge}/`
- 相关 rule：[`../domain/desktop-workspace.md`](../domain/desktop-workspace.md)、[`./mygo-runtime.md`](./mygo-runtime.md)、[`./verification-e2e.md`](./verification-e2e.md)
