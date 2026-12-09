// todo_card_mark.go 负责待办清单的步骤状态判定、合成续跑与跳过提示词、四落位几何计算及 agentplan 数据/钩子装配。
package cards

import (
	"fmt"
	"path/filepath"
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

func buildAgentPlanSnapshot(
	a *state.App,
	view *state.SessionView,
	tl statewf.TodoTimelineSnap,
	st todoStepState,
	listMaxH float32,
	compactHint bool,
	m locales.Messages,
) agentplan.Snapshot {
	steps := make([]agentplan.Step, 0, len(tl.Items))
	hasActive := false
	activeStepNum := 0
	allSettled := len(tl.Items) > 0
	canActGlobal := !st.Blocked && (st.Running || st.Failed || !HasBlockingBackgroundWork(a, view.Id))

	for i, it := range tl.Items {
		meta := tl.StepMeta[it.ID]
		stepState := agentplan.StepPending
		switch it.Status {
		case workflow.TodoCompleted:
			stepState = agentplan.StepDone
		case workflow.TodoSkipped:
			stepState = agentplan.StepSkipped
		case workflow.TodoInProgress:
			allSettled = false
			hasActive = true
			if activeStepNum == 0 {
				activeStepNum = i + 1
			}
			switch {
			case st.Failed:
				stepState = agentplan.StepFailed
			case st.Running:
				stepState = agentplan.StepActive
			default:
				stepState = agentplan.StepPaused
			}
		default:
			allSettled = false
		}
		var subs []agentplan.Substep
		if len(meta.Substeps) > 0 {
			subs = make([]agentplan.Substep, 0, len(meta.Substeps))
			for _, sub := range meta.Substeps {
				subs = append(subs, agentplan.Substep{
					Kind: mapSubstepKind(sub.Kind),
					Text: localizeSubstepText(sub, m),
				})
			}
		}
		errTxt := ""
		if stepState == agentplan.StepFailed {
			errTxt = meta.Error
		}
		steps = append(steps, agentplan.Step{
			ID:           it.ID,
			Title:        it.Content,
			ActiveTitle:  it.ActiveForm,
			State:        stepState,
			DurationSec:  meta.DurationSec,
			AddedByAgent: meta.AddedByAgent,
			Note:         meta.Note,
			Substeps:     subs,
			Error:        errTxt,
			CanAct:       it.Status == workflow.TodoInProgress && canActGlobal,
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
	default:
		planStatus = agentplan.StatusIdle
	}

	return agentplan.Snapshot{
		Goal:          tl.PlanTitle,
		Status:        planStatus,
		Steps:         steps,
		TotalDoneSec:  tl.TotalDoneSec,
		HasHeadAction: hasActive && canActGlobal,
		ActiveStepNum: activeStepNum,
		ListMaxHeight: listMaxH,
		CompactHint:   compactHint,
	}
}

func mapSubstepKind(kind string) agentplan.SubstepKind {
	switch kind {
	case "read":
		return agentplan.SubstepRead
	case "create":
		return agentplan.SubstepCreate
	case "edit":
		return agentplan.SubstepEdit
	case "search":
		return agentplan.SubstepSearch
	case "run":
		return agentplan.SubstepRun
	default:
		return agentplan.SubstepOther
	}
}

func localizeSubstepText(sub statewf.TodoSubstepMeta, m locales.Messages) string {
	if sub.Literal != "" {
		return sub.Literal
	}
	switch sub.Kind {
	case "read":
		return m.TodoSubstepRead(sub.Target)
	case "create":
		return m.TodoSubstepCreate(sub.Target)
	case "edit":
		return m.TodoSubstepEdit(sub.Target)
	case "search":
		return m.TodoSubstepSearch(sub.Target)
	case "run":
		return m.TodoSubstepRun(sub.Target)
	default:
		return sub.Target
	}
}

func buildSubstepFromToolCall(tc *state.ToolCallEntry) (statewf.TodoSubstepMeta, bool) {
	pa := tc.EnsureParsedArgs()
	baseTarget := func(p string) string {
		if p = strings.TrimSpace(p); p == "" {
			return ""
		}
		return trimTodoLine(filepath.Base(p), todoMaxTargetRunes)
	}
	switch tc.Name {
	case "read":
		if tgt := baseTarget(pa.Path); tgt != "" {
			return statewf.TodoSubstepMeta{Kind: "read", Target: tgt}, true
		}
	case "write":
		if tgt := baseTarget(pa.Path); tgt != "" {
			return statewf.TodoSubstepMeta{Kind: "create", Target: tgt}, true
		}
	case "edit":
		if tgt := baseTarget(pa.Path); tgt != "" {
			return statewf.TodoSubstepMeta{Kind: "edit", Target: tgt}, true
		}
	case "glob", "grep", "web_search", "recall", "symbol", "ls":
		if tgt := firstNonBlank(pa.Pattern, pa.Query, baseTarget(pa.Path)); tgt != "" {
			return statewf.TodoSubstepMeta{Kind: "search", Target: trimTodoLine(tgt, todoMaxTargetRunes)}, true
		}
	case "bash":
		if tgt := firstNonBlank(pa.Description, pa.BashSummary, todoFirstNonEmptyLine(pa.Command)); tgt != "" {
			return statewf.TodoSubstepMeta{Kind: "run", Target: trimTodoLine(tgt, todoMaxTargetRunes)}, true
		}
	}
	if sum := strings.TrimSpace(tc.Summary); sum != "" {
		return statewf.TodoSubstepMeta{Kind: inferSubstepKindFromText(sum), Literal: trimTodoLine(sum, todoMaxTargetRunes)}, true
	}
	return statewf.TodoSubstepMeta{}, false
}

func inferSubstepKindFromText(text string) string {
	low := strings.ToLower(text)
	switch {
	case strings.Contains(low, "create") || strings.Contains(text, "创建") || strings.Contains(text, "新建"):
		return "create"
	case strings.Contains(low, "edit") || strings.Contains(low, "update") || strings.Contains(text, "编辑") || strings.Contains(text, "修改"):
		return "edit"
	case strings.Contains(low, "read") || strings.Contains(text, "读取"):
		return "read"
	case strings.Contains(low, "search") || strings.Contains(low, "grep") || strings.Contains(low, "find") || strings.Contains(text, "搜索") || strings.Contains(text, "查找"):
		return "search"
	case strings.Contains(low, "ran") || strings.Contains(low, "run") || strings.Contains(low, "test") || strings.Contains(text, "运行") || strings.Contains(text, "测试"):
		return "run"
	default:
		return "other"
	}
}

func firstNonBlank(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func todoFirstNonEmptyLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

func trimTodoLine(text string, maxRunes int) string {
	r := []rune(strings.TrimSpace(text))
	if maxRunes > 0 && len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return string(r)
}
