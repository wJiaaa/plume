# Plume

Plume 是一款基于 Go 与 [MyGo](https://github.com/egoist/mygo) 构建的原生 GPU 渲染 AI 编程与对话桌面应用。整个主体采用单进程原生二进制形态，不依赖 Electron 或内嵌浏览器，同时通过独立纯标准库契约子模块 `pkg/` 为外部原生插件提供强隔离扩展能力。

---

## 核心特性

- **原生 GPU 渲染、思考球与丝滑主题体系**：基于 MyGo GPU 绘制与 Oklab 连续色彩插值实现全界面 `190ms` 零滞后明暗切换、9 种 Mood 单色点阵思考球（连续 `darkMix` 灰阶过渡）、4 阶量化原生控件同步、毛玻璃窗口缓冲与「减少动态效果」适配；由独立包 `internal/ui/theme/` 与 CI 静态门禁永久保证零组件撕裂。
- **原生双语国际化与本地 Markdown 引擎**：内置 `internal/locales/`（简体中文 / English 完整词表与编译期强类型访问器，接入 `mygo i18n check` 门禁）与本地深度定制的 `internal/markdown/`（支持流式尾部语法补全、表格列宽与代码块平滑生长、跨块源码复制）。
- **多步编程 Agent 与工作区安全边界**：内置 `read` / `write` / `edit` / `ls` / `glob` / `grep` / `bash` 七大工具，结合符号链接防逃逸、密钥与数据目录保护（`internal/workspace`）、macOS Seatbelt fail-closed 沙箱（`internal/sandbox`）及三档权限审批流。
- **高性能虚拟化多面板工作台**：支持按会话持久化的多标签右侧边面板（原生终端、虚拟化项目文件树与搜索、`editor.View` 代码预览、`editor.DiffView` 虚拟化 Git 分栏/统一 Diff），以及独立会话窗口与弹出面板窗口。
- **高效对话与输入体验**：虚拟化消息流、流式出字节奏控制、无框思考块折叠、工具组参数解析缓存与实时行露出、排队条与拖拽重排、划词引用、问题导航、`@` / `/` / `$` 自动补全与发送前异步扩展、附件与全屏看图器。
- **原生插件微内核（Wave 1）**：独立纯标准库契约模块 `pkg/`（`pluginapi` / `uischema` / `pluginsdk`）、Ed25519 签名验真、不可变私有 staging、双向 LF-JSON stdio 线协议、60Hz 声明式 UI 合批投影与生产默认拒绝型沙箱装配。

---

## 目录结构与模块地图

开发者可通过目录与文件名前缀快速定位任意功能模块：

```text
plume/
├── main.go                          极薄进程入口（≤ 30 行，仅调用 internal/app.Run）
├── automation_e2e.go                唯一 -tags=e2e 自动化构建桩（干净发布版零引入）
├── resources/icon.png               应用安装包图标源（运行期 UI 资产一律在 internal/assets）
│
├── internal/
│   ├── app/                L3 桌面端主壳与交互编排（按前缀分簇：app_* / chat_* / composer_* / sidebar_* / panel_* / settings_* / overlays_* / desktop_* / windows* / skin_studio_*）
│   ├── pluginruntime/      L3 桌面端插件运行时装配与主窗口桥接（固定生产拒绝型沙箱）
│   │
│   ├── ui/                 L2 按品类分录的独立原生 UI 组件与渲染引擎（零 *app、零业务依赖，详见 internal/ui/README.md）
│   │   ├── theme/          基础：色板、Oklab 插值、设计 Token（字阶/间距/高度）与安全过渡门面
│   │   ├── icons/          基础：95+ 统一 24×24 线形 SVG 图标库
│   │   ├── thinking/       引擎：9 Mood 单色点阵思考球几何、路径与光栅渲染引擎
│   │   ├── codetheme/      引擎：19 款浅/深代码高亮主题与 WCAG AA 行内代码对比度引擎
│   │   ├── layout/         布局：分栏拖拽条、分栏开关、统一滚动条、自绘竖滑块与边缘渐隐遮罩
│   │   ├── action/         按钮：扁平动作按钮、纯图标按钮、复制反馈按钮与切换芯片（Chip）
│   │   ├── form/           表单：字段容器（Field）、单行输入框（TextField）、搜索框、开关、滑杆、下拉与液态分段器
│   │   ├── overlay/        浮层：锚点弹出面板（Popover）、通用菜单套件、右键菜单、模态弹窗与确认框
│   │   ├── feedback/       反馈：空状态占位、状态圆点、内联横幅（Banner）与标准 Toast 卡片
│   │   ├── data/           数据展示：实面卡片、设置列表、克制徽标、改动统计、折叠行露出与零竖线表格
│   │   └── pluginsurface/  插件：编译期隔离的声明式插件 UI 表面投影（复用上列分类组件）
│   ├── markdown/           L2 本地 Markdown 渲染引擎（流式尾部补全、路径解析、行内对象、跨块复制、单元格测量）
│   │
│   ├── agent/              L1 多步 Agent 主循环、Tool/Hook/Registry 接口、只读 Shell 判定与权限风险评估
│   ├── tools/              L1 内置 7 大编程工具实现（按工具职责拆文件）
│   ├── llm/                L1 中立消息模型、多协议流式客户端、模型目录/定价与历史清洗
│   ├── providers/          L1 服务商注册管理、内置预设与 OAuth 授权流
│   ├── session/            L1 SQLite 会话/记录/队列持久化与导出
│   ├── workspace/          L1 多源目录边界校验、符号链接防逃逸、安全文件操作与密钥/数据目录保护
│   ├── sandbox/            L1 命令沙箱策略与 macOS Seatbelt fail-closed 封装
│   ├── project/            L1 项目注册表与 .plume/config.json 只收紧不放宽配置
│   ├── gitutil/            L1 本地 Git 状态、双侧 Diff、提交操作、紧凑目录树与提交图谱泳道算法
│   ├── magpie/             L1 Magpie 网关与模型凭据热同步
│   ├── skinstudio/         L1 AI 皮肤工作室领域引擎与方案持久化
│   ├── pluginhost/         L1 原生插件统一宿主（发现、Ed25519 验签、生命周期、线协议、60Hz UI 合批）
│   │
│   ├── platform/           L0 跨平台系统原语（macOS 字体平滑、Windows/POSIX 终端环境）
│   ├── locales/            L0 中/英双语词表（zh-Hans.json / en.json）与 mygo 自动生成强类型访问器
│   ├── assets/             L0 //go:embed 运行期视觉资产（11 厂商 SVG、M3 品牌标、托盘与欢迎页图标）
│   ├── prefs/              L0 preferences.json 0600 原子落盘
│   ├── vault/              L0 本机密钥库与加密凭据持久化
│   ├── scratch/            L0 会话草稿与大文本临时暂存管理
│   └── resources/          L0 会话附件/图片媒体归档与孤儿垃圾回收
│
├── pkg/                    L0 独立纯标准库契约子模块（github.com/wJiaaa/plume/pkg，零第三方依赖/零 cgo）
│   ├── pluginapi/          插件清单、错误码、线协议帧与 Schema
│   ├── uischema/           声明式 UI 四种表面模型与严格校验
│   └── pluginsdk/          外部原生插件 Go 服务端 SDK
│
├── scripts/ci/             10 步双模块 CI 门禁（依赖白名单、主题同步、MyGo 防坑、400 行红线、目录布局双棘轮、离线 SDK 冷构建）
├── docs/                   架构决策记录（ADR-0001~0004）与原生插件协议规范
├── ARCHITECTURE.md         完整四层架构说明与依赖矩阵
└── AGENTS.md               工程规范、代码红线与开发/AI 协作手册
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

# 运行全套双模块 CI 门禁与全量无头单测（提交前必跑）
make check

# 仅跑双模块单元测试 / 核心包竞态测试
make test
make race

# 仅检查代码格式、依赖边界、主题过渡门禁与 400 行文件预算
make fmt
make vet
make check-gates
```

---

## 工程规范与质量门禁

所有贡献与迭代均需遵守 [AGENTS.md](AGENTS.md) 与 [CONTRIBUTING.md](CONTRIBUTING.md) 定义的硬性工程规范，并由 [scripts/ci/check.sh](scripts/ci/check.sh) 自动校验：

1. **薄根入口与目录双棘轮红线（ADR-0004）**：仓库根目录仅允许 `main.go`（≤ 30 行）与 `automation_e2e.go`、`resources/` 仅留安装包图标源、`internal/app/` 受 `scripts/ci/app-file-baseline.txt` 只减不增棘轮保护、其余任意单包生产文件上限 ≤ 30 个（由 `scripts/ci/check-package-layout.sh` 强制守护）。
2. **单文件规模红线（100% 达标）**：全仓库所有手写生产 Go 文件均严格控制在 **≤ 400 行**（由 `scripts/ci/check-file-size.sh` 强制守护，仅按 Go 官方约定豁免 `// Code generated ... DO NOT EDIT.` 机器生成文件，历史基线已清零）。
3. **严格四层单向依赖边界**：由 `scripts/ci/check-imports.sh` 强制校验全部双模块生产包白名单、领域/平台包零 GUI 依赖、`internal/ui/*` 零 `*app`/零业务/零 `pluginhost` 依赖、`pkg/` 纯标准库零 cgo 以及 `-tags=e2e` 隔离。
4. **主题过渡零撕裂与 MyGo 防坑门禁**：UI 生产代码（含 `internal/app/*`、`internal/view/*`、`internal/ui/*` 与 `internal/markdown/`）禁止裸调 `Element.Transition(...)`、`Element.Cache()`、`Element.AnimateColor(...)` 或 `p.dark` 布尔硬切，且严禁 7 类已实证 MyGo API 陷阱（由 `check-theme-transitions.sh` 与 `check-mygo-pitfalls.sh` 强制校验）。
5. **多语言与离线 SDK 契约校验**：`mygo i18n check` 校验中英双语词表参数/复数完备性；`scripts/ci/check-plugin-sdk.sh` 在临时 `file://` Go module proxy 中做空缓存冷构建并验证 9 项违禁反例。

---

## 文档导航

- [internal/ui/README.md](internal/ui/README.md)：UI 组件全分类分录、设计 Token、去 AI 味规范与新增准入清单
- [ARCHITECTURE.md](ARCHITECTURE.md)：系统架构、双模块依赖图与能力清单
- [AGENTS.md](AGENTS.md)：面向开发者与 AI 代理的代码规范、封装约束与工作流红线
- [CONTRIBUTING.md](CONTRIBUTING.md)：贡献指南、提交规范与 PR 自检清单
- [docs/adr/0002-native-plugin-boundary.md](docs/adr/0002-native-plugin-boundary.md)：原生插件微内核与双模块安全边界决策
- [docs/adr/0003-engineering-standards-and-modularization.md](docs/adr/0003-engineering-standards-and-modularization.md)：单文件 400 行红线与工程门面决策（历史演进基础）
- [docs/adr/0004-thin-root-and-layered-governance.md](docs/adr/0004-thin-root-and-layered-governance.md)：薄根入口、四层依赖边界与目录结构治理双棘轮决策（现行权威）
- [docs/plugins/v1.md](docs/plugins/v1.md)：原生插件 v1 协议与声明式 UI 规范
