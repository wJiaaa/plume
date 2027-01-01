# MyGo 1.0 运行时、主题动效与防坑契约

本规范沉淀 Plume 在 MyGo `v1.0.0-beta.20`（Retained Mode）下已实证的零重建主题、零重建语言与 26 条高危 API 及架构防回流红线（`P1–P28`），由 `scripts/ci/check-theme-transitions.sh`、`scripts/ci/check-mygo-pitfalls.sh`、`scripts/ci/check-backend-contracts.sh`（B7）与 `go tool mygo vet .` 联合机械强制。

## 开发准则

### 1. 零重建主题、过渡与离屏缓存（四条红线 + B7）

除 `internal/ui/tokens/theme/` 外，所有 `internal/ui/**` 与 `internal/app/**` 生产代码必须遵守：

- **零重建响应式主题（B7）**：主窗与独立副窗通过 `theme.Bind(palRes)` 绑定响应式色板（同步驱动 `c.SetThemes` 让 `s.Palette.*` 零重建插值），局部预览/单测作用域使用 `theme.ThemedBox(p, ...)` 或 `theme.Bind(theme.StaticReader(p))`。UI 构建函数严禁接收值参数 `p theme.Palette`（仅纯离屏计算与 `Draw` 辅助允许），统一经 `theme.Reader()` / `theme.Peek()` + `theme.ColorOf` / `theme.StyleOf` / `s.Palette.*` 取色；严禁使用 `theme.DynamicPalette`、`theme.ResolveReader` 或以 `palRes.Get` 驱动 `ui.DynamicOn` 重建子树。
- **悬停/聚焦颜色过渡与按压单轨**：使用 `theme.HoverAttr(cur.Animating)` / `theme.HoverOf(r)` / `theme.HoverWithOf(r, sp)` / `theme.LiveHover()`，严禁裸调 `s.Transition(...)` 或 `el.Transition(...)`；按压缩放统一走 `primitive.ClickableBoxSpec.PressScale` 受控单轨（自动响应 `ReduceMotion` 与 `motion.Profile.Feedback`；带 `HasExpanded`/`Expanded` 的浮层锚点由 `ClickableBox` 自动拆分为外层静止锚点壳 + 内层弹性按压层，既保留按压手感又保证外挂浮层零抖动），严禁在 `ClickableBox` 外裸写 `s.Pressed/GroupPressed(...s.Scale(...))`。
- **结构性出入场过渡**（弹窗/浮层/抽屉/遮罩/折叠/标签/Toast/滚动）：使用 `theme.MotionAttr(sp)` / `theme.ApplyMotion(el, tr)`，严禁裸调 `Transition(...)`。
- **离屏 GPU 缓存与明暗插值**：严禁裸调 `el.Cache()`（避免明暗渐变期逐帧重建离屏纹理）；局部前景/图标色动画使用 `theme.AnimateColorTo` / 响应式 `theme.ColorOf` 及连续 `cur.DarkMix` + `theme.Lerp`，严禁裸调 `el.AnimateColor(...)` 或使用 `p.Dark` 布尔硬切。

### 2. 零重建语言切换契约

- 挂载态视图构建体严禁直接调用 `c.Locale()` 或 `i18n.Locale()`（会置位 MyGo `e.langInBody=true` 导致切换语言时全树重建），亦严禁在 `internal/app/state/kit/` 之外直调 `editor.DiffView(...)`（P20，统一复用 `kit.DiffView`）。
- 所有响应式界面文案必须放进 `func() string`、`ui.NewMemo`、`ui.Watch` 或 `ui.DynamicOn` 的键函数中读取；无参多语函数直接传 `locales.Xxx`，严禁套一层冗余闭包 `func() string { return locales.Xxx() }`（P21）。

### 3. MyGo v1.0.0-beta.20 高危 API 与架构防回流契约（26 条防回归红线，P1–P28）

- **构建与测试参数**：所有 Go 命令显式 `GOWORK=off`，所有 `go test` 显式 `-trimpath=false`（保障 MyGo 1.0 自动源码调用点身份稳定）。
- **信号写入与渲染纯净**：
  - 严禁在视图构建体或 `ui.Effect` 同步体内调用 `Signal.Set` 或任意原生信号的 `Bump*`/`Set*` 写方法（触发 `OwnedWrites`，改用 `ui.NewMemo`、`ui.Watch` 回调或 `c.Post`）。
  - 严禁在非主线程 goroutine 中读取信号（`Signal.Get()`、`Async.Err()` 或向 `fmt.*` 传入信号，由 `go tool mygo vet .` 与开发期 Inspector 联合拦截），须在启动协程前于主线程取值或经 `c.Post` 读取。
  - **主线程窗外探针禁调 `ui.Current()` 判空**：MyGo `ui.Current()` 在窗口上下文外会直接 `panic`（不会返回 `nil`）。托盘菜单、`Application.Ready` 生命周期、跨窗口切会话/切目录、剪贴板兜底等可能在窗口外执行的主线程路径严禁写 `if c := ui.Current(); c != nil`，须改用主线程有窗/无窗安全探针 `theme.TryCurrentUI()`（仅限主线程使用，不可在后台协程中用作线程身份判断）。
  - 严禁在 `.Draw`/`.DrawOver` 回调内调用 `Signal.Get()` 或写回 `*Rects[...]` 命中缓存（改用 `Peek()` + `theme.RepaintOn` / `ui.Watch` 调 `el.Repaint()`，命中几何用稳定句柄 + `Element.Bounds()`）。
  - 严禁调用全窗 `win.Invalidate()`（改用响应式信号或目标元素 `el.Repaint()`）。
  - 元素 `.Size()` 必须在构建期绑定 `sz := el.Size()`，严禁在闭包内直接连调 `el.Size().Get()` 重复分配测量订阅（`c.Size().Get()` / `ctx.Size().Get()` 除外）。
- **样式与终端主题安全**：
  - 严禁裸写非零 `style.Color{R:...}` 字面量（统一用 `style.RGB`/`RGBA`/`Hex` 或 `theme.Palette`）。
  - 严禁向 `s.Left`/`Top`/`Right`/`Bottom` 传负值 `s.Px(-...)`（视觉偏移改用 `s.X`/`s.Y` 或 `s.Margin`）。
  - 严禁在 `s.Hover`/`s.Pressed`/`s.When`/`s.Enter`/`s.Exit` 内传动态颜色函数（应包裹在 `s.Dynamic` 中生成常量属性）。
  - 严禁调用 `c.SetTheme(...)` 锁死单主题覆盖系统外观。
  - 带 `terminal.View` 的终端必须配置 `Options.Theme` 与 `Options.DarkTheme` 并调用 `term.SetTheme(light, dark)`，严禁调用 `term.UseTheme(...)`（会被每帧覆写回默认浅色）。
- **减弱动效瞬切与 `ui.List` 稳定**：
  - MyGo 零值 `ui.Animation{}`（`Duration == 0` 且无 `Spring`）会静默退化为 **500ms 默认 Smooth 弹簧**；瞬切必须使用 `theme.AnimateToOrJump` / `Jump`（滚动瞬跳直接设 `ScrollState.Y`），严禁构造无 `Spring` 的 `Duration: 0` 动画、向动画原语/工厂传入或返回负 `Duration`（P18，合法 `ui.Transition` 短路放行）或使用 `AnimOrInstant`。
  - 严禁读取静态 `p.Reduced` / `pal.Reduced`；窗口级减动效统一经 `c.SetMotion` 写入，滚动物理等窗口级交互优先直读 `c.Preferences().ReduceMotion`（防止局部静态 `theme.ThemedBox` 预览绕过窗口减动效），主题组件通过 `theme.Reduced()` / `theme.ReducedOf(r)` / `a.ReduceMotion()` 实时热响应；自 `beta.16` 起无限重复的 `ui.Loop` / `Timeline` 遇到 `DisableAnimations()` 不再被打停，且在 `ReduceMotion` 开启时停在末值、关闭后自动从首帧恢复。
  - 传给 `ui.List` / `ui.For` 的数据读取器必须经结构等值 `ui.NewMemoFunc` 稳定化，减少无关刷新触发的列表同步。含切片的条目类型优先实现 `Equal(T) bool`，避免退化为 `reflect.DeepEqual`，减少同键行因误判值变化而重挂。`ui.List` 同步时会随锚点迁移已知行高。
- **`ui.OnFrame`、`ui.Watch` 与 `Placer` 滚动**：
  - `ui.OnFrame` 回调返回 `false` 时，即使内部调用了 `loop.Start()` 也会被帧循环强制 `Stop()`；正确范式是挂载期单次创建 `loop` 并以 `needNextFrame` 返回值续帧。
  - **`ui.Watch` 在挂载期会以 `(initVal, zero)` 同步触发一次 `apply` 回调**；若仅需响应后续变更，须自行维护 `first` 守卫跳过首帧。
  - `editor.View` / `DiffView` 因调用 `Placer` 滚动分发落在 Pass 2、晚于外层普通容器 `OnScroll`（Pass 1），嵌套防穿透锁须用 `kit.GuardNestedEditorScroll`；且自 `beta.14` 起 `editor.State/DiffState.ScrollY/ScrollX/MaxScrollX/VisibleLines` 均为响应式订阅读取，构建体、快照与帧后观察必须以 `ui.Untrack(...)` 包裹避免触发未追踪告警或在 `ui.Dynamic` 中误重建。
  - 布局/几何回读优先使用原生 `ui.AfterFrame`（绑定组件生命周期、支持批量写信号且稳态零额外帧），避免借 `.DrawOver` + `c.Post` 延迟回写。
  - 主窗关窗拦截统一消费原生 `CloseEvent.Quitting` 区分用户关窗与应用退出，不再手工串联 `OnBeforeQuit`/`OnQuitCanceled` 布尔状态。
- **Overlay、Tooltip、Modal、三层快捷键与 Toast 防误关**：
  - `ui.ToastViewportBase` 位于 `coreOverlay` 内部，Toast 卡片内严禁调用 `.Tooltip(...)`；生产代码严禁保留空 `ui.Overlay(func() {})`（P19）。
  - 全屏暗幕模态弹窗已有 `backdrop.OnPress` 时严禁叠写 `card.OnPressOutside` / `PressedOutside`（防点击上层 Toast 误关弹窗）。
  - `Modal()` 会使底层整棵树 inert 并屏蔽无障碍与 Hover：预热帧/退场不可见态绝不可挂 `.Modal()` 且须挂载透明离屏效果；常驻可复开大弹窗统一使用 `overlay.BindDialogHost`、`DialogHost.Build` 与 `BindCard`，由同一宿主处理首绘、退场、重开和键鼠焦点归还。
  - MyGo 1.0 `Tooltip` 带 `layerEscape` 且依赖稳定 `nodeID`，交互开关按钮不得在点击后通过 `ui.Dynamic` 销毁重建；内嵌于模态窗的浮层统一使用 `overlay.Popover`。
  - 生产 UI 严禁使用 `.OnShortcut(0, ui.KeyEscape, ...)`，按三层消费模型分别使用控件 `OnKey` → 浮层 `.OverlayShortcut(0, ui.KeyEscape, ...)` → `ui.Show` 门控的 `ui.Shortcut`；自 `beta.19` 起，浮层内聚焦按钮优先消费无修饰 `Enter`/`Space`，再回落至 `OverlayShortcut`。
- **拖拽与托盘契约**：
  - 状态化拖拽使用 `DragEnded()` 时必须配套 `PressCanceled()` 清态防卡死；`Dragged()` 返回单帧位移增量，严禁对其做 `dx*dx+dy*dy` 阈值判断（须累计位移并用指针坐标命中 `Bounds`）。
  - `mygo.Tray.OnClick` 仅在无 `Menu` 时生效，配置了 `Menu:` 的托盘严禁注册 `OnClick`。
- **单写口、平台材质、WebView、链式事件回调与架构防回流（P22–P28）**：
  - `internal/ui/tokens/**` 严禁新增以 `*ui.Context` / `*ui.Theme` 为键的全局上下文锁表，统一使用 `ui.ThemeKey`（P22）。
  - 严禁开启 `DisableAutoDimming: true`，严禁向 `AnimationFrameRate` 传 `<= 0`（P23）。
  - 单写口约束（P24）：`c.SetThemes` 仅允许在 `internal/ui/tokens/theme/context.go` 调用；`c.SetMotion` 仅允许在 `internal/app/state/settings_reactive.go` 调用。
  - 核心架构防回流（P25）：严禁回流 `UISignals` / `UIDomain` 粗粒度总线、`activePopoverHost` 全局浮层宿主与已合并退役的独立 `liquidglass` 包导入。
  - Win11 / WebView 平台红线（P26）：主窗严禁启用 `Frameless: true`（Windows 保持 `TitleBarHidden + HideWindowButtons`）；Windows 分支禁 `VibrancyHUD`；外观材质页禁硬编码 `runtime.GOOS`；全仓禁 `SetVibrancyTint`；`viewport_stack.go` 后台极微透明度（如 `Opacity(0.004)`）WebView 槽位必须在同一元素链配对非 `false` 的 `.AccessHidden(...)` 隔离无障碍树。
  - 交互子树稳定性（P27）：`internal/app/chat/**` 严禁调用 `ReparentTo` 强行搬运节点（每窗格保持单实例常驻 Composer 派生布局模式）；`internal/app/settings/**` 严禁以 Locale 驱动 `ui.DynamicOn` 重建子树（精确排除关于页两处只读发布说明 Markdown 渲染）。
  - 链式事件回调与禁止 `On*(nil)`（P28）：自 `beta.17` 起 `ui.Element` 的 `OnFocus`、`OnHover`、`OnPress`、`OnPointerMove`、`OnKey`、`OnPointer` 采用链式追加语义（传 `nil` 为静默空操作或误置交互标志，`OnClick(nil)` 亦会误置可点击标志）；全仓 `internal/{ui,app}/**` 生产代码严禁向 `ui.Element` 链调用 `.OnFocus(nil)`、`.OnHover(nil)`、`.OnPress(nil)`、`.OnPointerMove(nil)`、`.OnClick(nil)`、`.OnKey(nil)`、`.OnPointer(nil)`，需条件关闭或动态禁用回调时须在回调内读信号短路或控制元素状态。

### 4. MyGo v1.0.0-beta.20 实证变更与本地补丁状态

- **现存 6 份本地补丁（`scripts/build/mygo_locale.py` 管理，`EXPECTED_VERSION = "v1.0.0-beta.20"`）**：保留 `mygo-locale.patch`、`mygo-coretext-cjk-punct.patch`、`mygo-richtext-hover.patch`、`mygo-shader-masked-glyph.patch`、`mygo-textselect-scroll.patch`（已 rebase 至 `beta.20` `selectEdgeStep`，保留 `dragScrollSpeedInset` 滚动内边距划选自动滚屏）与 `mygo-webview-covers.patch`；原 `mygo-windows.patch` 已于 `3ca0fa629` 移除，桌面快捷方式 `AppUserModelID` 写入迁入 `scripts/build/windows.nsh` 的 `.onInstSuccess`。
- **上游依赖替换保留**：`go.mod` 中 `github.com/egoist/mygo-tsx` 仍指向 fork 以适配 `ui.NumberInput` 返回 `*ui.NumberInputElement`（`egoist/mygo-tsx#5` 合入前不得删除）。
- **`beta.20` 实证能力与防坑**：图片解码内置 64Mi 像素上限（背景滤镜与缩略图统一经 `ui.DecodeBitmap` / `ui.DecodeBitmapScaled`）；`ui.Image` 仅设 `MaxWidth` 可按原图比例自适应；无头测试 `ui/tester.go` 严格执行点击裁切可见性校验（先滚入视口再点击）；`selectEdgeStep` 仍绕过 `OnScroll`，聊天流继续保留 `SyncDragSelectScroll` 与 `forwardQuoteOverlayScroll`。

## 检查点

- 无头测试均检查 `tt.Untracked()` 与 `tt.StaticEffects()` 为空，无 `mygo vet` 警告。
- 切换主题与切换语言时无全树重建闪烁、无离屏纹理反复重绘、无减弱动效退化为 500ms 弹簧。
- 校验命令：`bash scripts/ci/check-theme-transitions.sh`、`bash scripts/ci/check-mygo-pitfalls.sh`、`make vet`、`make check-backend-contracts`。

## 事实来源

- `scripts/ci/check-theme-transitions.sh`、`scripts/ci/lib/theme_transitions_ast.go.tmpl`、`scripts/ci/lib/test_theme_transitions.py`
- `scripts/ci/check-mygo-pitfalls.sh`、`scripts/ci/lib/mygo_pitfalls_ast.go.tmpl`、`scripts/ci/lib/test_mygo_pitfalls.py`
- `internal/ui/tokens/theme/`、`.agents/skills/mygo-maintenance/SKILL.md`
- 相关 rule：[`ui-design-system.md`](./ui-design-system.md)、[`app-concurrency.md`](./app-concurrency.md)、[`../comments.md`](../comments.md)
