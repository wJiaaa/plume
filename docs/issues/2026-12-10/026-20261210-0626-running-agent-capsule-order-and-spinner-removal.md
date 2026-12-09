# Issue #026：运行态多智能体状态胶囊落位于思考行下方倒置与 `StateWorking` 残留蓝色转圈环

- **创建时间**：`2026-12-10 06:26`
- **优先级**：**P0**（运行期对话流尾区层次倒置，且状态胶囊残留蓝色转圈 spinner 违背全站 3×2 呼吸脉冲点阵规范）
- **状态**：`[x] 已修复并验收通过`（已通过 5 项先红后绿回归单测、`-race` 竞态校验、浅/深双主题 2× 实渲染审图与全量 `make check` 验收 PASS）
- **核验基线**：初始复现 `HEAD=69d9dcd3` → 终验闭环 `HEAD=dba311ee` / `github.com/egoist/mygo@v1.0.0-beta.8`
- **修复提交**：`4d0351e8`

---

## 一、实机复现现象（真机复现截图实锤）

1. **运行态视觉层次倒置**：
   - 在批次 8 修复 `#025` 后，回合结束态（空闲态）已正确呈现 `回复正文/工具 → 多智能体状态胶囊 (ItemAgentStatus) → 快捷操作栏 (ItemFooter)`；
   - 然而在 **Agent 仍在运行思考期间（`busy` 态）**，对话流尾区却呈现倒置顺序：`回复正文/工具 → 思考/运行状态行 (Kicking it off... 等) → 多智能体状态胶囊`，导致胶囊被压在思考状态行下方、紧贴底部计划卡与输入框，与空闲态定位语义割裂。
2. **状态胶囊 `StateWorking` 残留蓝色转圈环**：
   - 侧边栏、右侧 `panel/plan` 与中栏计划卡片已全部统一改用中性墨色 **3×2 六点顺时针波浪呼吸脉冲点阵**（`#019` / `#025`），唯独多智能体状态胶囊运行态（`StateWorking`）左侧仍残留旧版蓝色旋转细弧转圈动画，视觉语言不统一且在浅/深双主题下显得刺眼。

---

## 二、源码级根因定位

1. **嵌入式 `HasTail` 与插槽排序边界遗漏 `ItemTail`**：
   - `internal/app/chat/transcript/chat_dividers.go` 中的 `ensureFooterAfterAgentStatus` 仅将 `ShowActions` 拆离为胶囊之后的独立 `ItemFooter`，未处理紧贴胶囊前方的 `ItemReply` / `ItemToolGroup` / `ItemThinking` / `ItemRetry` 上附带的嵌入式 `HasTail`（思考/运行状态行），致使 `HasTail` 随宿主行留在胶囊上方；
   - `internal/app/chat/transcript/cards/delivery_card.go` 中的 `SpliceAgentStatusGroups` 判定尾部锚点的 `isAfterStatus` 未包含 `state.ItemTail`，在按回合/未分组插槽拼接时会把 `ItemAgentStatus` 误放到独立 `ItemTail` 之后；
   - `internal/app/state/extensions/plugins/contracts_v2_slots.go` 的尾区契约注释与行为未显式约定 `ItemAgentStatus < ItemTail`。
2. **`status_ring.go` 仍绘制旧版蓝色旋转弧**：
   - `internal/ui/molecules/agentplan/status/status_ring.go` 的 `paintWorkingRing` 使用主题蓝弧线叠加淡轨做连续转圈绘制，未迁移至全站统一的 3×2 六点呼吸脉冲点阵，且 `status_types.go` 注释仍沿用旧版转圈描述。

---

## 三、根治实现细节（`4d0351e8`）

1. **统一尾区排序契约：运行态 `ItemAgentStatus < ItemTail`，空闲态 `ItemAgentStatus < ItemFooter`**：
   - `internal/app/chat/transcript/cards/delivery_card.go` 与 `internal/app/state/extensions/plugins/contracts_v2_slots.go`：`SpliceAgentStatusGroups` 的 `isAfterStatus` 补入 `state.ItemTail`，确保 `SpliceTranscriptStatusRows` 在按回合或未分组拼接时，胶囊严格落在 `ItemTail` 与 `ItemFooter` 之前。
   - `internal/app/chat/transcript/entry.go`：提炼 `newTranscriptTailItem` 与 `detachEmbeddedTail`：
     - 无状态胶囊的普通会话继续沿用嵌入式 `HasTail`，保持零回归；
     - 存在状态胶囊时将宿主行上的 `HasTail` 拆离为胶囊之后的独立 `ItemTail`（稳定 Key `"transcript-tail"`、`TopGap: 6`），拆离时同步清空宿主行 `TurnMessages` / `LastReplyMsg` 防止触发 `ui.List` 误判行重建，同时保留 `SessionActive` 以保障末行 `ItemToolGroup` 的 `tailLive` 不受损。
   - `internal/app/chat/transcript/chat_dividers.go`：`ensureFooterAfterAgentStatus` 同步通过 `detachEmbeddedTail` 处理胶囊紧前方的 `ItemReply` / `ItemToolGroup` / `ItemThinking` / `ItemRetry`，无论连续多胶囊还是 `ShowActions + HasTail` 共存，均严格保证顺序为 `正文/工具 → ItemAgentStatus → ItemFooter → ItemTail`；`spliceTranscriptBeforeTail` 同步复用 `detachEmbeddedTail`。
2. **用 3×2 六点呼吸脉冲点阵彻底替换蓝色转圈环**：
   - `internal/ui/molecules/agentplan/status/status_ring.go` 与 `status_types.go`：彻底移除 `paintWorkingRing` 蓝色旋转细弧与淡圆轨，替换为对齐全站规范的 `paintWorkingPulseMatrix` **3×2 横向六点顺时针波浪呼吸脉冲点阵**（1200ms 周期、30fps、中性墨色 `cur.Ink` 零重建响应式取色、纯 GPU `painter.Fill`，杜绝 `el.Mask` 与硬编码蓝圈）；
   - `ReduceMotion` 与 `StatePaused` 下严格零帧率停钟并绘制 6 点清晰静帧，同时补充 `ui.Watch` 首帧守卫与 2× 光学居中排版（光学中轴偏差 `0.00px`）。

---

## 四、回归测试与双主题 2× 实测验收（全部 PASS）

### 1. 新增与更新先红后绿回归单测（5 项核心回归）
- `TestSpliceTranscriptStatusRowsKeepsTailAndFooterAfterAgentStatus`（`internal/app/state/extensions/plugins/contracts_v2_slots_test.go`）
- `TestSpliceAgentStatusGroupsPlacesCapsuleBeforeItemTailAndFooter`（`internal/app/chat/transcript/cards/delivery_card_test.go`）
- `TestIssue026LogicalOrderRunningStatusAboveTailAndIdleStatusAboveFooter`（`internal/app/chat/transcript/agent_status_026_regression_test.go`：覆盖 5 类运行态末行、非 busy 态、`Footer+Tail` 共存、无胶囊零回归及 `#016` 行身份 0 变化）
- `TestIssue026RenderedGeometryCapsuleStrictlyAboveRunningTailAndIdleFooter`（`internal/app/chat/transcript/agent_status_026_regression_test.go`：真渲染强断言 `reply.Y < status.Y < tail.Y`、点击展开正上方极简浮层 `0.0px` 零顶飞、0 重建及结算后 `status.Y < footer.Y`）
- `TestIssue026StatusIslandWorkingPulseMatrixNoBlueSpinnerAndClockStop`（`internal/ui/molecules/agentplan/status/status_026_test.go`：浅/深双主题 2× 像素强断言 0 蓝色像素、0 旧圆轨残留、6 点顺时针波浪轮动、`ReduceMotion`/`Paused` 严格停钟及完整 `StatusIsland` 核验）

### 2. 双主题 2× 实渲染量化核验与全量门禁
- **2× 浅/深双主题目视审图与坐标实证**：
  - 运行态严格满足 `reply.Y=140.1 < status.Y=210.3(h=36.0) < tail.Y=258.6 < dockedPlan.Y=515.5`；
  - 点击展开正上方极简浮层 `dy=0.00px, dh=0.00px, mounts=2`（零顶飞、0 重建、仅 `[小精灵] 名字` 纯列表无撞字）；
  - 回合结束态 `ItemTail` 消失，`status.Y=246.3(h=36.0) < footer.Y=292.3`；
  - 4× 放大特写与像素扫描铁证 `StateWorking` 16×16 指示区 **0 蓝色旋转像素**，中性墨色 3×2 六点呼吸点阵光学居中无裁切。
- **全量门禁与 `-race` 验收**：
  - `bash scripts/ci/check-code-readability.sh --no-baseline`（1,704 手写生产文件 **0 违规**）、`--self-test`（**36/36 PASS**）、`audit_mygo10_leftovers.py`（4 项全 **0**）；
  - `GOWORK=off make check` 全绿（含 `shell` 416 单测与 Windows 交叉编译）、`PLUME_FAST_BASE=origin/main make race-changed` 11/11 改动子包 0 race、`PLUME_PERF_STRICT=1 TestPerf120FPSBudgetsGate` 4/4 PASS、`TestRegressionSmoke`（8 项）+ `TestRegressionLocaleSwitchKeepsWindowView`（9 项）全绿。
