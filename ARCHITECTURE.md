# Plume 架构（mygo 重写）

Plume 正在从 Electron 加网页界面改写成 mygo（github.com/egoist/mygo）原生界面：界面由 mygo 在 GPU 上绘制，整个应用是一个 Go 程序。旧实现在 `main` 分支，旧的架构说明是 `git show main:ARCHITECTURE.md`。

## 定下来的事

| 问题 | 旧实现 | 现在 |
| --- | --- | --- |
| 进程 | 渲染、agent、主进程三个进程，经 `@plume/rpc` 通信；拆开主要是为了隔离同进程跑的 JS 插件 | 单进程。一轮对话与工具循环在 goroutine 里跑，结果与审批经 `Window.Update` 回到主线程 |
| 插件 | 插件是 JS：逻辑入口跑在 agent 进程、界面入口跑在 React 渲染进程，内置插件也走这套公开接口 | 内置插件改成 Go 包编进程序，通过 `internal/agent` 的「`Tool` + `Hook` + `Registry`」内部接口解耦注册，按以后能对外开放来设计；第三方插件怎么跑（子进程还是嵌入 JS 运行时）以后再定 |
| 数据 | `~/.plume`：`sessions/sessions.db`、`settings.json`、`credentials.json` 加 `vault.key` | 单独的 `~/.plume-mygo`，不读写 `~/.plume`，见下面的「数据目录」 |
| 模型配置 | 在 Plume 设置里填服务商和 key，或经 plume.magpie 插件从 Magpie 拿 | 只从 Magpie 拿，见下面的「模型配置」 |
| 动效 | `motion.css` 和组件里各自的 CSS 过渡 | 曲线、时长和过渡预设统一用 `github.com/kittors/satin-mygo/motion`，不另定一套，见下面的「动效」 |

## 目录

| 位置 | 职责 | 对应旧实现 |
| --- | --- | --- |
| `main.go`、`desktop.go`、`updater.go` | 数据目录、单实例锁、原生应用菜单栏、系统托盘（含动态「最近会话」子菜单、「检查更新…」「开机时启动」）、`plume://` 深链、文件拖放、系统通知、防休眠、`mygo.Updater` 自动更新与定时检查、开窗口、载入 `projects.json` 与监听 `credentials.json` | `apps/desktop/src/main` |
| `app.go`、`windows.go` | 界面状态：会话与项目列表、消息与工具调用配对、按会话草稿、队列与编辑/撤回/分叉、顶行标题菜单、全局快捷键、审批队列调度、按会话保存/恢复面板标签页，以及基于 `mygo.NewWindow` 的会话独立窗口与面板独立窗口 | `apps/desktop/src/renderer` |
| `preferences.go` | 界面与运行偏好（主题、强调色、对比度、字号、对话宽度、代码主题/字号、运行指示、减少动效、思考档位、是否显示思考过程、权限模式、默认选中项目、项目排序方式、Diff 分栏/换行、智能标题、重试策略、通知与防休眠、毛玻璃、模型收藏、侧栏/面板宽与折叠状态、按会话可恢复面板配置、自动检查更新频率），存成 `preferences.json` | `settings.json` 与 `appearance.json` |
| `projects_ui.go` | 项目与多源目录 UI：添加/移除项目、管理多源目录弹窗、项目与项目内会话拖拽重排、侧栏项目操作菜单、输入框托盘顶部工作区条（项目切换、Git 分支切换与未提交改动计数）、`.plume/config.json` 收紧状态加载 | `projects.ts`、`ProjectMenu.tsx`、`ProjectPicker.tsx`、`plume.git` composer |
| `sidebar.go`、`sidebar_session.go` | 左侧 48px 活动栏（含新版本更新指示点）、顶行后退/前进/侧栏开关、可调宽与窄窗抽屉侧栏（置顶 / 项目分组 / 聊天分组）、项目与项目内会话手动拖拽排序、`forkedFrom`/`spawnedFrom` 父子折叠嵌套、状态点、悬停操作、右键菜单（含新窗口打开、移到项目与导出）、重命名/删除确认 | `Rail.tsx`、`window-controls.tsx`、`Sidebar.tsx`、`sidebar/*` |
| `panel.go` | 顶行右上角面板开关、多类型标签条（终端 / 项目文件 / 文件预览 / Git，支持弹出到独立窗口并收回与重启恢复）、可调宽右侧边面板、原生终端（`plugins/terminal`，默认绑定当前项目工作目录）与代码块「在终端运行」 | `PanelArea.tsx`、`plume.terminal` |
| `panel_files.go` | 「项目文件」树面板（MyGo `ui.TreeBase` 懒加载、多源目录、过滤搜索、新建文件与 `mygo.WatchFiles` 实时监听）与「文件预览」面板（MyGo `ui/editor` 只读高亮+查找、`internal/markdown` 渲染/源码切换、`ui.Image` 图片与 macOS PDF 首页预览） | `plume.files`、`plume.preview` |
| `panel_git.go` | 「Git」面板：分支状态、暂存/未暂存改动列表、暂存/取消暂存/放弃确认/提交，以及基于 MyGo `editor.DiffView` 的原生统一/分栏语法高亮 Diff | `plume.git` |
| `welcome.go`、`chat.go`、`chat_markdown.go`、`chat_tools.go`、`composer_autocomplete.go`、`attachments.go` | 对话区：欢迎页、消息流、思考块折叠、可折叠工具组卡片（内嵌 `editor.DiffView`）、排队式审批卡（含 Diff 预览与风险说明）、三档权限选择器与完全访问确认框、重试行、继续/重试、编辑/撤回/分叉/引用、问题导航、Markdown 与多主题代码块、输入框（`@` 文件与历史会话引用、`/` 命令含 `/clear` 与本地自定义命令展开、`$` 技能补全、排队条、工作区条、附件、引文、历史翻阅、上下文圆环、思考档位） | `Welcome.tsx`、`Transcript.tsx`、`Composer.tsx`、`ToolGroup`、`ApprovalCard` |
| `popover.go` | 全应用共用的锚点浮层组件：基于 MyGo `AttachTo` 按真实尺寸单帧贴边、四档标准宽度、自动翻边与列边界约束、固定 `header / aside / footer` + 滚动正文槽位与自适应方向动效 | `packages/client/ui/src/overlay/Popover.tsx` |
| `overlays.go` | 全局浮层：MyGo 原生 `ToastViewportBase` 提示条、Cmd+K 命令面板（含项目/面板直达）、通知铃菜单、上下文用量弹层、思考档位菜单、撤回/清空归档确认框 | 命令面板、通知菜单、提示条与弹层 |
| `model_menu.go`、`model_brands.go` | 输入框和设置共用的模型菜单、厂商图标 | 模型菜单 |
| `settings.go` | 设置弹窗：外观、常规（含界面语言切换、默认权限模式、思考档位、显示思考过程、智能标题、重试、通知、防休眠）、模型、存储、已归档的聊天、关于 | `SettingsDialog.tsx`、`ArchivedSettings.tsx` |
| `theme.go`、`motion.go` | 色板、图标；satin 没有的几样动效：扫光、呼吸点、思考球、滚动长名字、分段器 | `packages/client/styles`、`motion.css` |
| `internal/locales` | MyGo 原生多语言目录（`mygo.json` 配 `source: "zh-Hans"`，含 `zh-Hans.json`、`en.json` 与 `go tool mygo generate` 生成的 `catalog_gen.go`，自动链接 `mygo/locales/zh-Hans`） | `packages/client/ui/src/i18n` |
| `internal/markdown` | 本地 fork 自 `mygo/ui/markdown` 的渲染层（继续复用上游 `mygo/ui/markdown/parser`），支持自主定制 Markdown 样式（正文/标题字距、嵌套列表标记与表内行内渲染）、平滑流式淡入（线性 100 级量化、`Phrase` 句感合并、`Rush` 收尾提速、`Stream→View` 尾字淡入、代码块逐段淡入与 60KB 高亮上限） | `apps/desktop/src/renderer/markdown` |
| `internal/project` | 项目注册表（`projects.json`）、多源目录增删/主目录切换、`<cwd>/.plume/config.json` 权限只收紧不放宽与违规键告警 | `packages/core/projects`、`project-config` |
| `internal/workspace` | 工作区读写边界（主目录 + 额外源目录）、符号链接穿透解析、密钥文件拦截（`.env`/`.ssh`/`id_rsa` 等）与 `~/.plume-mygo` 数据目录强制保护 | `packages/core/workspace` |
| `internal/sandbox` | 命令沙箱策略（`read-only` / `workspace-write` / `full-access`）与 macOS Seatbelt（`sandbox-exec`）封装、fail-closed 探针与权限拦截识别 | `packages/core/sandbox` |
| `internal/gitutil` | 本地 `git` 封装：分支与工作区状态检测、暂存/未暂存双侧文本 Diff 提取、暂存/取消暂存/放弃/提交 | `plume.git` 后端 |
| `internal/magpie` | 写 Magpie 用的 Agent 插件文件夹，读 Magpie 写进来的网关和模型 | plume.magpie 插件 |
| `internal/llm` | 调模型：中立消息类型（正文、思考块、图片、`tool_use` / `tool_result` 与计时/Diff 元数据）、历史清洗与工具配对（`SanitizeHistory`）、Anthropic Messages 流式工具调用与退避自动重试 | `packages/core/llm` |
| `internal/agent` | 多步 Agent 循环（相邻只读工具并发、写入/命令串行）、内部 `Tool`/`Hook`/`Registry` 骨架、系统提示词组装、三档权限与高风险命令规则（`AssessCommand`）、续写与智能标题生成 | `packages/core/agent`、`packages/core/loop`、`builtin/approval`、`builtin/prompt` |
| `internal/tools` | 内置编程工具包（`read` / `write` / `edit` / `ls` / `glob` / `grep` / `bash`），接入工作区边界、权限审批、Diff 元数据与 macOS Seatbelt 沙箱提权 | `packages/builtin/tools` |
| `internal/session` | 会话库：SQLite（`sessions` 含 `project_id`/`cwd`、`records`、`queue`），支持项目归属与移动、增量更新、截断、分叉、队列持久化、存储统计清理、Markdown / SQLite 导出 | `packages/core/agent/src/session-db.ts` |

依赖方向：`main → agent、tools、project、workspace、gitutil、magpie、session、llm`，`tools → agent、workspace、sandbox、llm`，`agent → llm、session、workspace`，`session → llm`。

## 现在能做什么

界面外壳采用 48px 固定活动栏与合体圆角卡片（侧栏、对话区、右侧面板），窄窗口下侧栏自动转为浮层抽屉。右侧面板现已支持多类型标签页：多标签原生终端（`plugins/terminal`，默认绑定项目工作目录，`⌃\``）、项目文件树（`ui.TreeBase` + `mygo.WatchFiles`，`⌘P`）、文件预览（`ui/editor` 只读代码高亮+查找、`internal/markdown`、`ui.Image` 与 PDF 首页预览，`⌥⌘P`）和 Git 面板（`editor.DiffView` 统一/分栏 Diff、暂存、放弃与提交，`⇧⌘G`）。侧栏按「置顶」「项目（多源目录）」「聊天」三段分组，支持项目增删、多源目录管理与会话跨项目移动；输入框外层灰色托盘顶部展示项目切换签、Git 分支切换签与右侧未提交增删行数统计。

编程 Agent 主循环已就位：`internal/llm` 支持完整 `tool_use`/`tool_result` 流式协议与历史清洗；`internal/agent` 提供多步循环和可扩展 Go `Tool`/`Hook`/`Registry` 接口；`internal/tools` 提供 `read`/`write`/`edit`/`ls`/`glob`/`grep`/`bash` 7 个内置工具，配合 `internal/workspace`（边界、符号链接防逃逸、密钥与 `~/.plume-mygo` 保护）与 `internal/sandbox`（macOS Seatbelt 只读/工作区写沙箱与拒绝后人工提权）。对话区以可折叠工具组卡片展示执行过程（`edit`/`write` 内嵌 `editor.DiffView`），需要确认的操作在输入框上方排队展示审批卡（带实时 Diff 与风险说明），左下角与设置页均可切换「请求批准 / 帮我批准 / 完全访问」三档权限并受项目 `.plume/config.json` 收紧约束。

- **数据目录**是 `~/.plume-mygo`（设了 `PLUME_MYGO_HOME` 就用它，验证时指向临时目录），不读写旧 Plume 的 `~/.plume`。里面有 `sessions/sessions.db`、`session-media/`、`preferences.json`、`projects.json`、`magpie/`。
- **模型配置**只从 Magpie 拿：启动时在 `magpie/plume-mygo/` 写 Agent 插件文件夹，每秒检查 `magpie/credentials.json` 变更并热更新网关和模型列表。
- **动效**优先使用 `satin-mygo/motion` 预设，Plume 特有动效放在 `motion.go`；动画帧只重绘、不重跑视图，定时刷新通过 `c.After` 按需触发。
- **还没搬的功能**：上下文自动压缩、其余内置面板与工具（任务清单、调用轨迹、网页抓取/搜索、计划模式）、多会话协作（子 Agent / 侧边聊天 / 定时任务）、MCP 与第三方插件体系。

## 验证

- `go tool mygo i18n check`、`go vet ./...`、`go tool mygo vet .`、`CGO_ENABLED=0 go test ./...`、`go test -race ./...`。界面测试用 `ui.Tester`，模型换成假的；可用 `go tool mygo dev -lang en` 或 `-lang en-XA` 预览多语言与伪本地化。
- 在真实窗口里验证：带 `-tags e2e` 构建会引入 mygo 的 Automation 插件（`automation_e2e.go`），设好 `MYGO_AUTOMATION=<socket 路径>` 运行后可用 `mygo-automation` 读界面元素、输入、截图。
- 动效开销：设 `MYGO_FRAME_STATS=all` 运行观察重绘与重排情况。

## 接下来

在当前核心主干之上继续补齐：上下文压缩与长会话管理 → 任务/轨迹/计划等内置扩展（直接复用 `agent.Registry` 钩子与工具接口）→ 多会话协作与 MCP/第三方插件扩展。
