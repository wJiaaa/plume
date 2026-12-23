// unified_plan_codec.go 实现消息流结构化 PlanDetails/TodoDetails 解码转换与最新 UnifiedPlan 合并。
package workflow

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"plume/internal/core/llm"
)

// NormalizePlanSteps 清洗步骤列表：可选滤除空标题、补齐唯一 ID、清洗状态与文件清单。
func NormalizePlanSteps(raw []PlanStep, dropEmptyTitles bool) []PlanStep {
	return normalizePlanSteps(raw, dropEmptyTitles)
}

func normalizePlanSteps(raw []PlanStep, dropEmptyTitles bool) []PlanStep {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]PlanStep, 0, len(raw))
	seq := 1
	nextID := func() string {
		for {
			cand := fmt.Sprintf("step-%d", seq)
			seq++
			if !seen[cand] {
				return cand
			}
		}
	}
	for _, st := range raw {
		title := strings.TrimSpace(st.Title)
		if dropEmptyTitles && title == "" {
			continue
		}
		id := strings.TrimSpace(st.ID)
		if id == "" || seen[id] {
			id = nextID()
		}
		seen[id] = true
		out = append(out, PlanStep{
			ID:             id,
			Title:          title,
			DetailMarkdown: strings.TrimSpace(st.DetailMarkdown),
			Files:          cleanStringSlice(st.Files, true),
			Note:           strings.TrimSpace(st.Note),
			State:          normalizeStepState(st.State),
			ActiveForm:     strings.TrimSpace(st.ActiveForm),
			Suggested:      st.Suggested,
			SuggestedAtMs:  max(int64(0), st.SuggestedAtMs),
			AddedByAgent:   st.AddedByAgent,
			UserEdited:     st.UserEdited,
			Comments:       cleanStringSlice(st.Comments, false),
			DurationSec:    max(0, st.DurationSec),
			Error:          strings.TrimSpace(st.Error),
			Substeps:       cleanStringSlice(st.Substeps, false),
		})
	}
	return out
}

func normalizeStepState(st TodoStatus) TodoStatus {
	switch TodoStatus(strings.ToLower(strings.TrimSpace(string(st)))) {
	case TodoPending:
		return TodoPending
	case TodoInProgress:
		return TodoInProgress
	case TodoCompleted:
		return TodoCompleted
	case TodoFailed:
		return TodoFailed
	case TodoSkipped:
		return TodoSkipped
	default:
		return TodoPending
	}
}

// PlanDetailsToUnifiedPlan 将 submit_plan 结构化 PlanDetails 转换为统一 UnifiedPlan。
func PlanDetailsToUnifiedPlan(det PlanDetails, planID, sessionID string) *UnifiedPlan {
	pid := firstNonEmptyStr(det.PlanID, planID, "plan-submit")
	goal := strings.TrimSpace(det.Goal)
	if goal == "" {
		goal = strings.TrimSpace(det.Title)
	}
	return &UnifiedPlan{
		PlanID:    pid,
		SessionID: strings.TrimSpace(sessionID),
		Title:     strings.TrimSpace(det.Title),
		Goal:      goal,
		Phase:     NormalizePlanPhase(det.Phase, PhaseDraft),
		PlanFile:  strings.TrimSpace(det.File),
		Steps:     normalizePlanSteps(det.Steps, false),
	}
}

// TodoDetailsToUnifiedPlan 将 todo_write 结构化 TodoDetails 转换为统一 UnifiedPlan。
func TodoDetailsToUnifiedPlan(det TodoDetails, planID, sessionID string) *UnifiedPlan {
	pid := firstNonEmptyStr(det.PlanID, planID, "plan-todo")
	steps := TodosToPlanSteps(det.Todos)
	phase := det.Phase
	if phase == "" {
		if AllCompleted(det.Todos) {
			phase = PhaseDone
		} else {
			phase = PhaseRunning
		}
	}
	return &UnifiedPlan{
		PlanID:    pid,
		SessionID: strings.TrimSpace(sessionID),
		Goal:      strings.TrimSpace(det.Goal),
		Phase:     NormalizePlanPhase(phase, PhaseRunning),
		Steps:     steps,
	}
}

// DecodeUnifiedPlanJSON 解码 UnifiedPlan、结构化 PlanDetails 与 TodoDetails 为统一计划对象。
func DecodeUnifiedPlanJSON(raw json.RawMessage) (*UnifiedPlan, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		return nil, false
	}
	if _, hasTodos := probe["todos"]; hasTodos {
		var det TodoDetails
		if json.Unmarshal(raw, &det) == nil && det.Todos != nil {
			return TodoDetailsToUnifiedPlan(det, det.PlanID, ""), true
		}
	}
	if _, hasPlan := probe["plan"]; hasPlan {
		if _, hasStatus := probe["status"]; hasStatus {
			var det PlanDetails
			if json.Unmarshal(raw, &det) == nil {
				return PlanDetailsToUnifiedPlan(det, det.PlanID, ""), true
			}
		}
	}
	var up UnifiedPlan
	if err := json.Unmarshal(raw, &up); err != nil {
		return nil, false
	}
	if up.PlanID == "" && up.Goal == "" && up.Title == "" && len(up.Steps) == 0 {
		return nil, false
	}
	up.Steps = normalizePlanSteps(up.Steps, false)
	up.Phase = NormalizePlanPhase(up.Phase, PhaseDraft)
	return &up, true
}

// LatestUnifiedPlan 从历史消息流恢复最新统一计划：自动合并已批准 submit_plan 的详案元信息与最新 todo_write 执行进度。
func LatestUnifiedPlan(messages []llm.Message) *UnifiedPlan {
	var approved, latestTodo *UnifiedPlan
	approvedMsgIdx := -1
	for msgIdx, m := range messages {
		for _, p := range m.Content {
			if p.Type != "tool_result" || p.IsError || len(p.Details) == 0 {
				continue
			}
			switch p.Name {
			case "submit_plan":
				var det PlanDetails
				if json.Unmarshal(p.Details, &det) == nil && det.Status == "approved" && !det.Handoff {
					approved = PlanDetailsToUnifiedPlan(det, det.PlanID, "")
					// 新批准的计划开启全新执行周期，不得被更早历史回合的 todo_write 覆盖。
					latestTodo = nil
					approvedMsgIdx = msgIdx
				}
			case "todo_write":
				var det TodoDetails
				if json.Unmarshal(p.Details, &det) == nil && det.Todos != nil {
					latestTodo = TodoDetailsToUnifiedPlan(det, det.PlanID, "")
				}
			}
		}
	}
	if latestTodo == nil {
		scanMsgs := messages
		if approvedMsgIdx >= 0 && approvedMsgIdx+1 <= len(messages) {
			scanMsgs = messages[approvedMsgIdx+1:]
		}
		if items := LatestTodoList(scanMsgs); len(items) > 0 {
			latestTodo = TodoDetailsToUnifiedPlan(TodoDetails{Todos: items}, "", "")
		}
	}
	if approved == nil {
		return latestTodo
	}
	if latestTodo == nil {
		return approved
	}
	if approved.PlanID != "" && latestTodo.PlanID != "" && approved.PlanID != latestTodo.PlanID {
		return latestTodo
	}
	return MergePlanWithExecution(approved, latestTodo)
}

// MergePlanWithExecution 将执行态更新合并回既有统一计划，保留 PlanID、Goal、节点详案与用户批注。
func MergePlanWithExecution(base, exec *UnifiedPlan) *UnifiedPlan {
	if base == nil {
		return exec.Clone()
	}
	if exec == nil {
		return base.Clone()
	}
	merged := base.Clone()
	if g := strings.TrimSpace(exec.Goal); g != "" {
		merged.Goal = g
	}
	if exec.Phase != "" {
		merged.Phase = NormalizePlanPhase(exec.Phase, merged.Phase)
	}
	baseByID := make(map[string]PlanStep, len(base.Steps))
	for _, st := range base.Steps {
		baseByID[st.ID] = st
	}
	if len(exec.Steps) > 0 {
		steps := make([]PlanStep, 0, len(exec.Steps))
		for _, es := range exec.Steps {
			st := ClonePlanStep(es)
			if prev, ok := baseByID[st.ID]; ok {
				if st.DetailMarkdown == "" {
					st.DetailMarkdown = prev.DetailMarkdown
				}
				if len(st.Files) == 0 {
					st.Files = slices.Clone(prev.Files)
				}
				if len(st.Comments) == 0 {
					st.Comments = slices.Clone(prev.Comments)
				}
				if !st.UserEdited {
					st.UserEdited = prev.UserEdited
				}
				if !st.Suggested {
					st.Suggested = prev.Suggested
					st.SuggestedAtMs = prev.SuggestedAtMs
				}
			} else if !st.AddedByAgent && len(baseByID) > 0 {
				st.AddedByAgent = true
			}
			steps = append(steps, st)
		}
		merged.Steps = steps
	}
	return merged
}

func cleanStringSlice(raw []string, dedup bool) []string {
	if len(raw) == 0 {
		return nil
	}
	var seen map[string]bool
	if dedup {
		seen = make(map[string]bool, len(raw))
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		t := strings.TrimSpace(item)
		if t == "" {
			continue
		}
		if dedup {
			if seen[t] {
				continue
			}
			seen[t] = true
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
