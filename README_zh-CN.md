<div align="center">

<img src="resources/icon.png" width="84" alt="Plume" />

# Plume

基于 Go 与 [MyGo](https://github.com/egoist/mygo) 构建的原生 GPU 渲染 AI 编程与对话桌面端。

[English](README.md) | 简体中文

[官网](https://plume.07230805.xyz) · [下载安装](https://plume.07230805.xyz/download/) · [快速上手](#快速上手) · [插件文档](docs/plugins/v2.md) · [架构说明](ARCHITECTURE.md) · [参与贡献](CONTRIBUTING.md)

</div>

<!-- 截图占位：后续可将对外发布截图放入 docs/assets/（请勿在 resources/ 下新增文件）并取消下方注释。
<p align="center">
  <img src="docs/assets/plume-main.png" width="900" alt="Plume 主界面" />
</p>
-->

Plume 以单个原生二进制形态运行在 macOS、Windows 和 Linux 上，主界面不依赖 Electron 或内嵌浏览器。它把多步编程 Agent、终端与文件等工作区面板、多智能体协作和受控插件体系整合在同一个桌面客户端里。

## 核心能力

### 原生桌面界面与阅读体验

Plume 基于 Go 和 MyGo 直接走 GPU 绘制界面。明暗主题通过 Oklab 色彩插值切换，自带多套皮肤、五套阅读排版预设和多种代码块样式，并原生提供简体中文与英文界面。

对话正文支持流式 Markdown、纯离线矢量数学公式、Mermaid 图表、语法高亮代码块和回复内原生交互组件。输入框支持实时 Markdown 富文本编辑、内联附件和后续追问建议。

### 编程 Agent 与工作区安全边界

内置 Agent 支持读写与编辑文件、代码搜索、命令执行、制定计划、结构化问答卡和长期记忆检索，单轮最高可执行 200 步工具循环。运行过程中可以在步骤边界随时插话调整方向，按需自动或手动压缩长上下文，也支持编辑/分支历史消息，以及按回合一键撤销文件修改。

工作区执行受三档权限审批、符号链接防逃逸、受保护路径以及 Git/Worktree 命令隔离保护。在 macOS 上，命令运行在 Seatbelt 沙箱里，不能写工作区以外的地方，也读不到你的密钥和登录凭据（SSH 私钥、云服务登录、包管理器令牌等），其他文件可以读，也可以联网。走 SSH 的 `git push` 这类要用到凭据的命令，会先问你能不能离开沙箱运行。在 Linux 上，装了 bubblewrap 且系统允许它运行时有同样的保护，否则 Plume 会先询问再执行。Windows 没有系统级沙箱：命令以你自己的权限运行，靠审批把关，运行项目里的脚本前也会先问，结束时用 Job Object 回收整棵进程树。

### 多标签工作台与多窗口布局

支持双会话并排分屏，也可以把单个会话或右侧面板单独弹出为独立的系统窗口。

右侧工作台按会话记住标签页状态，内置以下面板：
- 原生终端、项目脚本管理与本机端口发现
- 虚拟化项目文件树与代码搜索
- Git Diff 审查视图，支持行级与段落级评论、图片对比和工作树管理
- 计划面板，支持划线评论并与对话双向同步
- 代码、图片、视频、SQLite 数据库与常见办公文档（`.docx`、`.xlsx`、`.xlsb`、`.xls`、`.ods`、`.pptx`）只读预览

### 多智能体协作与内置扩展

应用内置 10 个可热启停扩展，无需重启即可开关：
- 协作：子智能体、侧栏副聊、关联与同级会话协同
- 版本控制与工程：Git 工作树隔离
- 运维与效率工具：带页面自动化与 Chrome Cookie 同步的内置浏览器、直接出现在回复里的智能界面（可判分的测验、单词卡片、可播放和拖动的图、可点击的架构图、会动的天气、可切换对比的设计方案）、AI 生图、会话状态卡片，以及带 53 周热力图的 Token 与费用统计（拍档群聊、拉取请求工作台、代码审阅 `/review`、媒体画廊、定时任务、SSH 控制台等更多扩展可在插件市场按需安装）

### 插件市场、Skills 与 MCP

在左栏打开 **插件市场**，可以直接使用官方默认源，也可以添加自定义的 HTTPS 地址或 GitHub 仓库（`owner/repo`）。市场统一管理 Skills、支持 `.mcp.json` / 环境变量 / OAuth 登录的 MCP 连接器以及 v2 插件，应用同时支持 Hooks 和 LSP。

外部插件以独立原生二进制子进程（`runtime: "native-bin"`）通过四通道 JSON-RPC v2 stdio 协议接入，使用纯 Go 标准库契约子模块 `github.com/wJiaaa/plume/pkg`（要求 Go `1.22.0+`，零 cgo），并可选附带隔离 HTML WebView 视图（`ui/`）或原生轻槽位。

官方市场包在加载前会校验 Ed25519 签名，并复制到宿主私有不可变目录中启动。

## 下载与安装

在[官网下载页](https://plume.07230805.xyz/download/)选择对应系统的安装包（中国大陆会自动使用国内线路），也可以前往 [GitHub Releases](https://github.com/wJiaaa/plume/releases/latest)：

| 操作系统 | 架构 / 发行版 | 安装包格式 |
| --- | --- | --- |
| macOS 13.0+ | Apple 芯片（`arm64`）/ Intel 芯片（`amd64`） | `.dmg` |
| Windows | 64 位 x64（`amd64`）/ ARM64（`arm64`） | `.exe` 安装程序 |
| Linux | Debian / Ubuntu（`x86_64`、`arm64`） | `.deb` |
| Linux | Fedora / RHEL / openSUSE（`x86_64`、`aarch64`） | `.rpm` |
| Linux | 其他发行版（`x86_64`、`arm64`） | `.tar.gz` |

- **macOS 安装**：打开 `.dmg` 后，将 `Plume.app` 拖入「应用程序」文件夹即可。
- **应用内增量更新**：安装后无需反复手动下载，点击右上角更新胶囊或前往 **设置 › 关于** 即可拉取经 Ed25519 签名的增量更新包，支持暂停、继续和双语更新日志。

## 快速上手

1. **配置模型供应商**：打开 **设置 › 模型**，添加支持 Anthropic Messages、OpenAI Responses 或 OpenAI Chat Completions 协议的服务商，兼容中转站与自建端点。密钥加密后存在本机，外部插件也可以托管供应商或接入外部 CLI 执行引擎。
2. **打开工作区**：在侧栏选择项目目录，或直接发起独立对话；需要查看终端、文件、文档预览或 Git Diff 时，展开右侧工作台即可。
3. **管理扩展**：在左栏进入 **插件市场**，按需启停内置扩展，或安装 Skills、MCP 连接器与外部插件。

SQLite 会话库、偏好配置、加密密钥、日志与已装插件默认存放在 `~/.plume-mygo`，可通过环境变量 `PLUME_MYGO_HOME` 修改。

解密用的主密钥 `vault.key` 和密文 `credentials.json` 放在同一个文件夹里，只有你自己的系统账号能读。这能防住 `credentials.json` 单独外泄；防不住以你的身份运行的其他程序，也防不住别人拿到整个文件夹。往外备份时别带上 `vault.key`。

## 从源码构建

### 环境要求

- Go `1.27.4`（与 `go.mod` 对齐）
- Python 3（供构建与多语言脚本使用）
- 在 Linux 上构建桌面端时，需要图形与音频开发头文件：`libgl1-mesa-dev`、`libwayland-dev`、`libxkbcommon-dev`、`libx11-dev`、`libxcursor-dev`、`libxrandr-dev`、`libxi-dev`、`libasound2-dev`、`pkg-config`

### 常用命令

项目通过 [Makefile](Makefile) 统一入口，内部已自动设置 `GOWORK=off` 隔离根模块与 `pkg/` 子模块：

```bash
# 以开发模式启动本地桌面端
make dev

# 构建当前平台的原生桌面应用包
make build

# 构建插件开发者命令行工具（build/plume-plugin）
make build-plugin-cli

# 日常轻量门禁（格式、静态/AST 检查、mygo vet、i18n 与改动包测试）
make check-fast

# 提交与推送前全量门禁（全部静态检查、双模块无头测试与交叉编译验证）
make check
```

执行 `make help` 可查看全部构建与校验命令。

## 文档导航

- [ARCHITECTURE.md](ARCHITECTURE.md)：全仓分层架构、包目录全景与依赖边界
- [CONTRIBUTING.md](CONTRIBUTING.md)：编码规范、提交约定与 PR 自检清单
- [AGENTS.md](AGENTS.md)：面向贡献者与编程 Agent 的工程约束与验证流程
- [docs/plugins/v2.md](docs/plugins/v2.md)：插件体系 v2 协议、信任模型、能力声明与 UI 槽位
- [docs/features/plugins-and-market.md](docs/features/plugins-and-market.md)：插件市场索引格式、受控启动与在线更新规范

## 参与贡献

欢迎提交 Issue 和 Pull Request。提 PR 前请先阅读 [CONTRIBUTING.md](CONTRIBUTING.md)，并在本地跑通 `make check` 确认静态架构门禁与无头测试全部通过。

## 开源协议

仓库根目录的 `LICENSE` 文件尚未最终选定，将在正式公开前补充确定。
