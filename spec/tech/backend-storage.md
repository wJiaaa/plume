# 后端内核、统一存储与单轨契约

本规范覆盖 L0 `internal/infra/**`、L1 `internal/core/**`、内置插件内核与插件宿主的数据持久化、单轨结构与后台可靠性红线，由 `scripts/ci/check-backend-contracts.sh`（B1–B8 零豁免严格检查）机械强制。

## 开发准则

### 1. 纯后端边界与统一数据目录

- **L0/L1 与 `plugin/host` 零 GUI 依赖**：严禁引入 `mygo/ui`、`mygo/markdown`、`mygo/shader`（仅 `infra/locales` 允许 `mygo/i18n`，仅受控 SQLite 白名单允许 `mygo/plugins/sqlite`）。
- **独立数据目录**：统一使用 `~/.plume-mygo`（支持 `PLUME_MYGO_HOME` 覆盖），隔离 SQLite 会话库、0600 偏好队列、加密 Vault 密钥库、插件目录与运行日志；严禁在代码或默认发现路径中读写旧 Electron 版 `~/.plume`。
- **运行日志与原子落盘原语收敛**：持久化日志统一经 `internal/infra/storage/applog`（`<DataDir>/logs/plume.log`，超 5 MiB 原子轮转、拒符号链接目标、转义内部 `\r`/`\n` 防日志注入；轮转重开失败输出诊断至 `os.Stderr`）。`internal/infra/storage/atomicfile` 提供 `WritePrivate`、`WriteFile`、`EnsurePrivateDir`、`QuarantineCorrupt` 与 `RenameWithRetry` 单一底座，`jsonstore`、`vault`、`rolepolicy`、`draft_codec` 与 `cli_link` 等统一复用；`sqlitedb/backup.go` 逻辑快照同步导出 `sqlite_sequence` 并分批流式复制行。用户结构化记忆单轨持久化于 `user_entries.json`（停止读写旧 `user.json`）；办公文档公式解析统一复用 `ooxml.ReadMathText`（已删除重复的 `internal/infra/doctext/office_math.go`）。

### 2. 后端与纯血单轨契约（B1–B4、B8，零豁免）

- **B1 零双轨结构体**：禁止 `pkg/**`、`internal/**` 任意 `struct` 存在同名双轨字段对 `X` + `XFunc`/`XFn`/`XReader` 或 `X` + `XFor`（全仓零白名单）。持久化数据在读入边界单次归一化，内存全程保持单轨。
- **B2 零裸持久化写盘**：禁止 `internal/{infra,core,plugin,app}/**` 裸调 `os.WriteFile(` 或 `os.Rename(`；所有配置、缓存与 JSON 持久化统一经 `internal/infra/storage/{atomicfile,jsonstore}` 原子落盘（精确白名单仅限 `atomicfile` 自身、用户工作区文件操作与 `documents/sqlite.go` 预览沙箱拷贝）。
- **B3 SQLite 唯一引擎底座**：禁止 `internal/**` 散调 `sqlite.Open(` 或散写 `PRAGMA` SQL，统一收归 L0 `internal/infra/storage/sqlitedb`（精确白名单仅限 `infra/storage/sqlitedb/**`、`infra/doctext/documents/sqlite.go`；会话存储复用 `sqlitedb`，保持 Schema v10 关系投影——含 `media_assets`、`media_lineage`、`trace_events` 与 `records_fts` 全文索引虚表——与只读无锁并发读边界）。
- **B4 零旧世代兼容符号与文件**：严禁回添 `IsLegacyPrimaryPane`、`MapLegacy`、`PlanReport`、`SynthesizePlanReport`、`DomainAll`、`ResolvedAction`、`stripLeadingElectronAttachmentBlock`、`syncPermissionChoicesAsync`、`instanceGenerationStringProvider` 及 `*_legacy*.go` / `legacy_import*` 文件。
- **B8 禁止静默丢弃存储写错误**：禁止 `internal/{infra,core,plugin,app}/**` 对持久化写入调用（`atomicfile`、`prefs.WriteRaw`、`sqlitedb`、`vault.PutSecrets`、`session.Store`、`worktree.Store` 与 `agent.Kernel.RecordSpend`）使用 `_ =` 丢弃错误、裸调用忽略返回值或 `if err != nil { _ = err }` 空消费（全仓零白名单）；非阻断型后台写失败至少须经 `log.Printf` 记录诊断日志（`applog` 自身轮转失败回退 `os.Stderr` 防递归锁）。

> 注：同脚本的 B5（纯净 `doc.go` 与包注释全覆盖）与 B6（L3 禁大 `Labels`/内联双语）见 [`../comments.md`](../comments.md)；B7（UI 构建函数零值传 `theme.Palette`）见 [`mygo-runtime.md`](./mygo-runtime.md)。

### 3. 错误处理、并发与网络防护

- **禁止静默吞掉关键错误**：文件读写、进程清理、桌面桥接与用户交互操作不得无故 `_ = fn(...)`；用户触发失败须反馈 Toast 或清晰提示，后台清理失败须记录诊断信息或向上传播；确属无害忽略须附简短原因注释。
- **可取消协程与时钟**：后台 goroutine 必须绑定 `context.Context` 或显式停止通道，确保窗口或进程退出时完全回收无泄漏；周期轮询使用 `time.Ticker` 配合 `select <-ctx.Done()`，避免裸 `time.Sleep`。
- **回环停滞与正文复读截停**：`internal/core/agent/guard` 覆盖工具调用重复与流式正文复读检测（短段乱序复读与整段循环），命中后由 `internal/plugin/harness` 立即取消当步模型请求、截短正文并丢弃未执行工具调用，以 `session.StopReasonStalled` 落盘收尾；用户手动取消优先级始终高于复读停滞判定。
- **外链、审批与文件安全**：所有远程图片/目录抓取遵循 `internal/infra/netguard` 抗 SSRF 约束（校验公网单播 IP、封禁 Teredo `2001::/32` 与 DNS 解析后复核；`llm/images`、`websearch`、`mcp/oauth` 均接入 `netguard` 拨号/校验，其中 `netguard.IsLoopbackHost` 当前供 `market` 与 `ota` 单源复用），解包与本地文件读取严格防路径穿越与软链逃逸。`internal/core/agent/risk_approval_flow.go` 审批钩子返回错误时保守降级为 `ToolApproveAsk`（人工确认），禁止静默放行。

## 检查点

- 新增持久化写盘全部经 `atomicfile` / `jsonstore`，新增 SQLite 连接经 `sqlitedb`，未引入裸 `os.WriteFile` / `os.Rename` / `sqlite.Open` / 散落 `PRAGMA`。
- 新增结构体无 `Foo/FooFunc`、`Foo/FooFor` 双轨字段，无遗留 `*_legacy*.go` 文件或兼容符号。
- 新增后台协程均有明确退出路径，无静默吞错或裸 `time.Sleep` 轮询。
- 校验命令：`make check-backend-contracts`、`make race-changed`。

## 事实来源

- `scripts/ci/check-backend-contracts.sh`、`scripts/ci/lib/run_ast_checker.sh`
- `internal/infra/storage/{actor,applog,atomicfile,jsonstore,prefs,sqlitedb,vault}`
- `internal/core/session/`、`internal/infra/netguard/`
- `docs/features/backend-data-and-pure-mygo10-architecture.md`
- 相关 rule：[`architecture-layout.md`](./architecture-layout.md)、[`app-concurrency.md`](./app-concurrency.md)、[`../comments.md`](../comments.md)
