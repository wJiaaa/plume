# 架构分层、目录布局与依赖边界

Plume 采用双模块原子化分层架构（ADR-0005），所有目录规模与跨包 `import` 均由 `scripts/ci/check-package-layout.sh` 与 `scripts/ci/check-imports.sh`（13 路跨平台三端并集矩阵）机械强制，历史豁免基线已全部清零。

## 开发准则

### 1. 双模块与薄根入口

- **双模块隔离（严禁提交 `go.work`）**：
  - 根模块 `module plume`（Go `1.27.4`）承载桌面端与全部 `internal/*` 原子包。
  - 独立契约子模块 `pkg/go.mod`（`module github.com/wJiaaa/plume/pkg`，Go `1.22.0`）必须保持**纯 Go 标准库、零第三方依赖、零 cgo、无 `replace`/`tool`**。
  - 所有 Go 命令必须显式设置 `GOWORK=off`。
- **极薄根目录**：仓库根目录仅允许存在 `main.go`（≤ 30 行，仅调用 `shell.Run()`）与 `automation_e2e.go`（≤ 15 行，`-tags=e2e` 构建桩），严禁在根目录平铺任何其他业务或测试 `.go` 文件。
- **资产目录洁净**：`resources/` 仅保留应用安装包图标源（`icon.png`）；所有运行期 UI 图片与厂商 SVG 一律放 `internal/infra/assets/` 并经 `//go:embed` 嵌入。

### 2. 目录扇出与单包硬上限（零豁免）

- 根目录外所有 Go 源码必须落在 `internal/` 或 `pkg/`，禁止新建其他顶层 Go 目录。
- `internal/` 顶层仅保留 **5 个大域**：`infra/`（L0 底座）、`core/`（L1 核心业务领域）、`plugin/`（L1/L3 插件微内核）、`ui/`（L2 四级原生 UI 原子体系）、`app/`（L3 垂直业务原子应用）。`internal/` 与 `internal/app/` 根目录严禁平铺 `.go` 文件。
- **目录扇出宽度 ≤ 7**：`internal/` 与 `pkg/` 下任意非叶子代码目录的直接子目录数不得超过 **7 个**。
- **全仓单包上限 ≤ 12**：全仓任意单个 Go 包（含 `internal/app/shell`）手写生产 `.go` 文件数不得超过 **12 个**（仅自动排除包声明前带 `// Code generated .* DO NOT EDIT.` 的机器生成文件）。

### 3. 自底向上单向依赖白名单

- 任何包不得反向引用根包 `plume`；除根 `main.go` 外，任何包不得反向引用 `plume/internal/app/shell`。
- **L0/L1 与 `plugin/host` 零 GUI 依赖**：`internal/infra/**`、`internal/core/**`、`internal/plugin/{builtin,host,sandbox,cli}/**` 严禁引用 `mygo/ui`、`mygo/markdown`、`mygo/shader`（仅 `infra/locales` 允许 `mygo/i18n`，仅受控 SQLite 白名单允许 `mygo/plugins/sqlite`）。
- **L2 UI 四级单向递增**：`internal/ui/tokens` → `atoms` → `molecules` → `engines` 严禁逆向依赖，且全系零 `*app`、零业务领域包、零 `plugin/host` 与 `pkg/pluginsdk` 依赖（仅 `tokens/codetheme` 允许 `infra/locales`，`engines/pluginsurface` 允许 `pkg/uischema`）。
- **L3 垂直业务域零横向互引**：`internal/app/{panel,settings,desktop,sidebar,chat}/**` 五大业务域彼此禁止横向 `import`（且 `panel/*` 六个叶子面板包零互引，仅 `panel/frame` 单向组合）；跨大域联动统一经最小显式单轨 `Host` 子契约由 `internal/app/shell/wire*.go` 装配。
- **应用层插件隔离**：`internal/app/**` 与根包 `plume` 严禁直引 `internal/plugin/host` 或 `pkg/pluginsdk`，必须经 `internal/plugin/runtime` 装配。
- **E2E 构建隔离**：常规 `GOFLAGS=""` 构建严禁包含 `github.com/egoist/mygo/plugins/automation`，仅 `-tags=e2e` 恰引入一份。

## 检查点

- 新增子目录前核对父目录当前扇出是否已达 `7/7`（例如 `internal/infra` 已满额，新底座子包须落在已有子域如 `platform/` 或 `storage/` 下）。
- 新增生产文件前核对所在包当前生产 `.go` 文件数是否已达 `12/12`；达上限时按清晰子职责拆包。
- 新增跨包 `import` 或新建包后，如确需扩展合法依赖边，同步更新 `scripts/ci/lib/check_imports.py` 三端白名单并核对无过期允许边。
- 校验命令：`make check-layout`、`bash scripts/ci/check-imports.sh`；改动 `pkg/` 时补跑 `make check-sdk`。

## 事实来源

- `scripts/ci/check-package-layout.sh`、`scripts/ci/lib/check_package_layout.py`
- `scripts/ci/check-imports.sh`、`scripts/ci/lib/check_imports.py`
- `ARCHITECTURE.md`、`docs/adr/0005-atomic-modular-architecture.md`
- 相关 rule：[`code-readability.md`](./code-readability.md)、[`app-concurrency.md`](./app-concurrency.md)、[`../domain/plugin-system.md`](../domain/plugin-system.md)
