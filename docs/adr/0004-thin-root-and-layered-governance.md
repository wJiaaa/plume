# ADR-0004：薄根入口、四层依赖边界与目录结构治理规范

- 状态：已采纳（取代 [ADR-0003](0003-engineering-standards-and-modularization.md) 的根包平铺策略，继承其单文件 ≤ 400 行红线，与 [ADR-0002](0002-native-plugin-boundary.md) 并行生效）
- 适用范围：Plume 双模块仓库（`module plume` 与 `module github.com/wJiaaa/plume/pkg`）

## 背景与根因

在 [ADR-0003](0003-engineering-standards-and-modularization.md) 落地后，全仓库所有手写生产 Go 文件成功清零超限并稳定控制在 ≤ 400 行。但 ADR-0003 仅约束了**单文件纵向行数**，未约束**单目录横向平铺规模**与**根包边界**，导致一个经典工程反模式：

1. **根目录“单目录雪崩”**：原本集中于根 `package main` 的大文件拆分为 208 个生产 `.go` + 59 个测试 `.go`（合计 267 个 `.go` 文件），全部平铺在仓库根目录，打开 IDE 侧栏即被刷屏，新手与 AI 均难以迅速辨识入口、领域层与 UI 层的层次边界。
2. **职责混杂**：纯跨平台系统原语（macOS 字体平滑、Windows/POSIX 终端环境）、纯渲染引擎（思考球、代码高亮主题）、纯领域算法（只读 Shell 判定、Markdown 路径解析、文件树边界拷贝、Git 树折叠与泳道图）与运行期 PNG 图片被一并堆放在根目录或 `resources/` 中。
3. **无防护增量膨胀**：缺乏机械化目录门禁时，后续每新增一个桌面功能都会本能地继续向根包堆砌新文件。

## 定型决策

### 1. 极薄根目录入口（机械强制）

- 仓库根目录仅允许存在 **2 个 Go 文件**：
  - `main.go`（≤ 30 行）：仅调用 `app.Run()`，严禁承载任何状态、业务逻辑或工具函数；
  - `automation_e2e.go`：唯一 `//go:build e2e` 空白导入 `github.com/egoist/mygo/plugins/automation`，确保干净构建与发布版零测试钩子。
- 保留根 `package main`（不建 `cmd/plume`），以天然兼容 `mygo build` / `mygo dev` / `mygo vet .` 与 `resources/icon.png` 默认打包约定。
- `resources/` 目录**仅保留应用安装包图标源**（`resources/icon.png`）；所有运行期 UI 图片与厂商 SVG 一律归入 `internal/assets/` 并经 `//go:embed` 编入二进制。

### 2. 四层单向无环架构（`scripts/ci/check-imports.sh` 强制）

| 层级 | 目录位置 | 职责与核心硬边界 |
| :--- | :--- | :--- |
| **L0 契约与基础平台层** | `pkg/{pluginapi,uischema,pluginsdk}`、`internal/{assets,locales,platform,prefs,vault,scratch,resources}` | 独立纯标准库契约子模块（零第三方依赖、零 cgo）与跨平台/存储/国际化/内嵌资产底座；严禁依赖 UI 或动效库 |
| **L1 核心领域与插件微内核层** | `internal/{llm,magpie,providers,project,workspace,sandbox,gitutil,session,agent,tools,skinstudio,pluginhost}` | 纯业务与协议核心（大模型、凭证、项目/工作区安全边界、沙箱、Git、SQLite 会话、Agent 循环、工具、换肤工作室、原生插件宿主）；零 GUI 依赖、可独立无头单测与 `-race` 校验 |
| **L2 纯 UI 原语与渲染引擎层** | `internal/ui/{theme,icons,thinking,codetheme,layout,action,form,feedback,data,overlay,pluginsurface}`、`internal/markdown` | 零 `*app`、零业务领域包、零 `pluginhost`/`pluginsdk` 的纯展示原语、动效/着色与本地 Markdown 渲染引擎 |
| **L3 运行时装配与桌面主壳层** | `internal/pluginruntime`、`internal/app`（以及未来新功能独立视图 `internal/view/<feature>`）、根 `main.go` | 唯一持有窗口、主壳状态与多包装配的顶层；严禁任何下层包反向依赖 `plume` 或 `plume/internal/app`；主壳仍严禁直引 `internal/pluginhost` 或 `pkg/pluginsdk` |

### 3. 目录结构双棘轮门禁（`scripts/ci/check-package-layout.sh` 强制）

除保留 ADR-0003 的**单文件 ≤ 400 行硬红线**（`check-file-size.sh`）外，新增以下四条机械化目录门禁：

1. **薄根红线**：根目录 `.go` 文件集合必须严格等于 `{main.go, automation_e2e.go}`，且 `main.go` ≤ 30 行。
2. **资源边界红线**：`resources/` 仅允许安装包图标源（`icon.png`），严禁回流运行期 UI 资源。
3. **`internal/app/` 只减不增棘轮**：通过 `scripts/ci/app-file-baseline.txt` 锁定 `internal/app/` 手写生产 Go 文件数上限（只允许持续下沉缩减，严禁净增）。
4. **单包反泥球硬上限**：除历史收敛中的 `internal/app/` 外，任何其他单个 Go 包（`internal/**` 与 `pkg/**`）手写生产 `.go` 文件数不得超过 **30 个**，彻底阻断“把根泥球复制到子包”的退化。

### 4. 新功能落位铁律（Phase 3+ 强制）

开发任何新功能（如任务清单、计划模式、MCP、定时任务、子 Agent、网页抓取等）时：

- **业务规则 / 协议 / 存储 / 纯算法**：必须落入对应 `internal/<domain>`（或新建独立领域包并登记白名单）；
- **可复用通用 UI 控件 / 视觉引擎**：必须落入 `internal/ui/<category>`；
- **新增独立复杂业务视图**：必须落入 `internal/view/<feature>`（以接口/回调与主壳通信，不反向依赖 `internal/app`）；
- **禁止**在 `internal/app/` 中净增新生产文件（`internal/app/` 仅保留极薄的装配接线与存量逐步下沉）。

## 验证门禁

- `make check`（即 `bash scripts/ci/check.sh`，10 步全量门禁）：新增 `[7/10] bash scripts/ci/check-package-layout.sh`，并将 `mygo vet`、主题 4 红线与 MyGo 7 项防坑静态门禁全部同步覆盖 `internal/app/`（及未来 `internal/view/`）。
- `make check-fast`：5 项静态红线（含 `check-package-layout.sh`）+ `./internal/app` 常驻真渲染冒烟 + 改动子包定向单测。
- `make race`：涵盖 `pkg/...`、全部核心领域/平台/插件包与 `internal/ui/...`（含 `thinking`、`codetheme`）。
