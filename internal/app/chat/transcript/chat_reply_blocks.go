// chat_reply_blocks.go 渲染助手 Markdown 正文段、可折叠思考过程块与自动重试状态行。
package transcript

import (
	"fmt"
	"math"
	"plume/internal/app/state/kit"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"

	"plume/internal/app/state"
)

// buildReplySegment 画一段回复正文与操作栏，返回流式 Markdown 是否已经完全淡入。
func (a *view) buildReplySegment(c *ui.Context, view *state.SessionView, m *state.ChatMessage, showActions bool, stats *state.TurnFooterStats, sessionRunning bool, p theme.Palette) bool {
	col := ui.Column(c.Key(fmt.Sprintf("msg-%d", m.Id))).FillWidth().Gap(4)
	revealed := true
	col.Children(func() {
		if m.Text != "" {
			if !m.Done || m.Pace != nil {
				m.Streamed = true
			}
			chatmd.ConfigureMarkdownOptions(a.App, c, &a.Md, p, a.CurrentSessionCWD(), m.Id)
			now := c.Now()
			shown, wake := m.ReplyPrefix(now, a.ReduceMotion(c))
			paced := shown < len(m.Text)
			if !wake.IsZero() {
				// 下一批字就在近两帧内时直接对齐屏幕 vsync（c.AnimationFrame），避免离拍 micro-timer 抖动；
				// 较长等待（如扣着半个拉丁词等释放）仍按精确时刻 c.After 唤醒。
				wait := wake.Sub(now)
				if wait <= 25*time.Millisecond {
					c.AnimationFrame()
				} else {
					c.After(wait)
				}
			}
			var body ui.Element
			// 正文按释放层和第一级弹簧长高（见 buildGrowingReply），追平以前操作栏不出来。
			caughtUp := a.buildGrowingReply(c, view, fmt.Sprintf("grow-%d", m.Id), !m.Done || paced, func() ui.Element {
				// 在父容器创建之后指定 key，Stream 和 View 在同一处接续淡入。
				key := c.Key(fmt.Sprintf("md-%d", m.Id))
				if m.Done && !paced {
					body = markdown.View(key, m.Text, &a.Md)
				} else {
					body = markdown.Stream(key, m.Text[:shown], &a.Md)
				}
				return body
			})
			revealed = m.Done && !paced && markdown.Revealed(body) && caughtUp
			if revealed && m.Streamed && !m.ReplyRevealedOnce && len(m.Text) >= state.ReplyChunkMinBytes &&
				(view.ListState.AtEnd() || view.ScrollState.Y <= 1) {
				m.ReplyRevealedOnce = true
				c.AnimationFrame()
			}
		}
		if showActions && strings.TrimSpace(m.Text) != "" {
			if revealed {
				a.buildReplyActions(c, m, col, false, stats, sessionRunning, p)
			} else {
				// 流式淡入收尾期间先占住与操作栏等高的透明槽，避免淡入完成后突然撑高 30dp 把对话往上顶。
				ui.Box(c.Key(fmt.Sprintf("actions-slot-%d", m.Id))).Height(26)
			}
		}
	})
	return revealed
}

// buildThinkingBlock 对齐旧 Plume ThinkingBlock.tsx + LiveThought.tsx + FlowRow.tsx：
// - 极简无框 24px 流水行：Brain 图标 + 阶梯扫光词与秒数（进行中）/ 「思考了 N 秒」（完成后）+ 紧跟箭头；
// - 默认收起，展开后是左侧 2px 细竖线缩进 + 限高滚动 + Markdown 渲染。
func (a *view) buildThinkingBlock(c *ui.Context, view *state.SessionView, m *state.ChatMessage, live bool, p theme.Palette) {
	msgs := locales.In(c.Locale())
	stateKey := fmt.Sprintf("think-%d", m.Id)
	open := view.IsGroupOpen(stateKey) || m.ThinkingOpen

	var summaryText string
	var elapsedText string
	if live {
		var elapsed time.Duration
		if !m.ThinkingStartedAt.IsZero() {
			elapsed = max(time.Duration(0), c.Now().Sub(m.ThinkingStartedAt))
			c.After(250 * time.Millisecond)
			elapsedText = kit.FormatElapsed(elapsed)
		}
		summaryText = kit.LiveThinkingWordFor(msgs, elapsed)
	} else {
		summaryText = thoughtDurationLabelFor(msgs, m.ThinkingDurationMs)
	}

	reduced := a.ReduceMotion(c)
	ui.Column(c.Key("think-wrap-" + stateKey)).FillWidth().Children(func() {
		hdr := ui.ButtonBase(c.Key("think-hdr-" + stateKey)).AlignSelf(ui.Start).MaxWidthPercent(100).Height(24).
			Padding(0).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(msgs.ChatThinkingLabel(summaryText)).Expanded(open)
		fg := anim.ChevronHoverColor(p, hdr, "think-hdr-fg", hdr.Hovered(), p.InkFaint, p.InkMuted)
		p.Hover(hdr).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).MaxWidthPercent(100).Children(func() {
				ui.Icon(c, icons.Brain).Size(13, 13).TextColor(fg).Shrink(0)
				if live {
					anim.PlumeRollText(c, "think-word-"+stateKey, summaryText, summaryText, 13.5, p.InkFaint, p.Ink, true, reduced)
					if elapsedText != "" {
						ui.Box(c).Size(2, 2).Radius(1).Background(fg.Alpha(0.45)).Shrink(0)
						ui.Text(c, elapsedText).FontSize(13).TextColor(fg).FontFeatures("tnum").SingleLine().Shrink(0)
					}
				} else {
					ui.Text(c, summaryText).FontSize(13.5).TextColor(fg).SingleLine().Shrink(1).MinWidth(0)
				}
				anim.RotatingChevron(c, open, 12, fg.Alpha(0.80), 0.25, reduced)
			})
		})
		// 正文上一帧露出的高度；OnClick 在这次构建完才跑，读得到下面赋的值。
		var bodyShown float32
		hdr.OnClick(func() {
			next := !open
			shrinking := float32(0)
			if !next {
				shrinking = bodyShown
			}
			view.HoldTranscript(c.Now(), shrinking)
			view.SetGroupOpen(stateKey, next)
			m.ThinkingOpen = next
			if next && live {
				m.ThinkingPinned = true
			}
		})

		_, winH := c.Size()
		maxH := float32(320)
		if winH > 0 {
			maxH = min(float32(320), max(float32(140), winH*0.40))
		}
		bodyShown = anim.PlumeCollapse(c, "think-body-"+stateKey, open, reduced, func() {
			ui.Box(c).FillWidth().Margin(6, 0, 0, 0).
				BorderWidth(0, 0, 0, 2).BorderColor(p.Line).Padding(0, 0, 0, 12).Children(func() {
				if live {
					// 用户手动往上翻离底部超过 24px 时解除贴底锁定，回到底部重新贴底（对齐 ThinkingBlock pinned）。
					if m.ThinkingScroll.MaxY > 0 {
						dist := m.ThinkingScroll.MaxY - m.ThinkingScroll.Y
						if m.ThinkingPinned && dist > 24 && !m.ThinkingScroll.Scrolling() {
							m.ThinkingPinned = false
						} else if !m.ThinkingPinned && dist <= 8 {
							m.ThinkingPinned = true
						}
					}
					if m.ThinkingPinned {
						if a.ReduceMotion(c) {
							m.ThinkingScroll.Y = math.MaxFloat32
						} else {
							m.ThinkingScroll.ScrollTo(0, math.MaxFloat32, ui.Animation{Duration: 150 * time.Millisecond, Ease: anim.EasePlumeOut})
						}
					}
				}
				anim.NativeScroll(c, p, "think-scroll-"+stateKey, &m.ThinkingScroll, anim.NativeScrollOptions{
					MaxHeight:   maxH,
					GuardNested: true,
					Reduced:     a.ReduceMotion(c),
					TopInset:    2,
					BottomInset: 2,
				}, func() {
					if live {
						shown, omitted := liveThinkingTail(m.Thinking, 16000, 4000)
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							if omitted > 0 {
								ui.Text(c, msgs.ChatThinkingOmitted(omitted)).
									FontSize(12).Italic().TextColor(p.InkFaint)
							}
							ui.Text(c, shown).FontSize(max(float32(12), a.Prefs.FontSizeValue()-1)).
								LineHeight(1.5).TextColor(p.InkFaint).Selectable()
						})
					} else {
						chatmd.ConfigureMarkdownOptions(a.App, c, &a.ThinkingMD, p, a.CurrentSessionCWD(), m.Id)
						a.ThinkingMD.Theme = chatmd.ThinkingMarkdownTheme(a.App, p)
						a.ThinkingMD.WrapCode = true
						a.ThinkingMD.ShareSelection = true
						markdown.View(c.Key("think-md-"+stateKey), m.Thinking, &a.ThinkingMD)
					}
				})
			})
		})
	})
}

// thoughtDurationLabel 对齐旧 Plume ThinkingBlock.tsx 的 thoughtFor：不满 1 秒不报假数字。
func thoughtDurationLabel(durationMs int64) string {
	return thoughtDurationLabelFor(locales.In(i18n.Locale()), durationMs)
}

func thoughtDurationLabelFor(m locales.Messages, durationMs int64) string {
	if durationMs < 1000 {
		return m.ChatThinkingDurationBrief()
	}
	secs := int(durationMs / 1000)
	if secs < 60 {
		return m.ChatThinkingDurationSec(secs)
	}
	return m.ChatThinkingDurationMinSec(secs/60, secs%60)
}

// liveThinkingTail 对齐旧 Plume ThinkingBlock thinkingTail：流式展开只画最后 keepRunes 字，按 step 对齐换行裁切。
func liveThinkingTail(text string, keepRunes, stepRunes int) (tail string, omitted int) {
	runes := []rune(text)
	if len(runes) <= keepRunes {
		return text, 0
	}
	cut := ((len(runes) - keepRunes + stepRunes - 1) / stepRunes) * stepRunes
	if cut >= len(runes) {
		cut = len(runes) - keepRunes
	}
	// 向前对齐到最近换行，不从句子中间劈开
	for i := cut; i < min(len(runes), cut+200); i++ {
		if runes[i] == '\n' {
			cut = i + 1
			break
		}
	}
	return string(runes[cut:]), cut
}

// buildRetryRow 对齐旧 Plume HiccupRow.tsx：
// 持久保留 waiting（每秒实时倒计时+重复提示）/ recovered / stopped 留痕，无框安静灰字行，带展开详情箭头。
func (a *view) buildRetryRow(c *ui.Context, view *state.SessionView, m *state.ChatMessage, p theme.Palette) {
	msgs := locales.In(c.Locale())
	entries := m.Retries
	// 兼容直接设置 m.retry 而未走 recordRetryWaiting 的调用路径（如旧单测）。
	if len(entries) == 0 && m.Retry != nil {
		n := m.Retry
		entries = []*state.RetryEntry{{
			Outcome:  "waiting",
			Attempt:  n.Attempt,
			MaxTries: n.MaxAttempts,
			Reason:   n.Reason,
			Detail:   n.Detail,
			Repeated: 1,
			Deadline: c.Now().Add(max(time.Second, n.Delay)),
			Expanded: m.RetryExpanded,
		}}
	}
	if len(entries) == 0 {
		return
	}

	reduced := a.ReduceMotion(c)
	retryCol := ui.Column(c.Key(fmt.Sprintf("retry-%d", m.Id))).FillWidth().Gap(4)
	retryCol.Children(func() {
		for idx, item := range entries {
			entry := item
			if entry.Outcome == "gave_up" {
				continue
			}
			var summary string
			switch entry.Outcome {
			case "recovered":
				summary = msgs.ChatRetryRecovered(entry.Attempt, entry.Reason)
			case "stopped":
				if entry.MaxTries <= 0 {
					summary = msgs.ChatRetryStoppedUnlimited(entry.Attempt, entry.Reason)
				} else {
					summary = msgs.ChatRetryStopped(entry.Attempt, entry.MaxTries, entry.Reason)
				}
			default: // waiting
				remSec := int(math.Ceil(max(1.0, entry.Deadline.Sub(c.Now()).Seconds())))
				if !entry.Deadline.IsZero() {
					c.After(500 * time.Millisecond)
				}
				reason := entry.Reason
				if entry.Repeated >= 3 {
					reason = msgs.ChatRetryRepeatedReason(entry.Repeated, reason)
				}
				if entry.MaxTries <= 0 {
					summary = msgs.ChatRetryWaitingUnlimited(entry.Attempt, reason, remSec)
				} else {
					summary = msgs.ChatRetryWaiting(entry.Attempt, entry.MaxTries, reason, remSec)
				}
			}
			expandable := strings.TrimSpace(entry.Detail) != "" && strings.TrimSpace(entry.Detail) != strings.TrimSpace(entry.Reason)
			rowKey := fmt.Sprintf("retry-%d-%d", m.Id, idx)

			renderLead := func() {
				switch entry.Outcome {
				case "recovered":
					ui.Icon(c, icons.CheckCircle).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
				case "stopped":
					ui.Icon(c, icons.CircleStop).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
				default:
					anim.DrawStatusSpinner(c, 13, p.InkFaint, reduced)
				}
			}

			var detailShown float32
			if expandable {
				btn := ui.ButtonBase(c.Key(rowKey+"-hdr")).AlignSelf(ui.Start).MaxWidthPercent(100).
					Padding(2, 2).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(summary).Expanded(entry.Expanded)
				arrowCol := anim.ChevronHoverColor(p, btn, "retry-row-chev-col", btn.Hovered(), p.InkFaint, p.InkMuted)
				btn.Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).MaxWidthPercent(100).Children(func() {
						renderLead()
						ui.Text(c, summary).FontSize(13).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(1).MinWidth(0)
						anim.RotatingChevron(c, entry.Expanded, 10, arrowCol, 0.25, reduced)
					})
				})
				btn.OnClick(func() {
					shrinking := float32(0)
					if entry.Expanded {
						shrinking = detailShown
					}
					view.HoldTranscript(c.Now(), shrinking)
					entry.Expanded = !entry.Expanded
					m.RetryExpanded = entry.Expanded
				})
			} else {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(2, 2).Children(func() {
					renderLead()
					ui.Text(c, summary).FontSize(13).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(1).MinWidth(0)
				})
			}

			if expandable {
				detailShown = anim.PlumeCollapse(c, rowKey+"-detail-collapse", entry.Expanded, reduced, func() {
					anim.NativeScroll(c, p, rowKey+"-detail", nil, anim.NativeScrollOptions{
						MaxHeight:   160,
						GuardNested: true,
						Reduced:     reduced,
						TopInset:    2,
						BottomInset: 2,
					}, func() {
						ui.Box(c).FillWidth().Padding(8, 10).Children(func() {
							ui.Text(c, entry.Detail).Font("monospace").FontSize(12).LineHeight(1.45).TextColor(p.InkFaint).Selectable()
						})
					}).Radius(p.RBtn).Background(p.Input).Border(1, p.LineSoft)
				})
			}
		}
	})
}
