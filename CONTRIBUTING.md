# 贡献指南

感谢参与 Plume 的开发！为保持代码库长期高内聚、低耦合且易于阅读，请在提交 PR 前遵循以下约定。

## 1. 开发准备

- 安装 Go `1.27.4`（验证：`go version`）。
- 克隆仓库后运行 `make check` 确认本地双模块门禁与全部无头测试通过。
- 在开发模式下启动桌面端：`make dev`。

## 2. 编码与架构约定

完整工程红线见 [AGENTS.md](AGENTS.md)，核心要求包括：

- **薄根入口与目录双棘轮（ADR-0004）**：禁止在仓库根目录新增 `.go` 文件或向 `internal/app/` 净增新生产文件；新增领域能力落 `internal/<domain>`，通用 UI 原语落 `internal/ui/<category>`，独立复杂视图落 `internal/view/<feature>`；除 `internal/app/` 外单包生产文件数上限 ≤ 30。
- **单文件 ≤ 400 行**：新增生产 `.go` 文件严格不超过 400 行；修改历史文件时优先按单一职责拆小。
- **命名即归属**：按 `<模块前缀>_<子职责>.go` 组织文件，并在文件头写明 1–3 行职责说明。
- **主题与动效统一封装**：所有过渡、离屏缓存与颜色动画统一走 `internal/ui/theme` 门面（`p.hover` / `p.motion` / `p.cacheLayer` / `p.animateColor`）。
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

## 4. 提交前自检清单

1. `make fmt` 无格式变更；
2. `make check`（全部 10 步 CI 门禁 + 双模块无头测试 + Windows 交叉编译）全绿；
3. 若改动并发/插件宿主/主题过渡代码，额外跑通 `make race`；
4. 若调整了目录边界或工程规范，同步更新 `ARCHITECTURE.md` / `AGENTS.md` / `docs/adr/`。
