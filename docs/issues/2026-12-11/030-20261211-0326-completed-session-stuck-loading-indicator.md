# `#030` 对话任务已完成但左侧边栏依然卡在蓝紫呼吸灯 Loading 状态

> **创建时间**：`2026-12-11 03:26`  
> **优先级**：**P0**  
> **状态**：`[x] 已修复`  
> **完成进度**：**`10 / 10`（`100.0%`）**  
> **关联模块**：`internal/core/agent/runtime/bgjobs`、`internal/app/sidebar/sessions`、`internal/app/sidebar/rail`、`internal/app/shell/turnctl`、`internal/app/shell/builtin`、`internal/app/shell/builtin/ops/sessioncards`

> **进度维护要求（Agent 必读）**：每完成并验证通过下方 TodoList 中的一项，必须立即勾选 `[x]`、同步更新上方「完成进度」计数与百分比；全部完成后必须同步更新 `docs/issues/todolist.md` 总览表与分项摘要状态。

## 1. 问题现象

主对话区任务与回答均已彻底生成完毕（底部已出现复制/重试/点赞操作栏、跟进建议词与空闲态发送按钮 `↑`，模型推演完全结束），但左侧边栏中的多个项目会话与聊天会话行左侧**依然持续闪烁蓝紫色呼吸圆点（`DrawPlumeBreathe` 运行中 Loading 态）**，既未切换为已完成状态，也未退回静态闲置圆点。

## 2. 源码级根因定位

经追踪 `turn_lifecycle.go` → `bgjobs` → `sidebar_session.go` → `sidebar_row_style.go` 全链路，定位到 **3 重叠加根因**：

1. **会话遗留后台常驻服务进程未被识别为 `standing=true`，导致 `BgJobs.PendingCount(sid) > 0` 永久劫持侧边栏运行态（最核心直接元凶）**：
   - `internal/app/sidebar/sessions/sidebar_session.go:138, 203-238`（`ComputeGroupStatusRollups`）：侧边栏在计算行状态时，不仅检查 `v.Cancel != nil`（模型回合在跑），还把 **`a.RT.Ext.BgJobs.PendingCount(s.ID) > 0` 无差别合并计入 `st.RunningCount++`（`GroupMarkRunning`）**！
   - `internal/app/sidebar/rail/sidebar_row_style.go:195, 286-297`：只要 `rollup.RunningCount > 0`，立即强制返回 `SidebarRowRunning` 并启动 `OnFrame` 绘制蓝紫呼吸圆点 `anim.DrawPlumeBreathe`，同时完全屏蔽下方的 `SidebarRowDone`。
   - 为什么任务结束了 `PendingCount(sid)` 仍 `> 0`？
     - 模型在验证网页/构建产物时常在后台启动本地静态服务器或守护进程（如 `python3 -m http.server 8123`、`npx serve`、自定义监听脚本），回合结束后未显式 `Kill`；
     - `internal/core/agent/runtime/bgjobs/serving.go:21, 33-80` 的 `ServingDetector` **仅当子进程向管道 `stdout` 刷出包含 `https?://` 的文本行时**才将 `entry.standing` 置为 `true`；
     - 而 Python 等进程在非 TTY 管道（`io.Pipe()`，`bgjobs/manager.go:229`）下**默认启用 4KB/8KB 全缓冲（Block Buffering）**，启动日志根本不会刷入管道（或很多服务仅输出 `Listening on :8123` 不含 `http://`）！
     - 更关键的是：`internal/core/agent/runtime/bgjobs/endpoints.go` 虽然已实现通过 OS 套接字扫描进程监听端口的 `snapshotOSListeners`，但**从未将「实测已在监听 TCP 端口」回写晋升为 `entry.standing = true`**，导致所有后台预览服务器在回合结束后永久贡献 `PendingCount > 0`，把侧边栏永久锁死在蓝紫呼吸灯 Loading 态！
2. **当前可见会话的「已完成」反馈被三处条件联手静默吞没**：
   - `internal/app/shell/turnctl/turn_lifecycle.go:296`：`if markDone && !deskwin.IsSessionVisible(a, view.Id)` —— 仅当会话**不可见**时才置 `a.SessionList.Completed[view.Id] = true`；
   - `internal/app/sidebar/rail/sidebar_row_style.go:198, 300`：`case !visible && rollup.HasDone:` —— 即使置了 `Completed`，只要该会话当前正在主窗格显示（`visible == true`），侧边栏也直接跳过 `SidebarRowDone`；
   - `internal/app/shell/builtin/ops/sessioncards/decorate.go:144` 与 `internal/plugin/builtin/ops/sessioncards/tracker.go:32`：`EffectiveClearDoneOnView()` 默认 `true`，当前可见会话在 `PublishTurnFinished` 瞬间不会呈现任何完成态标识。
3. **`PublishTurnFinished` 事件桥接漏通知 `kit.DomainSidebar`**：
   - `internal/app/shell/builtin/event_bridge.go:238-245`：`PublishTurnFinished` 仅触发 `notifyDomains(s, kit.DomainPlugins, kit.DomainOverlays)`，漏掉了 `kit.DomainSidebar`，导致依赖侧边栏信号重算的装饰卡片状态存在刷新滞后，直至下一次鼠标悬停或切会话才被动重绘。

## 3. 修复方案与状态语义规范

1. **严格解耦「模型推演 Loading 态」与「后台托管进程运行态」**：
   - 左侧边栏的蓝紫呼吸灯 `SidebarRowRunning`（`DrawPlumeBreathe`）**仅代表模型推演回合正在执行（`v.Cancel != nil` / 子智能体活跃推演中）**；当主会话及子智能体推演回合全部结束（`v.Cancel == nil`）后，即使会话仍留有后台进程，侧边栏也**绝不能继续显示模型 Loading 呼吸灯**，而必须正常进入已完成态（`SidebarRowDone`）或静态就绪态。
2. **双管齐下完善 `bgjobs` 常驻服务自动晋升 `standing=true`**：
   - 扩充 `bgjobs/serving.go` 识别无协议头的常见监听日志（如 `Serving HTTP on ... port 8123`、`Listening on :8123`、`0.0.0.0:8123`）；
   - 将 `bgjobs/endpoints.go` 的 OS 监听端口探测与 `jobEntry.standing` 打通：一旦检测到后台子进程已实际绑定并监听本地端口（或主回合已结束且进程仍在后台静默驻留超过阈值），自动标记 `standing = true` 并回调 `notifyChanged`，同步确保对话尾区交付卡等不因预览服务未关而被永久阻塞。
3. **补齐完成态视觉闭环与 `DomainSidebar` 实时刷新**：
   - 在 `event_bridge.go:238-245` 的 `PublishTurnFinished`（及审批变更通知）中补齐 `kit.DomainSidebar`；
   - 优化完成态展示生命周期：后台非当前可见会话完成后清晰常驻完成标识（绿勾/完成态样式）直至用户切入查看；当前可见会话回合刚完成时亦准确退出 Loading 并呈现干净的完结态，彻底告别「任务已完、侧栏还在呼吸转圈」的错觉。

## 4. 逐项执行 TodoList（共 10 项 · 当前 `10 / 10` · `100.0%`）

### Phase A：侧边栏 Loading 状态解耦与事件域补齐（4 项）
- [x] **A1**：修改 `internal/app/sidebar/sessions/sidebar_session.go`（`ComputeGroupStatusRollups` 与单行状态聚合），将 `BgJobs.PendingCount(s.ID) > 0` 从触发 `SidebarRowRunning`（蓝紫呼吸灯）的条件中剥离，确保 `v.Cancel == nil`（且无活跃推演子会话）时立即退出模型 Loading 呼吸态。
- [x] **A2**：在 `internal/app/sidebar/rail/sidebar_row_style.go` 中核查 `resolveSidebarRowVisualState` 状态优先级：`PendingApproval` > `Running (真实模型推演中)` > `Failed/UnreadError` > `Done (已完成)` > `Idle`，确保后台驻留进程不会遮蔽 `SidebarRowDone`。
- [x] **A3**：修改 `internal/app/shell/builtin/event_bridge.go:238-245`，在 `PublishTurnFinished` 及关联会话卡片状态变更处补齐 `kit.DomainSidebar` 信号通知，保证回合结束同帧刷新侧边栏行视觉与停钟。
- [x] **A4**：核查并优化 `internal/app/shell/turnctl/turn_lifecycle.go:296` 与 `internal/app/shell/builtin/ops/sessioncards/decorate.go:144` 的完成态收敛策略，确保所有结束推演的会话 100% 脱离呼吸动画并清晰呈现完结反馈（且动画帧循环 `OnFrame` 在非 `Running` 态严格停止，零后台空转 CPU）。

### Phase B：`bgjobs` 常驻服务识别与 OS 端口监听晋升（3 项）
- [x] **B1**：增强 `internal/core/agent/runtime/bgjobs/serving.go` 的 `ServingDetector`，支持无 `http://` 前缀的标准监听输出（如 `Serving HTTP on ... port <N>`、`Listening on :<N>`、`127.0.0.1:<N>` / `[::]:<N>`）。
- [x] **B2**：打通 `internal/core/agent/runtime/bgjobs/endpoints.go` 与 `manager_ops.go`：当 OS 端口扫描确认某运行中后台命令进程树正在 `LISTEN` 本地 TCP 端口时，自动晋升 `entry.standing = true` 并触发 `m.notifyChanged(sessionID)`，解决非 TTY 管道缓冲（如 `python3 -m http.server` 零 stdout 刷出）导致 `PendingCount` 永不归零的问题。
- [x] **B3**：确认 `Transcript` 末尾交付卡（`BlockingBg`）在后台预览服务晋升 `standing=true` 后立即可正常结算展示，不被预览进程卡死。

### Phase C：先红后绿回归测试与双主题真机核验（3 项）
- [x] **C1**：在 `internal/core/agent/runtime/bgjobs/` 新增无 `http://` 输出及静默缓冲监听端口进程的 `PendingCount` 归零单测（先红后绿）。
- [x] **C2**：在 `internal/app/sidebar/sessions/` 与 `internal/app/shell/` 新增「主回合启动后台进程 → 主回合完成 → 断言侧边栏立即退出 `SidebarRowRunning` 呼吸态并停钟、切换/后台完成准确显示 `Done`」端到端单测。
- [x] **C3**：运行 `GOWORK=off go test -trimpath=false -race ./internal/core/agent/runtime/bgjobs/... ./internal/app/sidebar/... ./internal/app/shell/...` 与 `make check-fast` 全绿，更新本文档进度至 `10 / 10 (100.0%)` 并同步 `docs/issues/todolist.md`。
