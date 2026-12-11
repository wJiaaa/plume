# 测试纪律、后台 E2E、分级验证与合并对齐

Plume 的全部校验脚本均已并发化并启用进程隔离临时目录（`mktemp -d`），默认复用 Go 构建与测试缓存。多个 AI 代理或终端可同时并发执行 `check-fast`、`test`、`race-changed`、`check` 互不阻塞（仅 `make fmt` / `make build` / `make snapshots` 会写工作区文件），**严禁**本地强加 `-p 1`、`GOMAXPROCS=2` 或对只读测试加全局锁排队。

## 开发准则

### 1. 按改动范围选验证档位（禁止小改动越级跑全量）

| 档位 | 适用场景 | 必跑命令 | 目标耗时 | 说明 |
| :--- | :--- | :--- | :--- | :--- |
| **L1 日常任务默认档** | 单模块/单功能实现、UI 微调、常规 Bug 修复 | `make check-fast`（改并发/插件/状态补 `make race-changed` 或 `bash scripts/ci/check-fast.sh --race`） | **5–15s** | 格式 + 全仓 1 次 `mygo vet .` & `i18n` + 全部静态红线 + 按需冒烟 + 改动子包增量单测全并行，复用缓存 |
| **L2 跨大域 / 改共享底座** | 改动 `pkg/`、`internal/infra/`、`internal/core/`、`internal/app/state/`、`internal/ui/tokens/` | `make check-fast` + `make test` + `make race-changed`（触及 `pkg/`、`internal/plugin/`、`scripts/ci/` 补 `make check-sdk`） | **10–30s** | `make test` 并发且启用缓存，未受影响包直接 `(cached)` 秒过 |
| **L3 合并分支 / 推送 PR 前** | 最终合入、提 PR、发布前收口 | `make check` + `make merge-parity` | **25–40s** | 阶段 1 全静态门禁并发 + 阶段 2 双模块全量单测、`shell` 多进程分片与 Windows 一次性交叉编译；全仓 `make race` 仅大重构本地跑，常规由 GitHub CI `macos-race` 兜底 |

- 日常子任务跑完 L1（必要时 L2）即可交付，不要习惯性串联 `make check-fast` → `make check` → 全仓 `make race`。
- 仅在需要与 CI 100% 等价的无缓存严检时运行 `make check-full`（或 `PLUME_NO_CACHE=1 make race`）。
- 纯文档、规范或文案微调只核对内容、链接与 `git diff`，不强跑编译测试。

### 2. 测试纪律与先红后绿回归

- **显式参数**：所有手跑 `go test` 命令必须显式设置 `GOWORK=off` 并携带 `-trimpath=false`。
- **测试无 Magic Sleep**：等待异步状态必须使用通道信号或有界条件轮询（`waitUntil` / `applyUntil`），严禁用固定 `time.Sleep` 猜测完成时间；UI 测试用 `ui.NewTester` + `Advance` 推进虚拟时钟，并核查 `tt.Untracked()` 与 `tt.StaticEffects()` 为空。
- **缺陷修复必带先红后绿回归测试**：
  - 补充在旧代码上稳定失败、在新代码上稳定通过的最小回归测试。
  - 并发修复对**受影响子包**跑通 `GOWORK=off go test -trimpath=false -race -count=3 ./<pkg>`，不必动辄全仓 `make race`。
  - 涉及像素外观、重叠、浮层或暗黑渲染的 UI 缺陷，必须补充真渲染回归测试（如 `internal/app/shell/regression_ui_smoke_test.go`）。

### 3. 零干扰后台 E2E 交互验证

- **严禁抢占用户桌面**：所有端到端交互测试与截图核验严禁使用 `CGEvent`、`osascript`、`cliclick`、前台窗口置顶或屏幕区域截屏。
- **原生后台自动化引擎**：统一经独立临时 `-tags=e2e` 二进制（绝不污染正式 `make build` 发布产物）配合 `scripts/e2e/bg_driver.py`、`PLUME_MYGO_HOME` 隔离目录、`PLUME_E2E_HIDDEN=1` 与 `MYGO_AUTOMATION` Unix Socket 进程内驱动 `tree`/`act`/`input`/`wheel`/`idle`/`capture`（`w.CapturePage()` 抓真实 Metal 帧 PNG），实现 **0 抢鼠标、0 抢焦点、0 污染用户数据**。

### 4. 协作合并对齐（Merge Parity Gate）

- 合入远端或队友新提交前，先读完 `git log <base>..<theirs>` 逐条理解功能变更、刻意删除与默认偏好调整。
- **严禁为了解决合并冲突而反改、削弱或删除队友已有的防回归测试断言**；若双方产品意图存在真实冲突，必须先请用户拍板再落地。
- 合并完成后按模块核对 `git diff <theirs> HEAD`，确认未回退既有修复与默认偏好，并通过 `make check && make merge-parity && make race-changed && make build` 真机冒烟后再推送（跨大域并发重构补全仓 `make race`）。

## 常用命令速查

```bash
# L1：日常开发极速并发闭环（5-15s）
make check-fast

# L1/L2：改动子包定向竞态检测（2-10s；支持传包参数）
make race-changed

# L2：双模块并发无头单测（复用 Go 缓存）
make test

# 按需：仅跑 internal/app/shell 全量测试（多进程分片并发，~20-28s）
make test-shell

# 按需：离线 Go module proxy 冷构建 + 12 项外部依赖反例门禁（~4s）
make check-sdk

# L3：合并/推送前全量并发门禁 + 无头单测 + Windows 交叉编译 + 合并对齐体检
make check
make merge-parity

# CI 等价全量无缓存严检 / 全仓竞态 / 原生打包
make check-full
make race
make build

# 按需：8 屏无头视觉快照拼图 / 零干扰后台 E2E 冒烟 / 安装轻量 pre-push 钩子
make snapshots
python3 scripts/e2e/bg_driver.py smoke --out /tmp/plume-e2e-smoke
make install-hooks
```

## 检查点

- 新增或修改测试无固定 `time.Sleep`，且运行结果如实汇报（失败带输出、跳过明说跳过）。
- 合并或推送前 `make check` 全绿、`make merge-parity` 经复核无误、`git status` 无未追踪临时产物。

## 事实来源

- `Makefile`、`scripts/ci/check-fast.sh`、`scripts/ci/check.sh`、`scripts/ci/race-changed.sh`
- `scripts/ci/check-merge-parity.sh`、`scripts/ci/lib/check_merge_parity.py`
- `scripts/e2e/bg_driver.py`、`internal/app/shell/regression_ui_smoke_test.go`
- 相关 rule：[`../loop.md`](../loop.md)、[`../safety.md`](../safety.md)、[`mygo-runtime.md`](./mygo-runtime.md)
