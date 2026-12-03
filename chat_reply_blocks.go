// chat_reply_blocks.go 渲染助手 Markdown 正文段、可折叠思考过程块与自动重试状态行。
package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/markdown"
)

// buildReplySegment 画一段回复正文与操作栏，返回流式 Markdown 是否已经完全淡入。
func (a *app) buildReplySegment(c *ui.Context, view *sessionView, m *chatMessage, showActions bool, stats *turnFooterStats, sessionRunning bool, p palette) bool {
	col := ui.Column(c.Key(fmt.Sprintf("msg-%d", m.id))).FillWidth().Gap(4)
	revealed := true
	col.Children(func() {
		if m.text != "" {
			if !m.done || m.pace != nil {
				m.streamed = true
			}
			a.configureMarkdownOptions(c, &a.md, p, a.currentSessionCWD(), m.id)
			now := c.Now()
			shown, wake := m.replyPrefix(now, a.reduceMotion(c))
			paced := shown < len(m.text)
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
			caughtUp := a.buildGrowingReply(c, view, fmt.Sprintf("grow-%d", m.id), !m.done || paced, func() ui.Element {
				// 在父容器创建之后指定 key，Stream 和 View 在同一处接续淡入。
				key := c.Key(fmt.Sprintf("md-%d", m.id))
				if m.done && !paced {
					body = markdown.View(key, m.text, &a.md)
				} else {
					body = markdown.Stream(key, m.text[:shown], &a.md)
				}
				return body
			})
			revealed = m.done && !paced && markdown.Revealed(body) && caughtUp
			if revealed && m.streamed && !m.replyRevealedOnce && len(m.text) >= replyChunkMinBytes &&
				(view.listState.AtEnd() || view.scrollState.Y <= 1) {
				m.replyRevealedOnce = true
				c.AnimationFrame()
			}
		}
		if showActions && strings.TrimSpace(m.text) != "" {
			if revealed {
				a.buildReplyActions(c, m, col, false, stats, sessionRunning, p)
			} else {
				// 流式淡入收尾期间先占住与操作栏等高的透明槽，避免淡入完成后突然撑高 30dp 把对话往上顶。
				ui.Box(c.Key(fmt.Sprintf("actions-slot-%d", m.id))).Height(26)
			}
		}
	})
	return revealed
}

// buildThinkingBlock 对齐旧 Plume ThinkingBlock.tsx + LiveThought.tsx + FlowRow.tsx：
// - 极简无框 24px 流水行：Brain 图标 + 阶梯扫光词与秒数（进行中）/ 「思考了 N 秒」（完成后）+ 紧跟箭头；
// - 默认收起，展开后是左侧 2px 细竖线缩进 + 限高滚动 + Markdown 渲染。
func (a *app) buildThinkingBlock(c *ui.Context, view *sessionView, m *chatMessage, live bool, p palette) {
	msgs := locales.In(c.Locale())
	stateKey := fmt.Sprintf("think-%d", m.id)
	open := view.isGroupOpen(stateKey) || m.thinkingOpen

	var summaryText string
	var elapsedText string
	if live {
		var elapsed time.Duration
		if !m.thinkingStartedAt.IsZero() {
			elapsed = max(time.Duration(0), c.Now().Sub(m.thinkingStartedAt))
			c.After(250 * time.Millisecond)
			elapsedText = formatElapsed(elapsed)
		}
		summaryText = liveThinkingWordFor(msgs, elapsed)
	} else {
		summaryText = thoughtDurationLabelFor(msgs, m.thinkingDurationMs)
	}

	reduced := a.reduceMotion(c)
	ui.Column(c.Key("think-wrap-" + stateKey)).FillWidth().Children(func() {
		hdr := ui.ButtonBase(c.Key("think-hdr-" + stateKey)).AlignSelf(ui.Start).MaxWidthPercent(100).Height(24).
			Padding(0).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(msgs.ChatThinkingLabel(summaryText))
		fg := p.inkFaint
		if hdr.Hovered() {
			fg = p.inkMuted
		}
		p.hover(hdr).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).MaxWidthPercent(100).Children(func() {
				ui.Icon(c, iconBrain).Size(13, 13).TextColor(fg).Shrink(0)
				if live {
					plumeRollText(c, "think-word-"+stateKey, summaryText, summaryText, 13.5, p.inkFaint, p.ink, true, reduced)
					if elapsedText != "" {
						ui.Box(c).Size(2, 2).Radius(1).Background(fg.Alpha(0.45)).Shrink(0)
						ui.Text(c, elapsedText).FontSize(13).TextColor(fg).FontFeatures("tnum").SingleLine().Shrink(0)
					}
				} else {
					ui.Text(c, summaryText).FontSize(13.5).TextColor(fg).SingleLine().Shrink(1).MinWidth(0)
				}
				rotatingChevron(c, open, 12, fg.Alpha(0.80), 0.25, reduced)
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
			view.holdTranscript(c.Now(), shrinking)
			view.setGroupOpen(stateKey, next)
			m.thinkingOpen = next
			if next && live {
				m.thinkingPinned = true
			}
		})

		_, winH := c.Size()
		maxH := float32(320)
		if winH > 0 {
			maxH = min(float32(320), max(float32(140), winH*0.40))
		}
		bodyShown = plumeCollapse(c, "think-body-"+stateKey, open, reduced, func() {
			ui.Box(c).FillWidth().Margin(6, 0, 0, 0).
				BorderWidth(0, 0, 0, 2).BorderColor(p.line).Padding(0, 0, 0, 12).Children(func() {
				if live {
					// 用户手动往上翻离底部超过 24px 时解除贴底锁定，回到底部重新贴底（对齐 ThinkingBlock pinned）。
					if m.thinkingScroll.MaxY > 0 {
						dist := m.thinkingScroll.MaxY - m.thinkingScroll.Y
						if m.thinkingPinned && dist > 24 && !m.thinkingScroll.Scrolling() {
							m.thinkingPinned = false
						} else if !m.thinkingPinned && dist <= 8 {
							m.thinkingPinned = true
						}
					}
					if m.thinkingPinned {
						if a.reduceMotion(c) {
							m.thinkingScroll.Y = math.MaxFloat32
						} else {
							m.thinkingScroll.ScrollTo(0, math.MaxFloat32, ui.Animation{Duration: 150 * time.Millisecond, Ease: easePlumeOut})
						}
					}
				}
				ui.Scroll(c.Key("think-scroll-" + stateKey)).FillWidth().MaxHeight(maxH).TrackScroll(&m.thinkingScroll).
					ScrollbarStyle(plumeScrollbarStyle(p)).Children(func() {
					if live {
						shown, omitted := liveThinkingTail(m.thinking, 16000, 4000)
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							if omitted > 0 {
								ui.Text(c, msgs.ChatThinkingOmitted(omitted)).
									FontSize(12).Italic().TextColor(p.inkFaint)
							}
							ui.Text(c, shown).FontSize(max(float32(12), a.prefs.fontSizeValue()-1)).
								LineHeight(1.5).TextColor(p.inkFaint).Selectable()
						})
					} else {
						a.configureMarkdownOptions(c, &a.thinkingMD, p, a.currentSessionCWD(), m.id)
						a.thinkingMD.Theme = a.thinkingMarkdownTheme(p)
						a.thinkingMD.WrapCode = true
						a.thinkingMD.ShareSelection = true
						markdown.View(c.Key("think-md-"+stateKey), m.thinking, &a.thinkingMD)
					}
				})
			})
		})
	})
}

// liveThinkingWord 对齐旧 Plume LiveThought.tsx 的 LIVE_STEPS 阶梯词（间隔越拉越长，不噪）。
func liveThinkingWord(elapsed time.Duration) string {
	return liveThinkingWordFor(locales.In(i18n.Locale()), elapsed)
}

func liveThinkingWordFor(m locales.Messages, elapsed time.Duration) string {
	ms := elapsed.Milliseconds()
	steps := []struct {
		at   int64
		word func() string
	}{
		{0, m.ChatThinkingPhase0},
		{8_000, m.ChatThinkingPhase1},
		{20_000, m.ChatThinkingPhase2},
		{40_000, m.ChatThinkingPhase3},
		{70_000, m.ChatThinkingPhase4},
		{110_000, m.ChatThinkingPhase5},
	}
	last := len(steps) - 1
	if ms >= steps[last].at {
		round := int((ms - steps[last].at) / 20_000)
		return steps[1+((last-1+round)%last)].word()
	}
	idx := 0
	for idx < last && ms >= steps[idx+1].at {
		idx++
	}
	return steps[idx].word()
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
func (a *app) buildRetryRow(c *ui.Context, view *sessionView, m *chatMessage, p palette) {
	msgs := locales.In(c.Locale())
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
				summary = msgs.ChatRetryRecovered(entry.attempt, entry.reason)
			case "stopped":
				if entry.maxTries <= 0 {
					summary = msgs.ChatRetryStoppedUnlimited(entry.attempt, entry.reason)
				} else {
					summary = msgs.ChatRetryStopped(entry.attempt, entry.maxTries, entry.reason)
				}
			default: // waiting
				remSec := int(math.Ceil(max(1.0, entry.deadline.Sub(c.Now()).Seconds())))
				if !entry.deadline.IsZero() {
					c.After(500 * time.Millisecond)
				}
				reason := entry.reason
				if entry.repeated >= 3 {
					reason = msgs.ChatRetryRepeatedReason(entry.repeated, reason)
				}
				if entry.maxTries <= 0 {
					summary = msgs.ChatRetryWaitingUnlimited(entry.attempt, reason, remSec)
				} else {
					summary = msgs.ChatRetryWaiting(entry.attempt, entry.maxTries, reason, remSec)
				}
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
