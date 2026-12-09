// todo_card_mark.go 负责统一计划与待办清单的步骤状态判定、合成续跑/跳过提示词、纯 1.0 响应式标签与钩子、
// agentplan 快照投影以及对话流按回合状态胶囊锚点拼接。
package cards

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/agentplan"
)

// todoStepState 刻画进行中待办项所处的真实轮次状态：
// 仅用户主动按停算 Paused；安全策略拦截算 Blocked；其余未运行且未出错态为 Idle。
type todoStepState struct {
	Running, Paused, Failed, Idle, Blocked bool
	StopReason                             session.TurnStopReason
}

func resolveTodoStepState(view *state.SessionView) todoStepState {
	if view == nil {
		return todoStepState{Idle: true}
	}
	running := view.Cancel != nil
	var lastAssistant *state.ChatMessage
	for i := len(view.Messages) - 1; i >= 0; i-- {
		if m := view.Messages[i]; m != nil && !m.Mine {
			lastAssistant = m
			break
		}
	}
	var stopReason session.TurnStopReason
	if view.LastStop != nil {
		stopReason = view.LastStop.Reason
	}
	blocked := lastAssistant != nil && lastAssistant.Failed != "" && lastAssistant.FailedHint == "blocked"
	lastFailed := lastAssistant != nil && lastAssistant.Failed != "" && !lastAssistant.Stopped
	paused := !running && stopReason == session.StopReasonAborted
	failed := !running && !paused && !blocked && (lastFailed || stopReason == session.StopReasonError)
	return todoStepState{Running: running, Paused: paused, Failed: failed, Idle: !running && !paused && !failed, Blocked: blocked, StopReason: stopReason}
}

func resolveTodoCarryOnPrompt(st todoStepState, unfinished int) string {
	return statewf.TodoCarryOnPrompt(st.Failed, string(st.StopReason), unfinished)
}
func triggerTodoPause(a *state.App, h *Host, sessionID string) {
	if host := h.orEmpty(); sessionID != "" && host.StopSession != nil {
		host.StopSession(sessionID)
	} else if host.StopCurrent != nil {
		host.StopCurrent()
	}
	_ = a
}
func triggerTodoCarryOn(a *state.App, h *Host, sessionID string, st todoStepState, unfinished int, customPrompt string) {
	host, prompt := h.orEmpty(), customPrompt
	if prompt == "" {
		prompt = resolveTodoCarryOnPrompt(st, unfinished)
	}
	if sessionID != "" && host.CarryOnSession != nil {
		host.CarryOnSession(sessionID, prompt)
		return
	}
	if st.Failed && customPrompt == "" && host.RetryTurnFromTodo != nil {
		markConfirmTargetForPane(a, a.WindowPopoutPane(), sessionID)
		host.RetryTurnFromTodo()
		return
	}
	if sessionID != "" && host.ContinueSession != nil {
		host.ContinueSession(sessionID)
	} else if host.ContinueCurrent != nil {
		host.ContinueCurrent()
	}
}
func triggerTodoSkipStep(a *state.App, h *Host, sessionID, stepID string) {
	triggerTodoCarryOn(a, h, sessionID, todoStepState{}, 1, statewf.TodoSkipStepPrompt(stepID))
}

func buildAgentPlanLabels(readMsgs func() locales.Messages) agentplan.Labels {
	m := ui.Untrack(readMsgs)
	return agentplan.Labels{
		PlanTitle: m.TodoPlanTitle(), StepCount: func(n int) string { return readMsgs().TodoStepCount(n) },
		ProgressCount: func(done, total int) string { return readMsgs().TodoProgressOf(done, total) },
		AddedByAgent:  m.TodoAddedByAgent(), FailedBadge: m.TodoFailed(), SkippedBadge: m.TodoSkipped(),
		Retry: m.TodoRetry(), RetryTip: m.TodoRetryStep(), Skip: m.TodoSkip(), Pause: m.TodoPause(), Resume: m.TodoResume(),
		RunningStep: func(step int) string { return readMsgs().TodoRunningStep(step) }, PausedAtStep: func(step int) string { return readMsgs().TodoPausedStep(step) },
		FailedAtStep: func(step int) string { return readMsgs().TodoFailedStep(step) }, StalledAtStep: func(step int) string { return readMsgs().TodoStalledStep(step) },
		NotStarted: m.TodoNotStarted(), CompletedSummary: func(dur string) string { return readMsgs().TodoCompletedWithDuration(dur) },
		CompletedPlain: m.TodoCompletedPlain(), PendingCount: func(n int) string { return readMsgs().TodoPendingCount(n) },
		SubstepCount: func(n int) string { return readMsgs().TodoSubstepCount(n) }, SubstepShowAll: func(n int) string { return readMsgs().TodoSubstepShowAll(n) },
		SubstepShowLess: m.TodoSubstepShowLess(), AddStep: m.PlanDraftAddStep(), AddStepPlaceholder: m.PlanDraftAddStepPlaceholder(),
		CancelAddStep: m.PlanDraftCancelAddStep(), KeepPlanning: m.PlanDraftKeepPlanning(), ReviewingPlan: m.PlanDraftReviewing(),
		ApprovePlan: m.PlanDraftApprove(), SuggestedBadge: m.PlanDraftSuggested(), DragToReorder: m.PlanDraftDragToReorder(),
		DeleteStep: m.PlanDraftDeleteStep(), StepTitleLabel: m.PlanDraftStepTitleLabel(), InspectStep: m.PlanDraftInspectStep(),
		DoneIn: func(dur string) string { return readMsgs().PlanReportDoneIn(dur) }, ReportSummaryTitle: m.PlanReportTitle(),
		ReportHighlights: m.PlanReportHighlights(), ReportFiles: m.PlanReportFiles(), ReportVerification: m.PlanReportVerification(),
		ReportExpand: m.PlanReportExpand(), ReportCollapse: m.PlanReportCollapse(), OpenFullReport: m.PlanReportOpenFull(),
		ReportCounts: func(done, skipped, failed int) string {
			cur := readMsgs()
			var parts []string
			if done > 0 {
				parts = append(parts, cur.PlanReportDoneCount(done))
			}
			if skipped > 0 {
				parts = append(parts, cur.PlanReportSkippedCount(skipped))
			}
			if failed > 0 {
				parts = append(parts, cur.PlanReportFailedCount(failed))
			}
			return strings.Join(parts, " · ")
		},
	}
}

func buildAgentPlanHooks(sid string, readModel func() (string, string), readReduced func() bool) agentplan.Hooks {
	initReduced := func() bool { return readReduced != nil && ui.Untrack(readReduced) }
	return agentplan.Hooks{
		BrandMark: func(size float32, active func() bool, hovered *ui.Signal[bool]) {
			mid, mname := readModel()
			if active == nil && hovered == nil {
				kit.BuildModelBrandIcon(kit.BrandOfModel(mid, mname), size)
				return
			}
			key := fmt.Sprintf("todo-brand-%s-%.0f", sid, size)
			switch {
			case active != nil && hovered != nil:
				kit.DrawModelBrandMark(key, mid, mname, size, active, hovered, initReduced())
			case active != nil:
				kit.DrawModelBrandMark(key, mid, mname, size, active, false, initReduced())
			default:
				kit.DrawModelBrandMark(key, mid, mname, size, false, hovered, initReduced())
			}
		},
		Chevron: func(open *ui.Signal[bool], size float32, col func() s.Color) {
			kit.DropdownChevron("todo-chevron-"+sid, open, size, col)
		},
		StatusText: func(key string, text func() string, fontSize float32, col func() s.Color) {
			if text != nil {
				anim.PlumeSwapText(key, text, text, fontSize, col, col, false, initReduced())
			}
		},
		ActiveTitle: func(text func() string, fontSize float32, baseCol, litCol func() s.Color) {
			anim.PlumeGlideText(text, fontSize, baseCol, litCol, initReduced())
		},
	}
}

var projectedStepStateMap = [...]agentplan.StepState{
	statewf.ProjectedStepPending: agentplan.StepPending, statewf.ProjectedStepActive: agentplan.StepActive,
	statewf.ProjectedStepPaused: agentplan.StepPaused, statewf.ProjectedStepDone: agentplan.StepDone,
	statewf.ProjectedStepFailed: agentplan.StepFailed, statewf.ProjectedStepSkipped: agentplan.StepSkipped,
}
var projectedPlanStatusMap = [...]agentplan.PlanStatus{
	statewf.ProjectedPlanIdle: agentplan.StatusIdle, statewf.ProjectedPlanRunning: agentplan.StatusRunning,
	statewf.ProjectedPlanPaused: agentplan.StatusPaused, statewf.ProjectedPlanFailed: agentplan.StatusFailed,
	statewf.ProjectedPlanCompleted: agentplan.StatusCompleted, statewf.ProjectedPlanDraft: agentplan.StatusDraft,
}

func buildAgentPlanSnapshot(a *state.App, view *state.SessionView, tl statewf.TodoTimelineSnap, st todoStepState, listMaxH float32, compactHint bool, m locales.Messages) agentplan.Snapshot {
	planKey := planSessionKey(view, "")
	var pendingPayload *statewf.PlanPayload
	if pa := FindPendingPlanForSession(a, planKey); pa != nil {
		pendingPayload = pa.PlanPayload
	}
	canActGlobal := !st.Blocked && (st.Running || st.Failed || !HasBlockingBackgroundWork(a, view.Id))
	var proj statewf.ProjectedPlan
	if up, planSt := statewf.ResolveActivePlanSnapshot(a.AgentRuntime.Workflow.Plans, planKey, pendingPayload); up != nil {
		_, fallbackModel := resolveTodoModelBrand(a, "")
		proj = statewf.ProjectUnifiedPlan(up, planSt, tl, fallbackModel, st.Running, st.Paused, st.Failed, canActGlobal)
		if up.Phase != workflow.PhaseDraft && up.Phase != workflow.PhaseReviewing && len(tl.Items) > 0 && len(proj.Steps) > 0 {
			reconcileCrossTurnPlanProjection(a, view, tl, &proj)
		}
	} else {
		proj = statewf.ProjectLegacyTodos(tl, st.Running, st.Paused, st.Failed, canActGlobal)
	}
	steps := make([]agentplan.Step, 0, len(proj.Steps))
	for _, ps := range proj.Steps {
		steps = append(steps, agentplan.Step{
			ID: ps.ID, Title: ps.Title, ActiveTitle: ps.ActiveTitle, State: projectedStepStateMap[ps.State],
			DurationSec: ps.DurationSec, AddedByAgent: ps.AddedByAgent, Suggested: ps.Suggested,
			Note: ps.Note, Substeps: mapSubstepsForStep(ps.TraceSubs, ps.RawSubs, ps.ID, m),
			Error: ps.Error, HasDetail: ps.HasDetail, CanAct: ps.CanAct,
		})
	}
	return agentplan.Snapshot{
		Goal: proj.Goal, Status: projectedPlanStatusMap[proj.Status], Steps: steps, TotalDoneSec: proj.TotalDoneSec,
		HasHeadAction: proj.HasHeadAction, ActiveStepNum: proj.ActiveStepNum, ListMaxHeight: listMaxH,
		CompactHint: compactHint, ModelName: proj.ModelName, Reviewing: proj.Reviewing,
		SelectedStepID: proj.SelectedStepID, Report: toAgentPlanReport(proj.Report),
	}
}

func toAgentPlanReport(rep *workflow.PlanReport) *agentplan.ReportData {
	if rep == nil {
		return nil
	}
	return &agentplan.ReportData{
		Summary: rep.Summary, Highlights: rep.Highlights, FilesChanged: rep.FilesChanged,
		Verification: rep.Verification, TotalDuration: agentplan.FormatDuration(rep.TotalDurationSec),
		CompletedCount: rep.CompletedCount, SkippedCount: rep.SkippedCount, FailedCount: rep.FailedCount,
	}
}

func mapSubstepsForStep(traceSubs []statewf.TodoSubstepMeta, rawSubs []string, stepID string, m locales.Messages) []agentplan.Substep {
	if len(traceSubs) > 0 {
		subs := make([]agentplan.Substep, 0, len(traceSubs))
		for _, sub := range traceSubs {
			subMeta := ""
			if sub.State != statewf.TodoSubstepRunning && sub.DurationSec > 0 {
				subMeta = agentplan.FormatDuration(sub.DurationSec)
			}
			subs = append(subs, agentplan.Substep{
				ID: sub.ID, Kind: mapSubstepKind(sub.Kind), Text: localizeSubstepText(sub, m),
				State: mapSubstepState(sub.State), Meta: subMeta,
			})
		}
		return subs
	}
	if len(rawSubs) == 0 {
		return nil
	}
	subs := make([]agentplan.Substep, 0, len(rawSubs))
	for idx, raw := range rawSubs {
		if txt := strings.TrimSpace(raw); txt != "" {
			subs = append(subs, agentplan.Substep{ID: fmt.Sprintf("lit-%s-%d", stepID, idx), Kind: mapSubstepKind(statewf.InferSubstepKindFromText(txt)), Text: txt, State: agentplan.SubstepDone})
		}
	}
	return subs
}

var substepKindTable = map[string]agentplan.SubstepKind{
	"read": agentplan.SubstepRead, "create": agentplan.SubstepCreate, "edit": agentplan.SubstepEdit,
	"search": agentplan.SubstepSearch, "run": agentplan.SubstepRun, "test": agentplan.SubstepTest,
	"agent": agentplan.SubstepAgent, "web": agentplan.SubstepWeb,
}

func reconcileCrossTurnPlanProjection(a *state.App, view *state.SessionView, tl statewf.TodoTimelineSnap, proj *statewf.ProjectedPlan) {
	allAdded := true
	for _, ps := range proj.Steps {
		if !ps.AddedByAgent {
			allAdded = false
			break
		}
	}
	if _, reset := buildTodoTimelineSnapEx(a, view, tl.Signature); !allAdded && !(reset && len(proj.Steps) == len(tl.Items)) {
		return
	}
	if strings.TrimSpace(tl.PlanTitle) != "" {
		proj.Goal = tl.PlanTitle
	}
	for i := range proj.Steps {
		proj.Steps[i].AddedByAgent = tl.StepMeta[proj.Steps[i].ID].AddedByAgent
	}
}
func mapSubstepKind(kind string) agentplan.SubstepKind {
	if k, ok := substepKindTable[kind]; ok {
		return k
	}
	return agentplan.SubstepOther
}
func mapSubstepState(st statewf.TodoSubstepState) agentplan.SubstepState {
	if st == statewf.TodoSubstepRunning {
		return agentplan.SubstepRunning
	}
	if st == statewf.TodoSubstepFailed {
		return agentplan.SubstepFailed
	}
	return agentplan.SubstepDone
}
func localizeSubstepText(sub statewf.TodoSubstepMeta, m locales.Messages) string {
	if sub.Literal != "" {
		return sub.Literal
	}
	tgt := strings.TrimSpace(sub.Target)
	if statewf.HasSubstepVerbPrefix(sub.Kind, tgt) {
		return tgt
	}
	if sub.Kind == "agent" && tgt == "" {
		return m.TodoSubstepAgentDefault()
	}
	fns := map[string]func(string) string{
		"agent": m.TodoSubstepAgent, "test": m.TodoSubstepTest, "web": m.TodoSubstepWeb,
		"read": m.TodoSubstepRead, "create": m.TodoSubstepCreate, "edit": m.TodoSubstepEdit,
		"search": m.TodoSubstepSearch, "run": m.TodoSubstepRun,
	}
	if fn := fns[sub.Kind]; fn != nil {
		return fn(tgt)
	}
	return tgt
}
func buildSubstepFromToolCall(tc *state.ToolCallEntry, fallbackID string) (statewf.TodoSubstepMeta, bool) {
	if tc == nil {
		return statewf.TodoSubstepMeta{}, false
	}
	pa, id, durSec := tc.EnsureParsedArgs(), strings.TrimSpace(tc.Id), 0
	if id == "" {
		id = fallbackID
	}
	if tc.DurationMs >= 1000 {
		durSec = int(tc.DurationMs / 1000)
	} else if !tc.StartedAt.IsZero() && !tc.FinishedAt.IsZero() && tc.FinishedAt.After(tc.StartedAt) {
		durSec = int(tc.FinishedAt.Sub(tc.StartedAt).Seconds())
	}
	return statewf.BuildSubstepFromToolInput(statewf.TodoToolInputSnapshot{
		ID: id, Name: tc.Name, Summary: tc.Summary, Description: pa.Description, Path: pa.Path, StreamedPath: tc.StreamedPath,
		Command: pa.Command, BashSummary: pa.BashSummary, Pattern: pa.Pattern, Query: pa.Query, URL: pa.URL,
		Input: pa.Effective, PartialInput: tc.PartialInput, Done: tc.Done, Failed: tc.IsRealFailure(), DurationSec: durSec,
	})
}
func resolveTodoPlanTitle(a *state.App, view *state.SessionView, approvedTitle string, firstTodoMsgIdx int) string {
	if approvedTitle != "" {
		return statewf.TrimTodoLine(approvedTitle, todoMaxGoalRunes)
	}
	limit := len(view.Messages)
	if firstTodoMsgIdx >= 0 && firstTodoMsgIdx < limit {
		limit = firstTodoMsgIdx
	}
	for i := limit - 1; i >= 0; i-- {
		if m := view.Messages[i]; m != nil && m.Mine && !m.Steered {
			if txt := statewf.TodoFirstNonEmptyLine(m.Text); txt != "" {
				return statewf.TrimTodoLine(txt, todoMaxGoalRunes)
			}
		}
	}
	if a != nil && view.Id != "" {
		for _, sess := range a.Sessions {
			if sess.ID == view.Id {
				return statewf.TrimTodoLine(sess.Title, todoMaxGoalRunes)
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

// isPlanDraftPhase 报告当前会话计划是否处于需要用户审核编辑的 Draft/Reviewing 态（仅该态默认展开）。
func isPlanDraftPhase(a *state.App, view *state.SessionView, planKey string) bool {
	if a == nil {
		return false
	}
	var pendingPayload *statewf.PlanPayload
	if pa := FindPendingPlanForSession(a, planKey); pa != nil {
		pendingPayload = pa.PlanPayload
	}
	up, _ := statewf.ResolveActivePlanSnapshot(a.AgentRuntime.Workflow.Plans, planKey, pendingPayload)
	return up != nil && (up.Phase == workflow.PhaseDraft || up.Phase == workflow.PhaseReviewing)
}

// TodoPlacement 枚举旧待办清单卡的唯一合法落位，架构层保证同屏严格互斥（至多显示 1 张）。
type TodoPlacement uint8

const (
	TodoPlacementNone TodoPlacement = iota
	TodoPlacementTranscript
	TodoPlacementDocked
	TodoPlacementFloating
	TodoPlacementInline
)

// ResolveTodoPlacement 按偏好设置、环境停靠态与实时主列宽唯一判定待办卡归属位。
func ResolveTodoPlacement(a *state.App, envDocked bool, colWidth float32) TodoPlacement {
	switch {
	case a == nil:
		return TodoPlacementNone
	case a.Prefs.TodoInTranscript():
		return TodoPlacementTranscript
	case envDocked:
		return TodoPlacementDocked
	case colWidth >= TodoFloatMinColumnWidth:
		return TodoPlacementFloating
	case colWidth > 0:
		return TodoPlacementInline
	}
	return TodoPlacementNone
}
