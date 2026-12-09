// todo_card_extract.go 负责从会话消息流带签名缓存自动推导待办时间线（单步耗时、AddedByAgent、子活动留痕、失败摘要、计划目标与模型标识）。
package cards

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/workflow"
)

const (
	todoMaxSubsteps    = 3
	todoMaxGoalRunes   = 64
	todoMaxTargetRunes = 44
	todoMaxErrRunes    = 140
)

// ExtractSessionTodos 从当前会话消息流逆序提取最新一次成功 todo_write 写入的任务清单。
func ExtractSessionTodos(view *state.SessionView) []workflow.TodoItem {
	if view == nil {
		return nil
	}
	for i := len(view.Messages) - 1; i >= 0; i-- {
		m := view.Messages[i]
		if m == nil || m.Mine {
			continue
		}
		for j := len(m.ToolCalls) - 1; j >= 0; j-- {
			tc := m.ToolCalls[j]
			if tc != nil && tc.Name == "todo_write" && !tc.IsError && tc.Done {
				if items := decodeTodoToolCall(tc); items != nil {
					return items
				}
			}
		}
	}
	return nil
}

// ExtractSessionTodosCached 带消息签名缓存提取待办清单，避免渲染热路径重复 json.Unmarshal。
func ExtractSessionTodosCached(a *state.App, view *state.SessionView) []workflow.TodoItem {
	return ExtractSessionTodoTimelineCached(a, view).Items
}

// ExtractSessionTodoTimelineCached 带消息签名缓存构建完整待办时间线快照，热路径零重复扫描与反序列化。
func ExtractSessionTodoTimelineCached(a *state.App, view *state.SessionView) statewf.TodoTimelineSnap {
	if view == nil {
		return statewf.TodoTimelineSnap{}
	}
	sig := computeTodoTimelineSignature(a, view)
	sid := view.UiKey()
	if a != nil {
		a.AgentRuntime.Workflow.EnsureInit()
		if cached, ok := a.AgentRuntime.Workflow.TodoCache[sid]; ok && cached.Signature == sig && cached.Timeline.Signature == sig {
			return cached.Timeline
		}
	}
	snap := buildTodoTimelineSnap(a, view, sig)
	if a != nil {
		a.AgentRuntime.Workflow.TodoCache[sid] = statewf.TodoCacheEntry{
			Signature: sig,
			Items:     snap.Items,
			Timeline:  snap,
		}
	}
	return snap
}

func computeTodoTimelineSignature(a *state.App, view *state.SessionView) string {
	var latestTodo, latestTool *state.ToolCallEntry
	todoMsgIdx, todoCallIdx, toolMsgIdx, toolCallIdx := -1, -1, -1, -1
	var lastAssistant *state.ChatMessage
	lastModelID := ""

	for i := len(view.Messages) - 1; i >= 0; i-- {
		m := view.Messages[i]
		if m == nil || m.Mine {
			continue
		}
		if lastAssistant == nil {
			lastAssistant = m
		}
		if lastModelID == "" && m.ModelID != "" {
			lastModelID = m.ModelID
		}
		for j := len(m.ToolCalls) - 1; j >= 0; j-- {
			tc := m.ToolCalls[j]
			if tc == nil {
				continue
			}
			if latestTodo == nil && tc.Name == "todo_write" && !tc.IsError && tc.Done {
				latestTodo, todoMsgIdx, todoCallIdx = tc, i, j
			} else if latestTool == nil && tc.Name != "todo_write" {
				latestTool, toolMsgIdx, toolCallIdx = tc, i, j
			}
		}
		if latestTodo != nil && latestTool != nil && lastModelID != "" {
			break
		}
	}
	if latestTodo == nil {
		return fmt.Sprintf("n:%d", len(view.Messages))
	}
	failSig, toolSig := "", ""
	if lastAssistant != nil {
		failSig = fmt.Sprintf("%d:%t:%d:%t", lastAssistant.Id, lastAssistant.Done, len(lastAssistant.Failed), lastAssistant.Stopped)
	}
	if latestTool != nil {
		toolSig = fmt.Sprintf("%d:%d:%s:%t:%t:%d:%d",
			toolMsgIdx, toolCallIdx, latestTool.Id, latestTool.Done, latestTool.IsError, len(latestTool.Summary), len(latestTool.Result))
	}
	if lastModelID == "" && a != nil && a.ModelIdx >= 0 && a.ModelIdx < len(a.Models) {
		lastModelID = a.Models[a.ModelIdx].ModelID
	}
	return fmt.Sprintf("t:%d:%d:%d:%s:%d:%d|%s|%s|%s",
		len(view.Messages), todoMsgIdx, todoCallIdx, latestTodo.Id, len(latestTodo.Details), len(latestTodo.Input),
		failSig, toolSig, lastModelID)
}

func buildTodoTimelineSnap(a *state.App, view *state.SessionView, sig string) statewf.TodoTimelineSnap {
	snap := statewf.TodoTimelineSnap{Signature: sig}
	var initialIDs map[string]bool
	addedByAgent := map[string]bool{}
	startAt, doneAt := map[string]time.Time{}, map[string]time.Time{}
	var latestItems []workflow.TodoItem
	firstTodoMsgIdx, activeStartMsg, activeStartCall := -1, -1, -1
	activeID, approvedPlanTitle, lastModelID := "", "", ""

	for mi, m := range view.Messages {
		if m == nil || m.Mine {
			continue
		}
		if m.ModelID != "" {
			lastModelID = m.ModelID
		}
		for ci, tc := range m.ToolCalls {
			if tc == nil {
				continue
			}
			if tc.Name == "submit_plan" && tc.Done && !tc.IsError {
				if title := decodeApprovedPlanTitle(tc.Details); title != "" {
					approvedPlanTitle = title
				}
				continue
			}
			if tc.Name != "todo_write" || tc.IsError || !tc.Done {
				continue
			}
			items := decodeTodoToolCall(tc)
			if items == nil {
				continue
			}
			if firstTodoMsgIdx < 0 {
				firstTodoMsgIdx = mi
			}
			ts := todoEventTime(tc, m)
			if initialIDs == nil && len(items) > 0 {
				initialIDs = make(map[string]bool, len(items))
				for _, it := range items {
					initialIDs[it.ID] = true
				}
			} else if initialIDs != nil {
				for _, it := range items {
					if !initialIDs[it.ID] {
						addedByAgent[it.ID] = true
					}
				}
			}
			roundActive := ""
			for _, it := range items {
				if it.Status == workflow.TodoInProgress {
					roundActive = it.ID
					if startAt[it.ID].IsZero() && !ts.IsZero() {
						startAt[it.ID] = ts
					}
				} else if it.Status == workflow.TodoCompleted && doneAt[it.ID].IsZero() && !ts.IsZero() {
					doneAt[it.ID] = ts
				}
			}
			if roundActive != "" && roundActive != activeID {
				activeID, activeStartMsg, activeStartCall = roundActive, mi, ci
			} else if roundActive == "" {
				activeID = ""
			}
			latestItems = items
		}
	}

	snap.Items = latestItems
	if len(latestItems) == 0 {
		return snap
	}
	snap.PlanTitle = resolveTodoPlanTitle(a, view, approvedPlanTitle, firstTodoMsgIdx)
	snap.ModelID, snap.ModelName = resolveTodoModelBrand(a, lastModelID)
	activeSubsteps, lastToolErr := collectActiveStepTrace(view, activeStartMsg, activeStartCall)
	lastFailSummary := resolveTodoFailureSummary(view, lastToolErr)

	stepMeta := make(map[string]statewf.TodoStepMeta, len(latestItems))
	for _, it := range latestItems {
		meta := statewf.TodoStepMeta{
			AddedByAgent: addedByAgent[it.ID],
			Note:         strings.TrimSpace(it.Note),
			Error:        strings.TrimSpace(it.Error),
			DurationSec:  it.DurationSec,
		}
		if meta.DurationSec <= 0 {
			if t0, t1 := startAt[it.ID], doneAt[it.ID]; !t0.IsZero() && !t1.IsZero() && t1.After(t0) {
				meta.DurationSec = int(t1.Sub(t0).Seconds())
			}
		}
		if it.Status == workflow.TodoCompleted && meta.DurationSec > 0 {
			snap.TotalDoneSec += meta.DurationSec
		}
		if len(it.Substeps) > 0 {
			for _, raw := range it.Substeps {
				if txt := strings.TrimSpace(raw); txt != "" {
					meta.Substeps = append(meta.Substeps, statewf.TodoSubstepMeta{Kind: inferSubstepKindFromText(txt), Literal: txt})
				}
			}
			if len(meta.Substeps) > todoMaxSubsteps {
				meta.Substeps = meta.Substeps[len(meta.Substeps)-todoMaxSubsteps:]
			}
		} else if it.Status == workflow.TodoInProgress && len(activeSubsteps) > 0 {
			meta.Substeps = activeSubsteps
		}
		if it.Status == workflow.TodoInProgress && meta.Error == "" && lastFailSummary != "" {
			meta.Error = lastFailSummary
		}
		stepMeta[it.ID] = meta
	}
	snap.StepMeta = stepMeta
	return snap
}

func todoEventTime(tc *state.ToolCallEntry, m *state.ChatMessage) time.Time {
	switch {
	case tc != nil && !tc.FinishedAt.IsZero():
		return tc.FinishedAt
	case tc != nil && !tc.StartedAt.IsZero():
		return tc.StartedAt
	case m != nil && !m.FinishedAt.IsZero():
		return m.FinishedAt
	case m != nil && !m.StartedAt.IsZero():
		return m.StartedAt
	case m != nil && !m.CreatedAt.IsZero():
		return m.CreatedAt
	default:
		return time.Time{}
	}
}

func decodeApprovedPlanTitle(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var det workflow.PlanDetails
	if json.Unmarshal(raw, &det) != nil || det.Status != "approved" {
		return ""
	}
	if t := strings.TrimSpace(det.Title); t != "" {
		return t
	}
	for _, line := range strings.Split(det.Plan, "\n") {
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "#") {
			if heading := strings.TrimSpace(strings.TrimLeft(trimmed, "#")); heading != "" {
				return heading
			}
		}
	}
	return ""
}

func resolveTodoPlanTitle(a *state.App, view *state.SessionView, approvedTitle string, firstTodoMsgIdx int) string {
	if approvedTitle != "" {
		return trimTodoLine(approvedTitle, todoMaxGoalRunes)
	}
	limit := len(view.Messages)
	if firstTodoMsgIdx >= 0 && firstTodoMsgIdx < limit {
		limit = firstTodoMsgIdx
	}
	for i := limit - 1; i >= 0; i-- {
		m := view.Messages[i]
		if m != nil && m.Mine && !m.Steered {
			if txt := todoFirstNonEmptyLine(m.Text); txt != "" {
				return trimTodoLine(txt, todoMaxGoalRunes)
			}
		}
	}
	if a != nil && view.Id != "" {
		for _, sess := range a.Sessions {
			if sess.ID == view.Id {
				return trimTodoLine(sess.Title, todoMaxGoalRunes)
			}
		}
	}
	return ""
}

func resolveTodoModelBrand(a *state.App, msgModelID string) (string, string) {
	modelID := strings.TrimSpace(msgModelID)
	if a == nil {
		return modelID, ""
	}
	if modelID != "" {
		for _, m := range a.Models {
			if m.ModelID == modelID || m.Id == modelID {
				return modelID, m.Name
			}
		}
		return modelID, ""
	}
	if a.ModelIdx >= 0 && a.ModelIdx < len(a.Models) {
		return a.Models[a.ModelIdx].ModelID, a.Models[a.ModelIdx].Name
	}
	return "", ""
}

func collectActiveStepTrace(view *state.SessionView, startMsg, startCall int) (subs []statewf.TodoSubstepMeta, lastErr string) {
	if view == nil || startMsg < 0 {
		return nil, ""
	}
	var all []statewf.TodoSubstepMeta
	for mi := startMsg; mi < len(view.Messages); mi++ {
		m := view.Messages[mi]
		if m == nil || m.Mine {
			continue
		}
		ciStart := 0
		if mi == startMsg {
			ciStart = startCall + 1
		}
		for ci := ciStart; ci < len(m.ToolCalls); ci++ {
			tc := m.ToolCalls[ci]
			if tc == nil || tc.Name == "todo_write" || tc.Name == "ask_user" || tc.Name == "submit_plan" {
				continue
			}
			if sub, ok := buildSubstepFromToolCall(tc); ok {
				all = append(all, sub)
			}
			if tc.IsRealFailure() {
				if errTxt := todoFirstNonEmptyLine(tc.Result); errTxt != "" {
					lastErr = trimTodoLine(errTxt, todoMaxErrRunes)
				} else if sum := strings.TrimSpace(tc.Summary); sum != "" {
					lastErr = trimTodoLine(sum, todoMaxErrRunes)
				}
			}
		}
	}
	if len(all) > todoMaxSubsteps {
		all = all[len(all)-todoMaxSubsteps:]
	}
	return all, lastErr
}

func resolveTodoFailureSummary(view *state.SessionView, toolErr string) string {
	for i := len(view.Messages) - 1; i >= 0; i-- {
		m := view.Messages[i]
		if m == nil || m.Mine {
			continue
		}
		if m.Failed != "" && !m.Stopped {
			return trimTodoLine(todoFirstNonEmptyLine(m.Failed), todoMaxErrRunes)
		}
		break
	}
	return toolErr
}

func decodeTodoToolCall(tc *state.ToolCallEntry) []workflow.TodoItem {
	if len(tc.Details) > 0 {
		var det workflow.TodoDetails
		if json.Unmarshal(tc.Details, &det) == nil && det.Todos != nil {
			return det.Todos
		}
	}
	if len(tc.Input) > 0 {
		var in struct {
			Todos []workflow.TodoItem `json:"todos"`
		}
		if json.Unmarshal(tc.Input, &in) == nil && in.Todos != nil {
			return in.Todos
		}
	}
	return nil
}
