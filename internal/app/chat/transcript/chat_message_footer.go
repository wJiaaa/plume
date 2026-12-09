// chat_message_footer.go 负责轮次统计计算、消息操作栏、续跑提示及时间/Token 格式化。
package transcript

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatrun "plume/internal/app/chat/running"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func computeTurnStats(turnMsgs []*state.ChatMessage) *state.TurnFooterStats {
	if len(turnMsgs) == 0 {
		return nil
	}
	var firstStart, lastEnd, prevEnd time.Time
	var halted, modelSum, decodeSum time.Duration
	var outTokens, reqCount int
	for _, m := range turnMsgs {
		if !m.StartedAt.IsZero() {
			if firstStart.IsZero() || m.StartedAt.Before(firstStart) {
				firstStart = m.StartedAt
			}
			// 若上一步曾暂停或失败，扣掉人回来点「继续」前的等待空窗（对齐 turns.ts Clock.halted）。
			if !prevEnd.IsZero() && m.StartedAt.After(prevEnd) {
				if gap := m.StartedAt.Sub(prevEnd); gap > 30*time.Second {
					halted += gap
				}
			}
		}
		if !m.FinishedAt.IsZero() {
			if lastEnd.IsZero() || m.FinishedAt.After(lastEnd) {
				lastEnd = m.FinishedAt
			}
			if m.Stopped || m.Failed != "" {
				prevEnd = m.FinishedAt
			} else {
				prevEnd = time.Time{}
			}
		}
		if !m.StartedAt.IsZero() && !m.FinishedAt.IsZero() && m.FinishedAt.After(m.StartedAt) {
			reqCount++
			dur := m.FinishedAt.Sub(m.StartedAt)
			modelSum += dur
			if !m.FirstWordAt.IsZero() && m.FinishedAt.After(m.FirstWordAt) {
				decodeSum += m.FinishedAt.Sub(m.FirstWordAt)
			} else {
				decodeSum += dur
			}
		}
		if m.OutputTokens > 0 {
			outTokens += m.OutputTokens
		} else if strings.TrimSpace(m.Text) != "" {
			outTokens += chatrun.EstimateTokens(m.Text)
		}
	}
	if firstStart.IsZero() || lastEnd.IsZero() || !lastEnd.After(firstStart) {
		return nil
	}
	total := max(modelSum, lastEnd.Sub(firstStart)-halted)
	return &state.TurnFooterStats{
		TotalDuration: total, ModelDuration: modelSum, DecodeDuration: decodeSum,
		OutputTokens: outTokens, RequestCount: reqCount,
	}
}

type tailRenderKey struct {
	mode      uint8 // 0=none, 1=running, 2=failed, 3=resume
	msgID     int
	text      string
	hint      string
	hasBgWork bool
	aborted   bool
}

// buildTranscriptTailFor 以静态快照渲染转录底部运行行或停下/失败续写行（供非列表单测直接调用）。
func (a *view) buildTranscriptTailFor(view *state.SessionView, cp *pane.ChatPane, turnMsgs []*state.ChatMessage, last *state.ChatMessage, running, revealed bool, p theme.Palette) {
	a.buildTranscriptTailLiveFor(view, cp, func() []*state.ChatMessage { return turnMsgs }, func() *state.ChatMessage { return last }, func() bool { return running }, func() bool { return revealed }, p)
}

// buildTranscriptTailLiveFor 在目标窗格转录最底部响应式渲染运行行或停下/失败续写行，
// 运行态直连 chatrun.BuildRunningIndicatorForLive，跨步切换绝不卸载重挂。
func (a *view) buildTranscriptTailLiveFor(view *state.SessionView, cp *pane.ChatPane, readTurnMsgs func() []*state.ChatMessage, readLast func() *state.ChatMessage, readRunning, readRevealed func() bool, p theme.Palette) {
	sid, m := paneSessionID(cp, view), locales.In(ui.Current().Locale())
	modeMemo := ui.NewMemo(func() tailRenderKey {
		a.watchDomains(kit.DomainChat, kit.DomainOverlays)
		last, running, revealed := readLast(), readRunning != nil && readRunning(), readRevealed == nil || readRevealed()
		hasBgWork, aborted := cards.HasBlockingBackgroundWork(a.App, sid), isTurnAbortedOrCanceled(view, last)
		if last == nil {
			if !running {
				if note := resumeNoteForStoppedTurn(m, view, nil); note != "" {
					return tailRenderKey{mode: 3, text: note, hasBgWork: hasBgWork, aborted: aborted}
				}
			}
			return tailRenderKey{}
		}
		if running || !last.Done || !revealed {
			return tailRenderKey{mode: 1}
		}
		if last.Failed != "" {
			return tailRenderKey{mode: 2, msgID: last.Id, text: last.Failed, hint: last.FailedHint, hasBgWork: hasBgWork, aborted: aborted}
		}
		if note := resumeNoteForStoppedTurn(m, view, last); note != "" {
			return tailRenderKey{mode: 3, msgID: last.Id, text: note, hasBgWork: hasBgWork, aborted: aborted}
		}
		return tailRenderKey{}
	})

	ui.DynamicOn(modeMemo.Get, func(tk tailRenderKey) {
		switch tk.mode {
		case 0:
			return
		case 1:
			chatrun.BuildRunningIndicatorForLive(a.App, view, cp, readTurnMsgs, readLast, p)
			return
		}
		var continueAction, retryAction func()
		if !tk.hasBgWork {
			continueAction = func() {
				if sid != "" && a.host.ContinueSession != nil {
					a.host.ContinueSession(sid)
				} else if a.host.ContinueCurrent != nil {
					a.host.ContinueCurrent()
				}
			}
		}
		if !tk.aborted {
			retryAction = func() {
				a.SetConfirmTarget(paneID(cp), sid)
				a.Overlays.RetryConfirm = true
				a.Signals.Notify(kit.DomainOverlays)
			}
		}
		if tk.mode == 2 {
			errBg, errBorder := p.Danger.Alpha(0.05).Over(p.Card), p.Danger.Alpha(0.26).Over(p.Line)
			ui.Column().Key(paneScopedKey(cp, fmt.Sprintf("fail-card-%d", tk.msgID))).Style(
				s.Width(s.Fill), s.MaxWidth(560), s.Padding(12, 14), s.Gap(6),
				s.Radius(p.RCard), s.Background(errBg), s.BorderWidth(1), s.BorderColor(errBorder),
			).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Icon(icons.CircleAlert).Style(s.Width(15), s.Height(15), s.TextColor(p.Danger), s.NoShrink(true))
					ui.Text(tk.text).Style(s.FontSize(13.5), s.LineHeight(1.45), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0)).Selectable()
					if tk.hint == "check-key" || tk.hint == "check-model" {
						tip := m.ChatOpenSettingsCheckKey()
						if tk.hint == "check-model" {
							tip = m.ChatOpenSettingsCheckModel()
						}
						a.quietIconButton(paneScopedKey(cp, fmt.Sprintf("fail-settings-%d", tk.msgID)), icons.Settings, m.ChatGoToSettings(), tip, p, func() {
							a.Settings.SettingsSection, a.Settings.SettingsOpen = state.SecModels, true
							a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
							a.focusMainIfPopout(cp)
						})
					}
					if continueAction != nil {
						a.quietIconButton(paneScopedKey(cp, fmt.Sprintf("fail-cont-%d", tk.msgID)), icons.Play, m.ChatContinue(), m.ChatContinueTooltip(), p, continueAction)
					}
					if retryAction != nil {
						a.quietIconButton(paneScopedKey(cp, fmt.Sprintf("fail-retry-%d", tk.msgID)), icons.RotateCcw, m.RetryConfirmButton(), m.ChatRegenerateTooltip(), p, retryAction)
					}
				})
			})
			return
		}
		a.buildResumeRowFor(cp, tk.text, tk.msgID, p, continueAction, retryAction)
	})
}

func (a *view) focusMainIfPopout(cp *pane.ChatPane) {
	if cp != nil && cp.IsPopout() {
		if a.RT.HasDispatch() {
			a.RT.Dispatch(func() {})
		}
		if a.Host.FocusMainWindow != nil {
			a.Host.FocusMainWindow()
		}
	}
}

func isTurnAbortedOrCanceled(view *state.SessionView, last *state.ChatMessage) bool {
	if view != nil && view.LastStop != nil && view.LastStop.Reason == session.StopReasonInterrupted {
		return true
	}
	if last == nil || strings.TrimSpace(last.Failed) == "" {
		return false
	}
	low := strings.ToLower(last.Failed)
	return strings.Contains(low, "canceled") || strings.Contains(low, "cancelled") || strings.Contains(low, "aborted") ||
		(view != nil && view.LastStop != nil && view.LastStop.Reason == session.StopReasonAborted)
}

// resumeNoteForStoppedTurn 根据持久化的 TurnStop、末尾消息状态与未完成待办映射安静的停机恢复文案（对齐 HowItStopped）。
func resumeNoteForStoppedTurn(m locales.Messages, view *state.SessionView, last *state.ChatMessage) string {
	if view != nil && view.LastStop != nil {
		switch view.LastStop.Reason {
		case session.StopReasonDone, "":
		case session.StopReasonAborted:
			return m.ResumeStoppedUser()
		case session.StopReasonError:
			if strings.TrimSpace(view.LastStop.Error) != "" {
				return view.LastStop.Error
			}
			return m.ResumeStoppedError()
		case session.StopReasonInterrupted:
			return m.ResumeStoppedInterrupt()
		case session.StopReasonMaxTurns:
			if strings.TrimSpace(view.LastStop.Error) != "" {
				return view.LastStop.Error
			}
			return m.LoopOutputLimit()
		case session.StopReasonStalled:
			if strings.TrimSpace(view.LastStop.Error) != "" {
				return view.LastStop.Error
			}
			return m.LoopStalled()
		}
	}
	if last != nil && last.Stopped {
		return m.ResumeStoppedUser()
	}
	if n := cards.CountIncompleteTodos(view); n > 0 {
		return fmt.Sprintf("计划还有 %d 项未完成", n)
	}
	return ""
}

// buildResumeRowFor 对齐旧 Plume ResumeRow.tsx：页面上最安静的注脚（20px 轻量图标按钮，重试带目标会话确认弹窗）。
func (a *view) buildResumeRowFor(cp *pane.ChatPane, note string, msgID int, p theme.Palette, continueAction, retryAction func()) {
	m := locales.In(ui.Current().Locale())
	ui.Row().Key(paneScopedKey(cp, fmt.Sprintf("resume-%d", msgID))).Style(s.Width(s.Fill), s.Height(24), s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(note).Style(s.FontSize(13), s.TextColor(p.InkFaint), s.SingleLine(true), s.Shrink(1), s.MinWidth(0)).Tooltip(note)
		if continueAction != nil || retryAction != nil {
			ui.Text("·").Style(s.FontSize(13), s.TextColor(p.Line), s.SingleLine(true), s.NoShrink(true))
		}
		if continueAction != nil {
			a.quietIconButton(paneScopedKey(cp, fmt.Sprintf("resume-cont-%d", msgID)), icons.Play, m.ChatContinue(), m.ChatContinueTooltip(), p, continueAction)
		}
		if retryAction != nil {
			a.quietIconButton(paneScopedKey(cp, fmt.Sprintf("resume-retry-%d", msgID)), icons.RotateCcw, m.RetryConfirmButton(), m.ChatRegenerateTooltip(), p, retryAction)
		}
	})
}

func (a *view) quietIconButton(key string, icon *ui.SVG, label, tip string, p theme.Palette, onClick func()) {
	kit.IconButton(p, kit.IconButtonSpec{
		Key: key, Icon: icon, Label: label, Tooltip: tip, Size: 20, IconSize: 11, Radius: p.RSM, OnClick: onClick,
	})
}

// buildUserMessageActionsFor 对齐旧 Plume UserBubble.tsx，所有会话操作优先走目标会话回调。
func (a *view) buildUserMessageActionsFor(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage, hoverTarget ui.Element, targetHovered, readLastUser, readRunning func() bool, p theme.Palette) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	sid := paneSessionID(cp, view)
	copiedSig := ui.NewSignal(false)
	reduced := a.ReduceMotion() || p.Reduced
	revealAlpha := anim.AnimateToOrJump(func() float32 {
		copied := copiedSig.Get()
		hov := targetHovered != nil && targetHovered()
		vis := copied || hov || hoverTarget.FocusWithin()
		return anim.FadeRevealOpacity(vis)
	}, anim.HoverFadeAnimation(), func() bool { return reduced })
	ui.Row().Key(paneScopedKey(cp, fmt.Sprintf("actions-%d", m.Id))).Style(
		s.Height(30), s.Gap(6), s.Align(s.Center), ui.LiveOpacity(revealAlpha),
	).Children(func() {
		if !m.CreatedAt.IsZero() {
			ui.Text(kit.FormatSentAtFor(msgs, m.CreatedAt, c.Now())).Style(
				s.FontSize(12), s.TextColor(p.InkFaint), s.FontFeatures("tnum"),
			).Tooltip(m.CreatedAt.Format("2006/01/02 15:04:05"))
		}
		a.copyMiniButtonWithTipFor(view, cp, m, "", copiedSig, p)
		if m.Seq >= 0 {
			ui.DynamicOn(func() [2]bool {
				return [2]bool{readLastUser != nil && readLastUser(), readRunning != nil && readRunning()}
			}, func(st [2]bool) {
				isLastUser, sessionRunning := st[0], st[1]
				undoTip, editTip := msgs.ChatRevertEditLabel(), msgs.ChatEditResendLabel()
				if sessionRunning {
					undoTip, editTip = msgs.ChatRevertDisabledRunning(), msgs.ChatEditDisabledRunning()
				} else if !isLastUser {
					editTip = msgs.ChatEditDisabledNotLast()
				}
				kit.MiniActionButtonDisabled(paneScopedKey(cp, fmt.Sprintf("revert-%d", m.Id)), icons.Undo, msgs.ChatRevertEditLabel(), undoTip, sessionRunning, false, p, func() {
					a.SetConfirmTarget(paneID(cp), sid)
					if sid != "" && a.host.RequestRevertMessageFor != nil {
						a.host.RequestRevertMessageFor(sid, m, isLastUser)
					} else if a.host.RequestRevertMessage != nil {
						a.host.RequestRevertMessage(m, isLastUser)
					}
				})
				kit.MiniActionButtonDisabled(paneScopedKey(cp, fmt.Sprintf("edit-%d", m.Id)), icons.Pencil, msgs.ChatEditResendLabel(), editTip, sessionRunning || !isLastUser, false, p, func() {
					if sid != "" && a.host.BeginInlineEditFor != nil {
						a.host.BeginInlineEditFor(sid, m)
					} else if a.host.BeginInlineEdit != nil {
						a.host.BeginInlineEdit(m)
					}
					a.Signals.Notify(kit.DomainChat)
				})
			})
			// 分叉不动原会话，运行中也允许（子会话隐藏分叉按钮，对齐 ForkAction.tsx）。
			if cp == nil || !cp.IsChild() {
				kit.MiniActionButtonDisabled(paneScopedKey(cp, fmt.Sprintf("fork-user-%d", m.Id)), icons.Split, msgs.ChatForkHere(), msgs.ChatForkHere(), false, true, p, func() {
					if sid != "" && a.host.ForkAtMessageFor != nil {
						a.host.ForkAtMessageFor(sid, m)
					} else if a.host.ForkAtMessage != nil {
						a.host.ForkAtMessage(m)
					}
				})
			}
		}
	})
}

// buildReplyActionsFor 完全对齐 Arc 参考图：最新回复常显、历史回复悬停/聚焦平滑淡入，
// 仅保留纯净图标按钮（版本切换 / 复制 / 重试 / 赞 / 踩），将时间戳与耗时速率收进悬停提示，零灰字噪点。
func (a *view) buildReplyActionsFor(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage, hoverTarget ui.Element, targetHovered func() bool, userSeq int, isLastRound bool, turnHovered func() bool, stats *state.TurnFooterStats, sessionRunning bool, p theme.Palette) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	sid := paneSessionID(cp, view)
	_, verTotal := view.TurnVersionInfo(userSeq)
	copiedSig := ui.NewSignal(false)
	feedbackSig := ui.NewSignal(m.Feedback)
	reduced := a.ReduceMotion() || p.Reduced
	alwaysStatic := isLastRound || verTotal >= 2
	var opacityAttr s.Attr
	if !alwaysStatic {
		revealAlpha := anim.AnimateToOrJump(func() float32 {
			fb := feedbackSig.Get()
			copied := copiedSig.Get()
			hov := (targetHovered != nil && targetHovered()) || (turnHovered != nil && turnHovered())
			vis := fb != 0 || hov || hoverTarget.FocusWithin() || copied
			return anim.FadeRevealOpacity(vis)
		}, anim.HoverFadeAnimation(), func() bool { return reduced })
		opacityAttr = ui.LiveOpacity(revealAlpha)
	}

	badge, badgeTip := formatTurnStatsBadgeFor(msgs, stats)
	tipParts := []string{msgs.ChatCopyMessageTooltip()}
	if !m.CreatedAt.IsZero() {
		tipParts = append(tipParts, kit.FormatSentAtFor(msgs, m.CreatedAt, c.Now()))
	}
	if badge != "" {
		tipParts = append(tipParts, badge)
	}
	if badgeTip != "" {
		tipParts = append(tipParts, badgeTip)
	}
	metaTip := strings.Join(tipParts, " · ")

	// 补偿首个 30×30（或 26×26 版本切换）透明图标按钮的内部留白，使首图标光学左缘严格与正文左缘齐平。
	leftOffset := float32(-8)
	if verTotal >= 2 {
		leftOffset = -7
	}
	ui.Row().Key(paneScopedKey(cp, fmt.Sprintf("actions-%d", m.Id))).Style(
		s.Height(30), s.Gap(4), s.Margin(0, 0, 0, leftOffset), s.Align(s.Center), opacityAttr,
	).Children(func() {
		a.buildArcReplyCoreControlsFor(view, cp, m, sid, userSeq, isLastRound, sessionRunning, metaTip, copiedSig, feedbackSig, p)
		hookSID := sid
		if hookSID == "" {
			hookSID = a.CurrentID
		}
		if a.host.OpenHookRunsModal != nil && a.RT != nil && a.RT.ExtBundle != nil && a.RT.ExtBundle.Hooks != nil &&
			a.RT.ExtBundle.Hooks.Records() != nil && len(a.RT.ExtBundle.Hooks.Records().RecentBySession(hookSID)) > 0 {
			kit.MiniActionButtonDisabled(paneScopedKey(cp, fmt.Sprintf("hooks-%d", m.Id)), icons.Webhook, msgs.SettingsNavHooks(), msgs.SettingsNavHooks(), false, false, p, func() {
				a.host.OpenHookRunsModal(hookSID)
				a.focusMainIfPopout(cp)
			})
		}
		if a.RT != nil && a.RT.Plugins != nil {
			a.RT.Plugins.BuildReplyActions(p, sid)
		}
	})
	a.buildExternalTurnFooterFor(cp, sid, m.Id, p)
}

func (a *view) copyMiniButtonWithTipFor(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage, tip string, copiedSig *ui.Signal[bool], p theme.Palette) {
	msgs := locales.In(ui.Current().Locale())
	if tip == "" {
		tip = msgs.ChatCopyMessageTooltip()
	}
	kit.CopyIconButton(p, kit.CopyButtonSpec{
		Key: paneScopedKey(cp, fmt.Sprintf("copy-%d", m.Id)), Label: msgs.CommonCopy(), Tooltip: tip,
		TextFunc: func() string { return a.formatMessageForCopy(view, cp, m) },
		Copied:   copiedSig, Size: 30, IconSize: 15, Radius: p.RBtn,
	})
}
