// chat_message_footer.go 负责轮次统计计算、消息操作栏、续跑提示及时间/Token 格式化。
package transcript

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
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
	var halted time.Duration
	var modelSum, decodeSum time.Duration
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
	total := lastEnd.Sub(firstStart) - halted
	if total < modelSum {
		total = modelSum
	}
	return &state.TurnFooterStats{
		TotalDuration:  total,
		ModelDuration:  modelSum,
		DecodeDuration: decodeSum,
		OutputTokens:   outTokens,
		RequestCount:   reqCount,
	}
}

// buildTranscriptTailFor 在目标窗格转录最底部统一画运行行或停下/失败续写行（按会话 ID 派发续跑/重试）。
func (a *view) buildTranscriptTailFor(c *ui.Context, view *state.SessionView, cp *pane.ChatPane, turnMsgs []*state.ChatMessage, last *state.ChatMessage, running, revealed bool, p theme.Palette) {
	sid := paneSessionID(cp, view)
	hasBgWork := cards.HasBlockingBackgroundWork(a.App, sid)
	aborted := isTurnAbortedOrCanceled(view, last)
	var continueAction func()
	if !hasBgWork {
		continueAction = func() {
			if sid != "" && a.host.ContinueSession != nil {
				a.host.ContinueSession(sid)
			} else if a.host.ContinueCurrent != nil {
				a.host.ContinueCurrent()
			}
		}
	}
	var retryAction func()
	if !aborted {
		retryAction = func() {
			a.SetConfirmTarget(paneID(cp), sid)
			a.Overlays.RetryConfirm = true
		}
	}
	if last == nil {
		if running {
			return
		}
		m := locales.In(c.Locale())
		if note := resumeNoteForStoppedTurn(m, view, nil); note != "" {
			a.buildResumeRowFor(c, cp, note, 0, p, continueAction, retryAction)
		}
		return
	}
	if running || !last.Done || !revealed {
		chatrun.BuildRunningIndicatorFor(a.App, c, view, cp, turnMsgs, last, p)
		return
	}

	m := locales.In(c.Locale())
	// 失败态：对齐 Arc .chat_error（微透淡红柔边 16px 圆角卡片 + 告警红图标 + 右侧恢复/重试入口）。
	if last.Failed != "" {
		errBg := p.Danger.Alpha(0.05).Over(p.Card)
		errBorder := p.Danger.Alpha(0.26).Over(p.Line)
		card := ui.Column(paneKey(cp, c, fmt.Sprintf("fail-card-%d", last.Id))).FillWidth().MaxWidth(560).
			Padding(12, 14).Gap(6).Radius(p.RCard).Background(errBg).Border(1, errBorder)
		card.Children(func() {
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.CircleAlert).Size(15, 15).TextColor(p.Danger).Shrink(0)
				ui.Text(c, last.Failed).FontSize(13.5).LineHeight(1.45).TextColor(p.Ink).Selectable().Grow(1).MinWidth(0)
				if last.FailedHint == "check-key" || last.FailedHint == "check-model" {
					tip := m.ChatOpenSettingsCheckKey()
					if last.FailedHint == "check-model" {
						tip = m.ChatOpenSettingsCheckModel()
					}
					a.quietIconButton(c, paneScopedKey(cp, fmt.Sprintf("fail-settings-%d", last.Id)), icons.Settings, m.ChatGoToSettings(), tip, p, func() {
						a.Settings.SettingsSection = state.SecModels
						a.Settings.SettingsOpen = true
						if cp != nil && cp.IsPopout() {
							if a.RT.HasDispatch() {
								a.RT.Dispatch(func() {})
							}
							if a.Host.FocusMainWindow != nil {
								a.Host.FocusMainWindow()
							}
						}
					})
				}
				if continueAction != nil {
					a.quietIconButton(c, paneScopedKey(cp, fmt.Sprintf("fail-cont-%d", last.Id)), icons.Play, m.ChatContinue(), m.ChatContinueTooltip(), p, continueAction)
				}
				if retryAction != nil {
					a.quietIconButton(c, paneScopedKey(cp, fmt.Sprintf("fail-retry-%d", last.Id)), icons.RotateCcw, m.RetryConfirmButton(), m.ChatRegenerateTooltip(), p, retryAction)
				}
			})
		})
		return
	}

	if note := resumeNoteForStoppedTurn(m, view, last); note != "" {
		a.buildResumeRowFor(c, cp, note, last.Id, p, continueAction, retryAction)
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
			// 正常结束继续检查待办是否还有未勾项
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
func (a *view) buildResumeRowFor(c *ui.Context, cp *pane.ChatPane, note string, msgID int, p theme.Palette, continueAction, retryAction func()) {
	m := locales.In(c.Locale())
	ui.Row(paneKey(cp, c, fmt.Sprintf("resume-%d", msgID))).FillWidth().Height(24).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, note).FontSize(13).TextColor(p.InkFaint).SingleLine().Shrink(1).MinWidth(0).Tooltip(note)
		if continueAction != nil || retryAction != nil {
			ui.Text(c, "·").FontSize(13).TextColor(p.Line).SingleLine().Shrink(0)
		}
		if continueAction != nil {
			a.quietIconButton(c, paneScopedKey(cp, fmt.Sprintf("resume-cont-%d", msgID)), icons.Play, m.ChatContinue(), m.ChatContinueTooltip(), p, continueAction)
		}
		if retryAction != nil {
			a.quietIconButton(c, paneScopedKey(cp, fmt.Sprintf("resume-retry-%d", msgID)), icons.RotateCcw, m.RetryConfirmButton(), m.ChatRegenerateTooltip(), p, retryAction)
		}
	})
}

func (a *view) quietIconButton(c *ui.Context, key string, icon *ui.SVG, label, tip string, p theme.Palette, onClick func()) {
	kit.IconButton(c, p, kit.IconButtonSpec{
		Key:      key,
		Icon:     icon,
		Label:    label,
		Tooltip:  tip,
		Size:     20,
		IconSize: 11,
		Radius:   p.RSM,
		OnClick:  onClick,
	})
}

// buildUserMessageActionsFor 对齐旧 Plume UserBubble.tsx，所有会话操作优先走目标会话 Bus 槽。
func (a *view) buildUserMessageActionsFor(c *ui.Context, view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage, hoverTarget ui.Element, isLastUser, sessionRunning bool, p theme.Palette) {
	msgs := locales.In(c.Locale())
	sid := paneSessionID(cp, view)
	reveal := anim.FadeRevealPose(hoverTarget.Hovered() || hoverTarget.FocusWithin() || c.Now().Before(m.CopiedUntil))
	actions := anim.AnimatePoseOrInstant(
		ui.Row(paneKey(cp, c, fmt.Sprintf("actions-%d", m.Id))).Height(30).Gap(6).AlignItems(ui.Center),
		reveal, anim.HoverFadeAnimation(), a.ReduceMotion(c),
	)
	actions.Children(func() {
		if !m.CreatedAt.IsZero() {
			ui.Text(c, kit.FormatSentAtFor(msgs, m.CreatedAt, c.Now())).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").
				Tooltip(m.CreatedAt.Format("2006/01/02 15:04:05"))
		}
		a.copyMiniButtonFor(c, view, cp, m, p)
		if m.Seq >= 0 {
			undoTip := msgs.ChatRevertEditLabel()
			if sessionRunning {
				undoTip = msgs.ChatRevertDisabledRunning()
			}
			kit.MiniActionButtonDisabled(c, paneScopedKey(cp, fmt.Sprintf("revert-%d", m.Id)), icons.Undo, msgs.ChatRevertEditLabel(), undoTip, sessionRunning, false, p, func() {
				a.SetConfirmTarget(paneID(cp), sid)
				if sid != "" && a.host.RequestRevertMessageFor != nil {
					a.host.RequestRevertMessageFor(c, sid, m, isLastUser)
				} else if a.host.RequestRevertMessage != nil {
					a.host.RequestRevertMessage(c, m, isLastUser)
				}
			})

			editTip := msgs.ChatEditResendLabel()
			if sessionRunning {
				editTip = msgs.ChatEditDisabledRunning()
			} else if !isLastUser {
				editTip = msgs.ChatEditDisabledNotLast()
			}
			kit.MiniActionButtonDisabled(c, paneScopedKey(cp, fmt.Sprintf("edit-%d", m.Id)), icons.Pencil, msgs.ChatEditResendLabel(), editTip, sessionRunning || !isLastUser, false, p, func() {
				if sid != "" && a.host.BeginInlineEditFor != nil {
					a.host.BeginInlineEditFor(c, sid, m)
				} else if a.host.BeginInlineEdit != nil {
					a.host.BeginInlineEdit(c, m)
				}
			})

			// 分叉不动原会话，运行中也允许（子会话隐藏分叉按钮，对齐 ForkAction.tsx）。
			if cp == nil || !cp.IsChild() {
				kit.MiniActionButtonDisabled(c, paneScopedKey(cp, fmt.Sprintf("fork-user-%d", m.Id)), icons.Split, msgs.ChatForkHere(), msgs.ChatForkHere(), false, true, p, func() {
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
func (a *view) buildReplyActionsFor(c *ui.Context, view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage, hoverTarget ui.Element, userSeq int, isLastRound, turnHovered bool, stats *state.TurnFooterStats, sessionRunning bool, p theme.Palette) {
	msgs := locales.In(c.Locale())
	sid := paneSessionID(cp, view)
	_, verTotal := view.TurnVersionInfo(userSeq)
	alwaysShow := isLastRound || verTotal >= 2 || m.Feedback != 0
	visible := alwaysShow || turnHovered || hoverTarget.Hovered() || hoverTarget.FocusWithin() || c.Now().Before(m.CopiedUntil)
	reveal := anim.FadeRevealPose(visible)
	badge, badgeTip := formatTurnStatsBadgeFor(msgs, stats)
	var tipParts []string
	tipParts = append(tipParts, msgs.ChatCopyMessageTooltip())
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

	actions := anim.AnimatePoseOrInstant(
		ui.Row(paneKey(cp, c, fmt.Sprintf("actions-%d", m.Id))).Height(30).Gap(4).Margin(0, 0, 0, -4).AlignItems(ui.Center),
		reveal, anim.HoverFadeAnimation(), a.ReduceMotion(c),
	)
	actions.Children(func() {
		a.buildArcReplyCoreControlsFor(c, view, cp, m, sid, userSeq, isLastRound, sessionRunning, metaTip, p)
		hookSID := sid
		if hookSID == "" {
			hookSID = a.CurrentID
		}
		if a.host.OpenHookRunsModal != nil && a.RT != nil && a.RT.ExtBundle != nil && a.RT.ExtBundle.Hooks != nil &&
			a.RT.ExtBundle.Hooks.Records() != nil && len(a.RT.ExtBundle.Hooks.Records().RecentBySession(hookSID)) > 0 {
			kit.MiniActionButtonDisabled(c, paneScopedKey(cp, fmt.Sprintf("hooks-%d", m.Id)), icons.Webhook, msgs.SettingsNavHooks(), msgs.SettingsNavHooks(), false, false, p, func() {
				a.host.OpenHookRunsModal(hookSID)
				if cp != nil && cp.IsPopout() {
					if a.RT.HasDispatch() {
						a.RT.Dispatch(func() {})
					}
					if a.Host.FocusMainWindow != nil {
						a.Host.FocusMainWindow()
					}
				}
			})
		}
	})
}

func formatTurnStatsBadge(stats *state.TurnFooterStats) (badge, tip string) {
	return formatTurnStatsBadgeFor(locales.In(i18n.Locale()), stats)
}

func formatTurnStatsBadgeFor(m locales.Messages, stats *state.TurnFooterStats) (badge, tip string) {
	if stats == nil || stats.TotalDuration <= 0 {
		return "", ""
	}
	decode := stats.DecodeDuration
	if decode <= 0 {
		decode = stats.TotalDuration
	}
	if stats.OutputTokens > 0 && decode > 0 {
		badge = fmt.Sprintf("%s · %.1f tok/s", kit.FormatSpan(stats.TotalDuration), float64(stats.OutputTokens)/decode.Seconds())
	} else {
		badge = kit.FormatSpan(stats.TotalDuration)
	}
	var lines []string
	if stats.ModelDuration > 0 && stats.RequestCount > 0 {
		lines = append(lines, m.ChatTurnMetaSummary(kit.FormatSpan(stats.TotalDuration), kit.FormatSpan(stats.ModelDuration), stats.RequestCount))
	}
	if stats.OutputTokens > 0 && decode > 0 {
		lines = append(lines, m.ChatTurnMetaDecode(stats.OutputTokens, kit.FormatSpan(decode)))
	}
	return badge, strings.Join(lines, "\n")
}

func (a *view) copyMiniButtonFor(c *ui.Context, view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage, p theme.Palette) {
	a.copyMiniButtonWithTipFor(c, view, cp, m, locales.In(c.Locale()).ChatCopyMessageTooltip(), p)
}

func (a *view) copyMiniButtonWithTipFor(c *ui.Context, view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage, tip string, p theme.Palette) {
	msgs := locales.In(c.Locale())
	if tip == "" {
		tip = msgs.ChatCopyMessageTooltip()
	}
	copyText := a.formatMessageForCopy(view, cp, m)
	kit.CopyIconButton(c, p, kit.CopyButtonSpec{
		Key:      paneScopedKey(cp, fmt.Sprintf("copy-%d", m.Id)),
		Label:    msgs.CommonCopy(),
		Tooltip:  tip,
		Text:     copyText,
		Until:    &m.CopiedUntil,
		Size:     30,
		IconSize: 15,
		Radius:   p.RBtn,
	})
}
