package chat

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/design"
)

const (
	// backToLatestThreshold 对齐旧 Plume follow.ts 的 AWAY_THRESHOLD：距底超过 160px 才显按钮，避免贴底轻滚闪烁。
	backToLatestThreshold float32 = 160
	// transcriptBottomInset 对齐旧 Plume scroll.css 的 --plume-bottom-inset（32px 按钮 + 12px 底距），不压最后一行消息。
	transcriptBottomInset float32 = 44
)

// buildTranscript 画消息流：跟着末尾走，人往上滚时停下，滚离底部时浮出「回到底部」。
// 左右留白对齐旧 Plume 的 .plume-transcript-view：栏窄于 520 时两边 28px；放得开时左边 48px，右边按剩余空间补到 48px。
func (s *State) buildTranscript(c *ui.Context, view *SessionState, p design.Palette) {
	s.md.Theme = s.replyMarkdownTheme(p)
	s.md.WrapCode = true
	s.md.ShareSelection = true
	s.md.Reveal = &markdown.Reveal{
		Unit:    markdown.ByWord,
		CatchUp: 360 * time.Millisecond,
		// 对齐旧 Plume stream-pace.ts 的 FADE。
		Fade: 400 * time.Millisecond,
	}
	messages := view.Messages
	now := c.Now()
	syncReturnToBottom(view, now)
	view.ListState.Key = func(i int) any { return messages[i].ID }
	view.ListState.FollowEnd = true
	view.ListState.FollowAnimation = &ui.Smooth

	wrap := ui.Box(c.Key("transcript-wrap")).Grow(1).MinHeight(0).FillWidth()
	// 用上一帧的宽度算留白，等于旧 Plume 的容器查询。
	width := wrap.Bounds().W
	padLeft, padRight := float32(28), float32(28)
	if width >= 520 {
		padLeft = 48
		padRight = min(max(width-design.ContentMaxWidth-48, 24), 48)
	}
	wrap.Children(func() {
		ui.List(c.Key("transcript-"+view.ID), &view.ListState, len(messages), func(i int) {
			m := messages[i]
			// 回合之间 16px，同一回合里人和回复之间 10px（旧 Plume 的 gap-4、gap-2.5）。
			top := float32(10)
			if m.Mine {
				top = 16
			}
			if i == 0 {
				top = 0
			}
			ui.Row(c).FillWidth().Justify(ui.Center).Padding(top, padRight, 0, padLeft).Children(func() {
				ui.Column(c).Grow(1).MaxWidth(design.ContentMaxWidth).Children(func() {
					if m.Mine {
						buildUserBubble(c, m, p)
					} else {
						s.buildReply(c, m, i == len(messages)-1, p)
					}
				})
			})
		}).Fill().Padding(24, 0, transcriptBottomInset, 0).TrackScroll(&view.ScrollState).Selectable()
		// TrackScroll 在本帧同步推进了 glide；若正好在这一帧自然滑完（glide 已清零），当帧直接落底恢复 FollowEnd，
		// 避免最后几帧流式输出或行高变化让列表停在差几十像素的位置。
		if view.returning && !view.ScrollState.Scrolling() {
			view.returning = false
			view.ListState.ScrollToEnd()
		}

		// 常驻透明居中容器并固定 32px 高度，保证按钮卸掉时父节点不塌陷下移，原地淡出 Exit 留在原像素播完。
		distanceToBottom := view.ScrollState.MaxY - view.ScrollState.Y
		showBack := !view.ListState.AtEnd() && !view.returning && distanceToBottom > backToLatestThreshold
		ui.Row(c.Key("scroll-bottom-wrap")).Absolute().Left(0).Right(0).Bottom(12).Height(32).Justify(ui.Center).PassThrough().Children(func() {
			if !showBack {
				return
			}
			back := ui.ButtonBase(c.Key("scroll-bottom")).Size(32, 32).Radius(p.RBtn).
				Background(p.Float).Center().Cursor(ui.CursorPointer).
				Shadow(0, 4, 14, 0, ui.RGBA(0, 0, 0, 0.18)).Label("回到底部").Tooltip("回到底部").
				Transition(design.BackToLatestTransition())
			borderCol := p.LineFloat
			iconCol := p.InkMuted
			if back.Hovered() {
				borderCol = p.Ink.Alpha(0.15)
				iconCol = p.Ink
			}
			back.Border(1, borderCol)
			back.Children(func() {
				ui.Icon(c, design.IconArrowDown).Size(14, 14).TextColor(iconCol).Transition(motion.HoverColors())
			})
			reduced := c.Preferences().ReduceMotion
			back.OnClick(func() {
				returnToBottom(view, now, reduced)
			})
		})
	})
}

// returnToBottom 启动点「回到底部」后的 420ms 平滑滑行；减少动态效果或已在底部时一步到位。
func returnToBottom(view *SessionState, now time.Time, reduced bool) {
	if reduced || view.ListState.AtEnd() || view.ScrollState.MaxY-view.ScrollState.Y <= 1 {
		view.returning = false
		view.ListState.ScrollToEnd()
		return
	}
	view.returning = true
	view.returnEndAt = now.Add(design.ReturnGlideDuration)
	view.returnGoal = view.ScrollState.MaxY
	view.ScrollState.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: design.ReturnGlideDuration,
		Ease:     design.EaseOutCubic,
	})
}

// syncReturnToBottom 在每帧构建列表前同步回底滑行：
// 帧间被用户手势打断（Scrolling 提前变假）则立即放手；切出会话超时回来则直接落底；
// 滑行途中流式输出或行高测量让末尾变动时，按剩余时长重定目标（最后 16ms 内不再重定，交由 TrackScroll 结束后落底）。
func syncReturnToBottom(view *SessionState, now time.Time) {
	if !view.returning {
		return
	}
	if !view.ScrollState.Scrolling() {
		if !now.Before(view.returnEndAt) || view.ListState.AtEnd() {
			view.ListState.ScrollToEnd()
		}
		view.returning = false
		return
	}
	if math.Abs(float64(view.ScrollState.MaxY-view.returnGoal)) <= 1 {
		return
	}
	remaining := view.returnEndAt.Sub(now)
	if remaining <= 16*time.Millisecond {
		return
	}
	view.returnGoal = view.ScrollState.MaxY
	view.ScrollState.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: remaining,
		Ease:     design.EaseOutCubic,
	})
}

// buildUserBubble 对齐旧 Plume 的 UserBubble：靠右、最宽 75%、无描边。
// 刚发出的从右边中点轻轻放大上浮落定，字首帧就是实色。
func buildUserBubble(c *ui.Context, m *Message, p design.Palette) {
	row := ui.Column(c.Key(fmt.Sprintf("msg-%d", m.ID))).FillWidth().AlignItems(ui.End)
	if !m.SentAt.IsZero() {
		from := ui.Pose{}
		if c.Now().Sub(m.SentAt) < freshWindow {
			from = ui.Pose{Y: 8, Scale: 0.96}
		}
		row.TransformOrigin(1, 0.5)
		design.AnimateFrom(c, row, from, ui.Pose{}, ui.Animation{Duration: motion.DurationMedium, Ease: motion.EaseOutStrong})
	}
	row.Children(func() {
		// 旧 Plume 是 rounded-2xl（16px）；按钮圆角固定 8px，正好 16。
		ui.Box(c).MaxWidthPercent(75).Padding(10, 16).Radius(min(2*p.RBtn, 16)).Background(p.BubbleUserBg).Children(func() {
			ui.Text(c, m.Text).FontSize(14).LineHeight(24.0 / 14.0).TextColor(p.Ink).Selectable()
		})
		ui.Box(c).Padding(4, 4, 0, 0).Children(func() {
			buildMessageActions(c, m, row, "", p)
		})
	})
}

// buildReply 画回复：流式的 Markdown，在跑时下面是运行行，答完换成悬停才显出的操作行。
func (s *State) buildReply(c *ui.Context, m *Message, isLast bool, p design.Palette) {
	col := ui.Column(c.Key(fmt.Sprintf("msg-%d", m.ID))).FillWidth().Gap(10)
	col.Children(func() {
		var body ui.Element
		if m.Text != "" {
			messageID := m.ID
			s.md.CodeBlock = func(c *ui.Context, b *markdown.CodeBlockView) { s.buildCodeBlock(c, b, p, messageID) }
			key := c.Key(fmt.Sprintf("md-%d", m.ID))
			if m.Done {
				body = markdown.View(key, m.Text, &s.md)
			} else {
				body = markdown.Stream(key, m.Text, &s.md)
			}
		}
		revealed := m.Done && (m.Text == "" || markdown.Revealed(body))
		// 最后几个字还在淡入时仍留着运行行的 24px 占位，淡完的那一帧换成操作行，免得时间跑在正文前面、版面也不抖。
		if !m.Done || (isLast && !revealed) {
			buildRunningIndicator(c, m, p)
			return
		}
		if m.Failed != "" {
			ui.Text(c, "出错了："+m.Failed).FontSize(12.5).TextColor(p.Danger).Selectable()
		} else if m.Stopped {
			ui.Text(c, "已停止").FontSize(12.5).TextColor(p.InkFaint)
		}
		buildMessageActions(c, m, col, replyDurationBadge(m), p)
	})
}

// buildMessageActions 对齐旧 Plume 的 MessageActions：时间 · 耗时 · 复制。悬停整条消息才显出来，不显时也占着 24px。
func buildMessageActions(c *ui.Context, m *Message, hoverTarget ui.Element, badge string, p design.Palette) {
	reveal := ui.Pose{Fade: 1}
	if hoverTarget.Hovered() || c.Now().Before(m.copiedUntil) {
		reveal.Fade = 0
	}
	actions := ui.Row(c.Key(fmt.Sprintf("actions-%d", m.ID))).Height(24).Gap(6).AlignItems(ui.Center).
		AnimatePose(reveal, ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut})
	actions.Children(func() {
		ui.Text(c, formatSentAt(m.CreatedAt, c.Now())).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").
			Tooltip(m.CreatedAt.Format("2006/01/02 15:04:05"))
		if badge != "" {
			ui.Text(c, badge).Font("monospace").FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").Padding(2, 4)
		}
		copyMiniButton(c, m, p)
	})
}

// formatSentAt 对齐旧 Plume 的 formatSentAt：月、日、时刻，年份只在不是今年时才写。
func formatSentAt(at, now time.Time) string {
	if at.Year() != now.Year() {
		return fmt.Sprintf("%d年%d月%d日 %s", at.Year(), at.Month(), at.Day(), at.Format("15:04"))
	}
	return fmt.Sprintf("%d月%d日 %s", at.Month(), at.Day(), at.Format("15:04"))
}

// replyDurationBadge 对齐旧 Plume 的 formatDurationBadge：墙钟耗时 · 按纯出字时间算的 tok/s。
// 只有这次打开后跑的回复有：会话库里还没存计时。
func replyDurationBadge(m *Message) string {
	if m.StartedAt.IsZero() || m.FinishedAt.IsZero() {
		return ""
	}
	total := m.FinishedAt.Sub(m.StartedAt)
	if total <= 0 {
		return ""
	}
	decode := total
	if !m.FirstWordAt.IsZero() && m.FinishedAt.After(m.FirstWordAt) {
		decode = m.FinishedAt.Sub(m.FirstWordAt)
	}
	tokens := m.OutputTokens
	if tokens == 0 {
		tokens = estimateTokens(m.Text)
	}
	if tokens > 0 && decode > 0 {
		return fmt.Sprintf("%s · %.1f tok/s", formatSpan(total), float64(tokens)/decode.Seconds())
	}
	return formatSpan(total)
}

// formatSpan 对齐旧 Plume MessageActions 的 formatSpan：一分钟以内带一位小数。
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

// copyMiniButton 对齐旧 Plume 的 IconButton（24px，图标 12.5）：复制这条消息，复制后 1.5s 显示对勾。
// 复制图标和对勾之间用内容过渡互换（只重绘），到点只重跑一次视图换回来。
func copyMiniButton(c *ui.Context, m *Message, p design.Palette) {
	button := ui.ButtonBase(c.Key(fmt.Sprintf("copy-%d", m.ID))).Size(24, 24).Radius(p.RBtn).Center().Cursor(ui.CursorPointer).
		Label("复制").Tooltip("复制这条消息").Transition(motion.HoverColors())
	if button.Clicked() {
		mygo.Clipboard.WriteText(m.Text)
		m.copiedUntil = c.Now().Add(1500 * time.Millisecond)
	}
	copied := c.Now().Before(m.copiedUntil)
	if copied {
		c.After(m.copiedUntil.Sub(c.Now()))
	}
	if button.Hovered() {
		button.Background(p.CardHover)
	}
	icon, color := design.IconCopy, p.InkFaint
	if copied {
		icon, color = design.IconCheck, p.Ok
	}
	button.Children(func() {
		ui.Icon(c, icon).Size(12.5, 12.5).TextColor(color).ContentTransition(ui.ContentTransition{})
	})
}
