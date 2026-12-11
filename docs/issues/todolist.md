# Plume 缺陷与性能问题修复总清单（TodoList）

> **最后更新时间**：`2026-12-11 20:45`  
> **最新基线**：`HEAD=bfa53150` / `github.com/egoist/mygo@v1.0.0-beta.8`（初始排查基线：`HEAD=2f455a5b` / `mygo@v1.0.0-beta.4`；Plume 仓库侧全部 31 项可修复缺陷 `#001`–`#021`、`#024`–`#033` 已 100% 闭环，其中 `2026-12-11` 新增 `#028`–`#033` 共 6 项 `63/63` 已完成全量门禁与零干扰后台 E2E 2× 双主题验收并合入 `bfa53150`，全仓反恶意压行、UI 组合与后端契约门禁保持 0 违规零豁免硬约束）  
> **目录与命名规范**：按日期分目录归档，独立 Issue 详情统一存放于 `docs/issues/YYYY-MM-DD/NNN-YYYYMMDD-HHMM-<slug>.md`（连续序号 + 创建日期时间 + 语义短名）  
> **问题统计**：共 **33 项已核实任务**（`P0 × 19` / `P1 × 9` / `P2 × 5`）—— **Plume 仓库侧全部 31 项可修复缺陷已修复并验收通过（`#001`–`#021`、`#024`–`#033`，本仓待办 0 遗留；`#028`–`#033` `63/63 · 100.0%` 已合入 `bfa53150`）**，其余 **2 项待 MyGo 上游修复**（`#022` 编辑器挂载读语言、`#023` 跨 goroutine 语言读取误记，均致切换语言整窗重建，33/33 项均已明确归档收口）；另有 **1 项**（`VibrancyHUD` 默认毛玻璃）经源码核验排除单列，转入文末性能背景附注。

---

## 总览索引表

| 序号 | 日期时间 | 优先级 | 状态 | 修复提交 | 问题标题 | 核验结论 | 详情文档 |
|---|---|---|---|---|---|---|---|
| `#001` | `2026-12-09 09:34` | **P1** | `[x] 已修复` | `a20e1ea8` / `a8c4fe9e` | 左侧边栏展开/收起毛玻璃「白切」与水平色差断层 | 已核实并验收 PASS（明暗 × 毛玻璃 4 组合零白切断层） | [001-20261209-0934-sidebar-toggle-white-clip.md](2026-12-09/001-20261209-0934-sidebar-toggle-white-clip.md) |
| `#002` | `2026-12-09 09:34` | **P0** | `[x] 已修复` | `206f9b08` | 模型选择菜单及全仓 5 处弹层 Hover 选择态失效 | 已核实并验收 PASS（5 处弹层零冒泡门控 + 双主题真机实证） | [002-20261209-0934-model-menu-hover-highlight.md](2026-12-09/002-20261209-0934-model-menu-hover-highlight.md) |
| `#003` | `2026-12-09 09:34` | **P1** | `[x] 已修复` | `8ee91684` | 输入框上方浮动交互卡入退场 0 动效、稳态闪动与压盖 | 已核实并验收 PASS（常驻宿主微动效 + 0 重建 + 留白联动） | [003-20261209-0934-floating-approval-card-motion-flicker.md](2026-12-09/003-20261209-0934-floating-approval-card-motion-flicker.md) |
| `#004` | `2026-12-09 09:34` | **P0** | `[x] 已修复` | `056ae4cd` | 对话流式输出整段白闪重淡、跨步闪跳与 `\uXXXX` 错解 | 已核实并验收 PASS（行身份 0 重建 + 前缀护栏 + `\uXXXX` 根治） | [004-20261209-0934-stream-output-flash-jump.md](2026-12-09/004-20261209-0934-stream-output-flash-jump.md) |
| `#005` | `2026-12-09 10:15` | **P0** | `[x] 已修复` | `a20e1ea8` / `a8c4fe9e` | 全站 6 处 `el.Mask(LinearGradient)` 触发 CPU 软件 `ClipMask` 与 Metal 管线停顿致 30fps 卡顿 | 已核实并验收 PASS（6 处清零 + AST 门禁 + 真机 `clipMasker=0`） | [005-20261209-1015-gradient-mask-cpu-clipmask-30fps.md](2026-12-09/005-20261209-1015-gradient-mask-cpu-clipmask-30fps.md) |
| `#006` | `2026-12-09 10:18` | **P0** | `[x] 已修复` | `a20e1ea8` / `a8c4fe9e` | 侧边栏收起/展开动画 CPU 飙升 500%+ 及全仓大容器逐帧 `LivePose(Transform)` 裁剪退化 | 已核实并验收 PASS（CPU 峰值 -98% + 全仓大容器治理与守卫） | [006-20261209-1018-sidebar-toggle-500pct-cpu-transform-clip.md](2026-12-09/006-20261209-1018-sidebar-toggle-500pct-cpu-transform-clip.md) |
| `#007` | `2026-12-09 10:18` | **P2** | `[x] 已修复` | `056ae4cd` | 右侧 150KB 超大 Markdown 预览高速首次滚动 CoreText/ICU 断行尖刺 | 已核实并验收 PASS（超帧 3→0、`max -48.2%`、ICU 样本 -61.5%） | [007-20261209-1018-markdown-preview-icu-break-spike.md](2026-12-09/007-20261209-1018-markdown-preview-icu-break-spike.md) |
| `#008` | `2026-12-09 10:55` | **P0** | `[x] 已修复` | `d3cb92f0` | 升级 `github.com/egoist/mygo` 从 `v1.0.0-beta.4` 至 `v1.0.0-beta.8` | 已核实并验收 PASS（全仓 `vet`/单测/Windows 编译/真机全绿） | [008-20261209-1055-upgrade-mygo-v1-beta8.md](2026-12-09/008-20261209-1055-upgrade-mygo-v1-beta8.md) |
| `#009` | `2026-12-09 12:54` | **P0** | `[x] 已修复` | `6a726eb9` / `117f7997` | 点击同意审批后浮动审批卡下坠盖死输入框并向上拖影飘移（含对话流跳滚） | 已核实并验收 PASS（受控退场占位 + 冻结锚定 + 单一联合高度源 + 待办接力零压盖跳滚） | [009-20261209-1254-approval-card-exit-ghost-drag.md](2026-12-09/009-20261209-1254-approval-card-exit-ghost-drag.md) |
| `#010` | `2026-12-09 12:54` | **P1** | `[x] 已修复` | `f53a950c` / `117f7997` | 全站下拉菜单退场「惨白空壳」残影、动效样式割裂（`subagents` 下拉已转需求 `#003` 移除） | 已核实并验收 PASS（35ms/40ms 完整携内容淡出 + 75ms 卸载零白壳 + 统一 `DropdownChevron`） | [010-20261209-1254-dropdown-menu-motion-style-unification.md](2026-12-09/010-20261209-1254-dropdown-menu-motion-style-unification.md) |
| `#011` | `2026-12-09 12:54` | **P2** | `[x] 已修复` | `db1db716` / `117f7997` | 流式运行状态栏换句原地叠字、`tok/s` 读数硬裁切与工具胶囊切换残影 | 已核实并验收 PASS（旧句快照零叠字 + `tok/s` 无硬裁 + 工具胶囊切换零重影） | [011-20261209-1254-running-status-text-crossfade-overlap-and-clip.md](2026-12-09/011-20261209-1254-running-status-text-crossfade-overlap-and-clip.md) |
| `#012` | `2026-12-09 13:38` | **P0** | `[x] 已修复` | `daa22a1d` / `9c922a5f` | Agent 流式输出期间滚动滚动条/滚轮卡顿、反拉抖动与交互不自然 | 已核实并验收 PASS（5 重根因 + `v.hs.clear()` 根治 + 集成修复回底按钮刷新，4 交互全绿） | [012-20261209-1338-streaming-scroll-jank-and-fight.md](2026-12-09/012-20261209-1338-streaming-scroll-jank-and-fight.md) |
| `#013` | `2026-12-09 14:46` | **P0** | `[x] 已修复` | `8ed9022f` | 流式刚结束长会话向上滚动爆发高频回砸抖动、206px 假底端留白与滑块反跳 | 已核实并验收 PASS（清除 `v.want` + 僵尸 `ItemSlack` 清零 + `scrollbarStabilizer` 0 反跳，120 条会话实机 20 步 0 回砸） | [013-20261209-1446-post-stream-bottom-snapback-jitter.md](2026-12-09/013-20261209-1446-post-stream-bottom-snapback-jitter.md) |
| `#014` | `2026-12-09 15:25` | **P1** | `[x] 已修复` | `ac407d5a` | 默认毛玻璃态下左侧边栏上下边缘与右侧顶栏横向标签左右边缘虚化全部丢失 | 已核实并验收 PASS（L2 `atoms/edgefade` 纯 GPU `ColorEffect` 真 Alpha 柔化，4/4 组合穿透全过，真机 `clipMasker=0 / waitLast=0`） | [014-20261209-1525-vibrancy-edge-fades-missing.md](2026-12-09/014-20261209-1525-vibrancy-edge-fades-missing.md) |
| `#015` | `2026-12-09 17:04` | **P0** | `[x] 已修复` | `c9d22b97` | 内置浏览器 `browser_open` 建页与右侧面板重绘触发 macOS 主线程 AB-BA 死锁致整应用永久卡死 | 已核实并验收 PASS（解锁再读 + 原子 `IsLoading` + 异步懒重载，5 轮 `-race` 与真机 5 标签并发 0 死锁） | [015-20261209-1704-browser-open-main-thread-deadlock-hang.md](2026-12-09/015-20261209-1704-browser-open-main-thread-deadlock-hang.md) |
| `#016` | `2026-12-09 16:55` | **P0** | `[x] 已修复` | `9c642177` / `f3c9e434` | 子智能体运行胶囊落点错误、数据刷新 0 帧瞬移左上角与展开/取消惨白空壳硬切 | 已核实并验收 PASS（迁入对话流尾区 `ItemAgentStatus` + 文档流原地单容器弹簧，22 帧展开/收起 Header 0.000px 位移、0 空壳 0 瞬移 + 四大家族联动） | [016-20261209-1655-agent-status-island-placement-teleport-and-morph.md](2026-12-09/016-20261209-1655-agent-status-island-placement-teleport-and-morph.md) |
| `#017` | `2026-12-09 16:56` | **P1** | `[x] 已修复` | `b5e0ef24` | 主设置弹窗及全站 3 处常驻模态窗关闭退场毛玻璃/遮罩死锁与末帧断崖硬切 | 已核实并验收 PASS（`BindDialogBackdropRepaint` 接入 3 处常驻模态窗 + 退场曲线对齐，16ms×18 帧平滑退场末帧 0.7–1.1%、收敛 0 残雾） | [017-20261209-1656-modal-dialog-backdrop-exit-freeze-snap.md](2026-12-09/017-20261209-1656-modal-dialog-backdrop-exit-freeze-snap.md) |
| `#018` | `2026-12-09 20:54` | **P1** | `[x] 已修复` | `d86b6ee8` / `f49f400d` | 子智能体胶囊跨回合漂移与左侧蓝色激活竖条冗余、运行态计划卡片未默认收起且展开裁切标题 | 已核实并验收 PASS（0 蓝竖条 + 按 `RoundIdx` 独立锚定与独立计时 + 非 Draft 默认收起 + 3 条 Substeps 防标题裁切） | [018-20261209-2054-status-round-anchoring-selbar-and-plan-default-collapsed.md](2026-12-09/018-20261209-2054-status-round-anchoring-selbar-and-plan-default-collapsed.md) |
| `#019` | `2026-12-09 20:57` | **P1** | `[x] 已修复` | `b765393b` / `d86b6ee8` | 计划卡头与子智能体胶囊垂直居中对齐缺陷、全局圆角规范治理、主设置弹窗打开动效回归及计划进行态恢复 3×2 点阵脉冲加载动画 | 已核实并验收 PASS（2× 垂直居中偏差 `≤0.5px` + 全局克制圆角 + 3 模态窗双向 16ms 零阶跃零腰斩 + 3×2 六点脉冲点阵） | [019-20261209-2057-alignment-radius-scale-dialog-open-and-todo-pulse-loading.md](2026-12-09/019-20261209-2057-alignment-radius-scale-dialog-open-and-todo-pulse-loading.md) |
| `#020` | `2026-12-09 21:16` | **P0** | `[x] 已修复` | `727aa119` | 斜杠命令上拉菜单滚动失控反复弹顶闪崩与中文 IME 组合输入裂隙/漏筛/抢键严重缺陷 | 已核实并验收 PASS（常驻 Popover 20 次 Hover 挂载 `==1` 0 弹顶 + 非空 `/` IME 0 假空格裂隙/实时筛选/全 5 键 100% 礼让） | [020-20261209-2116-command-menu-scroll-reset-and-ime-composition-clash.md](2026-12-09/020-20261209-2116-command-menu-scroll-reset-and-ime-composition-clash.md) |
| `#021` | `2026-12-10 00:12` | **P0** | `[x] 已修复` | `3f04e5fb` | Windows 10 十会话高并发切会话卡顿、`PanelTrace` `O(N^2)` 冻屏与隐藏态 WebView2 截图死锁 | 已核实并验收 PASS（5 期治理：按会话版本 + `ui.Memo` 索引 + 截图超时门控 + 纯 Go `.gitignore` + 去 60FPS `guardLoop`；10/10 完结、切会话 `p50 -55%` / `max -69%`、单帧分配 -99.7%） | [021-20261210-0012-windows-concurrency-stall-and-hidden-screenshot-deadlock.md](2026-12-10/021-20261210-0012-windows-concurrency-stall-and-hidden-screenshot-deadlock.md) |
| `#022` | `2026-12-10 00:16` | **P2** | `[ ] 待上游修复` | — | MyGo `editor.View` / `editor.DiffView` 挂载时在构建体内读语言，切换语言整窗视图重建（上游） | 已核实（插桩 `langInBody` 置位栈 + 源码：`ui/editor/mount.go:66`、`diffmount.go:42`、`diffparts.go:60/146/160`），Plume 侧无无副作用绕法 | [022-20261210-0016-mygo-editor-mount-locale-read-window-rebuild.md](2026-12-10/022-20261210-0016-mygo-editor-mount-locale-read-window-rebuild.md) |
| `#023` | `2026-12-10 00:16` | **P2** | `[ ] 待上游修复` | — | MyGo 全局语言读取计数不分 goroutine，后台读取被记到主线程构建体，切换语言概率性整窗重建（上游） | 已核实（插桩按 goroutine 分栈抓到跨 goroutine 误记 + 源码：`internal/reactive/owner.go:352/362`、`outside.go:35`） | [023-20261210-0016-mygo-cross-goroutine-locale-read-misattributed.md](2026-12-10/023-20261210-0016-mygo-cross-goroutine-locale-read-misattributed.md) |
| `#024` | `2026-12-10 00:27` | **P2** | `[x] 已修复` | `20282907` / `901e2262`–`76152c4b` / `683961f4` | 原 400 行硬限时期遗留的代码压行问题排查与可读性恢复 | 已核实并验收 PASS（协同需求 `#009` 落地 Go AST 5 规则门禁与 36/36 自测，7 路垂直域公共封装降重清零全部 347 文件 / 1,487 处违规与 2 处 R5 语义重命名，基线清零实现全仓 1,707 生产文件 ≤650 行且 0 压行零豁免硬约束，全量门禁/109 包 `-race`/120FPS 4/4/真渲染回归全绿） | [024-20261210-0027-400-line-cap-line-packing-readability-audit.md](2026-12-10/024-20261210-0027-400-line-cap-line-packing-readability-audit.md) |
| `#025` | `2026-12-09 23:36` | **P0** | `[x] 已修复` | `b7b4c316` / `ac54d029` / `cba0d3fa` / `4f3973e2` / `17539794` / `fadaa0de` / `f25649ac` | 多智能体并发 7.3GB 内存/365% CPU 崩溃、计划卡与胶囊倒置压盖、过度设计蓝框违背 Arc 原版、步骤明细未默认收起及胶囊撞字 | 已核实并验收 PASS（8 并发压测 `TotalAlloc -95.3%` 至 `28.11MB`、`repeatHit=99.8%`、`ListTasks=0B`；3 组真机 Metal `sample` `waitLast=0/syncAtlas=0/clipMasker=0/main_thread_lstat=0`；双主题 2× 实机全 7 项硬指标 PASS） | [025-20261209-2336-multiagent-memory-explosion-plan-order-and-step-collapse.md](2026-12-09/025-20261209-2336-multiagent-memory-explosion-plan-order-and-step-collapse.md) |
| `#026` | `2026-12-10 06:26` | **P0** | `[x] 已修复` | `4d0351e8` | 运行态多智能体状态胶囊落位于思考行下方倒置与 `StateWorking` 残留蓝色转圈环 | 已核实并验收 PASS（拆离 `HasTail → ItemTail` 固化运行态 `ItemAgentStatus < ItemTail` 与空闲态 `ItemAgentStatus < ItemFooter`；3×2 六点呼吸脉冲点阵 0 蓝像素替代转圈环；5 项先红后绿回归与双主题 2× 实渲染全绿） | [026-20261210-0626-running-agent-capsule-order-and-spinner-removal.md](2026-12-10/026-20261210-0626-running-agent-capsule-order-and-spinner-removal.md) |
| `#027` | `2026-12-10 06:26` | **P0** | `[x] 已修复` | `4d14db51` | 侧边栏悬停卡片点击瞬间左上角闪屏复活、160ms 退场误杀隔壁行与点击后原行无响应 | 已核实并验收 PASS（三层状态机隔离 + `PressSidebarHoverCard` 保锚点无损退场 + 60ms 跨行接力 + 150ms 点击保护窗微移唤醒 + 估算高度消除假高度 224 跳动仅 `0.2px`；6 项先红后绿单测与整窗 2× 双主题 6 步实测 PASS） | [027-20261210-0626-sidebar-hover-card-flash-and-flaky-state-machine.md](2026-12-10/027-20261210-0626-sidebar-hover-card-flash-and-flaky-state-machine.md) |
| `#028` | `2026-12-11 03:20` | **P1** | `[x] 已修复` | `bfa53150` | 左侧边栏对话与项目列表行内容未绝对垂直居中 | 已核实并验收 PASS（**11/11 · 100.0%**：`mainBtn`/内层 `ui.Row` 改 `Height(Fill)`+`Align(Center)`、悬停槽改 `Top(0)/Bottom(0)`、胶囊补齐居中与 `LineHeight(1)`/`tnum`、单行标题收口 `1.2` 行高；先红后绿几何单测 `0.00 DIP` 偏移 + 2× 双主题后台 E2E 审图全过） | [028-20261211-0320-sidebar-row-vertical-centering.md](2026-12-11/028-20261211-0320-sidebar-row-vertical-centering.md) |
| `#029` | `2026-12-11 03:20` | **P0** | `[x] 已修复` | `bfa53150` | 开启「完全访问」(`PermissionFull`) 后仍频繁弹出授权确认卡片 | 已核实并验收 PASS（**12/12 · 100.0%**：内置浏览器 `open`/`checkPageApproved`/`act(eval)` 接入 `PermissionFull` 免审并保留 SSRF/`file://` 凭据保护、`EvaluateBash`/`risk_approval` 修正 `escalate` 判定序、`ops/image` 收口委托 `EvaluateRead`、`CheckWrite` 对齐分级；表驱动先红后绿单测与 `-race` 全绿） | [029-20261211-0320-full-access-redundant-approvals.md](2026-12-11/029-20261211-0320-full-access-redundant-approvals.md) |
| `#030` | `2026-12-11 03:26` | **P0** | `[x] 已修复` | `bfa53150` | 对话任务已完成但左侧边栏依然卡在蓝紫呼吸灯 Loading 状态 | 已核实并验收 PASS（**10/10 · 100.0%**：`SidebarRowRunning` 剥离 `BgJobs.PendingCount`、`PublishTurnFinished` 补齐 `DomainSidebar`、`bgjobs` 支持无协议头监听识别且 OS 端口 `LISTEN` 自动晋升 `standing=true`；回合完结同帧退呼吸停钟且不卡交付卡，先红后绿与 `-race` 全绿） | [030-20261211-0326-completed-session-stuck-loading-indicator.md](2026-12-11/030-20261211-0326-completed-session-stuck-loading-indicator.md) |
| `#031` | `2026-12-11 03:53` | **P0** | `[x] 已修复` | `bfa53150` | 切换会话时出现明显拖影及不自然的跨帧内容排版跳变状态 | 已核实并验收 PASS（**12/12 · 100.0%**：面板/停靠栏切会话瞬切门控 + 首帧几何预置 + 跨会话 `ComposerDockH` 世代隔离首帧 `Jump` + `flagExiting` 零残留 + `mode==2` 输入框常驻与 `richinput` 零叠字；15 帧 `0.0px` 蠕动回归、120FPS 4/4 与 2× 双主题连点切会话 E2E 审图全过） | [031-20261211-0353-session-switch-ghosting-and-unnatural-transition.md](2026-12-11/031-20261211-0353-session-switch-ghosting-and-unnatural-transition.md) |
| `#032` | `2026-12-11 03:56` | **P0** | `[x] 已修复` | `bfa53150` | 模型执行过程中后台任务 (`<background_job ...>`) 涌入并刷屏用户「排队消息」列表 | 已核实并验收 PASS（**11/11 · 100.0%**：`delivery` 专用后台通知槽 + 步骤边界 `Synthetic/MidTurn` 静默消费 + `bash_output`/`Kill` 自动 `Retract` + 强制 `Origin="background"` + 排队卡严格过滤仅渲染人类消息；4 后台任务零污染排队 UI 且零重复唤醒，`-race` 全绿） | [032-20261211-0356-background-job-flooding-user-queue-strip.md](2026-12-11/032-20261211-0356-background-job-flooding-user-queue-strip.md) |
| `#033` | `2026-12-11 03:56` | **P1** | `[x] 已修复` | `bfa53150` | 「排队消息」行右侧更多菜单 (`...`) 弹层缺少操作项文字文案 | 已核实并验收 PASS（**7/7 · 100.0%**：补齐 `Title` 并支持语言热切 + `commonMoreActions` 迁入 `infra/locales` + `overlay/menu.go` `Label→Title` 双层兜底 + 全仓 40 文件/91 处普查顺修 `delivery_popover.go`；可见 `tester.Texts()` 与 2× 双主题 E2E 审图全过） | [033-20261211-0356-queue-strip-more-menu-missing-item-titles.md](2026-12-11/033-20261211-0356-queue-strip-more-menu-missing-item-titles.md) |

---

## 真机 Metal 性能前后总对比表（`HEAD=a8c4fe9e` / `mygo@v1.0.0-beta.8`）

> **验收环境与口径（`2026-12-09 12:20`）**：隔离后台隐藏 `-tags=e2e` 原生 App Bundle（含最新 `beta.8` dylibs 与完整 Go 符号表，`1322×923` Retina `2644×1846` 大窗、默认开启 `VibrancyHUD`），加载长文写作会话样本与右侧 150KB 中英文混排 Markdown 文档，经 `sample <pid> 3 1` 与 60Hz 实测采帧，全 6 项场景 `raster.(*clipMasker)` / `raster.ClipMask` / `waitLast` 均严格归零；同期 `GOWORK=off make check`（407 项 `shell` 单测 + Windows 双模块交叉编译）、`make check-sdk`、`make race-changed`（32/32 改动子包）、`PLUME_PERF_STRICT=1 TestPerf120FPSBudgetsGate` 与浅/深双主题 Retina 逐帧视觉审计全部 **100% PASS**。

| 场景 | 优化前基线（`2f455a5b` / `beta.4`） | 优化后真机实测（`a8c4fe9e` / `beta.8`） | `clipMasker` / `waitLast` | 改善幅度 |
|---|---|---|---|---|
| **1. 右分割线 `panel-resizer` 100 步大幅往复拖拽** | `avg 33.0ms / p95 61.2ms / max 136.4ms / 30.3 FPS`；`~8,740` 样本 99% 在 `clipMasker` | 紧连续：`avg 12.77ms / p95 20.02ms / max 21.74ms / 78.3 FPS`；60Hz：**`avg 10.09ms / p95 15.20ms / max 16.23ms`**（`0/100 > 16.67ms`，CPU `31.1%/41.2%`） | **`0` / `0`** | max **-84.1%**、FPS **2.58×**、60Hz 零掉帧 |
| **2. 左分割线 `sidebar-resizer` 120 步拖拽** | `avg 17.3ms / p95 33.8ms / max 59.0ms`；`5,174` 样本 99% 在 `clipMasker` | 紧连续：**`avg 1.40ms / p95 3.75ms / max 6.27ms / 716.0 FPS`**；60Hz：`avg 3.40ms / p95 9.75ms / max 17.09ms`（CPU `11.3%/26.7%`） | **`0` / `0`** | 紧连续 avg **-91.9%** / max **-89.4%** |
| **3. 侧边栏连续 7 次收起/展开** | `91.2%` CPU 在 `clipMasker`，大窗 `500%+` CPU 尖峰 | 7 次交替收起↔展开实证，大窗+毛玻璃 CPU **`avg 4.2% / max 9.9%`** | **`0` / `0`** | CPU 尖峰 **-98%**，多核风暴根除 |
| **4a. 中栏长对话 180 步滚动（60Hz）** | `326` 样本 84% 在 `clipMasker`，`max 27.84ms` | **`avg 1.52ms / p95 4.59ms / max 8.84ms`**（`0/180 > 16.67ms`，CPU `6.4%/13.9%`） | **`0` / `0`** | max **-68.2%**，零掉帧 |
| **4b. 左侧边栏 160 步滚动（60Hz）** | `186` 样本 74% 在 `clipMasker` | **`avg 1.10ms / p95 3.52ms / max 16.00ms`**（`0/160 > 16.67ms`，CPU `5.5%/17.7%`） | **`0` / `0`** | 零掉帧、零 `clipMasker` |
| **4c. 右侧 150KB Markdown 180 步高速首次滚动（60Hz 冷启动）** | `max 21.54ms`，`3/180 > 16.67ms`，`ICU ubrk_open` 39 样本 | **`avg 3.43ms / p95 6.54ms / max 11.15ms`**（**`0/180 > 16.67ms`**），`ICU ubrk_open` 降至 **`15` 样本**（CPU `13.1%/25.0%`） | **`0` / `0`** | max **-48.2%**、超帧 `3→0`、ICU 样本 **-61.5%** |

---

## 分项摘要与验收清单

### `#001` 左侧边栏展开/收起毛玻璃「白切」与水平色差断层（`2026-12-09 09:34`｜P1｜`[x] 已修复`）
- **详情文档**：[001-20261209-0934-sidebar-toggle-white-clip.md](2026-12-09/001-20261209-0934-sidebar-toggle-white-clip.md)
- **核心现象**：展开/收起中途顶栏 42px（`RGB(233,233,229)`）与下方主体（发白至 `RGB(242,242,241)`，浅色白度最高叠至 96%、深色不透明度最高叠至 94.24%）出现明显水平色差断层；侧栏文字几乎原地不动被 `main-frame` 硬裁切。
- **关键定位**：`internal/app/sidebar/rail/sidebar_shell.go:254-283`（`body.DrawOver` 漏掉类似 `internal/app/shell/stage_view.go:93` 的 `!vibrancy.Peek()` 保护，`sidebar-content` 仅 `LivePose{X: -12*(1-op)}` 且与 `#006` 同处改动点）、`internal/ui/tokens/theme/palette.go:123, 177, 295-304`、`internal/app/shell/view.go:63-64`。
- **修复与验收（`a20e1ea8` / `a8c4fe9e`）**：
  - [x] 移除 `sidebar_shell.go:260-265` 在毛玻璃态的二次叠色 `DrawOver`。
  - [x] 联动 `#005`、`#006` 重构 `sidebar_shell.go:254-283` 展开/收起过渡，消除硬白切与水平断层，补明暗 × 毛玻璃四组合核验（`TestSidebarToggleVibrancyNoWhiteClipAndSmoothSlide` 4/4 PASS + 真机双主题 E2E 审计 PASS）。

### `#002` 模型选择菜单及全仓 5 处弹层 Hover 选择态失效（`2026-12-09 09:34`｜P0｜`[x] 已修复`）
- **详情文档**：[002-20261209-0934-model-menu-hover-highlight.md](2026-12-09/002-20261209-0934-model-menu-hover-highlight.md)
- **核心现象**：模型选择菜单（≥ 8 个模型开启搜索框时）鼠标悬停行时 `272K` 可切为 `☆` 但行背景透明无高亮，高亮永久锁死在第 0 行；同根缺陷实锤波及全仓 **5 处高频弹层**（模型菜单、通用模型选择器、`/` 命令菜单、`@`/`$` 补全、`Cmd+K` 命令面板）。
- **关键定位**：`mygo@v1.0.0-beta.4/ui/input.go:684-693`（`OnPointerMove` 不向上冒泡）+ `internal/ui/atoms/layout/native_scroll.go:104-109` + `internal/ui/molecules/overlay/popover.go:314`；5 处业务点为 `model_menu_view.go:302-312`、`kit/modelpicker/view.go:280-290`、`overlay/command_menu.go:250-260, 345`、`composer_autocomplete_ui.go:306-320, 347-358`、`overlays_cmdk.go:143-156, 232-238`。
- **修复与验收（`206f9b08`）**：
  - [x] 改用不依赖祖先 `OnPointerMove` 冒泡的统一键鼠防抢焦机制（`PointerHoverGate`），一次性修复全部 5 处弹层（含修复 `command_menu.go:250` 局部状态复位）。
  - [x] 补全 5 处弹层的 `ui.NewTester` 先红后绿回归测试（6 个新测试文件）与后台 E2E 双主题 hover 像素核验（模型菜单与 `Cmd+K` 均 PASS）。

### `#003` 输入框上方浮动交互卡入退场 0 动效、稳态闪动与压盖（`2026-12-09 09:34`｜P1｜`[x] 已修复`）
- **详情文档**：[003-20261209-0934-floating-approval-card-motion-flicker.md](2026-12-09/003-20261209-0934-floating-approval-card-motion-flicker.md)
- **核心现象**：审批/提问/插件浮动卡出现与消失均为 1 帧（`16.7ms`）硬切，退场伴随 2–4 帧残影回闪，稳态展示期间因插件刷新或排队变化原地闪动重建，且直接压盖对话流最末消息与工具胶囊。
- **关键定位**：`internal/app/chat/transcript/chat_follow_release.go:374-399`、`internal/app/chat/tools/chat_tools_approval.go:152-195, 211, 368-382`、`internal/ui/atoms/display/collapse.go:77-87`、`mygo@v1.0.0-beta.4/ui/transition.go:1155-1190, 1195-1219`、`internal/app/chat/transcript/cards/entry.go:101-114, 153-158`；同类波及 `chat_tools_ask.go:102`、`spawnsession/offer_card.go:55`、`chat_tools_plan.go:110`、`chat_composer.go:177-179`。
- **修复与验收（`8ee91684`）**：
  - [x] 浮动卡外层宿主改为常驻布局并配置专属底部轻浮上入 + `HasExit: true` 退场微动效（`FloatCardTransition`）。
  - [x] 从 `approvalBannerKey` 剥离 `pluginRev` 与 `extraCount`，改为卡片内部响应式订阅消除稳态重建闪动。
  - [x] 平滑衔接 `Bottom` 定位与对话流底部留白/遮罩联动，补多帧入退场与零重建回归测试（`floating_approval_card_regression_test.go`、`offer_card_motion_regression_test.go` 全绿）。

### `#004` 对话流式输出整段白闪重淡、跨步闪跳与 `\uXXXX` 错解（`2026-12-09 09:34`｜P0｜`[x] 已修复`）
- **详情文档**：[004-20261209-0934-stream-output-flash-jump.md](2026-12-09/004-20261209-0934-stream-output-flash-jump.md)
- **核心现象**：流式收尾瞬间已显示正文像素从 `10,146` 归零白闪并在 `233ms` 内整段重淡；正文切出工具调用时上方用户气泡单帧上跳 `12px`（Retina `24px`），且工具标题短暂露出吞掉反斜杠的 `2026u5e7412u6708...`。
- **关键定位**：`mygo@v1.0.0-beta.4/ui/virtual.go:536-540`、`flow.go:281-297`、`internal/app/chat/transcript/chat_reply_chunks.go:384-395`（漏剥离 `HasTail`、`ShowActions`/`IsTurnTail`/`IsLastRound`/`TurnStats`、`ThinkingLive`、`IsLastUser`）、`chat_reply_blocks.go:48-54`、`markdown/syntax/reveal.go:205-223`、`chat_follow_release.go:51-159`、`display/collapse.go:317`；`\uXXXX` 元凶位于 `internal/app/state/kit/helpers.go:336-382` 及同类点 `internal/app/shell/builtin/web/preview/bridge.go:85-127`。
- **修复与验收（`056ae4cd`）**：
  - [x] 在 `chat_reply_chunks.go:384-395` 完整剥离全部 4 类易变字段并改 `chat_transcript.go:316, 336` 为响应式读取，实现流式全周期行实例 0 重建。
  - [x] 为 `markdown.Stream` 增加已展示前缀防 `At = 0` 重淡兜底（`RevealState.SeedShown` / `StreamFrom`），并平滑新工具组首帧高度接入（`RevealEntrance`）。
  - [x] 同步修复 `kit/helpers.go:336-382` 与 `web/preview/bridge.go:85-127` 的 `\uXXXX` 流式反转义，补齐 5 组先红后绿回归测试。

### `#005` 全站 6 处 `el.Mask(LinearGradient)` 触发 CPU 软件 `ClipMask` 与 Metal 管线停顿致 30fps 卡顿（`2026-12-09 10:15`｜P0｜`[x] 已修复`）
- **详情文档**：[005-20261209-1015-gradient-mask-cpu-clipmask-30fps.md](2026-12-09/005-20261209-1015-gradient-mask-cpu-clipmask-30fps.md)
- **核心现象**：拖拽 `panel-resizer` 跌至 **`30.3 FPS`**（`avg 33.0ms` / `p95 61.2ms` / `max 136.4ms`）；中栏与侧栏稳态滚动 **`74%–84%` CPU** 耗在 `raster.(*clipMasker)`；全仓共 6 处生产挂载点均真触发 8 核软件光栅化与 Metal `r.waitLast()` 同步阻塞，且旧门禁 `TestNoProductionMaskLinearGradient` 漏检新 API `.Mask(`。
- **关键定位**：`mygo@v1.0.0-beta.4/internal/gpu/{gpu.go:440-467,transform.go:60-95,248-285}`、`internal/raster/clipmask.go:45-57,111-134`、`internal/gpu/metal/metal.go:1117-1124`；Plume 6 处业务挂点：`chat_transcript.go:241`、`sidebar_shell.go:84-87`、`sidebar.go:292`、`sidebar.go:317`、`panel_header.go:191`（`panel_header_tabs.go:114`）、`subagents/panel_detail.go:130`；漏检门禁 `internal/app/shell/model_menu_perf_test.go:26-61`（`L33`）。
- **修复与验收（`a20e1ea8` / `a8c4fe9e`）**：
  - [x] 移除全站全部 6 处生产 `el.Mask(LinearGradient)`：不透明底色区改纯 GPU 渐变叠加条，毛玻璃侧栏区改硬件整数 `s.ClipInset` 无 Mask 兼容方案。
  - [x] 升级 `model_menu_perf_test.go:26-61` 为 AST 门禁同步禁止生产代码使用 `.Mask(` 与 `ui.Mask{`，并完成真机 B 组性能复测（全部 6 场景 `clipMasker=0 / waitLast=0`，拖拽 60Hz 零掉帧 / 紧连续 `78.3 FPS`）与明暗 × 毛玻璃截图核验 PASS。

### `#006` 侧边栏收起/展开动画 CPU 飙升 500%+ 及全仓大容器逐帧 `LivePose(Transform)` 裁剪退化（`2026-12-09 10:18`｜P0｜`[x] 已修复`）
- **详情文档**：[006-20261209-1018-sidebar-toggle-500pct-cpu-transform-clip.md](2026-12-09/006-20261209-1018-sidebar-toggle-500pct-cpu-transform-clip.md)
- **核心现象**：侧边栏展开/收起动画期间 CPU 飙升 **`500%+`**，火焰图 **`91.2%`** CPU 样本耗在 `raster.(*clipMasker)`；虽纯平移本身不置 `c.moved=true`，但逐帧浮点平移与 `#005` 侧栏 Mask 叠加击穿缓存，且移除 Mask 后仍存在多层分数裁剪破 `analyticClip()` 与全仓多处真 `Scale` / 尾部退回 flat 大容器隐患。
- **关键定位**：`internal/app/sidebar/rail/sidebar_shell.go:254-283`（`:268-275`）；全仓 Sibling 真隐患含真 `c.moved=true` 缩放容器（`overlays_lightbox.go:248-252`、`chat_composer_fit.go:381-385`、`motion.go:353-366`）、尾部退回 flat 滑切（`sidebar_body_slide.go:244, 325-346`、`market_tab_slide.go:201, 260-280`）及橡皮筋越界（`native_scroll.go:170-179, 255-261`、`docgrid_viewport.go:78-98`、`panel_header.go:167-176`）。
- **修复与验收（`a20e1ea8` / `a8c4fe9e`）**：
  - [x] 联动 `#005` 与 `#001` 移除/重构 `sidebar_shell.go:268-275` 的整树逐帧分数 `LivePose{X}`（连续 7 次收起/展开大窗 CPU 降至 `avg 4.2% / max 9.9%`，`clipMasker=0`）。
  - [x] 治理 `overlays_lightbox.go`、`chat_composer_fit.go` 等真 `c.moved=true` 缩放容器，以及 `sidebar_body_slide` / `market_tab_slide` / `native_scroll` / `docgrid_viewport` / `panel_header` 等大容器逐帧分数平移隐患并补 `TestNoLargeContainerTransformClipDegradation` AST 防回归守卫。

### `#007` 右侧 150KB 超大 Markdown 预览高速首次滚动 CoreText/ICU 断行尖刺（`2026-12-09 10:18`｜P2｜`[x] 已修复`）
- **详情文档**：[007-20261209-1018-markdown-preview-icu-break-spike.md](2026-12-09/007-20261209-1018-markdown-preview-icu-break-spike.md)
- **核心现象**：150KB 超大 Markdown 预览高速首次滚动时，180 帧中有 **3 帧出现 `16–21.5ms` 掉帧尖刺**，火焰图 **39 samples** 落在 macOS CoreText/ICU `ubrk_open` → `icu::RuleBasedBreakIterator`。
- **关键定位**：`internal/app/panel/preview/panel_preview_text.go:21-36`、`internal/app/panel/preview/entry.go:192, 215-246`（`WrapCode = true` + `Overscan(1)`）、`internal/ui/engines/markdown/chunks.go:39-107, 168-192, 243-293`、`mygo@v1.0.0-beta.4/internal/text/coretext_darwin.go:1071-1168, 1406, 1493-1496`。
- **修复与验收（`056ae4cd`）**：
  - [x] 补齐 `RowStyle`/`Box` `s.Width(s.Fill)` 与 `style.Basis(0)` 短路 75% 冗余 CoreText 扫描，并调优超大文档（`>= 48KB`）`Overscan(3)` 与 `WrapCode = false`。
  - [x] 用真实 150KB 中英文混排 + 多代码块文档完成真机冷启动 180 帧复测（`avg 3.43ms / p95 6.54ms / max 11.15ms`，`0/180 > 16.67ms`，ICU 样本 39→15）与无头回归测试。

### `#008` 升级 `github.com/egoist/mygo` 从 `v1.0.0-beta.4` 至 `v1.0.0-beta.8`（`2026-12-09 10:55`｜P0｜`[x] 已修复`）
- **详情文档**：[008-20261209-1055-upgrade-mygo-v1-beta8.md](2026-12-09/008-20261209-1055-upgrade-mygo-v1-beta8.md)
- **核心收益**：跨 `beta.5`~`beta.8` 带来布局引擎提速 ~37× 且 0 分配（`#3088`）、`ui.List` 流式测量 3→1 次且分配降 ~85%（`#3159`/`#3160`）、修复 macOS `AnimationFrameRate` 拖慢滚动/输入（`#3018`）、修复 `el.Size()`/`Truncated()`/`InView()`/`Transitioning()` watch 泄漏（`#3037`）与滚区移动鼠标多余重绘（`#3126`）、虚拟列表 `KeepOffset(v)` / 滚轮不倒退 / `Selectable` 跨行选字 / 动画 `ScrollTo` 自动让位（`#2994`/`#3043`/`#3123`/`#3153`），以及 macOS 15 WebKit JSC GC 崩溃修复（`#3141`）、元素绑定释放（`#3055`）、`Dynamic`/`FocusBind`/`RichText`/`ObserveInput`(IME)/`terminal`/`ShapeText` 多项稳定性修复。
- **边界约束**：`beta.5`~`beta.8` **并未**解决 `#005`/`#006` 的 `el.Mask(LinearGradient)` 与 `Transform` 传染 CPU `clipMasker`，也未改变 `#002` 的 `OnPointerMove` 不冒泡；Plume 侧 `#001`–`#007` 均已独立根治。
- **关键定位**：`go.mod:5, 9-10`（`mygo v1.0.0-beta.4` → `v1.0.0-beta.8`，保持 `satin-mygo v0.2.1` 且 `pkg/go.mod` 零第三方依赖）；全仓 `s.Tracks`/`TrackList` 0 引用零破坏；核心适配 `beta.5` `#3017` 新增的 `mygo vet` / `Tester.Untracked` 视图构建体直读窗口响应式值检查。
- **修复与验收（`d3cb92f0`）**：
  - [x] 升级 `go.mod` / `go.sum` 至 `v1.0.0-beta.8`，逐处规范修复 `beta.5` `#3017` 新增的 `mygo vet` 与 `Tester.Untracked` 告警及 2 处真实行为回归（`ext_hub_plugins.go`、`resize_anchor.go`）。
  - [x] 与 `#001`–`#007` 并行合入后跑通全量 `make check`、`make check-sdk`、`make race-changed`、`TestPerf120FPSBudgetsGate` 与真机 Metal + 双主题 E2E 联合验收（150KB 预览缩放 `0.0px` 漂移，全部 PASS）。

### `#009` 点击同意审批后浮动审批卡下坠盖死输入框并向上拖影飘移（含对话流跳滚）（`2026-12-09 12:54`｜P0｜`[x] 已修复`）
- **详情文档**：[009-20261209-1254-approval-card-exit-ghost-drag.md](2026-12-09/009-20261209-1254-approval-card-exit-ghost-drag.md)
- **核心现象**：点击「以后不再问」同意审批后，审批卡片第 1 帧瞬间下坠 `+296px` 盖死底部输入框（`f_0372`–`f_0373`），随后连续 9 帧（`150ms`，`f_0372`–`f_0380`）以高 `ZIndex` 半透明整卡幽灵从 `Y≈86%` 反向向上飘移横扫过全部 10 行待办列表回到 `Y≈55.5%`；同期对话流在 `f_0373` 猛然上跳 `180–200px` 再回弹；折叠态点击重展开时（`f_0208`/`f_0307`）存在 2–3 帧短暂压盖上方「等待你的确认」。
- **关键定位**：`internal/app/chat/transcript/chat_follow_release.go:378-397`（`s.Position(s.Absolute)` + `s.Bottom` + `ZIndex(35)`）+ `mygo@v1.0.0-beta.8/ui/transition.go:1343` & `layout.go:146-150`（`flagExiting` 不占流式空间致父槽高坍塌为 `0px`）+ `internal/app/chat/composer/chat_composer.go:111, 144, 151` & `todo_card.go:130-145`（待办瞬出 `+310px`）+ `internal/app/chat/transcript/cards/entry.go:170-176, 188-215`（`SmoothFloatingDockBottom` 弹簧拽飞退场卡 + `EffectiveFloatingDockHeight` 双重计费）；同类波及提问卡（`chat_tools_ask.go:102`）、插件询问卡（`spawnsession/offer_card.go:55`）、空会话计划卡（`chat_tools_plan.go:110`）。
- **修复与验收（`6a726eb9` / `117f7997`）**：
  - [x] 改造 `chat_follow_release.go` 与浮卡宿主为受控退场生命周期（退场期保高度不坍塌、`IgnoreInput(true)`、冻结退场 `Bottom` 不随 `dockH` 反拉），并协调 `chat_composer.go` 待办恢复接力过渡。
  - [x] 重构 `cards/entry.go` 的 `EffectiveFloatingDockHeight` 为单一联合高度源，消除双重计费跳滚与展开态短压盖。
  - [x] 补全「审批卡 + 10 项 TodoList → 点击同意」逐帧 `ui.NewTester` 回归测试（`TestApprovalExitZeroGhostDropDragAndScrollJumpWithInlineTodos` 等 3 组全 PASS）与双主题后台 E2E 终验 PASS。

### `#010` 全站下拉菜单退场「惨白空壳」残影、动效样式割裂与子 Agent 面板生硬切换（`2026-12-09 12:54`｜P1｜`[x] 已修复`）
- **详情文档**：[010-20261209-1254-dropdown-menu-motion-style-unification.md](2026-12-09/010-20261209-1254-dropdown-menu-motion-style-unification.md)
- **核心现象**：点击切换子 Agent 关闭下拉菜单瞬间，内部菜单项 1 帧蒸发清空，残留「惨白圆角空盒」带投影悬空淡出 5 帧（`~167ms`）；顶栏触发器 0 帧销毁重建导致箭头开关极度不对称（打开顺滑旋转、关闭 0 帧硬切回 `⌄`）、头像硬跳换位、灰底闪消；正文切换「上半硬切、下半重淡入」；手写行常驻灰底粘连、蓝勾不占位导致右侧元数据错位 `~21px`、缺按下态与键盘导航；全站 **38 处 `overlay.Popover`** 两极分裂（3 处 `NoExit:true` 硬消 vs 35+ 处 160ms 惨白空壳）、触发器箭头 4 套实现不统一。
- **关键定位**：`mygo@v1.0.0-beta.8/ui/transition.go:1569-1584`（`leaveLayer` 先 `e.leaveChildren(l.root)` 删光菜单项再 `e.startExit(l.root)` 播 `160ms` 空壳退场）+ `internal/ui/molecules/overlay/popover.go:105-119, 174-216, 388` + `internal/app/shell/builtin/collab/subagents/panel.go:113-133, 250-332` + `panel_detail.go:33-104` + `internal/ui/molecules/overlay/menu.go` + `internal/ui/molecules/form/select.go`。
- **修复与验收（`f53a950c` / `117f7997`；`subagents` 下拉已由需求 `#003` `92054557` 彻底移除）**：
  - [x] 在 `internal/ui/molecules/overlay/` 实现受控 `Open` 完整内容退场生命周期（关闭 `IgnoreInput(true)` + 纯 GPU 优雅收起后再卸载，实机 35ms/40ms 中帧携内容淡出、75ms 尾帧卸载，零惨白空壳与 `clipMasker=0`），沉淀统一 `MenuItemShell` / `MotionPreset` / `ClosePolicy` / `WidthMode` 与结构插槽。
  - [x] 升级 `overlay.MenuItem`（`ReserveCheckSlot` 固定右勾槽、透明选中底 + `Gap(2)` + 五态微动效与键盘/防抢焦），抽出全站统一 `DropdownChevron`（0°↔180° 对称旋回）并收敛全站 `Popover` 与 `form.Select`。
  - [x] `subagents/panel.go` 与 `panel_detail.go` 协同需求 `#003`（`92054557`）彻底移除右侧筛选下拉菜单并升级为纯净 AI Mascot 单智能体详情头；`TestPopoverControlledExitRetainsFullContentNoWhiteShell` 与实机浅/深双主题退场抓帧全 PASS。

### `#011` 流式运行状态栏换句原地叠字、`tok/s` 读数硬裁切与工具胶囊切换残影（`2026-12-09 12:54`｜P2｜`[x] 已修复`）
- **详情文档**：[011-20261209-1254-running-status-text-crossfade-overlap-and-clip.md](2026-12-09/011-20261209-1254-running-status-text-crossfade-overlap-and-clip.md)
- **核心现象**：两段录屏均复现底部流式状态行换句原地交叉叠字（英文叠英文 / 英文叠中文）及工具胶囊「正在更新待办 → 更新待办 >」原地叠影；速率读数 `6.3 tok/s` 首现时连续 6 帧硬切字符笔画（`6.3 tok,` → `6.3 tok/` → 半截 `s`）；工具汇总追加图标瞬间运行行单帧骤暗、新工具胶囊首帧短暂压盖运行行。
- **关键定位**：`internal/app/state/anim/motion_swap.go:27-29, 99-128, 157-173`（`±2.5px` 同步进出且 `plumeAnimatedText` 未快照旧句）+ `internal/app/chat/tools/chat_tools_swap.go:108` + `internal/app/state/anim/motion_readout.go:66-101`（`300ms` 线性 `Width(g*w)` + `Overflow(Clip)` 硬裁）+ `internal/app/chat/running/chat_running_view.go:214-234`。
- **修复与验收（`db1db716` / `117f7997`）**：
  - [x] 为 `PlumeSwapText` 增加旧句快照隔离并改错峰/净滚出过渡，彻底消除换句与工具胶囊叠字（`TestPlumeSwapTextZeroOverlapAndSnapshotIsolation`、`TestToolCapsuleDoneSwapNoDoubleTextOverlap` PASS）。
  - [x] 优化 `PlumeReadout` 展开动效消除 `tok/s` 硬断字（纯 GPU 零 `el.Mask`，`TestPlumeReadoutNoHardClipOnFirstAppearAndClose` PASS），消除运行行重挂单帧骤暗与首帧压盖。

### `#012` Agent 流式输出期间滚动滚动条/滚轮卡顿、反拉抖动与交互不自然（`2026-12-09 13:38`｜P0｜`[x] 已修复`）
- **详情文档**：[012-20261209-1338-streaming-scroll-jank-and-fight.md](2026-12-09/012-20261209-1338-streaming-scroll-jank-and-fight.md)
- **核心现象**：Agent 高速流式输出内容时，用户拖动滚动条黏滞卡顿且滑块随内容增长比例撕裂、从指尖漂移甚至被反拉回底；外接鼠标滚轮 150ms 滑行刚动 1–2 帧即被中途腰斩顿挫；离底向上回看历史时仍有明显掉帧卡顿；右缘快手抓滚动条易抓空误选字。
- **关键定位**：`internal/ui/atoms/layout/scroll_thumb.go:230-241, 318-338`（`jumpScrollY` 双调 `ScrollElement.ScrollTo` + `st.ScrollTo` 触发双重 `e.layout()`、`PointerPress` 未解除 `FollowEnd`、旧 `dragStartTravel` × 暴涨 `maxY` 比例撕裂、右缘等 `opacityAnim > 0.12` 抓空）+ `internal/ui/atoms/layout/native_scroll_driver.go:19-25, 115-138`（`setPos` 双调 `ScrollTo` 且 `syncFromState` 被流式偏移变化每帧误杀 `wheelGlide`）+ `internal/app/chat/transcript/chat_follow_release.go:51-168`（滚离底部后仍 60fps 强改 `pinnedHSig` 致整列与滚动条每 16ms 全量重排）+ `internal/app/chat/transcript/chat_transcript.go:138, 209-233`（`Overscan(1)` 过浅、`listItemsMemo` 缺失致 `v.hs.clear()` 反向踹底与离底冗余 Watch）。
- **修复与验收（`daa22a1d` / `9c922a5f`）**：
  - [x] 已在 `daa22a1d` 合入双重 `ScrollTo` 移除、首帧 `HoldPlace()` 解除 `FollowEnd`/`Returning`、滑块 1:1 映射、滚轮滑行保护、`listItemsMemo` 结构相等防 `v.hs.clear()`、离底暂停 60fps `pinnedHSig` 与 `Overscan(2)`；并在 `9c922a5f` 补齐 `releaseFollow` 打断回底滑行同步 `bumpWindow()` 与 `away` 订阅保护（`TestBackToLatestButtonPositionAndGlide` 转绿）。
  - [x] 已结合 `#013`（`8ed9022f`）在同构 120 条记录长会话样本下通过全量无头回归（`TestStreaming012*`）、严格 120FPS 性能预算（`SuperLongContextScroll120FPS avg=0.15ms p95=0.29ms max=0.60ms`）与真机后台 E2E 20 步滚轮实测（0 回砸、0 假留白）。

### `#013` 流式刚结束长会话向上滚动爆发高频回砸抖动、206px 假底端留白与滑块反跳（`2026-12-09 14:46`｜P0｜`[x] 已修复`）
- **详情文档**：[013-20261209-1446-post-stream-bottom-snapback-jitter.md](2026-12-09/013-20261209-1446-post-stream-bottom-snapback-jitter.md)
- **核心现象**：`14:46` 录屏（录于 `27e83929` 旧构建，120 条消息长会话刚于 `0.8s` 前完成 `turn end`）显示原地触控板向上滚时触发连续 22 轮 `±298→±2px` 及随后 `±340 / +594→-522 / +740→-534px` 狂暴上下回砸；且回砸与底端 `206px` 纯白假底端留白 100% 因果绑定，直到滚过未测量大块行触发两次重测将留白归零后，抖动才彻底消失；同时附带滑块滞后 1 帧反跳与滚入未测量大块行时滑块骤缩并反向下跳（`258→209px` 下跳 `+77px`、`209→169px` 下跳 `+69px`）。
- **关键定位**：`internal/app/chat/transcript/chat_transcript.go` + `chat_follow_release.go` + `chat_reply_blocks.go`（MyGo `ui.List` 残留 `v.want`、同帧 Dock 增长与长文拆块竞态、过期僵尸 `ItemSlack` 未回收、0–1s `followTail` 空转锁高）+ `mygo@v1.0.0-beta.8/ui/heights.go:56-62`（动态均高估算突变）+ `internal/ui/atoms/layout/scroll_thumb.go` / `scroll_gesture.go`。
- **修复与验收（`8ed9022f`）**：
  - [x] 在 `chat_transcript.go` / `chat_follow_release.go` / `chat_reply_blocks.go` 清除 MyGo `v.want`（`ScrollTo(-1, 0)` + `followReleaseGen` 拦截过期延迟 `ScrollToEnd`）、阻断同帧 Dock 增长与拆块重排竞态、自动清零过期僵尸 `ItemSlack` 并终止 0–1s `followTail` 空转锁高；同构 120 条记录会话（`48ms`/`250ms`/`800ms` 延迟）实测 570–576 对锚点 **0 次回砸、0 假底端留白**。
  - [x] 在 `internal/ui/atoms/layout/` 新增 `scrollbarStabilizer`（`scroll_gesture.go` + `scroll_thumb.go` + `native_scroll.go`），数学保证上滚跨未测量大块行滑块反向下跳从 `+82.0 DIP`（+164px）降至 **`0.0 DIP`**、单帧最大收缩限幅 `≤ 6.0 DIP`；真机 120 条会话 20 步上滚滑块单调从 `y=1342 → 982`、**0 反跳、0 回砸**。

### `#014` 默认毛玻璃态下左侧边栏上下边缘与右侧顶栏横向标签左右边缘虚化全部丢失（`2026-12-09 15:25`｜P1｜`[x] 已修复`）
- **详情文档**：[014-20261209-1525-vibrancy-edge-fades-missing.md](2026-12-09/014-20261209-1525-vibrancy-edge-fades-missing.md)
- **核心现象**：默认开启 `VibrancyHUD` 毛玻璃下，左侧边栏「聊天」滚动列表的顶部与底部（及 L1/L2 吸顶槽顶缘）与右侧面板顶栏横向标签条的左/右边缘均退化为生硬直角裁切（最左标签文字直接被劈成半截），原本平滑的上下/左右边缘渐隐虚化全部消失。
- **关键定位**：`a20e1ea8` 移除全站 6 处 `Element.Mask(LinearGradient)` 时，2 处实底区保留纯 GPU 渐变条，但其余 4 处落在 `VibrancyHUD` 毛玻璃外框上的渐隐被直接短路关闭：`internal/app/sidebar/rail/sidebar.go` 与 `internal/app/panel/frame/panel_header_tabs.go`（顺查另发现 3 处毛玻璃插件侧栏滚动列表）。
- **修复与验收（`ac407d5a`）**：
  - [x] 新增 L2 原子包 `internal/ui/atoms/edgefade`（纯 GPU `ui.ElementEffect` + `ColorEffect` 真 Alpha 边缘柔化着色器，零 `Element.Mask` / 零 `clipMasker` / 零 `waitLast()`），一次性恢复左侧边栏上下 + L1/L2 吸顶槽、右侧顶栏横向标签左右边缘及 3 处毛玻璃插件侧栏（`ssh` / `pullrequests` / `pluginsurface`）真 Alpha 平滑柔化。
  - [x] 通过 `TestNoProductionMaskLinearGradient`、`TestSidebarToggleVibrancyNoWhiteClipAndSmoothSlide` 4/4、`TestVibrancyEdgeFadesSidebarAndPanelTabsAllModes` 4/4、明暗 × 毛玻璃开/关 4 组合实机 Retina 截图与点击穿透实测，以及真机默认毛玻璃并发 4 路驱动 Metal `sample` 2 轮并集验证（`clipMasker=0 / waitLast=0 / syncAtlas=0`，CPU 均值 `22.2%` / 峰值 `28.6%`）。

### `#015` 内置浏览器 `browser_open` 建页与右侧面板重绘触发 macOS 主线程 AB-BA 死锁致整应用永久卡死（`2026-12-09 17:04`｜P0｜`[x] 已修复`）
- **详情文档**：[015-20261209-1704-browser-open-main-thread-deadlock-hang.md](2026-12-09/015-20261209-1704-browser-open-main-thread-deadlock-hang.md)
- **核心现象**：Agent 调用 `browser_open` 打开本地开发页且右侧已展示内置浏览器面板时，右侧顶部出现标签页但视口纯白，整个桌面应用 CPU 降至 `0.2%` 永久冻死无响应；实时 `sample` 抓证 `com.apple.main-thread` 1556/1556 样本 100% 阻塞于 Go `_pthread_cond_wait`。
- **关键定位**：**双 AB-BA 主线程死锁**——① **直接元凶**：`internal/plugin/builtin/web/browser/manager_ops.go:13-42, 85-111`（`ListTabs`/`TabInfoByID`/`SwitchTab` 全部 3 处持 `m.mu.Lock()` 调 `tabToInfo` → `handle.IsLoading()` → `mygo_page.go:223` → `mygo/loop.go:96-109` `onMain()` 同步等主线程，而主线程重绘 `panel.go:50, 138, 155` 或 `OnWillNavigate` 调 `IsOriginApproved` 抢 `m.mu.Lock()` 直接睡死）；② **同包潜伏第 2 死锁**：`manager.go:193, 303-328` 后台 `OpenTab` 置 `tab.creating=true` 调 `NewPage` 等主线程，同时 `panel.go:156-161` 主线程同步调 `ResolveHandle(lifeCtx)` 死等 `<-tab.createDone`（附带主线程帧内 `pg.Eval` 重入风险）。
- **修复与验收（`c9d22b97`）**：
  - [x] 彻底禁止 `Manager` 持 `m.mu` 调任何 `PageHandle`/`BrowserDriver` 方法（先解锁再读）并把 `mygoPage.IsLoading()` 改为无锁原子快照读（零 `mygo.onMain` 往返）；为 `TabInfo` 暴露 `Creating`，严禁 `panel.go` 等主线程视图构建体同步调 `ResolveHandle`/等 `<-waitCh` 及帧内同步 `pg.Eval`，LRU 卸载标签切回改为去重后台异步重载。
  - [x] 补齐模拟主线程队列并发双死锁回归测试（`manager_deadlock_test.go` + `browser_deadlock_test.go`），`go test -race -count=5` 双包全绿，真机后台连续开启 5 标签并发加载 + 20 次切换/刷新 + 20 次无障碍树读取单次最慢 17.5ms、零死锁零卡顿。

### `#016` 子智能体运行胶囊落点错误、数据刷新 0 帧瞬移左上角与展开/取消惨白空壳硬切（`2026-12-09 16:55`｜P0｜`[x] 已修复`）
- **详情文档**：[016-20261209-1655-agent-status-island-placement-teleport-and-morph.md](2026-12-09/016-20261209-1655-agent-status-island-placement-teleport-and-morph.md)
- **核心现象**：胶囊错误挂在底部悬浮输入框上方而非对话流上下文尾部（流式运行状态行位置）；60fps 录屏实证 4/6 轮展开期间只要子智能体工具状态一刷新，整张展开卡片 0 帧瞬移至窗口左上角 `(24, 26)` 压盖交通灯与侧边栏，点击取消再 0 帧闪回原位；展开/收起过程存在 67–100ms 惨白空壳、首尾帧文案硬切与末行被底栏劈半截。
- **关键定位**：`internal/app/shell/builtin/collab/subagents/plugin.go:35` & `cards.go:219-292`（挂在 `BuildComposerAbove`）+ `internal/app/chat/composer/chat_composer.go:172-178`（外层 `ui.Dynamic` 订阅 `DomainChat`/`DomainPlugins`/`inputFocusedSig` 致点击与刷新整树销毁重建）+ `internal/ui/molecules/agentplan/status/status_morph.go:40, 60-65, 109, 124`（重建首帧 `anchorEl.Bounds()` 为零回退 `(12, 12)` 瞬移左上角 + `innerSize` 首帧漏订阅 + 异构 Header 与隐身 `pill` 切换硬切）。
- **修复与验收（`9c642177` / `f3c9e434`）**：
  - [x] 将子智能体状态胶囊迁入主会话对话流上下文尾部独立稳定行 `ItemAgentStatus`（与流式运行状态行同尾区，身份仅绑 `sessionKey` 零重建），收敛 `chat_composer.go` 过度订阅，并在 `f3c9e434` 完整接通 `#005` 四大家族 `Variant`（胶囊簇 + 展开列表 + 右侧单智能体详情头）。
  - [x] 改为文档流原地单一容器临界阻尼弹簧舒展（恒定圆角 + 共享 Header 行 + 错拍淡入 + 完整 5 行/可滚 6 行零硬裁），2x 逐帧审计（展开 22 帧 + 刷新 6 帧 + 收起 22 帧，双主题）实测卡片锚定 `(24.00, 50.30)`、Header 位移严格 `0.000px`、高度 `36→326.6px` 非线性收敛、0 惨白空壳、0 文案硬切、0 左上角瞬移、0 圆币脏圈。

### `#017` 主设置弹窗及全站 3 处常驻模态窗关闭退场毛玻璃/遮罩死锁与末帧断崖硬切（`2026-12-09 16:56`｜P1｜`[x] 已修复`）
- **详情文档**：[017-20261209-1656-modal-dialog-backdrop-exit-freeze-snap.md](2026-12-09/017-20261209-1656-modal-dialog-backdrop-exit-freeze-snap.md)
- **核心现象**：主设置弹窗关闭退场期间（8 轮全复现），前 5–6 帧全屏毛玻璃背景 100% 死锁在满浓度纹丝不动（`0%` 淡出），倒数第 2 帧卡片残 `28.5%` 叠在死白磨砂上，末帧 `16.7ms` 单帧断崖蒸发、底层锐度暴增 `9.2×`。
- **关键定位**：MyGo 1.0 Retained Mode 迁移后，`internal/app/settings/dialog/settings.go:139-170`、`internal/app/desktop/overlays/overlays_cmdk.go:101-118`、`internal/app/panel/skinstudio/panel_skin_studio.go:115-141` 3 处常驻模态遮罩缺少退场期 `backdrop.Repaint()` 唤醒（`IgnoreInput`/`AccessHidden` 仅标 `dirtyAccess` 不标 `dirtyRedraw`），叠加 `internal/ui/tokens/theme/scale_fade.go:178` 退场未做 `startPending` 首帧对齐与末帧陡峭断崖。
- **修复与验收（`b5e0ef24`）**：
  - [x] 在 `internal/ui/tokens/theme/dialog_backdrop.go` 与 `scale_fade.go` 封装 `BindDialogBackdropRepaint` 并一次性接入 `Settings` / `Cmd+K` / `SkinStudio` 全部 3 处常驻模态窗，同时补齐退场首帧起点对齐与柔和收敛曲线。
  - [x] 补齐 3 处模态窗先红后绿回归测试；2x 逐帧审计（16ms×18 帧，浅/深双主题）实测设置遮罩 `1.000→0.797→0.608→0.437→0.301→0.197→0.125→0.064→0.027→0.008→0`、卡片同步 `1.000→0.896→...→0.010→0`，`Cmd+K` 与皮肤工坊同曲线平滑衰减，0 连续多帧死锁、末帧 0.7–1.1%（远低于 15%）、真机收敛后 0 残雾。

### `#018` 子智能体胶囊跨回合漂移与左侧蓝色激活竖条冗余、运行态计划卡片未默认收起且展开裁切标题（`2026-12-09 20:54`｜P1｜`[x] 已修复`）
- **详情文档**：[018-20261209-2054-status-round-anchoring-selbar-and-plan-default-collapsed.md](2026-12-09/018-20261209-2054-status-round-anchoring-selbar-and-plan-default-collapsed.md)
- **核心现象**：① 灵动岛展开列表选中行左侧存在多余的蓝色竖条破坏对齐美感；② 第 1 轮已完成的 8 个子智能体胶囊在后续新回合（第 2/3 轮 `Thinking...`）中一路漂移到最新对话下面，且新回合开子智能体后跨轮混算总耗时成数小时；③ 自动执行/运行态计划卡片默认整张展开占据屏幕，且 9 条 Substeps 铺开把当前步骤标题上半截顶出裁切边界。
- **关键定位**：`internal/ui/molecules/agentplan/status/status_card_body.go:143-152`（`rowKey+"-selbar"`）+ `internal/app/chat/transcript/chat_reply_chunks.go:363-365` & `internal/app/shell/builtin/collab/subagents/cards.go:223-228`（全局单一 `ItemAgentStatus(RoundIdx=-1)` 与未按回合过滤）+ `internal/app/chat/transcript/cards/todo_card.go:249-252`（`initialOpen = true`）& `internal/ui/molecules/agentplan/plan_step_row.go:98-110`。
- **修复与验收（`d86b6ee8` / `f49f400d`）**：
  - [x] 删除 `status_card_body.go` 左侧蓝色激活竖条（2× Retina 蓝竖条像素扫描 `== 0`）；扩展 `TranscriptStatusContributor` 按 `ToolCallID`/`CreatedAt` 精确归属各对话回合 `RoundIdx` 独立锚定与独立计时（实测第 1 轮 8 项 `4m31s` 稳留第 1 轮下方，第 2 轮无胶囊，第 3 轮零旧胶囊漂移且新任务从 `0s` 计时）。
  - [x] 非 Draft 态（`Running`/`Paused`/`Done`）计划卡片默认收起（仅 `StatusDraft` 草案审批默认展开）；展开态单步默认最新 3 条 Substeps 并支持展开全部，当前步骤标题 100% 完整零裁切，双主题 2× 逐帧审计与全量门禁 PASS。

### `#019` 计划卡头与子智能体胶囊垂直居中对齐缺陷、全局圆角规范治理、主设置弹窗打开动效回归及计划进行态恢复 3×2 点阵脉冲加载动画（`2026-12-09 20:57`｜P1｜`[x] 已修复`）
- **详情文档**：[019-20261209-2057-alignment-radius-scale-dialog-open-and-todo-pulse-loading.md](2026-12-09/019-20261209-2057-alignment-radius-scale-dialog-open-and-todo-pulse-loading.md)
- **核心现象**：① 计划卡片头右侧 `1/4 ⌄` 顶在最上方未垂直居中，且内嵌卡片套用 `22px` 大弹窗圆角显得过于臃肿不和谐；② 子智能体运行胶囊整行视觉重心下沉、5 个子元素水平中轴不齐，胶囊/卡片圆角同样偏大；③ `#017` 修复关闭后，主设置弹窗「打开」反而变得生硬不自然；④ 计划进行中步骤左侧的转圈 spinner 观感不适，需换回旧版 TodoList 的 3×2 六点呼吸脉冲点阵加载动画。
- **关键定位**：`internal/ui/molecules/agentplan/plan_card.go:86, 245`（`s.Radius(p.RDialog)` + `s.Align(s.Start)`）+ `internal/ui/tokens/theme/palette.go:63-79`（全站圆角分层治理）+ `internal/ui/molecules/agentplan/status/status_island.go:198-214, 269, 302` & `status_mascots.go:160` & `status_text.go:92, 232`（`headerRow` `Height(36)` 溢出 `1px` 上下边框净高 `34px` 致整行下沉 `1px` + 5 元素中轴未对齐）+ `internal/app/settings/dialog/settings.go:168, 198-204` & `internal/ui/tokens/theme/dialog_backdrop.go:11-19` & `scale_fade.go:164, 190-195`（`DialogBackdropBlur` 引发 Metal `int32(radius)` 4 级离散阶跃硬跳 + `startPending` 延迟首帧后旧 `c.After(200ms)` 提前腰斩卸载 `card.Effect(nil)`）+ `internal/ui/molecules/agentplan/plan_glyphs.go:108`（复原 `d8839e6d^:todo_card_mark.go:605-632` 的 `drawTodoPulseMatrix`）。
- **修复与验收（`b765393b` / `d86b6ee8`）**：
  - [x] 建立并落地全站克制圆角规范（`RXS=6 / RSM=8 / RBtn=10 / RCard=14 / RDialog=18 / RBubble=18 / RPill=999`），内嵌计划卡改用 `RCard` 且底部 `2px` 进度条左起点 `29px >= RCard*2` 零弯角裁切；计划卡头改为 `s.Align(s.Center)`，修复子智能体胶囊去边框净高溢出并校准 5 元素中轴（2× Retina 偏差全部 `[-0.50px, +0.50px]`）。
  - [x] 主设置弹窗恢复恒定模糊半径 `4` + 连续 `Opacity(cur)` 并修复 `startPending` 定时器腰斩（80ms 重首帧 `open backdrop 0.071→1.000` / `card 0.118→1.000` 零腰斩）；Settings/Cmd+K/SkinStudio 打开首帧 `0.070–0.077`、关闭末非零帧 `0.7%–1.1%`、末帧 `0.000` 双向 16ms 逐帧审计 PASS。
  - [x] 将 `agentplan/plan_glyphs.go` 的 `StepActive` 替换为 3×2 横向六点顺时针波浪脉冲点阵（10 相位轮动流畅、暂停与 `ReduceMotion` 自动停钟零空转、真机 `clipMasker == 0`）。

### `#020` 斜杠命令上拉菜单滚动失控反复弹顶闪崩与中文 IME 组合输入裂隙/漏筛/抢键严重缺陷（`2026-12-09 21:16`｜P0｜`[x] 已修复`）
- **详情文档**：[020-20261209-2116-command-menu-scroll-reset-and-ime-composition-clash.md](2026-12-09/020-20261209-2116-command-menu-scroll-reset-and-ime-composition-clash.md)
- **核心现象**：① 斜杠命令菜单向下滚动浏览下方命令时，一旦鼠标经过任意行便瞬间弹回顶部 `/clear`、高频闪烁重播入场、滚轮惯性被腰斩几乎无法点选底部命令；② 输入 `/` 后用中文拼音输入法敲 `plan` 时，输入框劈出假空格裂隙 `/ plan`、上方命令菜单死守全量 6 条完全不筛选，且 IME 组合态下 `Enter`/`↑`/`↓`/`Tab`/`Esc` 存在与补全/发送抢键冲突。
- **关键定位**：`internal/app/chat/composer/composer_autocomplete_ui.go:240-283`（`buildSlashCommandMenuPopover` 外层 `ui.DynamicOn` 监听 `DomainOverlays`，每次 `OnHover` 改 `ac.Active` 通知 `DomainOverlays` 即爆破销毁重建整棵 `CommandMenu + Popover + NativeScroll`）+ `internal/ui/engines/richinput/tokens.go:221, 324`（对 `/` 套 `Padding(0,2)` 跳过带下划线 IME 预编辑 span 撑出裂隙）+ `internal/ui/engines/richinput/ghost.go:138-140, 247, 261`（`doc.Text().Len()!=0` 时 `composingSig` 永久盲瞎且 `handleEditorKey` 未礼让 IME 按键）+ `internal/app/chat/composer/composer_autocomplete_items.go:51`（仅读已上屏 `PlainText()` 漏筛预编辑串）。
- **修复与验收（`727aa119`）**：
  - [x] 协同需求 `#007` 将 `Popover` + `NativeScroll` 固定为常驻挂载，行选中态改为独立响应式信号原地零重建秒切，实测滚轮 + 20 次 Hover 挂载实例 `== 1`、0 弹顶、0 闪烁、0 惯性中断。
  - [x] 修复 `richinput` 非空文档 IME 组合态与预编辑串感知（含带撇号拼音 `com'pact`），彻底消除 `/ plan` 假空格裂隙，实现 `/` 后组合拼音实时筛选高亮与 `Enter`/`Tab`/`↑`/`↓`/`Esc` 全 5 键 100% 礼让 IME，先红后绿回归单测与双主题 E2E 全部 PASS。

### `#021` Windows 10 十会话高并发切会话卡顿、`PanelTrace` `O(N^2)` 冻屏与隐藏态 WebView2 截图死锁（`2026-12-10 00:12`｜P0｜`[x] 已修复`）
- **详情文档**：[021-20261210-0012-windows-concurrency-stall-and-hidden-screenshot-deadlock.md](2026-12-10/021-20261210-0012-windows-concurrency-stall-and-hidden-screenshot-deadlock.md)
- **核心现象**：Windows 10 4C/4T 真机 10 会话 + 9 子智能体 + 7 WebView2 标签并发压测下切会话延迟 `p50 614.7ms / max 3,301.8ms`，1 个浏览器会话末次截图永久挂起（60s 排空超时并锁死 7 渲染器 LRU 回收），峰值并发子进程 32 个；受控 A/B 隔离实证 0 浏览器仅开 `trace` 面板单帧即达 `5,836.7ms`（`337.6MB / 2.4M` 分配 / `10` 次 GC / 滚轮 `11.6s` 冻屏），而 4 浏览器无 `trace` 切会话仅 `p50 22.1ms`，隐藏/`0×0` 页截图挂起 `14.9–24.9s`。
- **关键定位**：① `internal/app/panel/frame/panel_diagnostics.go` + `diagnostics/{signals,trace_host,trace_timeline,trace_detail}.go` + `internal/core/agent/runtime/diagnostics/store.go`（跨会话全局诊断版本号扇出 + 无 `ui.Memo` 索引的 `O(N^2)` 渲染与重复脱敏反序列化）；② `internal/app/shell/builtin/web/{browser,preview}/*`（WebView2 隐藏/`0×0` 态调用 `CapturePreview` 无可见性门控与超时看门狗）；③ `internal/core/agent/tools/{runtime/grep_helper,tool_grep,tool_glob}.go`（逐目录派生 `git check-ignore` 子进程风暴）+ `internal/app/sidebar/sessions/sidebar_session_card.go`（悬停卡 60 FPS `guardLoop`）。
- **修复与验收（`3f04e5fb`）**：
  - [x] 完成全部 5 期修复：`diagnostics.Store` 按会话版本号 + WAL 只读句柄与脱敏去重缓存、`PanelTrace` `ui.Memo` 索引快照与 `O(1)` 邻接定位、共享 `web/capture` 挂载门控与 `2s`/`10s` 超时看门狗、纯 Go `.gitignore` 匹配消除 `grep`/`glob` 子进程风暴、移除侧栏悬停卡 60 FPS `guardLoop`。
  - [x] 改动子包 `-race -count=3`、`make check-fast`、`make check-sdk` 与全量 `make test` 全绿；Windows 10 4C/4T 真机同口径复测实现 `10/10 + 9/9` 全部干净完结（`drain 60s→7s`）、切会话 `p50 614.7→275.8ms (-55%)` / `max 3,301.8→1,015.9ms (-69%)`、`trace` 最差单帧 `5,836.7→275.5ms`（分配 `337.6→1.1MB`、`0` GC）、隐藏/`0×0` 截图 `14.9–24.9s → 2.01s` 可操作快失败、峰值子进程 `32→13 (-59%)`、冷却期 LRU 正常释放且整套内存 `-56MB`。

### `#022` MyGo `editor.View` / `editor.DiffView` 挂载时在构建体内读语言，切换语言整窗视图重建（上游）（`2026-12-10 00:16`｜P2｜`[ ] 待上游修复`）
- **详情文档**：[022-20261210-0016-mygo-editor-mount-locale-read-window-rebuild.md](2026-12-10/022-20261210-0016-mygo-editor-mount-locale-read-window-rebuild.md)
- **核心现象**：窗口里挂着任一代码编辑器或 diff 视图（源码预览、Git diff、聊天工具 diff/读文件、审批卡 diff、交付弹层、PR diff、计划源码）时，切换界面语言整窗根视图重建，展开的菜单、弹窗与构建体内状态丢失。
- **关键定位**：MyGo `ui/editor/mount.go:66`、`ui/editor/diffmount.go:42`、`ui/editor/diffparts.go:60/146/160` 挂载时直接 `l10n.In(c.Locale())`，经 `ui/services.go:28-33` 置位 `langInBody`，`ui/engine.go:774-802` 在语言变化时整窗重跑 `view`。
- **待办**：
  - [ ] 上游把编辑器内置文案改为绑定/回调里读取语言。
  - [ ] 上游修复后在 `internal/app/shell/regression_locale_rebuild_test.go` 补「预览源码文件」「展开 Git diff」两个场景。

### `#023` MyGo 全局语言读取计数不分 goroutine，后台读取被记到主线程构建体，切换语言概率性整窗重建（上游）（`2026-12-10 00:16`｜P2｜`[ ] 待上游修复`）
- **详情文档**：[023-20261210-0016-mygo-cross-goroutine-locale-read-misattributed.md](2026-12-10/023-20261210-0016-mygo-cross-goroutine-locale-read-misattributed.md)
- **核心现象**：主线程运行构建体期间，后台 goroutine 恰好调用包级 `locales.X()`（提示词预设名、项目配置警告、模型失败摘要），这次读取被算到该构建体头上，窗口被标记 `langInBody`，之后切换语言偶发整窗重建。
- **关键定位**：MyGo `internal/i18nlink/i18nlink.go:19-23` 进程级 `LocaleReads` 原子计数；`internal/reactive/owner.go:352/362` 与 `outside.go:35-40` 用计数差判定构建体读语言，不区分 goroutine。Plume 侧后台源头：`internal/core/agent/prompt/presets_session.go:176/178`、`internal/core/workspace/project/config_merge.go:77/83`、`internal/core/llm/failure_classify.go:51/134-170`。
- **待办**：
  - [ ] 上游让构建体只统计图所在 goroutine 的语言读取。
  - [ ] 上游修复后补「后台循环调用 `locales.X()` 同时切换语言」压力回归场景。

### `#024` 原 400 行硬限时期遗留的代码压行问题排查与可读性恢复（`2026-12-10 00:27`｜P2｜`[x] 已修复`）
- **详情文档**：[024-20261210-0027-400-line-cap-line-packing-readability-audit.md](2026-12-10/024-20261210-0027-400-line-cap-line-packing-readability-audit.md)
- **核心现象**：原 400 行单文件上限时期大量压线文件强行把多变量并行 `:=`、结构体字面量与多语句闭包压成 160–310+ 字符单行；单文件硬上限放宽至 650 行后，协同需求 `#009` 在批次 9 完成门禁先行与全仓分域系统治理。
- **修复与验收（`20282907` / `901e2262` / `7d8cb2ff` / `2b556005` / `ffe876a6` / `c5a73380` / `8d072aa7` / `76152c4b` / `683961f4`）**：
  - [x] 落地 Go AST 5 规则静态门禁（`scripts/ci/check-code-readability.sh` + 36/36 自测）并经 7 路垂直域公共封装降重与自然排版，彻底清零全仓 **347 文件 / 1,487 处**历史违规（`R1=582 / R2=191 / R3=699 / R4=13 / R5=2`）及 2 处 R5 语义重命名（`symbols_lang_extra.go` → `symbols_lang_registry.go`、`clients_extra.go` → `clients_runtime.go`）。
  - [x] 清零 `scripts/ci/code-readability-baseline.txt` 启用全仓零豁免硬约束（1,707 个手写生产 Go 文件均满足 ≤ 650 行且 0 压行违规），通过全量 `make check`、`make check-sdk`（12/12 反例）、109 改动子包 `-race`、`TestPerf120FPSBudgetsGate`（4/4）与真渲染/零重建语言切换回归（9+8 项）PASS。

### `#025` 多智能体并发 7.3GB 内存/365% CPU 崩溃、计划卡与胶囊倒置压盖、过度设计蓝框违背 Arc 原版、步骤明细未默认收起及胶囊撞字（`2026-12-09 23:36`｜P0｜`[x] 已修复`）
- **详情文档**：[025-20261209-2336-multiagent-memory-explosion-plan-order-and-step-collapse.md](2026-12-09/025-20261209-2336-multiagent-memory-explosion-plan-order-and-step-collapse.md)
- **核心现象**：8 路并发子智能体 3 分钟内存飙至 7.3GB / CPU 365.8% 卡死；计划卡与胶囊位置倒置并被输入框压盖；宽屏历史纯 `todo_write` 漂浮右上角压盖正文；计划卡存在黑粗进度条/蓝框大盒且进行中步骤未默认收起；右侧计划面板堆砌三 Tab 流水账、转圈 spinner 与假完成；胶囊短语撞耗时、正文 7 条大卡片挤死标题、跨轮沿用旧 Goal/误标新增与瞬态空白文案帧。
- **修复与验收（`b7b4c316` / `ac54d029` / `cba0d3fa` / `4f3973e2` / `17539794` / `fadaa0de` / `f25649ac`）**：
  - [x] `diagnostics` 两级 LRU 去重缓存 + 异步批量落盘队列（融合只读 WAL 与会话版本号）、`subagents.Store` 不可变快照零分配、`filelink` 异步探测与 `workspace` 有界缓存+零磁盘 `lstat` 热路径；8 并发×25 轮压测 `elapsed=134.65ms`、`TotalAlloc=28.11MB (-95.3%)`、`HeapAlloc(afterGC)=2.83MB (+2.12MB)`、`repeatHit=99.8%`、`dropped=0`，3 组真机 Metal `sample` 全部 `waitLast=0 / syncAtlas=0 / clipMasker=0 / main_thread_lstat=0`。
  - [x] 修正尾区顺序 `正文 → 胶囊 → 操作栏`，计划卡（含宽屏历史纯 `todo_write`）统一收口底部输入框正上方停靠区（居中齐平 `760px/960px`、`0px` 压盖、19 子项展开零裁切）；胶囊改正上方极简锚定 Popover（`0.0px` 不顶飞、`leaked=0` 防撞字）；计划卡三删 + 双重默认收起；右侧 `panel/plan` 砍掉监控后台与转圈 spinner 换 3×2 六点脉冲；正文子智能体改 24px 无边框轻量单行；跨轮重置 + 消空帧，协同需求 `#008` 通过双主题 2× 真机终验 PASS。

### `#026` 运行态多智能体状态胶囊落位于思考行下方倒置与 `StateWorking` 残留蓝色转圈环（`2026-12-10 06:26`｜P0｜`[x] 已修复`）
- **详情文档**：[026-20261210-0626-running-agent-capsule-order-and-spinner-removal.md](2026-12-10/026-20261210-0626-running-agent-capsule-order-and-spinner-removal.md)
- **核心现象**：运行思考态（`busy`）下多智能体状态胶囊落位于思考/运行状态行（`Kicking it off...`）下方导致层次倒置，且 `StateWorking` 左侧仍残留旧版蓝色转圈细弧动画。
- **关键定位**：`internal/app/chat/transcript/{entry.go,chat_dividers.go}`、`internal/app/chat/transcript/cards/delivery_card.go`、`internal/app/state/extensions/plugins/contracts_v2_slots.go`（未拆离 `HasTail → ItemTail` 且 `isAfterStatus` 漏判 `ItemTail`）；`internal/ui/molecules/agentplan/status/{status_ring.go,status_types.go}`（`paintWorkingRing` 蓝色转圈环）。
- **修复与验收（`4d0351e8`）**：
  - [x] 提炼 `detachEmbeddedTail` 将胶囊紧前行 `HasTail` 拆为胶囊之后的独立 `ItemTail`（`isAfterStatus` 补入 `ItemTail`），严格固化运行态 `ItemAgentStatus < ItemTail` 与空闲态 `ItemAgentStatus < ItemFooter`，无胶囊会话零回归。
  - [x] 将 `status_ring.go` 蓝色转圈替换为中性墨色 3×2 六点顺时针呼吸脉冲点阵（纯 GPU、`ReduceMotion`/`Paused` 严格停钟、光学中轴偏差 `0.00px`），通过 5 项先红后绿回归、`-race` 与双主题 2× 实渲染审图（`reply.Y=140.1 < status.Y=210.3 < tail.Y=258.6`，0 蓝色旋转像素）PASS。

### `#027` 侧边栏悬停卡片点击瞬间左上角闪屏复活、160ms 退场误杀隔壁行与点击后原行无响应（`2026-12-10 06:26`｜P0｜`[x] 已修复`）
- **详情文档**：[027-20261210-0626-sidebar-hover-card-flash-and-flaky-state-machine.md](2026-12-10/027-20261210-0626-sidebar-hover-card-flash-and-flaky-state-machine.md)
- **核心现象**：MouseDown 瞬间卡片瞬移左上角 `(9, 72)` 闪屏并令刚淡出旧卡死灰复燃；160ms 退场回调到期误杀隔壁新行悬停；点击后光标留在原行永久无响应；底部行首帧因硬编码假高度 `224` 出现垂直大跳动。
- **关键定位**：`internal/app/state/sidebar.go`（`DismissSidebarHoverCard` 清零 `ShownRect`/`MeasuredHSig` 并反转 `LeavingSig=false`）、`internal/app/sidebar/rail/sidebar_rows.go`（MouseDown 漏通 `DomainOverlays`）、`internal/app/sidebar/sessions/sidebar_session_card.go`（160ms 退场到期无条件清 `HoverKind`/`HoverID` + 硬编码假高度 `224`）。
- **修复与验收（`4d14db51`）**：
  - [x] 落地三层状态机隔离（悬停意图层 / 光标驻留与 150ms 点击保护层 / 展示与退场层），`PressSidebarHoverCard` 保持锚点原地平滑淡出且不反转 `Leaving=true`，`finishHoverCardLeave` 零误杀新行并引入 60ms 跨行原地接力、点击保护窗后微移（`≥3px`）恢复弹卡与 `estimateSessionCardHeight` 消除假高度跳动。
  - [x] 协同需求 `#010-A` 通过 6 项先红后绿回归单测、`-race` 与完整 `shell` 1240×760 整窗 2× 双主题 6 步全交互实测审图（0 左上角闪屏、0 幽灵复活、跨行顺滑接力、底部边界行首帧跳动仅 `0.2px`）PASS。

### `#028` 左侧边栏对话与项目列表行内容未绝对垂直居中（`2026-12-11 03:20`｜P1｜`[x] 已修复 · 11/11 (100.0%)`）
- **详情文档**：[028-20261211-0320-sidebar-row-vertical-centering.md](2026-12-11/028-20261211-0320-sidebar-row-vertical-centering.md)
- **核心现象**：左侧边栏（顶部导航项、项目折叠行、会话列表行——尤其是带审批倒计时胶囊与 `BorderWidth(1)` 装饰描边行）内部图标、单行文字与右侧胶囊/悬停按钮整体视觉重心偏下约 `1.0–1.5 DIP`（2× Retina 下 `2–3 px`），胶囊数字上下留白不均。
- **关键定位**：`internal/app/sidebar/rail/sidebar_rows.go:171, 212, 315, 398` + `internal/app/shell/builtin/ops/sessioncards/decorate.go:71, 179`（`shell` 注入 `BorderWidth(1)` 后内高降为 `30px`，但 `mainBtn` 仍硬编码 `Height(32)` 且悬停槽硬编码 `Top(5), Height(22)` 致中轴下沉 `+1.0 DIP`，`mainBtn` 与内层 `ui.Row` 漏设 `Height(Fill)` + `Align(Center)`）；同类波及 `sidebar_projects.go`、`sidebar_shortcuts.go`、`sidebar.go`、`sidebar_shell.go`、`sidebar_row_style.go`、`sidebar_session.go` 与单行 `1.45` 行盒。
- **修复与验收（`bfa53150`，11 / 11 · 100.0%）**：
  - [x] **Phase A（4/4）**：`sidebar_rows.go` 改为 `Height(Fill)` + `Align(Center)` 继承、`motion_scroll_text.go` 单行标题收口 `1.2` 行高、悬停槽改 `Top(0), Bottom(0), Align(Center)`、校准 `buildSidebarRowPill` 居中与 `LineHeight(1)` + `tnum`、`TestSessionCardsBorderedRowVerticalCentering` 实证待审批/完成态装饰行中轴偏移 `0.00 DIP`。
  - [x] **Phase B（4/4）**：完成 `sidebar_projects.go`、`sidebar_shortcuts.go`、`sidebar.go`、`sidebar_shell.go` 与 `BuildSidebarBadges` 全量同构行垂直居中与紧凑度量治理。
  - [x] **Phase C（3/3）**：新增先红后绿几何回归 `sidebar_row_vertical_centering_test.go`（修复前装饰行偏移 `+1.00 DIP` 红灯，修复后全类行严格 `0.00 DIP ≤ 0.5 DIP`），受影响包 `-race`、全量门禁与后台 `-tags=e2e` 2× Retina（`2480×1520`）浅/深双主题全窗及装饰行审图全部 PASS。

### `#029` 开启「完全访问」(`PermissionFull`) 后仍频繁弹出授权确认卡片（`2026-12-11 03:20`｜P0｜`[x] 已修复 · 12/12 (100.0%)`）
- **详情文档**：[029-20261211-0320-full-access-redundant-approvals.md](2026-12-11/029-20261211-0320-full-access-redundant-approvals.md)
- **核心现象**：会话已显式切换为「完全访问」（`agent.PermissionFull`），智能体执行内置浏览器 `browser_act(eval)` / `browser_open` / 跨域跳转、携带 `escalate: true` 的命令、读取工作区外图片或修改常规开发配置时仍频繁弹窗拦截（其中 `eval`/`escalate` 甚至仅支持「允许一次」）。
- **关键定位**：`internal/plugin/builtin/web/browser/tools.go:70, 147, 169-204, 353`（完全忽略 `PermissionFull`）、`internal/core/workspace/approval/matrix.go:187-203` 与 `internal/core/agent/risk_approval.go:154`（`EvaluateBash` 在判 `PermissionFull` 前提前短路 `if escalate`）、`internal/plugin/builtin/ops/image/tool_refs.go:253-273`（绕过 `approval.EvaluateRead`）、`internal/core/workspace/policy.go:63-106, 313-324`（`CheckWrite` 与 `bash` 分级不对称）。
- **修复与验收（`bfa53150`，12 / 12 · 100.0%）**：
  - [x] **Phase A（4/4）**：打通 `browser_open`、`checkPageApproved` 与 `browser_act(eval)` 在 `!EffectiveReadOnly && PermissionFull` 下自动放行（`PermissionAuto` 下为 `eval` 提供同源会话级授权），同时保留云元数据黑名单与 `file://` 经 `EvaluateRead` 的机密凭证保护。
  - [x] **Phase B（5/5）**：修正 `EvaluateBash` 与 `risk_approval.go` 中 `escalate` 优先级（先守 `<DataDir>`/私钥/持久化后门硬红线，再放行 `PermissionFull`），`ops/image` 收口委托 `EvaluateRead`，对齐 `CheckWrite` 与 `risk_assess.go` 分级并复查 `capimpl`/MCP/LSP 旁路无遗漏。
  - [x] **Phase C（3/3）**：补齐表驱动先红后绿权限矩阵单测（断言 `PermissionFull` 零冗余弹窗、`<DataDir>`/私钥/后门 100% 拦截且 `EffectiveReadOnly` Plan 模式绝不越权），通过全套 `-race` 与全量 `make check` 绿灯 PASS。

### `#030` 对话任务已完成但左侧边栏依然卡在蓝紫呼吸灯 Loading 状态（`2026-12-11 03:26`｜P0｜`[x] 已修复 · 10/10 (100.0%)`）
- **详情文档**：[030-20261211-0326-completed-session-stuck-loading-indicator.md](2026-12-11/030-20261211-0326-completed-session-stuck-loading-indicator.md)
- **核心现象**：主对话回答与任务已完全结束（底部已呈现操作栏与空闲发送按钮），左侧边栏多条项目/聊天会话仍持续闪烁蓝紫色呼吸圆点（`DrawPlumeBreathe` Loading 态），既未进入完成态也不停止动画。
- **关键定位**：`internal/app/sidebar/sessions/sidebar_session.go:138, 203-238` + `internal/app/sidebar/rail/sidebar_row_style.go:195, 286-297`（将 `BgJobs.PendingCount(sid) > 0` 无差别并入 `SidebarRowRunning` 遮蔽 `SidebarRowDone`）；`internal/core/agent/runtime/bgjobs/{serving.go,endpoints.go}`（非 TTY 管道缓冲或无 `http://` 前缀监听日志未识别，且 OS 监听端口探测未回写晋升 `entry.standing = true`）；`internal/app/shell/turnctl/turn_lifecycle.go:296`、`sessioncards/decorate.go:144` 与 `internal/app/shell/builtin/event_bridge.go:238-245`（当前可见会话完成反馈被吞且 `PublishTurnFinished` 漏通知 `kit.DomainSidebar`）。
- **修复与验收（`bfa53150`，10 / 10 · 100.0%）**：
  - [x] **Phase A（4/4）**：将 `BgJobs.PendingCount` 从 `SidebarRowRunning` 彻底剥离（仅绑真实模型/子智能体推演中），校准状态优先级并在 `PublishTurnFinished` 补齐 `kit.DomainSidebar` 通知，确保回合结束同帧退出呼吸动画并停钟。
  - [x] **Phase B（3/3）**：增强 `bgjobs/serving.go` 无协议头监听输出识别，打通 `endpoints.go` OS 端口 `LISTEN` 检测自动晋升 `entry.standing = true` 并回调刷新，确认对话尾区交付卡不被后台预览服务阻塞。
  - [x] **Phase C（3/3）**：补齐 `bgjobs` 静默缓冲监听归零及侧边栏退出 `SidebarRowRunning` 停钟先红后绿回归单测，通过受影响包 `-race` 与全量 `make check` 绿灯 PASS。

### `#031` 切换会话时出现明显拖影及不自然的跨帧内容排版跳变状态（`2026-12-11 03:53`｜P0｜`[x] 已修复 · 12/12 (100.0%)`）
- **详情文档**：[031-20261211-0353-session-switch-ghosting-and-unnatural-transition.md](2026-12-11/031-20261211-0353-session-switch-ghosting-and-unnatural-transition.md)
- **核心现象**：切换存在底部停靠卡、右侧面板状态或幽灵建议词差异的会话时，切换瞬间输入框与上方停靠区出现旧文字/旧卡片残影叠字拖影，且新会话上屏后 `180–320ms` 内仍出现底部留白滑落、正文与输入框二次左右跳动及右侧面板跨会话挤压。
- **关键定位**：`internal/app/chat/transcript/chat.go:97-123, 332-338, 370-374` + `internal/app/chat/transcript/cards/entry.go:221-244`（跨会话共享 `cp.ComposerDockH` 触发 `180ms` 假缩回、`dockProgress` `280ms` 弹簧、`DrawOver`+`c.Post` 宽度滞后 1–2 帧与 `mode==2` 全树重建）；`internal/app/shell/view.go:164`（`panelOpenAnim` `320ms` 弹簧未区分切会话）；`todo_card.go:295-332`、`composer_queue_strip.go:142`、`chat_transcript.go:564`（`flagExiting`/`exitProg` 跨会话残影）与 `internal/ui/engines/richinput/ghost.go:54-112`（空态占位符与幽灵建议词同帧叠绘）。
- **修复与验收（`bfa53150`，12 / 12 · 100.0%）**：
  - [x] **Phase A（4/4）**：为 `panelOpenAnim`/`panelMaxAnim`/`dockProgress` 接入会话切换瞬切门控（`Jump`），并同步预置首帧精确 `stageW`/`MainColWidth` 与 `RestoreSessionPanelState` 终态宽度对齐。
  - [x] **Phase B（5/5）**：隔离跨会话 `ComposerDockH`/`ApprovalFloatH` 测量世代首帧瞬跳，阻断 `todo_card`/`queue-strip`/浮动卡跨会话 `flagExiting` 幽灵残留，解耦 `mode==2` 常驻底部输入框外壳并加固 `richinput/ghost.go` 零叠字互斥重绘。
  - [x] **Phase C（3/3）**：新增 `ui.NewTester` 15 帧逐帧切会话先红后绿回归（断言全程 `0.0px` 跨帧蠕动且第 1 帧零旧会话残字），验证同会话微动效与 `TestPerf120FPSBudgetsGate` 4/4 无退化，全套 `-race`、全量 `make check` 及后台 `-tags=e2e` 2× Retina（`2480×1520`）浅/深双主题连续切会话（含 5 次连点快切）审图全部 PASS。

### `#032` 模型执行过程中后台任务 (`<background_job ...>`) 涌入并刷屏用户「排队消息」列表（`2026-12-11 03:56`｜P0｜`[x] 已修复 · 11/11 (100.0%)`）
- **详情文档**：[032-20261211-0356-background-job-flooding-user-queue-strip.md](2026-12-11/032-20261211-0356-background-job-flooding-user-queue-strip.md)
- **核心现象**：智能体长回合内执行多项耗时命令时，用户未发送任何排队消息，输入框上方却自动弹出「排队消息」卡片并塞满原始 `<background_job id="..." command="...">` XML 及面向人类消息的插话/立即发送/删除按钮（误点甚至打断主任务）。
- **关键定位**：`internal/core/agent/tools/runtime/bash_exec.go:27, 200-235` + `internal/core/agent/runtime/bgjobs/{manager.go:390-411,manager_ops.go:108}`（满 `120s` 转后台退出即吐 XML 且同轮 `bash_output` 读完无撤回机制）；`internal/app/shell/app.go:233-239` + `internal/app/shell/turnctl/{queue_scheduler.go:162-171,299,queue_ops.go:47-55}`（与人类 `view.Queue` 混用、运行中未走步骤边界静默注入且 `deliveryMeta=nil` 致 `Origin` 留空冒充人类消息）；`internal/app/chat/composer/{chat_composer.go:213,composer_queue_strip.go:97,232}`（UI 未过滤非人类队列项）。
- **修复与验收（`bfa53150`，11 / 11 · 100.0%）**：
  - [x] **Phase A（4/4）**：在 `internal/core/agent/delivery/` 扩展按 `(sessionID, sourceID)` 键控的系统后台通知槽，并在 `harness/step_observe.go` 步骤边界与外部引擎边界静默消费为 `Synthetic: true, MidTurn: true`，重构 `app.go`/`queue_scheduler.go` 后台接线彻底与 `view.Queue` 解耦。
  - [x] **Phase B（4/4）**：`bgjobs` 在 `bash_output` 终态读取或 `Kill` 时自动 `Retract` 未消费通知；`queue_ops.go` 强制写入 `Origin="background"`；`composer_queue_strip.go` 严格过滤仅展示人类排队消息，并核查 `group_merge.go` 折叠展示不裸露 XML。
  - [x] **Phase C（3/3）**：补齐 4 后台任务退出零污染排队 UI、步骤边界静默接收、`bash_output` 自动撤回零重复唤醒及人类真实排队交互回归单测，通过受影响包 `-race` 与全量 `make check` 绿灯 PASS。

### `#033` 「排队消息」行右侧更多菜单 (`...`) 弹层缺少操作项文字文案（`2026-12-11 03:56`｜P1｜`[x] 已修复 · 7/7 (100.0%)`）
- **详情文档**：[033-20261211-0356-queue-strip-more-menu-missing-item-titles.md](2026-12-11/033-20261211-0356-queue-strip-more-menu-missing-item-titles.md)
- **核心现象**：点击「排队消息」行右侧 `...` 更多操作按钮弹出浮层菜单时，菜单内「编辑消息」与插件扩展动作（如「在侧边聊天中打开」）仅渲染左侧小图标，右侧操作文字区域完全空白。
- **关键定位**：`internal/app/chat/composer/composer_queue_strip.go:515-516, 533, 536-558`（构造 `PopoverMenuItemSpec` 时误把可见文案填给无障碍 `Label` 而漏传 `Title`，且 `"更多操作"` 硬编码中文未入 `infra/locales`）；`internal/ui/molecules/overlay/menu.go:13-22, 240, 326`（仅做 `Title → Label` 单向回退，缺 `Label → Title` 反向安全兜底）。
- **修复与验收（`bfa53150`，7 / 7 · 100.0%）**：
  - [x] **T1–T4（4/4）**：在 `composer_queue_strip.go` 经 `ui.DynamicOn` 监听 `(c.Locale(), pluginActsMemo)` 补齐菜单项 `Title` 并支持零重建语言热切，新增 `commonMoreActions` 词条入 `infra/locales`，在 `overlay/menu.go` 入口与渲染层双层兜底 `Label → Title`，完成全仓 40 文件 / 91 处菜单字面量普查并顺修 `delivery_popover.go:311` 同类漏传 `Title` 缺陷。
  - [x] **T5–T7（3/3）**：新增先红后绿回归（显式断言可见 `tester.Texts()`、像素墨水与中英热切零重建，及 `overlay/menu.go` 回退单测），通过 11 包 `-race`、全量 `make check` 及 2× Retina 浅/深双主题全窗与局部特写审图（图标与「编辑消息」「在侧边聊天中打开」文案清晰居中对齐）全部 PASS。

---

## 核验说明与性能背景附注

### 1. 排除单列项：`VibrancyHUD` 默认毛玻璃（归入性能背景与视觉约束附注）
- **源码实证**：
  - `internal/app/state/prefs/preferences.go:119-120, 189-190` 中 `VibrancyEnabled()` 缺省返回 `true`，`internal/app/shell/run.go:202-204` 据此默认启用 `options.Vibrancy = mygo.VibrancyHUD`；设置页已提供热开关（`internal/app/settings/appearance/settings_appearance_theme.go:251-255` → `run.go:223-229`）。
  - MyGo `internal/gpu/metal/metal.go:578` 无论是否开启 Vibrancy 均调用 `send(ml, "setOpaque:", 0)`；开启 `VibrancyHUD` 的实际增量开销来自 `internal/darwin/window.go:1650-1695` 插入底层全窗 `NSVisualEffectView`（`material=13`, `BlendingModeBehindWindow`）引起的 `WindowServer` 实时背景模糊合成，且窗口根层 `internal/app/shell/view.go:64` 为半透明 `WindowOuterColor(true)`（`palette.go:295-304`，使根级跳过 `opaqueBox`，而主工作区 `main-frame` `view.go:322` 仍为不透明 `p.Shell`）。
- **核验裁决**：属于产品有意的默认原生毛玻璃体验且用户可自主关闭，**并非 30fps 卡顿或 500%+ CPU 的主因，因此不单列为独立缺陷**。
- **对 `#001` 与 `#005` 的硬约束**：
  - 修复 `#005` 移除左侧栏 3 处 `el.Mask` 时，毛玻璃区域严禁简单覆盖不透明底色渐变补丁，避免开启 `VibrancyHUD` 时产生色差切边或白条；
  - 修复 `#001` 移除 `sidebar-body` 的 `DrawOver` 二次叠色时，须在明暗双主题 × `VibrancyHUD` 开/关全部 4 种组合下核验底色连续性。

### 2. 落地批次与集成提交记录

| 批次 | 包含 Issue | 集成提交 | 协同落盘与验收说明 |
|---|---|---|---|
| **并行底座升级** | **`#008`** | `d3cb92f0` | 升级 `mygo` 至 `v1.0.0-beta.8`（保持 `satin-mygo v0.2.1` 与 `pkg/go.mod` 零依赖），完成 `beta.5` `#3017` `mygo vet`/`Tester.Untracked` 适配与 2 处行为回归修复，与 `#001`–`#007` 在 `a8c4fe9e` 联合全绿验收 |
| **批次 1（渲染与侧栏大一统）** | **`#005` + `#006` + `#001`** | `a20e1ea8` / `a8c4fe9e` | 移除全站 6 处 `el.Mask` 并升级 AST 防回归门禁；消除 `sidebar_shell.go` 毛玻璃二次叠白与整树逐帧分数平移，治理全仓大容器 `Transform` 隐患；真机 6 场景 `clipMasker=0 / waitLast=0`，侧栏 CPU 峰值 -98%、拖拽 `panel-resizer` 60Hz 零掉帧 |
| **批次 2（高频主路径 P0 清零）** | **`#002` + `#004`** | `206f9b08` / `056ae4cd` | `#002` 经 `PointerHoverGate` 一次性修复全仓 5 处弹层 Hover 高亮并获双主题 E2E 实证；`#004` 实现流式全周期行身份 0 重建、`markdown.StreamFrom` 前缀护栏、新工具组平滑展开与全仓 2 处 `\uXXXX` 解码修复 |
| **批次 3（浮动卡微动效收口）** | **`#003`** | `8ee91684` | 浮动交互卡改常驻宿主 + 专属底部轻浮入退场微动效，从 `approvalBannerKey` 剥离易变字段实现稳态 0 重建，平滑联动对话流底部留白与毛玻璃折叠底边 |
| **批次 4（P2 专项打磨）** | **`#007`** | `056ae4cd` | 补齐 `RowStyle`/`Box` `s.Width(s.Fill)` 与 `style.Basis(0)` 短路 75% 冗余 CoreText 扫描，调优 `>=48KB` 文档 `Overscan(3)` 与 `WrapCode=false`，真机 150KB 冷启动 180 帧超帧 `3→0`、`max -48.2%`、ICU 样本 `-61.5%` |
| **批次 5（全部已完成并验收 PASS：交互动效收敛、流式滚动根治、多智能体升级与毛玻璃边缘虚化恢复）** | **`#009`–`#014`**（协同需求 `#001`–`#003`） | `6a726eb9` / `f53a950c` / `db1db716` / `117f7997` / `daa22a1d` / `9c922a5f` / `8ed9022f` / `ac407d5a` | `#009`–`#014` 与需求 `#001`–`#003` 全部合入 `8ed9022f` 并 100% 通过全量 `make check`（56s）、`make check-sdk`（38s）、改动包 `-race`、严格 120FPS 基准（`avg 0.15ms / 0.14ms / 0.93ms`）、真机默认毛玻璃并发 4 路 Metal `sample`（`clipMasker=0 / waitLast=0 / syncAtlas=0`，CPU 均值 `22.2%` / 峰值 `28.6%`）及浅/深双主题 × 毛玻璃开/关 4 组合实机 E2E 终验 |
| **批次 6（已完成并验收 PASS：死锁根治、弹窗退场恢复与 Arc 精细复刻打磨）** | **`#015` + `#016` + `#017`**（协同需求 `#004` + `#005`） | `b5e0ef24` / `96280f34` / `d275553c` / `9c642177` / `c9d22b97` / `f3c9e434` | 全部 5 路 commit + `#005↔#016` 四大家族 `Variant` 联动合入 `f3c9e434`：`make check`、`make check-sdk`、浏览器 `-race -count=5` 与批次 6 全部 24 包 `-race` 全绿；严格 120FPS 基准 `avg 0.14ms / 0.16ms / 0.86ms`（`previewDrift=0.0px`）；高帧率 16ms 逐帧动效审计与真机后台 Metal `sample`（`waitLast=0` / `syncAtlas=0`）全部 **PASS** |
| **批次 7（已完成并验收 PASS：纯 MyGo 1.0 响应式移植 + 统一计划模式与 TodoList + 回合锚定/对齐/圆角/弹窗双向丝滑/脉冲加载 + 极简命令浮层与滚动/IME 根治）** | **`#018` + `#019` + `#020`**（协同需求 `#006` + `#007`） | `fc3f50d4` / `b765393b` / `d86b6ee8` / `4ed6cd45` / `727aa119` / `f49f400d` | 全部 6 个纯 MyGo 1.0 响应式移植提交落地 `f49f400d`：`make check`（1699 文件 ≤400 行 / 217 包 ≤12 / 405 `shell` 单测 + Windows 交叉编译）、`make check-sdk`、23 核心包 `-race`、严格 120FPS 基准 4/4 达标（`0.35ms / 0.17ms / 1.20ms / 1.59ms`）、双轨 16ms 2× Retina 逐帧审计与真机后台 Metal `sample`（`waitLast=0 / syncAtlas=0 / clipMasker=0`）全部 **PASS** |
| **批次 8（已完成并验收 PASS：Windows 10 高并发卡顿与隐藏态截图死锁全量治理）** | **`#021`** | `3f04e5fb` | 5 期治理一次性落地：`PanelTrace` 按会话版本与 `ui.Memo` 索引快照、`diagnostics.Store` 脱敏缓存与只读 WAL、`web/capture` 挂载门控与 `2s`/`10s` 超时看门狗、纯 Go `.gitignore` 零子进程遍历与去 60 FPS `guardLoop`；改动包 `-race -count=3`、`make check-fast`、`make check-sdk`、`make test` 全绿，Windows 10 4C/4T 十会话全量与 A/B 真机前后对照 **PASS** |
| **批次 8B（已完成并验收 PASS：8 并发内存/CPU 根治、极致极简去过度设计、主线程零 `lstat` 与上游零重建 i18n 无损融合）** | **`#025`**（协同需求 `#008` + 需求 `#009` 阶段 A 零新增压行把关） | `b7b4c316` / `ac54d029` / `cba0d3fa` / `4f3973e2` / `17539794` / `fadaa0de` / `f25649ac` | 8 并发内存压测 `TotalAlloc=28.11MB (-95.3%) / HeapAlloc=+2.12MB / repeatHit=99.8% / ListTasks=0B`；3 组真机 Metal `sample` 全部 `waitLast=0 / syncAtlas=0 / clipMasker=0 / main_thread_lstat=0`；双主题 2× 真机逐项亲审全 7 项硬指标 **VERDICT: PASS**；无损融合上游 `2964a156` 零重建语言热切换与 Windows 并发治理，全量 `make check`、`make check-sdk`、严格 120FPS 4/4（`0.16ms / 0.17ms / 0.88ms / 1.02ms`）、重点包 `-race` 与 `make merge-parity` 全部 **PASS** |
| **批次 9（已完成并验收 PASS：Go AST 反恶意压行门禁落地、7 路垂直域公共封装降重清零 347 文件 / 1,487 处与全仓零豁免硬约束）** | **`#024`**（协同需求 `#009` + 650 行单文件规范升级） | `20282907` / `901e2262` / `7d8cb2ff` / `2b556005` / `ffe876a6` / `c5a73380` / `8d072aa7` / `76152c4b` / `683961f4` | 落地 Go AST 5 规则可读性门禁（36/36 自测全绿）并接入 `check.sh`/`check-fast.sh`；7 路垂直域零冲突清零全部 **347 文件 / 1,487 处**历史压行违规（含 2 处 R5 语义重命名）并清零基线启用全仓 1,707 生产文件 0 违规零豁免硬约束；全量 `make check`（212 非 `shell` + `pkg` + 416 `shell` 单测 + Windows 双模块交叉编译）、`make check-sdk`（12/12 反例）、109 改动子包 `-race`、`audit_mygo10_leftovers`（4 项全 0）、严格 120FPS 4/4（`0.16ms / 0.19ms / 0.87ms / 1.07ms`，`previewDrift=0.0px`）与真渲染/零重建语言切换回归（9+8 项）全部 **PASS** |
| **批次 10（已完成并验收 PASS：运行态胶囊排序与六点呼吸点阵、侧边栏悬停状态机根治与极简 2–3 行、计划卡去总报告/去执行底栏/去右侧栏联动）** | **`#026` + `#027`**（协同需求 `#010`） | `4d0351e8` / `4d14db51` / `c76f1b22` / `dba311ee` | 3 路零冲突落地并清理 2 处死字段/旧测收口：运行态胶囊固化于 `ItemTail` 上方且改用 0 蓝像素 3×2 六点呼吸脉冲点阵；侧边栏悬停三层状态机根治左上角闪屏/幽灵复活/跨行扼杀/点击无响应并精简至 2–3 行；计划卡净删 3 份死代码文件、完成自动平滑消失（`dockH` 0.0px 归零）、去执行态底栏且彻底取消点击步骤及草案自动弹右侧计划栏；全量 `make check`（1,704 文件 0 压行违规 + 416 `shell` 单测 + Windows 双模块交叉编译）、11 改动子包 `-race`、`audit_mygo10_leftovers`（4 项全 0）、严格 120FPS 4/4（`0.17ms / 0.13ms / 1.06ms / 1.14ms`，`previewDrift=0.0px`）、真渲染/零重建语言切换回归（8+9 项）与双主题 2× 实机 Metal/整窗审图全部 **PASS** |
| **批次 11（已完成并验收 PASS：侧栏垂直居中、完全访问免审、完成态卡 Loading、切会话零拖影、后台队列解耦与排队菜单文案）** | **`#028`–`#033`**（协同需求 `#017` + `#018`） | `bfa53150` | 全部 6 项缺陷（`63/63 · 100.0%`）与协同需求 `#017`（`22/22`）/`#018`（`12/12`）共 **97/97** 逐项全闭环：通过全量 `make check`（9 项零豁免静态门禁 + `pkg` 6 包 + 根模块 220 包 + `shell` 435 用例 5 分片 + Windows 双模块交叉编译）、`make check-sdk`（12 项反例）、全部受影响包 `-race`、严格 120FPS 4/4（`0.15ms / 0.12ms / 1.04ms / 1.25ms`，`previewDrift=0.0px`）、零干扰后台 `-tags=e2e` 2× Retina（`2480×1520` / 宽屏 `2920×1760`）浅/深双主题审图及正式版 `make build`（瘦身重签 `69.36 MiB`，零 `plugins/automation` 桩）并后台无焦点重启本地 `Plume.app` 全部 **PASS** |
