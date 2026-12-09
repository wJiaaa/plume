// todo_card_mark.go 负责待办清单的步骤状态判定、合成续跑与跳过提示词、标题/模型解析及 agentplan 数据与钩子装配。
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

const (
	// 发给模型的合成续跑与跳过提示词（对齐 Electron todo 插件 + Arc Agent Plan 内联 Skip 协议）。
	todoRetryStepPrompt      = "重试刚才失败的那一步。"
	todoSkipStepPrompt       = "跳过刚才失败的那一步，在待办清单里将其标记为 skipped，然后继续执行下一步。"
	todoCarryOnPausedPrompt  = "继续，从暂停的地方接着做。"
	todoCarryOnStoppedPrompt = "继续，从中断的地方接着做。"
	todoCarryOnFinishPrompt  = "继续，把清单里没做完的做完。"
)

// todoStepState 刻画进行中待办项所处的真实轮次状态：
// 仅用户主动按停算 Paused；安全策略拦截算 Blocked；其余未运行且未出错态为 Idle。
type todoStepState struct {
	Running    bool
	Paused     bool
	Failed     bool
	Idle       bool
	Blocked    bool
	StopReason session.TurnStopReason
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
	return todoStepState{
		Running:    running,
		Paused:     paused,
		Failed:     failed,
		Idle:       !running && !paused && !failed,
		Blocked:    blocked,
		StopReason: stopReason,
	}
}

// resolveTodoCarryOnPrompt 按上一轮停止原因选择发给模型的合成续跑话术。
func resolveTodoCarryOnPrompt(st todoStepState, unfinished int) string {
	if st.Failed {
		return todoRetryStepPrompt
	}
	switch st.StopReason {
	case session.StopReasonAborted:
		return todoCarryOnPausedPrompt
	case session.StopReasonError, session.StopReasonInterrupted, session.StopReasonMaxTurns, session.StopReasonStalled:
		return todoCarryOnStoppedPrompt
	default:
		if unfinished > 0 {
			return todoCarryOnFinishPrompt
		}
		return todoCarryOnPausedPrompt
	}
}

func triggerTodoPause(a *state.App, h *Host, sessionID string) {
	host := h.orEmpty()
	if sessionID != "" && host.StopSession != nil {
		host.StopSession(sessionID)
	} else if host.StopCurrent != nil {
		host.StopCurrent()
	}
	_ = a
}

func triggerTodoCarryOn(a *state.App, h *Host, sessionID string, st todoStepState, unfinished int, customPrompt string) {
	host := h.orEmpty()
	prompt := customPrompt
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
	prompt := todoSkipStepPrompt
	if id := strings.TrimSpace(stepID); id != "" {
		prompt = fmt.Sprintf("跳过失败的步骤（id=%s），在待办清单里将其标记为 skipped，然后继续执行下一步。", id)
	}
	triggerTodoCarryOn(a, h, sessionID, todoStepState{}, 1, prompt)
}

func buildAgentPlanLabels(readMsgs func() locales.Messages) agentplan.Labels {
	m := ui.Untrack(readMsgs)
	return agentplan.Labels{
		PlanTitle:        m.TodoPlanTitle(),
		StepCount:        func(n int) string { return readMsgs().TodoStepCount(n) },
		ProgressCount:    func(done, total int) string { return readMsgs().TodoProgressOf(done, total) },
		AddedByAgent:     m.TodoAddedByAgent(),
		FailedBadge:      m.TodoFailed(),
		SkippedBadge:     m.TodoSkipped(),
		Retry:            m.TodoRetry(),
		RetryTip:         m.TodoRetryStep(),
		Skip:             m.TodoSkip(),
		Pause:            m.TodoPause(),
		Resume:           m.TodoResume(),
		RunningStep:      func(step int) string { return readMsgs().TodoRunningStep(step) },
		PausedAtStep:     func(step int) string { return readMsgs().TodoPausedStep(step) },
		FailedAtStep:     func(step int) string { return readMsgs().TodoFailedStep(step) },
		StalledAtStep:    func(step int) string { return readMsgs().TodoStalledStep(step) },
		NotStarted:       m.TodoNotStarted(),
		CompletedSummary: func(dur string) string { return readMsgs().TodoCompletedWithDuration(dur) },
		CompletedPlain:   m.TodoCompletedPlain(),
		PendingCount:     func(n int) string { return readMsgs().TodoPendingCount(n) },
		SubstepCount:     func(n int) string { return readMsgs().TodoSubstepCount(n) },
		SubstepShowAll:   func(n int) string { return readMsgs().TodoSubstepShowAll(n) },
		SubstepShowLess:  m.TodoSubstepShowLess(),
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
			if text == nil {
				return
			}
			anim.PlumeSwapText(key, text, text, fontSize, col, col, false, initReduced())
		},
		ActiveTitle: func(text func() string, fontSize float32, baseCol, litCol func() s.Color) {
			anim.PlumeGlideText(text, fontSize, baseCol, litCol, initReduced())
		},
	}
}

func buildAgentPlanSnapshot(a *state.App, view *state.SessionView, tl statewf.TodoTimelineSnap, st todoStepState, listMaxH float32, compactHint bool, m locales.Messages) agentplan.Snapshot {
	steps := make([]agentplan.Step, 0, len(tl.Items))
	hasActive, activeStepNum, allSettled := false, 0, len(tl.Items) > 0
	canActGlobal := !st.Blocked && (st.Running || st.Failed || !HasBlockingBackgroundWork(a, view.Id))

	for i, it := range tl.Items {
		meta := tl.StepMeta[it.ID]
		stepState := mapTodoItemState(it.Status, st)
		if it.Status == workflow.TodoInProgress {
			allSettled, hasActive = false, true
			if activeStepNum == 0 {
				activeStepNum = i + 1
			}
		} else if it.Status == workflow.TodoPending {
			allSettled = false
		}
		var subs []agentplan.Substep
		if len(meta.Substeps) > 0 {
			subs = make([]agentplan.Substep, 0, len(meta.Substeps))
			for _, sub := range meta.Substeps {
				subMeta := ""
				if sub.State != statewf.TodoSubstepRunning && sub.DurationSec > 0 {
					subMeta = agentplan.FormatDuration(sub.DurationSec)
				}
				subs = append(subs, agentplan.Substep{
					ID:    sub.ID,
					Kind:  mapSubstepKind(sub.Kind),
					Text:  localizeSubstepText(sub, m),
					State: mapSubstepState(sub.State),
					Meta:  subMeta,
				})
			}
		}
		errTxt := ""
		if stepState == agentplan.StepFailed {
			errTxt = meta.Error
		}
		steps = append(steps, agentplan.Step{
			ID: it.ID, Title: it.Content, ActiveTitle: it.ActiveForm,
			State: stepState, DurationSec: meta.DurationSec, AddedByAgent: meta.AddedByAgent,
			Note: meta.Note, Substeps: subs, Error: errTxt,
			CanAct: it.Status == workflow.TodoInProgress && canActGlobal,
		})
	}

	planStatus := agentplan.StatusIdle
	switch {
	case allSettled:
		planStatus = agentplan.StatusCompleted
	case hasActive && st.Failed:
		planStatus = agentplan.StatusFailed
	case hasActive && st.Running:
		planStatus = agentplan.StatusRunning
	case hasActive && st.Paused:
		planStatus = agentplan.StatusPaused
	}
	return agentplan.Snapshot{
		Goal: tl.PlanTitle, Status: planStatus, Steps: steps,
		TotalDoneSec: tl.TotalDoneSec, HasHeadAction: hasActive && canActGlobal,
		ActiveStepNum: activeStepNum, ListMaxHeight: listMaxH, CompactHint: compactHint,
	}
}

func mapTodoItemState(status workflow.TodoStatus, st todoStepState) agentplan.StepState {
	switch status {
	case workflow.TodoCompleted:
		return agentplan.StepDone
	case workflow.TodoSkipped:
		return agentplan.StepSkipped
	case workflow.TodoInProgress:
		switch {
		case st.Failed:
			return agentplan.StepFailed
		case st.Running:
			return agentplan.StepActive
		default:
			return agentplan.StepPaused
		}
	default:
		return agentplan.StepPending
	}
}

var substepKindTable = map[string]agentplan.SubstepKind{
	"read": agentplan.SubstepRead, "create": agentplan.SubstepCreate, "edit": agentplan.SubstepEdit,
	"search": agentplan.SubstepSearch, "run": agentplan.SubstepRun, "test": agentplan.SubstepTest,
	"agent": agentplan.SubstepAgent, "web": agentplan.SubstepWeb,
}

func mapSubstepKind(kind string) agentplan.SubstepKind {
	if k, ok := substepKindTable[kind]; ok {
		return k
	}
	return agentplan.SubstepOther
}

func mapSubstepState(st statewf.TodoSubstepState) agentplan.SubstepState {
	switch st {
	case statewf.TodoSubstepRunning:
		return agentplan.SubstepRunning
	case statewf.TodoSubstepFailed:
		return agentplan.SubstepFailed
	default:
		return agentplan.SubstepDone
	}
}

func localizeSubstepText(sub statewf.TodoSubstepMeta, m locales.Messages) string {
	if sub.Literal != "" {
		return sub.Literal
	}
	tgt := strings.TrimSpace(sub.Target)
	if statewf.HasSubstepVerbPrefix(sub.Kind, tgt) {
		return tgt
	}
	switch sub.Kind {
	case "agent":
		if tgt == "" {
			return m.TodoSubstepAgentDefault()
		}
		return m.TodoSubstepAgent(tgt)
	case "test":
		return m.TodoSubstepTest(tgt)
	case "web":
		return m.TodoSubstepWeb(tgt)
	case "read":
		return m.TodoSubstepRead(tgt)
	case "create":
		return m.TodoSubstepCreate(tgt)
	case "edit":
		return m.TodoSubstepEdit(tgt)
	case "search":
		return m.TodoSubstepSearch(tgt)
	case "run":
		return m.TodoSubstepRun(tgt)
	default:
		return tgt
	}
}

func buildSubstepFromToolCall(tc *state.ToolCallEntry, fallbackID string) (statewf.TodoSubstepMeta, bool) {
	if tc == nil {
		return statewf.TodoSubstepMeta{}, false
	}
	pa := tc.EnsureParsedArgs()
	id := strings.TrimSpace(tc.Id)
	if id == "" {
		id = fallbackID
	}
	durSec := 0
	if tc.DurationMs >= 1000 {
		durSec = int(tc.DurationMs / 1000)
	} else if !tc.StartedAt.IsZero() && !tc.FinishedAt.IsZero() && tc.FinishedAt.After(tc.StartedAt) {
		durSec = int(tc.FinishedAt.Sub(tc.StartedAt).Seconds())
	}
	return statewf.BuildSubstepFromToolInput(statewf.TodoToolInputSnapshot{
		ID: id, Name: tc.Name, Summary: tc.Summary, Description: pa.Description,
		Path: pa.Path, StreamedPath: tc.StreamedPath, Command: pa.Command, BashSummary: pa.BashSummary,
		Pattern: pa.Pattern, Query: pa.Query, URL: pa.URL, Input: pa.Effective,
		PartialInput: tc.PartialInput, Done: tc.Done, Failed: tc.IsRealFailure(), DurationSec: durSec,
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
