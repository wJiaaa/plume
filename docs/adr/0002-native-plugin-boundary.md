# ADR-0002：原生插件化微内核与双模块边界

- 状态：已采纳（Wave 1 落地）
- 关联决策：承接并保留 [ADR-0001（分层目录结构与依赖边界）](0001-directory-layout.md) 的既有历史，仅就对外契约子模块与外部原生插件边界作窄例外补充。
- 适用范围：Plume 原生桌面端（`module plume`）与对外纯标准库契约子模块（`module github.com/wJiaaa/plume/pkg`）

> **修订说明**：本文中涉及 v1 协议、`ui-v1.schema.json` 与 v1 签名域（`plume.plugin.manifest.v1\x00`）的条款已由 [ADR-0006](0006-plugin-v2-architecture.md)（`docs/adr/0006-plugin-v2-architecture.md`）全面升级为 v2 取代，仅保留进程边界与最小权限原则。

## 背景

ADR-0001 确定了 Plume 的单应用根入口（`module plume`）、单进程架构与单向分层目录结构。随着原生插件生态与闭源外部插件需求的引入，需要解决两个核心工程问题：

1. **外部独立仓库可消费性**：根 `go.mod` 为 `module plume` 且锁定 MyGo v1.0.0-beta.4 与 Satin 动效依赖，外部插件仓无法直接 `go get` 根模块，也不应被迫引入任何桌面/图形依赖或源码。
2. **故障、来源与权限边界**：外部原生插件必须以独立可执行文件运行（不采用 `.so`/DLL、Go `plugin.Open`、嵌入 JS 引擎或可注入窗口的第三方渲染代码），且必须严格区分**进程隔离**、**签名验真**与**能力授权**三道防线。

## 定型决策

### 1. 对 ADR-0001 的窄例外：双模块与进程边界

- **仅公开契约子模块独立**：新增 `pkg/go.mod`（`module github.com/wJiaaa/plume/pkg`，`go 1.22.0`），纯 Go 标准库，禁止 `tool`、`require`、`replace` 与 `cgo`。包含三个公共包：`pluginapi`、`uischema`、`pluginsdk`（v1 路径不带 `/v1`）。
- **应用根模块与既有 import 保持不变**：根 `go.mod` 维持 `module plume`、Go 1.27.4 与全部既有锁定依赖，仅新增 `require github.com/wJiaaa/plume/pkg v1.0.0` 与 `replace github.com/wJiaaa/plume/pkg => ./pkg`。所有门禁均以 `GOWORK=off` 运行，不提交 `go.work`。
- **仅外部插件分进程，本体与内置不拆**：内置插件与外部插件在 `internal/pluginhost/` 共用同一注册表、命名空间、schema 校验与路由，仅在执行适配器处分叉。
- **商业仓隔离**：主仓仅持有协议、宿主、公共测试夹具（`internal/pluginhost/testdata/external`，独立 `example.invalid/plume-fixture` 模块），不引入任何私仓源码、发行私钥或授权凭据。

### 2. 两道安全边界不可混淆（Wave 1 生产红线）

- **进程隔离 ≠ 权限隔离**：子进程仅隔离崩溃，不隔离同 UID 用户权限。`SandboxLauncher.Launch(ctx, VerifiedImage, LaunchPolicy)` 是启动外部二进制的唯一入口；**没有满足策略的 OS 隔离后端，生产装配一律注入拒绝型 `DenySandboxLauncher`，在第一条指令前返回 `isolation_unavailable`、零 PID**，绝不以普通 `exec.Command` 作为临时降级。
- **Ed25519 签名 ≠ 能力授权**：`manifest.sig`（签名域 `plume.plugin.manifest.v1\x00` + manifest 精确原始 UTF-8 字节）与启动前不可变私有 staging 的逐字节 SHA-256 仅证明来源与完整性。所有特权能力（`workspace.read`、`workspace.write`、`process.exec`、`approval.request`）在 Wave 1 均由宿主无条件返回 `permission_denied`，插件无权自报审批或权限。
- **开发未签开关隔离**：仅在显式 `-tags plumeplugindev` 且 `PLUME_ALLOW_UNSIGNED_PLUGINS=1` 时生效；常规构建不编入该分支；空 keyring 一律拒绝；坏签在任何模式下均绝不当作未签放行。

### 3. 声明式 UI 与按帧合批

- 外部插件只能通过 `ui.publish` 通知推送符合 `pkg/uischema`（`ui-v1.schema.json`）的四种受限表面（`card`、`panel`、`form`、`settings`），禁止 HTML/Markdown 可执行内容、CSS、脚本、远程 URL 或原生绘图句柄。
- `internal/pluginhost/ui_batch.go` 在后台以最高 60Hz（16⅔ms）、每窗口单 pending ticket、每插件 ≤ 8 文档、总待投递字节 ≤ 1 MiB 合并快照，仅在消费回调完成后再释放 ticket；渲染、滚动、hover 与流式消息追加只读最近不可变快照，绝不查进程或等待 RPC。
- `internal/pluginruntime/plugins.go` 负责私有装配与 `Window.Update` 桥接，严禁将 `*pluginhost.Host` 传入 `internal/ui/*`；`internal/ui/pluginsurface` 仅消费 `pkg/uischema` 不可变值与纯值动作回调。

### 4. 双模块生产依赖矩阵（由 CI 门禁强制）

| 引用方 | 允许引用的本项目/契约包 | 硬边界 |
| --- | --- | --- |
| `plume`（根 `main` 与桌面 UI） | `internal/{agent,assets,gitutil,llm,magpie,pluginruntime,prefs,project,session,tools,workspace}`、`internal/ui/{theme,pluginsurface}` | 禁止反向依赖根包；不直引 `internal/pluginhost` 或 `P/pluginsdk` |
| `plume/internal/pluginruntime` | `internal/pluginhost`、`internal/ui/pluginsurface`、`P/pluginapi`、`P/uischema` | 禁止引用 `P/pluginsdk` |
| `plume/internal/ui/pluginsurface` | `internal/ui/theme`、`P/uischema` | 严禁引用 `pluginhost` / `pluginsdk` / `pluginruntime` |
| `plume/internal/ui/theme` | 无 | 零项目内依赖，统一收口色板、Oklab 插值与过渡安全门面；严禁引用 `pluginhost` / `pluginsdk` |
| `plume/internal/{assets,prefs,llm,magpie,project,gitutil,workspace}` | 无 | 保持零项目内依赖、零 GUI/动效库依赖 |
| `plume/internal/sandbox` | `internal/workspace` | 零 GUI/动效库依赖 |
| `plume/internal/agent` / `tools` / `session` | `agent → llm,session,workspace`；`tools → agent,llm,sandbox,workspace`；`session → llm` | W1 不增加 `agent → pluginhost`；仅 `session` 允许 `mygo/plugins/sqlite` |
| `plume/internal/pluginhost` | `P/pluginapi`、`P/uischema` + 标准库 | 禁止 `desktop`、`agent`、`session`、`magpie`、`ui/*`、`P/pluginsdk` 及任何图形/cgo 库 |
| `P/pluginapi`、`P/uischema` | 仅标准库 | 彼此零依赖、零 cgo |
| `P/pluginsdk` | `P/pluginapi`、`P/uischema` + 标准库 | 零桌面/图形/应用依赖、零 cgo |

注：`P = github.com/wJiaaa/plume/pkg`。

## 验证门禁与后续放行

- `bash scripts/ci/check-imports.sh`：双根 `GOWORK=off go list -json ./...`、传递纯标准库核查、外部夹具纯净校验与 `-tags=e2e` 隔离校验。
- `bash scripts/ci/check-theme-transitions.sh`：校验除 `internal/ui/theme/` 之外的全部 UI 生产代码无裸调 `Element.Transition(...)` / `Element.Cache()` / `Element.AnimateColor(...)` 与无 `p.dark` 硬切分支。
- `bash scripts/ci/check-plugin-sdk.sh`：按 Go module proxy 协议在临时 `file://` 代理上冷构建独立外部消费者（空 `GOMODCACHE`、无 `replace`、无 `go.work`），并在仓库外临时副本验证 7 项违禁反例均非零退出。
- **生产放行前置条件**（后续独立里程碑，非 Wave 1 范围）：各目标 OS 沙箱后端（如 Seatbelt / AppContainer / bubblewrap）否定条件与进程树回收实测、正式发布密钥与撤销流程、许可证确认及公网子目录 tag `pkg/v1.0.0` 发布复验。
