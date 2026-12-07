// chat_running_view.go 渲染对话底部的实时思考球与流式运行状态指示行。
package running

import (
	"fmt"
	"math"
	"plume/internal/app/state/kit"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state/anim"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"

	"plume/internal/app/state"
)

// buildRunningIndicator 对齐旧 Plume RunningRow.tsx + RunningIndicator.tsx：
// - 等审批时切为 6 段虚线环 +「等待你的确认」；
// - 正在流式输出正文时占 24px 透明槽不晃动，断流满 2 秒重新浮现；
// - 思考与流式工具参数均驱动进展、心电图、估算 token 与速率，不再满 15s 误报静候回音；
// - 9 情绪 ThinkingOrb + SwapText(650ms 防闪) + CountUp 缓走。
func (a *view) buildRunningIndicatorFor(c *ui.Context, view *state.SessionView, cp *state.ChatPane, turnMsgs []*state.ChatMessage, m *state.ChatMessage, p theme.Palette) {
	msgs := locales.In(c.Locale())
	reduced := a.ReduceMotion(c)
	sid := a.CurrentID
	if cp != nil {
		sid = cp.SessionID
	}
	if view != nil && view.Id != "" {
		sid = view.Id
	}
	if reqKind, customWait := chattools.ActiveHumanRequestWaitingForSession(a.App, sid); reqKind != "" {
		waitText := customWait
		if waitText == "" {
			waitText = msgs.ChatWaitingApproval()
			if reqKind == statewf.RequestKindQuestion {
				waitText = msgs.ChatWaitingAnswer()
			} else if reqKind == statewf.RequestKindPlan {
				waitText = msgs.ChatWaitingPlan()
			}
		}
		ui.Row(paneKey(cp, c, "run-waiting-approval")).Height(28).Gap(8).AlignItems(ui.Center).Children(func() {
			anim.DrawStatusSpinner(c, 14, p.InkMuted, reduced)
			ui.Text(c, waitText).FontSize(13).TextColor(p.InkMuted).SingleLine()
		})
		return
	}

	now := c.Now()
	turnKey := m.Id
	if len(turnMsgs) > 0 && turnMsgs[0] != nil {
		turnKey = turnMsgs[0].Id
	}
	var fallbackRun state.TurnRunMetrics
	run := &fallbackRun
	if view != nil {
		run = &view.TurnRun
	}
	if !m.Done {
		observeTurnProgress(run, turnMsgs, m, now)
	}

	// 只收集本轮已开跑且未完成的调用（参数还在写、排着队、等批准的不算，对齐 RunningIndicator runningCalls）。
	activeCalls := TurnRunningCalls(turnMsgs)
	toolsBusy := len(activeCalls) > 0
	retrying := m.Retry != nil

	answering := RunningRowShouldHide(turnMsgs, m)
	_, _, draftChars := replyActiveBytesAndChars(m)
	hasDraft := draftChars > 0
	proseQuiet := time.Duration(0)
	if !run.ProseAt.IsZero() {
		proseQuiet = max(now.Sub(run.ProseAt), 0)
	}
	proseStalled := !m.Done && answering && proseQuiet >= runningRowStall
	if m.Done || (answering && !proseStalled && !toolsBusy) {
		if !m.Done {
			c.After(runningRowStall - proseQuiet)
		}
		ui.Box(paneKey(cp, c, fmt.Sprintf("run-slot-%d", turnKey))).Height(28)
		return
	}

	quietFor := time.Duration(0)
	if !run.ProgressAt.IsZero() {
		quietFor = max(now.Sub(run.ProgressAt), 0)
	}
	turnStart := run.StartedAt
	if turnStart.IsZero() {
		turnStart = now
	}
	elapsed := max(now.Sub(turnStart), 0)
	awaiting := !hasDraft

	latestCall := latestTurnCall(turnMsgs, view)
	freshTool := latestCall.ok && (latestCall.running || (!latestCall.finishedAt.IsZero() && max(now.Sub(latestCall.finishedAt), 0) < runningToolHold))
	// 对齐 RunningIndicator Stage：刚跑完的工具在还没开口的 2 秒缓冲期内照旧算 tool 阶段，托住 tok/s 不闪收。
	inToolStage := !retrying && (toolsBusy || (freshTool && awaiting))
	streamStalled := !retrying && !inToolStage && !awaiting && quietFor >= runningStreamStall
	streaming := !retrying && !inToolStage && !awaiting && !streamStalled

	wake := nextRunningWake(elapsed, quietFor, awaiting)
	if freshTool && !latestCall.running && !latestCall.finishedAt.IsZero() {
		if rem := runningToolHold - max(now.Sub(latestCall.finishedAt), 0); rem > 0 && rem < wake {
			wake = rem
		}
	}
	c.After(wake)

	writing := !m.Done && len(m.ToolCalls) == 0 && strings.TrimSpace(m.Text) != ""
	toolHintName, toolHintSummary := "", ""
	if freshTool {
		toolHintName, toolHintSummary = latestCall.name, latestCall.summary
	}
	mood := RunningMood(toolHintName, toolHintSummary, retrying, writing)
	idlePhrase := runningPhraseForMood(mood, elapsed)
	factKey, factText := "idle", ""
	if !retrying && toolsBusy {
		factText = chattools.DescribeRunningCallsFor(msgs, activeCalls, a.SessionCWD(sid))
		if len(activeCalls) == 1 && activeCalls[0].Id != "" {
			factKey = activeCalls[0].Id
		} else if len(activeCalls) > 1 {
			factKey = "parallel"
		} else {
			factKey = "tool:" + factText
		}
	}

	tokens := turnOutputTokens(turnMsgs, m, draftChars)
	var statusText string
	var statusWarn bool
	if !retrying && !inToolStage {
		statusText, statusWarn = runningStageStatusFor(msgs, awaiting, quietFor)
	}

	readoutText := func(text string) func() {
		return func() {
			ui.Text(c, text).FontSize(13).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
		}
	}

	// 按回合首条消息建 key：跨多步工具调用不卸载重挂，思考球、650ms 保持与读数缓走全程连贯。
	row := ui.Row(paneKey(cp, c, fmt.Sprintf("run-%d", turnKey))).Height(28).AlignItems(ui.Center).Clip()
	anim.AnimateArrivalFade(c, row, motion.DurationSmall, motion.EaseOut, reduced)

	// 对齐原版 RunningIndicator useRunningFact：工具短语至少保持 650ms，快工具结束时不闪回闲话。
	said := ui.Local(row, "run-fact-texts", func() map[string]string { return map[string]string{} })
	heldFactKey := anim.PlumeHeldKey(c, row, "run-fact-key", factKey, 650*time.Millisecond, reduced)
	if factKey != "idle" && factText != "" {
		(*said)[factKey] = factText
	}
	for k := range *said {
		if k != heldFactKey && k != factKey {
			delete(*said, k)
		}
	}
	shownPhrase := ""
	phraseKey := ""
	if !retrying {
		if heldFactKey != "idle" {
			if heldText := (*said)[heldFactKey]; heldText != "" {
				shownPhrase, phraseKey = heldText, heldFactKey
			}
		}
		if shownPhrase == "" {
			shownPhrase, phraseKey = idlePhrase, "mood:"+idlePhrase
		}
	}
	shownTokens := tokens
	if tokens > 0 {
		shownTokens = max(1, int(math.Round(float64(anim.PlumeCountUp(c, row, "run-tokens", float32(tokens), 520*time.Millisecond, false, reduced)))))
	}
	shownRate := run.LiveRate
	if (streaming || inToolStage) && run.LiveRate >= 0.05 {
		shownRate = float64(anim.PlumeCountUp(c, row, "run-rate", float32(run.LiveRate), 240*time.Millisecond, true, reduced))
	}

	statusKey := "stalled"
	if awaiting {
		statusKey = "silent"
	}
	// 行尾那句状态收起的那一阵留着最后一句，有东西可演（对齐 StageStatus）。
	lastStatus := ui.Local(row, "run-last-status", func() runningStatus { return runningStatus{} })
	if statusText != "" {
		*lastStatus = runningStatus{key: statusKey, text: statusText, warn: statusWarn}
	}
	shownStatus := *lastStatus
	sep := anim.PlumeReadoutSeparator(c, p)

	modelID, modelName := a.ResolveMessageModel(cp, view, append(turnMsgs, m)...)
	row.Children(func() {
		kit.DrawModelBrandMark(c, paneScopedKey(cp, fmt.Sprintf("run-brand-%d", turnKey)), modelID, modelName, 20, true, row.Hovered(), p, reduced)
		if shownPhrase != "" {
			// 对齐 Arc AI Chat：运行/思考状态统一启用 1.8s 轻盈流光扫过。
			ui.Box(c).Width(6).Shrink(0)
			anim.PlumeSwapText(c, paneScopedKey(cp, fmt.Sprintf("run-swap-%d", turnKey)), phraseKey, shownPhrase, 13, p.InkFaint, p.Ink, p.Shell, true, reduced)
		}
		anim.PlumeReadout(c, p, paneScopedKey(cp, "run-elapsed"), true, shownPhrase != "", sep, reduced, readoutText(kit.FormatElapsed(elapsed)))
		anim.PlumeReadout(c, p, paneScopedKey(cp, "run-tokens"), shownTokens > 0, true, sep, reduced, readoutText("↓ "+kit.FormatTokens(shownTokens)+" tokens"))
		anim.PlumeReadout(c, p, paneScopedKey(cp, "run-rate"), (streaming || inToolStage) && shownRate >= 0.05, true, sep, reduced, readoutText(fmt.Sprintf("%.1f tok/s", shownRate)))
		anim.PlumeReadout(c, p, paneScopedKey(cp, "run-trace"), streaming && run.SeenProgress && len(run.Arrivals) > 0, true, sep, reduced, func() {
			anim.DrawStreamTrace(c, run.Arrivals, p.Accent, reduced)
		})
		anim.PlumeReadout(c, p, paneScopedKey(cp, "run-stage"), statusText != "", true, sep, reduced, func() {
			if shownStatus.text == "" {
				return
			}
			baseCol, litCol := p.InkFaint, p.InkMuted
			if shownStatus.warn {
				baseCol = p.Warning
				litCol = p.Warning.Mix(p.Ink, 0.45)
			}
			// 换了一种状态才滚；停住时秒数在走只缓宽度（对齐 RollWords rollKey）。
			anim.PlumeRollText(c, paneScopedKey(cp, fmt.Sprintf("run-stage-%d", turnKey)), shownStatus.key, shownStatus.text, 13, baseCol, litCol, p.Shell, true, reduced)
		})
	})
}

// runningStatus 是运行行行尾那句状态：key 换了才算换了一句。
type runningStatus struct {
	key  string
	text string
	warn bool
}

// turnRunningCalls 返回本轮已开跑且未完成的调用，按开跑先后排序（对齐 RunningIndicator runningCalls）。
// 参数还在写、排着队或等批准（startedAt 为零）的不算。
func TurnRunningCalls(turnMsgs []*state.ChatMessage) []*state.ToolCallEntry {
	var running []*state.ToolCallEntry
	for _, tm := range turnMsgs {
		for _, tc := range tm.ToolCalls {
			if !tc.Done && !tc.StartedAt.IsZero() {
				running = append(running, tc)
			}
		}
	}
	slices.SortStableFunc(running, func(a, b *state.ToolCallEntry) int {
		return a.StartedAt.Compare(b.StartedAt)
	})
	return running
}

// latestTurnCall 返回本轮最新开跑的调用，无运行中调用时返回最近完成的调用（对齐 RunningIndicator latestCall）。
func latestTurnCall(turnMsgs []*state.ChatMessage, view *state.SessionView) latestCallInfo {
	var runningTC *state.ToolCallEntry
	var doneTC *state.ToolCallEntry
	hasTurnTool := false
	for _, tm := range turnMsgs {
		for _, tc := range tm.ToolCalls {
			hasTurnTool = true
			if !tc.Done {
				if !tc.StartedAt.IsZero() && (runningTC == nil || tc.StartedAt.After(runningTC.StartedAt)) {
					runningTC = tc
				}
				continue
			}
			if !tc.FinishedAt.IsZero() && (doneTC == nil || tc.FinishedAt.After(doneTC.FinishedAt)) {
				doneTC = tc
			}
		}
	}
	if runningTC != nil {
		return latestCallInfo{
			name:    runningTC.Name,
			summary: chattools.SummarizeToolInput(runningTC.Name, runningTC.EffectiveInput()),
			running: true,
			ok:      true,
		}
	}
	if doneTC != nil {
		return latestCallInfo{
			name:       doneTC.Name,
			summary:    chattools.SummarizeToolInput(doneTC.Name, doneTC.EffectiveInput()),
			finishedAt: doneTC.FinishedAt,
			ok:         true,
		}
	}
	if hasTurnTool && view != nil && !view.LastToolFinishedAt.IsZero() {
		return latestCallInfo{
			name:       view.LastToolName,
			summary:    view.LastToolSummary,
			finishedAt: view.LastToolFinishedAt,
			ok:         true,
		}
	}
	return latestCallInfo{}
}

// runningRowShouldHide 判断当前步正文是否应让运行行隐去（对齐 running-line.ts looksLikeAnswer || leadsTheTurn）：
// 首次调工具前开口，或本步正文已含换行/超过 150 字时隐去；工具间穿插短旁白时保持运行行可见。
func RunningRowShouldHide(turnMsgs []*state.ChatMessage, m *state.ChatMessage) bool {
	if m == nil || m.Done || len(m.ToolCalls) > 0 {
		return false
	}
	trimmed := strings.TrimSpace(m.Text)
	if trimmed == "" {
		return false
	}
	if strings.Contains(trimmed, "\n") || utf8.RuneCountInString(trimmed) > runningAnswerChars {
		return true
	}
	for _, tm := range turnMsgs {
		if len(tm.ToolCalls) > 0 {
			return false
		}
	}
	return true
}

// turnOutputTokens 汇总本轮已输出 token（已落定步骤优先用服务商真实用量，当前步按字数估算）。
func turnOutputTokens(turnMsgs []*state.ChatMessage, m *state.ChatMessage, draftChars int) int {
	tokens := 0
	if draftChars > 0 {
		tokens += int(math.Round(float64(draftChars) / charsPerToken))
	}
	for _, tm := range turnMsgs {
		if tm == m {
			continue
		}
		if tm.OutputTokens > 0 {
			tokens += tm.OutputTokens
		} else if _, _, cDraft := replyActiveBytesAndChars(tm); cDraft > 0 {
			tokens += int(math.Round(float64(cDraft) / charsPerToken))
		}
	}
	return tokens
}
