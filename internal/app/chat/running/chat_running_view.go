// chat_running_view.go 渲染对话底部的实时思考球与流式运行状态指示行。
package running

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/thinking"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type runningViewSnap struct {
	mode                                  uint8 // 0=waiting-approval, 1=slot-hidden, 2=running
	turnKey                               int
	waitStyle, mood                       string
	waitText, factKey, factText, idleText string
	retrying, showRate, showTrace         bool
	tokens                                int
	liveRate                              float64
	elapsed, nextWake                     time.Duration
	arrivals                              []anim.TextArrival
	statusKey, statusText                 string
	statusWarn                            bool
	modelID, modelName                    string
}

// runningStatus 是运行行行尾那句状态：key 换了才算换了一句。
type runningStatus struct {
	key, text string
	warn      bool
}

func (a *view) buildRunningIndicatorFor(sv *state.SessionView, cp *pane.ChatPane, turnMsgs []*statetranscript.ChatMessage, msg *statetranscript.ChatMessage) {
	readTurnMsgs := func() []*statetranscript.ChatMessage { return turnMsgs }
	readMsg := func() *statetranscript.ChatMessage { return msg }
	a.buildRunningIndicatorReactive(sv, cp, readTurnMsgs, readMsg, nil)
}

// buildRunningIndicatorReactive 对齐旧 Plume RunningRow.tsx + RunningIndicator.tsx：
// - 等审批时切为 6 段虚线环 +「等待你的确认」；
// - 正在流式输出正文时占 28px 透明槽不晃动，断流满 2 秒重新浮现；
// - 思考与流式工具参数均驱动进展、心电图、估算 token 与速率；
// - 9 情绪 ThinkingOrb + SwapText(650ms 防闪) + ContentTransition 数值滚动。
func (a *view) buildRunningIndicatorReactive(
	sv *state.SessionView,
	cp *pane.ChatPane,
	readTurnMsgs func() []*statetranscript.ChatMessage,
	readMsg func() *statetranscript.ChatMessage,
	handoff *HandoffState,
) {
	c := ui.Current()
	pal := theme.Reader()
	palRed := theme.ReducedOf(pal)
	readRed := func() bool { return a.app.ReduceMotion() || palRed() }
	sid := a.app.CurrentID
	if cp != nil {
		sid = cp.SessionID
	}
	if sv != nil && sv.Id != "" {
		sid = sv.Id
	}

	// 在首次 computeSnap 写入 TurnRun 前记录已有回合键：同回合因工具胶囊追加触发 embedded-tail 迁移重挂时跳过 0->1 到达淡入，防止单帧骤暗。
	priorTurnKey, priorTurnActive := 0, false
	if sv != nil && !sv.TurnRun.StartedAt.IsZero() {
		priorTurnKey, priorTurnActive = sv.TurnRun.TurnKey, true
	}
	clockTick := ui.NewSignal(uint64(0))
	var fallbackRun statetranscript.TurnRunMetrics
	var latestNextWake time.Duration
	computeSnap := func(now time.Time) runningViewSnap {
		msgs := locales.In(c.Locale())
		turnMsgs, m := readTurnMsgs(), readMsg()
		if m == nil {
			latestNextWake = 0
			return runningViewSnap{mode: 1}
		}
		turnKey := m.Id
		if len(turnMsgs) > 0 && turnMsgs[0] != nil {
			turnKey = turnMsgs[0].Id
		}
		run := &fallbackRun
		if sv != nil {
			run = &sv.TurnRun
		}
		// 另开会话的询问不占回合，会话接着跑时运行行照常显示进度。
		if reqKind, customWait := chattools.ActiveHumanRequestWaitingForSession(a.app, sid); reqKind != "" && reqKind != statewf.RequestKindOffer {
			ensureTurnRunIdentity(run, turnMsgs, m, now)
			run.BeginHumanWait(now)
			waitText := customWait
			if waitText == "" && cp != nil && cp.Child.WaitingText != nil {
				waitText = cp.Child.WaitingText()
			}
			if waitText == "" {
				waitText = locales.ChatWaitingApproval()
				if reqKind == statewf.RequestKindQuestion {
					waitText = locales.ChatWaitingAnswer()
				} else if reqKind == statewf.RequestKindPlan {
					waitText = locales.ChatWaitingPlan()
				}
			}
			modelID, modelName := a.app.ResolveMessageModel(cp, sv, append(append([]*statetranscript.ChatMessage(nil), turnMsgs...), m)...)
			waitStyle := markdown.NormalizeWaitIndicator(a.app.Prefs.ResolvedStreamText().WaitIndicator)
			latestNextWake = 0
			return runningViewSnap{mode: 0, turnKey: turnKey, waitStyle: waitStyle, waitText: waitText, modelID: modelID, modelName: modelName}
		}

		turnActive := sv != nil && sv.Cancel != nil
		var draftChars int
		if !m.Done {
			_, _, draftChars = observeTurnProgress(run, turnMsgs, m, now)
		} else {
			_, _, draftChars = replyActiveBytesAndChars(m)
		}
		run.EndHumanWait(now)
		activeCalls := TurnRunningCalls(turnMsgs)
		toolsBusy, retrying := len(activeCalls) > 0, m.Retry != nil
		answering := RunningRowShouldHide(turnMsgs, m)
		hasDraft := draftChars > 0
		proseQuiet := time.Duration(0)
		if !run.ProseAt.IsZero() {
			proseQuiet = max(now.Sub(run.ProseAt), 0)
		}
		proseStalled := !m.Done && answering && proseQuiet >= runningRowStall
		if (m.Done && !turnActive) || (answering && !proseStalled && !toolsBusy) {
			wake := time.Duration(0)
			if !m.Done {
				wake = max(runningRowStall-proseQuiet, 16*time.Millisecond)
			}
			latestNextWake = wake
			return runningViewSnap{mode: 1, turnKey: turnKey, nextWake: wake}
		}

		quietFor := time.Duration(0)
		if !run.ProgressAt.IsZero() {
			quietFor = max(now.Sub(run.ProgressAt), 0)
		}
		turnStart := run.StartedAt
		if turnStart.IsZero() {
			turnStart = now
		}
		elapsed, awaiting := run.ActiveElapsed(turnStart, now), !hasDraft
		latestCall := latestTurnCall(turnMsgs, sv)
		freshTool := latestCall.ok && (latestCall.running || (!latestCall.finishedAt.IsZero() && max(now.Sub(latestCall.finishedAt), 0) < runningToolHold))
		inToolStage := !retrying && (toolsBusy || (freshTool && awaiting))
		streamStalled := !retrying && !inToolStage && !awaiting && quietFor >= runningStreamStall
		streaming := !retrying && !inToolStage && !awaiting && !streamStalled

		wake := nextRunningWake(elapsed, quietFor, awaiting)
		if freshTool && !latestCall.running && !latestCall.finishedAt.IsZero() {
			if rem := runningToolHold - max(now.Sub(latestCall.finishedAt), 0); rem > 0 && rem < wake {
				wake = rem
			}
		}
		writing := !m.Done && len(m.ToolCalls) == 0 && m.HasNonSpaceText()
		toolHintName, toolHintSummary := "", ""
		if freshTool {
			toolHintName, toolHintSummary = latestCall.name, latestCall.summary
		}
		mood := RunningMood(toolHintName, toolHintSummary, retrying, writing)
		factKey, factText := "idle", ""
		if !retrying && toolsBusy {
			factText = chattools.DescribeRunningCallsFor(msgs, activeCalls, a.app.SessionCWD(sid))
			if len(activeCalls) == 1 && activeCalls[0].StableKey() != "" {
				factKey = activeCalls[0].StableKey()
			} else if len(activeCalls) > 1 {
				factKey = "parallel"
			} else {
				factKey = "tool:" + factText
			}
		}
		var statusText string
		var statusWarn bool
		if !retrying && !inToolStage {
			statusText, statusWarn = runningStageStatusFor(msgs, awaiting, quietFor)
		}
		statusKey := "stalled"
		if awaiting {
			statusKey = "silent"
		}
		modelID, modelName := a.app.ResolveMessageModel(cp, sv, append(append([]*statetranscript.ChatMessage(nil), turnMsgs...), m)...)
		waitStyle := markdown.NormalizeWaitIndicator(a.app.Prefs.ResolvedStreamText().WaitIndicator)
		showTrace := streaming && run.SeenProgress && len(run.Arrivals) > 0
		var arrivals []anim.TextArrival
		if showTrace {
			arrivals = slices.Clone(run.Arrivals)
		}
		latestNextWake = wake
		return runningViewSnap{
			mode: 2, turnKey: turnKey, waitStyle: waitStyle, mood: mood, factKey: factKey, factText: factText,
			idleText: runningPhraseForMood(mood, elapsed), retrying: retrying,
			tokens: turnOutputTokens(turnMsgs, m, draftChars), liveRate: run.LiveRate,
			showRate:  (streaming || inToolStage) && run.LiveRate >= 0.05,
			showTrace: showTrace,
			elapsed:   elapsed, nextWake: wake, arrivals: arrivals,
			statusKey: statusKey, statusText: statusText, statusWarn: statusWarn,
			modelID: modelID, modelName: modelName,
		}
	}

	snapMemo := ui.NewMemoFunc(func() runningViewSnap {
		if sig := a.app.ViewSignal(sid, sv); sig != nil {
			_, _, _ = sig.WatchMessages(), sig.WatchRunning(), sig.WatchMeta()
		}
		_, _ = a.app.WatchApprovalsRev(), a.app.ModelCatalogRev()
		_ = clockTick.Get()
		m := readMsg()
		if m != nil {
			ss := m.EnsureStream()
			_, _ = ss.Progress.Get(), ss.Done.Get()
			for _, tc := range m.ToolCalls {
				if tc != nil && !tc.Done {
					_ = tc.WatchDeltaRev()
				}
			}
		}
		for _, tm := range readTurnMsgs() {
			if tm == nil || tm == m {
				continue
			}
			for _, tc := range tm.ToolCalls {
				if tc != nil && !tc.Done {
					_ = tc.WatchDeltaRev()
				}
			}
		}
		return computeSnap(c.Now())
	}, runningViewSnapEqual)

	// 按需定时唤醒驱动秒表、短语轮换与静默计时；仅在无待触发定时或新到期更早时重设，避免高频流式更新饿死秒表。
	var cancelTimer func()
	var timerDue time.Time
	clearTimer := func() {
		if cancelTimer != nil {
			cancelTimer()
			cancelTimer, timerDue = nil, time.Time{}
		}
	}
	arm := func(wait time.Duration) {
		if wait <= 0 {
			clearTimer()
			return
		}
		due := c.Now().Add(wait)
		if cancelTimer != nil && !due.Before(timerDue) {
			return
		}
		clearTimer()
		timerDue = due
		cancelTimer = c.After(wait, func() {
			cancelTimer = nil
			timerDue = time.Time{}
			clockTick.Set(clockTick.Peek() + 1)
		})
	}
	ui.Effect(func() {
		_ = clockTick.Get()
		_ = snapMemo.Get()
		arm(latestNextWake)
	})
	ui.OnCleanup(clearTimer)

	type modeKey struct {
		mode    uint8
		turnKey int
	}
	firstMount := true
	readModeKey := func() modeKey {
		sn := snapMemo.Get()
		return modeKey{mode: sn.mode, turnKey: sn.turnKey}
	}
	ui.DynamicOn(readModeKey, func(mk modeKey) {
		skipArrivalFade := firstMount && priorTurnActive && priorTurnKey == mk.turnKey
		firstMount = false
		switch mk.mode {
		case 0:
			if handoff != nil {
				handoff.ClearTurn(mk.turnKey)
			}
			ui.Row().Key(paneScopedKey(cp, "run-waiting-approval")).Style(
				s.Width(s.Fill), s.Height(28), s.NoShrink(true), s.Gap(8), s.Align(s.Center),
			).Children(func() {
				// 暖琥珀色同心环点 + 轻量胶囊，紧邻下方消息流内联请求卡形成统一视觉起笔。
				ui.Box().Style(
					s.Width(15), s.Height(15), s.Radius(99), s.BorderWidth(1.5),
					s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.BorderColor(cur.Warning)
					}),
				).Children(func() {
					ui.Box().Style(
						s.Width(7), s.Height(7), s.Radius(99), s.NoShrink(true),
						s.Background(s.Palette.Warning),
					)
				})
				ui.Box().Style(
					s.Padding(2, 10), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Of(
							s.Radius(cur.RPill),
							s.Background(cur.Warning.Alpha(theme.Lerp(0.12, 0.16, cur.DarkMix))),
						)
					}),
				).Children(func() {
					ui.Text(func() string { return snapMemo.Get().waitText }).Style(
						s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
						s.TextColor(s.Palette.Warning),
					)
				})
			})
		case 1:
			if handoff != nil {
				if m := ui.Untrack(readMsg); m == nil || m.Done {
					handoff.ClearTurn(mk.turnKey)
				}
			}
			ui.Box().Key(paneScopedKey(cp, fmt.Sprintf("run-slot-%d", mk.turnKey))).Style(s.Width(s.Fill), s.Height(28), s.NoShrink(true))
		default:
			a.renderRunningActiveRow(cp, mk.turnKey, pal, readRed, skipArrivalFade, snapMemo, handoff)
		}
	})
}

func (a *view) renderRunningActiveRow(
	cp *pane.ChatPane,
	turnKey int,
	pal ui.Reader[theme.Palette],
	readRed func() bool,
	skipArrivalFade bool,
	snapMemo *ui.Memo[runningViewSnap],
	handoff *HandoffState,
) {
	reduced := ui.Untrack(readRed)
	curPal := pal.Peek()
	inkCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	inkFaintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	rowHovered := ui.NewSignal(false)
	row := ui.Row().Key(paneScopedKey(cp, fmt.Sprintf("run-%d", turnKey))).Style(
		s.Width(s.Fill), s.Height(runningRowHeight), s.NoShrink(true), s.Overflow(s.Clip), s.Align(s.Center),
	).OnHover(rowHovered.Set)
	rowSize := row.Size()
	if !skipArrivalFade {
		anim.AnimateArrivalFade(row, motion.DurationSmall, motion.EaseOut, reduced)
	}

	// 对齐原版 RunningIndicator useRunningFact：工具短语至少保持 650ms，快工具结束时不闪回闲话。
	said := map[string]string{}
	heldFactKey := anim.PlumeHeldKey(func() string { return snapMemo.Get().factKey }, 650*time.Millisecond, reduced)
	type phraseSnap struct{ key, text string }
	phraseMemo := ui.NewMemo(func() phraseSnap {
		sn, hk := snapMemo.Get(), heldFactKey.Get()
		if sn.factKey != "idle" && sn.factText != "" {
			said[sn.factKey] = sn.factText
		}
		for k := range said {
			if k != hk && k != sn.factKey {
				delete(said, k)
			}
		}
		idle := strings.TrimSpace(sn.idleText)
		if idle == "" {
			idle = runningPhraseForMood("breathing", 0)
		}
		if sn.retrying {
			return phraseSnap{key: "retry:" + idle, text: idle}
		}
		if hk != "idle" {
			if t := strings.TrimSpace(said[hk]); t != "" {
				return phraseSnap{key: hk, text: t}
			}
		}
		return phraseSnap{key: "mood:" + idle, text: idle}
	})

	// tokens 保留单调高水位防估算波动回退跳小；数字变更交由 MyGo ContentTransition{Numeric: true} 在绘制阶段滚字。
	tokensHigh := 0
	tokensVal := ui.NewMemo(func() int {
		v := snapMemo.Get().tokens
		if v > tokensHigh {
			tokensHigh = v
		}
		return tokensHigh
	})
	rateVal := ui.NewMemo(func() float32 {
		return float32(snapMemo.Get().liveRate)
	})
	var lastStatus runningStatus
	statusMemo := ui.NewMemo(func() runningStatus {
		sn := snapMemo.Get()
		if sn.statusText != "" {
			lastStatus = runningStatus{key: sn.statusKey, text: sn.statusText, warn: sn.statusWarn}
		}
		return lastStatus
	})

	sep := anim.PlumeReadoutSeparator()
	readoutText := func(fn func() string) func() {
		return func() {
			ui.Text(fn).Style(s.FontSize(13), s.TextColor(inkFaintCol), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
		}
	}
	numericReadoutText := func(fn func() string) func() {
		return func() {
			el := ui.Text(fn).Style(s.FontSize(13), s.TextColor(inkFaintCol), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
			if !reduced {
				el.ContentTransition(ui.ContentTransition{
					Numeric:   true,
					Animation: ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut},
				})
			}
		}
	}
	initSn := ui.Untrack(snapMemo.Get)
	if handoff != nil {
		type handoffSyncKey struct {
			phrase, elapsed, statusText string
			tokens                      int
			showRate, showTrace, warn   bool
			arrivalsLen                 int
		}
		readSyncKey := func() handoffSyncKey {
			sn := snapMemo.Get()
			ph := phraseMemo.Get()
			st := statusMemo.Get()
			statusText := ""
			if sn.statusText != "" {
				statusText = st.text
			}
			return handoffSyncKey{
				phrase:      ph.text,
				elapsed:     kit.FormatElapsed(sn.elapsed),
				statusText:  statusText,
				tokens:      sn.tokens,
				showRate:    sn.showRate,
				showTrace:   sn.showTrace,
				warn:        sn.statusText != "" && st.warn,
				arrivalsLen: len(sn.arrivals),
			}
		}
		ui.Watch(readSyncKey, func(k handoffSyncKey, _ handoffSyncKey) {
			sn := ui.Untrack(snapMemo.Get)
			tokensText := ""
			if k.tokens > 0 {
				shownTokens := max(1, ui.Untrack(tokensVal.Get))
				tokensText = "↓ " + kit.FormatTokens(shownTokens) + " tokens"
			}
			rateText := ""
			if k.showRate {
				if r := ui.Untrack(rateVal.Get); r >= 0.05 {
					rateText = fmt.Sprintf("%.1f tok/s", r)
				}
			}
			handoff.Record(HandoffSnapshot{
				TurnKey:     turnKey,
				WaitStyle:   sn.waitStyle,
				Mood:        sn.mood,
				ModelID:     sn.modelID,
				ModelName:   sn.modelName,
				Phrase:      k.phrase,
				ElapsedText: k.elapsed,
				TokensText:  tokensText,
				RateText:    rateText,
				ShowTrace:   k.showTrace,
				Arrivals:    slices.Clone(sn.arrivals),
				StatusText:  k.statusText,
				StatusWarn:  k.warn,
			})
		})
	}
	hasPhrase := func() bool { return strings.TrimSpace(phraseMemo.Get().text) != "" }
	var widthCache runningRowWidthCache
	budgetMemo := ui.NewMemo(func() runningRowBudget {
		sn := snapMemo.Get()
		st := statusMemo.Get()
		elapsedStr := kit.FormatElapsed(sn.elapsed)
		tokensStr := ""
		if sn.tokens > 0 {
			tokensStr = "↓ " + kit.FormatTokens(max(1, sn.tokens)) + " tokens"
		}
		rateStr := ""
		if sn.showRate {
			rateStr = fmt.Sprintf("%.1f tok/s", max(sn.liveRate, 0.1))
		}
		stageStr := ""
		if sn.statusText != "" {
			stageStr = st.text
		}
		return computeRunningRowBudget(runningRowDemand{
			rowW:       rowSize.Get().Width,
			hasPhrase:  hasPhrase(),
			hasElapsed: true,
			elapsedW:   widthCache.elapsed.measure(elapsedStr),
			hasTokens:  sn.tokens > 0,
			tokensW:    widthCache.tokens.measure(tokensStr),
			hasRate:    sn.showRate,
			rateW:      widthCache.rate.measure(rateStr),
			hasTrace:   sn.showTrace,
			hasStage:   sn.statusText != "",
			stageW:     widthCache.stage.measure(stageStr),
		})
	})
	stageBaseCol := func() s.Color {
		cur := pal.Get()
		if statusMemo.Get().warn {
			return cur.Warning
		}
		return cur.InkFaint
	}
	stageLitCol := func() s.Color {
		cur := pal.Get()
		if statusMemo.Get().warn {
			return cur.Warning.Mix(cur.Ink, 0.45)
		}
		return cur.InkMuted
	}
	row.Children(func() {
		// 图标与短语锁定单行 28px：按剩余空间动态钳制短语最大宽并优先保底可读性，次要读数通过 PlumeReadout 按优先级错峰平滑收起。
		ui.Row().Style(s.NoShrink(true), s.Align(s.Center)).Children(func() {
			renderRunningLeadIcon(
				cp, turnKey,
				func() string { return snapMemo.Get().waitStyle },
				func() string { return snapMemo.Peek().mood },
				initSn.modelID, initSn.modelName,
				true, rowHovered, pal, reduced,
			)
			ui.Show(hasPhrase, func() {
				ui.Box().Style(s.Width(runningBrandPhraseGap), s.NoShrink(true))
				renderRunningPhraseSwap(
					paneScopedKey(cp, fmt.Sprintf("run-swap-%d", turnKey)),
					func() string { return phraseMemo.Get().key },
					func() string { return phraseMemo.Get().text },
					inkFaintCol, inkCol, pal, reduced,
					func() float32 { return budgetMemo.Get().phraseMaxW },
				)
			})
		})
		anim.PlumeReadout(
			paneScopedKey(cp, "run-elapsed"),
			func() bool { return budgetMemo.Get().showElapsed },
			hasPhrase,
			sep,
			reduced,
			readoutText(func() string { return kit.FormatElapsed(snapMemo.Get().elapsed) }),
		)
		anim.PlumeReadout(
			paneScopedKey(cp, "run-tokens"),
			func() bool { return budgetMemo.Get().showTokens && snapMemo.Get().tokens > 0 },
			true,
			sep,
			reduced,
			numericReadoutText(func() string {
				return "↓ " + kit.FormatTokens(max(1, tokensVal.Get())) + " tokens"
			}),
		)
		renderRunningTail(runningTailSpec{
			cp:           cp,
			turnKey:      turnKey,
			reduced:      reduced,
			readRed:      readRed,
			accent:       curPal.Accent,
			sep:          sep,
			readoutText:  numericReadoutText,
			snapMemo:     snapMemo,
			budgetMemo:   budgetMemo,
			statusMemo:   statusMemo,
			rateAnim:     rateVal,
			stageBaseCol: stageBaseCol,
			stageLitCol:  stageLitCol,
		})
	})
}

// renderRunningLeadIcon 在运行态与等待确认态复用同一套 20×20 图标族，避免同回合切态时从品牌标/点阵球突变为粗虚线圆环。
func renderRunningLeadIcon(
	cp *pane.ChatPane,
	turnKey int,
	readWaitStyle, readMood func() string,
	modelID, modelName string,
	active bool,
	hovered *ui.Signal[bool],
	pal ui.Reader[theme.Palette],
	reduced bool,
) {
	ui.DynamicOn(readWaitStyle, func(styleKind string) {
		if styleKind == "" || styleKind == markdown.StreamWaitBrand {
			kit.DrawModelBrandMark(paneScopedKey(cp, fmt.Sprintf("run-brand-%d", turnKey)), modelID, modelName, runningBrandIconWidth, active, hovered, reduced)
			return
		}
		buildRunningWaitGlyph(
			paneScopedKey(cp, fmt.Sprintf("run-wait-%s-%d", styleKind, turnKey)),
			styleKind,
			readMood,
			modelID,
			modelName,
			pal,
			reduced || !active,
		)
	})
}

// buildRunningWaitGlyph 在运行行左侧 20×20 槽位绘制所选矢量等待动画（经典 9 情绪思考球 / 零毛刺三叶玫瑰 / 双轨星环 / 韵律矩阵），
// 严格保持单行 28px 高度零跳动，并保留模型品牌无障碍标签以便屏幕阅读器播报当前思考模型。
func buildRunningWaitGlyph(key, styleKind string, readMood func() string, modelID, modelName string, pal ui.Reader[theme.Palette], reduced bool) {
	c := ui.Current()
	origin := c.Now()
	scratch := &thinking.WaitGlyphScratch{}
	label := "Plume"
	if spec, ok := kit.BrandMarks[kit.BrandOfModel(modelID, modelName)]; ok && spec.Name != "" {
		label = spec.Name
	}
	glyph := ui.Box().Key(key).Role(ui.RoleImage).Label(label).Style(
		s.Width(runningBrandIconWidth), s.Height(runningBrandIconWidth), s.NoShrink(true),
	)
	theme.RepaintOn(glyph, pal)
	glyph.Draw(func(painter *ui.Painter, rect ui.Rect) {
		red := reduced || painter.ReduceMotion()
		if !red {
			fps := float32(thinking.RoseFrameRate)
			if styleKind == markdown.StreamWaitOrb {
				fps = float32(thinking.FrameRate)
			}
			painter.AnimationFrameRate(fps)
		}
		mood := "breathing"
		if readMood != nil {
			if m := readMood(); m != "" {
				mood = m
			}
		}
		elapsed := max(0.0, painter.Now().Sub(origin).Seconds())
		cur := pal.Peek()
		thinking.PaintWaitGlyph(painter, rect, styleKind, mood, elapsed, cur.Ink, cur.DarkMix, red, scratch)
	})
}
