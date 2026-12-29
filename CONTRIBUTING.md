# 贡献指南

感谢参与 Plume 的开发！为保持代码库长期高内聚、低耦合且易于阅读，请在提交 PR 前遵循以下约定。

## 1. 开发准备

- 安装 Go `1.27.4`（验证：`go version`）。
- 克隆仓库后运行 `make check` 确认本地双模块门禁与全部无头测试通过。
- 在开发模式下启动桌面端：`make dev`。

## 2. 编码与架构约定

完整工程红线见 [AGENTS.md](AGENTS.md) 与 [ADR-0005](docs/adr/0005-atomic-modular-architecture.md)，核心要求包括：

- **全仓原子化分层与零泥球红线**：
  - 根目录仅允许 `main.go`（≤ 30 行，仅调 `shell.Run()`）与 `automation_e2e.go`；`resources/` 仅保留 `icon.png`。
  - `internal/` 仅允许 5 个顶层大域：`infra/`、`core/`、`plugin/`、`ui/`、`app/`；`internal/app/` 仅允许精确 **7** 个应用域（`chat`/`desktop`/`panel`/`settings`/`shell`/`sidebar`/`state`，主仓 0 内置契约插件与 0 内置原生视图）；全仓任意非叶子代码目录直接子目录扇出默认 **≤ 7**（仅精确非递归集合放宽宽度，见 [spec/tech/architecture-layout.md](spec/tech/architecture-layout.md)）。
  - 全仓**任意 Go 包手写生产 `.go` 文件数默认 ≤ 20**（仅精确非递归特批 `internal/app/state` 放宽至 30），新增领域能力落 `internal/core/<domain>`，通用 UI 落 `internal/ui/{tokens,atoms,molecules,engines}/`，垂直交互功能落 `internal/app/<domain>/<atom>`。
- **单文件 ≤ 650 行**：所有手写生产 `.go` 文件严格不超过 650 行。
- **零横向耦合**：`internal/app/{panel,settings,desktop,sidebar,chat}/**` 五大业务域严禁横向 `import`，跨大域联动统一经各包最小显式单轨 `Host` 子契约由 `internal/app/shell/wire*.go` 装配。
- **命名即归属**：按 `<模块前缀>_<子职责>.go` 组织文件，并在文件头写明 1–3 行职责说明。
- **主题与动效统一封装**：所有主题取色、过渡与颜色动画统一走 `internal/ui/tokens/theme` 门面（`theme.Bind` / `theme.Reader()` / `theme.HoverOf` / `theme.MotionAttr` / `theme.AnimateColorTo` / `s.Palette.*`）。
- **依赖单向隔离**：新增包或跨包依赖前请核对 [ARCHITECTURE.md](ARCHITECTURE.md) 与 [scripts/ci/check-imports.sh](scripts/ci/check-imports.sh)。

## 3. 提交信息规范

采用 Conventional Commits 风格，使用清晰准确的中文描述改动目的：

- `feat(<scope>): ...` — 新增功能
- `fix(<scope>): ...` — 缺陷修复（需附回归测试）
- `refactor(<scope>): ...` — 不改变外部行为的结构重构/拆分
- `perf(<scope>): ...` — 性能优化
- `test(<scope>): ...` — 补充或改进测试
- `docs(<scope>): ...` — 文档与 ADR 更新
- `chore(<scope>): ...` — CI、脚本、构建与工程配置

## 4. 两档验证与提交前自检清单

1. **日常默认档（2–8s）**：运行 `make check-fast`（并行格式、全仓 `mygo vet` 与 `i18n`、9 项静态/AST 规范红线、冒烟与改动子包单测）；改动并发、插件宿主或共享状态代码时补跑 `make race-changed`（只测改动子包）。
2. **推送 / 合并 PR 前全量档（25–50s，集中执行 1 次）**：
   - `make fmt` 无格式变更；
   - `make check`（并发静态门禁 + 双模块无头测试含 `shell` 多进程分片 + Windows 一次性交叉编译）与 `make merge-parity` 全绿；
   - 若为跨大域并发重构，按需补跑全仓 `make race`（常规 PR 由 GitHub CI `macos-race` 自动兜底全量竞态检测；详细策略见 [spec/tech/verification-e2e.md](spec/tech/verification-e2e.md)）；
   - 若调整了目录边界或工程规范，同步更新 `ARCHITECTURE.md` / `AGENTS.md` / `spec/` / `docs/adr/`。
