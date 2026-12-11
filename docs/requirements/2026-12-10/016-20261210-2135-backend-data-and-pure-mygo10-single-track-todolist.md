# 需求 #016 后端内核、统一数据层与纯血 MyGo 1.0 单轨架构逐项 TodoList

- **创建时间**：`2026-12-10 21:35`
- **最后更新**：`2026-12-11 14:10`
- **优先级**：**P1**（全栈后端、L0 数据底座、纯 MyGo 1.0 单轨架构与高可维护性长效治理闭环）
- **当前状态**：`[x] 已实现（120 / 120 · 100.0%｜Phase A–H 全栈闭环验收 PASS，B1–B7 零豁免空基线，225 包零竞态、120FPS 4/4 与后台 Metal E2E 全绿）`
- **核验基线**：`HEAD=13917496`（全仓双模块 223 包 / 1,721 个手写生产 `.go` 文件） / `mygo@v1.0.0-beta.8`
- **关联主规范**：[Plume 后端内核、统一持久化数据层与纯血 MyGo 1.0 单轨架构规范](../../features/backend-data-and-pure-mygo10-architecture.md) · [UI/UX 设计系统规范](../../features/ui-ux-design-system.md) · [AGENTS.md](../../../AGENTS.md) · [需求 #014 深度审计](014-20261210-1715-architecture-cohesion-coupling-deep-audit.md) · [需求总清单](../todolist.md)

---

## 总进度仪表盘（实时计量）

> **总体进度**：已完成 **`120 / 120`** 项（**`100.0%`**）｜剩余 **`0`** 项待实施

| 阶段 | 阶段主题 | 已完成 | 阶段总数 | 完成率 | 当前状态 |
| :--- | :--- | :---: | :---: | :---: | :--- |
| **Phase A** | 权威规范文档、架构索引与协作入口闭环 | `4` | `4` | `100.0%` | `[x] 已完成` |
| **Phase B** | 新建 `check-backend-contracts.sh` Go AST 机械门禁（B1–B7 + 自测 + 4 接点） | `14` | `14` | `100.0%` | `[x] 已完成` |
| **Phase C** | L0 统一存储底座（`sqlitedb` + `jsonstore`）、Schema v6 无锁读与 23 处裸写盘收口 | `26` | `26` | `100.0%` | `[x] 已完成` |
| **Phase D** | 持久化数据模型单轨化、死结构清理与旧世代兼容退役 | `10` | `10` | `100.0%` | `[x] 已完成` |
| **Phase E** | L3 18 结构体 52 对 `Value/Func` 清零与 100% 纯血 MyGo 1.0 细粒度响应式升级 | `22` | `22` | `100.0%` | `[x] 已完成` |
| **Phase F** | 统一 `pane.ChatPane` 窗格契约（清零 10 对 `Foo/FooFor` 与 27 处 `IsLegacyPrimaryPane`） | `16` | `16` | `100.0%` | `[x] 已完成` |
| **Phase G** | `Runtime` / `OverlayUIState` / 大 `Host` 高内聚解耦、L3 `locales` 收口与三级中文注释/`doc.go` 净化 | `24` | `24` | `100.0%` | `[x] 已完成` |
| **Phase H** | 棘轮基线彻底清零、高并发 SQLite/120FPS 压测、后台 Metal E2E 与架构文档终验 | `4` | `4` | `100.0%` | `[x] 已完成` |
| **合计** | **后端内核、统一数据层与纯血 MyGo 1.0 单轨架构全链路闭环** | **`120`** | **`120`** | **`100.0%`** | **`[x] 已实现`** |

---

## 执行与勾选更新规程（每次完成任务后必做）

> **强制同步提示（面向人类开发者与 AI 编程助手）**：每完成本清单中任意 1 项或 1 批任务后，**必须立即同步更新以下 4 处**，严禁只改代码不更新进度：
> 1. **勾选对应条目**：将已验收通过的条目由 `- [ ]` 改为 `- [x]`，并在行尾附上提交短哈希或关键实测指标（如 `（B2=0，commit xxxxxxxx）`）。
> 2. **重算总进度仪表盘与阶段头**：立即更新本文件顶部「最后更新」「当前状态」「总进度仪表盘」每行及合计行，并同步更新对应 Phase 标题行的 `[已完成/总数 · 百分比%]`（百分比统一保留 1 位小数，如 `18 / 120 · 15.0%`）。
> 3. **同步递减棘轮基线与 `ALLOWED_MATRIX`**：凡触及 B1–B7 治理项或包导入变化，必须在**同一步**更新 `scripts/ci/backend-contracts-baseline.txt`（双向棘轮：多报或少报均会阻断）与 `scripts/ci/lib/check_imports.py`（13 路三端并集零过期边），并跑通 `GOWORK=off make check-fast` + 受影响包 `go test -trimpath=false -race`。
> 4. **双端同步总表与主规范**：每完成一个完整 Phase（或全部 120 项收官）时，同步更新 [docs/requirements/todolist.md](../todolist.md) 中 `#016` 的阶段勾选与统计口径，以及 [docs/features/backend-data-and-pure-mygo10-architecture.md](../../features/backend-data-and-pure-mygo10-architecture.md) 顶部进度摘要；当达到 `120 / 120 (100.0%)` 时将状态更新为 `[x] 已实现`。

### 全程容量与工程防踩坑守则（执行前必读）

1. **目录扇出 `≤ 7` 守卫**：`internal/infra/` 顶层已满 `7/7`，**严禁**在 `internal/infra/` 下直接新建第 8 个顶层目录；新增 `sqlitedb` 与 `jsonstore` 必须放在 `internal/infra/storage/` 下（当前 `5/7` → 建成后恰好 `7/7`）。
2. **单包手写生产 `.go` 文件 `≤ 12` 守卫**：下方清单凡标有 **`[12/12 满额包]`** 的包（如 `core/session`、`commands/skills`、`collab/subagents`、`ops/ssh`、`web/browser`、`shell/turnhost`、`app/state`、`panel/frame/diagnostics`、`sidebar/extensions`、`core/agent/runtime/{hooks,websearch}`、`core/workspace/approval`、`plugin/builtin/documents`），改造时必须**原地替换或先合并冗余文件再拆新文件**，严禁直接新建第 13 个生产 `.go` 文件触发 `check-package-layout.sh` 失败（测试文件 `*_test.go` 不计入 12 上限，可自由按场景拆分）。
3. **跨平台三端导入并集守卫**：增删任何包 `import` 后立即运行 `GOWORK=off bash scripts/ci/check-imports.sh`，确保 `darwin / linux / windows` 三端并集下零越权边、零过期冗余边。
4. **Python 3.9+ 自测兼容守卫**：macOS 系统自带 `/usr/bin/python3` 为 `3.9.6`，新增 `scripts/ci/lib/*.py` 必须在首行声明 `from __future__ import annotations`，且避免在 f-string 表达式内部嵌套相同引号。

---

## Phase A：权威规范文档、架构索引与协作入口闭环 `[4/4 · 100.0%]`

- [x] **A1. 编写后端内核、统一数据层与纯 MyGo 1.0 单轨架构规格书**：落地 [docs/features/backend-data-and-pure-mygo10-architecture.md](../../features/backend-data-and-pure-mygo10-architecture.md)（12 章完整规范：全栈后端拓扑 Mermaid 图、145 非 UI 包实测账单、L0 `sqlitedb` WAL 读写分离 + `jsonstore` 底座、边界单次升级零双轨模型、纯血 MyGo 1.0 三级响应式契约、18 结构体 52 对 `Value/Func` 与 10 对 `Foo/FooFor` 清零表、`Runtime`/`OverlayUIState`/巨型 `Host` 组合解耦、L3 `locales` 收口、三级中文注释与纯净 `doc.go` 规范、120FPS 并发关停四步序及 `check-backend-contracts.sh` B1–B7 门禁规格）。
- [x] **A2. 挂载 `ARCHITECTURE.md` 顶层架构导航**：在 [ARCHITECTURE.md](../../../ARCHITECTURE.md) 顶部核心规范导览段挂载后端、数据层与纯血 MyGo 1.0 单轨架构规范链接，与 UI/UX 设计系统规范形成前后端双支柱索引。
- [x] **A3. 同步 `AGENTS.md` 协作规范与修正 SQLite 真实白名单**：在 [AGENTS.md](../../../AGENTS.md) `§1.3` 修正过期的 SQLite 白名单描述（对齐现役真实 4 包并注明向 L0 `infra/storage/sqlitedb` 收口准则），在 `§2.4` / `§3` 关联后端与单轨架构规范及纯净 `doc.go` 要求。
- [x] **A4. 建立 120 项逐文件 TodoList 并双向同步需求总表**：创建本清单 `#016`（含总进度仪表盘、百分比计量、容量守卫与 4 步强制同步规程），同步登记至 [docs/requirements/todolist.md](../todolist.md) 并补齐 `#015` 交付提交号 `13917496`，完成全链接有效性校验与零敏感信息扫描。

---

## Phase B：新建后端与单轨契约 CI 机械门禁（`check-backend-contracts.sh`） `[14/14 · 100.0%]`

> **阶段目标**：先建立 B1–B7 纯 Go AST 静态门禁并冻结当前存量双向棘轮基线，确保从 Phase B 完成起全仓**零新增双轨字段、零新增裸写盘、零新增越界 `doc.go`、零新增 L3 大 `Labels`**。
>
> **阶段验收命令**：`bash scripts/ci/check-backend-contracts.sh --self-test && bash scripts/ci/check-backend-contracts.sh && GOWORK=off make check-fast`

### B1. 脚本入口与 B1–B7 Go AST 扫描内核（8 项）
- [x] **B1-1** 创建 `scripts/ci/check-backend-contracts.sh`（`chmod +x`、`set -euo pipefail`、`cd "$(git rev-parse --show-toplevel)"`，支持 `--self-test` / `--report` / `--summary-only` / `--no-baseline` / `--update-baseline`，采用 `0700` 私有编译缓存并支持 `PLUME_CHECK_ROOT` / `PLUME_BACKEND_CONTRACTS_BASELINE` 环境变量隔离）。（独立复核 PASS）
- [x] **B1-2** 创建纯 Go AST 扫描内核 `scripts/ci/lib/backend_contracts_ast.go.tmpl`（`go/parser` + `go/ast`，自动跳过 `*_test.go`、`*/testdata/*` 与 `// Code generated .* DO NOT EDIT.`）并实现 **B1 规则（零双轨结构体）**：精准检测 `pkg/**` 与 `internal/**` 任意 `struct` 中同时存在的 `X` + `XFunc`/`XFn`/`XReader` 或 `X` + `XFor` 同名双轨字段对。（实测 26 文件 / 73 处，0 误报）
- [x] **B1-3** 实现 **B2 规则（零绕过 `atomicfile`/`jsonstore` 裸持久化写盘）**：拦截 `internal/{infra,core,plugin,app}/**` 生产代码中直接调用 `os.WriteFile(` 或 `os.Rename(`（精确白名单仅限 `internal/infra/storage/atomicfile/**`、工作区用户文件编辑 `core/workspace/fileops.go`、`core/agent/tools/tool_write_atomic.go`、`core/agent/runtime/lsp/workspace_edit.go`、用户显式导出及只读预览沙箱拷贝 `plugin/builtin/documents/sqlite.go`）。（实测 42 文件 / 54 处，0 误报）
- [x] **B1-4** 实现 **B3 规则（SQLite 唯一引擎底座）**：拦截业务包直接调用 `sqlite.Open(` 或散写 `PRAGMA ` SQL 配置字符串（精确白名单仅限 `internal/infra/storage/sqlitedb/**`、外部办公文件只读预览 `plugin/builtin/documents/sqlite.go` 与 macOS 浏览器只读导入 `plugin/builtin/web/browser/chrome_sync_darwin.go`）。（实测 5 文件 / 26 处）
- [x] **B1-5** 实现 **B4 规则（零旧世代兼容符号）**：AST 标识符与文件名扫描拦截 `IsLegacyPrimaryPane`、`MapLegacy`、`PlanReport`、`SynthesizePlanReport`、`DomainAll` 以及 `*_legacy*.go` / `legacy_import*` 回潮。（实测 42 文件 / 69 处）
- [x] **B1-6** 实现 **B5 规则（`doc.go` 纯净度与包级中文 GoDoc 全覆盖）**：校验 `pkg/**` 与 `internal/**` 每个非生成生产包均存在紧邻 `package` 的包级注释，且任何 `doc.go` 的 `ast.File.Decls` 长度必须严格为 `0`（零 `type`/`func`/`var`/`const`）。（实测 33 文件 / 33 处）
- [x] **B1-7** 实现 **B6 规则（L3 本地化单一事实源）**：拦截 `internal/app/**` 中定义含 `≥ 15` 个 `string` 字段的静态文案 `Labels` 结构体或 `pickExtText` 内联双语分支函数。（实测 7 文件 / 8 处）
- [x] **B1-8** 实现 **B7 规则（UI 构建函数零静态值传 `theme.Palette`）**：拦截 `internal/{ui,app}/**`（排除 `tokens/theme/**`）中返回 `ui.Element`（或挂载 UI 子树）的构建函数接收非 `Reader` 静态值参数 `theme.Palette`（精确豁免纯离屏计算函数 `RenderMermaid`、`BuildPaletteCSS`、`buildSSHTerminalTheme`、`buildMainBarSegments`、`buildCacheBarSegments`）。（实测 5 文件 / 6 处）

### B2. 双向棘轮基线与自测套件（2 项）
- [x] **B2-1** 生成初始 `scripts/ci/backend-contracts-baseline.txt`（严格 `LC_ALL=C` 排序 `<规则> <相对路径> <次数>`）并实现**双向棘轮校验**：高于基线 FAIL、低于基线未同步更新同样 FAIL，驱动后续阶段每消一项即刻锁死。（160 条目 / 269 处精确匹配）
- [x] **B2-2** 创建 `scripts/ci/lib/test_backend_contracts.py`（首行 `from __future__ import annotations` 兼容 Python 3.9.6；覆盖 B1–B7 全部独立正反例、白名单边界、CLI 参数校验、防空目录守卫与双向棘轮升降级用例，`≥ 32` 个独立测试全绿）。（Python 3.9.6 实测 47/47 PASS）

### B3. 挂接四级 CI 流水线（4 项）
- [x] **B3-1** 接入 `scripts/ci/check-fast.sh`：加入 `backend_contracts_gate_touched` 变更识别，并发区常驻执行 `check-backend-contracts`（改动门禁脚本时并发跑 `--self-test`）。（实跑 `make check-fast` PASS）
- [x] **B3-2** 接入 `scripts/ci/check.sh`：在阶段 1（`launch_p1` 并发门禁区）固定加入 `check-backend-contracts` 与 `check-backend-contracts-selftest`。（已接入核验）
- [x] **B3-3** 接入 `Makefile`：新增 `check-backend-contracts` 目标并挂入 `check-gates` 并发列表，实测 `GOWORK=off make check-gates` 与 `GOWORK=off make check-fast` 全绿。（13 路门禁并发 PASS）
- [x] **B3-4** 核验 `.github/workflows/ci.yml`（`verify` Job）与 `scripts/ci/install-hooks.sh` 链路完整自动覆盖新门禁。（已核验覆盖）

---

## Phase C：L0 统一存储底座（`sqlitedb` + `jsonstore`）、Schema v6 无锁读与 23 处裸写盘收口 `[26/26 · 100.0%]`

> **阶段目标**：补齐 `internal/infra/storage/{sqlitedb,jsonstore}` 两大 L0 原语包（`storage/` 子目录 `5/7 → 7/7`），彻底解决 `sessions.db` 全局互斥锁读写争用与 `SD-5` 迁移耦合，并将全仓 23 处配置/状态裸写盘 100% 收归原子持久化底座，达成 **`B2 = 0`、`B3 = 0`**。
>
> **阶段验收命令**：`GOWORK=off make check-fast && GOWORK=off go test -trimpath=false -race -count=3 ./internal/infra/storage/... ./internal/core/session/... ./internal/core/agent/runtime/diagnostics/...`

### C1. L0 `sqlitedb` / `jsonstore` 引擎建设与双数据库迁移（6 项）
- [x] **C1-1** 新建 `internal/infra/storage/sqlitedb`（纯净 `doc.go`、`engine.go`、`schema.go`、`backup.go`、`row.go` 及完整无头单测 `engine_test.go`）：封装 `0700/0600` 权限、WAL 标准 `PRAGMA`、`RW + RO` 双句柄并发读写分离、`BaselineDDL`/`Migrations` 解耦、`ErrSchemaTooNew` 零写保护、升级前 `VACUUM INTO` 热备、16MiB WAL 自动 `TRUNCATE` 与强类型 `Row` 扫描器；同步注册 `ALLOWED_MATRIX` 与 SQLite 导入白名单。（`-race -count=3` 12 用例 PASS）
- [x] **C1-2** 新建 `internal/infra/storage/jsonstore`（纯净 `doc.go`、`store.go` 及 `store_test.go`）：基于 `atomicfile.WritePrivate` + `actor.SerialQueue` 实现泛型 `Store[T]`（支持 `Default`、`UpgradeRaw` 边界单次迁移自动回写、`Normalize`、`BackupCorrupt` 坏文件 `.corrupt-<ts>.bak` 隔离、同步 `Save` 与保序异步 `SubmitSave`）；同步注册 `ALLOWED_MATRIX`。（`-race -count=3` 8 用例 PASS）
- [x] **C1-3** 迁移 `internal/core/agent/runtime/diagnostics`（`store.go`、`store_io.go`、`store_payload.go`）全面基于 `sqlitedb.Engine`，删除包内重复的 `openReadOnlyDB`、`asInt64`/`asString` 与手写 `PRAGMA`，同步移除 `diagnostics -> mygo/plugins/sqlite` 直接依赖（改引 `infra/storage/sqlitedb`）并更新 `ALLOWED_MATRIX`。（`-race -count=3` PASS，零直引 SQLite）
- [x] **C1-4** 迁移 `internal/core/session` **`[12/12 满额包，原地替换 schema.go/store.go]`** 至 `sqlitedb.Engine`：将全部最新表与全部索引（含 `idx_sessions_parent`，彻底结清结构债 `SD-5`）写入 `BaselineDDL`，新空库直接一步建表零迁移依赖；同步移除 `core/session -> mygo/plugins/sqlite` 直接依赖（改引 `infra/storage/sqlitedb`）。（维持 12/12，零直引 SQLite）
- [x] **C1-5** 升级 `sessions.db` 至 **Schema v6**：在 `sessions` 表新增关系投影列 `project_id`、`owner`、`archived`、`pinned` 及复合索引 `idx_sessions_list`、`idx_sessions_project`，编写 `migrateV5ToV6`（升级前自动 `VACUUM INTO` 备份并从既有 `summary` JSON 回填投影列）与 v1→v6 全阶梯迁移回归单测。（`v6_concurrent_test.go` 全阶梯 PASS）
- [x] **C1-6** 将 `core/session` 全部只读方法（`List`、`GetSummary`、`Records`、`ReadContext`、`ListQueue`、`SpendSummary`、`Export`）切至无锁 `engine.QueryRO` 并在锁外解码 JSON；新增 10 会话并发流式写草稿 + 高频 `List`/`Records` 竞态与吞吐基准测试。（10 会话并发 741 次无锁 RO 读 0 `SQLITE_BUSY`，`-race -count=3` PASS）

### C2. 全仓 23 处配置/状态裸写盘统一收口与 B2/B3 归零（20 项）
- [x] **C2-1** 重构 `internal/infra/storage/prefs/store.go`：删除手写无 `fsync`、无 Windows 重试的 `os.CreateTemp + os.Rename`，统一委托 `atomicfile.WritePrivate` / `jsonstore`，补齐崩溃原子性与权限 `0600` 单测，同步 `ALLOWED_MATRIX`。（PASS）
- [x] **C2-2** 收口 `internal/infra/storage/applog/applog.go`：5MiB 日志轮转重命名改用 `atomicfile.RenameWithRetry`，同步 `ALLOWED_MATRIX +infra/storage/atomicfile`。（PASS）
- [x] **C2-3** 收口 `internal/core/workspace/project/project.go`（`projects.json` → `jsonstore.Store`）与 `internal/core/workspace/project/scripts/store.go`（同步各自 `ALLOWED_MATRIX`）。（PASS）
- [x] **C2-4** 收口 `internal/core/workspace/gitutil/worktree/store.go` 与 `internal/core/workspace/resources/builtin_scratch_artifact.go`（改用 `jsonstore` / `atomicfile.WritePrivate`）。（PASS）
- [x] **C2-5** 收口 `internal/core/workspace/filechanges/undo.go`：删除局部重复的 `retryWinBusy` 实现，统一复用 `atomicfile.RenameWithRetry` 与 `atomicfile.WritePrivate`。（PASS）
- [x] **C2-6** 收口 `internal/core/agent/always_allow.go`（`always-allow.json` → `jsonstore.Store`）与 `internal/core/agent/prompt/presets_session.go`。（PASS）
- [x] **C2-7** 收口 `internal/core/agent/workflow/plan.go` 与 `internal/core/agent/runtime/mcp/content/documents.go` 持久化写盘。（PASS）
- [x] **C2-8** 收口 `internal/core/commands/memory/memory_io.go`、`internal/core/commands/skills/skills_commands_crud.go` **`[12/12 满额包]`** 与 `internal/core/commands/market/market_install.go`。（PASS）
- [x] **C2-9** 收口 `internal/core/skinstudio/store.go`（`skins.json`）与 `internal/core/skinstudio/background/background_io.go`。（PASS）
- [x] **C2-10** 核查并收口 `internal/core/llm/tool_args.go` 与 `internal/core/providers/magpie/magpie.go` 中的直接写盘/重命名调用至 `atomicfile`。（PASS）
- [x] **C2-11** 收口外部插件宿主层 `internal/plugin/host/process_staging.go` 与 `internal/plugin/host/trust/local_trust.go`（经 `check_imports.py` 核验 `infra/storage/atomicfile` 纯标准库零 cgo 后接入并过 `make check-sdk`）。（PASS）
- [x] **C2-12** 收口插件运行时层 `internal/plugin/runtime/extproviders/engines_catalog_cache.go`、`noderuntime/download.go` 与 `procstdio/spawn_paths.go`。（PASS）
- [x] **C2-13** 收口插件 CLI 层 `internal/plugin/cli/{cli.go, cli_dev_link.go, cli_pack_install.go}` 原子落盘与重命名。（PASS）
- [x] **C2-14** 收口内置定时插件 `internal/plugin/builtin/scheduled/store_io.go` 至 `jsonstore` / `atomicfile`。（PASS）
- [x] **C2-15** 收口内置协作插件 `internal/plugin/builtin/collab/subagents/store_io.go` **`[12/12 满额包]`**、`collab/sidechat/bindings.go` 与 `collab/review/brief_store.go`。（PASS）
- [x] **C2-16** 收口内置版本控制插件 `internal/plugin/builtin/vcs/pullrequests/{store.go, workspace_prep.go}`。（PASS）
- [x] **C2-17** 收口内置运维与媒体插件 `internal/plugin/builtin/ops/image/media.go` 及 `ops/ssh/{store.go, store_helpers.go}` **`[ssh 为 12/12 满额包]`**。（PASS）
- [x] **C2-18** 收口内置 Web 插件 `internal/plugin/builtin/web/browser/settings.go` **`[12/12 满额包]`** 与 `web/preview/store_io.go`。（PASS）
- [x] **C2-19** 收口应用主壳配置写盘 `internal/app/shell/turnhost/runtime_extensions.go` **`[12/12 满额包]`** 与 `internal/app/shell/screenhost/export_clipboard.go`（含 `annotate_modal.go`/`attachments_media.go`/`inspect_card.go` 全部同步原子写入）。（PASS）
- [x] **C2-20** 清零 `scripts/ci/backend-contracts-baseline.txt` 中全部 **B2** 与 **B3** 条目（`B2=0, B3=0`，启用全仓零豁免硬拦截），并将 `scripts/ci/lib/check_imports.py` SQLite 白名单正式收紧为 `{infra/storage/sqlitedb, plugin/builtin/documents, plugin/builtin/web/browser}`。（独立验收 PASS，`B2=0, B3=0`）

---

## Phase D：持久化数据模型单轨化、死结构清理与旧世代兼容退役 `[10/10 · 100.0%]`

> **阶段目标**：将一切历史磁盘格式兼容收敛至反序列化入口一次性完成，运行时 Go 领域模型 **100% 零双轨字段、零死结构、零旧 Electron 时代残留**。
>
> **阶段验收命令**：`GOWORK=off make check-fast && GOWORK=off make test`

- [x] **D1. `Preferences` 外观与重试策略 4 组双轨字段退场**：在 `internal/app/state/prefs/preferences_upgrade.go` 实现加载边界 `UpgradeRaw` 一次性吸收旧 `accent` / `accentColor` / `uiFont` / `contrast` / `retryEnabled` / `retryMaxAttempts` 并在升级后自动异步回写纯净新 JSON；从 `Preferences` 结构体彻底删除上述旧字段并简化 `ResolvedRetryPolicy` 为无分支单轨读取。（`preferences_upgrade_test.go` PASS）
- [x] **D2. `Preferences.CodeTheme` 退场与 `codetheme.MapLegacy` 内收**：在 `preferences_upgrade.go` 边界吸收旧单字段 `codeTheme` 为 `CodeLightTheme` + `CodeDarkTheme`，从 `Preferences` 删除 `CodeTheme string`，并将 `internal/ui/tokens/codetheme.MapLegacy` 取消跨包公开（同步清零对应 **B4** 基线）。（PASS）
- [x] **D3. `session.Summary` 派生血缘单轨化**：在 `internal/core/session/store.go` 反序列化边界将旧顶层 `"spawnedFrom": "<id>"` 自动折算入 `SpawnedFromMeta`，从 `Summary` Go 结构体中彻底删除冗余字段 `SpawnedFrom string` 并更新全仓读取点。（PASS）
- [x] **D4. `session/draft_codec.go` 思考块单轨化**：移除 `internal/core/session/draft_codec.go` `filterDraftBlocks` 中 `c.Thinking == "" && c.Text != ""` 旧过渡回退分支，补齐流式思考草稿编解码往返单测。（`TestDraftThinkingBlockSingleTrackRoundTrip` PASS）
- [x] **D5. 彻底清理 `PlanReport` 死代码并正名 `unified_plan_codec.go`**：删除 `#010-B` UI 已废除但残留在 `internal/core/agent/workflow/unified_plan_compat.go` 中的 `PlanReport`、`SynthesizePlanReport` 与 `UnifiedPlan.Report` 死字段，并将文件正名为 `unified_plan_codec.go`（同步清零对应 **B4** 条目）。（PASS）
- [x] **D6. 退役旧 Electron `~/.plume` 导入模块**：净删 `internal/core/providers/{legacy_import.go, legacy_import_read.go}`（为 `core/providers` 释放 2 个文件配额：`12/12 → 10/12`）与 `internal/app/settings/providers/providers_legacy_dialog.go` 及关联 `Host`/词条接线（同步清理 `ALLOWED_MATRIX` 过期边）。（PASS）
- [x] **D7. 环境注册表文件正名**：将 `internal/app/state/environment/registry/provider_legacy.go` 正名为 `provider_core.go`（内部现役核心环境段注册函数同步正名为 `RegisterCoreProviders`）。（PASS）
- [x] **D8. 计划面板查看器精简正名**：将 `internal/app/panel/plan/panel_plan_legacy.go` 精简收敛并正名为 `panel_plan_markdown.go`（纯计划 Markdown 原文子视图，消除全仓 `*_legacy.go` 文件名残留）。（PASS）
- [x] **D9. 统一 `SpendRecord` 费用账本模型**：消除 `internal/core/agent/observe_spend.go`（26 字段）与 `internal/core/session/spend.go`（25 字段）的镜像重复结构体，改为 `agent.TurnSpendInput` 直接组合嵌入 `session.SpendRecord`，删除 20+ 字段手工逐项搬运代码。（PASS）
- [x] **D10. 历史数据无损升级语料回归验收**：建立覆盖旧版 `preferences.json`（含全部 5 组旧字段）、旧版 `sessions.db`（含字符串 `spawnedFrom`）与历史会话 `todo_write`/`submit_plan` 记录的黄金升级回归测试集，确保旧用户升级 100% 零丢配置、零崩库。（`preferences_upgrade_test.go` + `golden_upgrade_test.go` + `golden_plan_corpus_test.go` 全绿 PASS）

---

## Phase E：L3 52 对 `Value/Func` 双轨清零与 100% 纯血 MyGo 1.0 细粒度响应式升级 `[22/22 · 100.0%]`

> **阶段目标**：彻底拔除 L3 全部 18 个结构体 / 52 对 `Foo/FooFunc` 双轨字段，清零全部 10 处值传 `theme.Palette` 的 UI 构建函数，淘汰 `kit.DomainAll` 并拆解 `DomainOverlays`/`DomainSettings` 粗粒度重建，实现 100% 纯血 MyGo 1.0 原位细粒度响应。
>
> **阶段验收命令**：`bash scripts/ci/check-backend-contracts.sh && GOWORK=off make check-fast && GOWORK=off make test-shell`

### E1. 逐包清零 L3 18 个结构体 / 52 对 `Foo / FooFunc` 双轨字段（14 项）
- [x] **E1-1** 清零 `internal/app/panel/frame/diagnostics/tasks_host.go` `TasksHost`（`4` 对：`SessionID`、`Jobs`、`Subagents`、`LoadError`）、`trace_host.go` `TraceHost`（`6` 对：`SessionID`、`SessionTitle`、`PanelWidth`、`Entries`、`Loading`、`LoadError`）与 `signals.go`（1 对）双轨字段，统一为单一响应式函数字段并同步 `shell` 装配。（PASS）
- [x] **E1-2** 清零 `internal/app/panel/frame/startpane/` `SectionItem`（`1` 对：`IconColor/IconColorFn` → 单一 `IconColor func(theme.Palette) s.Color`）并更新全仓调用点。（PASS）
- [x] **E1-3** 清零 `internal/app/settings/commands/state.go` `Host`（`1` 对：`Projects/ProjectsFn` → 单一 `Projects func() []project.Project`）并更新装配与测试。（PASS）
- [x] **E1-4** 清零 `internal/app/settings/dialog/defaultmodels/` `Host`（`8` 对：`ChatModels`、`ImageModels`、`EffectiveImageHint`、`AutoTitleEnabled`、`MemoryAvailable`、`MemoryAutoEnabled`、`SideChatEnabled`、`Reduced`）并同步 `shell` 接线。（PASS）
- [x] **E1-5** 清零 `internal/app/settings/dialog/memory/` `CommandDiagnosticsHost`（`1` 对：`WorkspaceDir/WorkspaceDirFunc`）并同步接线。（PASS）
- [x] **E1-6** 清零 `internal/app/sidebar/extensions/ext_chat_elicitation.go` `ElicitationHost`（`1` 对：`CurrentSessionID`）与 `ext_chat_hook_runs.go` `HookRunsHost`（`1` 对：`Records`）。（PASS）
- [x] **E1-7** 清零 `internal/app/sidebar/extensions/ext_hub_host.go` `RailNavHost`（`2` 对：`SettingsOpen`、`ExtensionsBadge`）与 `HubHost`（`6` 对：`Projects`、`SkillResult`、`Connectors`、`PluginSources`、`PluginMeta`、`StewardDisplayName`）并更新 `shell` 装配。（PASS）
- [x] **E1-8** 清零 `internal/app/sidebar/extensions/market/market_catalog.go` `CatalogCallbacks`（`2` 对：`PluginSources`、`PluginMeta`）与 `market_detail.go` `DetailCallbacks`（`2` 对：`ActiveOrigin`、`StewardDisplayName`）。（PASS）
- [x] **E1-9** 清零 `internal/app/sidebar/extensions/market/market_chrome.go` `KindHeaderSpec`（`8` 对：`SearchPlaceholder`、`Projects`、`ShowRefresh`、`ShowProject`、`ShowAddSkill`、`ShowAddConn`、`ShowNewPlugin`、`OutdatedCount`）。（PASS）
- [x] **E1-10** 清零 `internal/app/sidebar/extensions/market/market_grid_window.go` `CardGridWindowSpec`（`3` 对：`Cols`、`Count`、`ViewHeight`）并验证虚拟网格窗口滚动稳定性。（PASS）
- [x] **E1-11** 清零 `internal/app/state/environment/state.go` `Host`（`3` 对：`Prefs`、`HasOpenSubMenu`、`GitBranches`）并更新 `shell` 装配。（PASS）
- [x] **E1-12** 清零 `internal/app/state/extensions/plugins/contracts.go` `StageHeaderSlot`（`1` 对：`CloseTip`）与 `StagePaneTopRowReq`（`1` 对：`CloseTip`）。（PASS）
- [x] **E1-13** 清零 `internal/app/state/extensions/plugins/contracts_v2_slots.go` `RequestCardReq`（`1` 对：`ExtraCount/ExtraCountReader` → 单一 `ExtraCount func() int`）。（PASS）
- [x] **E1-14** 递减 `scripts/ci/backend-contracts-baseline.txt` 中全部 18 个 `Value/Func` 结构体（含 `spawnsession/flow_rows.go` 6 对）**B1** 条目至 `0`（仅剩 Phase F 的 `Foo/FooFor` 待清）。（独立验收 PASS）

### E2. 清除 MyGo 0.10 过渡期 `Palette` 值传、同步 `*ui.Context` 透传与粗粒度域轰炸（8 项）
- [x] **E2-1** 改造 `internal/ui/molecules/codeview/{cards.go, surface.go}`（移除冗余 `initP theme.Palette` 双参数，内部直接通过 `r.Peek()` 取初始态）与 `internal/app/shell/builtin/ops/sessioncards/decorate.go`（`buildApprovalDecoration`、`buildDoneDecoration` 改走 `theme.Reader()` 零重建取色）。（PASS）
- [x] **E2-2** 改造 `internal/app/chat/composer/{chat_composer_strips.go, composer_attachments.go}`（`buildComposerInlineChipsFor`、`buildInlineAttachmentChipsFor` 等移除静态 `p theme.Palette` 参数改走 `theme.Reader()`），并将 `backend-contracts-baseline.txt` 中 **B7** 彻底归零（`B7=0`）。（独立验收 PASS，`B7=0`）
- [x] **E2-3** 梳理并精简 L3 内部同步 UI 构建子函数的冗余 `c *ui.Context` 首参透传（严格保留窗口根部注册、异步 `c.Post`/IME 卸载归属者与 `WallNow(c)` 测试时钟入口，同步视图内改用 `ui.Current()`）。（全仓净清零 47 处同步冗余透传，严格保留 §4.3 必需项 PASS）
- [x] **E2-4** 彻底删除 `internal/app/state/kit/widgets.go` 中的 `kit.DomainAll` 全窗广播常量及其调用点（同步清零对应 **B4** 基线）。（独立验收 PASS）
- [x] **E2-5** 细粒度响应式化 `DomainOverlays` 热路径（第一批）：将 `ModelMenu`、`CmdK` 与 `ConfirmDialogs` 的开关、搜索词与键盘高亮下标升级为独立 `*ui.Signal[T]` + `ui.Show`，消除按键/悬停触发全浮层域重建。（`TestOverlaysFineGrainedModelMenuAndCmdKZeroCrossRebuild` 无关浮层重建 `==0` PASS）
- [x] **E2-6** 细粒度响应式化 `DomainOverlays` 热路径（第二批）：将 `ContextPopover`、`EnvCard` 与 `SidebarHoverCard` 升级为局部 `*ui.Signal[T]` / `*ui.Memo[T]` 原位驱动，验证悬停切会话 0 无关浮层联动。（`TestOverlaysFineGrainedHoverCardContextAndEnvCardZeroCrossRebuild` 0 联动重建 PASS）
- [x] **E2-7** 细粒度响应式化 `DomainSettings` 热路径：为外观主题/字体、默认模型与通用开关提供分域细粒度 `Signal`/`Memo`，验证在设置弹窗切换任意单项开关时 **0 整窗/整页节点树销毁重建**。（`settings_fine_grained_signal_test.go` `pageBuilds==1, unmounts==0` + 6/6 shell 回归全绿 PASS）
- [x] **E2-8** 全仓审计 `internal/app/**` 的 `ui.DynamicOn` 键函数，清除在 `key struct` 中混入单调递增 `uint64` 域版本号的反模式（`DynamicOn` 仅允许绑定低基数结构身份 `Kind`/`Mode`/`SessionID`）。（全仓 24 处高危单调域版本/冗余 `rev` 反模式 100% 清零 PASS）

---

## Phase F：统一 `pane.ChatPane` 窗格契约（清零 `Foo/FooFor` 与 `IsLegacyPrimaryPane`） `[16/16 · 100.0%]`

> **阶段目标**：主会话槽、右分屏槽与独立弹出会话窗统一绑定非空 `*pane.ChatPane` 实例，彻底消灭 `8` 个 `Host` / `10` 对 `Foo/FooFor` 与 `21` 文件 / `27` 处 `IsLegacyPrimaryPane`（结清结构债 `SD-2`），达成 **`B1 = 0`、`B4 = 0`**。
>
> **阶段验收命令**：`bash scripts/ci/check-backend-contracts.sh && GOWORK=off make check-fast && GOWORK=off make test-shell`

### F1. 非空 `*pane.ChatPane` 生命周期统一与 8 `Host` 10 对 `Foo/FooFor` 合并（9 项）
- [x] **F1-1** 在 `internal/app/state/kit/pane` 与 `internal/app/state/desktop.go` 确立主槽（`PanePrimary`）、分屏槽（`PaneSplit`）、独立弹出窗（`PanePopout`）的统一非空 `*pane.ChatPane` 初始化不变量（消除 `pane == nil` 隐式代表主窗格的历史假设）。（`TestManagerPrimaryComposerBindingAndSwapCloseInvariants` PASS）
- [x] **F1-2** 合并 `internal/app/chat/composer/composer_queue_strip.go` `Host` 中的 `TryPasteClipboardImage`/`For`、`TogglePlanMode`/`For` 与 `AddAttachmentsFromDialog`/`For`（3 对 → 3 个显式接收 `*pane.ChatPane` 的单一方法）。（PASS）
- [x] **F1-3** 合并 `internal/app/chat/transcript/entry.go` `Host` 中的 `AttachFilePaths`/`For`、`RequestRevertMessage`/`For`、`BeginInlineEdit`/`For`、`ForkAtMessage`/`For`、`SubmitInlineEdit`/`For`（5 对 → 5 个单一方法）。（PASS）
- [x] **F1-4** 合并 `internal/app/chat/tools/entry.go` `Host`（`EffectivePermission`/`For` → 1 单一方法）与 `internal/app/chat/markdown/entry.go` `Host`（`SendChoiceCardMessage`/`For` → 1 单一方法）。（PASS）
- [x] **F1-5** 合并 `internal/app/desktop/overlays/entry.go` `Host`（`RetryLastTurn`/`For` → 1 单一方法）与 `internal/app/desktop/bridge/entry.go` `Host`（`AttachFilePaths`/`For` → 1 单一方法）。（PASS）
- [x] **F1-6** 合并 `internal/app/desktop/windows/entry.go` `Host`（`PanelTabLabel`/`For` → 1 单一方法）与 `internal/app/sidebar/projects/entry.go` `Host`（`OpenGitPanel`/`For` → 1 单一方法）。（PASS）
- [x] **F1-7** 更新 `internal/app/shell/wire*.go` 与 `sessionctl` 全部接线点，统一绑定上述全部带显式窗格目标的单一方法。（PASS）
- [x] **F1-8** 将 `scripts/ci/backend-contracts-baseline.txt` 中全部 **B1** 条目彻底归零（`B1=0`：全仓 `225` 包 `0` 双轨结构体硬门禁正式上线）。（`--no-baseline` 0 违规 PASS）
- [x] **F1-9** 补齐主槽 / 右分屏槽 / 独立弹出窗三窗格并发粘贴图片、切换 `/plan`、工具权限审批与撤回消息隔离回归单测。（`pane_single_track_regression_test.go` PASS）

### F2. 清零全仓 21 文件 / 27 处 `IsLegacyPrimaryPane` 分支并删除该函数（7 项）
- [x] **F2-1** 清除 `internal/app/chat/composer/entry.go`（1 处）、`chat/markdown/chat_markdown_options.go`（1 处）与 `chat/modelmenu/model_menu.go`（1 处）中的 `IsLegacyPrimaryPane` 特判。（PASS）
- [x] **F2-2** 清除 `internal/app/chat/running/{effort.go, welcome.go, welcome_line.go}`（共 4 处）中的 `IsLegacyPrimaryPane` 特判。（PASS）
- [x] **F2-3** 清除 `internal/app/chat/tools/{chat_tools.go, chat_tools_permission.go}`（共 3 处）中的 `IsLegacyPrimaryPane` 特判。（PASS）
- [x] **F2-4** 清除 `internal/app/chat/transcript/{chat.go, chat_selection_quote.go, chat_transcript.go, entry.go}`（共 5 处）中的 `IsLegacyPrimaryPane` 特判。（PASS）
- [x] **F2-5** 清除 `internal/app/desktop/{annotate/annotate_modal.go, overlays/overlays_popovers.go, windows/windows_session_sync.go}`（共 5 处）中的 `IsLegacyPrimaryPane` 特判。（PASS）
- [x] **F2-6** 清除 `internal/app/panel/frame/panel_plugin_meta.go`（1 处）、`sidebar/projects/projects_bar.go`（1 处）、`shell/runtime_ui.go`（1 处）、`shell/builtin/ops/image/gallery_editbar.go`（1 处）与 `shell/sessionctl/{session_attach.go, session_title.go}`（3 处）中的 `IsLegacyPrimaryPane` 特判。（PASS）
- [x] **F2-7** 删除 `internal/app/state/desktop.go` 中 `IsLegacyPrimaryPane` 定义（2 处），并将 `scripts/ci/backend-contracts-baseline.txt` 中 **B4** 彻底归零（`B4=0`：全仓零旧世代兼容符号硬门禁正式上线）。（`--no-baseline` 0 违规，`B1=0..B7=0` 全归零 PASS）

---

## Phase G：`Runtime` / `OverlayUIState` / 大 `Host` 高内聚解耦、L3 `locales` 收口与三级中文注释/`doc.go` 净化 `[24/24 · 100.0%]`

> **阶段目标**：把万能扁平大结构体拆解为单一职责子模块，把 L3 硬编码中文大 `Labels` 100% 收归 `infra/locales`，清零全部 31 个越界 `doc.go` 并补齐 100% 包/文件/导出符号三级中文注释，拆解超长函数与 3,000+ 行巨无霸测试文件，达成 **`B5 = 0`、`B6 = 0`**。
>
> **阶段验收命令**：`bash scripts/ci/check-backend-contracts.sh && GOWORK=off make check-fast && GOWORK=off make test`

### G1. `state.Runtime`、`OverlayUIState` 与 7 个巨型 `Host` 组合式解耦（7 项）
- [x] **G1-1** 在 L1 `internal/core/agent/delivery` 封装高内聚 `Coordinator`（统一收口 `CollabHub`、`TurnCauses`、`LetterLedger`、`SpawnedReports`、`ChildTasks`、`PeerPacer` 与 `Waiters` 生命周期与互操作），降低 `app/state` 直接耦合面。（维持 12/12，`coordinator_test.go` `-race -count=3` PASS）
- [x] **G1-2** 重构 `internal/app/state/agent_runtime.go` **`[app/state 为 12/12 满额包，原地整合]`**：将 42 字段扁平 `state.Runtime` 收敛为 `UI *UIDispatcher`、`Data *DataHub`、`Collab *CollabHub`（嵌入 `*delivery.Coordinator`）、`Ext *ExtensionHub` 四大只读子域句柄，并固化 `Runtime.Close()` 四步优雅关停序（封闭 `UIDispatcher` 防 `CallUI` 死锁 → 取消 `LifeCtx` → 关停协作与插件宿主 → 逆序排空落盘队列）。（维持 12/12，`runtime_close_order_test.go` `-race -count=3` PASS）
- [x] **G1-3** 净化并拆分 `internal/app/state/desktop.go` `OverlayUIState`（结清结构债 `SD-3`）：将 `focusedPopouts sync.Map` 与 `focusedPopoutCnt atomic.Int32` 迁入 `Runtime.UI.PopoutFocus`（确保 `state.App` 100% 纯主线程零锁），并将 57 个主线程字段拆分为 `ModelMenu`、`CmdK`、`Confirms`、`Lightbox`、`EnvCard`、`Popovers` 内聚子结构体。（`desktop.go` 零 `sync`/`atomic` 依赖，431/431 shell 单测 PASS）
- [x] **G1-4** 组合式拆解 `sidebar/extensions.HubHost`（58 字段 → 5 个 `≤ 12` 字段子契约）与 `desktop/windows.Host`（38 字段 → 5 个 `≤ 12` 字段子契约）。（PASS）
- [x] **G1-5** 组合式拆解 `shell/builtin.Host`（44 字段 → 5 个 `≤ 12` 字段子契约）与 `shell/turnhost.Host`（27 字段 → 4 个 `≤ 12` 字段子契约，保持 12/12 满额）。（PASS）
- [x] **G1-6** 组合式拆解 `desktop/overlays.Host`（44 字段 → 5 子契约）、`state/environment.Host`（36 字段 → 5 子契约）与 `chat/composer.Host`（36 字段 → 4 子契约）。（PASS）
- [x] **G1-7** 同步重构 `internal/app/shell/wire*.go` 按子契约模块化装配（每装配函数 `≤ 80L`，`wire_test.go` 递归全校验），并验证 `ALLOWED_MATRIX` 0 过期边。（66 包 `-race` 全绿 PASS）

### G2. L3 本地化单一事实源收口 —— 清零 7 处巨型静态 `Labels` 与内联双语（6 项）
- [x] **G2-1** 将 `internal/app/settings/dialog/searchindex/doc.go`（88 字段静态 `Labels`）与 `settings/dialog/hooks/doc.go`（73 字段静态 `Labels`）全量迁入 `internal/infra/locales` 响应式双语词条，删除静态 `Labels`/`DefaultLabels()`（同步 `ALLOWED_MATRIX +infra/locales`）。（PASS）
- [x] **G2-2** 将 `internal/app/settings/dialog/memory/doc.go`（64 字段静态 `Labels`）与 `settings/dialog/scripts/doc.go`（60 字段静态 `Labels`）全量迁入 `internal/infra/locales`。（PASS）
- [x] **G2-3** 将 `internal/app/panel/frame/diagnostics/doc.go`（83 字段静态 `Labels`，**`[12/12 满额包]`**）全量迁入 `internal/infra/locales`，释放近 300 行样板代码。（PASS）
- [x] **G2-4** 将 `internal/app/sidebar/extensions/doc.go`（67 字段静态 `Labels`，**`[12/12 满额包]`**）、`ext_hub_host.go` / `ext_hub_plugins.go` 硬编码中文以及 `ext_hub_server_dialog.go` 的 `pickExtText` 内联双语函数全量迁入 `internal/infra/locales`。（PASS）
- [x] **G2-5** 将 `internal/app/state/environment/registry/doc.go`（36 字段静态 `Labels`）全量迁入 `internal/infra/locales`。（PASS）
- [x] **G2-6** 运行 `go tool mygo i18n check` 校验中英词条 100% 对齐，补充上述 7 处界面的 `zh-CN → en-US → zh-CN` 零重建语言热切换回归单测，并将 `backend-contracts-baseline.txt` 中 **B6** 彻底归零（`B6=0`）。（3,418 词条对齐，7 份 `locale_roundtrip_test.go` `rootBuilds==1` PASS，`B6=0`）

### G3. 三级中文注释全覆盖、31 个越界 `doc.go` 净化与长函数/巨型测试分治（11 项）
- [x] **G3-1** 净化 8 个曾处于满额水位的包中的越界 `doc.go`（将 `doc.go` 中的 `type`/`func`/`var`/`const` 合入既有同职责生产文件，保持单包 `≤ 12` 且 `doc.go` 纯注释 `≤ 40` 行）：`app/panel/frame/diagnostics` `[12/12]`、`app/sidebar/extensions` `[12/12]`、`core/agent/runtime/hooks` `[12/12]`、`core/agent/runtime/websearch` `[12/12]`、`core/providers` `[D6 后 10/12]`、`core/workspace/approval` `[12/12]`、`plugin/builtin/documents` `[12/12]`、`plugin/builtin/web/browser` `[12/12]`。（PASS）
- [x] **G3-2** 净化 L3 其余 9 个非满额包的越界 `doc.go`（代码迁入语义化 `<前缀>_types.go` / `<前缀>_host.go`）：`app/panel/frame/startpane`、`app/settings/dialog/{defaultmodels,hooks,memory,scripts,searchindex}`、`app/state/{diagnostics,environment/registry,extensions}`。（PASS）
- [x] **G3-3** 净化 L1 `core/agent` 体系 6 个非满额包的越界 `doc.go`：`core/agent/{prompt, runtime/mcp, runtime/mcp/content, runtime/mcp/oauth, runtime/mcp/store, runtime/mcp/transport}`。（PASS）
- [x] **G3-4** 净化 L0 / L1 / `plugin` 其余 8 个非满额包的越界 `doc.go`：`core/commands/{memory,symbols}`、`core/workspace/{resources,scratch}`、`infra/storage/vault`、`plugin/builtin/{vcs/pullrequests,web/preview}`、`plugin/runtime/mcpbridge`。（PASS）
- [x] **G3-5** 为全仓唯一缺失包级 GoDoc 的 `internal/infra/storage/prefs`（及 `internal/infra/locales`）补齐规范 `doc.go`，并将 `scripts/ci/backend-contracts-baseline.txt` 中 **B5** 彻底归零（`B5=0`：全仓 225 包 100% 纯净 `doc.go` 与包注释硬门禁正式上线）。（独立验收 PASS，`B5=0`）
- [x] **G3-6** 一次性补齐当前全仓缺失文件头职责说明的 **11 个生产 `.go` 文件**顶部 1–3 行中文注释：`app/desktop/updater/updater.go`、`app/state/anim/stream_pace.go`、`core/providers/magpie/icon.go`、`infra/locales/wrap.go`、`infra/storage/prefs/store.go`、`plugin/host/uibatch/ui_batch.go`、`ui/engines/markdown/syntax/{alert_icons,code_language,l10n,reveal}.go`、`ui/tokens/theme/palette.go`。（11/11 PASS）
- [x] **G3-7** 逐包巡检并补全 L0 `infra/storage/*`、L1 `core/{session,agent,workspace,llm}` 与独立子模块 `pkg/*` 的导出符号中文 GoDoc（明确标注线程/锁所有权、半开区间/时间单位与失败原子性不变量）。（87 文件 292 处补齐，AST 缺失归 0）
- [x] **G3-8** 平直化深层嵌套解析循环（全部收敛至嵌套深度 `≤ 4` 层）：重构 `internal/plugin/builtin/documents/{ods,xlsx,ppt_html}.go` 与 `internal/infra/doctext/{odf,xlsx}.go` 中 7–8 层 XML/BIFF 循环为清晰命名的纯辅助函数。（实测最大嵌套 3–4 层 PASS）
- [x] **G3-9** 拆解超长核心函数并消除多布尔位置参数：将 `≥ 300` 行的长函数按子阶段拆分为高可读子函数（业务函数目标 `≤ 80` 行、UI 构建目标 `≤ 120` 行），将含 `≥ 2` 个位置 `bool` 的内部接口收敛为具名 `Options` / `Spec`。（全仓 17,493 生产函数 `>= 300L` 已清零为 `0` + 16 处多布尔收口 PASS）
- [x] **G3-10** 按业务场景拆分巨无霸测试文件 `internal/app/shell/chat_alignment_test.go`（`3,277` 行 → 拆分为 8 个 `≤ 600` 行的场景专属 `chat_alignment_*_test.go`，21/21 既有测试零删减）。（427/427 shell 测试全绿 PASS）
- [x] **G3-11** 按业务场景拆分 `internal/app/shell/main_test.go`（`1,420` 行）与 `composer_commands_test.go`（`1,150` 行）为 `≤ 600` 行的独立场景测试文件（25/25 既有测试零删减）。（427/427 shell 测试全绿 PASS）

---

## Phase H：棘轮基线彻底清零、高并发/120FPS 压测与文档终验 `[4/4 · 100.0%]`

- [x] **H1. 后端与单轨门禁零豁免封板**：确认 `scripts/ci/backend-contracts-baseline.txt` **0 条目（`B1=0 .. B7=0`）**，`bash scripts/ci/check-backend-contracts.sh --no-baseline`（1,750 文件 0 违规）、`--self-test`（47/47）、`check-ui-composition.sh`、`check-code-readability.sh`、`check-package-layout.sh`、`check-file-size.sh`、`check-app-concurrency.sh` 与 13 路三端并集 `check-imports.sh` 100% 绿灯 PASS。（13/13 静态门禁全绿 PASS）
- [x] **H2. 双模块无缓存全量静态与单测验收**：运行 `GOWORK=off make check-full` 与 `GOWORK=off make check-sdk`，验证阶段 1 全部 9 项并发静态红线 + 阶段 2 `pkg` 纯标准库子模块 + 全仓非 `shell` 包 + `shell` 多进程分片测试（431/431 tests）+ Windows 双模块交叉编译 + 12 项仓库外 SDK 依赖反例 100% 绿灯 PASS。（5m23s 无缓存全绿 PASS）
- [x] **H3. 全仓竞态、SQLite 并发吞吐与严格 120FPS 预算验收**：运行 `GOWORK=off make race` 全仓 221+2 包零数据竞态通过；10 会话并发流式落库 + 高频列表查询基准实测 **819 次无锁 RO 读、0 `SQLITE_BUSY`**；`TestPerf120FPSBudgetsGate` 4/4 严格帧预算全绿（`0.15ms / 0.11ms / 0.91ms / 1.13ms`，`previewDrift=0.0px`）。（PASS）
- [x] **H4. 零干扰后台 Metal E2E、快照与架构文档结项同步**：执行 `GOWORK=off make snapshots`（8 屏双主题快照 + `overview.png` 清晰无退化）与 `python3 scripts/e2e/bg_driver.py smoke`（`window=1 capture=2480x1520 nodes=29`，0 抢焦点/0 抢鼠标）；同步更新 `ARCHITECTURE.md` 实时包数（`223 → 225` 包，`internal/infra` `12 → 14` 包）、`ADR-0005` 门禁清单、[backend-data-and-pure-mygo10-architecture.md](../../features/backend-data-and-pure-mygo10-architecture.md) 顶部进度为 `120 / 120 · 100.0%`，并在 [docs/requirements/todolist.md](../todolist.md) 将 `#016` 标记为 `[x] 已实现`。（56 份 docs 0 敏感信息 0 断链 PASS）
