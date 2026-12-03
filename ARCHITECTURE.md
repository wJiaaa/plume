# Plume 架构（mygo 重写）

Plume 正在从 Electron 加网页界面改写成 mygo（github.com/egoist/mygo）原生界面：界面由 mygo 在 GPU 上绘制，整个应用是一个 Go 程序。旧实现在 `main` 分支，旧的架构说明是 `git show main:ARCHITECTURE.md`。

薄根入口、四层分层与目录治理双棘轮决策见 [docs/adr/0004-thin-root-and-layered-governance.md](docs/adr/0004-thin-root-and-layered-governance.md)，原生插件微内核与独立纯标准库契约子模块的窄例外边界见 [docs/adr/0002-native-plugin-boundary.md](docs/adr/0002-native-plugin-boundary.md) 与 [docs/plugins/v1.md](docs/plugins/v1.md)。

## 定下来的事

| 问题 | 旧实现 | 现在 |
| --- | --- | --- |
| 进程 | 渲染、agent、主进程三个进程，经 `@plume/rpc` 通信；拆开主要是为了隔离同进程跑的 JS 插件 | 单进程主体：一轮对话与内置工具循环在 goroutine 里跑，结果与审批经 `Window.Update` 回到主线程；外部第三方插件以独立可执行文件分进程运行 |
| 插件 | 插件是 JS：逻辑入口跑在 agent 进程、界面入口跑在 React 渲染进程，内置插件也走这套公开接口 | 内置编程工具与钩子经 `internal/agent` 的 `Tool`/`Hook`/`Registry` 接口编入程序；原生外部插件采用独立纯标准库契约子模块 `pkg/`（`pluginapi`/`uischema`/`pluginsdk`）+ 内部统一宿主 `internal/pluginhost/` + 双向 LF-JSON stdio 线协议 + 60Hz 声明式 UI 合批投影；无 OS 隔离后端时生产默认拒绝启动任何外部二进制 |
| 数据 | `~/.plume`：`sessions/sessions.db`、`settings.json`、`credentials.json` 加 `vault.key` | 单独的 `~/.plume-mygo`，不读写 `~/.plume`，见下面的「数据目录」 |
| 模型配置 | 在 Plume 设置里填服务商和 key，或经 plume.magpie 插件从 Magpie 拿 | 只从 Magpie 拿，见下面的「模型配置」 |
| 动效 | `motion.css` 和组件里各自的 CSS 过渡 | 曲线、时长和过渡预设统一用 `github.com/kittors/satin-mygo/motion`，不另定一套，见下面的「动效」 |

## 目录

| 位置 | 职责 | 对应旧实现 |
| --- | --- | --- |
| `main.go`、`automation_e2e.go` | 极薄根目录进程入口（≤ 30 行，仅调 `app.Run()`）与唯一 `-tags=e2e` 自动化钩子；`resources/icon.png` 仅留安装包图标源 | `apps/desktop/src/main`（极薄入口） |
| `internal/app/` | 桌面端主壳、窗口生命周期、多视图编排与交互控制器：按领域前缀文件簇组织（`run.go`/`app_*.go`/`desktop_*.go`/`windows*.go`/`updater.go`/`preferences*.go`/`chat_*.go`/`composer_*.go`/`sidebar_*.go`/`panel_*.go`/`projects_*.go`/`settings_*.go`/`overlays_*.go`/`model_*.go`/`skin_studio_*.go`/`theme.go`/`motion*.go`），受 CI 只减不增棘轮基线约束 | `apps/desktop/src/main` + `apps/desktop/src/renderer` |
| `internal/platform/` | 纯 OS 平台适配原语（无 GUI 依赖）：macOS 应用域 `AppleFontSmoothing` 写入与 Windows 注册表环境变量重载（`FreshTerminalEnv`） | 平台适配工具 |
| `internal/assets/` | 纯字节 `//go:embed` 运行期视觉资产：11 份模型厂商 SVG（`brands/*.svg`）、透明去底 Plume M3 标志 `logo.png`、托盘图标 `tray.png`/`tray-template.png` 与欢迎页标识 `welcome-mark.png` | 内嵌静态资产 |
| `internal/prefs/`、`internal/vault/`、`internal/scratch/`、`internal/resources/` | 基础存储与资源底座：`preferences.json` 0600 原子队列写盘、本机加密凭据库（`vault.key` + `secrets.json`）、临时草稿/大文本暂存区（`scratch/`）与媒体资源归档/垃圾回收 | `settings.json`、`vault.key`、媒体与草稿存储 |
| `internal/locales/` | MyGo 原生多语言目录（`mygo.json` 配 `source: "zh-Hans"`，含 `zh-Hans.json`、`en.json` 与 `go tool mygo generate` 生成的 `catalog_gen.go`，自动链接 `mygo/locales/zh-Hans`） | `packages/client/ui/src/i18n` |
| `internal/ui/` | 11 个按品类分录的零业务/零 `*app` 原生 UI 组件与视觉引擎包：`theme/`（色板、Oklab 插值、Design Token、安全过渡门面）、`icons/`（95+ 线形图标）、`thinking/`（9 Mood 单色点阵思考球几何/光栅引擎）、`codetheme/`（19 款浅/深代码高亮主题与 WCAG AA 行内代码对比度引擎）、`layout/`、`action/`、`form/`、`feedback/`、`data/`、`overlay/`、`pluginsurface/`（声明式插件 UI 投影） | `packages/client/styles`、`packages/client/ui`、思考球与代码主题 |
| `internal/markdown/` | 本地 fork 自 `mygo/ui/markdown` 的渲染层（继续复用上游 `mygo/ui/markdown/parser`），含行内代码路径与行号解析（`path_parse.go`）、自主定制样式、平滑流式淡入（线性 100 级量化、`Phrase` 句感合并、`Rush` 收尾提速、`Stream→View` 尾字淡入、代码块逐段淡入与 60KB 高亮上限） | `apps/desktop/src/renderer/markdown` |
| `pkg/` | 独立纯标准库 Go 契约子模块（`module github.com/wJiaaa/plume/pkg`，`go 1.22.0`，零第三方依赖与 cgo）：`pluginapi/`（清单、错误码、线协议、Schema）、`uischema/`（四种声明式 UI 表面与校验）、`pluginsdk/`（外部插件 Go 服务端 SDK） | 插件公开契约与 SDK |
| `internal/pluginhost/` | 统一插件运行时宿主（纯标准库 + `P/pluginapi` + `P/uischema`，无 GUI 依赖）：`discovery.go`、`verify.go`（Ed25519 验签）、`registry*.go`、`process*.go`（staging、隔离边界、心跳/空闲/熔断）、`transport*.go`、`ui_batch.go`；含独立外部二进制夹具 `testdata/external/` | 插件运行时宿主 |
| `internal/pluginruntime/` | 桌面端插件运行时装配层（`plugins.go`）：固定注入生产默认拒绝型 `DenySandboxLauncher`、桥接 60Hz 按帧 UI 合批器至主窗口并负责退出关停清理 | 插件宿主装配层 |
| `internal/project` | 项目注册表（`projects.json`）、多源目录增删/主目录切换、`<cwd>/.plume/config.json` 权限只收紧不放宽与违规键告警 | `packages/core/projects`、`project-config` |
| `internal/workspace` | 工作区读写边界（主目录 + 额外源目录）、符号链接穿透解析、安全文件拷贝/原子覆写备份（`fileops.go`）、密钥文件拦截（`.env`/`.ssh`/`id_rsa` 等）与 `~/.plume-mygo` 数据目录强制保护 | `packages/core/workspace` |
| `internal/sandbox` | 命令沙箱策略（`read-only` / `workspace-write` / `full-access`）与 macOS Seatbelt（`sandbox-exec`）封装、fail-closed 探针与权限拦截识别 | `packages/core/sandbox` |
| `internal/gitutil` | 本地 `git` 封装：分支与工作区状态检测、双侧文本 Diff 提取、暂存/取消暂存/放弃/提交、紧凑目录树折叠与提交历史图谱泳道算法（`tree_layout.go`） | `plume.git` 后端 |
| `internal/magpie` | 写 Magpie 用的 Agent 插件文件夹，读 Magpie 写进来的网关和模型 | plume.magpie 插件 |
| `internal/providers` | 自定义服务商配置与模型目录同步、内置预设、Anthropic/OpenAI/Gemini/Codex OAuth 授权流程与密钥库联动 | 服务商管理与 OAuth |
| `internal/llm` | 调模型：中立消息类型（正文、思考块、图片、`tool_use` / `tool_result` 与计时/Diff 元数据）、历史清洗与工具配对（`SanitizeHistory`）、Anthropic/OpenAI/Gemini/Responses 多协议流式客户端、模型目录与定价匹配、退避自动重试 | `packages/core/llm` |
| `internal/agent` | 多步 Agent 循环（相邻只读工具并发、写入/命令串行）、内部 `Tool`/`Hook`/`Registry` 骨架、系统提示词组装、只读 Shell 命令词法判定（`readonly_shell.go`）、三档权限与高风险命令规则（`AssessCommand`）、续写与智能标题生成 | `packages/core/agent`、`packages/core/loop`、`builtin/approval`、`builtin/prompt` |
| `internal/tools` | 内置编程工具包（`read` / `write` / `edit` / `ls` / `glob` / `grep` / `bash`），接入工作区边界、权限审批、Diff 元数据与 macOS Seatbelt 沙箱提权 | `packages/builtin/tools` |
| `internal/session` | 会话库：SQLite（`sessions` 含 `project_id`/`cwd`、`records`、`queue`），支持项目归属与移动、增量更新、截断、分叉、队列持久化、存储统计清理、Markdown / SQLite 导出 | `packages/core/agent/src/session-db.ts` |
| `internal/skinstudio` | AI 皮肤工作室领域引擎：皮肤方案持久化、流式生成提示词、主题色与自定义覆盖编译及安全校验 | 皮肤工作室引擎 |
| `scripts/ci/`、`.github/workflows/ci.yml` | 统一双模块 10 步 CI 入口（`check.sh`）、开发期极速检查（`check-fast.sh`）、协作合并对齐体检（`check-merge-parity.sh`）及 5 项核心静态门禁（依赖白名单、主题过渡 4 红线、MyGo 7 项防坑、单文件 400 行红线、目录布局双棘轮与离线 SDK 冷构建） | CI 门禁 |

## 四层分层与依赖边界（由 `scripts/ci/check-imports.sh` 与 `check-package-layout.sh` 自动强制）

```text
L3 入口与主壳装配：
plume (根目录极薄 main.go + automation_e2e.go)
  └──→ internal/app (桌面主壳与多视图控制器；受只减不增文件数棘轮约束，严禁直引 pluginhost / pluginsdk)
        ├──→ internal/pluginruntime ──→ internal/pluginhost ──→ P/pluginapi, P/uischema
        │         └──→ internal/ui/pluginsurface ──→ internal/ui/{theme,action,form,data}, P/uischema
        ├──→ L2 纯 UI 与渲染层：
        │         internal/ui/{theme,icons,thinking,codetheme,layout,action,form,feedback,data,overlay,pluginsurface}
        │         internal/markdown   (零业务依赖；含 path_parse.go)
        ├──→ L1 核心领域层（全部零 GUI 依赖）：
        │         internal/tools ──→ internal/{agent,sandbox,workspace,llm,locales}
        │         internal/agent ──→ internal/{llm,session,workspace,locales}
        │         internal/skinstudio ──→ internal/{agent,llm}
        │         internal/providers ──→ internal/{llm,magpie,vault}
        │         internal/session ──→ internal/{llm,locales}   (仅允许 mygo/plugins/sqlite)
        │         internal/sandbox ──→ internal/{workspace,locales}
        │         internal/{llm,magpie,project,gitutil,workspace} ──→ internal/locales
        └──→ L0 基础与平台层（零业务依赖、零 GUI 依赖）：
                  internal/{assets,locales,platform,prefs,vault}
                  internal/scratch ──→ internal/workspace
                  internal/resources ──→ internal/{scratch,workspace}

独立公共契约模块 P (github.com/wJiaaa/plume/pkg，纯标准库、零 cgo)：
  P/pluginsdk ──→ P/pluginapi, P/uischema   (后两者彼此零依赖)
```

- 任何包不得反向引用根 `plume`；除根 `main.go` 外，任何包不得反向引用 `internal/app`；`internal/app` 不直接引用 `internal/pluginhost` 或 `P/pluginsdk`。
- 领域与基础平台包（`agent`、`tools`、`workspace`、`sandbox`、`project`、`gitutil`、`llm`、`providers`、`session`、`skinstudio`、`magpie`、`platform`、`prefs`、`vault`、`scratch`、`resources`、`assets`、`locales`、`pluginhost`）禁止直接引用 `mygo/ui`、`mygo/markdown`、`mygo/shader` 或 `satin-mygo`（`session` 允许 `mygo/plugins/sqlite`、`locales` 允许 `mygo/i18n`）。
- `internal/ui/pluginsurface` 在编译期与 `internal/pluginhost` 和 `P/pluginsdk` 隔离，仅消费不可变 `uischema.Document` 快照与纯值回调。

## 现在能做什么

界面外壳采用 48px 固定活动栏与合体圆角卡片（侧栏、对话区、右侧面板、按需投影的声明式插件停靠区），窄窗口下侧栏自动转为浮层抽屉。右侧面板现已支持多类型标签页：多标签原生终端（`plugins/terminal`，默认绑定项目工作目录，`⌃\``）、项目文件树（虚拟化列表 + `mygo.WatchFiles`，`⌘P`）、文件预览（`ui/editor` 只读代码高亮+查找、`internal/markdown`、`ui.Image` 与 PDF 首页预览，`⌥⌘P`）和 Git 面板（虚拟化变更列表 + `editor.DiffView` 统一/分栏 Diff、暂存、放弃与提交，`⇧⌘G`），支持按会话持久化并在独立窗口中弹出与收回。侧栏按「置顶」「项目（多源目录）」「聊天」三段分组，支持项目创建/拖拽排序、会话父子嵌套与跨项目移动；输入框支持 `@` 文件与会话引用、`/` 命令、`$` 技能异步展开与补全、工作区条、附件、引文、思考档位与排队条，全界面支持中/英文语言切换。

编程 Agent 主循环已就位：`internal/llm` 支持完整 `tool_use`/`tool_result` 流式协议与历史清洗；`internal/agent` 提供多步循环和可扩展 Go `Tool`/`Hook`/`Registry` 接口；`internal/tools` 提供 `read`/`write`/`edit`/`ls`/`glob`/`grep`/`bash` 7 个内置工具，配合 `internal/workspace`（边界、符号链接防逃逸、密钥与 `~/.plume-mygo` 保护）与 `internal/sandbox`（macOS Seatbelt 只读/工作区写沙箱与拒绝后人工提权）。对话区以可折叠工具组卡片展示执行过程（`edit`/`write` 内嵌 `editor.DiffView`），需要确认的操作在输入框上方排队展示审批卡（带实时 Diff 与风险说明），左下角与设置页均可切换「请求批准 / 帮我批准 / 完全访问」三档权限并受项目 `.plume/config.json` 收紧约束。

原生插件微内核 Wave 1 已完整就位：独立纯标准库契约子模块 `pkg/`、Ed25519 验签与不可变私有 staging、`internal/pluginhost/` 统一宿主与 60Hz 按帧 UI 合批、`internal/pluginruntime/` 默认拒绝型装配（无 OS 沙箱后端时零 PID 返回 `isolation_unavailable`）以及 `internal/ui/pluginsurface/` 四种声明式表面投影。

- **数据目录**是 `~/.plume-mygo`（设了 `PLUME_MYGO_HOME` 就用它，验证时指向临时目录），不读写旧 Plume 的 `~/.plume`。里面有 `sessions/sessions.db`、`session-media/`、`preferences.json`、`projects.json`、`magpie/`、`plugins/`。
- **模型配置**只从 Magpie 拿：启动时在 `magpie/plume-mygo/` 写 Agent 插件文件夹，每秒检查 `magpie/credentials.json` 变更并热更新网关和模型列表。
- **动效**优先使用 `satin-mygo/motion` 预设，Plume 特有动效放在 `internal/app/motion.go`；动画帧只重绘、不重跑视图，定时刷新通过 `c.After` 按需触发。
- **还没搬的功能**：上下文自动压缩、其余内置面板与工具（任务清单、调用轨迹、网页抓取/搜索、计划模式）、多会话协作（子 Agent / 侧边聊天 / 定时任务）、MCP，以及生产放行外部插件所需的各平台 OS 沙箱后端与公网 `pkg/v1.0.0` 发布。

## 验证

- 统一双模块 CI 入口：`make check`（即 `bash scripts/ci/check.sh`，由 `.github/workflows/ci.yml` 调用），依次覆盖 `gofmt -l . pkg`、双模块 `GOWORK=off go vet`、`go tool mygo vet .` 与 `./internal/app`、`go tool mygo i18n check`、`check-imports.sh`、`check-theme-transitions.sh`、`check-mygo-pitfalls.sh`、`check-file-size.sh`、`check-package-layout.sh`、`check-plugin-sdk.sh`、双模块 `CGO_ENABLED=0 go test` 以及 `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c` 跨平台测试编译校验。
- 定向竞态与多语言预览：`make race`；可用 `go tool mygo dev -lang en` 或 `-lang en-XA` 预览多语言与伪本地化。
- 构建标签隔离校验：干净 `GOFLAGS=""` 下 `go list -deps .` 不含 `github.com/egoist/mygo/plugins/automation`，`go list -tags=e2e -deps .` 恰含一份。
- 在真实窗口里验证：带 `-tags e2e` 构建会引入 mygo 的 Automation 插件（`automation_e2e.go`，正常构建和发布版不带），设好 `MYGO_AUTOMATION=<socket 路径>` 再运行后可用 `mygo-automation` 读界面元素、输入、截图。
- 动效开销：设 `MYGO_FRAME_STATS=all` 运行观察重绘与重排情况。

## 接下来

在当前核心主干与原生插件微内核 Wave 1 之上继续补齐：上下文压缩与长会话管理 → 任务/轨迹/计划等内置扩展（复用 `agent.Registry` 钩子与工具接口）→ 外部插件生产放行（各平台 OS 沙箱后端、发布密钥与撤销、`pkg/v1.0.0` 子目录 tag）→ 多会话协作与 MCP。
