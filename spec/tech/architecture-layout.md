# 架构分层、目录布局与依赖边界

Plume 采用双模块原子化分层架构（ADR-0005），所有目录规模与跨包 `import` 均由 `scripts/ci/check-package-layout.sh` 与 `scripts/ci/check-imports.sh`（Darwin/Linux/Windows 三端并发采集 + Tier A/B 两级默认拒绝依赖门禁）机械强制，历史豁免基线已全部清零。

## 开发准则

### 1. 双模块与薄根入口

- **双模块隔离（严禁提交 `go.work`）**：
  - 根模块 `module plume`（Go `1.27.4`）承载桌面端与全部 `internal/*` 原子包。
  - 独立契约子模块 `pkg/go.mod`（`module github.com/wJiaaa/plume/pkg`，Go `1.22.0`）必须保持**纯 Go 标准库、零第三方依赖、零 cgo、无 `replace`/`tool`**。
  - 所有 Go 命令必须显式设置 `GOWORK=off`。
- **极薄根目录**：仓库根目录仅允许存在 `main.go`（≤ 30 行，仅调用 `shell.Run()`）与 `automation_e2e.go`（≤ 15 行，`-tags=e2e` 构建桩），严禁在根目录平铺任何其他业务或测试 `.go` 文件。
- **资产目录洁净**：`resources/` 仅保留应用安装包图标源（`icon.png`）；所有运行期 UI 图片与厂商 SVG 一律放 `internal/infra/assets/` 并经 `//go:embed` 嵌入。

### 2. 目录扇出与单包硬上限

- 根目录外所有 Go 源码必须落在 `internal/` 或 `pkg/`，禁止新建其他顶层 Go 目录。
- `internal/` 顶层仅保留 **5 个大域**：`infra/`（L0 底座）、`core/`（L1 核心业务领域）、`plugin/`（L1/L3 插件微内核）、`ui/`（L2 四级原生 UI 原子体系）、`app/`（L3 垂直业务原子应用）。`internal/app/` 顶层仅允许封闭白名单 `ALLOWED_APP_DOMAINS` 登记的精确 **7 个应用域**（`chat`/`desktop`/`panel`/`settings`/`shell`/`sidebar`/`state`，不纳入 `EXACT_RELAXED_FANOUT_DIRS`）；`internal/`、`internal/app/` 与 `internal/app/state/interaction/`（纯容器目录）根目录均由 `FORBIDDEN_FLAT_GO_DIRS` 严禁平铺 `.go` 文件。
- **目录扇出默认红线 ≤ 7（仅精确非递归集合放宽宽度）**：`internal/` 与 `pkg/` 下任意非叶子代码目录的直接子目录数默认不得超过 **7 个**（`internal/app/` 由封闭集合 `ALLOWED_APP_DOMAINS` 单独精确受控）；仅 `scripts/ci/lib/check_package_layout.py` 中的 `EXACT_RELAXED_FANOUT_DIRS` 精确非递归放宽 **3** 个容器目录：`internal/app/desktop`、`internal/app/panel`、`internal/app/settings/dialog`（不递归放宽其下未登记子目录）。其中 `internal/app/state` 顶层精确保持 **7/7** 子目录（`anim`/`environment`/`extensions`/`interaction`/`kit`/`prefs`/`workflow`），`internal/app/state/interaction` 为 **0 平铺 `.go`** 纯容器目录，其下设 **6/7** 个叶子子包（`diagnostics`/`navigation`/`overlay`/`transcript`/`update`/`welcome`）。
- **永久禁止回潮已退役目录与杂物桶子包（`RETIRED_FORBIDDEN_DIRS`）**：`internal/app/shell/builtin`、`internal/app/state/extensions/views`、`internal/app/state/diagnostics`（原旧目录已剥离脚本并迁至 `internal/app/state/interaction/diagnostics`）、`internal/app/state/{common,shared,misc}`（禁止在 `state/` 下新建无边界杂物桶子包）、`internal/app/pluginviews` 与 `internal/plugin/builtin`（含 `ops/`，原纯 Go 文档解析库已迁至 L0 `internal/infra/doctext/documents`）均由 `check_package_layout.py`、`check_imports.py` 与 `check_builtin_views.py` 永久拦截重新出现或被任何包导入；新功能插件统一走外置市场纯契约轨道，外部插件 UI 统一走 TSX/HTML 契约槽位。
- **全仓单包文件数统一硬上限 `MAX_PKG_PROD_FILES = 20`（零单包文件数特批）**：全仓任意单个 Go 包（含 `internal/app/state` 与 `internal/app/shell`）手写生产 `.go` 文件数严格不得超过 **20 个**（单文件上限 ≤ 650 行、默认目录扇出 ≤ 7；仅自动排除包声明前带 `// Code generated .* DO NOT EDIT.` 的机器生成文件），不设任何单包文件数特批表。
- **`internal/app/state` 根包 18 文件封闭清单（`ALLOWED_STATE_ROOT_FILES`）**：`scripts/ci/lib/check_package_layout.py` 对 `internal/app/state` 根包手写生产 `.go` 文件实施封闭清单硬守卫，仅允许以下 **18 个**核心协调文件（`app.go`、`agent_runtime.go`、`agent_runtime_hubs.go`、`agent_runtime_ui.go`、`window_host.go`、`notifications.go`、`scopes.go`、`window_overlays.go`、`panes.go`、`split_stage.go`、`session.go`、`session_collections.go`、`session_drafts.go`、`session_models.go`、`workspace.go`、`navigation.go`、`settings_reactive.go`、`nativeui_host.go`）；删减已有文件自由放行，新增任何清单外的根包生产文件直接阻断并须经架构评审（状态归属先遵循 [`app-concurrency.md`](./app-concurrency.md) 决策树）。

### 3. 两级默认拒绝依赖门禁与单向边界

- **三端并发依赖检查**：`scripts/ci/check-imports.sh` 对根模块、`pkg/`（直接与传递）、`internal/plugin/host/...`（传递）与桌面普通/`-tags=e2e` 构建全量执行 Darwin/Linux/Windows 三端并发采集，每平台独立校验非空输出、退出码、E2E `automation == 1` 与零 `github.com/evanw/esbuild`。
- **Tier A（精确白名单 + 双向紧致）**：覆盖 `pkg/**`、`plume`、`internal/plugin/{host,launcher}/**`、`internal/plugin/runtime/rules`（零 GUI 纯计算规则包，仅允许 Go 标准库与 `pkg/uischema`）、`internal/infra/**`、`internal/ui/**` 与 `internal/app/state` 根包；必须与三端并集+E2E 实际导入双向紧致一致，拦截未授权边、幽灵包与过期未用边。
- **Tier B（默认拒绝显式规则 + 同域 DAG + 纯契约内置白名单精确归零）**：未知包与已永久退役的 `plume/internal/app/shell/builtin/...`、`plume/internal/app/state/extensions/views/...`、`plume/internal/app/pluginviews/...`、`plume/internal/plugin/builtin/...` 直接 FAIL；对 `internal/core/**`、`internal/plugin/{engine,harness,cli,runtime}/**`（除已归入 Tier A 的 `runtime/rules` 外；原 `plugin/builtin/documents` 已迁至 L0 `internal/infra/doctext/documents` 并归入 Tier A 精确白名单，不再保留 `panel/preview -> plugin/builtin/documents` 跨层特例）、`internal/app/state/*`、`internal/app/{chat,desktop,panel,settings,sidebar,shell}/**` 按显式声明的允许目标域集合默认拒绝其余边，并保留 `settings`/`chat`/`sidebar`/`desktop`/`panel`/`shell` 与 `plugin/runtime` 同域无环 DAG（`desktop/bridge/web` 单向依赖零反向依赖叶子 `chromesync`/`page`/`preview`/`search`/`storage`）；对 `APPROVED_BUILTIN_CONTRACT_PLUGIN_PKGS`（终态精确为空 `frozenset()`）执行双向紧致集合校验——全仓 **0** 个内部生产包允许导入 `pkg/pluginsdk`，并同步在桌面普通/E2E 传递依赖中拦截 `pkg/pluginsdk`（`internal/plugin/builtin/` 已整体物理退役）。
- 任何包不得反向引用根包 `plume`；除根 `main.go` 外，任何包不得反向引用 `plume/internal/app/shell`。
- **L0/L1 与 `plugin/host` 零 GUI 依赖**：`internal/infra/**`、`internal/core/**`、`internal/plugin/{builtin,host,launcher,cli}/**` 严禁引用 `mygo/ui`、`mygo/markdown`、`mygo/shader`（仅 `infra/locales` 允许 `mygo/i18n`，仅受控 SQLite 白名单允许 `mygo/plugins/sqlite`）。
- **无状态 L0 原语与跨线程有状态宿主分层**：无状态跨平台抓屏与窗口枚举原语归属 L0 `internal/infra/platform/screencap`；面向外部插件的跨线程有状态原生桌面交互宿主服务（热键、采集覆盖窗/贴图窗、导出目录）归属 L3 `internal/app/shell/screenhost`，不得混层。
- **L2 UI 四级单向递增**：`internal/ui/tokens` → `atoms` → `molecules` → `engines` 严禁逆向依赖，且全系零 `*app`、零业务领域包、零 `plugin/host` 与 `pkg/pluginsdk` 依赖（仅 `tokens/codetheme` 允许 `infra/locales`，`engines/pluginsurface` 允许 `pkg/uischema`）。
- **L3 状态内核（`internal/app/state`）顶层 7/7 结构与单向无环同域 DAG**：所有 `internal/app/state/*` 子包严禁反向导入 `internal/app/state` 根包；顶层精确由 `anim`、`environment`、`extensions`（含 `browserdata`/`collabdata`/`plugins`）、`interaction`（0 平铺 `.go` 纯容器，下设 `diagnostics`/`navigation`/`overlay`/`transcript`/`update`/`welcome` 6 个叶子子包）、`kit`（含 `modelpicker`/`pane`/`tweakbar`）、`prefs`、`workflow` 构成。`scripts/ci/lib/check_imports.py` 中 `app/state/*` 的单向无环同域 DAG 边精确限定为：
  - `interaction/transcript` → `{anim, kit, workflow}`；
  - `interaction/{overlay,navigation,welcome}` → `{kit}`；
  - `extensions` → `{kit}`、`extensions/plugins` → `{environment}`；
  - `workflow` → `{kit}`；
  - `prefs` → `{environment, kit}`；
  - `kit/pane` → `{kit}`、`kit/modelpicker` → `{anim, kit}`；
  - 其余子包（`anim`、`environment`、`interaction/{diagnostics,update}`、`kit`、`kit/tweakbar`、`extensions/{browserdata,collabdata}`）无 `state` 同域依赖。
- **L3 垂直业务域零横向互引**：`internal/app/{panel,settings,desktop,sidebar,chat}/**` 五大业务域彼此禁止横向 `import`（且 `panel/*` 叶子面板包零互引，仅 `panel/frame` 单向组合）；跨大域联动统一经最小显式单轨 `Host` 子契约由 `internal/app/shell/wire*.go` 装配。
- **主壳组合根、`hosts/*` 与 `pluginops/*` 双封闭三叶子精确边界（9 条 `pluginops` 边 + 最小跨域白名单）**：`internal/app/shell` 根包仅作为唯一组合根，不得再直接导入 `capext/sshhost`、`core/workspace/gitutil`、`core/agent/prompt` 或 `plugin/runtime/extproviders`。
  - `internal/app/shell/hosts/` 为纯容器目录（严禁放 `.go` 文件），其下仅允许封闭白名单 `SHELL_HOSTS_LEAVES` 登记的 **3** 个零互引原生宿主叶子包（`hosts/appearance`、`hosts/collab`、`hosts/web`），各自跨域导入受 `SHELL_HOSTS_ALLOWED_TARGET_DOMAINS` 收窄至最小集合（禁止任一宿主继承根包全部 5 个垂直域，禁止回引根包或依赖 `pluginops/collab`），并由三平台生产包并集校验容器无 Go 文件、恰好 3 叶子且全部由主壳直接接线。
  - `internal/app/shell/pluginops/` 为纯容器目录（严禁放 `.go` 文件），其下仅允许 **3** 个零互引叶子包（`capabilities`、`actions`、`collab`），禁止出现未登记叶子或反向引用根包/`hosts/*`；`scripts/ci/lib/check_imports.py` 精确登记并双向核验全部 **9 条同域 DAG 边**：
    - 根 → `pluginops/{capabilities,actions,collab}`（3 边）；
    - `pluginops/capabilities` → `turnhost`、`turnhost/sessionops`（2 边；且 `capabilities.NewBackend` 严禁依赖 `*state.App` 或任何窗口）；
    - `pluginops/actions` → `pluginui`、`turnhost`、`turnhost/sessionops`（3 边）；
    - `pluginops/collab` → `turnctl/collab`（1 边；收敛为零 GUI 纯外部插件 `capext` 适配，禁止依赖 `mygo/ui`、`ui`、`pkg:uischema`、`app/state/*`、`plugin/engine`、`sessionctl`、`turnctl` 或 `turnhost`）。
  - 三个 `pluginops/*` 叶子的跨域导入按 `PLUGINOPS_ALLOWED_TARGET_DOMAINS` 与 `PLUGINOPS_EXACT_CROSS_DOMAIN_ALLOW` 收窄至各自最小集合，三平台生产包并集必须同时校验容器无 Go 文件、恰好 3 叶子且 9 边全量实际消费（零死边）。
- **应用层插件隔离与桌面禁 `esbuild`**：`internal/app/**` 与根包 `plume` 严禁直引 `internal/plugin/host`、`pkg/pluginsdk` 或 `internal/plugin/cli`，外部插件统一经 `internal/plugin/runtime` 装配，CLI 入口链接统一走 L0 `internal/infra/platform/cli_link.go`（`DefaultDataDir`/`EnsureCLILink`）；三端桌面普通与 `-tags=e2e` 构建均严禁包含 `github.com/evanw/esbuild`。
- **E2E 构建隔离**：常规 `GOFLAGS=""` 构建严禁包含 `github.com/egoist/mygo/plugins/automation`，仅 `-tags=e2e` 恰引入一份。

## 检查点

- 新增子目录前核对父目录是否位于 `EXACT_RELAXED_FANOUT_DIRS` 或已达默认 `7/7` 上限（例如 `internal/infra` 与 `internal/app/state` 顶层均已满额 `7/7`；`internal/app/state/interaction` 为 0 平铺 `.go` 纯容器且严禁在 `state/` 下建 `common`/`shared`/`misc` 或回添 `state/diagnostics`）。
- 新增生产文件前核对所在包当前生产 `.go` 文件数是否已达全仓统一上限 `20/20`（零单包文件数特批），且未向 `internal/app/state` 根包新增 `ALLOWED_STATE_ROOT_FILES`（18 文件）封闭清单之外的文件；达上限时按清晰子职责拆包。
- 新增跨包 `import` 或新建包后：Tier A 包同步更新 `scripts/ci/lib/check_imports.py` 精确白名单并核对无过期边；Tier B 包确认符合显式目标域规则与同域无环 DAG，且未触碰未知包拦截或桌面禁 `esbuild`。
- 校验命令：`make check-layout`、`python3 scripts/ci/lib/test_package_layout.py`、`bash scripts/ci/check-imports.sh`、`python3 scripts/ci/lib/test_imports.py`、`GOWORK=off go test -trimpath=false -run=TestShellCompositionBoundary ./internal/app/shell`；改动 `pkg/` 时补跑 `make check-sdk`。

## 事实来源

- `scripts/ci/check-package-layout.sh`、`scripts/ci/lib/check_package_layout.py`、`scripts/ci/lib/test_package_layout.py`
- `scripts/ci/check-imports.sh`、`scripts/ci/lib/check_imports.py`、`scripts/ci/lib/test_imports.py`
- `ARCHITECTURE.md`、`docs/adr/0005-atomic-modular-architecture.md`
- 相关 rule：[`code-readability.md`](./code-readability.md)、[`app-concurrency.md`](./app-concurrency.md)、[`../domain/plugin-system.md`](../domain/plugin-system.md)
