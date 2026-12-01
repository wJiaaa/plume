# Plume 架构（mygo 重写）

Plume 正在从 Electron 加网页界面改写成 mygo（github.com/egoist/mygo）原生界面：界面由 mygo 在 GPU 上绘制，整个应用是一个 Go 程序。旧实现在 `main` 分支，旧的架构说明是 `git show main:ARCHITECTURE.md`。

目录结构与依赖边界的定型决策见 [docs/adr/0001-directory-layout.md](docs/adr/0001-directory-layout.md)。

## 定下来的事

| 问题 | 旧实现 | 现在 |
| --- | --- | --- |
| 进程 | 渲染、agent、主进程三个进程，经 `@plume/rpc` 通信；拆开主要是为了隔离同进程跑的 JS 插件 | 单进程。一轮对话在 goroutine 里跑，结果经 `Window.Update` 回到主线程 |
| 插件 | 插件是 JS：逻辑入口跑在 agent 进程、界面入口跑在 React 渲染进程，内置插件也走这套公开接口 | 内置插件改成 Go 包编进程序，保留「钩子 + 工具注册」这套内部接口，按以后能对外开放来设计；第三方插件怎么跑（子进程还是嵌入 JS 运行时）以后再定 |
| 数据 | `~/.plume`：`sessions/sessions.db`、`settings.json`、`credentials.json` 加 `vault.key` | 单独的 `~/.plume-mygo`，不读写 `~/.plume`，见下面的「数据目录」 |
| 模型配置 | 在 Plume 设置里填服务商和 key，或经 plume.magpie 插件从 Magpie 拿 | 只从 Magpie 拿，见下面的「模型配置」 |
| 动效 | `motion.css` 和组件里各自的 CSS 过渡 | 曲线、时长和过渡预设统一用 `github.com/kittors/satin-mygo/motion`，不另定一套，见下面的「动效」 |

## 目录索引

| 位置 | 职责 | 对应旧实现 |
| --- | --- | --- |
| `main.go`、`automation_e2e.go` | 根包薄入口（仅调用 `desktop.Run`）与唯一 `e2e` 构建标签的 automation 空白导入 | 进程入口 |
| `resources/icon.png` | 交给 MyGo 打包器的唯一应用图标源（生成 macOS `AppIcon.icns` 等） | 安装包图标 |
| `internal/desktop/` | 唯一进程装配层：`run.go` 定数据目录、开会话库与主窗口，`gateway.go` 监听 `credentials.json` 并按发起时网关构造当轮模型 | `apps/desktop/src/main` |
| `internal/prefs/` | `store.go` 管 `preferences.json` 编解码、串行 FIFO 写入队列与 0600 临时文件原子替换（零本地包依赖） | `settings.json` 持久化 |
| `internal/assets/` | `embed.go` 内嵌 11 份模型厂商 SVG（`brands/*.svg`）与透明去底品牌标志 `logo.png`（不依赖 UI） | 内嵌视觉资产 |
| `internal/ui/design/` | `theme.go`、`icons.go`、`motion.go`：色板、稳定强调色下标、几何尺寸、通用线形图标与 Plume 自绘动效（零本地包依赖） | `packages/client/styles`、`motion.css` |
| `internal/ui/modelpicker/` | `menu.go`、`brands.go`：输入框与设置共用的模型菜单、搜索、分组、收藏、厂商匹配与图标缓存 | 模型菜单 |
| `internal/ui/sidebar/` | `sidebar.go`：红绿灯旁后退/前进、侧栏开关、可调宽和折叠的通高会话侧栏 | `window-controls.tsx`、`Sidebar.tsx` |
| `internal/ui/chat/` | `pane.go`、`composer.go`、`transcript.go`、`running.go`、`markdown.go`、`state.go`：欢迎页、消息流、回到底部、运行行、输入框与 Markdown/代码块渲染 | `Transcript.tsx`、`composer.css`、`markdown.css` |
| `internal/ui/settings/` | `dialog.go`：设置弹窗（外观、模型、关于三页），通过槽复用共用模型选择器 | `SettingsDialog.tsx` |
| `internal/ui/shell/` | `state.go`、`view.go`、`preferences.go`、`shell_test.go`：主壳状态、布局、导航、偏好归一化、弹层绘制顺序与全套无头集成测试 | `apps/desktop/src/renderer` |
| `internal/magpie/` | 写 Magpie 用的 Agent 插件文件夹，读 Magpie 写进来的网关和模型 | plume.magpie 插件 |
| `internal/llm/` | 调模型：中立的消息类型，Anthropic Messages 协议的流式调用 | `packages/core/llm` |
| `internal/agent/` | 一轮对话：写人的话、带历史调模型、写回复 | `packages/core/agent`、`packages/core/loop` |
| `internal/session/` | 会话库：SQLite，每个会话一行摘要，消息只往后追加 | `packages/core/agent/src/session-db.ts` |
| `scripts/ci/check-imports.sh` | 基于 `go list` 的生产包直接导入白名单门禁脚本 | — |
| `docs/adr/0001-directory-layout.md` | 目录结构、资源消费方与包依赖白名单 ADR | — |

## 分层与依赖规则

界面文件的样式取自 go-motion 验证 demo。生产包保持严格单向分层，由 `scripts/ci/check-imports.sh` 自动强制校验：

```text
main → desktop → ui/shell → ui/{chat, sidebar, settings, modelpicker} → ui/design
                       ├──→ prefs / session / llm / assets (仅解码注入 logo.png)
                       │                                   modelpicker → assets
       desktop → agent → session → llm
                    └──────→ llm
       desktop → prefs / session / llm / magpie
```

- 任何包不得反向引用根 `plume`。
- `internal/ui/design`、`internal/assets`、`internal/prefs` 保持零本地包依赖。
- 领域与基础包（`agent`、`llm`、`session`、`magpie`、`prefs`、`assets`）禁止直接引用 `mygo/ui`、`mygo/markdown`、`mygo/shader` 或 `satin-mygo`（`session` 允许 `mygo/plugins/sqlite`）。
- 全量网关凭据（含 `BaseURL`、`APIKey`）留在 `internal/desktop`，`internal/ui/shell` 只持有只读连接状态、模型清单与窄 `Backend` 操作契约，不引用 `desktop`、`agent` 或 `magpie`。
- `ui/{chat,sidebar,settings}` 互不引用，仅依赖 `ui/design`；输入框和设置的模型选择器触发器均由 `ui/shell` 注入渲染槽。

## 现在能做什么

界面布局是通高侧栏加一整块圆角对话卡片：侧栏直接铺在窗口底色上，红绿灯、后退/前进和侧栏开关在顶行，设置在侧栏底部，标题在卡片顶行；旧 Plume 的活动栏去掉了。其余沿用旧 Plume 的样式：可开合和拖宽的会话侧栏、欢迎页、消息流、运行行、输入框、模型菜单、设置弹窗，浅色和深色。在窗口里发一句话，回复流式显示成 Markdown，能停下，对话写进会话库；侧栏列出所有会话，点开从库里读，能开新对话、后退前进。

- **数据目录**是 `~/.plume-mygo`（设了 `PLUME_MYGO_HOME` 就用它，验证时指向临时目录），不读写旧 Plume 的 `~/.plume`：旧 Plume 还在用那里的库，而旧代码假定一个数据目录只有一个进程在写。里面有 `sessions/sessions.db`、`preferences.json`、`magpie/`。
- **模型配置**只从 Magpie 拿，做法照旧的 plume.magpie 插件：启动时在 `magpie/plume-mygo/` 写一个 Agent 插件文件夹（`package.json`、`plume-mygo.agent.js`），在 Magpie 的「设置 → 插件」添加它，再在 Agent 页给「Plume (mygo)」选模型，Magpie 就把网关地址、key、模型列表和默认模型写进 `magpie/credentials.json`（0600）。Plume 每秒看一眼这个文件，变了就重读，下一轮就用新的网关和模型。默认模型只有 Magpie 那边换了才跟着换，人在 Plume 里选的不会被盖掉。没接 Magpie 时欢迎页和输入框会指到设置的模型页。网关走 Anthropic Messages 协议。Agent 插件的格式没有文档，照旧插件写的。
- **会话库**表名、列名和消息 JSON 的字段名沿用旧库，但只建了 `sessions`、`records` 两张表，也不写 `user_version`，所以还不是旧库的格式。
- **动效**的过渡用 satin-mygo/motion 的预设（悬停变色、弹层、弹窗、折叠、错峰进入、双沿指示器等），Plume 自己的放在 `internal/ui/design/motion.go`。约定动画帧只重绘、不重跑视图：入场和位移用 `AnimatePose`，增删和颜色用 `Transition`，图标切换用 `ContentTransition`；一直在动的东西在 `Draw` 里按 `painter.Now()` 算，装饰性循环用 `AnimationFrameRate` 封顶 60 帧；视图里不调 `c.AnimationFrame()`，要按时刷新的（运行行的计时、复制后的对勾）用 `c.After` 到点只重跑一次。satin-mygo 需要 Go 1.27.4。
- **回复出错或被停下**时，已经收到的部分照样写进会话（和旧实现一样）；空回复不会发回给模型。
- **还没搬的界面**：项目分组、会话悬停卡、问题导航、排队条、思考档位、终端和网页面板、插件市场、CmdK、头像、提示条、对比度设置，以及 demo 里其余的动效。

## 验证

- 静态与依赖门禁：`gofmt -l .`、`go vet ./...`、`go tool mygo vet .`、`bash scripts/ci/check-imports.sh`。
- 单元与无头集成测试：`CGO_ENABLED=0 go test -count=1 ./...`。跨组件界面场景位于 `internal/ui/shell/shell_test.go`，使用 `ui.Tester`、实际临时 SQLite 与脚本替身模型。
- 构建标签隔离校验：干净 `GOFLAGS=""` 下 `go list -deps .` 不含 `github.com/egoist/mygo/plugins/automation`，`go list -tags=e2e -deps .` 恰含一份。
- 原生打包校验：`GOFLAGS="" go tool mygo build -skip-dmg` 产出 `build/darwin-arm64/Plume.app`（不含 `logo.png` 散落资源文件）。
- 在真实窗口里验证：带 `-tags e2e` 构建会引入 mygo 的 Automation 插件（`automation_e2e.go`，正常构建和发布版不带），设好 `MYGO_AUTOMATION=<socket 路径>` 再运行，就能用 `mygo-automation`（`go build github.com/egoist/mygo/plugins/automation/cmd/mygo-automation`）读界面元素、输入、截图。
- 动效的开销：设 `MYGO_FRAME_STATS=all` 运行，看每帧是只重绘还是重跑了视图。窗口被别的窗口挡住时 mygo 不出帧，统计前先把窗口提到最前。

## 接下来

按旧实现的顺序按需新增包（不预建空目录或占位 `doc.go`）：工具和审批（`internal/{plugin,tools,approval,sandbox,sandbox/seatbelt,builtin}`）→ 项目（`internal/project`）→ 压缩、排队和打断 → 其余内置插件。`llm` 目前没有重试、思考块、工具调用和别的协议，在对应的步骤里补。
