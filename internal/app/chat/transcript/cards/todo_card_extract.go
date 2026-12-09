// todo_card_extract.go 负责从会话消息流带全量并发签名缓存自动推导待办时间线（多步历史轨迹、单步耗时、AddedByAgent、失败摘要、计划目标与模型标识）。
package cards

import (
	"fmt"
	"strings"
	"time"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/workflow"
)

const (
	todoSafetyMaxSubsteps = 200
	todoMaxGoalRunes      = 64
	todoMaxErrRunes       = 140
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
				if items := statewf.DecodeTodoItems(tc.Details, tc.Input); items != nil {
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

// ExtractSessionTodoTimelineCached 带全量并发签名缓存构建完整待办时间线快照，热路径零重复扫描且并发工具状态变动 0 漏刷。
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
	var latestTodo *state.ToolCallEntry
	todoMsgIdx, todoCallIdx := -1, -1
	var lastAssistant *state.ChatMessage
	lastModelID := ""
	toolCount, doneCount, errCount := 0, 0, 0
	h := statewf.NewTodoSigHasher()

	for mi, m := range view.Messages {
		if m == nil || m.Mine {
			continue
		}
		lastAssistant = m
		if m.ModelID != "" {
			lastModelID = m.ModelID
		}
		for ci, tc := range m.ToolCalls {
			if tc == nil {
				continue
			}
			if tc.Name == "todo_write" && !tc.IsError && tc.Done {
				latestTodo, todoMsgIdx, todoCallIdx = tc, mi, ci
				h.WriteInt(1)
				h.WriteInt(int64(mi))
				h.WriteInt(int64(ci))
				h.WriteStr(tc.Id)
				h.WriteBytes(tc.Details)
				h.WriteBytes(tc.Input)
				h.WriteInt(tc.StartedAt.Unix())
				h.WriteInt(tc.FinishedAt.Unix())
				continue
			}
			if tc.Name == "submit_plan" && tc.Done && !tc.IsError {
				h.WriteInt(2)
				h.WriteBytes(tc.Details)
				continue
			}
			if tc.Name == "todo_write" || tc.Name == "ask_user" {
				continue
			}
			toolCount++
			flags := int64(0)
			if tc.Done {
				doneCount++
				flags |= 1
			}
			if tc.IsError {
				errCount++
				flags |= 2
			}
			if tc.Pending {
				flags |= 4
			}
			pa := tc.EnsureParsedArgs()
			h.WriteInt(3)
			h.WriteInt(int64(mi))
			h.WriteInt(int64(ci))
			h.WriteInt(flags)
			h.WriteStr(tc.Id)
			h.WriteStr(tc.Name)
			h.WriteStr(tc.Status)
			h.WriteStr(tc.Summary)
			h.WriteStr(tc.StreamedPath)
			h.WriteStr(pa.Description)
			h.WriteBytes(tc.Input)
			h.WriteInt(int64(pa.PartialLen))
			h.WriteStr(tc.PartialInput)
			h.WriteInt(int64(len(tc.Result)))
			if tc.IsError && len(tc.Result) > 0 {
				h.WriteStr(statewf.TrimTodoLine(statewf.TodoFirstNonEmptyLine(tc.Result), todoMaxErrRunes))
			}
			h.WriteInt(tc.DurationMs)
			h.WriteInt(tc.StartedAt.Unix())
			h.WriteInt(tc.FinishedAt.Unix())
		}
	}
	if latestTodo == nil {
		return fmt.Sprintf("n:%d", len(view.Messages))
	}
	failSig := ""
	if lastAssistant != nil {
		failSig = fmt.Sprintf("%d:%t:%d:%t", lastAssistant.Id, lastAssistant.Done, len(lastAssistant.Failed), lastAssistant.Stopped)
	}
	if lastModelID == "" && a != nil && a.ModelIdx >= 0 && a.ModelIdx < len(a.Models) {
		lastModelID = a.Models[a.ModelIdx].ModelID
	}
	return fmt.Sprintf("t:%d:%d:%d:%s:%x:%d:%d:%d|%s|%s",
		len(view.Messages), todoMsgIdx, todoCallIdx, latestTodo.Id, h.Sum64(), toolCount, doneCount, errCount,
		failSig, lastModelID)
}

func buildTodoTimelineSnap(a *state.App, view *state.SessionView, sig string) statewf.TodoTimelineSnap {
	snap := statewf.TodoTimelineSnap{Signature: sig}
	var initialIDs map[string]bool
	addedByAgent := map[string]bool{}
	startAt, doneAt := map[string]time.Time{}, map[string]time.Time{}
	tracker := statewf.NewStepSpanTracker()
	var latestItems []workflow.TodoItem
	firstTodoMsgIdx := -1
	approvedPlanTitle, lastModelID := "", ""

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
				if title := statewf.DecodeApprovedPlanTitle(tc.Details); title != "" {
					approvedPlanTitle = title
				}
				continue
			}
			if tc.Name != "todo_write" || tc.IsError || !tc.Done {
				continue
			}
			items := statewf.DecodeTodoItems(tc.Details, tc.Input)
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
			tracker.Advance(roundActive, statewf.TodoToolPos{Msg: mi, Call: ci})
			latestItems = items
		}
	}

	snap.Items = latestItems
	if len(latestItems) == 0 {
		return snap
	}
	snap.PlanTitle = resolveTodoPlanTitle(a, view, approvedPlanTitle, firstTodoMsgIdx)
	snap.ModelID, snap.ModelName = resolveTodoModelBrand(a, lastModelID)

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

		traceSubs, traceErr := collectStepSpansTrace(view, tracker.Spans[it.ID])
		if len(it.Substeps) > 0 {
			for idx, raw := range it.Substeps {
				if txt := strings.TrimSpace(raw); txt != "" {
					meta.Substeps = append(meta.Substeps, statewf.TodoSubstepMeta{
						ID:      fmt.Sprintf("lit-%s-%d", it.ID, idx),
						Kind:    statewf.InferSubstepKindFromText(txt),
						Literal: txt,
						State:   statewf.TodoSubstepDone,
					})
				}
			}
		} else if len(traceSubs) > 0 {
			meta.Substeps = traceSubs
		}

		if it.Status == workflow.TodoInProgress && meta.Error == "" {
			if failSummary := resolveTodoFailureSummary(view, traceErr); failSummary != "" {
				meta.Error = failSummary
			}
		}
		stepMeta[it.ID] = meta
	}
	snap.StepMeta = stepMeta
	return snap
}

func collectStepSpansTrace(view *state.SessionView, spans []statewf.TodoToolSpan) (subs []statewf.TodoSubstepMeta, lastErr string) {
	if view == nil || len(spans) == 0 {
		return nil, ""
	}
	var all []statewf.TodoSubstepMeta
	for _, sp := range spans {
		if sp.Start.Msg < 0 || sp.Start.Msg >= len(view.Messages) {
			continue
		}
		endMsg := len(view.Messages) - 1
		if sp.End.Msg >= 0 && sp.End.Msg < len(view.Messages) {
			endMsg = sp.End.Msg
		}
		for mi := sp.Start.Msg; mi <= endMsg; mi++ {
			m := view.Messages[mi]
			if m == nil || m.Mine {
				continue
			}
			ciStart := 0
			if mi == sp.Start.Msg {
				ciStart = sp.Start.Call + 1
			}
			ciEnd := len(m.ToolCalls)
			if sp.End.Msg >= 0 && mi == sp.End.Msg && sp.End.Call < ciEnd {
				ciEnd = sp.End.Call
			}
			for ci := ciStart; ci < ciEnd; ci++ {
				tc := m.ToolCalls[ci]
				if tc == nil || tc.Name == "todo_write" || tc.Name == "ask_user" || tc.Name == "submit_plan" {
					continue
				}
				if sub, ok := buildSubstepFromToolCall(tc, fmt.Sprintf("m%d-c%d", mi, ci)); ok {
					all = append(all, sub)
				}
				if tc.IsRealFailure() {
					if errTxt := statewf.TodoFirstNonEmptyLine(tc.Result); errTxt != "" {
						lastErr = statewf.TrimTodoLine(errTxt, todoMaxErrRunes)
					} else if sum := strings.TrimSpace(tc.Summary); sum != "" {
						lastErr = statewf.TrimTodoLine(sum, todoMaxErrRunes)
					}
				}
			}
		}
	}
	if len(all) > todoSafetyMaxSubsteps {
		all = all[len(all)-todoSafetyMaxSubsteps:]
	}
	return all, lastErr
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

func resolveTodoFailureSummary(view *state.SessionView, toolErr string) string {
	for i := len(view.Messages) - 1; i >= 0; i-- {
		m := view.Messages[i]
		if m == nil || m.Mine {
			continue
		}
		if m.Failed != "" && !m.Stopped {
			return statewf.TrimTodoLine(statewf.TodoFirstNonEmptyLine(m.Failed), todoMaxErrRunes)
		}
		break
	}
	return toolErr
}
