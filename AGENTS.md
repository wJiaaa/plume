# Plume 工程与协作规范（AGENTS.md）

本文件是 Plume 仓库面向**人类开发者与 AI 编程助手**的权威工程规范单一事实源。所有新增代码、重构与评审均须遵守本规范红线：开发期走 L1/L2 极速并发增量闭环，合并推送与 CI 由 `bash scripts/ci/check.sh` 兜底全量门禁。

> **云舟（Flows）协作与闭环约束**：
> - **独立 Profile**：本仓库关联独立 profile `plume`。所有 `flows-cli` 命令或脚本前必须显式附加 `FLOWS_CLI_PROFILE=plume`（如 `FLOWS_CLI_PROFILE=plume flows-cli ...`），不要使用默认 profile 或指向其他站点的 `flows-mcp`。
> - **项目级 Skill 优先**：本仓库内的云舟任务建单、描述、子任务、Todo、标签、评论与关单，一律遵循项目内置的 `.agents/skills/plume-flows-{authoring,lifecycle,ship}`（优先于全局通用 Flows Skill）。
> - **提交与收尾联动**：涉及云舟任务的 Git Commit 标题末尾统一附 `(flows #<id>)`（多任务写 `(flows #17, #18)`）；未经用户要求不私自 `commit`/`push`，但**一旦用户要求提交代码，须同步走完 `plume-flows-ship` 的验收评论、提交登记、Todo 勾选与关单闭环**，不再等用户事后单独提醒。

---

## 1. 全仓原子化分层架构与模块边界（CI 强制，详见 ADR-0005）

1. **双模块结构（严禁提交 `go.work`）**
   - 根模块 `module plume`（Go `1.27.4`）承载桌面端与全部 `internal/*` 原子包。
   - 独立契约子模块 `pkg/go.mod`（`module github.com/wJiaaa/plume/pkg`，Go `1.22.0`）必须保持**纯 Go 标准库、零第三方依赖、零 cgo、无 `replace`/`tool`**。
   - 所有 Go 命令必须显式设置 `GOWORK=off`。
2. **薄根入口、目录扇出 ≤ 7 与单包 ≤ 12 硬红线（`scripts/ci/check-package-layout.sh`，零豁免基线）**
   - **极薄根目录**：仓库根目录仅允许存在 `main.go`（≤ 30 行，仅调用 `shell.Run()`）与 `automation_e2e.go`（≤ 15 行，`-tags=e2e` 构建桩），严禁在根目录平铺任何业务或测试 `.go` 文件。
   - **资产目录洁净**：`resources/` 仅保留应用安装包图标源（`icon.png`）；所有运行期 UI 图片与厂商 SVG 一律放 `internal/infra/assets/` 并经 `//go:embed` 嵌入。
   - **`internal/` 仅保留 5 个顶层大域**：`infra/`（L0 基础底座）、`core/`（L1 核心业务领域）、`plugin/`（L1/L3 原生插件微内核）、`ui/`（L2 四级原生 UI 原子体系）、`app/`（L3 垂直业务原子应用）。`internal/` 与 `internal/app/` 根目录严禁平铺 `.go` 文件。
   - **目录扇出宽度 ≤ 7**：`internal/` 与 `pkg/` 下任意非叶子代码目录的直接子目录数不得超过 **7 个**。
   - **全仓原子单包上限 ≤ 12**：全仓任意单个 Go 包（含 `internal/app/shell`）手写生产 `.go` 文件数不得超过 **12 个**（历史豁免基线已彻底清零移除）。
3. **严格自底向上单向依赖白名单（`scripts/ci/check-imports.sh`）**
   - 任何包不得反向引用根包 `plume`；除根 `main.go` 外，任何包不得反向引用 `plume/internal/app/shell`。
   - **L0/L1 与 `plugin/host` 零 GUI 依赖（后端与数据层权威规范详见 `docs/features/backend-data-and-pure-mygo10-architecture.md`）**：`internal/infra/**`、`internal/core/**` 与 `internal/plugin/host/**` 严禁引用 `mygo/ui`、`mygo/markdown`、`mygo/shader`（仅受控纯 Go SQLite 白名单 `{core/session, core/agent/runtime/diagnostics, plugin/builtin/documents, plugin/builtin/web/browser}`——并按 `#016` 统一收归 L0 `infra/storage/sqlitedb`——允许 `mygo/plugins/sqlite`，`infra/locales` 允许 `mygo/i18n`；所有配置与 JSON 持久化写盘统一经 `infra/storage/{atomicfile,jsonstore}`，严禁裸调 `os.WriteFile`/`os.Rename`）。
   - **L2 UI 四级单向递增**：`internal/ui/tokens` → `atoms` → `molecules` → `engines` 严禁逆向依赖，且全系零 `*app`、零业务领域包、零 `plugin/host` 与 `pkg/pluginsdk` 依赖（仅 `tokens/codetheme` 允许 `infra/locales`，`engines/pluginsurface` 允许 `pkg/uischema`）。
   - **L3 垂直业务域零横向互引与零双轨契约**：`internal/app/{panel,settings,desktop,sidebar,chat}/**` 五大垂直业务域彼此禁止横向 `import`（且 `panel/*` 六个叶子面板包彼此零互引，仅 `panel/frame` 单向组合），跨大域联动统一经各包最小显式单轨 `Host` 子契约（严禁新增 `Foo/FooFunc` 或 `Foo/FooFor` 双轨字段）由 `internal/app/shell/wire*.go` 装配，主线程状态收敛在 `state.App`（零互斥锁），并发状态收敛在 `state.Runtime`（`scripts/ci/check-app-concurrency.sh` 强制检查）。
   - `internal/app/**` 与根包 `plume` 严禁直引 `internal/plugin/host` 或 `pkg/pluginsdk`，必须经 `internal/plugin/runtime` 装配。
   - 常规 `GOFLAGS=""` 构建严禁包含 `github.com/egoist/mygo/plugins/automation`，仅 `-tags=e2e` 恰引入一份。
4. **原生插件生产安全红线（ADR-0002）**
   - 生产装配固定注入拒绝型 `DenySandboxLauncher`（无 OS 隔离后端时零 PID 返回 `isolation_unavailable`），禁止以普通 `exec.Command` 降级。
   - 未签名开发开关仅在 `-tags plumeplugindev` 且 `PLUME_ALLOW_UNSIGNED_PLUGINS=1` 时生效；坏签名绝不当作未签放行。

---

## 2. 文件规模、命名与可读性规范（CI 强制）

1. **单文件 ≤ 650 行硬红线（`scripts/ci/check-file-size.sh`）**
   - 所有手写生产 `.go` 文件不得超过 **650 行**（含注释与空行）；仅按 Go 官方约定自动豁免包声明前带 `// Code generated .* DO NOT EDIT\.` 标记的机器生成文件（如 `internal/infra/locales/catalog_gen.go`）。
   - 历史基线 `scripts/ci/file-size-baseline.txt` 已清零，严禁新增任何超限手写文件或回添基线。
   - 测试文件建议控制在 **600 行以内**，按场景拆分独立测试文件。
2. **反恶意压行、优先统一封装降重、再语义拆解（CI 强制：`scripts/ci/check-code-readability.sh`）**
   - **设立初衷**：650 行单文件硬上限的根本目的是驱动高内聚、低耦合、公共逻辑统一封装与清晰职责分层，绝非逼迫代码把多条逻辑硬塞进单行凑数。
   - **5 条 AST 反压行红线（零误报，豁免注释/URL、>32 字符字符串/SVG/提示词字面量、多返回值 `v, ok, err := fn()` 与自动生成文件）**：
     - **严禁超长压缩逻辑行（R1）**：剔除注释并将 `> 32` 字符字符串字面量折算为 16 字符后，严禁新增有效逻辑宽度 `≥ 180` 字符的压缩代码行（推荐舒适行宽 `≤ 120–140` 字符）。
     - **严禁无关多变量并排挤单行赋值（R2）**：严禁将多个无关变量、信号或初始化并排挤入单条 `:=` / `=` 语句（`≥ 4` 独立项且有效宽 `≥ 90`，或 `3` 独立项且有效宽 `≥ 120`；成对坐标 `x, y := ...`、短归零与多返回值调用正常豁免）。
     - **严禁复杂结构体字面量或内联闭包强压单行（R3）**：严禁将含 `≥ 2` 条语句、或超长/同行堆叠的内联 `func(...) { ... }` 闭包强压成单行（正常短小的 `func() string { return x }` 与单行 `theme.ColorOf` 取色回调豁免）。
     - **严禁单行显式分号强拼多条语句与删逻辑空行（R4）**：严禁在同一代码块（函数体/分支/`case`）内用显式 `;` 单行硬拼多条独立语句，严禁为省行数删除逻辑分段空行（合法 `for`/`if`/`switch` 初始化分号天然豁免）。
     - **严禁无语义机械碎拆命名（R5）**：严禁产出 `*_part2.go`、`*_extra.go`、`*_more.go`、`*_[0-9]+.go` 等无业务语义的强拆文件名（合法平台/架构/版本后缀如 `_darwin`/`_386`/`_v2`/`_120fps` 与语义 UI 交互名如 `*_show_more.go` 正常豁免）。
   - **正确解法与零豁免硬门禁**：当文件自然排版膨胀时，**第一优先级**是抽提跨模块或同包重复模式与通用 helper 到 L2 `internal/ui/`、`internal/app/state/kit` 或包内公共封装降重；**第二优先级**才是按清晰业务子职责语义化拆文件或拆包。历史基线 `scripts/ci/code-readability-baseline.txt` 已清零，严禁新增任何违规或回添基线。
3. **函数与结构体高内聚**
   - 业务逻辑/算法函数目标 **≤ 80 行**，UI 布局构建函数目标 **≤ 120 行**，嵌套深度不超过 4 层；超过时优先提取语义清晰的子函数或纯计算辅助函数。
   - 新增模块共享状态归入 `internal/app/state` 对应子文件或命名子结构体，纯通用展示/无状态辅助归入 `internal/app/state/kit`，新交互域归入对应 `internal/app/<domain>/<atom>` 原子包，严禁把业务逻辑堆回 `internal/app/shell`。
4. **文件命名即模块位置与纯净 `doc.go` 规范**
   - 各原子包统一按 `<领域前缀>_<子职责>.go` 命名（例如 `panel_git_diff_item.go`、`settings_models_fetch.go`、`chat_tools_approval.go`、`tool_bash.go`），确保仅浏览目录树即可秒定位源码。
   - 每个独立 Go 包必须提供清晰的包级中文注释（优先使用纯净 `doc.go`：仅含包职责边界与不变量注释及 `package` 声明，严禁在 `doc.go` 中塞入 `type`/`func`/`var`/`const` 代码声明）；每个生产文件顶部必须用 1–3 行中文注释说明该文件的单一职责与核心入口。
5. **三级中文注释与低认知负荷代码风格**
   - 全仓库使用 `gofmt` 标准格式，注释使用简洁准确的中文，聚焦**职责边界、设计意图、线程/锁所有权、失败原子性、非显而易见的不变量与陷阱原因**（不写复述代码的废话注释）；L3 应用层界面文案统一走 `internal/infra/locales` 响应式词条，禁止自建大型硬编码中文 `Labels` 透传表。
   - 所有跨包导出的类型、常量、函数与方法必须有规范中文 GoDoc 注释；避免 `≥ 2` 个位置布尔参数（改用具名 `Options`/`Spec`）。

---

## 3. UI 四级原子体系、主题动效与 MyGo 约束（CI 强制）

1. **四级原子设计铁律与组合优先原则（详见 `docs/features/ui-ux-design-system.md` 与 `internal/ui/README.md`）**
   - 通用 UI 组件与纯视觉引擎必须按原子级别归入 `internal/ui/{tokens,atoms,molecules,engines}/` 对应子包，严禁在业务包内重复手搓通用控件或硬编码 `#hex` 色值；新增组件必须零 `*app`、零业务包依赖、零 Emoji 图标并附独立无头单测。
   - **底层原语组合优先**：一切新增可点击块、按钮、菜单项、芯片与交互行必须优先组合 `atoms/primitive.ClickableBox`（13 `BoxTone` × 8 `RadiusToken`）+ `primitive.Text`（单行截断/安全扫光）+ `atoms/action.AnimatedIconGroup`，严禁在业务或新分子中重复手写 `ui.ButtonBase` 五态变色；容器表面优先用 `primitive.Surface` / `BackdropBlur`；锚定浮层/上下拉/右键/补全菜单一律复用 `molecules/overlay.Popover` 三层零 `ClipMask` 底座；表单校验走 `molecules/form.Field` 内联展示；滚动容器统一走 `atoms/layout.NativeScroll` 及对应物理辅助（对话流卡片内严禁嵌套独立滚动条）。
   - 遵循 Satin 去 AI 味视觉原则：颜色只表达状态、卡片无浮层阴影且悬停不上浮（阴影仅用于 Popover 与 Dialog）、表格 0 竖线 + 1px 行横线 + `tnum`、字阶/间距/高度/圆角取自 `internal/ui/tokens/theme/tokens.go` 与 `Palette`，动效时长与缓动取自 `internal/ui/tokens/motion/` 并在稳态 `0fps` 停钟。
2. **主题过渡、零重建绑定与离屏缓存四条红线（`scripts/ci/check-theme-transitions.sh` 自动检查）**
   所有 UI 生产代码（`internal/app/**` 与 `internal/ui/**`，除 `internal/ui/tokens/theme/` 外）必须遵守：
   - **零重建响应式主题**：主窗与独立副窗通过 `theme.Bind(palRes)` 绑定响应式色板（同步驱动 `c.SetThemes` 让 `s.Palette.*` 零重建插值），局部预览/单测作用域使用 `theme.With(p, ...)` / `theme.ThemedBox(p, ...)`；UI 构建函数严禁新增过渡期值参数 `p theme.Palette`，统一经 `theme.Reader()` / `theme.Peek()` + `theme.ColorOf` / `theme.StyleOf` / `s.Palette.*` 取色（仅纯值计算与 `Draw` 绘制辅助接收 `theme.Palette`）。
   - **悬停/聚焦颜色过渡**：使用 `theme.HoverAttr(cur.Animating)` / `theme.HoverOf(r)` / `theme.HoverWithOf(r, sp)` / `theme.LiveHover()`，禁止裸调 `s.Transition(...)` 或 `el.Transition(...)`。
   - **结构性出入场过渡（弹窗/浮层/抽屉/遮罩/折叠/标签/Toast/滚动）**：使用 `theme.MotionAttr(sp)` / `theme.ApplyMotion(el, tr)`，禁止裸调 `Transition(...)`。
   - **离屏 GPU 缓存与明暗插值**：禁止裸调 `el.Cache()`（避免明暗渐变期逐帧重建离屏纹理）；局部前景/图标色动画使用 `theme.AnimateColorTo` / 响应式 `theme.ColorOf` 以及连续 `cur.DarkMix` + `theme.Lerp`，禁止裸调 `el.AnimateColor(...)` 或使用 `p.Dark` 布尔硬切。
3. **MyGo v1.0.0-beta.8 Retained Mode API 契约与防回归红线（`scripts/ci/check-mygo-pitfalls.sh` 与 `go tool mygo vet .` 自动检查）**
   所有 UI 与桌面壳层生产代码必须遵守以下已实证的 MyGo 1.0 底层契约，杜绝隐式退化与真机破损：
   - **构建与测试参数**：所有 Go 命令显式设置 `GOWORK=off`，所有 `go test` 显式携带 `-trimpath=false`（保障 MyGo 1.0 自动源码调用点身份定位与无头测试稳定）。
   - **响应式信号与 `mygo vet` 红线**：严禁在视图构建体或 `ui.Effect` 中调用 `Signal.Set` 或同步调用 `Signals.Notify(...)`（改用 `ui.NewMemo`、`ui.Watch` 回调或 `c.Post`）；严禁在 `Draw`/`DrawOver` 回调内调用 `Signal.Get()` 或写回 `*Rects[...]` 命中缓存（改用 `Peek()` + `theme.RepaintOn` / `ui.Watch` 调 `el.Repaint()`，命中几何用 `Element.Bounds()`）；严禁调全窗 `win.Invalidate()`；元素 `.Size()` 必须在构建期绑定 `sz := el.Size()`，严禁在闭包内直接连调 `el.Size().Get()` 反复分配测量信号。
   - **样式、主题与零重建语言契约**：严禁裸写非零 `style.Color{R:...}` 字面量（统一用 `style.RGB`/`RGBA`/`Hex` 或 `theme.Palette`）；严禁向 `s.Left/Top/Right/Bottom` 传负值 `s.Px(-...)`（视觉偏移用 `s.X`/`s.Y`）；严禁在 `s.Hover`/`s.Pressed`/`s.When`/`s.Enter`/`s.Exit` 内传动态颜色函数（应包裹在 `s.Dynamic` 中生成常量属性）；严禁调用 `c.SetTheme(...)` 锁死单主题；带 `terminal.View` 的终端必须配置 `Options.Theme` 与 `Options.DarkTheme` 并调用 `term.SetTheme(light, dark)`，严禁调用 `term.UseTheme(...)`。**零重建语言切换**：挂载态视图构建体严禁直接调用 `c.Locale()` / `i18n.Locale()`（否则会置位 MyGo `e.langInBody=true` 导致切语言全树重建），文案必须放进 `func() string`、`ui.NewMemo`、`ui.Watch` 或 `ui.DynamicOn` 键函数中读取。
   - **减弱动效瞬切与 `ui.List` 稳定**：MyGo 零值 `ui.Animation{}`（`Duration == 0` 且无 `Spring`）会退化为 **500ms 默认 Smooth 弹簧**，瞬切必须使用 `theme.AnimateToOrJump` / `theme.AnimatePoseOrInstant`（滚动瞬跳直接设 `ScrollState.Y`）。严禁读取静态 `p.Reduced`，一律通过 `theme.Reduced()` / `theme.ReducedOf(r)` / `a.ReduceMotion()` 实时热响应。传给 `ui.List` 的数据读取器必须经结构等值 `ui.NewMemoFunc` 稳定化，避免无关域刷新触发 `virtual.sync()` 清空行高缓存引起滚动漂移。
   - **`ui.OnFrame`、`ui.Watch` 与 `Placer` 滚动契约**：`ui.OnFrame` 回调返回 `false` 时即使内部调用了 `loop.Start()` 也会被帧循环强制 `Stop()`，正确范式是挂载期单次创建 `loop` 并以 `needNextFrame` 返回值续帧；**`ui.Watch` 在挂载期会以 `(initVal, zero)` 同步触发一次 `apply` 回调**（若仅需响应后续变更，须自行维护 `first` 守卫跳过首帧）；`editor.View`/`DiffView` 因调用 `Placer` 滚动分发落在 Pass 2、晚于外层普通容器 `OnScroll`（Pass 1），嵌套防穿透锁须用 `kit.GuardNestedEditorScroll`。
   - **Overlay、Tooltip、Modal、三层快捷键与 Toast 防误关**：`ui.ToastViewportBase` 位于 `coreOverlay` 内部，Toast 卡片内严禁调用 `.Tooltip(...)`；全屏暗幕模态弹窗已有 `backdrop.OnPress` 时严禁叠写 `card.OnPressOutside`（避免点击上层 Toast 误关弹窗）；`Modal()` 会让底层整棵树 inert 并屏蔽无障碍与 Hover，预热帧/退场不可见态绝不可挂 `.Modal()` 且必须挂载透明离屏效果，常驻可复开大弹窗使用双层 Overlay（`theme.MountModalGuardLayer` + `theme.DialogReopenGen`）保证关闭后焦点准确归还底层输入框；MyGo 1.0 `Tooltip` 带 `layerEscape` 且依赖稳定 `nodeID`，交互开关按钮不得在点击后通过 `ui.Dynamic` 销毁重建；内嵌于模态窗的浮层统一使用 `overlay.Popover`；生产 UI 严禁使用 `.OnShortcut(0, ui.KeyEscape, ...)`，按三层消费模型分别使用控件 `OnKey` → 浮层 `.OverlayShortcut(0, ui.KeyEscape, ...)` → `ui.Show` 门控的 `ui.Shortcut`。
   - **拖拽与托盘契约**：状态化拖拽使用 `DragEnded()` 时必须配套 `PressCanceled()` 清态，禁止对单帧位移做 `dx*dx+dy*dy` 阈值判断；`mygo.Tray.OnClick` 仅在无 `Menu` 时生效，配置了 `Menu:` 的托盘严禁注册 `OnClick`。

---

## 4. 错误处理、并发与测试纪律

1. **禁止静默吞掉关键错误**：文件读写、进程清理、桌面桥接与用户交互操作（打开文件/链接等）不得无故 `_ = fn(...)`；用户触发失败应反馈 Toast/提示，后台清理失败应记录诊断信息或向上传播；确属无害忽略的调用需附简短原因注释。
2. **并发与时钟**：后台协程必须绑定 `context.Context` 或显式停止通道，确保进程退出可回收无泄漏；轮询优先使用 `time.Ticker` 配合 `select <-ctx.Done()`，避免裸 `time.Sleep`。
3. **测试无 Magic Sleep**：测试同步等待异步状态时必须使用通道信号或有界条件轮询（`waitUntil` / `applyUntil`），禁止用固定 `time.Sleep` 猜测异步完成时间。
4. **缺陷修复必须带先红后绿回归测试**：修复逻辑/并发/UI 视觉缺陷时，必须补充在旧代码上会失败、在新代码上稳定通过的自动化测试（并发修复对**受影响子包**跑通 `go test -race -count=3 ./<pkg>`，不必动辄全仓 `make race`；涉及像素外观/重叠/浮层/暗黑渲染的 UI 缺陷必须补充真渲染回归测试，如 [regression_ui_smoke_test.go](internal/app/shell/regression_ui_smoke_test.go)）。
5. **零干扰后台 E2E 交互验证纪律**：
   - **严禁抢占用户鼠标、键盘焦点与前台桌面**：所有端到端交互测试与截图核验严禁使用 `CGEvent`、`osascript`、`cliclick`、前台窗口置顶或屏幕区域截屏等任何干扰用户正常工作的手段。
   - **统一使用 Plume 原生后台自动化引擎（`-tags=e2e` + `PLUME_MYGO_HOME` + `PLUME_E2E_HIDDEN=1` + `MYGO_AUTOMATION`）**：经独立临时 `-tags=e2e` 二进制（绝不污染正式 `make build` 发布产物）与 [scripts/e2e/bg_driver.py](scripts/e2e/bg_driver.py) 在隔离数据目录后台隐藏启动，直接经 `MYGO_AUTOMATION` Unix Socket 进程内驱动 `tree`/`act`/`input`/`wheel`/`idle`/`capture`（`w.CapturePage()` 抓真实 Metal 帧 PNG），实现 **0 抢鼠标、0 抢焦点、0 污染用户数据** 且完整覆盖全交互态。
6. **协作合并对齐纪律（Merge Parity Gate）**：
   - 合入远端/队友新提交前，必须先读完 `git log <base>..<theirs>` 逐条理解对方的功能变更与删除意图（例如对方刻意删除的分区、调整的默认偏好与新增防回归测试）。
   - **严禁为了解决合并冲突而反改、削弱或删除队友已有的防回归测试断言**；若双方产品意图存在真实冲突，必须先与用户明确拍板再落地。
   - 合并完成后必须按模块核对 `git diff <theirs> HEAD`，验证未回退对方已修复的缺陷或破坏既有 UI/默认偏好，并通过 `make check && make race-changed && make build` 真机冒烟后再推送（若涉及跨大域并发重构再补全仓 `make race`）。

---

## 5. 分级并发验证规范（提速去重 & 多代理零排队）

所有校验脚本均已并发化并启用进程隔离临时目录（`mktemp -d`），默认复用 Go 构建与测试缓存，**禁止**本地强加 `-p 1`、`GOMAXPROCS=2` 或对只读测试加全局锁排队；多个 AI 代理或终端可同时并发执行 `check-fast`、`test`、`race-changed`、`check` 互不阻塞（仅 `make fmt` / `make build` / `make snapshots` 会写工作区文件）。

### 按改动范围选择验证档位（禁止对小改动越级重复跑全量）

| 档位 | 适用场景 | 必跑命令 | 目标耗时 | 说明 |
|---|---|---|---|---|
| **L1 日常任务收尾（AI 默认档）** | 单模块/单功能实现、UI 微调、常规 Bug 修复 | `make check-fast`<br>改并发/插件/状态时补 `make race-changed`（或 `bash scripts/ci/check-fast.sh --race`） | **5–15s** | 全部静态门禁（含 1 次全仓 `mygo vet .` 与 `i18n`）+ 按需真渲染冒烟 + 改动子包增量单测**全并行执行**，复用 Go 缓存 |
| **L2 跨大域 / 改共享底座** | 改动 `pkg/`、`internal/infra/`、`internal/core/`、`internal/app/state/`、`internal/ui/tokens/` | `make check-fast` + `make test` + `make race-changed`<br>触及 `pkg/`、`internal/plugin/`、`scripts/ci/` 时补 `make check-sdk` | **10–30s** | `make test` 并发且启用 Go 缓存，未受影响包直接 `(cached)` 秒过 |
| **L3 合并分支 / 推送 PR 前** | 最终合入、提 PR、发布前收口 | `make check` + `make merge-parity` | **25–40s** | `check.sh` 阶段 1 全部静态门禁并行，阶段 2 双模块测试 + `shell` 多进程分片 + 一次性 Windows 交叉编译并行；全仓 185 包 `make race`（含全部 22 个 `shell/*` 子包）仅大重构本地跑，常规交由 GitHub CI `macos-race` 兜底 |

> **关键约束**：日常做完一个子任务时，**只跑 L1（必要时 L2）即可交付**，不要习惯性串联执行 `make check-fast` → `make check` → 全仓 `make race`；真正需要与 CI 100% 等价的无缓存严检时，使用 `make check-full`（或 `PLUME_NO_CACHE=1 make race`）。

### 常用命令速查

```bash
# L1：日常开发极速并发闭环（格式 + 全仓 mygo vet + 7 项静态红线 + 按需冒烟 + 改动子包单测）
make check-fast

# L1/L2：仅对本次改动子包并发跑竞态检测（2-10s；支持传包参数如 bash scripts/ci/race-changed.sh ./internal/plugin/...）
make race-changed

# L2：双模块并发无头单测（默认启用 Go 缓存，未改包秒过）
make test

# 按需：仅跑 internal/app/shell 全部 417 测试（多进程分片并发，~20-35s）
make test-shell

# 按需：离线 Go module proxy 冷构建 + 12 项依赖反例并发门禁（~4s）
make check-sdk

# L3：合并/推送前全量并发门禁 + 无头单测 + Windows 一次性交叉编译
make check
make merge-parity

# CI 等价全量无缓存严检 / 全仓竞态校验 / 原生打包
make check-full
make race
make build

# 按需：8 屏无头视觉快照拼图 / 零干扰后台 E2E 冒烟 / 安装轻量 pre-push 钩子
make snapshots
python3 scripts/e2e/bg_driver.py smoke --out /tmp/plume-e2e-smoke
make install-hooks
```

合并或推送前，必须保证 `make check` 全部绿灯、`make merge-parity` 经复核无误且 `git status` 无未追踪临时产物。

---

## 6. 项目文档目录（`docs/`）组织、新建与脱敏规范

`docs/` 纳入 Git 仓库版本管理，是项目架构决策、能力说明、已核实缺陷与需求规格的统一归档区；所有本地私有草稿、临时笔记须放已忽略的 `/notes/`，严禁混入 `docs/`。

1. **目录分区与职责定义（禁止在 `docs/` 根目录平铺散落 `.md`）**
   - `docs/adr/`：架构决策记录（ADR），命名 `NNNN-<kebab-slug>.md`（4 位顺序号），记录关键分层边界、安全红线与不可逆演进决策。
   - `docs/features/`：长期产品能力与界面功能规格（含刻意移除特性的防回退记录），命名 `<kebab-slug>.md`。
   - `docs/plugins/`：插件体系与外部 SDK 契约文档（如 `v2.md`）。
   - `docs/issues/` 与 `docs/requirements/`：**历史归档只读目录**，不再新建文档或维护双轨 `todolist.md`；所有新缺陷、新需求与常规优化统一在云舟建单追踪（仅长期架构决策落 `docs/adr/`，长期产品/设计规格落 `docs/features/`，并在云舟描述中引用仓库相对路径）。
2. **新建与维护 `.md` 文档流程**
   - **选区与取号**：长期架构与规格按类型落入 `docs/adr/`、`docs/features/`、`docs/plugins/`；新建 ADR 前先核对 `docs/adr/` 当前最大序号并顺延 `+1`，严禁跳号或复用旧号。
   - **单一事实源**：不在云舟任务描述与 `docs/` 间整篇复制粘贴；大规格落 `docs/features/` 或 `docs/adr/`，云舟卡片只写面向协作者的精简目标、验收标准与文档相对路径。
3. **Git 公开提交零敏感信息红线（提交前必查）**
   - **严禁写入本机路径与宿主标识**：禁止出现 `/Users/<name>/...`、`C:\Users\...`、桌面/下载目录路径、本机进程 PID、本地录屏或截图缓存文件名（如 `iShot_*.mp4`、`media_*`、`paste-attachments/*`）；代码引用一律使用仓库相对路径，媒体取证统一泛化表述（如「桌面端 60fps 复现录屏」「真机复现截图」）。
   - **严禁写入凭据与网络隐私**：禁止出现任何 API Key / Token（`sk-*`、`AIza*`、`ghp_*`、真实 Bearer 令牌、私钥、Cookie）、真实邮箱/账号密码、内网或私网 IP（`10.x`、`100.x`、`192.168.x`）、内网域名与服务器资产信息（文档示例代码统一使用 `example.com` / `${token}` 占位符）。
   - **严禁写入个人会话与私有业务数据**：禁止出现真实用户本地数据库会话 UUID、个人聊天原文、私密文档/项目真实文件名或未脱敏的外部私有项目与客户名称；复现样本一律抽象为脱敏描述（如「120 条记录长文本多轮对话样本」「150KB 中英文混排长文档样本」）。
   - 每次新增或修改 `docs/` 文档准备提交推送前，必须先执行敏感词与本机路径正则自检，确认 0 命中后再入库。
