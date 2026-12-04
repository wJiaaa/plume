// tracker.go 维护单轮 Agent 对话的工作流跟踪状态（20 步汇报接管、未勾完待办追问、计划模式未交提醒）。
package workflow

import (
	"strings"

	"plume/internal/core/llm"
)

const progressReportInterval = 20

// TurnTracker 跟踪单轮多步执行期间的探索、待办、提问与计划提交状态。
type TurnTracker struct {
	ExploredCode     bool
	CalledSubmitPlan bool
	CalledAskUser    bool
	PlanNudged       bool
	TodoNudged       bool
	AwaitingTodoDone bool
	HasOpenTodos     bool
	StepsSinceUpdate int
}

// NewTurnTracker 基于当前历史消息初始化轮次工作流跟踪器。
func NewTurnTracker(history []llm.Message) *TurnTracker {
	return &TurnTracker{
		HasOpenTodos: HasOpenTodos(LatestTodoList(history)),
	}
}

// ObserveToolStep 在单步工具批执行完成后更新状态，返回是否静默结束以及是否需要追加 20 步进展提醒。
func (t *TurnTracker) ObserveToolStep(calls, results []llm.Content, hasProse bool) (silentDone bool, note string) {
	onlyTodo := len(calls) > 0
	todoSucceeded := false
	for i, c := range calls {
		switch c.Name {
		case "read", "ls", "glob", "grep":
			t.ExploredCode = true
			onlyTodo = false
		case "submit_plan":
			t.CalledSubmitPlan = true
			onlyTodo = false
		case "ask_user":
			t.CalledAskUser = true
			onlyTodo = false
		case "todo_write":
			if i < len(results) && !results[i].IsError {
				todoSucceeded = true
				if items, ok := parseTodoDetails(results[i].Details); ok {
					t.HasOpenTodos = HasOpenTodos(items)
				}
			}
		default:
			onlyTodo = false
		}
	}

	if t.AwaitingTodoDone {
		t.AwaitingTodoDone = false
		// 仅当模型纯勾完所有剩余待办（!t.HasOpenTodos）时静默收尾；若仍有未完成项则继续推进。
		if onlyTodo && todoSucceeded && !t.HasOpenTodos {
			return true, ""
		}
	}

	if todoSucceeded {
		t.StepsSinceUpdate = 0
		return false, ""
	}
	if !t.HasOpenTodos && hasProse {
		t.StepsSinceUpdate = 0
		return false, ""
	}
	t.StepsSinceUpdate++
	if t.StepsSinceUpdate >= progressReportInterval {
		t.StepsSinceUpdate = 0
		return false, ProgressReportNote(t.HasOpenTodos)
	}
	return false, ""
}

// OnNaturalFinish 在模型自然输出结束文本（无工具调用）时评估是否需要提醒提交计划或勾选未完待办。
func (t *TurnTracker) OnNaturalFinish(effectiveReadOnly, isTopLevel bool, rawHistory []llm.Message) (note string, needContinue bool) {
	if ShouldNudgeSubmitPlan(effectiveReadOnly, isTopLevel, t.ExploredCode, t.CalledSubmitPlan, t.CalledAskUser, t.PlanNudged) {
		t.PlanNudged = true
		return PlanNudgeNote, true
	}
	if !t.TodoNudged {
		todos := LatestTodoList(rawHistory)
		t.HasOpenTodos = HasOpenTodos(todos)
		if t.HasOpenTodos && HasInProgressTodo(todos) {
			t.TodoNudged = true
			t.AwaitingTodoDone = true
			return IncompleteTodoFollowUpNote(todos), true
		}
	}
	return "", false
}

// ResetForSteer 在插话转向新指令时清理单轮一次性提醒标志。
func (t *TurnTracker) ResetForSteer() {
	t.PlanNudged = false
	t.TodoNudged = false
	t.AwaitingTodoDone = false
	t.StepsSinceUpdate = 0
}

// ShouldSkipRecoveryProgressNote 由 TurnTracker 单一计数器统一接管 20 步进展汇报，避免与 recovery.TickStep 双重提醒。
func (t *TurnTracker) ShouldSkipRecoveryProgressNote() bool {
	return t != nil
}

// IsSilentTerminate 报告工具结果中是否包含要求静默结束本轮的标记。
func IsSilentTerminate(term string) bool {
	return strings.TrimSpace(term) == "done"
}
