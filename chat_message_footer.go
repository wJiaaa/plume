// 重试波动行、尾行/续写行、消息操作按钮组及时间/耗时/token 格式化。
package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// buildRetryRow 对齐旧 Plume HiccupRow.tsx：
// 持久保留 waiting（每秒实时倒计时+重复提示）/ recovered / stopped 留痕，无框安静灰字行，带展开详情箭头。
func (a *app) buildRetryRow(c *ui.Context, view *sessionView, m *chatMessage, p palette) {
	entries := m.retries
	// 兼容直接设置 m.retry 而未走 recordRetryWaiting 的调用路径（如旧单测）。
	if len(entries) == 0 && m.retry != nil {
		n := m.retry
		entries = []*retryEntry{{
			outcome:  "waiting",
			attempt:  n.Attempt,
			maxTries: n.MaxAttempts,
			reason:   n.Reason,
			detail:   n.Detail,
			repeated: 1,
			deadline: c.Now().Add(max(time.Second, n.Delay)),
			expanded: m.retryExpanded,
		}}
	}
	if len(entries) == 0 {
		return
	}

	reduced := a.reduceMotion(c)
	retryCol := ui.Column(c.Key(fmt.Sprintf("retry-%d", m.id))).FillWidth().Gap(4)
	retryCol.Children(func() {
		for idx, item := range entries {
			entry := item
			if entry.outcome == "gave_up" {
				continue
			}
			var summary string
			switch entry.outcome {
			case "recovered":
				summary = fmt.Sprintf("重试后已恢复（第 %d 次）· %s", entry.attempt, entry.reason)
			case "stopped":
				summary = fmt.Sprintf("重试已中止（第 %d/%d 次）· %s", entry.attempt, entry.maxTries, entry.reason)
			default: // waiting
				remSec := int(math.Ceil(max(1.0, entry.deadline.Sub(c.Now()).Seconds())))
				if !entry.deadline.IsZero() {
					c.After(500 * time.Millisecond)
				}
				reason := entry.reason
				if entry.repeated >= 3 {
					reason = fmt.Sprintf("连续 %d 次遇到相同错误：%s", entry.repeated, reason)
				}
				summary = fmt.Sprintf("正在重试（第 %d/%d 次）· %s · %ds 后重发", entry.attempt, entry.maxTries, reason, remSec)
			}
			expandable := strings.TrimSpace(entry.detail) != "" && strings.TrimSpace(entry.detail) != strings.TrimSpace(entry.reason)
			rowKey := fmt.Sprintf("retry-%d-%d", m.id, idx)

			renderLead := func() {
				switch entry.outcome {
				case "recovered":
					ui.Icon(c, iconCheckCircle).Size(13, 13).TextColor(p.inkFaint).Shrink(0)
				case "stopped":
					ui.Icon(c, iconCircleStop).Size(13, 13).TextColor(p.inkFaint).Shrink(0)
				default:
					drawStatusSpinner(c, 13, p.inkFaint, reduced)
				}
			}

			var detailShown float32
			if expandable {
				btn := ui.ButtonBase(c.Key(rowKey+"-hdr")).AlignSelf(ui.Start).MaxWidthPercent(100).
					Padding(2, 2).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(summary)
				btn.Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).MaxWidthPercent(100).Children(func() {
						renderLead()
						ui.Text(c, summary).FontSize(13).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine().Shrink(1).MinWidth(0)
						arrowCol := p.inkFaint
						if btn.Hovered() {
							arrowCol = p.inkMuted
						}
						rotatingChevron(c, entry.expanded, 10, arrowCol, 0.25, reduced)
					})
				})
				btn.OnClick(func() {
					shrinking := float32(0)
					if entry.expanded {
						shrinking = detailShown
					}
					view.holdTranscript(c.Now(), shrinking)
					entry.expanded = !entry.expanded
					m.retryExpanded = entry.expanded
				})
			} else {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(2, 2).Children(func() {
					renderLead()
					ui.Text(c, summary).FontSize(13).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine().Shrink(1).MinWidth(0)
				})
			}

			if expandable {
				detailShown = plumeCollapse(c, rowKey+"-detail-collapse", entry.expanded, reduced, func() {
					ui.Scroll(c.Key(rowKey+"-detail")).FillWidth().MaxHeight(160).Radius(p.rBtn).
						Background(p.input).Border(1, p.lineSoft).Children(func() {
						ui.Box(c).FillWidth().Padding(8, 10).Children(func() {
							ui.Text(c, entry.detail).Font("monospace").FontSize(12).LineHeight(1.45).TextColor(p.inkFaint).Selectable()
						})
					})
				})
			}
		}
	})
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

	// 失败态：对齐旧 Plume HiccupRow gave_up 中性卡片（无红字、按 hint 给设置或继续入口，不再叠加重复 ResumeRow）。
	if last.failed != "" {
		card := ui.Column(c.Key(fmt.Sprintf("fail-card-%d", last.id))).FillWidth().MaxWidth(540).
			Padding(12, 14).Gap(6).Radius(p.rCard).Background(p.card).Border(1, p.line)
		card.Children(func() {
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconCircleAlert).Size(15, 15).TextColor(p.inkMuted).Shrink(0)
				ui.Text(c, last.failed).FontSize(13.5).LineHeight(1.45).TextColor(p.inkMuted).Selectable().Grow(1).MinWidth(0)
				if last.failedHint == "check-key" || last.failedHint == "check-model" {
					tip := "前往模型设置检查连接与密钥"
					if last.failedHint == "check-model" {
						tip = "前往设置检查可用模型"
					}
					a.quietIconButton(c, fmt.Sprintf("fail-settings-%d", last.id), iconSettings, "前往设置", tip, p, func() {
						a.settingsSection = secModels
						a.settingsOpen = true
					})
				}
				a.quietIconButton(c, fmt.Sprintf("fail-cont-%d", last.id), iconPlay, "继续", "接着做完没做完的部分", p, a.continueCurrent)
				a.quietIconButton(c, fmt.Sprintf("fail-retry-%d", last.id), iconRotateCcw, "重新生成", "丢掉这次的回答，重新生成", p, func() {
					a.retryConfirm = true
				})
			})
		})
		return
	}

	if last.stopped {
		a.buildResumeRow(c, "已暂停", last.id, p)
	}
}

// buildResumeRow 对齐旧 Plume ResumeRow.tsx：页面上最安静的注脚（20px 轻量图标按钮，重试带确认弹窗）。
func (a *app) buildResumeRow(c *ui.Context, note string, msgID int, p palette) {
	ui.Row(c.Key(fmt.Sprintf("resume-%d", msgID))).Height(24).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, note).FontSize(13).TextColor(p.inkFaint).SingleLine()
		ui.Text(c, "·").FontSize(13).TextColor(p.line).SingleLine()
		a.quietIconButton(c, fmt.Sprintf("resume-cont-%d", msgID), iconPlay, "继续", "接着做完没做完的部分", p, a.continueCurrent)
		a.quietIconButton(c, fmt.Sprintf("resume-retry-%d", msgID), iconRotateCcw, "重新生成", "丢掉这次的回答，重新生成", p, func() {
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
	reveal := fadeRevealPose(hoverTarget.Hovered() || hoverTarget.FocusWithin() || c.Now().Before(m.copiedUntil))
	actions := ui.Row(c.Key(fmt.Sprintf("actions-%d", m.id))).Height(26).Gap(6).AlignItems(ui.Center).
		AnimatePose(reveal, hoverFadeAnimation(a.reduceMotion(c)))
	actions.Children(func() {
		ui.Text(c, formatSentAt(m.createdAt, c.Now())).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").
			Tooltip(m.createdAt.Format("2006/01/02 15:04:05"))
		a.copyMiniButton(c, m, p)
		if m.seq >= 0 {
			undoTip := "撤回并重新编辑"
			if sessionRunning {
				undoTip = "回合进行中，无法撤销"
			}
			a.miniActionButtonDisabled(c, fmt.Sprintf("revert-%d", m.id), iconUndo, "撤回并重新编辑", undoTip, sessionRunning, false, p, func() {
				a.requestRevertMessage(c, m, isLastUser)
			})

			editTip := "编辑并重新发送"
			if sessionRunning {
				editTip = "回合进行中，无法编辑"
			} else if !isLastUser {
				editTip = "只能编辑最后一条消息"
			}
			a.miniActionButtonDisabled(c, fmt.Sprintf("edit-%d", m.id), iconPencil, "编辑并重新发送", editTip, sessionRunning || !isLastUser, false, p, func() {
				a.beginInlineEdit(c, m)
			})

			// 分叉不动原会话，运行中也允许（对齐 ForkAction.tsx：Split 旋转 90°）。
			a.miniActionButtonDisabled(c, fmt.Sprintf("fork-user-%d", m.id), iconSplit, "从这里分叉", "从这里分叉", false, true, p, func() {
				a.forkAtMessage(m)
			})
		}
	})
}

// buildReplyActions 对齐旧 Plume MessageActions.tsx：时间 → 耗时与速率（带明细 Tooltip）→ 复制 → 分叉（移除多余整条引用键，保持克制）。
// turnHovered 为真时（单独成行的收尾页脚所在那一轮正被悬停）也显出来。
func (a *app) buildReplyActions(c *ui.Context, m *chatMessage, hoverTarget ui.Element, turnHovered bool, stats *turnFooterStats, sessionRunning bool, p palette) {
	reveal := fadeRevealPose(turnHovered || hoverTarget.Hovered() || hoverTarget.FocusWithin() || c.Now().Before(m.copiedUntil))
	badge, badgeTip := formatTurnStatsBadge(stats)
	actions := ui.Row(c.Key(fmt.Sprintf("actions-%d", m.id))).Height(26).Gap(6).AlignItems(ui.Center).
		AnimatePose(reveal, hoverFadeAnimation(a.reduceMotion(c)))
	actions.Children(func() {
		ui.Text(c, formatSentAt(m.createdAt, c.Now())).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").
			Tooltip(m.createdAt.Format("2006/01/02 15:04:05"))
		if badge != "" {
			t := ui.Text(c, badge).Font("monospace").FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").Padding(2, 4)
			if badgeTip != "" {
				t.Tooltip(badgeTip)
			}
		}
		a.copyMiniButton(c, m, p)
		if m.seq >= 0 && len(m.toolCalls) == 0 && m.done {
			a.miniActionButtonDisabled(c, fmt.Sprintf("fork-%d", m.id), iconSplit, "从这里分叉", "从这里分叉", false, true, p, func() {
				a.forkAtMessage(m)
			})
		}
	})
}

func formatTurnStatsBadge(stats *turnFooterStats) (badge, tip string) {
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
		lines = append(lines, fmt.Sprintf("这一轮 %s，模型应答 %s，%d 次请求", formatSpan(stats.totalDuration), formatSpan(stats.modelDuration), stats.requestCount))
	}
	if stats.outputTokens > 0 && decode > 0 {
		lines = append(lines, fmt.Sprintf("%d tokens ÷ 纯出字 %s", stats.outputTokens, formatSpan(decode)))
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
	if at.Year() != now.Year() {
		return fmt.Sprintf("%d年%d月%d日 %s", at.Year(), at.Month(), at.Day(), at.Format("15:04"))
	}
	return fmt.Sprintf("%d月%d日 %s", at.Month(), at.Day(), at.Format("15:04"))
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
