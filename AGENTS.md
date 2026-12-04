# Plume 工程与协作规范（AGENTS.md）

本文件是 Plume 仓库面向**人类开发者与 AI 编程助手**的权威工程规范单一事实源。所有新增代码、重构与评审均须以本规范为准，并接受 `bash scripts/ci/check.sh` 自动化验证。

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
   - **L0/L1 与 `plugin/host` 零 GUI 依赖**：`internal/infra/**`、`internal/core/**` 与 `internal/plugin/host/**` 严禁引用 `mygo/ui`、`mygo/markdown`、`mygo/shader` 或 `satin-mygo`（仅受控纯 Go SQLite 白名单 `{core/session, core/agent/runtime/diagnostics, core/documents, core/commands/memory, core/imagegen}` 允许 `mygo/plugins/sqlite`、`infra/locales` 允许 `mygo/i18n`）。
   - **L2 UI 四级单向递增**：`internal/ui/tokens` → `atoms` → `molecules` → `engines` 严禁逆向依赖，且全系零 `*app`、零业务领域包、零 `plugin/host` 与 `pkg/pluginsdk` 依赖（仅 `tokens/codetheme` 允许 `infra/locales`，`engines/pluginsurface` 允许 `pkg/uischema`）。
   - **L3 垂直业务域零横向互引**：`internal/app/{panel,settings,desktop,sidebar,chat}/**` 五大垂直业务域彼此禁止横向 `import`（且 `panel/*` 五个叶子面板包彼此零互引，仅 `panel/frame` 单向组合），跨大域联动统一经共享内核 `internal/app/state` 的 `state.Bus` 由 `internal/app/shell/bus_wire.go` 装配。
   - `internal/app/**` 与根包 `plume` 严禁直引 `internal/plugin/host` 或 `pkg/pluginsdk`，必须经 `internal/plugin/runtime` 装配。
   - 常规 `GOFLAGS=""` 构建严禁包含 `github.com/egoist/mygo/plugins/automation`，仅 `-tags=e2e` 恰引入一份。
4. **原生插件生产安全红线（ADR-0002）**
   - 生产装配固定注入拒绝型 `DenySandboxLauncher`（无 OS 隔离后端时零 PID 返回 `isolation_unavailable`），禁止以普通 `exec.Command` 降级。
   - 未签名开发开关仅在 `-tags plumeplugindev` 且 `PLUME_ALLOW_UNSIGNED_PLUGINS=1` 时生效；坏签名绝不当作未签放行。

---

## 2. 文件规模、命名与可读性规范（CI 强制）

1. **单文件 ≤ 400 行硬红线（`scripts/ci/check-file-size.sh`）**
   - 所有手写生产 `.go` 文件不得超过 **400 行**（含注释与空行）；仅按 Go 官方约定自动豁免包声明前带 `// Code generated .* DO NOT EDIT\.` 标记的机器生成文件（如 `internal/infra/locales/catalog_gen.go`）。
   - 历史基线 `scripts/ci/file-size-baseline.txt` 已清零，严禁新增任何超限手写文件或回添基线。
   - 测试文件建议控制在 **600 行以内**，按场景拆分独立测试文件。
2. **函数与结构体高内聚**
   - 业务逻辑/算法函数目标 **≤ 80 行**，UI 布局构建函数目标 **≤ 120 行**，嵌套深度不超过 4 层；超过时优先提取语义清晰的子函数或纯计算辅助函数。
   - 新增模块共享状态归入 `internal/app/state` 对应子文件或命名子结构体，纯通用展示/无状态辅助归入 `internal/app/state/kit`，新交互域归入对应 `internal/app/<domain>/<atom>` 原子包，严禁把业务逻辑堆回 `internal/app/shell`。
3. **文件命名即模块位置**
   - 各原子包统一按 `<领域前缀>_<子职责>.go` 命名（例如 `panel_git_diff_item.go`、`settings_models_fetch.go`、`chat_tools_approval.go`、`tool_bash.go`），确保仅浏览目录树即可秒定位源码。
   - 每个独立 Go 包提供清晰的包级注释（`doc.go` 或主文件顶部），每个生产文件顶部用 1–3 行中文注释说明该文件的单一职责与核心入口。
4. **注释与代码风格**
   - 全仓库使用 `gofmt` 标准格式，注释使用简洁准确的中文，聚焦**职责边界、设计意图、非显而易见的不变量与陷阱原因**（不写复述代码的废话注释）。
   - 所有跨包导出的类型、常量、函数与方法必须有规范 GoDoc 注释。

---

## 3. UI 四级原子体系、主题动效与 MyGo 约束（CI 强制）

1. **四级原子设计铁律（详见 `internal/ui/README.md`）**
   - 通用 UI 组件与纯视觉引擎必须按原子级别归入 `internal/ui/{tokens,atoms,molecules,engines}/` 对应子包，严禁在业务包内重复手搓通用控件或硬编码 `#hex` 色值；新增组件必须零 `*app`、零业务包依赖并附独立无头单测。
   - 遵循 Satin 去 AI 味视觉原则：颜色只表达状态、卡片无浮层阴影且悬停不上浮、表格 0 竖线 + 1px 行横线、表单错误内联展示、字阶/间距/高度取自 `internal/ui/tokens/theme/tokens.go`。
2. **主题过渡与离屏缓存四条红线（`scripts/ci/check-theme-transitions.sh` 自动检查）**
   所有 UI 生产代码（`internal/app/**` 与 `internal/ui/**`，除 `internal/ui/tokens/theme/` 外）必须遵守：
   - **悬停/聚焦颜色过渡**：使用 `p.Hover(el)` / `p.HoverWith(el, tr)`，禁止裸调 `el.Transition(motion.HoverColors())`。
   - **结构性出入场过渡（弹窗/浮层/抽屉/遮罩/折叠/标签/Toast/滚动）**：使用 `p.Motion(el, tr)` 或 `theme.ApplyMotion(el, tr)`，禁止裸调 `el.Transition(...)`。
   - **离屏 GPU 缓存**：使用 `p.CacheLayer(el)`，禁止裸调 `el.Cache()`（避免明暗渐变期逐帧重建离屏纹理）。
   - **局部前景/图标色动画与明暗插值**：使用 `p.AnimateColor(el, key, target, anim)`（带 `Epoch` 世代防回闪）以及连续 `p.DarkMix` + `theme.Lerp`，禁止裸调 `el.AnimateColor(...)` 或使用 `p.Dark` 布尔硬切。
3. **MyGo v0.10.0 API 契约与防回归红线（`scripts/ci/check-mygo-pitfalls.sh` 自动检查）**
   所有 UI 与桌面壳层生产代码必须遵守以下已实证的 MyGo 底层契约，杜绝隐式退化与真机破损：
   - **终端主题同步**：带 `terminal.View` 的终端必须同时配置 `Options.Theme` 与 `Options.DarkTheme`，动态换肤或明暗过渡期调用 `term.SetTheme(light, dark)`；严禁调用 `term.UseTheme(...)`（仅供无 View 服务端终端，会被 `terminal/view.go` 每帧用默认浅色覆写）。
   - **减弱动效瞬切**：MyGo 的 `ui.Animation{}`（`Duration == 0` 且无 `Spring`）会静默退化为 **500ms 默认 Smooth 弹簧** 而非瞬切！严禁向 `AnimateTo`/`AnimatePose`/`ScrollTo` 传入零值 `ui.Animation{}` 或使用无 `Spring` 的 `Duration: 0`；瞬切必须改用 `theme.AnimateToOrJump` / `theme.AnimatePoseOrInstant`（滚动瞬跳直接设 `ScrollState.Y`）。
   - **Overlay 层级与 Toast 防误关**：`ui.ToastViewportBase` 位于 `coreOverlay` 内部，Toast 卡片内严禁对按钮调用 `.Tooltip(...)` 触发嵌套 Overlay；全屏暗幕模态弹窗已有 `backdropPressed := backdrop.Pressed()` 时严禁叠写 `card.PressedOutside()`，否则点击浮在最上层的 Toast 会误关弹窗。
   - **列表内拖拽与单击清态**：鼠标拖动期间 `rt.hover` 冻结在按下瞬间、`Dragged()` 仅返回单帧位移增量，且**普通 0px 单击按下时 `Dragged()` 即返回 `true`、原地松手时 `DragEnded()` 与 `PressCanceled()` 均为 `false`**；列表内拖拽必须累计位移、每帧刷新并校验 X/Y `Bounds()`，并以 `Dragged()` 的 `!held` 作为必经清态收尾路径（配合 `PressCanceled()` 兜底），同时用行内同步 `dragSuppressed && el.Clicked()` 替代易被覆盖的跨阶段点击抑制标志。
   - **托盘菜单契约**：`mygo.Tray.OnClick` 仅在无 `Menu` 时生效，配置了 `Menu:` 的托盘严禁注册 `OnClick`。

---

## 4. 错误处理、并发与测试纪律

1. **禁止静默吞掉关键错误**：文件读写、进程清理、桌面桥接与用户交互操作（打开文件/链接等）不得无故 `_ = fn(...)`；用户触发失败应反馈 Toast/提示，后台清理失败应记录诊断信息或向上传播；确属无害忽略的调用需附简短原因注释。
2. **并发与时钟**：后台协程必须绑定 `context.Context` 或显式停止通道，确保进程退出可回收无泄漏；轮询优先使用 `time.Ticker` 配合 `select <-ctx.Done()`，避免裸 `time.Sleep`。
3. **测试无 Magic Sleep**：测试同步等待异步状态时必须使用通道信号或有界条件轮询（`waitUntil` / `applyUntil`），禁止用固定 `time.Sleep` 猜测异步完成时间。
4. **缺陷修复必须带先红后绿回归测试**：修复逻辑/并发/UI 视觉缺陷时，必须补充在旧代码上会失败、在新代码上稳定通过的自动化测试（并发修复需跑通 `-race -count=3`；涉及像素外观/重叠/浮层/暗黑渲染的 UI 缺陷必须补充真渲染回归测试，如 [regression_ui_smoke_test.go](file:///Users/kittors/Developer/opensource/plume/internal/app/shell/regression_ui_smoke_test.go)）。
5. **协作合并对齐纪律（Merge Parity Gate）**：
   - 合入远端/队友新提交前，必须先读完 `git log <base>..<theirs>` 逐条理解对方的功能变更与删除意图（例如对方刻意删除的分区、调整的默认偏好与新增防回归测试）。
   - **严禁为了解决合并冲突而反改、削弱或删除队友已有的防回归测试断言**；若双方产品意图存在真实冲突，必须先与用户明确拍板再落地。
   - 合并完成后必须按模块核对 `git diff <theirs> HEAD`，验证未回退对方已修复的缺陷或破坏既有 UI/默认偏好，并通过 `make check && make race && make build` 真机冒烟后再推送。

---

## 5. 标准验证命令（开发期极速闭环 & 提交前全量门禁）

```bash
# 开发期 <15s 极速反馈（格式 + 5 项静态红线含 ADR-0005 原子目录门禁 + 8 项真渲染冒烟 + 本次改动子包单测）
make check-fast

# 协作合并与推送前体检（检查既有测试删改、默认偏好变更、PR 规模与远端近期热改重叠）
make merge-parity

# 按需一键 8 屏无头视觉快照总览拼图（输出到 build/visual-snapshots/overview.png，不污染 git）
make snapshots

# （可选）安装本地轻量 pre-push 钩子（推送前自动跑 check-fast + merge-parity）
make install-hooks

# 提交/推送前必跑：全量 10 步双模块 CI 门禁与无头单元测试
make check
# 等价于：bash scripts/ci/check.sh

# 全仓基础设施、领域核心、插件、UI 四级原子包与应用垂直原子包竞态校验
make race

# 打包 macOS 原生应用包验证（确认干净 GOFLAGS=""）
make build
```

任何改动合并或提交前，必须保证 `make check` 全部绿灯、`make merge-parity` 经复核无误且 `git status` 无未追踪临时产物。
