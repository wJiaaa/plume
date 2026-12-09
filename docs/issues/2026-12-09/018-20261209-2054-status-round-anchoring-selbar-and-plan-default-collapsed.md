# #018 子智能体胶囊跨回合漂移与左侧蓝色激活竖条冗余、运行态计划卡片未默认收起且展开裁切标题

| 字段 | 内容 |
|---|---|
| 编号 | `#018` |
| 创建时间 | `2026-12-09 20:54` |
| 核验时间 | `2026-12-09 20:55` |
| 代码基线 | `HEAD=8070e8d8`（批次 6 `fe348041` 真机实测发现，归入批次 7 一并根治） |
| 优先级 | **P1（多轮对话逻辑串台 + 视觉冗余 + 默认展开遮挡正文）** |
| 核验状态 | 已核实（3 张真机实测截图实锤 + 3 处精确源码行号 100% 定位） |
| 修复状态 | `[x] 已修复`（`d86b6ee8` / `f49f400d`，纯 MyGo 1.0 响应式终验 PASS） |
| 关联记录 | `#016`（对话流上下文尾区灵动岛）、需求 `#004` & `#006`（Agent Plan 卡片与统一计划模式） |
| 来源 | 真机多轮多智能体实测截图（3 张对比截图）+ 源码核验 |

---

## 一、真机现象与 3 处精确源码根因

### 问题 1：灵动岛展开列表选中行多余的左侧蓝色激活竖条
- **现象**（真机截图 1）：子智能体展开卡片中，当前选中行左侧边缘绘制了一根突兀的蓝色竖条，与选中行已有的柔和浅灰底色（`CardHover`）及右侧高亮箭头重复，破坏圆角行对齐与 Satin 极简美感。
- **源码定位**：`internal/ui/molecules/agentplan/status/status_card_body.go:143-152`（`rowKey+"-selbar"`：`s.Width(2.5), s.Height(24), s.Radius(1.5)` + `p.Accent` 填充）。

### 问题 2：历史回合已完成的子智能体胶囊漂移至最新对话下方，且跨回合混算耗时
- **现象**（真机截图 2 & 3）：
  - 第 1 轮（数小时前）完成 8 个子智能体（`已完成 8 个子智能体 4m 31s`）；
  - 第 2 轮未启动子智能体，第 3 轮刚发出新消息处于 `Thinking... · 2s` 阶段，但第 1 轮的 `已完成 8 个子智能体 4m 31s` 胶囊却一路跟随漂移到了最新第 3 轮的 `Thinking...` 正下方，而不是留在它所属的第 1 轮对话下面；
  - 更严重的是，当第 3 轮真正派发新子智能体后，胶囊将数小时前第 1 轮的旧任务与本轮新任务混在同一组里算总耗时，出现离谱的 `4 个子智能体运行中 4h 06m`！
- **源码定位**：
  - `internal/app/chat/transcript/chat_reply_chunks.go:363-365`：对整场会话仅在消息流最末尾硬插 **唯一 1 个全局 `ItemAgentStatus`（`Turn: -1, RoundIdx: -1`）**，未按回合归属锚定；
  - `internal/app/shell/builtin/collab/subagents/cards.go:223-228`：`listAll()` 直接 `ListTasks(req.SessionID)` 拉取整场会话历史全量任务，既不分回合也不隔离跨轮计时。

### 问题 3：自动执行/运行态「计划（Agent Plan）」卡片默认展开（应默认收起），且多条 Substeps 铺开把当前步骤标题裁成半截
- **现象**（真机截图 3）：
  - 自动执行生成 `计划 · 4 步` 卡片时，默认整张展开占据大量空间（右上角呈展开态 `^`），未保持默认收起态；
  - 并且第 2 步下方 9 条 Substeps 全部默认铺开，超出列表高度上限触发内部滚动偏移，直接把当前步骤标题的上半截顶出裁切边界（仅露下半截文字）。
- **源码定位**：
  - `internal/app/chat/transcript/cards/todo_card.go:249-252`：`initialOpen, exists := a.AgentRuntime.Workflow.TodoOpen[sid]; if !exists { initialOpen = true }`，未区分 Draft 审批态与运行/执行态，硬编码默认全部展开；
  - `internal/ui/molecules/agentplan/plan_step_row.go:98-110`：对 `StepActive`/`StepPaused`/`StepFailed` 默认无条件全铺所有 Substeps（最多 12 条），在小视口内极易撑爆滚区并截断步骤标题。

---

## 二、彻底修复方案

1. **彻底移除左侧蓝色激活竖条（`status_card_body.go:143-152`）**：
   - 删除 `rowKey+"-selbar"` 竖条节点与相关占位，调整选中行内边距与对齐；选中态仅以克制的 `CardHover` 柔和背景色 + 清晰文字/右侧高亮箭头表达；同步复查全仓 `agentplan/` 与 `subagents/` 列表行确保零同类多余左侧激活竖条。
2. **子智能体状态胶囊按对话回合 `RoundIdx` 精确归属锚定（彻底解决漂移与跨轮串台计时）**：
   - 扩展 `TranscriptStatusContributor` 契约支持按回合分组与定位（例如提供会话内按回合索引映射的 `TranscriptStatusGroup`：`RoundIdx` / `AnchorKey` / 归属 `TaskIDs`）；
   - **归属判定规则**（纯确定性函数，支持历史持久化会话重载）：
     1. 优先按每个 `TaskRecord.ToolCallID`（`internal/plugin/builtin/collab/subagents/store.go:46`）精准匹配 `view.Messages` 中哪一轮（`RoundIdx`）的消息包含该工具调用 ID；
     2. 无 `ToolCallID` 匹配的遗留记录，再按 `TaskRecord.CreatedAt` 落在哪两轮用户消息时间戳区间内归属对应 `RoundIdx`；
     3. 仍无法归属的极少数孤立记录，仅在存在 `State.IsActive()` 活跃任务时落入最新回合，绝不把已完成旧任务拖到后续新对话下面。
   - **按回合原地渲染与独立计时**：
     - 在 `chat_reply_chunks.go` 中，为**每个拥有归属子智能体的回合**在该回合最后一条消息/回复紧下方（操作栏同尾区）挂载独立且身份稳定的 `ItemAgentStatus`（`Key: "agent-status-" + sessionKey + "-r" + roundID`，`RoundIdx: r`）；
     - `BuildTranscriptStatus` 仅读取并统计**属于该回合的任务子集**（每个胶囊拥有独立 `openSig`、独立滚动状态与独立总耗时计算——彻底杜绝 `4h 06m` 跨轮混算！）；
     - 第 1 轮已完成的 `已完成 8 个子智能体 4m 31s` 永久留在第 1 轮下方，第 2 轮无子智能体则不显示，第 3 轮 `Thinking...` 期间干干净净零旧胶囊干扰，直到第 3 轮真正派发新子智能体才在第 3 轮下方生成新胶囊。
3. **运行/执行态计划卡片默认收起 + 防止展开时步骤标题被滚区截断**：
   - **`todo_card.go:249-252`（以及批次 7 需求 `#006` 统一计划卡片挂载处）**：
     - **非 Draft 草案态（即 `StatusRunning` / `StatusPaused` / `StatusDone` 的计划/待办卡片）一律默认收起（`initialOpen = false`）**！收起态展示精简紧凑的卡片头（`[模型图标] 计划 · N 步 · 当前状态摘要  X/N ⌄` + `2px` 进度底线），用户点击卡片头才平滑展开，并记住用户的手动展开/收起偏好；
     - **仅计划模式 `StatusDraft`（等待用户审核编辑并点击 `Keep planning` / `Approve plan`）** 默认展开供用户审核；点击 `Approve plan` 转为执行态后保持用户当前视觉连贯（或可随时一键收起）；
   - **展开后防标题硬裁与 Substeps 克制展示**：
     - 单个步骤下方默认最多展示紧凑的最新 **3 条** Substeps（超过时显示克制的 `展开全部 N 条执行记录` 轻量入口，点击展开或点击步骤直接在右侧边栏节点详情看完整轨迹），同时修正计划列表内滚动区初始位置与顶部内边距，**严禁将当前执行步骤的标题顶部裁切成半截**。

---

## 三、验收标准与实测结论（`2026-12-09 23:30` PASS）

- [x] **零激活竖条核验**：已删除 `status_card_body.go` 左侧蓝色激活竖条，双主题 2× Retina 像素扫描蓝竖条 `== 0`，选中态仅通过柔和浅底色与右侧高亮图标清晰辨识。
- [x] **按回合锚定与独立计时先红后绿回归测试**：3 轮多智能体对话回归实测通过——第 1 轮 8 项已完成子智能体胶囊（`4m31s`）严格锚定于第 1 轮末尾下方、第 2 轮无胶囊、第 3 轮 `Thinking` 零旧胶囊漂移，且第 3 轮新派发任务生成独立胶囊并从 `0s` 独立计时，彻底根绝跨轮串台叠加。
- [x] **计划卡片默认收起与零裁切回归测试**：非 Draft 运行/暂停/完成态计划卡片一律默认收起（`Open == false`），仅 `StatusDraft` 草案审批默认展开；展开含 9 条 Substeps 的计划卡时默认展示最新 3 条并支持展开全部，当前步骤标题 100% 完整可见零裁切。
- [x] **门禁与高帧率逐帧审计**：`GOWORK=off make check`、23 个改动核心包 `-race`、双轨 16ms 2× Retina 逐帧审计与真机后台 Metal `sample`（`clipMasker == 0 && waitLast == 0 && syncAtlas == 0`）全部 PASS。
