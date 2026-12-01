# ADR-0001：Plume（mygo）分层目录结构与依赖边界

- 状态：已被取代（Superseded by [ADR-0002](0002-native-plugin-boundary.md) 与 [ADR-0003](0003-engineering-standards-and-modularization.md)）
- 历史说明：本文记录早期将桌面 UI 拆分为 `internal/desktop` 与 `internal/ui/{design,modelpicker,sidebar,chat,settings,shell}` 的尝试方案。合并上游 `origin/mygo` 后，桌面主壳按上游演进保留于根 `package main`，同时演进出 `internal/pluginruntime`、`internal/ui/theme`、`internal/ui/pluginsurface`、`internal/pluginhost` 与独立契约子模块 `pkg/`。现行有效的目录结构、依赖白名单与单文件 ≤ 400 行工程规范请直接以 [ADR-0003](0003-engineering-standards-and-modularization.md)、[AGENTS.md](../../AGENTS.md) 与 [scripts/ci/check-imports.sh](../../scripts/ci/check-imports.sh) 为准；下文正文仅作历史决策归档。

## 背景

Plume 的 `mygo` 重写早期将窗口生命周期、界面绘制、模型选择器、侧栏、设置弹窗、设计色板、偏好读写以及后台网关装配全部放在仓库根 `package main` 中。随着后续工具调用、审批流、沙箱与内置插件的演进，有必要把窗口对象按职责拆分为独立 Go 包，同时保持单 Go module、单进程和既有 MyGo 打包工作流不变。

## 定型决策

### 1. 保留仓库根 `package main`，不建 `cmd/plume`

- 仓库根目录只保留 2 个 Go 文件：
  - `main.go`：极薄入口，仅调用 `desktop.Run()` 并处理进程退出。
  - `automation_e2e.go`：唯一 `//go:build e2e` 空白导入 `github.com/egoist/mygo/plugins/automation`，确保标准构建与发布包不含测试钩子。
- MyGo CLI 默认编译项目根 `.`，且默认从根 `resources/icon.png` 生成各平台应用图标；单应用保留根入口无需增加 `mygo.json.main`，也不妨碍 `internal/` 下完整分层。
- 不拆多 Go module，不照搬 Electron 的多进程目录。

### 2. 目录分层

```text
plume/
├── main.go / automation_e2e.go      根薄入口与 e2e 钩子
├── resources/icon.png               系统/安装包唯一应用图标源
├── scripts/ci/check-imports.sh      生产包直接导入白名单门禁
├── docs/adr/0001-directory-layout.md
└── internal/
    ├── desktop/                     唯一进程装配层：run.go、gateway.go
    ├── prefs/                       preferences.json 编解码、FIFO 串行队列与 0600 原子替换
    ├── assets/                      纯字节内嵌资源（brands/*.svg、logo.png），不依赖 UI
    ├── ui/
    │   ├── design/                  色板、稳定强调色下标、尺寸、线形图标、Satin/Plume 动效与品牌常量
    │   ├── modelpicker/             共用模型选择器、检索、分组、收藏与厂商图标解析缓存
    │   ├── sidebar/                 红绿灯旁导航、会话列表、拖拽调宽与折叠
    │   ├── chat/                    欢迎页、输入框、消息流、回到底部、运行行与 Markdown/代码块渲染
    │   ├── settings/                外观、模型、关于三页弹窗（通过槽复用选择器）
    │   └── shell/                   主壳状态、布局、偏好归一化、弹层绘制顺序与无头集成测试
    ├── agent/                       一轮对话循环与取消语义
    ├── llm/                         中立消息类型与 Anthropic Messages 流式客户端
    ├── session/                     SQLite 会话与消息持久化（mygo/plugins/sqlite）
    └── magpie/                      Magpie Agent 插件登记与凭据读取
```

### 3. 资源三类消费者

1. **系统 / 安装包**：`resources/icon.png` 是唯一应用图标源，交由 MyGo 打包生成平台图标（macOS `AppIcon.icns` 等）。
2. **原生 UI 内嵌资源**：11 份模型厂商 SVG（`internal/assets/brands/*.svg`）与 M3 透明去底品牌标志（`internal/assets/logo.png`）由 `internal/assets/embed.go` 通过 `//go:embed` 编入二进制，不再放进 `resources/`，从而无需在 `mygo.json` 维护 `resourcesExclude`。
3. **Magpie Agent 登记图标**：`internal/magpie/icon.go` 维持独立的 64px PNG data URL 协议载荷，不与安装包图标或 UI 位图混用。

### 4. 生产包依赖白名单（表 4 含 M3 品牌衔接）

| 引用方 | 允许引用的本地包 | 硬边界 |
| --- | --- | --- |
| `plume`（根 `main`） | `internal/desktop` | 任何包不得反向引用 `plume` |
| `internal/desktop` | `internal/ui/shell`、`internal/prefs`、`internal/agent`、`internal/llm`、`internal/session`、`internal/magpie` | 唯一装配者；全量网关凭据留在此层，发起对话时绑定当轮模型 |
| `internal/ui/shell` | `internal/ui/{chat,sidebar,modelpicker,settings,design}`、`internal/prefs`、`internal/session`、`internal/llm`、`internal/assets` | 持有主壳状态与窄后端契约；不引用 `desktop`/`agent`/`magpie`；经 `internal/assets` 解码 M3 `logo.png` 为 `ui.ImageSource` 后注入给 `chat`/`settings` |
| `internal/ui/chat`、`internal/ui/sidebar`、`internal/ui/settings` | `internal/ui/design` | 特性包互不引用；模型选择器触发器由 `shell` 以渲染槽注入 |
| `internal/ui/modelpicker` | `internal/ui/design`、`internal/assets` | 一个窗口共享一份选择器状态 |
| `internal/ui/design`、`internal/assets`、`internal/prefs` | 无本地包依赖 | `design` 仅依赖 MyGo/Satin；`assets` 与 `prefs` 不依赖 UI/动效库 |
| `internal/agent` | `internal/llm`、`internal/session` | 不依赖 UI、动效库或 Magpie |
| `internal/session` | `internal/llm` | 允许 `mygo/plugins/sqlite` 存储适配，禁止依赖 UI/动效库 |
| `internal/llm`、`internal/magpie` | 无本地包依赖 | 禁止依赖 UI/动效库 |

### 5. 按需演进原则

- 不预建空包或占位 `doc.go`。未来的 `internal/{tools,approval,sandbox,sandbox/seatbelt,project,plugin,builtin}` 在首个真实功能落地时按相同单向依赖原则依次创建并加入 `scripts/ci/check-imports.sh` 白名单。

## 验证门禁

- 根包：`ls -1 *.go` 仅含 `main.go` 与 `automation_e2e.go`。
- 静态与格式：`gofmt -l .` 为空、`go vet ./...`、`go tool mygo vet .`。
- 依赖边界：`bash scripts/ci/check-imports.sh`。
- 单元与无头集成：`CGO_ENABLED=0 go test -count=1 ./...`（包含核心包单测、新叶包单测及 `internal/ui/shell` 全量 9 个 UI 场景）。
- 标签隔离：`GOFLAGS="" go list -deps .` 不含 `mygo/plugins/automation`，`GOFLAGS="" go list -tags=e2e -deps .` 恰含一份。
- 打包验证：`GOFLAGS="" go tool mygo build -skip-dmg` 产出 `Plume.app`，`CFBundleName` 为 `Plume` 且 `Contents/Resources/` 不含 `logo.png`。
