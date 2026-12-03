# ADR-0003：工程规范、单文件 400 行红线与渐进模块化架构

- 状态：部分被取代（单文件 ≤ 400 行红线由 [ADR-0004](0004-thin-root-and-layered-governance.md) 继承保留，根包平铺策略已被 ADR-0004 的薄根入口与目录双棘轮门禁正式取代）
- 适用范围：Plume 双模块仓库（`module plume` 与 `module github.com/wJiaaa/plume/pkg`）

## 背景

在合并 `origin/mygo` 大量桌面功能与原生插件微内核 Wave 1 后，仓库形成了良好的底层包边界，但同时积累了显著的工程化债务：

1. 46.5% 的生产 Go 文件超过 400 行（最大 `chat.go` 达 3,155 行），单函数最高达 305 行；
2. 根包 `package main` 集中了 60.8% 的生产代码与包含 172 个字段的 `app` 结构体，子域状态混杂；
3. 根目录缺少 `README.md`、`AGENTS.md`、`CONTRIBUTING.md`、`Makefile`、`.golangci.yml` 与 `.editorconfig`；
4. 早期 `ADR-0001` 正文与现状出现文档漂移，CI 门禁脚本中内联了数百行 Python Heredoc。

## 定型决策

### 1. 生产 Go 单文件 ≤ 400 行硬红线（CI 棘轮强制）

- 所有手写生产 `.go` 文件严格控制在 **≤ 400 行**（含注释与空行）；仅按 Go 官方标准豁免 `// Code generated .* DO NOT EDIT\.` 机器生成文件（如 `internal/locales/catalog_gen.go`）。
- 通过 `scripts/ci/check-file-size.sh` 与 `scripts/ci/file-size-baseline.txt` 实施硬门禁（目前历史基线已清零，全仓库 100% 手写生产 Go 文件均已达标 ≤ 400 行，禁止新增任何超限豁免）。
- 生产逻辑函数目标 ≤ 80 行（UI 布局组装函数 ≤ 120 行），测试文件建议 ≤ 600 行。

### 2. 文件命名即模块归属（高内聚、易检索）

- **底座独立包（`pkg/*`、`internal/*`）**：每个包提供清晰包级注释，大文件按单一职责拆分为小文件（如 `internal/tools/tool_{read,write,edit,fs,bash}.go`、`internal/pluginhost/registry_*.go`、`pkg/pluginapi/manifest_*.go`）。
- **UI 公共封装包（`internal/ui/theme`、`internal/ui/pluginsurface`）**：高内聚承载色板、Oklab 插值、毛玻璃、过渡/缓存安全门面与声明式插件投影；由 `scripts/ci/check-theme-transitions.sh` 强制拦截任何业务代码裸写 `.Transition(` / `.Cache()` / `.AnimateColor(` 或 `p.dark` 硬切。
- **根包 `package main`**：保持与上游 `origin/mygo` 同构以便持续演进的同时，按 `<领域前缀>_<子职责>.go`（如 `app_*.go`、`chat_*.go`、`sidebar_*.go`、`panel_*.go`、`project_*.go`、`settings_*.go`、`overlay_*.go`、`model_*.go`）拆分为 ≤ 400 行高内聚文件，并将 `app` 字段归组为语义清晰的子域状态结构体，消除巨石耦合。

### 3. 工程门面与单一事实源

- `README.md`：对外项目入口、目录地图、环境要求与快速启动指南；
- `AGENTS.md`：面向人类开发者与 AI 代理的唯一编码规范与安全红线手册；
- `Makefile`：提供与 CI 一致的本地一键入口（`fmt` / `vet` / `lint` / `check-gates` / `check` / `test` / `race` / `build` / `dev`）；
- `scripts/ci/lib/*.py`：将复杂静态门禁逻辑从 Bash Heredoc 拆离为独立可维护的 Python 模块；
- `.github/workflows/ci.yml`：覆盖 Linux 8 步双模块全量门禁与 macOS `-race` 竞态校验。

## 验证门禁

- `bash scripts/ci/check.sh`（或 `make check`）：8 步完整门禁（格式、双模块 vet、`check-imports`、`check-theme-transitions`、`check-file-size`、`check-plugin-sdk`、全量无头测试、Windows 交叉编译）。
- `make race`：契约模块、插件微内核、主题包与安全边界包竞态测试。
