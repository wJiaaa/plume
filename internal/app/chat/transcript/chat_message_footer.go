// chat_message_footer.go 负责轮次统计计算、消息操作栏、续跑提示及时间/Token 格式化。
package transcript

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	chatrun "plume/internal/app/chat/running"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/workflow"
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

// buildTranscriptTail 在转录最底部统一画运行行（RunningRow）或停下/失败续写行（去重，绝不双出继续按钮）。
func (a *view) buildTranscriptTail(c *ui.Context, view *state.SessionView, turnMsgs []*state.ChatMessage, last *state.ChatMessage, running, revealed bool, p theme.Palette) {
	if last == nil {
		if running {
			return
		}
		m := locales.In(c.Locale())
		if note := resumeNoteForStoppedTurn(m, view, nil); note != "" {
			a.buildResumeRow(c, note, 0, p)
		}
		return
	}
	if running || !last.Done || !revealed {
		chatrun.BuildRunningIndicator(a.App, c, view, turnMsgs, last, p)
		return
	}

	m := locales.In(c.Locale())
	// 失败态：对齐旧 Plume HiccupRow gave_up 中性卡片（无红字、按 hint 给设置或继续入口，不再叠加重复 ResumeRow）。
	if last.Failed != "" {
		card := ui.Column(c.Key(fmt.Sprintf("fail-card-%d", last.Id))).FillWidth().MaxWidth(540).
			Padding(12, 14).Gap(6).Radius(p.RCard).Background(p.Card).Border(1, p.Line)
		card.Children(func() {
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.CircleAlert).Size(15, 15).TextColor(p.InkMuted).Shrink(0)
				ui.Text(c, last.Failed).FontSize(13.5).LineHeight(1.45).TextColor(p.InkMuted).Selectable().Grow(1).MinWidth(0)
				if last.FailedHint == "check-key" || last.FailedHint == "check-model" {
					tip := m.ChatOpenSettingsCheckKey()
					if last.FailedHint == "check-model" {
						tip = m.ChatOpenSettingsCheckModel()
					}
					a.quietIconButton(c, fmt.Sprintf("fail-settings-%d", last.Id), icons.Settings, m.ChatGoToSettings(), tip, p, func() {
						a.SettingsSection = state.SecModels
						a.SettingsOpen = true
					})
				}
				a.quietIconButton(c, fmt.Sprintf("fail-cont-%d", last.Id), icons.Play, m.ChatContinue(), m.ChatContinueTooltip(), p, a.Bus.ContinueCurrent)
				a.quietIconButton(c, fmt.Sprintf("fail-retry-%d", last.Id), icons.RotateCcw, m.RetryConfirmButton(), m.ChatRegenerateTooltip(), p, func() {
					a.RetryConfirm = true
				})
			})
		})
		return
	}

	if note := resumeNoteForStoppedTurn(m, view, last); note != "" {
		a.buildResumeRow(c, note, last.Id, p)
	}
}

// resumeNoteForStoppedTurn 根据持久化的 TurnStop 与末尾消息状态映射安静的停机恢复文案（对齐 HowItStopped）。
func resumeNoteForStoppedTurn(m locales.Messages, view *state.SessionView, last *state.ChatMessage) string {
	if view != nil && view.LastStop != nil {
		switch view.LastStop.Reason {
		case session.StopReasonDone, "":
			// 正常结束不画 ResumeRow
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
	return ""
}

// buildResumeRow 对齐旧 Plume ResumeRow.tsx：页面上最安静的注脚（20px 轻量图标按钮，重试带确认弹窗）。
func (a *view) buildResumeRow(c *ui.Context, note string, msgID int, p theme.Palette) {
	m := locales.In(c.Locale())
	ui.Row(c.Key(fmt.Sprintf("resume-%d", msgID))).FillWidth().Height(24).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, note).FontSize(13).TextColor(p.InkFaint).SingleLine().Shrink(1).MinWidth(0).Tooltip(note)
		ui.Text(c, "·").FontSize(13).TextColor(p.Line).SingleLine().Shrink(0)
		a.quietIconButton(c, fmt.Sprintf("resume-cont-%d", msgID), icons.Play, m.ChatContinue(), m.ChatContinueTooltip(), p, a.Bus.ContinueCurrent)
		a.quietIconButton(c, fmt.Sprintf("resume-retry-%d", msgID), icons.RotateCcw, m.RetryConfirmButton(), m.ChatRegenerateTooltip(), p, func() {
			a.RetryConfirm = true
		})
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

// buildUserMessageActions 对齐旧 Plume UserBubble.tsx：
// 顺序：时间 → 复制 → 撤回 → 编辑 → 分叉；悬停或键盘焦点落入时显现，按钮 26×26、间距 6px。
func (a *view) buildUserMessageActions(c *ui.Context, m *state.ChatMessage, hoverTarget ui.Element, isLastUser, sessionRunning bool, p theme.Palette) {
	msgs := locales.In(c.Locale())
	reveal := anim.FadeRevealPose(hoverTarget.Hovered() || hoverTarget.FocusWithin() || c.Now().Before(m.CopiedUntil))
	actions := anim.AnimatePoseOrInstant(
		ui.Row(c.Key(fmt.Sprintf("actions-%d", m.Id))).Height(26).Gap(6).AlignItems(ui.Center),
		reveal, anim.HoverFadeAnimation(), a.ReduceMotion(c),
	)
	actions.Children(func() {
		if !m.CreatedAt.IsZero() {
			ui.Text(c, kit.FormatSentAtFor(msgs, m.CreatedAt, c.Now())).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").
				Tooltip(m.CreatedAt.Format("2006/01/02 15:04:05"))
		}
		a.copyMiniButton(c, m, p)
		if m.Seq >= 0 {
			undoTip := msgs.ChatRevertEditLabel()
			if sessionRunning {
				undoTip = msgs.ChatRevertDisabledRunning()
			}
			kit.MiniActionButtonDisabled(c, fmt.Sprintf("revert-%d", m.Id), icons.Undo, msgs.ChatRevertEditLabel(), undoTip, sessionRunning, false, p, func() {
				a.Bus.RequestRevertMessage(c, m, isLastUser)
			})

			editTip := msgs.ChatEditResendLabel()
			if sessionRunning {
				editTip = msgs.ChatEditDisabledRunning()
			} else if !isLastUser {
				editTip = msgs.ChatEditDisabledNotLast()
			}
			kit.MiniActionButtonDisabled(c, fmt.Sprintf("edit-%d", m.Id), icons.Pencil, msgs.ChatEditResendLabel(), editTip, sessionRunning || !isLastUser, false, p, func() {
				a.Bus.BeginInlineEdit(c, m)
			})

			// 分叉不动原会话，运行中也允许（对齐 ForkAction.tsx：Split 旋转 90°）。
			kit.MiniActionButtonDisabled(c, fmt.Sprintf("fork-user-%d", m.Id), icons.Split, msgs.ChatForkHere(), msgs.ChatForkHere(), false, true, p, func() {
				a.Bus.ForkAtMessage(m)
			})
		}
	})
}

// buildReplyActions 对齐旧 Plume MessageActions.tsx：时间 → 耗时与速率（带明细 Tooltip）→ 复制 → 分叉（移除多余整条引用键，保持克制）。
// turnHovered 为真时（单独成行的收尾页脚所在那一轮正被悬停）也显出来。
func (a *view) buildReplyActions(c *ui.Context, m *state.ChatMessage, hoverTarget ui.Element, turnHovered bool, stats *state.TurnFooterStats, sessionRunning bool, p theme.Palette) {
	msgs := locales.In(c.Locale())
	reveal := anim.FadeRevealPose(turnHovered || hoverTarget.Hovered() || hoverTarget.FocusWithin() || c.Now().Before(m.CopiedUntil))
	badge, badgeTip := formatTurnStatsBadgeFor(msgs, stats)
	actions := anim.AnimatePoseOrInstant(
		ui.Row(c.Key(fmt.Sprintf("actions-%d", m.Id))).Height(26).Gap(6).AlignItems(ui.Center),
		reveal, anim.HoverFadeAnimation(), a.ReduceMotion(c),
	)
	actions.Children(func() {
		if !m.CreatedAt.IsZero() {
			ui.Text(c, kit.FormatSentAtFor(msgs, m.CreatedAt, c.Now())).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").
				Tooltip(m.CreatedAt.Format("2006/01/02 15:04:05"))
		}
		if badge != "" {
			t := ui.Text(c, badge).Font("monospace").FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").Padding(2, 4)
			if badgeTip != "" {
				t.Tooltip(badgeTip)
			}
		}
		a.copyMiniButton(c, m, p)
		if a.Bus.OpenHookRunsModal != nil && a.AgentRuntime.ExtBundle != nil && a.AgentRuntime.ExtBundle.Hooks != nil &&
			a.AgentRuntime.ExtBundle.Hooks.Records() != nil && len(a.AgentRuntime.ExtBundle.Hooks.Records().RecentBySession(a.CurrentID)) > 0 {
			kit.MiniActionButtonDisabled(c, fmt.Sprintf("hooks-%d", m.Id), icons.Webhook, msgs.SettingsNavHooks(), msgs.SettingsNavHooks(), false, false, p, func() {
				a.Bus.OpenHookRunsModal(a.CurrentID)
			})
		}
		if m.Seq >= 0 && len(m.ToolCalls) == 0 && m.Done {
			kit.MiniActionButtonDisabled(c, fmt.Sprintf("fork-%d", m.Id), icons.Split, msgs.ChatForkHere(), msgs.ChatForkHere(), false, true, p, func() {
				a.Bus.ForkAtMessage(m)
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

func (a *view) copyMiniButton(c *ui.Context, m *state.ChatMessage, p theme.Palette) {
	msgs := locales.In(c.Locale())
	copyText := workflow.RenderChoicesForCopy(m.Text)
	if m.Mine {
		copyText = m.SpokenText()
	}
	kit.CopyIconButton(c, p, kit.CopyButtonSpec{
		Key:      fmt.Sprintf("copy-%d", m.Id),
		Label:    msgs.CommonCopy(),
		Tooltip:  msgs.ChatCopyMessageTooltip(),
		Text:     copyText,
		Until:    &m.CopiedUntil,
		Size:     26,
		IconSize: 12.5,
		Radius:   p.RBtn,
	})
}
