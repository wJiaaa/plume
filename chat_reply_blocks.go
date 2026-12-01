// 助手正文 Markdown 流式分段渲染与无框思考过程折叠块。
package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// buildReplySegment 画一段回复正文与操作栏，返回流式 Markdown 是否已经完全淡入。
func (a *app) buildReplySegment(c *ui.Context, m *chatMessage, showActions bool, stats *turnFooterStats, sessionRunning bool, p palette) bool {
	col := ui.Column(c.Key(fmt.Sprintf("msg-%d", m.id))).FillWidth().Gap(4)
	revealed := true
	col.Children(func() {
		if m.text != "" {
			a.configureMarkdownOptions(c, &a.md, p, a.currentSessionCWD(), m.id)
			key := c.Key(fmt.Sprintf("md-%d", m.id))
			now := c.Now()
			// 原文变短（改写、重来）就按新的一条算。
			if m.pace != nil && len(m.text) < m.pace.seenBytes {
				m.pace = nil
			}
			if m.pace == nil {
				m.pace = &streamPace{}
				if m.done {
					// 打开会话时已经写完的回复原样出现，不重放。
					m.pace.present(m.text, now)
				}
			}
			m.pace.plan(m.text, now)
			holdWord := m.pace.holdsWord(now, !m.done)
			shown := m.pace.shownBytes(m.text, now, holdWord)
			paced := shown < len(m.text)
			if paced {
				// 下一个字放出的时刻再画一帧；扣着半个词时，到点放掉它也要一帧。
				wake := m.pace.nextBirth(m.pace.cut(now))
				if holdWord {
					release := m.pace.releaseAt()
					if wake.IsZero() || release.Before(wake) {
						wake = release
					}
				}
				if !wake.IsZero() {
					c.After(max(time.Millisecond, wake.Sub(now)))
				}
			}
			var body ui.Element
			// 写完后剩下的字照常放完再换成静态视图：两者同一个 key，淡入接着演。
			if m.done && !paced {
				body = markdown.View(key, m.text, &a.md)
			} else {
				body = markdown.Stream(key, m.text[:shown], &a.md)
			}
			revealed = m.done && !paced && markdown.Revealed(body)
		}
		if showActions && revealed && strings.TrimSpace(m.text) != "" {
			a.buildReplyActions(c, m, col, false, stats, sessionRunning, p)
		}
	})
	return revealed
}

// buildThinkingBlock 对齐旧 Plume ThinkingBlock.tsx + LiveThought.tsx + FlowRow.tsx：
// - 极简无框 24px 流水行：Brain 图标 + 阶梯扫光词与秒数（进行中）/ 「思考了 N 秒」（完成后）+ 紧跟箭头；
// - 默认收起，展开后是左侧 2px 细竖线缩进 + 限高滚动 + Markdown 渲染。
func (a *app) buildThinkingBlock(c *ui.Context, view *sessionView, m *chatMessage, live bool, p palette) {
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
		summaryText = liveThinkingWord(elapsed)
	} else {
		summaryText = thoughtDurationLabel(m.thinkingDurationMs)
	}

	reduced := a.reduceMotion(c)
	ui.Column(c.Key("think-wrap-" + stateKey)).FillWidth().Children(func() {
		hdr := ui.ButtonBase(c.Key("think-hdr-" + stateKey)).AlignSelf(ui.Start).MaxWidthPercent(100).Height(24).
			Padding(0).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("思考过程：" + summaryText)
		fg := p.inkFaint
		if hdr.Hovered() {
			fg = p.inkMuted
		}
		p.hover(hdr).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).MaxWidthPercent(100).Children(func() {
				ui.Icon(c, iconBrain).Size(13, 13).TextColor(fg).Shrink(0)
				if live {
					plumeRollText(c, "think-word-"+stateKey, summaryText, 13.5, p.inkFaint, p.ink, true, reduced)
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
						m.thinkingScroll.ScrollTo(0, math.MaxFloat32, ui.Animation{})
					}
				}
				ui.Scroll(c.Key("think-scroll-" + stateKey)).FillWidth().MaxHeight(maxH).TrackScroll(&m.thinkingScroll).
					ScrollbarStyle(plumeScrollbarStyle(p)).Children(func() {
					if live {
						shown, omitted := liveThinkingTail(m.thinking, 16000, 4000)
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							if omitted > 0 {
								ui.Text(c, fmt.Sprintf("前面还有 %d 字，想完后可看全文", omitted)).
									FontSize(12).Italic().TextColor(p.inkFaint)
							}
							ui.Text(c, shown).FontSize(max(float32(12), a.prefs.fontSizeValue()-1)).
								LineHeight(1.5).TextColor(p.inkFaint).Selectable()
						})
					} else {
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
	ms := elapsed.Milliseconds()
	steps := []struct {
		at   int64
		word string
	}{
		{0, "正在思考"},
		{8_000, "琢磨一下"},
		{20_000, "头脑风暴中"},
		{40_000, "理理思路"},
		{70_000, "掂量掂量"},
		{110_000, "想想怎么办"},
	}
	last := len(steps) - 1
	if ms >= steps[last].at {
		round := int((ms - steps[last].at) / 20_000)
		return steps[1+((last-1+round)%last)].word
	}
	idx := 0
	for idx < last && ms >= steps[idx+1].at {
		idx++
	}
	return steps[idx].word
}

// thoughtDurationLabel 对齐旧 Plume ThinkingBlock.tsx 的 thoughtFor：不满 1 秒不报假数字。
func thoughtDurationLabel(durationMs int64) string {
	if durationMs < 1000 {
		return "思考了一会儿"
	}
	secs := int(durationMs / 1000)
	if secs < 60 {
		return fmt.Sprintf("思考了 %d 秒", secs)
	}
	return fmt.Sprintf("思考了 %d 分 %d 秒", secs/60, secs%60)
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
