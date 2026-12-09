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

// ExtractSessionTodoTimelineCached 带全量并发签名缓存构建完整待办时间线快照，热路径零重复扫描且并发工具状态变动 0 漏刷。
func ExtractSessionTodoTimelineCached(a *state.App, view *state.SessionView) statewf.TodoTimelineSnap {
	if view == nil {
		return statewf.TodoTimelineSnap{}
	}
	sig, sid := computeTodoTimelineSignature(a, view), view.UiKey()
	if a != nil {
		a.AgentRuntime.Workflow.EnsureInit()
		if cached, ok := a.AgentRuntime.Workflow.TodoCache[sid]; ok && cached.Signature == sig && cached.Timeline.Signature == sig {
			return cached.Timeline
		}
	}
	snap, _ := buildTodoTimelineSnapEx(a, view, sig)
	if a != nil {
		a.AgentRuntime.Workflow.TodoCache[sid] = statewf.TodoCacheEntry{Signature: sig, Items: snap.Items, Timeline: snap}
	}
	return snap
}
func computeTodoTimelineSignature(a *state.App, view *state.SessionView) string {
	var latestTodo *state.ToolCallEntry
	var lastAssistant *state.ChatMessage
	todoMsgIdx, todoCallIdx, toolCount, doneCount, errCount, lastModelID, h := -1, -1, 0, 0, 0, "", statewf.NewTodoSigHasher()
	for mi, m := range view.Messages {
		if m == nil {
			continue
		}
		if m.Mine {
			if !m.Steered && m.Delivery == nil && m.Peer == nil {
				for _, n := range [3]int64{4, int64(mi), int64(len(m.Text))} {
					h.WriteInt(n)
				}
			}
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
				for _, n := range [5]int64{1, int64(mi), int64(ci), tc.StartedAt.Unix(), tc.FinishedAt.Unix()} {
					h.WriteInt(n)
				}
				h.WriteStr(tc.Id)
				h.WriteBytes(tc.Details)
				h.WriteBytes(tc.Input)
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
			var flags int64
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
			for _, n := range [9]int64{3, int64(mi), int64(ci), flags, int64(pa.PartialLen), int64(len(tc.Result)), tc.DurationMs, tc.StartedAt.Unix(), tc.FinishedAt.Unix()} {
				h.WriteInt(n)
			}
			for _, str := range [7]string{tc.Id, tc.Name, tc.Status, tc.Summary, tc.StreamedPath, pa.Description, tc.PartialInput} {
				h.WriteStr(str)
			}
			h.WriteBytes(tc.Input)
			if tc.IsError && len(tc.Result) > 0 {
				h.WriteStr(statewf.TrimTodoLine(statewf.TodoFirstNonEmptyLine(tc.Result), todoMaxErrRunes))
			}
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
	return fmt.Sprintf("t:%d:%d:%d:%s:%x:%d:%d:%d|%s|%s", len(view.Messages), todoMsgIdx, todoCallIdx, latestTodo.Id, h.Sum64(), toolCount, doneCount, errCount, failSig, lastModelID)
}

func todoCycleOverlaps(prev, next []workflow.TodoItem) bool {
	if len(prev) == 0 || len(next) == 0 {
		return false
	}
	prevByID := make(map[string]workflow.TodoItem, len(prev))
	for _, it := range prev {
		prevByID[it.ID] = it
	}
	for _, it := range next {
		old, ok := prevByID[it.ID]
		if ok && (strings.TrimSpace(old.Content) == strings.TrimSpace(it.Content) ||
			(workflow.IsTodoSettled(old.Status) && workflow.IsTodoSettled(it.Status))) {
			return true
		}
	}
	return false
}
func shouldResetTodoCycle(prev, next []workflow.TodoItem, prevGoal, nextGoal string, sawNewUserTurn bool) bool {
	if len(prev) == 0 || len(next) == 0 {
		return false
	}
	prevSettled := !workflow.HasOpenTodos(prev)
	if sawNewUserTurn {
		ng := strings.TrimSpace(nextGoal)
		return prevSettled || (ng != "" && ng != strings.TrimSpace(prevGoal)) || !todoCycleOverlaps(prev, next)
	}
	return prevSettled && !todoCycleOverlaps(prev, next)
}
func buildTodoTimelineSnapEx(a *state.App, view *state.SessionView, sig string) (statewf.TodoTimelineSnap, bool) {
	snap := statewf.TodoTimelineSnap{Signature: sig}
	var (
		initialIDs   map[string]bool
		latestItems  []workflow.TodoItem
		latestReport *workflow.PlanReport
	)
	addedByAgent, startAt, doneAt := map[string]bool{}, map[string]time.Time{}, map[string]time.Time{}
	tracker := statewf.NewStepSpanTracker()
	planCycleMsgIdx, approvedPlanTitle, todoGoal, lastModelID := -1, "", "", ""
	sawNewUserTurn, cycleReset := false, false
	resetCycle := func(mi int) {
		initialIDs, addedByAgent = nil, map[string]bool{}
		startAt, doneAt = map[string]time.Time{}, map[string]time.Time{}
		tracker, latestReport = statewf.NewStepSpanTracker(), nil
		approvedPlanTitle, todoGoal, planCycleMsgIdx, cycleReset = "", "", mi, true
	}
	for mi, m := range view.Messages {
		if m == nil {
			continue
		}
		if m.Mine {
			if !m.Steered && m.Delivery == nil && m.Peer == nil && len(latestItems) > 0 {
				sawNewUserTurn = true
			}
			continue
		}
		if m.ModelID != "" {
			lastModelID = m.ModelID
		}
		for ci, tc := range m.ToolCalls {
			if tc == nil || tc.IsError || !tc.Done {
				continue
			}
			if tc.Name == "submit_plan" {
				if sawNewUserTurn || len(latestItems) > 0 {
					resetCycle(mi)
					latestItems = nil
				}
				if title := statewf.DecodeApprovedPlanTitle(tc.Details); title != "" {
					approvedPlanTitle = title
				}
				sawNewUserTurn = false
				continue
			}
			if tc.Name != "todo_write" {
				continue
			}
			det, ok := statewf.DecodeTodoDetails(tc.Details, tc.Input)
			if !ok || det.Todos == nil {
				continue
			}
			items := det.Todos
			if shouldResetTodoCycle(latestItems, items, todoGoal, det.Goal, sawNewUserTurn) {
				resetCycle(mi)
			}
			sawNewUserTurn = false
			if g := strings.TrimSpace(det.Goal); g != "" {
				todoGoal = g
			}
			if det.Report != nil {
				latestReport = det.Report.Clone()
			}
			if planCycleMsgIdx < 0 {
				planCycleMsgIdx = mi
			}
			ts, roundActive := todoEventTime(tc, m), ""
			if initialIDs == nil && len(items) > 0 {
				initialIDs = make(map[string]bool, len(items))
				for _, it := range items {
					initialIDs[it.ID] = true
				}
			}
			for _, it := range items {
				if initialIDs != nil && !initialIDs[it.ID] {
					addedByAgent[it.ID] = true
				}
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
	snap.Items, snap.Report = latestItems, latestReport
	if len(latestItems) == 0 {
		return snap, cycleReset
	}
	if approvedPlanTitle == "" {
		approvedPlanTitle = todoGoal
	}
	snap.PlanTitle = resolveTodoPlanTitle(a, view, approvedPlanTitle, planCycleMsgIdx)
	snap.ModelID, snap.ModelName = resolveTodoModelBrand(a, lastModelID)
	stepMeta := make(map[string]statewf.TodoStepMeta, len(latestItems))
	for _, it := range latestItems {
		meta := statewf.TodoStepMeta{AddedByAgent: addedByAgent[it.ID], Note: strings.TrimSpace(it.Note), Error: strings.TrimSpace(it.Error), DurationSec: it.DurationSec}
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
					meta.Substeps = append(meta.Substeps, statewf.TodoSubstepMeta{ID: fmt.Sprintf("lit-%s-%d", it.ID, idx), Kind: statewf.InferSubstepKindFromText(txt), Literal: txt, State: statewf.TodoSubstepDone})
				}
			}
		} else if len(traceSubs) > 0 {
			meta.Substeps = traceSubs
		}
		if it.Status == workflow.TodoInProgress && meta.Error == "" {
			meta.Error = resolveTodoFailureSummary(view, traceErr)
		}
		stepMeta[it.ID] = meta
	}
	snap.StepMeta = stepMeta
	return snap, cycleReset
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
			ciStart, ciEnd := 0, len(m.ToolCalls)
			if mi == sp.Start.Msg {
				ciStart = sp.Start.Call + 1
			}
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
	if tc != nil {
		for _, ts := range [2]time.Time{tc.FinishedAt, tc.StartedAt} {
			if !ts.IsZero() {
				return ts
			}
		}
	}
	if m != nil {
		for _, ts := range [3]time.Time{m.FinishedAt, m.StartedAt, m.CreatedAt} {
			if !ts.IsZero() {
				return ts
			}
		}
	}
	return time.Time{}
}
func resolveTodoFailureSummary(view *state.SessionView, toolErr string) string {
	for i := len(view.Messages) - 1; i >= 0; i-- {
		if m := view.Messages[i]; m != nil && !m.Mine {
			if m.Failed != "" && !m.Stopped {
				return statewf.TrimTodoLine(statewf.TodoFirstNonEmptyLine(m.Failed), todoMaxErrRunes)
			}
			break
		}
	}
	return toolErr
}
func planSessionKey(view *state.SessionView, sid string) string {
	if s := strings.TrimSpace(sid); s != "" {
		return s
	}
	if view == nil {
		return ""
	}
	if s := strings.TrimSpace(view.Id); s != "" {
		return s
	}
	return view.UiKey()
}

// FindPendingPlanForSession 返回指定会话队列中首个挂起的 submit_plan 请求（纯只读）。
func FindPendingPlanForSession(a *state.App, sid string) *state.PendingApproval {
	if a == nil {
		return nil
	}
	for _, pa := range a.Overlays.Approvals {
		if pa != nil && pa.Kind == statewf.RequestKindPlan && pa.PlanPayload != nil && (pa.Req.SessionID == "" || pa.Req.SessionID == sid) {
			return pa
		}
	}
	return nil
}
