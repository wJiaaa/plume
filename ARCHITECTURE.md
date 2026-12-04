# Plume 架构（mygo 原生原子化重构）

Plume 正在从 Electron 加网页界面改写成 mygo（github.com/egoist/mygo）原生界面：界面由 mygo 在 GPU 上绘制，整个应用是一个 Go 程序。旧实现在 `main` 分支，旧的架构说明是 `git show main:ARCHITECTURE.md`。

全仓原子化分层架构与硬红线决策见 [docs/adr/0005-atomic-modular-architecture.md](docs/adr/0005-atomic-modular-architecture.md)，原生插件微内核与独立纯标准库契约子模块的窄例外边界见 [docs/adr/0002-native-plugin-boundary.md](docs/adr/0002-native-plugin-boundary.md) 与 [docs/plugins/v1.md](docs/plugins/v1.md)。

## 定下来的事

| 问题 | 旧实现 | 现在 |
| --- | --- | --- |
| 进程 | 渲染、agent、主进程三个进程，经 `@plume/rpc` 通信；拆开主要是为了隔离同进程跑的 JS 插件 | 单进程主体：一轮对话与内置工具循环在 goroutine 里跑，结果与审批经 `Window.Update` 回到主线程；外部第三方插件以独立可执行文件分进程运行 |
| 插件 | 插件是 JS：逻辑入口跑在 agent 进程、界面入口跑在 React 渲染进程，内置插件也走这套公开接口 | 内置编程工具与钩子经 `internal/core/agent` 的 `Tool`/`Hook`/`Registry` 接口编入程序；原生外部插件采用独立纯标准库契约子模块 `pkg/`（`pluginapi`/`uischema`/`pluginsdk`）+ 内部统一宿主 `internal/plugin/host/` + 双向 LF-JSON stdio 线协议 + 60Hz 声明式 UI 合批投影；无 OS 隔离后端时生产默认拒绝启动任何外部二进制 |
| 数据 | `~/.plume`：`sessions/sessions.db`、`settings.json`、`credentials.json` 加 `vault.key` | 单独的 `~/.plume-mygo`，不读写 `~/.plume`，见下面的「数据目录」 |
| 模型配置 | 在 Plume 设置里填服务商和 key，或经 plume.magpie 插件从 Magpie 拿 | 支持 Magpie 自动热同步与内置多服务商（Anthropic / OpenAI / Gemini / ChatGPT OAuth / 自定义端点）管理 |
| 动效 | `motion.css` 和组件里各自的 CSS 过渡 | 曲线、时长和过渡预设统一用 `github.com/kittors/satin-mygo/motion` 与 `internal/ui/tokens/theme`，不另定一套 |

## 目录全景（双模块共 89 个生产包：根 `main` + 85 个 `internal/` 原子包 + 3 个 `pkg/` 契约包）

> 硬性工程红线（零豁免）：根目录仅 2 个 `.go` 文件；`internal/` 仅 5 个顶层大域；全仓任意代码目录直接子目录扇出 **≤ 7**；全仓任意 Go 包手写生产 `.go` 文件数 **≤ 12**；所有手写生产 `.go` 文件 **≤ 400 行**。

| 位置 | 层级 | 职责与核心子包 |
| :--- | :---: | :--- |
| `main.go`、`automation_e2e.go` | L3 入口 | 极薄根目录入口（≤ 30 行，仅调 `shell.Run()`）与唯一 `-tags=e2e` 自动化钩子；`resources/icon.png` 仅留安装包图标源 |
| `pkg/{pluginapi,uischema,pluginsdk}` | L0 契约 | 独立纯标准库 Go 契约子模块（`module github.com/wJiaaa/plume/pkg`，`go 1.22.0`，零第三方依赖与 cgo） |
| `internal/infra/` | L0 底座 | 零业务、零 GUI 基础设施原子层（5 包）：`assets/`（`//go:embed` 视觉资产）、`locales/`（双语词表与生成访问器）、`platform/`（OS 原语）、`storage/{prefs,vault}`（0600 偏好队列与本机加密密钥库） |
| `internal/core/` | L1 领域 | 零 GUI 核心业务领域层（23 包）：`llm/{.,catalog,transfer,anthropic,openai,ops}`、`providers/{.,magpie}`、`workspace/{.,project,sandbox,gitutil,scratch,resources}`、`session/`（SQLite 会话/记录/队列/上下文/费用）、`agent/{.,tools,prompt,guard,delivery,compaction}`、`commands/`（自定义斜杠命令解析、多源发现与参数扩展）、`skinstudio/` |
| `internal/plugin/` | L1/L3 插件 | 原生插件微内核（5 包）：`host/{.,uibatch,trust,transport}`（纯标准库 + 契约包，Ed25519 验签/staging/线协议/60Hz UI 合批）与 `runtime/`（桌面端生产拒绝型沙箱装配与窗口桥接） |
| `internal/ui/` | L2 UI | 四级原子设计原生 UI 体系（16 包，零 `*app`、零业务依赖）：`tokens/{theme,icons,codetheme}` → `atoms/{layout,action,feedback,display}` → `molecules/{form,table,overlay}` → `engines/{thinking,pluginsurface,markdown/{.,tail,syntax,spans}}` |
| `internal/app/state/` | L3 状态内核 | 桌面应用共享状态内核与动作契约（5 包）：`state`（共享模型与 `state.Bus` 事件总线）、`state/anim`（Plume 动效与流式节奏）、`state/environment`（会话右上角环境卡片模型与独立视图）、`state/kit`（跨域通用 UI 组装、滚屏锁、命令辅助与本机编辑器探测）、`state/prefs`（偏好持久化与外观派生） |
| `internal/app/panel/` | L3 右侧面板 | 6 个原子包：`terminal`、`files`、`preview`、`git`、`skinstudio`（5 个叶子面板彼此零横向耦合）与 `frame`（单向组合 5 个子面板的多标签外壳） |
| `internal/app/settings/` | L3 设置中心 | 8 个原子包：`providers`、`appearance`、`storage`、`commands` → `catalog` → `models` → `dialog/{.,personalization}`（严格无环单向组合） |
| `internal/app/desktop/` | L3 桌面宿主 | 5 个原子包：`bridge`（菜单栏/托盘/深链/拖放/防休眠）、`media`（附件与缩略图缓存）、`updater`（应用更新）、`overlays`（命令面板/灯箱/环境卡片宿主/Toast/全局浮层编排）、`windows`（独立会话窗/面板窗与多窗同步） |
| `internal/app/sidebar/` | L3 侧栏工作区 | 3 个原子包：`sessions`（分组/菜单/悬停卡片/费用统计） → `projects`（项目与多源目录/工作区条） → `rail`（主活动栏与侧栏外壳） |
| `internal/app/chat/` | L3 对话引擎 | 7 个原子包（5 层无环 DAG）：`filelink`, `modelmenu` → `markdown` → `tools` → `running` → `composer` → `transcript` |
| `internal/app/shell/` | L3 应用主壳 | 极薄装配与主循环层（2 包，`shell` 12 文件 + `shell/turnhost` 2 文件）：`app.go`、`run.go`、`bus_wire.go`、`app_{actions,export,lifecycle,queue,runtime,session,shortcuts,turn,view}.go` 与 `turnhost/{callbacks,compact}.go` |
| `scripts/ci/`、`.github/workflows/ci.yml` | 工程治理 | 统一双模块 10 步 CI 门禁（依赖白名单、主题过渡 4 红线、MyGo 7 项防坑、单文件 400 行、ADR-0005 原子目录与扇出/单包门禁、离线 SDK 冷构建与 12 项仓库外反例） |

## 严格单向无环依赖边界（由 `scripts/ci/check-imports.sh` 机械强制）

```text
L3 入口与主壳装配：
plume (main.go + automation_e2e.go)
  └──→ internal/app/shell (12 生产文件；唯一全仓装配点，严禁直引 plugin/host 或 pkg/pluginsdk)
        ├──→ internal/app/{panel,settings,desktop,sidebar,chat}/*
        │         (五大垂直业务域彼此零横向 import，跨大域联动统一经 state.Bus)
        ├──→ internal/app/state/{.,anim,environment,kit,prefs}
        ├──→ internal/plugin/runtime ──→ internal/plugin/host/{.,transport,trust,uibatch} ──→ P/{pluginapi,uischema}
        │         └──→ internal/ui/engines/pluginsurface ──→ L2 atoms/molecules/tokens, P/uischema
        ├──→ L2 UI 四级原子体系 (零 *app、零业务依赖，严格 tokens < atoms < molecules < engines)：
        │         tokens/{theme,icons,codetheme}
        │         atoms/{layout,action,feedback,display}
        │         molecules/{form,table,overlay}
        │         engines/{thinking,pluginsurface,markdown/{.,tail,syntax,spans}}
        ├──→ L1 核心领域层 (全部零 GUI 依赖)：
        │         core/{llm/*,providers/*,workspace/*,session,agent/*,commands,skinstudio}
        └──→ L0 基础设施与契约底座 (零业务、零 GUI)：
                  infra/{assets,locales,platform,storage/{prefs,vault}}
                  P (github.com/wJiaaa/plume/pkg: pluginapi, uischema, pluginsdk — 纯标准库零 cgo)
```

- 任何包不得反向引用根 `plume`；除根 `main.go` 外，任何包不得反向引用 `internal/app/shell`；应用层严禁直引 `internal/plugin/host` 或 `pkg/pluginsdk`。
- `internal/infra/**`、`internal/core/**`、`internal/plugin/host/**` 严禁依赖 `mygo/ui`、`mygo/markdown`、`mygo/shader` 或 `satin-mygo`（仅 `core/session` 允许 `mygo/plugins/sqlite`、`infra/locales` 允许 `mygo/i18n`）。
- `internal/ui/**` 严格单向递增（`tokens → atoms → molecules → engines`），与 `internal/plugin/host` 和 `pkg/pluginsdk` 编译期隔离。

## 现在能做什么

- 界面外壳采用 48px 固定活动栏与合体圆角卡片（侧栏、对话区、右侧面板、按需投影的声明式插件停靠区），窄窗口下侧栏自动转为浮层抽屉。右侧面板支持多标签原生终端、虚拟化项目文件树与搜索、代码/Markdown/图片/视频/音频/PDF 预览、虚拟化 Git 分栏/统一 Diff 与提交图谱，以及 AI 换肤工坊，均支持按会话持久化并在独立窗口中弹出与收回。
- 编程 Agent 主循环提供 `read`/`write`/`edit`/`ls`/`glob`/`grep`/`bash`/`recall` 8 个内置工具，支持 200 步自愈、Prompt 与工具表首轮冻结、步骤边界插话（Steer）与 90% 自动/手动上下文压缩，配合 `internal/core/workspace`（多源目录边界、符号链接防逃逸、密钥与 `~/.plume-mygo` 保护）与 `internal/core/workspace/sandbox`（macOS Seatbelt 只读/工作区写沙箱与拒绝后人工提权）。
- 原生插件微内核 Wave 1 提供独立纯标准库契约子模块 `pkg/`、Ed25519 验签与不可变私有 staging、`internal/plugin/host/` 统一宿主与 60Hz 按帧 UI 合批、`internal/plugin/runtime/` 生产默认拒绝型装配及 `internal/ui/engines/pluginsurface/` 四种声明式表面投影。
- **数据目录**：`~/.plume-mygo`（可用 `PLUME_MYGO_HOME` 覆盖），不读写旧 Plume 的 `~/.plume`。

## 验证

- 统一双模块 CI 入口：`make check`（即 `bash scripts/ci/check.sh`，依次覆盖 `gofmt`、双模块 `go vet`、全深度 `mygo vet`、`mygo i18n check`、`check-imports.sh`、`check-theme-transitions.sh`、`check-mygo-pitfalls.sh`、`check-file-size.sh`、`check-package-layout.sh`、`check-plugin-sdk.sh`、双模块全量无头单测与全包 Windows 交叉编译校验）。
- 竞态与极速门禁：`make race`、`make check-fast`、`make merge-parity`、`make snapshots`、`make build`。
