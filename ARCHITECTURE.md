# Plume 架构（MyGo 原生原子化架构）

Plume 现已全面切换为基于 Go 与 [MyGo](https://github.com/egoist/mygo) 的原生 GPU 渲染桌面架构并成为 `main` 默认基线：整个应用是单进程原生 Go 程序，无 Electron 或内嵌浏览器（原 Electron 实现保留在历史提交 `1f220b04`，如需追溯可执行 `git show 1f220b04:ARCHITECTURE.md`）。

全仓原子化分层架构与硬红线决策见 [docs/adr/0005-atomic-modular-architecture.md](docs/adr/0005-atomic-modular-architecture.md)，插件 v2 架构、Node/Go 双轨、双层 UI 与纯标准库契约子模块边界见 [docs/adr/0002-native-plugin-boundary.md](docs/adr/0002-native-plugin-boundary.md)、[docs/adr/0006-plugin-v2-architecture.md](docs/adr/0006-plugin-v2-architecture.md)、[docs/plugins/v2.md](docs/plugins/v2.md) 与 [docs/features/plugins-and-market.md](docs/features/plugins-and-market.md)。

## 架构关键决策

| 维度 | 旧 Electron 实现 | 现行 MyGo 原生架构 |
| --- | --- | --- |
| 进程模型 | 渲染、Agent、主进程三进程经 `@plume/rpc` 通信 | 单进程主体：Agent 主循环、后台任务、协作调度与文件/网络 I/O 均在 goroutine 执行，结果与审批经 `Window.Update` 回到主线程；外部第三方插件以独立二进制分进程运行于 OS 沙箱内 |
| 插件体系 | JS 插件同时侵入 Agent 与 React 渲染进程 | 三层分离：① **16** 大内置协作/工程/运维/效率插件按纯 L1 领域包（`internal/plugin/builtin/*`）+ L3 UI 适配器（`internal/app/shell/builtin/*`）解耦并支持热启停；② 外部插件采用纯标准库契约子模块 `pkg/` + `internal/plugin/host/` + `internal/plugin/sandbox/`（macOS Seatbelt / Linux `bwrap`+seccomp / Windows AppContainer+Job Object）；③ 生产无 OS 隔离后端时默认拒绝执行外部插件 |
| 数据目录 | `~/.plume` | 独立 `~/.plume-mygo`（支持 `PLUME_MYGO_HOME` 覆盖），隔离 SQLite 会话库、0600 偏好队列、加密 Vault 密钥库、插件目录与 5MiB 轮转日志 |
| 模型配置 | 单独表单或 Magpie 插件 | 统一多服务商管理（Anthropic / OpenAI / Gemini / ChatGPT OAuth / 自定义端点）+ Magpie 双向网关编辑 + 共享 `modelpicker` 选择器 |
| 动效与滚动 | `motion.css` 与浏览器滚动 | 主题/动效统一经 `github.com/kittors/satin-mygo/motion` 与 `internal/ui/tokens/theme` 门面封装（CI 强制防裸调）；全站滚动统一走 `internal/ui/atoms/layout.NativeScroll` 与 `AttachNativeListPhysics`（原生滚动物理 + 独立统一 Overlay 滚动块） |

## 目录全景（双模块共 185 个生产包：根 `plume` + 181 个 `internal/` 原子包 + 3 个 `pkg/` 契约包）

> 硬性工程红线（零豁免）：根目录仅 2 个 `.go` 文件；`internal/` 仅 5 个顶层大域；全仓任意代码目录直接子目录扇出 **≤ 7**；全仓任意 Go 包手写生产 `.go` 文件数 **≤ 12**；所有手写生产 `.go` 文件 **≤ 400 行**。

| 位置 | 层级 | 包数 | 职责与核心子包 |
| :--- | :---: | :---: | :--- |
| `main.go`、`automation_e2e.go` | L3 入口 | 1 | 极薄根目录入口（≤ 30 行，仅调 `shell.Run()`）与唯一 `-tags=e2e` 自动化构建桩；`resources/icon.png` 仅留安装包图标源 |
| `pkg/{pluginapi,uischema,pluginsdk}` | L0 契约 | 3 | 独立纯标准库 Go 契约子模块（`module github.com/wJiaaa/plume/pkg`，`go 1.22.0`，零第三方依赖与 cgo） |
| `internal/infra/` | L0 底座 | 9 | 零业务、零 GUI 基础设施原子层：`assets/`、`doctext/`、`locales/`（2,883 双语词条）、`platform/{.,screencap}`、`redact/`、`storage/{applog,prefs,vault}` |
| `internal/core/` | L1 领域 | 48 | 零 GUI 核心业务领域层：`llm/{.,catalog,transfer,anthropic,openai,ops,images}`（7）、`providers/{.,magpie}`（2）、`workspace/{.,approval,filechanges,gitutil/{.,worktree},project/{.,scripts},resources,sandbox,scratch}`（11）、`session/`（1，Schema v5）、`agent/{.,compaction,delivery,guard,prompt,workflow,tools/{.,ext,runtime},runtime/{bgjobs,diagnostics,hooks,lsp/{.,transport},mcp/{.,content,oauth,store,transport},wakeups,websearch}}`（20）、`commands/{.,market,memory,skills,symbols}`（5）、`skinstudio/{.,background}`（2） |
| `internal/plugin/` | L1/L3 插件 | 25 | 内置与外部原生插件微内核：`builtin/{collab/{review,sessions,sidechat,spawnsession,subagents},documents,ops/{image,nativeui,sessioncards,ssh,usage},scheduled,splitview,vcs/pullrequests/{.,forge},web/{browser,preview}}`（17，零 GUI）、`host/{.,uibatch,trust,transport}`（4，纯标准库 + 契约包）、`sandbox/`（1）、`runtime/`（1，含热重载与生产拒绝型沙箱注入）、`cli/{.,plume-plugin}`（2） |
| `internal/ui/` | L2 UI | 23 | 四级原子设计原生 UI 体系（零 `*app`、零业务依赖）：`tokens/{theme,icons,codetheme}`（3）→ `atoms/{layout,action,feedback,display}`（4）→ `molecules/{form,table,overlay,diffstream,docgrid}`（5）→ `engines/{annotate,backdrop,thinking,pluginsurface,richinput,nativeui,markdown/{.,diagram,tail,syntax,spans}}`（11） |
| `internal/app/state/` | L3 状态内核 | 12 | 共享状态内核与动作契约：`state`（含 `state.Bus` 事件总线与弹出窗原子焦点态）、`anim`、`diagnostics`、`environment/{.,registry}`、`extensions/{.,plugins}`、`kit/{.,modelpicker,pane}`、`prefs`、`workflow` |
| `internal/app/panel/` | L3 右侧面板 | 8 | 6 个零互引叶子面板包（`terminal`、`files`、`preview`（含 Office/SQLite 与 MCP 内存预览）、`git`（含图片 Diff 与行段评论）、`plan`、`skinstudio`（含背景图/磨砂））+ 单向组合外壳 `frame/{.,diagnostics}` |
| `internal/app/settings/` | L3 设置中心 | 13 | 5 组 20 章节设置：`providers`、`appearance`、`storage`、`commands` → `catalog` → `models` → `dialog/{.,hooks,memory,personalization,plugins,scripts,searchindex}`（并经 `SettingsContributor` 委托渲染 Worktree/托管/浏览器/统计页） |
| `internal/app/desktop/` | L3 桌面宿主 | 6 | `annotate`（8 工具看图标注弹窗与回流）、`bridge`（菜单/托盘/深链/拖放/防休眠/失焦通知）、`media`、`updater`、`overlays`、`windows`（独立会话窗与弹出面板窗，含跨窗 `WindowID` 与 `NewWebView` 工厂透传） |
| `internal/app/sidebar/` | L3 侧栏与市场 | 5 | `sessions` → `projects`（含 Worktree 开关与状态签委托）→ `rail`（多独立页主活动栏）+ `extensions/{.,market}` |
| `internal/app/chat/` | L3 对话引擎 | 8 | 无环 DAG：`filelink`、`modelmenu` → `markdown`（含公式/Mermaid/`nativeui` 原生界面块）→ `tools` → `running`（含欢迎页 `welcome_line` 扩展槽）→ `composer`（富高亮/`:followup`/插件按钮槽）→ `transcript/{.,cards}` |
| `internal/app/shell/` | L3 应用主壳 | 23 | 唯一全仓装配点：`shell`（主壳与 `bus_wire.go`）、`turnhost/{.,marketops,sessionops}`、`builtin/{.,childchat,collab/*,ops/*,scheduled,splitview,vcs/*,web/*}`（16 大内置插件 L3 UI 适配器与内嵌子会话窗格） |
| `scripts/ci/`、`.github/workflows/` | 工程治理 | — | 并发 L1/L2/L3 校验脚本、`shell` 多进程分片测试、`race-changed.sh` 定向竞态、12 项仓库外 SDK 反例与全平台签发 Release 工作流 |

## 严格单向无环依赖边界（由 `scripts/ci/check-imports.sh` 机械强制）

```text
L3 入口与主壳装配：
plume (main.go + automation_e2e.go)
  └──→ internal/app/shell (唯一全仓装配点，严禁直引 plugin/host 或 pkg/pluginsdk)
        ├──→ internal/app/shell/{turnhost/{.,marketops,sessionops}, builtin/{.,childchat,collab/*,ops/*,scheduled,splitview,vcs/*,web/*}}
        ├──→ internal/app/{panel,settings,desktop,sidebar,chat}/*
        │         (五大垂直业务域彼此零横向 import，跨大域联动统一经 state.Bus)
        ├──→ internal/app/state/{.,anim,diagnostics,environment/*,extensions/*,kit/*,prefs,workflow}
        ├──→ internal/plugin/runtime ──→ internal/plugin/{host/*,sandbox} ──→ P/{pluginapi,uischema}
        │         └──→ internal/ui/engines/pluginsurface ──→ L2 atoms/molecules/tokens, P/uischema
        ├──→ L2 UI 四级原子体系 (23 包，零 *app、零业务依赖，严格 tokens < atoms < molecules < engines)：
        │         tokens/{theme,icons,codetheme}
        │         atoms/{layout,action,feedback,display}
        │         molecules/{form,table,overlay,diffstream,docgrid}
        │         engines/{annotate,backdrop,thinking,pluginsurface,richinput,nativeui,markdown/{.,diagram,tail,syntax,spans}}
        ├──→ L1 核心领域与内置插件内核 (全部零 GUI 依赖)：
        │         core/{llm/*,providers/*,workspace/*,session,agent/*,commands/*,skinstudio/*}
        │         plugin/builtin/{collab/*,documents,ops/*,scheduled,splitview,vcs/*,web/*}
        └──→ L0 基础设施与契约底座 (零业务、零 GUI)：
                  infra/{assets,doctext,locales,platform/*,redact,storage/{applog,prefs,vault}}
                  P (github.com/wJiaaa/plume/pkg: pluginapi, uischema, pluginsdk — 纯标准库零 cgo)
```

- 任何包不得反向引用根 `plume`；除根 `main.go` 外，任何包不得反向引用 `internal/app/shell`；应用层严禁直引 `internal/plugin/host` 或 `pkg/pluginsdk`。
- `internal/infra/**`、`internal/core/**`、`internal/plugin/builtin/**`、`internal/plugin/host/**`、`internal/plugin/sandbox/**`、`internal/plugin/cli/**` 严禁依赖 `mygo/ui`、`mygo/markdown`、`mygo/shader` 或 `satin-mygo`（仅白名单 SQLite 包允许 `mygo/plugins/sqlite`、`infra/locales` 允许 `mygo/i18n`）。
- `internal/ui/**` 严格单向递增（`tokens → atoms → molecules → engines`），与 `internal/plugin/host` 和 `pkg/pluginsdk` 编译期隔离。

## 核心能力全景

- **多窗格与多窗口工作台**：48px 固定活动栏 + 合体圆角卡片（侧栏、对话主区、双会话分屏、右侧多标签面板、双层插件 UI 槽位），窄窗口自动切换侧栏抽屉与上下堆叠面板；独立会话窗完整复用主窗 `BuildChatPaneFor` / `BuildComposerFor` 与独立 `TranscriptViewport` / `EnvCard`，双分屏隔离焦点与模型/思考档位。
- **Agent 主循环与内置插件生态**：支持 200 步自愈、首轮 Prompt 冻结、步骤边界 Steer 插话、分档 90% 自动/手动上下文压缩、轨迹与请求体去重落库、7 类 `scheme://` 统一只读资源路由、Git/Worktree 全套防 RCE 隔离、文档预览远程图抗 SSRF，以及可热启停内置插件（协作分屏 `subagents`/`side-chat`/`spawn-session`/`sessions`/`review`/`scheduled`/`split-view` + 工程运维与体验 `worktree`/`pull-requests`/`native-ui`/`browser`/`preview`/`ssh`/`usage`/`session-status-cards`/`image`；全局截屏等扩展已迁出至独立插件市场 `plume-plugins`）。
- **扩展生态与发布更新**：插件市场、Skills、MCP（含 OAuth 取消与世代防竞态、`.mcp.json` 变量槽）、Hooks 审批、长期记忆自动整理、LSP 与符号索引；目录热重载、v2 协议、Node/Go 双轨、跨平台硬沙箱与 Steward 代管及 `plume-plugin` CLI；独立更新弹窗支持断点暂停/继续、多语更新日志与签名发布。
- **数据目录**：`~/.plume-mygo`（可用 `PLUME_MYGO_HOME` 覆盖），不读写旧 Electron 版的 `~/.plume`。

## 验证体系

- **L1 日常开发（5–15s）**：`make check-fast`（并行静态门禁 + 全仓 1 次 `mygo vet .` + 冒烟 + 改动子包增量单测）与 `make race-changed`（改动子包定向 `-race`，含 `turnhost` 与 `shell/builtin/*`）。
- **L2 跨大域 / 共享底座（10–30s）**：`make check-fast` + `make test` + `make race-changed`（改 `pkg/` 或 `internal/plugin/` 时补 `make check-sdk`）。
- **L3 合并 / 推送前（25–40s）**：`make check`（阶段 1 全静态门禁并发 + 阶段 2 双模块全量单测、`shell` 多进程分片并发与 Windows 一次性交叉编译）+ `make merge-parity`；大重构补全仓 `make race`、`make snapshots` 与 `GOFLAGS="" make build`。
