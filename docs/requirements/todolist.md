# Plume 产品需求与体验升级总清单（TodoList）

> **最后更新时间**：`2026-12-09 16:35`  
> **最新基线**：`HEAD=8ed9022f` / `github.com/egoist/mygo@v1.0.0-beta.8` / `satin-mygo@v0.2.1`  
> **目录与命名规范**：与 `docs/issues/` 保持完全一致的日期分目录归档规范，独立需求规格书统一存放于 `docs/requirements/YYYY-MM-DD/NNN-YYYYMMDD-HHMM-<slug>.md`（连续序号 + 创建日期时间 + 语义短名）  
> **需求统计**：共 **3 项产品需求**（`P1 × 3`）—— **3 项全部已实现并验收通过**（`#001` Agent Plan / TodoList 卡片重构、`#002` AI Mascot 多状态表情小精灵、`#003` 主会话 Agent Status 纯正灵动岛切换交互 + 移除右侧筛选下拉菜单；全量门禁、`-race`、120FPS 严检、双主题 2x 视觉及真机 Metal `clipMasker=0` 终验 100% PASS）。

---

## 总览索引表

| 序号 | 日期时间 | 优先级 | 状态 | 交付提交 | 需求标题 | 调研结论 | 详情文档 |
|---|---|---|---|---|---|---|---|
| `#001` | `2026-12-09 13:18` | **P1** | `[x] 已实现` | `d8839e6d` / `117f7997` | TodoList / Agent Plan 卡片视觉样式与全链路微动效重构（深度对齐 Arc Agent Plan） | 已实现并验收 PASS（L2 `molecules/agentplan/` + 6 态矢量 + 双主题舒展/紧凑/折叠 2x 视觉全过） | [001-20261209-1318-agent-plan-todo-card-redesign.md](2026-12-09/001-20261209-1318-agent-plan-todo-card-redesign.md) |
| `#002` | `2026-12-09 13:35` | **P1** | `[x] 已实现` | `d8d7c81d` | 多智能体形象升级：复刻 Arc AI Mascot 多状态丝滑表情小精灵 | 已实现并验收 PASS（L2 `atoms/mascot/` 7 态连续动效 + 420ms 融合 + 16 色盘 + 静态停钟全过） | [002-20261209-1335-ai-mascot-expressive-agent-avatar.md](2026-12-09/002-20261209-1335-ai-mascot-expressive-agent-avatar.md) |
| `#003` | `2026-12-09 13:35` | **P1** | `[x] 已实现` | `92054557` | 多智能体交互重构：主会话 Agent Status 纯正灵动岛胶囊 + 移除右侧下拉筛选菜单 | 已实现并验收 PASS（L2 `agentplan/status/` 原地弹簧变形 + 右侧筛选下拉彻底移除 `legacy_roster_dropdown_keys=[]`） | [003-20261209-1335-main-chat-agent-status-dynamic-island.md](2026-12-09/003-20261209-1335-main-chat-agent-status-dynamic-island.md) |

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
  - [x] 在 `subagents/cards.go` 接入主会话灵动岛并移除旧式下拉名单，在 `panel.go`/`panel_detail.go` 彻底移除右侧顶部筛选下拉菜单（实机验证 `legacy_roster_dropdown_keys=[]`）并升级为搭载 `#002` AI Mascot 的纯净详情头，更新全部回归测试并通过双主题 E2E 验收 PASS。

---

## 协同排期与架构红线说明

| 批次 | 协同任务范围 | 协作关系与边界约束 |
|---|---|---|
| **联合 Swarm 批次 1（已验收 PASS）** | **需求 `#001` (`d8839e6d`)** + **需求 `#002` (`d8d7c81d`)** + **缺陷 `#009` (`6a726eb9`) / `#010` (`f53a950c`) / `#011` (`db1db716`)** + 联调 `117f7997` | 全部按文件所有权边界零冲突并行落盘并经联调集成 `117f7997` 收口，`#011` 无叠字 `PlumeSwapText` 与 `#010` 统一 `DropdownChevron` 完整复用于 `#001` 与 `#003` |
| **联合 Swarm 批次 2 & 3（已验收 PASS）** | **需求 `#003` (`92054557`)** + **缺陷 `#012` (`daa22a1d` / `9c922a5f`) / `#013` (`8ed9022f`) / `#014` (`ac407d5a`)** | `#003` 在 `internal/ui/molecules/agentplan/status/` 落地纯正灵动岛并彻底移除右侧筛选下拉菜单；全仓严守单文件 ≤ 400 行、单包 ≤ 12、目录扇出 ≤ 7、零 `el.Mask` 与真机 Metal `clipMasker=0 / waitLast=0 / syncAtlas=0` 性能红线 |
