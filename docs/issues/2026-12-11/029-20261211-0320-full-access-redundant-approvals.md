# `#029` 开启「完全访问」(`PermissionFull`) 后仍频繁弹出授权确认卡片

> **创建时间**：`2026-12-11 03:20`  
> **优先级**：**P0**  
> **状态**：`[x] 已修复`  
> **完成进度**：**`12 / 12`（`100.0%`）**  
> **关联模块**：`internal/plugin/builtin/web/browser`、`internal/core/workspace/approval`、`internal/core/workspace`、`internal/plugin/builtin/ops/image`、`internal/core/agent/tools`

> **进度维护要求（Agent 必读）**：每完成并验证通过下方 TodoList 中的一项，必须立即勾选 `[x]`、同步更新上方「完成进度」计数与百分比；全部完成后必须同步更新 `docs/issues/todolist.md` 总览表与分项摘要状态。

## 1. 问题现象

用户在底部输入栏已将权限模式显式切换为红色的 **「完全访问」**（`agent.PermissionFull`），但智能体在执行任务过程中（例如调用内置浏览器 `browser_act(eval)` 读取本地开发页画布像素、`browser_open` 打开本地预览页、携带 `"escalate": true` 执行命令、读取工作区外参考图片或修改常规开发配置）依然频繁中断推演并弹出人工审批卡片（其中 `eval` 与 `escalate` 甚至仅允许「允许一次」而无「始终允许」，导致每一步循环调用都要人工点击同意）。

## 2. 源码级根因定位

经对全仓全部 `tc.Approve(...)` 调用链与 `approval` 审批矩阵逐一审计，定位到 **4 条绕过 `PermissionFull` 的断层链路**：

1. **内置浏览器插件完全忽略 `tc.Permission == agent.PermissionFull`（最高频直接元凶）**：
   - `internal/plugin/builtin/web/browser/tools.go:169-204`：`browser_act` 的 `eval` 动作无条件硬编码调用 `tc.Approve(..., AllowAlways: false)`，既未检查 `tc.Permission == agent.PermissionFull`，也禁止记住会话级授权，导致模型每次执行页面测量脚本必弹窗。
   - `internal/plugin/builtin/web/browser/tools.go:70`：`browser_open` 在 `!mgr.IsOriginApproved(sessID, origin)` 时直接 `tc.Approve`，忽略 `PermissionFull`。
   - `internal/plugin/builtin/web/browser/tools.go:147, 353`（`checkPageApproved`）：页面发生跨域或端口跳转后，每次 `click`/`type`/`screenshot`/`console` 均再次拦截弹窗，忽略 `PermissionFull`。
2. **`approval.EvaluateBash` 在判定 `PermissionFull` 前提前短路 `escalate == true`**：
   - `internal/core/workspace/approval/matrix.go:187-203`：先执行 `if escalate { return Decision{NeedAsk: true, Sandbox: SandboxFullAccess, AllowAlways: false} }`，随后才进入 `switch perm { case PermissionFull: ... }`！
   - 当模型习惯性在 `bash` / `monitor` 参数中附带 `"escalate": true`（请求脱离沙箱）时，尽管 `PermissionFull` 本身就运行在 `SandboxFullAccess` 无沙箱模式，仍被前置 `if escalate` 误拦截并强制弹出仅支持「允许一次」的提权卡（同类前置拦截亦存在于 `internal/core/agent/risk_approval.go:154`）。
3. **内置图片工具读取工作区外文件绕过统一 `approval.EvaluateRead` 矩阵**：
   - `internal/plugin/builtin/ops/image/tool_refs.go:253-273`：当读取路径不在工作区内且命中 `AlwaysAllow` 失败时，未走 `approval.EvaluateRead`（其在 `PermissionFull` 下对非机密文件直接放行），而是直接调用 `tc.Approve` 弹窗。
4. **`write`/`edit` 与 `bash` 对常规开发路径的 `MustAskHuman` 判定不对称**：
   - `internal/core/workspace/policy.go:63-106, 313-324`（`CheckWrite`）将 `/usr/local`、`/opt`、`~/.gitconfig` 等标记为 `MustAskHuman: true`，在 `matrix.go:118` 中即便是 `PermissionFull` 也会弹窗；而同一路径经 `bash` 工具在 `risk_assess.go:88` 中仅标为 `Risky: true`（`PermissionFull` 直接静默放行），造成模型用内置 `edit` 工具反而比跑 `bash` 更容易弹窗。

## 3. 安全边界裁决（「完全访问」放行范围 vs 不可妥协红线）

在 `PermissionFull`（且非只读 Plan 模式 `!tc.EffectiveReadOnly`）下，应实现**真正的零冗余打扰全自动闭环**，同时严守宿主机最高危安全底线：

- **`PermissionFull` 必须静默自动放行（不再弹窗）**：
  1. 内置浏览器 `browser_open`、`browser_act`（含 `eval`、跨域跳转后操作）对非内网云元数据（`169.254.169.254` 等 SSRF 黑名单除外）及 `file://`（非机密凭证路径）的访问；
  2. `bash` / `monitor` 携带 `escalate: true`（只要命令本身未命中下述硬红线 `MustAsk`）；
  3. `ops/image` 等内置工具读取工作区外常规图片/文件（统一收口走 `approval.EvaluateRead`）；
  4. 常规开发目录与工具配置（非开机自启/Shell 注入后门）的文件读写与 MCP/LSP/扩展安装调用。
- **即使在 `PermissionFull` 下也必须保留硬拦截或强确认的安全底线**：
  1. **应用自身数据目录保护**：对 Plume `<DataDir>` 的写入/篡改，以及对 `auth.json`、`providers.json` 等自身凭据文件的读取（硬拒绝 `Denied`）；
  2. **高危凭证读取与持久化后门写入**：读取 `~/.ssh/id_*`、`~/.aws/credentials`、`~/.gnupg`、系统 Keychain 等私钥凭据，或篡改 `~/.zshrc`、`~/.bashrc`、`~/Library/LaunchAgents`、Git Hooks 等宿主持久化自启入口（保留 `MustAskHuman: true`）；
  3. **远端生产服务器执行与用户显式安全策略**：SSH 远端命令执行（当连接配置未开启免审时）及用户显式配置的 `PreToolUse: ask` 钩子规则。

## 4. 逐项执行 TodoList（共 12 项 · 当前 `12 / 12` · `100.0%`）

### Phase A：内置浏览器 `PermissionFull` 免审打通与 SSRF 底线保留（4 项）
- [x] **A1**：修改 `internal/plugin/builtin/web/browser/tools.go` 中 `browser_open`（`:70` 附近），在 `!tc.EffectiveReadOnly && tc.Permission == agent.PermissionFull` 且目标 URL 未命中云元数据/机密 `file://` 黑名单时自动记入或视同 Origin 已授权，免弹确认卡。
- [x] **A2**：修改 `internal/plugin/builtin/web/browser/tools.go` 中 `checkPageApproved`（`:353` 附近），在 `!tc.EffectiveReadOnly && tc.Permission == agent.PermissionFull` 时对合法跳转后的当前页面直接放行。
- [x] **A3**：修改 `internal/plugin/builtin/web/browser/tools.go` 中 `browser_act` 的 `eval` 分支（`:169-204`），在 `!tc.EffectiveReadOnly && tc.Permission == agent.PermissionFull` 时直接放行页面脚本执行；在 `PermissionAuto` 默认模式下为同一 Origin 提供会话级「始终允许该站点执行脚本」选项（消除单轮几十次测量反复点「允许一次」的痛点）。
- [x] **A4**：校验 `browser_open` / `checkPageApproved` 对 `file://` 协议路径同步调用 `approval.EvaluateRead` 机密凭证保护，防止借浏览器绕过 `~/.ssh` 或 `<DataDir>` 读取禁令。

### Phase B：`approval` 矩阵 `escalate` 顺序修正与跨工具一致性收口（5 项）
- [x] **B1**：修改 `internal/core/workspace/approval/matrix.go:187-203`（`EvaluateBash`），调整判定优先级：先校验 `DataDir`/私钥硬红线与 `MustAsk` 破坏性后门命令；若未命中且 `perm == PermissionFull && !readOnly`，即使 `escalate == true` 也直接返回 `Decision{NeedAsk: false, Sandbox: SandboxFullAccess}`。
- [x] **B2**：同步检查并修正 `internal/core/agent/risk_approval.go:154` 等所有处理 `escalate` 标志的旁路分支，确保与 `approval.EvaluateBash` 在 `PermissionFull` 下语义 100% 一致。
- [x] **B3**：修改 `internal/plugin/builtin/ops/image/tool_refs.go:253-273`，移除手写工作区外直接 `tc.Approve` 的旁路逻辑，统一委托 `approval.EvaluateRead(tc.Scope, path, approval.PermissionMode(tc.Permission))` 裁决。
- [x] **B4**：对齐 `internal/core/workspace/policy.go`（`CheckWrite`）与 `internal/core/workspace/approval/risk_assess.go` 的分级：将持久化后门/凭证路径（Shell RC、`LaunchAgents`、`.git/hooks`、`~/.ssh` 等）保持 `MustAskHuman: true`，将非后门类常规路径降为 `Risky: true`（使 `PermissionAuto` 仍询问、`PermissionFull` 静默放行，消除 `edit` 与 `bash` 行为倒挂）。
- [x] **B5**：核查 `internal/plugin/runtime/capimpl/{exec_approval.go,workspace_guard.go}` 与 `internal/core/agent/tools/ext/{tool_mcp.go,tool_lsp.go}`，确认宿主插件/MCP 工具在 `PermissionFull` 下无遗漏的硬编码弹窗点。

### Phase C：权限矩阵全覆盖单测与集成回归（3 项）
- [x] **C1**：在 `internal/core/workspace/approval/` 与 `internal/plugin/builtin/web/browser/` 新增表驱动先红后绿回归单测，覆盖 `PermissionFull` × `{browser_open, browser_act(eval), 跨域跳转, bash(escalate=true), 工作区外读图, 常规文件写}` 全部断言 `ApproveCalls == 0`，且 `{读 ~/.ssh/id_rsa, 写 ~/.zshrc, 读写 <DataDir>}` 100% 仍被拦截或要求人工确认。
- [x] **C2**：确认 `tc.EffectiveReadOnly == true`（Plan 草案只读模式）即便底层会话设为 `PermissionFull` 也绝不越权放行写操作、脚本执行或 `eval`。
- [x] **C3**：运行 `GOWORK=off go test -trimpath=false -race ./internal/core/workspace/... ./internal/core/agent/... ./internal/plugin/...` 与 `make check-fast` 全绿，更新本文档进度至 `12 / 12 (100.0%)`（`docs/issues/todolist.md` 由批次收官统一同步）。
