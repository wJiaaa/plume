# Plume

Plume 是一款基于 Go 与 [MyGo](https://github.com/egoist/mygo) 构建的原生 GPU 渲染 AI 编程与对话桌面应用。整个主体采用单进程原生二进制形态，不依赖 Electron 或内嵌浏览器，同时通过独立纯标准库契约子模块 `pkg/` 为外部原生插件提供强隔离扩展能力。

---

## 核心特性

- **原生 GPU 渲染、思考球与丝滑主题体系**：基于 MyGo GPU 绘制与 Oklab 连续色彩插值实现全界面 `190ms` 零滞后明暗切换、9 种 Mood 单色点阵思考球（连续 `darkMix` 灰阶过渡）、4 阶量化原生控件同步、毛玻璃窗口缓冲与「减少动态效果」适配；由独立包 `internal/ui/tokens/theme/` 与 CI 静态门禁永久保证零组件撕裂。
- **原生双语国际化与本地 Markdown 引擎**：内置 `internal/infra/locales/`（简体中文 / English 完整词表与编译期强类型访问器，接入 `mygo i18n check` 门禁）与本地深度定制的 `internal/ui/engines/markdown/`（拆分为 `tail`/`syntax`/`spans` 与主引擎，支持流式尾部语法补全、表格列宽与代码块平滑生长、跨块源码复制）。
- **多步编程 Agent 与工作区安全边界**：内置 `read` / `write` / `edit` / `ls` / `glob` / `grep` / `bash` / `recall` 八大工具，支持 200 步自愈循环、Prompt 与工具表首轮冻结、步骤边界插话（Steer）与 90% 上下文自动/手动压缩，结合符号链接防逃逸、密钥与数据目录保护（`internal/core/workspace`）、macOS Seatbelt fail-closed 沙箱（`internal/core/workspace/sandbox`）及三档权限审批流。
- **高性能虚拟化多面板工作台**：支持按会话持久化的多标签右侧边面板（原生终端、虚拟化项目文件树与搜索、`editor.View` 代码预览、`editor.DiffView` 虚拟化 Git 分栏/统一 Diff 与 AI 换肤工坊），以及独立会话窗口与弹出面板窗口。
- **高效对话与输入体验**：虚拟化消息流、流式出字节奏控制、无框思考块折叠、工具组参数解析缓存与实时行露出、排队条与拖拽重排、划词引用、问题导航、`@` / `/` / `$` 自动补全与发送前异步扩展、附件与全屏看图器。
- **原生插件微内核（Wave 1）**：独立纯标准库契约模块 `pkg/`（`pluginapi` / `uischema` / `pluginsdk`）、Ed25519 签名验真、不可变私有 staging、双向 LF-JSON stdio 线协议、60Hz 声明式 UI 合批投影与生产默认拒绝型沙箱装配。

---

## 目录结构与模块地图（ADR-0005 全仓原子化分层）

全仓严格执行 **5 个顶层大域、任意目录扇出 ≤ 7、任意单包生产文件 ≤ 12、单文件 ≤ 400 行、零横向耦合**：

```text
plume/
├── main.go                          极薄进程入口（≤ 30 行，仅调用 internal/app/shell.Run）
├── automation_e2e.go                唯一 -tags=e2e 自动化构建桩（干净发布版零引入）
├── resources/icon.png               应用安装包图标源（运行期 UI 资产一律在 internal/infra/assets）
│
├── internal/                        仅 5 个顶层大域（扇出 = 5 ≤ 7）
│   ├── infra/                       L0 基础设施底座（5 包，零业务、零 GUI）
│   │   ├── assets/                  //go:embed 运行期视觉资产（11 厂商 SVG、M3 标志、托盘与欢迎图标）
│   │   ├── locales/                 中/英双语词表（zh-Hans.json / en.json）与 mygo 生成访问器
│   │   ├── platform/                跨平台 OS 原语（macOS 字体平滑、Windows/POSIX 终端环境）
│   │   └── storage/{prefs,vault}    preferences.json 0600 队列写盘与本机加密密钥库
│   │
│   ├── core/                        L1 核心业务领域（23 包，零 GUI）
│   │   ├── llm/{.,catalog,transfer,anthropic,openai,ops}
│   │   ├── providers/{.,magpie}     服务商配置、OAuth 授权与 Magpie 网关热同步
│   │   ├── workspace/{.,project,sandbox,gitutil,scratch,resources}
│   │   ├── session/                 SQLite 会话/记录/队列/上下文持久化、费用统计与导出
│   │   ├── agent/{.,tools,prompt,guard,delivery,compaction}  200 步自愈循环、Prompt 冻结、插话总线、上下文压缩与 8 大内置工具
│   │   ├── commands/                自定义斜杠命令解析、多源发现与占位符扩展
│   │   └── skinstudio/              AI 皮肤工作室领域引擎与方案持久化
│   │
│   ├── plugin/                      L1/L3 原生插件微内核（5 包）
│   │   ├── host/{.,uibatch,trust,transport}  纯标准库统一插件宿主（验签/staging/线协议/60Hz UI 合批）
│   │   └── runtime/                 桌面端插件运行时装配（固定生产拒绝型沙箱）
│   │
│   ├── ui/                          L2 四级原子原生 UI 体系（16 包，零 *app、零业务，详见 internal/ui/README.md）
│   │   ├── tokens/{theme,icons,codetheme}
│   │   ├── atoms/{layout,action,feedback,display}
│   │   ├── molecules/{form,table,overlay}
│   │   └── engines/{thinking,pluginsurface,markdown/{.,tail,syntax,spans}}
│   │
│   └── app/                         L3 垂直原子桌面业务层（7 大域 36 包，每包 ≤ 12 生产文件）
│       ├── state/{.,anim,environment,kit,prefs} 共享状态内核、Bus 事件总线、环境卡片与偏好模型
│       ├── panel/{terminal,files,preview,git,skinstudio,frame}
│       ├── settings/{providers,catalog,appearance,storage,commands,models,dialog/{.,personalization}}
│       ├── desktop/{bridge,media,overlays,updater,windows}
│       ├── sidebar/{sessions,projects,rail}
│       ├── chat/{filelink,modelmenu,markdown,tools,running,composer,transcript}
│       └── shell/{.,turnhost}       极薄主壳启动、Bus 接线、窗口视图与会话轮次/压缩编排
│
├── pkg/                             L0 独立纯标准库契约子模块（github.com/wJiaaa/plume/pkg，零三方/零 cgo）
│   ├── pluginapi/                   插件清单、错误码、线协议帧与 Schema
│   ├── uischema/                    声明式 UI 四种表面模型与严格校验
│   └── pluginsdk/                   外部原生插件 Go 服务端 SDK
│
├── scripts/ci/                      10 步双模块 CI 门禁（含 ADR-0005 目录布局与 12 项仓库外反例）
├── docs/                            架构决策记录（ADR-0001~0005）与原生插件协议规范
├── ARCHITECTURE.md                  完整四层与垂直原子包架构说明
└── AGENTS.md                        工程规范、代码红线与开发/AI 协作手册
```

---

## 环境要求与快速开始

### 环境要求

- **Go**：`1.27.4`（与 `go.mod` 及 `mygo v0.10.0` 工具链对齐；独立契约子模块 `pkg/` 兼容 Go `1.22.0+`）
- **操作系统**：macOS `13.0+`（当前主力开发与打包平台；CI 同时在 Linux 跑全量无头单测并校验 Windows 交叉编译）
- **模型网关**：启动后在「设置 › 模型」中连接 [Magpie](https://github.com/wJiaaa/plume) 即可自动同步模型网关与模型列表（本地数据目录独立存放于 `~/.plume-mygo`，可通过 `PLUME_MYGO_HOME` 覆盖）。

### 常用开发命令

项目提供统一 [Makefile](Makefile) 入口（内部固定 `GOWORK=off` 避免双模块工作区污染）：

```bash
# 查看全部可用命令
make help

# 开发模式启动桌面端
make dev

# 构建 macOS 原生应用包（build/darwin-arm64/Plume.app）
make build

# L1 日常开发极速并发闭环（5–15s：静态门禁 + 全仓 mygo vet + 冒烟 + 改动子包单测）
make check-fast
make race-changed

# L2 跨模块无头单元测试（并发且复用 Go 缓存）/ shell 分片并发全测
make test
make test-shell

# L3 合并/推送前全量并发门禁（含 shell 多进程分片 + Windows 交叉编译）
make check
make check-full   # 强制无缓存 + 必跑离线 SDK 反例（与 CI 100% 一致）

# 全仓竞态校验 / 离线 SDK 反例 / 静态门禁
make race
make check-sdk
make fmt
make vet
make check-gates
```

---

## 工程规范与质量门禁

所有贡献与迭代均需遵守 [AGENTS.md](AGENTS.md) 与 [CONTRIBUTING.md](CONTRIBUTING.md) 定义的硬性工程规范，并由 [scripts/ci/check.sh](scripts/ci/check.sh) 自动校验：

1. **薄根入口与原子目录硬红线（ADR-0005）**：仓库根目录仅允许 `main.go`（≤ 30 行）与 `automation_e2e.go`（≤ 15 行）、`resources/` 仅留安装包图标源、`internal/` 仅 5 个顶层大域、全仓任意目录扇出 ≤ 7、全仓任意单包手写生产文件上限 ≤ 12 个（零历史豁免基线，由 `scripts/ci/check-package-layout.sh` 强制守护）。
2. **单文件规模红线（100% 达标）**：全仓库所有手写生产 Go 文件均严格控制在 **≤ 400 行**（由 `scripts/ci/check-file-size.sh` 强制守护，仅按 Go 官方约定豁免 `// Code generated ... DO NOT EDIT.` 机器生成文件，历史基线已清零）。
3. **严格自底向上单向依赖边界**：由 `scripts/ci/check-imports.sh` 强制校验双模块全部 83 个生产包白名单、领域/平台包零 GUI 依赖、UI 四级原子单向递增且零 `*app`/零业务/零 `plugin/host` 依赖、`internal/app` 五大垂直业务域零横向耦合、`pkg/` 纯标准库零 cgo 以及 `-tags=e2e` 隔离。
4. **主题过渡零撕裂与 MyGo 防坑门禁**：UI 生产代码（`internal/app/**` 与 `internal/ui/**`，除 `internal/ui/tokens/theme/`）禁止裸调 `Element.Transition(...)`、`Element.Cache()`、`Element.AnimateColor(...)` 或 `p.Dark` 布尔硬切，且严禁 7 类已实证 MyGo API 陷阱（由 `check-theme-transitions.sh` 与 `check-mygo-pitfalls.sh` 强制校验）。
5. **多语言与离线 SDK 契约校验**：`mygo i18n check` 校验中英双语词表参数/复数完备性；`scripts/ci/check-plugin-sdk.sh` 在临时 `file://` Go module proxy 中做空缓存冷构建并验证 12 项违禁反例。

---

## 文档导航

- [internal/ui/README.md](internal/ui/README.md)：UI 四级原子组件分录、设计 Token、去 AI 味规范与新增准入清单
- [ARCHITECTURE.md](ARCHITECTURE.md)：系统架构、双模块依赖图与能力清单
- [AGENTS.md](AGENTS.md)：面向开发者与 AI 代理的代码规范、封装约束与工作流红线
- [CONTRIBUTING.md](CONTRIBUTING.md)：贡献指南、提交规范与 PR 自检清单
- [docs/adr/0002-native-plugin-boundary.md](docs/adr/0002-native-plugin-boundary.md)：原生插件微内核与双模块安全边界决策
- [docs/adr/0003-engineering-standards-and-modularization.md](docs/adr/0003-engineering-standards-and-modularization.md)：单文件 400 行红线与工程门面决策（历史演进基础）
- [docs/adr/0004-thin-root-and-layered-governance.md](docs/adr/0004-thin-root-and-layered-governance.md)：薄根入口与目录治理历史阶段决策（已被 ADR-0005 取代）
- [docs/adr/0005-atomic-modular-architecture.md](docs/adr/0005-atomic-modular-architecture.md)：全仓原子化分层架构与低耦合高内聚目录规范（现行权威）
- [docs/plugins/v1.md](docs/plugins/v1.md)：原生插件 v1 协议与声明式 UI 规范
