# Plume 产品需求与体验升级总清单（TodoList）

> **最后更新时间**：`2026-12-11 20:45`<br>
> **最新基线**：`HEAD=bfa53150` / `github.com/egoist/mygo@v1.0.0-beta.8`（纯 MyGo 1.0 响应式体系，`satin-mygo` 已内收至 `internal/ui/tokens/motion`，UI/UX 设计系统 `#015` 73/73 已合入 `13917496`，`#016` 120/120、`#017` 22/22、`#018` 12/12 与缺陷 `#028`–`#033` 63/63 已全部验收 PASS 并合入 `bfa53150`，全仓反恶意压行、UI 组合与后端契约门禁保持零豁免硬约束）<br>
> **目录与命名规范**：与 `docs/issues/` 保持完全一致的日期分目录归档规范，独立需求规格书统一存放于 `docs/requirements/YYYY-MM-DD/NNN-YYYYMMDD-HHMM-<slug>.md`（连续序号 + 创建日期时间 + 语义短名）  
> **需求统计**：共 **18 项**（`P0 × 6` / `P1 × 12`）。`#001` 至 `#010`、`#015` 至 `#018` 共 14 项已实现并验收；`#011`、`#012`、`#013` 共 3 项已完成工程验收待用户人工确认；`#014` 1 项待实施（核心积压已由 `#015` 与 `#016` 全覆盖分治）。

---

## 总览索引表

| 序号 | 日期时间 | 优先级 | 状态 | 交付提交 | 需求标题 | 调研结论 | 详情文档 |
|---|---|---|---|---|---|---|---|
| `#001` | `2026-12-09 13:18` | **P1** | `[x] 已实现` | `d8839e6d` / `117f7997` | TodoList / Agent Plan 卡片视觉样式与全链路微动效重构（深度对齐 Arc Agent Plan） | 已实现并验收 PASS（L2 `molecules/agentplan/` + 6 态矢量 + 双主题舒展/紧凑/折叠 2x 视觉全过） | [001-20261209-1318-agent-plan-todo-card-redesign.md](2026-12-09/001-20261209-1318-agent-plan-todo-card-redesign.md) |
| `#002` | `2026-12-09 13:35` | **P1** | `[x] 已实现` | `d8d7c81d` | 多智能体形象升级：复刻 Arc AI Mascot 多状态丝滑表情小精灵 | 已实现并验收 PASS（L2 `atoms/mascot/` 7 态连续动效 + 420ms 融合 + 16 色盘 + 静态停钟全过） | [002-20261209-1335-ai-mascot-expressive-agent-avatar.md](2026-12-09/002-20261209-1335-ai-mascot-expressive-agent-avatar.md) |
| `#003` | `2026-12-09 13:35` | **P1** | `[x] 已实现` | `92054557` | 多智能体交互重构：主会话 Agent Status 纯正灵动岛胶囊 + 移除右侧下拉筛选菜单 | 已实现并验收 PASS（L2 `agentplan/status/` 原地弹簧变形 + 右侧筛选下拉彻底移除 `legacy_roster_dropdown_keys=[]`；位置迁移与动效精修转 `#016`） | [003-20261209-1335-main-chat-agent-status-dynamic-island.md](2026-12-09/003-20261209-1335-main-chat-agent-status-dynamic-island.md) |
| `#004` | `2026-12-09 16:55` | **P1** | `[x] 已实现` | `d275553c` | Agent Plan 卡片精细复刻升级（全量多行执行细节轨迹流 + Arc 原版交互视觉打磨） | 已实现并验收 PASS（全量多步 Substeps 轨迹 + 历史步可折叠展开 + 精简 Header + Footer 唯一 1px 描边 Pause/Resume，双主题 2x 逐帧全过） | [004-20261209-1655-agent-plan-full-substeps-and-arc-polish.md](2026-12-09/004-20261209-1655-agent-plan-full-substeps-and-arc-polish.md) |
| `#005` | `2026-12-09 16:55` | **P1** | `[x] 已实现` | `96280f34` / `f3c9e434` | 多智能体形象精细重构（彻底去外圈丑边框 + 完整复刻 Arc AI / Ghost / Cube / Pixel 四大 Mascot 家族） | 已实现并验收 PASS（4 大家族 × 7 态无边框纯 GPU 绘制 + 8 内置角色与 4 家族选择器焕新 + 全仓/灵动岛/详情头 Variant 联动，24 帧双主题全过） | [005-20261209-1655-arc-mascot-family-and-borderless-redesign.md](2026-12-09/005-20261209-1655-arc-mascot-family-and-borderless-redesign.md) |
| `#006` | `2026-12-09 17:23` | **P1** | `[x] 已实现` | `fc3f50d4` / `d86b6ee8` / `4ed6cd45` / `f49f400d` | 重写并统一计划模式与 TodoList（1:1 复刻 Arc Agent Plan Draft/Running/Done + 右侧节点详情联动编辑 + 对话尾区完成报告） | 已实现并验收 PASS（纯 MyGo 1.0 响应式统一模型 + Draft/Running/Done 原地 0.0px 无缝变形 + 右侧双向编辑与执行档案 + 16ms 逐帧全过） | [006-20261209-1723-unified-plan-mode-arc-draft-and-node-detail.md](2026-12-09/006-20261209-1723-unified-plan-mode-arc-draft-and-node-detail.md) |
| `#007` | `2026-12-09 21:16` | **P1** | `[x] 已实现` | `727aa119` | 斜杠命令上拉菜单极简美学重构（精雕边框/单行密度/关键词高亮）与移除输入框冗余提示行 | 已实现并验收 PASS（零头尾 `34px` 单行浮层 + 与输入框齐平 `RCard=14` + 蓝字关键词高亮 + 移除 `BuildCommandArgHintRow` + `@`/`$` 视觉统一） | [007-20261209-2116-slash-command-popover-redesign-and-clean-composer.md](2026-12-09/007-20261209-2116-slash-command-popover-redesign-and-clean-composer.md) |
| `#008` | `2026-12-09 23:53` | **P0** | `[x] 已实现` | `ac54d029` / `cba0d3fa` / `4f3973e2` / `17539794` / `fadaa0de` / `f25649ac` | 对话尾区、子智能体灵动岛、计划卡片、右侧计划面板与斜杠菜单「极致极简去过度设计」精简重构 | 已实现并验收 PASS（协同 `#025` 全 7 项硬指标双主题 2× 真机终验 PASS：胶囊正上方极简 Popover `0.0px` 不顶飞、正文无边框轻量单行、宽屏 `760px/960px` 收紧、计划卡底部居中齐平停靠+三删+双重默认收起+19 子项展开零裁切、右侧 `panel/plan` 去监控流水账与转圈、通栏柔边斜杠菜单与 `/plan` 纯蓝字） | [008-20261209-2353-minimalist-de-overdesign-pass.md](2026-12-09/008-20261209-2353-minimalist-de-overdesign-pass.md) |
| `#009` | `2026-12-10 00:30` | **P0** | `[x] 已实现` | `20282907` / `901e2262`–`76152c4b` / `683961f4` | 根治「为卡 400 行恶意压行/机械碎拆」反模式——强制统一封装解耦、升级工程规范与新增 CI 可读性门禁 | 已实现并验收 PASS（协同 `#024` 落地 650 行规范升级 + Go AST 5 规则门禁与 36/36 自测 + 7 路垂直域公共封装降重清零全部 347 文件 / 1,487 处违规与 2 处 R5 重命名 + 基线归零启用全仓 1,707 文件 0 违规零豁免硬约束，全量门禁/109 包 `-race`/120FPS 4/4/真渲染回归全绿） | [009-20261210-0030-anti-line-cramming-clean-abstraction-and-lint.md](2026-12-10/009-20261210-0030-anti-line-cramming-clean-abstraction-and-lint.md) |
| `#010` | `2026-12-10 06:26` | **P0** | `[x] 已实现` | `4d14db51` / `c76f1b22` / `dba311ee` | 侧边栏悬停卡片与计划卡片「极致极简再减法」（2–3 行悬停摘要、去计划总报告并完结自动消失、去执行底栏与去右侧栏自动联动） | 已实现并验收 PASS（协同 `#026`/`#027` 净删 3 份死代码文件与 `cards.Host.OpenPlanPanel` 死字段：侧栏悬停 2–3 行屏蔽临时工作区与冗余报表、计划卡去总报告并完成平滑归零 `0.0px` 占位、去执行/暂停态底栏仅留 Draft 态、取消点击步骤及草案自动弹右侧计划栏；实机 Metal 2× 与整窗 2× 双主题审图及全量门禁/`-race`/120FPS 全绿） | [010-20261210-0626-minimalist-sidebar-hover-and-plan-card-stripping.md](2026-12-10/010-20261210-0626-minimalist-sidebar-hover-and-plan-card-stripping.md) |
| `#011` | `2026-12-10 09:42` | **P0** | `[~] 工程验收通过` | `d3ef47fa` | MyGo 1.0 技术栈收口与兼容边界 | T1–T7 工程实现、独立复核、全量门禁/竞态/严格 120FPS（4/4）与零干扰后台 E2E（4 场景 12 帧）全绿 PASS（43 结构体 0 双轨、`newHarness` 零白名单 424/426 PASS）；T5 拟退役决策与用户人工验收待确认 | [详情](2026-12-10/011-20261210-0942-mygo10-cleanup-zero-compat-plan.md) |
| `#012` | `2026-12-10 09:54` | **P1** | `[~] 工程验收通过` | `d3ef47fa` | 项目架构、重复实现封装与可维护性验收 | 六域 218 包盘点冻结分母 `17`，完成 E1–E3/E5–E17 迁移与 E4 契约裁决，覆盖率 **`16/17 = 94.1% > 50%`** 且逐批独立 A1–A8 PASS，结清 5 项结构债；真机 Windows 运行与用户人工验收待确认 | [详情](2026-12-10/012-20261210-0954-cohesive-abstractions-and-maintainability.md) |
| `#013` | `2026-12-10 15:10` | **P0** | `[~] 工程验收通过` | `d3ef47fa` + 收口提交 | 统一交互动效封装、原子化组合式 UI 底座与全链路体验精修 | B1–B6 全批实现、菜单右抖根治与全站浮层动效单一来源收口、逐文件精查、全量 `make check`/`make merge-parity`/受影响包 `-race`/严格 120FPS 4/4 与后台 Metal E2E+2× 视觉审图全绿 PASS，本地 `Plume.app` 已重建重启；待用户实机人工验收 | [详情](2026-12-10/013-20261210-1510-unified-ui-primitives-motion-and-ux-polish.md) |
| `#014` | `2026-12-10 17:15` | **P1** | `[ ] 待实施` | 待交付 | 全仓原子化、高聚合低耦合深度审计与长效维护收口方案 | 基于 `HEAD=d3ef47fa` 全仓 223 包 / 1,719 文件 AST 审计建档，固化硬红线基线并登记 G1–G7 细粒度维护缺口待分批收口 | [详情](2026-12-10/014-20261210-1715-architecture-cohesion-coupling-deep-audit.md) |
| `#015` | `2026-12-10 18:20` | **P1** | `[x] 已实现` | `13917496` | UI/UX 设计系统规范落地与 CI 机械门禁建设逐项 TodoList | 已实现并验收 PASS（**73/73 · 100.0%** Phase A–F 全闭环：U1–U7 AST 门禁/39 自测/169 条目双向棘轮且 L2 U1 与全仓 U2–U7 全零豁免、13 路三端导入矩阵清 42 包/123 过期边 0 残留、L2 33 文件/`#hex` 9 文件/`ClipPath`/流光字全收口、`make check`/`race-changed` 36/36/120FPS 4/4/8 屏快照/后台 Metal E2E 零故障全绿） | [详情](2026-12-10/015-20261210-1820-ui-ux-design-system-and-ci-governance-todolist.md) |
| `#016` | `2026-12-10 21:35` | **P1** | `[x] 已实现` | `bfa53150` | 后端内核、统一数据层与纯血 MyGo 1.0 单轨架构逐项 TodoList | 已实现并全栈终验 PASS（**120/120 · 100.0%** Phase A–H 全闭环：B1–B7 零豁免空基线与 47/47 自测、L0 `sqlitedb` v6 无锁读 819 RO/0 BUSY + `jsonstore` 与 42 处裸写盘归零、零双轨与 `pane.ChatPane` 单轨、细粒度信号零重建、`Runtime`/`OverlayUIState`/7大`Host` 解耦、3,418 词条 `infra/locales` 与 225 包纯净 `doc.go`、`make check-full`/`check-sdk`/`race`/120FPS 4/4/8 屏快照/后台 Metal E2E 全绿） | [详情](2026-12-10/016-20261210-2135-backend-data-and-pure-mygo10-single-track-todolist.md) |
| `#017` | `2026-12-11 03:20` | **P0** | `[x] 已实现` | `bfa53150` | 跨平台在线自动更新与二进制差分增量更新（Online & Delta OTA）逐项 TodoList | 已实现并全栈终验 PASS（**22/22 · 100.0%** Phase A–E 全闭环：L0 `internal/infra/platform/ota` 落地 Ed25519 双层验签 + `zstd` 差分 + HTTP `Range` 真断点续传与失败自动回退全量 + 三端原子替换自愈回滚，`mygo.json` 与 `release.yml` 包体定型前置 + 最近 3 版滚动差分矩阵，本地实测补丁缩减 `93.64%–99.99%`；L3 增量节省对比/速率/6h 巡检预下载与退出刷盘；`make check`/`check-sdk`/17 包 `-race`/120FPS 4/4 及 2× 双主题后台 E2E 与弹窗 3 态审图全绿） | [详情](2026-12-11/017-20261211-0320-online-delta-incremental-update.md) / [架构规范](../features/online-incremental-update.md) |
| `#018` | `2026-12-11 18:48` | **P1** | `[x] 已实现` | `bfa53150` | 会话切换分层微流体转场与右侧概览（环境）卡片顺滑呼吸动效 | 已实现并全栈终验 PASS（**12/12 · 100.0%** Phase A–D 全闭环，接续 `#031` 零拖影地基：修复 `ResetForSession` 误清 `DockedActive`/`RightPlanDocked`、停靠概览卡外框常驻 + `180ms` 临界阻尼弹簧高度与按分区细粒度更新、专属区块 `140ms` 轻浮落位、计划卡 `160ms`/`90ms` 联动、中栏 `0.30→1.0` `110–120ms` 不白屏轻呼吸、顶栏/模型/幽灵词 `110ms` 淡切与辅助条 `150ms` 弹簧；通过 `make check`、`-race`、120FPS 4/4 与后台 E2E 2× 宽屏双卡及连续快切双主题审图全绿） | [详情](2026-12-11/018-20261211-1848-session-switch-and-env-card-micro-transitions.md) |

---

## 分项摘要与验收清单

### `#001` TodoList / Agent Plan 卡片视觉样式与全链路微动效重构（`2026-12-09 13:18`｜P1｜`[x] 已实现`）
- **详情文档**：[001-20261209-1318-agent-plan-todo-card-redesign.md](2026-12-09/001-20261209-1318-agent-plan-todo-card-redesign.md)
- **参考标杆**：Arc UI `Agent plan`（`https://uiarc.dev/components/agent-plan`）截图与官方规范，完整落地 Header + 二合一 `2px` 弹簧进度底线、6 态独立图形编码（绿盘白勾 220ms 描边绘制 / 旋转弧 + 扫光 / 暂停双杠 / 红盘白感叹号 / 虚线跳过 / 空心待办）、单步 `tnum` 耗时、`Added by agent` 标记与 1.6s 微光洗入、进行中/失败态子活动明细行、失败态内联 `Retry` + `Skip` 按钮与底部状态 Footer。
- **架构落位**：因 `internal/app/chat/transcript/cards/` 已达 12 个生产文件硬上限，而 `internal/ui/molecules/` 当前仅 6 个子目录（上限 7），将纯视觉通用组件沉淀至新建 L2 包 `internal/ui/molecules/agentplan/`（零 `*app` 依赖、≤ 4 文件、每文件 ≤ 400 行），业务侧 `todo_card*.go` 负责从消息流自动推导耗时/子活动/新增标记/失败原因并完成 4 落位装配，同时消除 `todo_card.go:233` 整卡重建。
- **交付与验收（`d8839e6d` / `117f7997`）**：
  - [x] 扩展 `workflow/todo.go` 与 `tool_workflow.go` 支持可选 `skipped` 态及可选元数据（100% 兼容旧会话），升级 `todo_card_extract.go` 实现带缓存的消息流自动推导引擎。
  - [x] 实现 `internal/ui/molecules/agentplan/` 全套样式、6 态图形、临界阻尼弹簧与微动效（零 `el.Mask` / 零 `clipMasker` 及 `ReduceMotion` 瞬切），补齐中英双语 i18n 并接入 `PlumeSwapText` Footer 与统一 `DropdownChevron`。
  - [x] 改造 `todo_card.go` / `todo_card_mark.go` 接入 `agentplan.Card` 并保持 4 落位互斥与 `#009` 审批卡退场接力协同，跑通 `agentplan_test.go`、`todo_card_test.go`、`make check`、`-race` 及浅/深双主题舒展/紧凑/折叠 2x 视觉验收 PASS。

### `#002` 多智能体形象升级：复刻 Arc AI Mascot 多状态丝滑表情小精灵（`2026-12-09 13:35`｜P1｜`[x] 已实现`）
- **详情文档**：[002-20261209-1335-ai-mascot-expressive-agent-avatar.md](2026-12-09/002-20261209-1335-ai-mascot-expressive-agent-avatar.md)
- **核心设计**：完整复刻 Arc `AI mascot` 鹅卵石本体 + 体积微阴影 + 胶囊眼 + 前后景伴生光点；7 态连续无接缝动画（`idle`/`listening`/`thinking`/`writing`/`done`/`error`/`stopped`），任意状态切换平滑融合 `420ms`，`<56px` 自动切换清晰紧凑版，多只智能体沿用 16 色不撞脸分配算法。
- **架构落位**：新建 L2 独立原子包 `internal/ui/atoms/mascot/`（规避 `atoms/display/` 11/12 文件满额风险），通过 `display.AgentAvatar` / `AgentAvatarAnimated` 零破坏桥接全仓调用点。
- **交付与验收（`d8d7c81d`）**：
  - [x] 实现 `internal/ui/atoms/mascot/` 全套纯 GPU 矢量绘制、连续运动学与 `420ms` 融合插值（零 `el.Mask`/零 `clipMasker`、静态终态与 `ReduceMotion` 自动停帧零空转 CPU）。
  - [x] 桥接 `display/agent_avatar.go` 与 `avatar_pile.go`，补全独立无头测试并通过浅/深双主题 72px 大尺寸 / 22px 紧凑尺寸 / 16 色盘 2x 视觉验收 PASS。

### `#003` 多智能体交互重构：主会话 Agent Status 纯正灵动岛胶囊 + 移除右侧下拉筛选菜单（`2026-12-09 13:35`｜P1｜`[x] 已实现`）
- **详情文档**：[003-20261209-1335-main-chat-agent-status-dynamic-island.md](2026-12-09/003-20261209-1335-main-chat-agent-status-dynamic-island.md)
- **核心设计**：在主会话底部执行区（主会话 loading 即可见）落地纯正 Arc `Agent status` 灵动岛胶囊——收起态展示活体环 + `#002` AI Mascot + `180ms` 垂直滚词摘要 + `tnum` 计时；点击后**原地弹簧变形展开**为多智能体活体面板，直观呈现所有在跑智能体进度、实时步骤与控制；点击单只智能体立即在右侧边栏聚焦展示完整细节；**彻底废除右侧边栏顶部筛选下拉菜单与主区旧式向上弹出下拉名单**。
- **架构落位**：L2 通用 `StatusIsland` 归入 `internal/ui/molecules/agentplan/status/`（严守 `molecules/` 目录扇出 ≤ 7 红线）；`subagents/cards.go`、`panel.go`、`panel_detail.go` 原地替换瘦身（严守单包 ≤ 12 文件红线）。
- **交付与验收（`92054557`）**：
  - [x] 实现 `StatusIsland` 原地弹簧变形胶囊与展开卡片，零 `el.Mask` / 零 `clipMasker`，支持 Esc/点外收回与键盘导航。
  - [x] 在 `subagents/cards.go` 接入主会话灵动岛并移除旧式下拉名单，在 `panel.go`/`panel_detail.go` 彻底移除右侧顶部筛选下拉菜单（实机验证 `legacy_roster_dropdown_keys=[]`）并升级为搭载 `#002` AI Mascot 的纯净详情头，更新全部回归测试并通过双主题 E2E 验收 PASS。（后续迁入对话流上下文尾部与展开/收起精修转入缺陷 `#016`。）

### `#004` Agent Plan 卡片精细复刻升级（全量多行执行细节轨迹流 + Arc 原版交互视觉打磨）（`2026-12-09 16:55`｜P1｜`[x] 已实现`）
- **详情文档**：[004-20261209-1655-agent-plan-full-substeps-and-arc-polish.md](2026-12-09/004-20261209-1655-agent-plan-full-substeps-and-arc-polish.md)
- **核心升级**：彻底补齐并行多智能体（`task`/`subagent`）与全工具的实时多行 Substeps 轨迹流（修复 `todo_card_mark.go:314` 静默丢弃、解除 `todoMaxSubsteps=3` 硬截断、修复并发签名缓存漏刷、保留每步历史轨迹并支持点击已完成步骤展开/收起）；精修 Arc 原版质感（去掉 Header 与行悬停重复暂停入口，Footer 右侧精雕带 `1px` 浅描边 + `Pause`/`Play` 图标的精致按钮，卡片圆角统一 `p.RDialog`，进度条首步即有微推进反馈）。
- **交付与验收（`d275553c`）**：
  - [x] 升级 `todo_card_extract.go` / `todo_card_mark.go` 与 `state/workflow/{todo_substep,todo_timeline}.go` 实现全量多步轨迹提取与并发签名哈希，补齐 7 路并发子智能体 + 多工具无漏采回归测试（`todo_substep_test.go` / `todo_card_substeps_test.go` 全绿）。
  - [x] 精修 `internal/ui/molecules/agentplan/` 头部、Footer 唯一 `1px` 描边暂停/继续钮、多行 Substeps 约 100ms 平滑滑入、历史步骤 200ms 折叠/展开及 32→176ms 描边画勾，通过浅/深双主题 2× 逐帧审计与全量门禁 PASS。

### `#005` 多智能体形象精细重构（彻底去外圈丑边框 + 完整复刻 Arc AI / Ghost / Cube / Pixel 四大 Mascot 家族）（`2026-12-09 16:55`｜P1｜`[x] 已实现`）
- **详情文档**：[005-20261209-1655-arc-mascot-family-and-borderless-redesign.md](2026-12-09/005-20261209-1655-arc-mascot-family-and-borderless-redesign.md)
- **核心升级**：彻底清除 `mascot_draw.go:192-193` 外轮廓描边环与 `avatar_pile.go`/`status_mascots.go` 叠堆灰白圆币脏圈；修正眼色逻辑（饱和本体配纯净明亮白眼）；在 `internal/ui/atoms/mascot/` 完整精细复刻 **AI Mascot（双层错位暗面软卵石）+ Ghost Mascot（Hermite 3 波裙摆与半透明灵体/钢笔）+ Cube Mascot（真 3D 凸包圆角投影 90° 自转）+ Pixel Mascot（24×24 CRT 像素机器人 40ms 步进）** 四大家族；全面焕新「设置 → 智能体」8 个内置智能体（4 形态 × 8 精致色 + 悬停互动表情）、头像选择器（4 家族 + 16 色盘 + 表情预览）与全仓全部调用点。
- **交付与验收（`96280f34` / `f3c9e434`）**：
  - [x] 实现 4 大家族 × 7 态纯 GPU 绘制（`mascot_draw_{pebble,ghost,cube,pixel}.go`）与无损兼容全部 16 种历史 `AvatarShape` 映射，补全独立单测与静态停钟/防撞色测试。
  - [x] 全仓调用点（含 `f3c9e434` 灵动岛胶囊簇、展开列表与右侧单智能体详情头）完整透传 `Variant` + `Palette` 并去除外圈边框与公转穿模，通过浅/深双主题 24 帧动态序列审计及真机「设置 → 智能体」8 角色 4 家族与选择器核验 PASS。

### `#006` 重写并统一计划模式与 TodoList（1:1 复刻 Arc Agent Plan Draft/Running/Done + 右侧节点详情联动编辑 + 对话尾区完成报告）（`2026-12-09 17:23`｜P1｜`[x] 已实现`）
- **详情文档**：[006-20261209-1723-unified-plan-mode-arc-draft-and-node-detail.md](2026-12-09/006-20261209-1723-unified-plan-mode-arc-draft-and-node-detail.md)
- **核心升级**：彻底打通旧计划模式（`submit_plan`/`panel/plan`）与 `todo_write` 为单一结构化 Agent Plan 生命周期，统一支撑「计划模式（Draft 审核编辑 → `Keep planning` AI Review → `Approve plan` 原地转执行）」与「普通自动模式（AI 自主规划立即执行）」双轨；卡片内嵌于对话结束正下方上下文区，点击任意计划节点在右侧边栏平滑打开/切换该节点详情（Draft 态支持右侧继续编辑细节并双向同步，执行/完成态展示完整工具轨迹与产物）；计划完成后于对话结尾上下文区自然呈现计划完成报告并支持右侧深度联动；所有非线性微动效完成高帧率序列逐帧真机验收。
- **交付与验收（`fc3f50d4` / `d86b6ee8` / `4ed6cd45` / `f49f400d`）**：
  - [x] 统一核心层 `Plan/Todo/Report` 数据模型、工具协议与提示词（100% 兼容历史会话），完整落地 Arc 原生 Draft 态交互（拖拽/`Alt+↑↓`/原地编辑/`+ Add step` 260ms 临界阻尼滑入/`Suggested` 34ms 流现与 1.8s 浅光洗入/`Keep planning`/`Approve plan` 16ms×12 帧原地无缝变形 `X=371.0` `0.0px` 漂移、0 重建，`ApprovalFloatH==0` 绝不压盖输入框）及对话尾区完成报告与普通自动模式双轨。
  - [x] 演进右侧边栏 `panel/plan` 为节点详情与双向编辑器（Draft 双向编辑、Running 执行档案、Done 完整报告联动、节点 `4px ease-out` 柔和淡切、0 蓝竖条），全量门禁、23 核心包 `-race`、严格 120FPS 预算、双轨 16ms 2× Retina 逐帧审计与真机 Metal `sample`（`waitLast=0 / syncAtlas=0 / clipMasker=0`）全部 PASS。

### `#007` 斜杠命令上拉菜单极简美学重构（精雕边框/单行密度/关键词高亮）与移除输入框冗余提示行（`2026-12-09 21:16`｜P1｜`[x] 已实现`）
- **详情文档**：[007-20261209-2116-slash-command-popover-redesign-and-clean-composer.md](2026-12-09/007-20261209-2116-slash-command-popover-redesign-and-clean-composer.md)
- **核心升级**：彻底砍掉 `command_menu.go` 冗余顶栏、底部快捷键条、分组硬横线与 `48px` 双行大块；精雕与输入框等宽齐平的 `1px` 细腻边框 + 克制微阴影 + `RCard=14` 圆角浮层；统一清爽 `34px` 单行排布（`16×16` 图标 + 加粗命令名 + 单行浅灰描述 + 可选右对齐来源标签）、搜索关键词在命令名与描述中的精准主题蓝高亮、四边 `5px` 同心柔滑灰选中态与纤细滚动条；彻底移除 `chat_composer.go` 输入框内冗余 `BuildCommandArgHintRow` 提示行；同步统一 `@`/`$` 上拉补全菜单外观。
- **交付与验收（`727aa119`）**：
  - [x] 重构 `internal/ui/molecules/overlay/command_menu.go` 与 `composer_autocomplete_ui.go` 实现极简无头尾 `34px` 单行高密度菜单与命令名/描述双主题蓝字关键词高亮，协同 `#020` 实现常驻 Popover 零重建（20 次 Hover 挂载 `==1`）与丝滑微动效。
  - [x] 移除 `chat_composer.go` 输入框内冗余提示行并统一 `@`/`$` 补全视觉语言，浅/深双主题 2× 真机截图核验与全量门禁全部 PASS。

### `#008` 对话尾区、子智能体灵动岛、计划卡片、右侧计划面板与斜杠菜单「极致极简去过度设计」精简重构（`2026-12-09 23:53`｜P0｜`[x] 已实现`）
- **详情文档**：[008-20261209-2353-minimalist-de-overdesign-pass.md](2026-12-09/008-20261209-2353-minimalist-de-overdesign-pass.md)
- **核心减法**：全面清除过度设计与冗余视觉元素——① 子智能体胶囊放在正文下、操作栏上，点击展开改锚定正上方极简浮层（文档流高度与上下文位移严格 `0.0px`），仅保留极轻小标题 + `[小精灵] 名字` 纯列表；② 正文子智能体调用改为 `24px` 无边框轻量单行 `[小精灵] 名字 · 做了啥`；③ 收紧宽屏单栏对话与输入框舒适最大宽至 `760px`（宽屏选项 `960px`）；④ 计划卡片（含宽屏历史纯 `todo_write` 会话）统一回归输入框正上方专属停靠槽，删除黑粗进度条、刺眼蓝色选中大框、行尾 `>` 与一切内部间隔线，所有步骤子项（含进行中）默认全收起；⑤ 砍掉右侧 `panel/plan` 三 Tab 监控后台、工具流水账与关联子智能体列表，回归纯粹节点详情查看与编辑；⑥ 斜杠上拉菜单改极细单层柔边 + 通栏浅灰轻选中条（零盒套盒）；⑦ 输入框 `/plan` 仅留纯净主题蓝字、删除浅蓝底块。
- **交付与验收（`ac54d029` / `cba0d3fa` / `4f3973e2` / `17539794` / `fadaa0de` / `f25649ac`）**：
  - [x] 协同 P0 `#025` 在批次 8 全面完成全部极简减法改造，无损融合上游 `2964a156` 零重建语言热切换；浅/深双主题 2× Retina 真机逐项亲审全 7 项硬指标 **VERDICT: PASS**，点击胶囊上下文位移 `0.0px`，历史 8 智能体会话 19 条子项底部停靠居中齐平展开零裁切，全量门禁、8 并发压测与 3 组真机 Metal `sample` 全零通过。

### `#009` 根治「为卡 400 行恶意压行/机械碎拆」反模式——强制统一封装解耦、升级工程规范与新增 CI 可读性门禁（`2026-12-10 00:30`｜P0｜`[x] 已实现`）
- **详情文档**：[009-20261210-0030-anti-line-cramming-clean-abstraction-and-lint.md](2026-12-10/009-20261210-0030-anti-line-cramming-clean-abstraction-and-lint.md)
- **核心治理**：联动上游 `#024` 压行审计与已放宽至 `650` 行的单文件红线，彻底根治历史遗留的恶意压行与机械碎拆反模式——① 升级 `AGENTS.md` 第 2 节确立 5 条 AST 反压行红线与优先统一封装降重原则；② 新增 Go AST 静态门禁 `scripts/ci/check-code-readability.sh`（36 项自测全绿）并接入 `check.sh`/`check-fast.sh`；③ 批次 8 阶段 A 零新增压行把关达标（`0` 违规）；④ 批次 9 经 7 路垂直域 Swarm 零冲突并行重构，清零全部 **347 文件 / 1,487 处**历史违规（含 2 处 R5 语义重命名）并清零基线启用全仓零豁免硬门禁。
- **交付与验收（`20282907` / `901e2262` / `7d8cb2ff` / `2b556005` / `ffe876a6` / `c5a73380` / `8d072aa7` / `76152c4b` / `683961f4`）**：
  - [x] 升级 `AGENTS.md` 第 2 节并落地 `check-code-readability.sh`（Go AST 5 规则 + 36/36 自测全绿，接入 `check.sh`/`check-fast.sh`）。
  - [x] 批次 9 经 7 路垂直域完成全仓 347 文件 / 1,487 处违规的统一封装降重与自然排版，基线彻底归零（`1,707` 手写生产文件 `0` 违规），全量 `make check`（212 非 `shell` + `pkg` + 416 `shell` 单测 + Windows 交叉编译）、`make check-sdk`（12/12 反例）、109 改动子包 `-race`、`TestPerf120FPSBudgetsGate`（4/4）与真渲染/零重建语言切换回归（9+8 项）100% 绿灯 PASS。

### `#010` 侧边栏悬停卡片与计划卡片「极致极简再减法」（2–3 行悬停摘要、去计划总报告并完结自动消失、去执行底栏与去右侧栏自动联动）（`2026-12-10 06:26`｜P0｜`[x] 已实现`）
- **详情文档**：[010-20261210-0626-minimalist-sidebar-hover-and-plan-card-stripping.md](2026-12-10/010-20261210-0626-minimalist-sidebar-hover-and-plan-card-stripping.md)
- **核心减法**：① `#010-A` 侧边栏会话悬停卡片删除子插件统计网格（`-181` 行）、`未定价`、`主会话缓存命中`、`读缓存`、`输入/输出拆分`与 `chat-<uuid>` 临时工作区目录，仅留 2–3 行清爽摘要；② `#010-B` 彻底删除计划总报告（删除 `plan_report.go` 与 `panel_plan_detail_report.go` 及关联死代码），`PhaseDone` 与纯 `todo_write` 全部完成后自动平滑消失且 `dockH` 精准归回纯输入框高度（`0.0px` 多余占位）；③ `#010-C` 彻底取消执行/暂停态底栏，仅保留 `Draft` 草案审核三操作栏并在批准后折叠归零；④ `#010-D` 彻底取消点击步骤及草案/执行自动弹出右侧计划栏并移除 `cards.Host.OpenPlanPanel` 死字段。
- **交付与验收（`4d14db51` / `c76f1b22` / `dba311ee`）**：
  - [x] 协同 P0 `#026` / `#027` 在批次 10 完成全部 4 项极简减法与 3 份死代码文件净删，补齐并更新全套先红后绿回归单测（`minimal_strip_010_test.go`、`todo_card_010_regression_test.go`、`sidebar_hover_card_regression_test.go`、`unified_plan_006_e2e_test.go`、`approval_ghost_drag_regression_test.go`）。
  - [x] 零干扰后台 `-tags=e2e` 实机 Metal 2× 双主题 + 完整 `shell` 2× 双主题逐项审图与全量 `make check`（1,704 文件 0 压行违规 + 416 `shell` 单测 + Windows 交叉编译）、11 改动子包 `-race`、严格 120FPS 4/4（`0.17ms / 0.13ms / 1.06ms / 1.14ms`，`previewDrift=0.0px`）与真渲染/语言热切换回归（8+9 项）100% PASS。

### `#011` MyGo 1.0 技术栈收口与兼容边界（P0，`[~] 工程验收通过`，待人工验收）

- [x] 深度评审已归档，初稿 PR-1 至 PR-6、Stage 7 已逐项映射到修订方案 T1 至 T7。[需求详情](2026-12-10/011-20261210-0942-mygo10-cleanup-zero-compat-plan.md)
- [x] 按 T1 至 T4 完成窗口生命周期与 Toast 归属、主题作用域与 13 色逐像素采样（12 项非 Accent `maxDiff==0` 迁 27 处）、43/43 控件结构体零双轨与 IME/等待者生命周期、四行语言交互矩阵中→英→中及 `SD-1` 结清；T5 完成数据契约回归与 4 项拟退役产品决策单列。
- [x] T6 至 T7 完成 `newHarness` 零白名单三类审计（揭露并根治 5 组生产信号违规，反例证伪后 `make test-shell` 424 PASS / 2 显式开关 SKIP / 0 FAIL）、测试 `time.Sleep` 治理（52→4）、三位独立 Swarm 复核员全绿、全量 `make check`/`make merge-parity`/`make race-changed`/严格 120FPS 4/4 与零干扰后台 `-tags=e2e` 4 场景 12 帧实跑 PASS。
- [ ] 用户人工验收、T5 拟退役产品决策及正式提交记录待维护者确认。

### `#012` 项目架构、重复实现封装与可维护性验收（P1，`[~] 工程验收通过`，待人工验收）

- [x] 已核对三个首批实现组与一组已有策略差异，列出生产调用方、拟归属和验收边界。[需求详情](2026-12-10/012-20261210-0954-cohesive-abstractions-and-maintainability.md)
- [x] 已补齐目录与模块归属、文件布局、接口/状态所有权、中文注释样例和 A1 至 A8 逐批质量清单。
- [x] 六域 218 包 1,703 文件盘点并冻结固定基线分母 `|E| = 17`，完成 E1–E3 首批试点、E4 25 样本三路契约裁决（保留 `netguard.sameOrigin`，收敛严格同源 `2→1` 至 `netguard.SameOriginStrict`）与 E5–E17 跨六域迁移，覆盖率达 **`16 / 17 = 94.1% > 50%`**（唯一余项 `E18` Windows Job Object 有证据留作下批）。
- [x] 登记六域 7 项结构债（结清 `SD-1`/`SD-4`/`SD-6`/`SD-7`，锁定 `SD-5` 回归，规划 `SD-2`/`SD-3`）与未验证平台（真实 Windows OS 运行时），全部 16 组经独立 Swarm 成员逐批通过 A1–A8 复核（含 E1/E17 两轮 REOPEN 整改复验转 PASS）与全量 `make check`/`make check-sdk`/`make merge-parity`/`make race-changed` PASS。
- [ ] 真实 Windows 宿主运行补验、用户人工验收与正式提交记录待维护者确认。

### `#013` 统一交互动效封装、原子化组合式 UI 底座与全链路体验精修（`2026-12-10 15:10`｜P0｜`[~] 工程验收通过`，待人工验收）

- **详情文档**：[013-20261210-1510-unified-ui-primitives-motion-and-ux-polish.md](2026-12-10/013-20261210-1510-unified-ui-primitives-motion-and-ux-polish.md)
- **核心目标**：在 `internal/ui/` 落地统一动效出口（`tokens/motion`）与高复用原子底座（`atoms/primitive/{clickable_box,surface,backdrop_blur,text,focus_ring}` + `atoms/feedback/notice_bar`），同步修复真机 6 处体验缺陷——① 计划卡进行中步骤文字溢出碰撞与右栏代码块裁切；② Plan / Plan Mode 卡片彻底去折叠操作并恢复点击进入右侧 `panel/plan` 详情；③ 子智能体状态浮层清晰呈现运行中置顶与呼吸标识；④ 停机恢复行重构为克制轻量内联提示条并修正误报；⑤ 对齐 Satin 标杆的图片原位非线性开合灯箱（340ms/260ms/220ms、1× 单击关闭、可见裁切区、单层零白闪）；⑥ 彻底消除侧栏与全站菜单位移动、统一零位移原位微缩淡入/淡出封装。
- **执行与验收纪律**：按 B1–B6 分批推进，**每完成 1 批必须执行 `make check-fast` + 受影响包 `-race` 扫描并逐文件通读审查全部新增/改动 `.go` 代码**，修复全部问题后再进下一批；收口完成全量门禁、严格 120FPS、零干扰后台 `-tags=e2e` 全交互截帧审图及 `make build` 重启真机体验。
  - [x] B1：沉淀 `tokens/motion` 统一动效出口、`atoms/primitive` 五大原子与 `feedback/notice_bar`，更新 `ALLOWED_MATRIX` 并通过逐文件审查。
  - [x] B2：统一全站菜单/弹层零位移动效封装（`Popover` / `PopoverHost` / `MenuItem` / `CommandMenu` / `sidebar_session_menu`）并通过逐文件审查。
  - [x] B3：根治计划卡文字溢出、落地无折叠清爽 Plan 卡 + 右侧详情联动、补齐子智能体运行态标识与停机轻量提示条并通过逐文件审查。
  - [x] B4：落地 `molecules/overlay/lightbox` Satin 同款原位非线性图片灯箱并接入全站图片触发器，通过逐文件审查。
  - [x] B5：存量 `atoms/action` 与 `molecules/form` 组件全量收口复用 `atoms/primitive`，清除重复五态样板并通过逐文件审查。
  - [x] B6：全量 `make check` / `make merge-parity` / `-race` / 严格 120FPS 4/4 / 12 帧零干扰后台 E2E+2× 视觉审图全绿 PASS，执行 `make build` 重启本地 `Plume.app` 并更新文档。
  - [ ] 用户实机人工验收待维护者确认。

### `#014` 全仓原子化、高聚合低耦合深度审计与长效维护收口方案（`2026-12-10 17:15`｜P1｜`[ ] 待实施`）

- **详情文档**：[014-20261210-1715-architecture-cohesion-coupling-deep-audit.md](2026-12-10/014-20261210-1715-architecture-cohesion-coupling-deep-audit.md)
- **核心范围**：基于 `HEAD=d3ef47fa` 全仓 223 包 / 1,719 生产文件 AST 深度审计，登记并规划分批治理 7 类维护缺口（L2 `atoms/primitive` 全面收口、L3 `Host/Spec` 残留 52 对双轨字段清理、`ALLOWED_MATRIX` 125 条过期白名单边收紧、`OverlayUIState` 与大域 `Host` 解耦、扩展市场词表收归 `infra/locales` 等）。
  - [ ] 按方案分批推进 G1–G7 收口与门禁升级。

### `#015` UI/UX 设计系统规范落地与 CI 机械门禁建设逐项 TodoList（`2026-12-10 18:20`｜P1｜`[x] 已实现 · 73/73 (100.0%)`）

- **详情文档**：[015-20261210-1820-ui-ux-design-system-and-ci-governance-todolist.md](2026-12-10/015-20261210-1820-ui-ux-design-system-and-ci-governance-todolist.md)（主规范：[ui-ux-design-system.md](../features/ui-ux-design-system.md)）
- **分阶段进度（总计 `73 / 73 · 100.0%`，Phase A–F 全链路闭环验收 PASS）**：
  - [x] **Phase A（4/4 · 100.0%）**：完成 12 章完整 UI/UX 与 CI 治理规范文档、`AGENTS.md §3.1` 强制入口绑定与关联索引同步。
  - [x] **Phase B（15/15 · 100.0%）**：落地 `scripts/ci/check-ui-composition.sh` + `ui_composition_ast.go.tmpl`（U1–U7 Go AST 规则、双向棘轮基线与 39/39 `--self-test` 全绿）并完成 `check-fast.sh` / `check.sh` / `Makefile` / GitHub Actions 四接点接入与独立验收 PASS。
  - [x] **Phase C（3/3 · 100.0%）**：升级 `check-imports.sh` + `check_imports.py` 为 13 路三端并发并集反向紧致门禁并默认强制开启，精准清理全仓 42 包 / 123 条过期未用允许边（0 残留），通过 6 项隔离反例、`make check-sdk` 与 `make check-fast` 独立验收 PASS。
  - [x] **Phase D（35/35 · 100.0%）**：完成 `D0` `ClickableBox`（`ToneBare`/`HostElement`）补齐与 D1–D7 全部 33 个 L2 文件收口（`MenuItem` 瘦身至 60 行、`markdown/image.go` 收口无主题辅助并入 U1 白名单、`nativeui/render_layout.go` 清零全仓 U5 末项），同步联动 `ALLOWED_MATRIX` 实现 L2 `internal/ui/**` U1 与全仓 U5 双归零（独立验收 PASS）。
  - [x] **Phase E（12/12 · 100.0%）**：完成 U2 9 文件 `#hex` 收口（`tokens/theme` 稳守 12/12、`markdown/syntax/theme.go` 零依赖入 U2 白名单）、`settings_appearance_theme_cards.go` 纯矢量半平面裁剪清零 U4 与 `primitive.Text.Glide` 彻底替代 `PlumeGlideText`/`Hooks.ActiveTitle`，基线收紧至 169/276，L2 U1 及全仓 U2–U7 全零豁免硬约束（18 包无缓存单测与 `check-fast` 独立验收 PASS）。
  - [x] **Phase F（4/4 · 100.0%）**：完成 `make check`（216 非 `shell` + 427 `shell` 5 分片 + `pkg` + Windows 交叉编译 + `check-plugin-sdk`）、`make race-changed`（36/36 零竞态）、`TestPerf120FPSBudgetsGate`（4/4 达标）、`make snapshots`（补齐 `Makefile:74` `-trimpath=false` 后 8 屏一键 PASS）、后台 Metal E2E（2480×1520 零错误/零 `clipMasker`）及 `ARCHITECTURE.md`（223 包）/`ADR-0005` 架构文档结项终验 PASS（已合入 `13917496`）。

### `#016` 后端内核、统一数据层与纯血 MyGo 1.0 单轨架构逐项 TodoList（`2026-12-10 21:35`｜P1｜`[x] 已实现 · 120/120 (100.0%)`）

- **详情文档**：[016-20261210-2135-backend-data-and-pure-mygo10-single-track-todolist.md](2026-12-10/016-20261210-2135-backend-data-and-pure-mygo10-single-track-todolist.md)（主规范：[backend-data-and-pure-mygo10-architecture.md](../features/backend-data-and-pure-mygo10-architecture.md)）
- **分阶段进度（总计 `120 / 120 · 100.0%`，Phase A–H 全链路闭环验收 PASS）**：
  - [x] **Phase A（4/4 · 100.0%）**：落地 12 章后端内核、统一数据层与纯血 MyGo 1.0 单轨架构规范，同步 `ARCHITECTURE.md`、`AGENTS.md`（含 SQLite 真实白名单修正）及 `#016` 120 项 TodoList 双端索引闭环。
  - [x] **Phase B（14/14 · 100.0%）**：落地 `scripts/ci/check-backend-contracts.sh` + `backend_contracts_ast.go.tmpl`（B1–B7 Go AST 规则、160 条目/269 处双向棘轮基线、47/47 Python 3.9.6 自测全绿）并完成四级 CI 流水线挂接与独立验收 PASS。
  - [x] **Phase C（26/26 · 100.0%）**：建成 L0 `internal/infra/storage/{sqlitedb,jsonstore}`，完成 `diagnostics.db` 与 `sessions.db` Schema v6 关系投影列及 `QueryRO` 无锁并发读迁移（结清 `SD-5`），全量收口 42 处裸写盘并达成 `B2=0, B3=0`，独立验收 PASS。
  - [x] **Phase D（10/10 · 100.0%）**：落地 `preferences_upgrade.go` 边界单次归一化并净删 `Preferences` 5 组双轨字段与 `codetheme.MapLegacy`，单轨化 `Summary.SpawnedFrom`、`draft_codec`、`UnifiedPlan`（净删 `PlanReport` 死代码）与 `SpendRecord`，退役旧 Electron `legacy_import*` 并补全黄金升级语料回归，独立验收 PASS。
  - [x] **Phase E（22/22 · 100.0%）**：已清零 L3 全部 `Value/Func` 双轨、值传 `theme.Palette`（`B7=0`）、`kit.DomainAll`、`c *ui.Context` 同步冗余（-47 处）、`DynamicOn` 递增版本反模式（-24 处），完成 `DomainSettings` 与 `DomainOverlays` 六大热路径浮层细粒度信号原位升级（零跨浮层/整页重建 PASS）。
  - [x] **Phase F（16/16 · 100.0%）**：统一主槽/分屏槽/独立弹出窗非空 `*pane.ChatPane` 契约，合并 8 `Host` 全部 14 对 `Foo/FooFor`（`B1=0`），清零 22 文件 / 28 处 `IsLegacyPrimaryPane`（结清 `SD-2`，`B4=0`），达成全仓 B1–B7 零豁免空基线，补齐三窗格隔离回归单测 PASS。
  - [x] **Phase G（24/24 · 100.0%）**：完成 `delivery.Coordinator`、`state.Runtime` 四大子域句柄与四步优雅关停序、`OverlayUIState` 零锁纯主线程拆分（结清 `SD-3`）、7 个巨型 `Host` 子契约拆解与 `wire*.go` 模块化、7 处 L3 巨型 `Labels` 迁入 `infra/locales`（3,418 词条，`B6=0`）与 G3 全部 11/11 项（`B5=0`、全仓 0 个 `>=300L` 函数、3 巨型测试拆分）。
  - [x] **Phase H（4/4 · 100.0%）**：`backend-contracts-baseline.txt` 0 条目空基线全仓零豁免封板（`--no-baseline` 1,750 文件 0 违规、`--self-test` 47/47、13/13 静态门禁），通过 `make check-full`（5m23s，431 `shell` tests + Windows 双模块交叉编译）、`make check-sdk`（12/12 反例）、全仓 `make race`（221+2 包 0 竞态）、10 会话 SQLite 并发基准（819 次无锁 RO 读 / 0 `SQLITE_BUSY`）、严格 120FPS 4/4（`previewDrift=0.0px`）、8 屏快照、后台 Metal E2E（2480×1520）及 `ARCHITECTURE.md`（225 包）/`ADR-0005` 文档终验 PASS。

### `#017` 跨平台在线自动更新与二进制差分增量更新（Online & Delta OTA）逐项 TodoList（`2026-12-11 03:20`｜P0｜`[x] 已实现 · 22/22 (100.0%)`）

- **详情文档**：[017-20261211-0320-online-delta-incremental-update.md](2026-12-11/017-20261211-0320-online-delta-incremental-update.md)（主规范：[online-incremental-update.md](../features/online-incremental-update.md)）
- **架构边界与核心目标**：修复 `mygo.json` 缺少 `updater` 配置、`.github/workflows/release.yml` 后置塞入 `plume-plugin` 破坏签名一致性、零历史基线差分与暂停重试清零重下等 4 处断层；严守 `internal/infra`（7/7）/`internal/core`（7/7）/`internal/app/desktop`（7/7）满额扇出红线，L0 增量更新引擎落位于 `internal/infra/platform/ota`（纯标准库 + `klauspost/compress/zstd` + `crypto/ed25519`，所有本地落盘统一经 `infra/storage/{atomicfile,jsonstore}`），交付跨 macOS / Windows / Linux 验签差分更新与原子替换热重启闭环。
- **分阶段进度（总计 `22 / 22 · 100.0%`，Phase A–E 全链路闭环验收 PASS）**：
  - [x] **Phase A（6/6 · 100.0%）**：新建 L0 `internal/infra/platform/ota`（`doc.go`、`manifest.go`、`archive_hash.go`、`delta.go`、`delta_index.go`、`downloader.go`、`engine.go`），落地 `UpdateManifest` 协议、SemVer 防降级与 Ed25519 双层验签、跨平台确定性基线哈希、纯 Go + `zstd` 差分、HTTP `Range`/`ETag` 真断点续传与校验失败自动无缝回退全量包，同步更新 `ALLOWED_MATRIX` 并通过 L0 全套单测。
  - [x] **Phase B（4/4 · 100.0%）**：完成三端原子安装替换与热重启执行器（`installer_darwin.go` 同卷 `.prev` 备份+签名校验原子换 `.app`、`installer_windows.go` `.old` 重命名换 exe 与启动自清、`installer_linux.go` AppImage/可执行文件 `0755` 原子替换），补齐失败自愈回滚沙箱单测及 Windows 双模块交叉编译验证 PASS。
  - [x] **Phase C（5/5 · 100.0%）**：落地离线 OTA 产物与滚动差分生成工具（`internal/infra/platform/ota/otagen` + `scripts/release/gen_ota_artifacts.{sh,ps1}`），配置 `mygo.json` 公开清单端点与 Ed25519 公钥（零私钥入库），重构 `.github/workflows/release.yml` 为「先注入 `plume-plugin` + `slim_macos_app.sh` 瘦身 + 最终代码签名定型，再拉取最近 3 个历史 Release 生成 `.patch` 矩阵与签名 `update-*.json`」，本地 `v0.1.0 -> v0.1.1` 实测补丁体积缩减 `93.64%–99.99%`（远超 `≥ 80%` 目标）。
  - [x] **Phase D（4/4 · 100.0%）**：扩展 `internal/app/state/desktop.go` 与 `internal/app/desktop/updater/{updater.go,ota_adapter.go}` 接入 L0 `ota` 引擎（零锁 `atomic.Pointer`、防 TOCTOU 二次验签、真断点暂停/继续不归零、6 小时静默巡检与小补丁后台预下载、退出 `ShutdownAndFlush` 安全刷盘），补齐 `infra/locales` 双语词条（`B6=0`），升级更新弹窗与「设置 → 关于」展示增量体积/节省百分比、速率、渠道切换与一键重启完成更新（100% 复用 `atoms/primitive`）。
  - [x] **Phase E（3/3 · 100.0%）**：补齐 `updater` 与 `settings_about` 的 `ui.NewTester` 交互与语言热切单测，通过全套 `make check`、`make check-sdk`、受影响 17 包 `-race`、`TestPerf120FPSBudgetsGate` 4/4 与后台 `-tags=e2e` 2× Retina 浅/深双主题关于页及版本更新弹窗 3 态审图全部 PASS。

### `#018` 会话切换分层微流体转场与右侧概览（环境）卡片顺滑呼吸动效（`2026-12-11 18:48`｜P1｜`[x] 已实现 · 12/12 (100.0%)`）

- **详情文档**：[018-20261211-1848-session-switch-and-env-card-micro-transitions.md](2026-12-11/018-20261211-1848-session-switch-and-env-card-micro-transitions.md)
- **定位与核心体验升级**：衔接 `#031` 零拖影/零错位地基，消除连续切会话时全屏 `0ms` 咔嚓硬切与概览卡片高度硬砸硬缩的生硬感；同步根治 `ResetForSession` 切会话误清 `DockedActive`/`RightPlanDocked` 导致首帧闪空及巨型 `watchEnvCardSig` 引发整卡高频销毁重建，落地 `110–180ms` 纯 GPU、可打断、稳态停钟、`ReduceMotion` 瞬切的分层微流体转场。
- **分阶段进度（总计 `12 / 12 · 100.0%`，Phase A–D 全链路闭环验收 PASS）**：
  - [x] **Phase A（4/4 · 100.0%）**：修复 `ResetForSession` 保留宽屏停靠态、常驻化概览卡外框并拆分 `watchEnvCardSig` 按分区细粒度更新、落地 `180ms` 临界阻尼弹簧高度伸缩与会话专属区块切走零残留、新现 `140ms` 轻浮显影。
  - [x] **Phase B（3/3 · 100.0%）**：右侧停靠计划卡随概览卡协同移位并配 `160ms` 轻浮显影 / `90ms` 原地净淡出（`IgnoreInput(true)`），中栏对话正文落地即刻卸载旧流 + `Opacity 0.30→1.0`（不白屏）`110–120ms` 轻呼吸落定，顶部标题栏同步 `110ms` 轻量无叠字切换。
  - [x] **Phase C（2/2 · 100.0%）**：底部常驻输入框辅助条（「已暂停」「排队消息」）改为 `150ms` 临界阻尼弹簧收放 + `130ms` 轻淡入，模型/档位标签与幽灵提示词补齐 `110ms` 轻量淡切且零同帧叠字。
  - [x] **Phase D（3/3 · 100.0%）**：补齐先红后绿多帧回归单测（覆盖外框零重建、5 次狂点实时转向、稳态停钟、`ReduceMotion` 瞬切与双卡联动），通过全量 `make check`、受影响包无缓存 `-race`、严格 120FPS 4/4 与后台 `-tags=e2e` 2× Retina 宽屏双卡（`2920×1760`）及连续快切双主题审图全部 PASS。

---

## 协同排期与架构红线说明

| 批次 | 协同任务范围 | 协作关系与边界约束 |
|---|---|---|
| **联合 Swarm 批次 1（已验收 PASS）** | **需求 `#001` (`d8839e6d`)** + **需求 `#002` (`d8d7c81d`)** + **缺陷 `#009` (`6a726eb9`) / `#010` (`f53a950c`) / `#011` (`db1db716`)** + 联调 `117f7997` | 全部按文件所有权边界零冲突并行落盘并经联调集成 `117f7997` 收口，`#011` 无叠字 `PlumeSwapText` 与 `#010` 统一 `DropdownChevron` 完整复用于 `#001` 与 `#003` |
| **联合 Swarm 批次 2 & 3（已验收 PASS）** | **需求 `#003` (`92054557`)** + **缺陷 `#012` (`daa22a1d` / `9c922a5f`) / `#013` (`8ed9022f`) / `#014` (`ac407d5a`)** | `#003` 在 `internal/ui/molecules/agentplan/status/` 落地纯正灵动岛并彻底移除右侧筛选下拉菜单；全仓严守单文件红线、单包 ≤ 12、目录扇出 ≤ 7、零 `el.Mask` 与真机 Metal `clipMasker=0 / waitLast=0 / syncAtlas=0` 性能红线 |
| **联合 Swarm 批次 6（已验收 PASS）** | **需求 `#004` (`d275553c`) + `#005` (`96280f34` / `f3c9e434`)** + **缺陷 `#015` (`c9d22b97`) / `#016` (`9c642177` / `f3c9e434`) / `#017` (`b5e0ef24`)** | 全部 5 路功能 + `#005↔#016` 四大家族 `Variant` 联动合入 `f3c9e434`，通过 `make check`、`make check-sdk`、24 包 `-race`、120FPS 严格预算门禁、高帧率逐帧动效审计与真机 Metal `sample`（`waitLast=0`/`syncAtlas=0`） |
| **联合 Swarm 批次 7（已验收 PASS）** | **需求 `#006` (`fc3f50d4` / `d86b6ee8` / `4ed6cd45` / `f49f400d`) + `#007` (`727aa119`)**（协同缺陷 `#018` / `#019` / `#020`） | 全部 6 个纯 MyGo 1.0 响应式移植提交落地 `f49f400d`（零过渡期 `p theme.Palette` 参数、零 `satin-mygo` 残留），通过 `make check`、`make check-sdk`、23 包 `-race`、120FPS 严格预算 4/4、双轨 16ms 2× Retina 逐帧审计及真机后台 Metal `sample`（`waitLast=0 / syncAtlas=0 / clipMasker=0`）终验 PASS |
| **联合 Swarm 批次 8（已验收 PASS）** | **需求 `#008`**（协同 P0 缺陷 `#025` + 需求 `#009` 阶段 A 零新增把关 + 无损融合上游 `2964a156`） | 根治 8 并发子智能体 7.3GB 内存/365% CPU 崩溃与主线程 `lstat`（`#025`），按定稿极简规范彻底去过度设计（`#008`），批次 8 全部新增/修改行 `0` 新增压行违规，双主题 2× 真机全 7 项硬指标与 3 组 Metal `sample` 全零终验 PASS |
| **联合 Swarm 批次 9（已验收 PASS）** | **需求 `#009`**（协同缺陷 `#024` 与 650 行单文件新规：`20282907` / `901e2262`–`76152c4b` / `683961f4`） | 升级 `AGENTS.md` + 落地 `scripts/ci/check-code-readability.sh`（Go AST 5 规则 + 36/36 自测）+ 7 路垂直域并行公共封装降重清零全部 **347 文件 / 1,487 处**违规与 2 处 R5 重命名 + 基线归零启用全仓 1,707 文件零豁免硬约束，全量 `make check` / `make check-sdk` / 109 包 `-race` / 120FPS 4/4 / 真渲染与语言切换回归 100% PASS |
| **联合 Swarm 批次 10（已验收 PASS）** | **需求 `#010`**（协同 P0 缺陷 `#026` / `#027`：`4d0351e8` / `4d14db51` / `c76f1b22` / `dba311ee`） | 3 路零冲突落地运行态胶囊排序与 3×2 六点呼吸脉冲点阵、侧边栏悬停三层状态机根治与极简 2–3 行、计划卡去总报告并完成自动平滑消失/去执行底栏/去右侧栏联动并净删 3 份死代码文件与 `cards.Host.OpenPlanPanel` 死字段；双主题 2× 实机 Metal 与整窗审图、全量 `make check`（1,704 文件 0 违规 + 416 `shell` 单测 + Windows 交叉编译）、11 改动包 `-race`、严格 120FPS 4/4 与 8+9 回归 100% PASS |
| **架构与双门禁治理批次（已验收 PASS / 部分待人工确认）** | **需求 `#011`–`#013`**（`d3ef47fa`，工程验收 PASS 待人工确认）+ **需求 `#015`**（`13917496`，73/73 已合入）+ **需求 `#016`**（`bfa53150`，120/120 全栈终验 PASS 已合入） | 完成 MyGo 1.0 零双轨收口、U1–U7 UI 组合门禁与三端 13 路 `ALLOWED_MATRIX` 紧致化、B1–B7 后端契约零豁免空基线、L0 `sqlitedb`/`jsonstore` 统一落盘、3,418 词条 `infra/locales` 与 225 包纯净 `doc.go`，为后续功能与缺陷治理奠定零豁免工程底座 |
| **2026-12-11 缺陷清零、分层微流体转场与在线增量更新协同批次（已验收 PASS，已合入 `bfa53150`）** | **需求 `#017`**（P0，Online & Delta OTA，`22/22`）+ **需求 `#018`**（P1，会话切换与概览卡微流体转场，`12/12`）+ **缺陷 `#028`–`#033`**（`P0 × 4` / `P1 × 2`，`63/63`） | 全部 **97/97（100.0%）** 逐项全闭环：严守目录扇出 `≤ 7`（L0 `ota` 落位于 `internal/infra/platform/ota`）、单包 `≤ 12`、单文件 `≤ 650` 行与零 R1–R5/U1–U7/B1–B7 违规；通过全量 `make check`（9 项零豁免静态门禁 + `pkg` 6 包 + 根模块 220 包 + `shell` 435 用例 5 分片 + Windows 双模块交叉编译）、`make check-sdk`（12 反例）、全部受影响包 `-race`、严格 120FPS 4/4（`0.15ms / 0.12ms / 1.04ms / 1.25ms`，`previewDrift=0.0px`）、零干扰后台 `-tags=e2e` 2× Retina 浅/深双主题 5 项全量审图及正式版 `make build`（瘦身重签 `69.36 MiB`，零 `plugins/automation` 桩）并后台无焦点重启本地 `Plume.app` 全部 **PASS** |
