// chat_running_view.go 渲染对话底部的实时思考球与流式运行状态指示行。
package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
)

// buildRunningIndicator 对齐旧 Plume RunningRow.tsx + RunningIndicator.tsx：
// - 等审批时切为 6 段虚线环 +「等待你的确认」；
// - 正在流式输出正文时占 24px 透明槽不晃动，断流满 2 秒重新浮现；
// - 思考与流式工具参数均驱动进展、心电图、估算 token 与速率，不再满 15s 误报静候回音；
// - 9 情绪 ThinkingOrb + SwapText(650ms 防闪) + CountUp 缓走。
func (a *app) buildRunningIndicator(c *ui.Context, view *sessionView, turnMsgs []*chatMessage, m *chatMessage, p palette) {
	msgs := locales.In(c.Locale())
	reduced := a.reduceMotion(c)
	if a.hasPendingApprovalForCurrent() {
		ui.Row(c.Key("run-waiting-approval")).Height(24).Gap(8).AlignItems(ui.Center).Children(func() {
			drawStatusSpinner(c, 14, p.inkMuted, reduced)
			ui.Text(c, msgs.ChatWaitingApproval()).FontSize(13).TextColor(p.inkMuted).SingleLine()
		})
		return
	}

	now := c.Now()
	if !m.done {
		observeReplyProgress(m, now)
	}

	// 收集本轮正在执行（含流式 pending）的工具。
	var activeCalls []*toolCallEntry
	for _, tm := range turnMsgs {
		for _, tc := range tm.toolCalls {
			if !tc.done && !isUnclassifiedPendingTool(tc) {
				activeCalls = append(activeCalls, tc)
			}
		}
	}
	toolsBusy := len(activeCalls) > 0
	retrying := m.retry != nil

	answering := strings.TrimSpace(m.text) != ""
	_, _, draftChars := replyActiveBytesAndChars(m)
	hasDraft := draftChars > 0
	quietFor := time.Duration(0)
	if !m.progressAt.IsZero() {
		quietFor = max(now.Sub(m.progressAt), 0)
	}
	stalled := !m.done && answering && quietFor >= runningRowStall
	if m.done || (answering && !stalled && !toolsBusy) {
		if !m.done {
			c.After(runningRowStall - quietFor)
		}
		ui.Box(c.Key(fmt.Sprintf("run-slot-%d", m.id))).Height(24)
		return
	}

	turnStart := m.runStartedAt
	if len(turnMsgs) > 0 && !turnMsgs[0].runStartedAt.IsZero() {
		turnStart = turnMsgs[0].runStartedAt
	}
	elapsed := max(now.Sub(turnStart), 0)
	awaiting := !hasDraft
	c.After(nextRunningWake(elapsed, quietFor, awaiting))

	mood := "breathing"
	var idlePhrase string
	var factKey string
	var factText string
	if retrying {
		mood = "connecting"
		factKey = "idle"
	} else if toolsBusy {
		toolName := activeCalls[len(activeCalls)-1].name
		toolSum := summarizeToolInput(toolName, activeCalls[len(activeCalls)-1].effectiveInput())
		mood = runningMood(toolName, toolSum, false, false)
		factText = describeRunningCallsFor(msgs, activeCalls, a.currentSessionCWD())
		if len(activeCalls) == 1 && activeCalls[0].id != "" {
			factKey = activeCalls[0].id
		} else if len(activeCalls) > 1 {
			factKey = "parallel"
		} else {
			factKey = "tool:" + factText
		}
		idlePhrase = runningPhraseForMood(mood, elapsed)
	} else {
		toolHintName, toolHintSummary := "", ""
		if !view.lastToolFinishedAt.IsZero() && now.Sub(view.lastToolFinishedAt) < runningToolHold {
			toolHintName = view.lastToolName
			toolHintSummary = view.lastToolSummary
		}
		mood = runningMood(toolHintName, toolHintSummary, retrying, answering)
		factKey = "idle"
		idlePhrase = runningPhraseForMood(mood, elapsed)
	}

	// 本轮累计已输出 token（含思考与工具参数估算；纯空白未开口时不计入）。
	tokens := 0
	if hasDraft {
		tokens += int(math.Round(float64(draftChars) / charsPerToken))
	}
	for _, tm := range turnMsgs {
		if tm == m {
			continue
		}
		if tm.outputTokens > 0 {
			tokens += tm.outputTokens
		} else {
			_, _, cDraft := replyActiveBytesAndChars(tm)
			if cDraft > 0 {
				tokens += int(math.Round(float64(cDraft) / charsPerToken))
			}
		}
	}

	streamStalled := !awaiting && !toolsBusy && quietFor >= runningStreamStall
	streaming := !awaiting && !streamStalled && !toolsBusy
	var statusText string
	var statusWarn bool
	if !toolsBusy && !retrying {
		statusText, statusWarn = runningStageStatusFor(msgs, awaiting, quietFor)
	}

	readout := func(text string, sep bool) {
		if sep {
			ui.Text(c, "·").FontSize(13).TextColor(p.inkFaint).Shrink(0)
		}
		ui.Text(c, text).FontSize(13).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
	}

	row := ui.Row(c.Key(fmt.Sprintf("run-%d", m.id))).Height(24).Gap(8).AlignItems(ui.Center).Clip()
	animateArrivalFade(c, row, motion.DurationSmall, motion.EaseOut, reduced)

	// 对齐原版 RunningIndicator useRunningFact：工具短语至少保持 650ms，快工具结束时不闪回闲话。
	said := ui.Local(row, "run-fact-texts", func() map[string]string { return map[string]string{} })
	heldFactKey := plumeHeldKey(c, row, "run-fact-key", factKey, 650*time.Millisecond, reduced)
	if factKey != "idle" && factText != "" {
		(*said)[factKey] = factText
	}
	for k := range *said {
		if k != heldFactKey && k != factKey {
			delete(*said, k)
		}
	}
	shownPhrase := ""
	phraseGlide := false
	if !retrying {
		if heldFactKey != "idle" {
			if heldText := (*said)[heldFactKey]; heldText != "" {
				shownPhrase = heldText
				phraseGlide = true
			}
		}
		if shownPhrase == "" {
			shownPhrase = idlePhrase
		}
	}
	shownTokens := tokens
	if tokens > 0 {
		shownTokens = max(1, int(math.Round(float64(plumeCountUp(c, row, "run-tokens", float32(tokens), 520*time.Millisecond, false, reduced)))))
	}
	shownRate := m.liveRate
	if (streaming || toolsBusy) && m.liveRate >= 0.05 {
		shownRate = float64(plumeCountUp(c, row, "run-rate", float32(m.liveRate), 240*time.Millisecond, true, reduced))
	}

	row.Children(func() {
		drawThinkingOrbForMood(c.Key("run-orb"), 20, mood, p, reduced)
		if shownPhrase != "" {
			plumeSwapText(c, fmt.Sprintf("run-swap-%d", m.id), shownPhrase, 13, p.inkMuted, p.ink, phraseGlide, reduced)
		}
		readout(formatElapsed(elapsed), shownPhrase != "")
		if shownTokens > 0 {
			readout("↓ "+formatTokens(shownTokens)+" tokens", true)
		}
		if (streaming || toolsBusy) && shownRate >= 0.05 {
			readout(fmt.Sprintf("%.1f tok/s", shownRate), true)
		}
		if streaming && len(m.arrivals) > 0 {
			ui.Text(c, "·").FontSize(13).TextColor(p.inkFaint).Shrink(0)
			drawStreamTrace(c, m.arrivals, p.accent, reduced)
		}
		if statusText != "" {
			ui.Text(c, "·").FontSize(13).TextColor(p.inkFaint).Shrink(0)
			baseCol, litCol := p.inkFaint, p.inkMuted
			if statusWarn {
				baseCol = p.warning
				litCol = p.warning.Mix(p.ink, 0.45)
			}
			plumeRollText(c, fmt.Sprintf("run-stage-%d", m.id), statusText, 13, baseCol, litCol, true, reduced)
		}
	})
}
