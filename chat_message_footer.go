// chat_message_footer.go 负责轮次统计计算、消息操作栏、续跑提示及时间/Token 格式化。
package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

func computeTurnStats(turnMsgs []*chatMessage) *turnFooterStats {
	if len(turnMsgs) == 0 {
		return nil
	}
	var firstStart, lastEnd, prevEnd time.Time
	var halted time.Duration
	var modelSum, decodeSum time.Duration
	var outTokens, reqCount int
	for _, m := range turnMsgs {
		if !m.startedAt.IsZero() {
			if firstStart.IsZero() || m.startedAt.Before(firstStart) {
				firstStart = m.startedAt
			}
			// 若上一步曾暂停或失败，扣掉人回来点「继续」前的等待空窗（对齐 turns.ts Clock.halted）。
			if !prevEnd.IsZero() && m.startedAt.After(prevEnd) {
				if gap := m.startedAt.Sub(prevEnd); gap > 30*time.Second {
					halted += gap
				}
			}
		}
		if !m.finishedAt.IsZero() {
			if lastEnd.IsZero() || m.finishedAt.After(lastEnd) {
				lastEnd = m.finishedAt
			}
			if m.stopped || m.failed != "" {
				prevEnd = m.finishedAt
			} else {
				prevEnd = time.Time{}
			}
		}
		if !m.startedAt.IsZero() && !m.finishedAt.IsZero() && m.finishedAt.After(m.startedAt) {
			reqCount++
			dur := m.finishedAt.Sub(m.startedAt)
			modelSum += dur
			if !m.firstWordAt.IsZero() && m.finishedAt.After(m.firstWordAt) {
				decodeSum += m.finishedAt.Sub(m.firstWordAt)
			} else {
				decodeSum += dur
			}
		}
		if m.outputTokens > 0 {
			outTokens += m.outputTokens
		} else if strings.TrimSpace(m.text) != "" {
			outTokens += estimateTokens(m.text)
		}
	}
	if firstStart.IsZero() || lastEnd.IsZero() || !lastEnd.After(firstStart) {
		return nil
	}
	total := lastEnd.Sub(firstStart) - halted
	if total < modelSum {
		total = modelSum
	}
	return &turnFooterStats{
		totalDuration:  total,
		modelDuration:  modelSum,
		decodeDuration: decodeSum,
		outputTokens:   outTokens,
		requestCount:   reqCount,
	}
}

// buildTranscriptTail 在转录最底部统一画运行行（RunningRow）或停下/失败续写行（去重，绝不双出继续按钮）。
func (a *app) buildTranscriptTail(c *ui.Context, view *sessionView, turnMsgs []*chatMessage, last *chatMessage, running, revealed bool, p palette) {
	if last == nil {
		return
	}
	if running || !last.done || !revealed {
		a.buildRunningIndicator(c, view, turnMsgs, last, p)
		return
	}

	m := locales.In(c.Locale())
	// 失败态：对齐旧 Plume HiccupRow gave_up 中性卡片（无红字、按 hint 给设置或继续入口，不再叠加重复 ResumeRow）。
	if last.failed != "" {
		card := ui.Column(c.Key(fmt.Sprintf("fail-card-%d", last.id))).FillWidth().MaxWidth(540).
			Padding(12, 14).Gap(6).Radius(p.rCard).Background(p.card).Border(1, p.line)
		card.Children(func() {
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconCircleAlert).Size(15, 15).TextColor(p.inkMuted).Shrink(0)
				ui.Text(c, last.failed).FontSize(13.5).LineHeight(1.45).TextColor(p.inkMuted).Selectable().Grow(1).MinWidth(0)
				if last.failedHint == "check-key" || last.failedHint == "check-model" {
					tip := m.ChatOpenSettingsCheckKey()
					if last.failedHint == "check-model" {
						tip = m.ChatOpenSettingsCheckModel()
					}
					a.quietIconButton(c, fmt.Sprintf("fail-settings-%d", last.id), iconSettings, m.ChatGoToSettings(), tip, p, func() {
						a.settingsSection = secModels
						a.settingsOpen = true
					})
				}
				a.quietIconButton(c, fmt.Sprintf("fail-cont-%d", last.id), iconPlay, m.ChatContinue(), m.ChatContinueTooltip(), p, a.continueCurrent)
				a.quietIconButton(c, fmt.Sprintf("fail-retry-%d", last.id), iconRotateCcw, m.RetryConfirmButton(), m.ChatRegenerateTooltip(), p, func() {
					a.retryConfirm = true
				})
			})
		})
		return
	}

	if last.stopped {
		a.buildResumeRow(c, m.ChatPaused(), last.id, p)
	}
}

// buildResumeRow 对齐旧 Plume ResumeRow.tsx：页面上最安静的注脚（20px 轻量图标按钮，重试带确认弹窗）。
func (a *app) buildResumeRow(c *ui.Context, note string, msgID int, p palette) {
	m := locales.In(c.Locale())
	ui.Row(c.Key(fmt.Sprintf("resume-%d", msgID))).Height(24).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, note).FontSize(13).TextColor(p.inkFaint).SingleLine()
		ui.Text(c, "·").FontSize(13).TextColor(p.line).SingleLine()
		a.quietIconButton(c, fmt.Sprintf("resume-cont-%d", msgID), iconPlay, m.ChatContinue(), m.ChatContinueTooltip(), p, a.continueCurrent)
		a.quietIconButton(c, fmt.Sprintf("resume-retry-%d", msgID), iconRotateCcw, m.RetryConfirmButton(), m.ChatRegenerateTooltip(), p, func() {
			a.retryConfirm = true
		})
	})
}

func (a *app) quietIconButton(c *ui.Context, key string, icon *ui.SVG, label, tip string, p palette, onClick func()) {
	iconButton(c, p, iconButtonSpec{
		key:      key,
		icon:     icon,
		label:    label,
		tooltip:  tip,
		size:     20,
		iconSize: 11,
		radius:   p.rSM,
		onClick:  onClick,
	})
}

// buildUserMessageActions 对齐旧 Plume UserBubble.tsx：
// 顺序：时间 → 复制 → 撤回 → 编辑 → 分叉；悬停或键盘焦点落入时显现，按钮 26×26、间距 6px。
func (a *app) buildUserMessageActions(c *ui.Context, m *chatMessage, hoverTarget ui.Element, isLastUser, sessionRunning bool, p palette) {
	msgs := locales.In(c.Locale())
	reveal := fadeRevealPose(hoverTarget.Hovered() || hoverTarget.FocusWithin() || c.Now().Before(m.copiedUntil))
	actions := animatePoseOrInstant(
		ui.Row(c.Key(fmt.Sprintf("actions-%d", m.id))).Height(26).Gap(6).AlignItems(ui.Center),
		reveal, hoverFadeAnimation(), a.reduceMotion(c),
	)
	actions.Children(func() {
		if !m.createdAt.IsZero() {
			ui.Text(c, formatSentAtFor(msgs, m.createdAt, c.Now())).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").
				Tooltip(m.createdAt.Format("2006/01/02 15:04:05"))
		}
		a.copyMiniButton(c, m, p)
		if m.seq >= 0 {
			undoTip := msgs.ChatRevertEditLabel()
			if sessionRunning {
				undoTip = msgs.ChatRevertDisabledRunning()
			}
			a.miniActionButtonDisabled(c, fmt.Sprintf("revert-%d", m.id), iconUndo, msgs.ChatRevertEditLabel(), undoTip, sessionRunning, false, p, func() {
				a.requestRevertMessage(c, m, isLastUser)
			})

			editTip := msgs.ChatEditResendLabel()
			if sessionRunning {
				editTip = msgs.ChatEditDisabledRunning()
			} else if !isLastUser {
				editTip = msgs.ChatEditDisabledNotLast()
			}
			a.miniActionButtonDisabled(c, fmt.Sprintf("edit-%d", m.id), iconPencil, msgs.ChatEditResendLabel(), editTip, sessionRunning || !isLastUser, false, p, func() {
				a.beginInlineEdit(c, m)
			})

			// 分叉不动原会话，运行中也允许（对齐 ForkAction.tsx：Split 旋转 90°）。
			a.miniActionButtonDisabled(c, fmt.Sprintf("fork-user-%d", m.id), iconSplit, msgs.ChatForkHere(), msgs.ChatForkHere(), false, true, p, func() {
				a.forkAtMessage(m)
			})
		}
	})
}

// buildReplyActions 对齐旧 Plume MessageActions.tsx：时间 → 耗时与速率（带明细 Tooltip）→ 复制 → 分叉（移除多余整条引用键，保持克制）。
// turnHovered 为真时（单独成行的收尾页脚所在那一轮正被悬停）也显出来。
func (a *app) buildReplyActions(c *ui.Context, m *chatMessage, hoverTarget ui.Element, turnHovered bool, stats *turnFooterStats, sessionRunning bool, p palette) {
	msgs := locales.In(c.Locale())
	reveal := fadeRevealPose(turnHovered || hoverTarget.Hovered() || hoverTarget.FocusWithin() || c.Now().Before(m.copiedUntil))
	badge, badgeTip := formatTurnStatsBadgeFor(msgs, stats)
	actions := animatePoseOrInstant(
		ui.Row(c.Key(fmt.Sprintf("actions-%d", m.id))).Height(26).Gap(6).AlignItems(ui.Center),
		reveal, hoverFadeAnimation(), a.reduceMotion(c),
	)
	actions.Children(func() {
		if !m.createdAt.IsZero() {
			ui.Text(c, formatSentAtFor(msgs, m.createdAt, c.Now())).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").
				Tooltip(m.createdAt.Format("2006/01/02 15:04:05"))
		}
		if badge != "" {
			t := ui.Text(c, badge).Font("monospace").FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").Padding(2, 4)
			if badgeTip != "" {
				t.Tooltip(badgeTip)
			}
		}
		a.copyMiniButton(c, m, p)
		if m.seq >= 0 && len(m.toolCalls) == 0 && m.done {
			a.miniActionButtonDisabled(c, fmt.Sprintf("fork-%d", m.id), iconSplit, msgs.ChatForkHere(), msgs.ChatForkHere(), false, true, p, func() {
				a.forkAtMessage(m)
			})
		}
	})
}

func formatTurnStatsBadge(stats *turnFooterStats) (badge, tip string) {
	return formatTurnStatsBadgeFor(locales.In(i18n.Locale()), stats)
}

func formatTurnStatsBadgeFor(m locales.Messages, stats *turnFooterStats) (badge, tip string) {
	if stats == nil || stats.totalDuration <= 0 {
		return "", ""
	}
	decode := stats.decodeDuration
	if decode <= 0 {
		decode = stats.totalDuration
	}
	if stats.outputTokens > 0 && decode > 0 {
		badge = fmt.Sprintf("%s · %.1f tok/s", formatSpan(stats.totalDuration), float64(stats.outputTokens)/decode.Seconds())
	} else {
		badge = formatSpan(stats.totalDuration)
	}
	var lines []string
	if stats.modelDuration > 0 && stats.requestCount > 0 {
		lines = append(lines, m.ChatTurnMetaSummary(formatSpan(stats.totalDuration), formatSpan(stats.modelDuration), stats.requestCount))
	}
	if stats.outputTokens > 0 && decode > 0 {
		lines = append(lines, m.ChatTurnMetaDecode(stats.outputTokens, formatSpan(decode)))
	}
	return badge, strings.Join(lines, "\n")
}

func (a *app) miniActionButton(c *ui.Context, key string, icon *ui.SVG, tip string, p palette, onClick func()) {
	a.miniActionButtonDisabled(c, key, icon, tip, tip, false, false, p, onClick)
}

func (a *app) miniActionButtonDisabled(c *ui.Context, key string, icon *ui.SVG, label, tip string, disabled, rotate90 bool, p palette, onClick func()) {
	iconButton(c, p, iconButtonSpec{
		key:      key,
		icon:     icon,
		label:    label,
		tooltip:  tip,
		size:     26,
		iconSize: 12.5,
		radius:   p.rBtn,
		disabled: disabled,
		rotate90: rotate90,
		onClick:  onClick,
	})
}

// formatSentAt 对齐旧 Plume 的 formatSentAt：月、日、时刻，年份只在不是今年时才写。
func formatSentAt(at, now time.Time) string {
	return formatSentAtFor(locales.In(i18n.Locale()), at, now)
}

func formatSentAtFor(m locales.Messages, at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	if at.Year() != now.Year() {
		return m.ChatDateWithYear(at, at.Format("15:04"))
	}
	return m.ChatDateThisYear(at, at.Format("15:04"))
}

func formatSpan(d time.Duration) string {
	seconds := d.Seconds()
	if seconds < 60 {
		return fmt.Sprintf("%.1fs", seconds)
	}
	whole := int(seconds)
	minutes := whole / 60
	if minutes >= 60 {
		return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
	}
	return fmt.Sprintf("%dm %02ds", minutes, whole%60)
}

func formatElapsed(d time.Duration) string {
	total := max(0, int(d.Seconds()))
	minutes := total / 60
	if minutes >= 60 {
		return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
	}
	if minutes > 0 {
		return fmt.Sprintf("%dm %02ds", minutes, total%60)
	}
	return fmt.Sprintf("%ds", total)
}

func formatTokens(n int) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", float64(n)/1_000_000_000)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	}
	return fmt.Sprintf("%d", n)
}

func (a *app) copyMiniButton(c *ui.Context, m *chatMessage, p palette) {
	msgs := locales.In(c.Locale())
	copyIconButton(c, p, copyButtonSpec{
		key:      fmt.Sprintf("copy-%d", m.id),
		label:    msgs.CommonCopy(),
		tooltip:  msgs.ChatCopyMessageTooltip(),
		text:     m.text,
		until:    &m.copiedUntil,
		size:     26,
		iconSize: 12.5,
		radius:   p.rBtn,
	})
}
