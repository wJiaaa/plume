// checkpoint.go 实现子智能体无锁分段检查点与 Salvage 抢救状态机，以及 todo_write 进度提取辅助。
package subagent

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"

	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/llm"
)

// CheckpointAction 描述单段步数触顶时检查点状态机给出的下一步动作。
type CheckpointAction string

// 检查点裁决动作枚举。
const (
	CheckpointContinue   CheckpointAction = "continue"
	CheckpointNudgeTodos CheckpointAction = "nudge_todos"
	CheckpointSalvage    CheckpointAction = "salvage"
	CheckpointStop       CheckpointAction = "stop"
)

// TodoProgress 记录子会话最近一次 todo_write 的完成进度。
type TodoProgress struct {
	HasList   bool
	Total     int
	Completed int
}

// AllCompleted 报告待办清单是否非空且已全部标记完成。
func (p TodoProgress) AllCompleted() bool {
	return p.HasList && p.Total > 0 && p.Completed >= p.Total
}

// CheckpointDecision 描述检查点评估产出的步数预算、提示词与停止原因。
type CheckpointDecision struct {
	Action        CheckpointAction
	GrantSteps    int
	Continuations int
	StalledRuns   int
	Prompt        string
	Reason        string
}

type checkpointState struct {
	segmentSteps         int
	continuations        int
	stalledRuns          int
	lastCompleted        int
	missingListGraceUsed bool
	salvageIssued        bool
}

// CheckpointGuard 采用 atomic.Pointer CAS 无锁状态机评估分段检查点续跑与 Salvage 抢救。
type CheckpointGuard struct {
	state atomic.Pointer[checkpointState]
}

// NewCheckpointGuard 按钳制后的每段步数上限创建无锁检查点守卫。
func NewCheckpointGuard(segmentSteps int) *CheckpointGuard {
	g := &CheckpointGuard{}
	g.state.Store(&checkpointState{segmentSteps: ClampTurnSteps(segmentSteps)})
	return g
}

// SegmentBudget 返回当前轮次允许的最大步数（进入 Salvage 后收紧为 SalvageSteps）。
func (g *CheckpointGuard) SegmentBudget() int {
	if g == nil {
		return DefaultCheckpointTurns
	}
	if cur := g.state.Load(); cur != nil {
		if cur.salvageIssued {
			return SalvageSteps
		}
		return cur.segmentSteps
	}
	return DefaultCheckpointTurns
}

// Evaluate 根据最近待办进度原子推进状态机并返回下一段裁决。
func (g *CheckpointGuard) Evaluate(todo TodoProgress) CheckpointDecision {
	for {
		cur := g.state.Load()
		next := *cur
		dec := computeCheckpointDecision(&next, todo)
		if g.state.CompareAndSwap(cur, &next) {
			return dec
		}
	}
}

func computeCheckpointDecision(st *checkpointState, todo TodoProgress) CheckpointDecision {
	if st.salvageIssued {
		return CheckpointDecision{
			Action: CheckpointStop, Continuations: st.continuations, StalledRuns: st.stalledRuns,
			Reason: "salvage_exhausted",
		}
	}
	if todo.AllCompleted() {
		st.salvageIssued = true
		return CheckpointDecision{
			Action: CheckpointSalvage, GrantSteps: SalvageSteps, Continuations: st.continuations, StalledRuns: st.stalledRuns,
			Reason: "todos_completed_not_stopped",
			Prompt: "All todo items are already marked completed. Stop doing extra work and immediately call `yield` with your final handoff within the remaining salvage steps.",
		}
	}
	if st.continuations >= MaxContinuations {
		st.salvageIssued = true
		return CheckpointDecision{
			Action: CheckpointSalvage, GrantSteps: SalvageSteps, Continuations: st.continuations, StalledRuns: st.stalledRuns,
			Reason: "max_continuations",
			Prompt: fmt.Sprintf("You reached the maximum continuation limit (%d segments). Wrap up now and call `yield` with your best handoff summary within the remaining %d steps.", MaxContinuations, SalvageSteps),
		}
	}
	if !todo.HasList || todo.Total <= 0 {
		if !st.missingListGraceUsed {
			st.missingListGraceUsed = true
			st.continuations++
			return CheckpointDecision{
				Action: CheckpointNudgeTodos, GrantSteps: st.segmentSteps, Continuations: st.continuations, StalledRuns: st.stalledRuns,
				Reason: "missing_todo_list",
				Prompt: "Create a concise `todo_write` checklist tracking your remaining work and mark items completed as you finish them so progress can be verified at the next checkpoint.",
			}
		}
		st.salvageIssued = true
		return CheckpointDecision{
			Action: CheckpointSalvage, GrantSteps: SalvageSteps, Continuations: st.continuations, StalledRuns: st.stalledRuns,
			Reason: "no_todo_list_after_nudge",
			Prompt: fmt.Sprintf("No todo list was created after the previous reminder. Stop exploring and call `yield` immediately with your current findings within the remaining %d steps.", SalvageSteps),
		}
	}
	if todo.Completed > st.lastCompleted {
		st.lastCompleted = todo.Completed
		st.stalledRuns = 0
		st.continuations++
		return CheckpointDecision{
			Action: CheckpointContinue, GrantSteps: st.segmentSteps, Continuations: st.continuations,
			Reason: "progress",
			Prompt: fmt.Sprintf("Checkpoint continuation granted (%d steps). Continue working through your remaining todo items and conclude cleanly once done.", st.segmentSteps),
		}
	}
	st.stalledRuns++
	if st.stalledRuns <= StalledContinuations {
		st.continuations++
		return CheckpointDecision{
			Action: CheckpointContinue, GrantSteps: st.segmentSteps, Continuations: st.continuations, StalledRuns: st.stalledRuns,
			Reason: "stalled_grace",
			Prompt: "No additional todo items were completed in the last segment. Focus on completing concrete pending items before the next checkpoint or wrap up if blocked.",
		}
	}
	st.salvageIssued = true
	return CheckpointDecision{
		Action: CheckpointSalvage, GrantSteps: SalvageSteps, Continuations: st.continuations, StalledRuns: st.stalledRuns,
		Reason: "stalled_limit",
		Prompt: fmt.Sprintf("No todo progress was made across %d consecutive segments. Stop exploring and call `yield` with your current progress and blockers within the remaining %d steps.", st.stalledRuns, SalvageSteps),
	}
}

// ParseTodoWriteInput 从单次 todo_write 工具入参 JSON 中解析待办总数与已完成数。
// 兼容 status/state 双字段，并将 completed/done/skipped 均计为终结完成项。
func ParseTodoWriteInput(raw json.RawMessage) (TodoProgress, bool) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return TodoProgress{}, false
	}
	var in struct {
		Todos []struct {
			Status string `json:"status"`
			State  string `json:"state"`
		} `json:"todos"`
	}
	if json.Unmarshal(raw, &in) != nil || len(in.Todos) == 0 {
		return TodoProgress{}, false
	}
	done := 0
	for _, item := range in.Todos {
		st := strings.ToLower(cmp.Or(strings.TrimSpace(item.Status), strings.TrimSpace(item.State)))
		if st == "completed" || st == "done" || st == "skipped" {
			done++
		}
	}
	return TodoProgress{HasList: true, Total: len(in.Todos), Completed: done}, true
}

// ExtractTodoProgress 从最近 64 条历史消息中提取最新一次有效且未报错的 todo_write 进度。
// 跳过已被报错 tool_result（IsError=true）否决的 tool_use，同时不强求存在配对 tool_result。
func ExtractTodoProgress(msgs []llm.Message) TodoProgress {
	start := max(0, len(msgs)-64)
	var failedToolUseIDs map[string]bool
	for i := len(msgs) - 1; i >= start; i-- {
		for _, blk := range msgs[i].Content {
			if blk.Type == "tool_result" && blk.IsError {
				if id := strings.TrimSpace(blk.ToolUseID); id != "" {
					if failedToolUseIDs == nil {
						failedToolUseIDs = map[string]bool{}
					}
					failedToolUseIDs[id] = true
				}
			}
		}
	}
	for i := len(msgs) - 1; i >= start; i-- {
		blocks := msgs[i].Content
		for j := len(blocks) - 1; j >= 0; j-- {
			blk := blocks[j]
			if blk.Type != "" && blk.Type != "tool_use" {
				continue
			}
			if rolepolicy.LocalToolName(blk.Name) != "todo_write" {
				continue
			}
			if id := strings.TrimSpace(blk.ID); id != "" && failedToolUseIDs[id] {
				continue
			}
			if prog, ok := ParseTodoWriteInput(blk.Input); ok {
				return prog
			}
		}
	}
	return TodoProgress{}
}

// IsCheckpointStopReason 报告回合停止原因是否属于步数触顶检查点边界。
func IsCheckpointStopReason(stopReason string) bool {
	switch strings.ToLower(strings.TrimSpace(stopReason)) {
	case "max_turns", "max_steps":
		return true
	default:
		return false
	}
}
