package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/llm"
)

// freshWindow 内发生的变化才播入场：消息流是 List，行滚出再滚回来会重新构建，不能每次都重播。
const freshWindow = 400 * time.Millisecond

const (
	// backToLatestThreshold 对齐旧 Plume follow.ts 的 AWAY_THRESHOLD：距底超过 160px 才显按钮，避免贴底轻滚闪烁。
	backToLatestThreshold float32 = 160
	// transcriptBottomInset 对齐旧 Plume scroll.css 的 --plume-bottom-inset（32px 按钮 + 12px 底距），不压最后一行消息。
	transcriptBottomInset float32 = 44
)

// 对话区：消息流、思考块、重试行、问题导航、运行行和输入框（含排队、附件、引文、思考档位与上下文圆环）。
// 欢迎页在 welcome.go。

// buildChatPane 画右边的对话卡片：没有消息时是欢迎页，有了是消息流加底部输入框。
func (a *app) buildChatPane(c *ui.Context, p palette) {
	view := a.currentView()
	ui.Column(c.Key("chat-pane")).Grow(1).MinWidth(0).FillHeight().Background(p.shell).Bind(&a.chatPaneHandle).Children(func() {
		if a.errorText != "" {
			ui.Row(c.Key("error-banner")).FillWidth().Padding(8, 16).Gap(8).AlignItems(ui.Center).Background(p.danger.Alpha(0.10)).
				Transition(motion.Collapse()).Children(func() {
				ui.Text(c, a.errorText).FontSize(12.5).TextColor(p.danger).Selectable().Grow(1).MinWidth(0)
				dismiss := ui.ButtonBase(c.Key("error-dismiss")).Size(22, 22).Radius(p.rSM).Center().Cursor(ui.CursorPointer).Label("关闭提示")
				dismiss.Children(func() {
					ui.Icon(c, iconClose).Size(12, 12).TextColor(p.danger)
				})
				dismiss.OnClick(func() { a.errorText = "" })
			})
		}
		switch {
		case view != nil && view.loading:
			ui.Box(c).Grow(1)
		case view == nil || len(view.messages) == 0:
			a.buildWelcome(c, p)
		default:
			a.buildTranscript(c, view, p)
			a.buildComposer(c, p, false)
		}
	})
}

// chatColumnInsets 给出对话列宽 width 下消息流和输入框共用的左右留白，两者靠同一组数在任何栏宽下都左右对齐。
// 栏窄于 520 时问题导航贴边，两边对称 28；放得开时左边留 48 给问题导航，右边按剩余空间在 24 到 48 之间补齐，
// 栏宽够放正文上限加两侧 48 时正文居中。旧 Plume 的输入框固定左右 24，栏宽小于 maxW+96 时会和正文错开，这里不照搬。
func chatColumnInsets(width, maxW float32) (left, right float32) {
	if width < 520 {
		return 28, 28
	}
	return 48, min(max(width-maxW-48, 24), 48)
}

// buildTranscript 画消息流：跟着末尾走，人往上滚时停下，滚离底部时浮出「回到底部」，右侧浮出问题导航。
func (a *app) buildTranscript(c *ui.Context, view *sessionView, p palette) {
	a.md.Theme = a.replyMarkdownTheme(p)
	a.md.WrapCode = true
	a.md.ShareSelection = true
	a.md.Reveal = &markdown.Reveal{
		Unit:    markdown.ByWord,
		CatchUp: 360 * time.Millisecond,
		Fade:    400 * time.Millisecond,
	}
	messages := view.messages
	now := c.Now()
	a.syncReturnToBottom(view, now)
	view.listState.Key = func(i int) any { return messages[i].id }
	view.listState.FollowEnd = true
	view.listState.FollowAnimation = &ui.Smooth

	// 定位最后一条用户消息，只允许编辑最后一条用户消息（对齐旧版行为）。
	lastUserIdx := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].mine {
			lastUserIdx = i
			break
		}
	}

	maxW := a.chatMaxWidth()
	wrap := ui.Box(c.Key("transcript-wrap")).Grow(1).MinHeight(0).FillWidth()
	width := wrap.Bounds().W
	padLeft, padRight := chatColumnInsets(width, maxW)
	wrap.Children(func() {
		ui.List(c.Key("transcript-"+view.id), &view.listState, len(messages), func(i int) {
			m := messages[i]
			top := float32(10)
			if m.mine {
				top = 16
			}
			if i == 0 {
				top = 0
			}
			ui.Row(c).FillWidth().Justify(ui.Center).Padding(top, padRight, 0, padLeft).Children(func() {
				ui.Column(c).Grow(1).MaxWidth(maxW).Children(func() {
					if m.mine {
						a.buildUserBubble(c, m, i == lastUserIdx, view.cancel != nil, p)
					} else {
						a.buildReply(c, m, i == len(messages)-1, view.cancel != nil, p)
					}
				})
			})
		}).Fill().Padding(24, 0, transcriptBottomInset, 0).TrackScroll(&view.scrollState).Selectable()
		if view.returning && !view.scrollState.Scrolling() {
			view.returning = false
			view.listState.ScrollToEnd()
		}

		// 右侧缘问题导航（>= 2 个用户提问时显示），直接复用 MyGo ListState.ScrollTo 跳转。
		a.buildQuestionNav(c, view, p)

		// 常驻透明居中容器并固定 32px 高度，保证按钮卸掉时父节点不塌陷下移，原地淡出 Exit 留在原像素播完。
		distanceToBottom := view.scrollState.MaxY - view.scrollState.Y
		showBack := !view.listState.AtEnd() && !view.returning && distanceToBottom > backToLatestThreshold
		ui.Row(c.Key("scroll-bottom-wrap")).Absolute().Left(0).Right(0).Bottom(12).Height(32).Justify(ui.Center).PassThrough().Children(func() {
			if !showBack {
				return
			}
			back := ui.ButtonBase(c.Key("scroll-bottom")).Size(32, 32).Radius(p.rBtn).
				Background(p.float).Center().Cursor(ui.CursorPointer).
				Shadow(0, 4, 14, 0, ui.RGBA(0, 0, 0, 0.18)).Label("回到底部").Tooltip("回到底部").
				Transition(backToLatestTransition())
			borderCol := p.lineFloat
			iconCol := p.inkMuted
			if back.Hovered() {
				borderCol = p.ink.Alpha(0.15)
				iconCol = p.ink
			}
			back.Border(1, borderCol)
			back.Children(func() {
				ui.Icon(c, iconArrowDown).Size(14, 14).TextColor(iconCol).Transition(motion.HoverColors())
			})
			reduced := a.reduceMotion(c)
			back.OnClick(func() {
				a.returnToBottom(view, now, reduced)
			})
		})
	})
}

// buildQuestionNav 在对话列右侧缘渲染轻量问题导航条：平时是几条细短刻度，悬停展开提问清单，点击直接 ScrollTo 定位。
func (a *app) buildQuestionNav(c *ui.Context, view *sessionView, p palette) {
	type qItem struct {
		msgIdx int
		label  string
	}
	var questions []qItem
	for i, m := range view.messages {
		if !m.mine {
			continue
		}
		text := strings.TrimSpace(m.text)
		if idx := strings.IndexAny(text, "\r\n"); idx >= 0 {
			text = strings.TrimSpace(text[:idx])
		}
		if text == "" && len(m.images) > 0 {
			text = "[图片消息]"
		}
		if r := []rune(text); len(r) > 26 {
			text = string(r[:26]) + "…"
		}
		questions = append(questions, qItem{msgIdx: i, label: text})
	}
	if len(questions) < 2 {
		return
	}
	firstVis, lastVis := view.listState.Visible()
	rail := ui.Box(c.Key("question-nav-rail")).Absolute().Right(8).Top(24).ZIndex(15)
	expanded := rail.Hovered() || a.questionNavExpanded
	rail.Children(func() {
		if !expanded {
			ui.Column(c.Key("qnav-ticks")).Padding(6, 4).Gap(5).AlignItems(ui.End).Children(func() {
				limit := min(len(questions), 18)
				for i := range limit {
					q := questions[i]
					active := q.msgIdx >= firstVis && q.msgIdx <= lastVis
					w := float32(10)
					col := p.inkFaint.Alpha(0.35)
					if active {
						w = 16
						col = p.accent
					}
					ui.Box(c).Size(w, 2.5).Radius(1.25).Background(col)
				}
			})
			return
		}
		card := ui.Column(c.Key("qnav-panel")).Width(220).MaxHeight(320).Padding(6).Radius(p.rCard).
			Background(p.float).Border(1, p.lineFloat).Gap(2).Clip().
			Transition(motion.Popover())
		a.applyDialogShadow(card, p)
		card.Children(func() {
			ui.Row(c).FillWidth().Padding(2, 6, 4, 6).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, iconListOrdered).Size(12.5, 12.5).TextColor(p.inkMuted)
				ui.Text(c, fmt.Sprintf("问题导航（%d）", len(questions))).FontSize(11.5).FontWeight(500).TextColor(p.inkMuted)
			})
			ui.Scroll(c.Key("qnav-scroll")).MaxHeight(276).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Gap(1).Children(func() {
					for idx, q := range questions {
						item := q
						active := item.msgIdx >= firstVis && item.msgIdx <= lastVis
						btn := ui.ButtonBase(c.Key(fmt.Sprintf("qnav-item-%d", item.msgIdx))).FillWidth().Height(26).
							Padding(0, 8).Radius(p.rSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).
							Label(fmt.Sprintf("跳转到第 %d 个问题：%s", idx+1, item.label))
						bg := ui.Transparent
						fg := p.inkMuted
						if active {
							fg = p.ink
							bg = p.cardHover
						} else if btn.Hovered() {
							fg = p.ink
							bg = p.cardHover.Alpha(0.7)
						}
						btn.Background(bg).Transition(motion.HoverColors()).Children(func() {
							ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Text(c, fmt.Sprintf("%d", idx+1)).FontSize(11).TextColor(p.inkFaint).FontFeatures("tnum").Shrink(0)
								ui.Text(c, item.label).FontSize(12).TextColor(fg).SingleLine().Grow(1).MinWidth(0)
							})
						})
						btn.OnClick(func() {
							view.returning = false
							view.listState.HoldPlace()
							view.listState.ScrollTo(item.msgIdx, ui.Start)
						})
					}
				})
			})
		})
	})
}

// returnToBottom 启动点「回到底部」后的 420ms 平滑滑行；减少动态效果或已在底部时一步到位。
func (a *app) returnToBottom(view *sessionView, now time.Time, reduced bool) {
	if reduced || view.listState.AtEnd() || view.scrollState.MaxY-view.scrollState.Y <= 1 {
		view.returning = false
		view.listState.ScrollToEnd()
		return
	}
	view.returning = true
	view.returnEndAt = now.Add(returnGlideDuration)
	view.returnGoal = view.scrollState.MaxY
	view.scrollState.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: returnGlideDuration,
		Ease:     easeOutCubic,
	})
}

// syncReturnToBottom 在每帧构建列表前同步回底滑行。
func (a *app) syncReturnToBottom(view *sessionView, now time.Time) {
	if !view.returning {
		return
	}
	if !view.scrollState.Scrolling() {
		if !now.Before(view.returnEndAt) || view.listState.AtEnd() {
			view.listState.ScrollToEnd()
		}
		view.returning = false
		return
	}
	if math.Abs(float64(view.scrollState.MaxY-view.returnGoal)) <= 1 {
		return
	}
	remaining := view.returnEndAt.Sub(now)
	if remaining <= 16*time.Millisecond {
		return
	}
	view.returnGoal = view.scrollState.MaxY
	view.scrollState.ScrollTo(0, math.MaxFloat32, ui.Animation{
		Duration: remaining,
		Ease:     easeOutCubic,
	})
}

// buildUserBubble 对齐旧 Plume 的 UserBubble：靠右、最宽 75%、无描边，展示图片缩略图与编辑/撤回操作。
func (a *app) buildUserBubble(c *ui.Context, m *chatMessage, isLastUser, sessionRunning bool, p palette) {
	row := ui.Column(c.Key(fmt.Sprintf("msg-%d", m.id))).FillWidth().AlignItems(ui.End)
	if !m.sentAt.IsZero() && !a.reduceMotion(c) {
		from := ui.Pose{}
		if c.Now().Sub(m.sentAt) < freshWindow {
			from = ui.Pose{Y: 8, Scale: 0.96}
		}
		row.TransformOrigin(1, 0.5)
		animateFrom(c, row, from, ui.Pose{}, ui.Animation{Duration: motion.DurationMedium, Ease: motion.EaseOutStrong})
	}
	bodySize := a.prefs.fontSizeValue()
	row.Children(func() {
		if len(m.images) > 0 {
			ui.Row(c).Wrap().Gap(6).Justify(ui.End).Padding(0, 0, 6, 0).MaxWidthPercent(75).Children(func() {
				for idx, img := range m.images {
					if bmp := a.mediaBitmap(img.Path); bmp != nil {
						ui.Box(c.Key(fmt.Sprintf("uimg-%d-%d", m.id, idx))).Size(120, 90).Radius(p.rBtn).
							Border(1, p.lineSoft).Background(p.card).Clip().Children(func() {
							ui.Image(c, bmp).Fill().Fit(ui.Cover)
						})
					} else {
						name := img.Name
						if name == "" {
							name = "图片附件"
						}
						ui.Row(c).Height(26).Padding(0, 8).Gap(5).Radius(p.rSM).Background(p.card).Border(1, p.lineSoft).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, iconImage).Size(12.5, 12.5).TextColor(p.inkMuted)
							ui.Text(c, name).FontSize(12).TextColor(p.inkMuted).SingleLine()
						})
					}
				}
			})
		}
		if m.text != "" {
			ui.Box(c).MaxWidthPercent(75).Padding(10, 16).Radius(min(2*p.rBtn, 16)).Background(p.bubbleUserBg).Children(func() {
				ui.Text(c, m.text).FontSize(bodySize).LineHeight(24.0 / 14.0).TextColor(p.ink).Selectable()
			})
		}
		ui.Box(c).Padding(4, 4, 0, 0).Children(func() {
			a.buildUserMessageActions(c, m, row, isLastUser, sessionRunning, p)
		})
	})
}

// buildReply 画回复：可折叠思考块 + 重试状态行 + 流式 Markdown，在跑时下面是运行行，答完换成操作行与继续/重试入口。
func (a *app) buildReply(c *ui.Context, m *chatMessage, isLast, sessionRunning bool, p palette) {
	col := ui.Column(c.Key(fmt.Sprintf("msg-%d", m.id))).FillWidth().Gap(10)
	col.Children(func() {
		if m.thinking != "" {
			a.buildThinkingBlock(c, m, p)
		}
		if m.retry != nil {
			a.buildRetryRow(c, m, p)
		}
		var body ui.Element
		if m.text != "" {
			messageID := m.id
			a.md.CodeBlock = func(c *ui.Context, b *markdown.CodeBlockView) { a.buildCodeBlock(c, b, p, messageID) }
			key := c.Key(fmt.Sprintf("md-%d", m.id))
			if m.done {
				body = markdown.View(key, m.text, &a.md)
			} else {
				body = markdown.Stream(key, m.text, &a.md)
			}
		}
		if len(m.toolCalls) > 0 {
			a.buildToolGroupCard(c, m, p)
		}
		revealed := m.done && (m.text == "" || markdown.Revealed(body))
		if !m.done || (isLast && !revealed) {
			a.buildRunningIndicator(c, m, p)
			return
		}
		if m.failed != "" {
			ui.Row(c).FillWidth().Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "出错了："+m.failed).FontSize(12.5).TextColor(p.danger).Selectable().Shrink(1).MinWidth(0)
				if isLast && !sessionRunning {
					a.inlineActionChip(c, fmt.Sprintf("fail-cont-%d", m.id), iconPlay, "继续", p, a.continueCurrent)
					a.inlineActionChip(c, fmt.Sprintf("fail-retry-%d", m.id), iconRotateCcw, "重试", p, a.retryLastTurn)
				}
			})
		} else if m.stopped {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "已停止").FontSize(12.5).TextColor(p.inkFaint)
				if isLast && !sessionRunning {
					a.inlineActionChip(c, fmt.Sprintf("stop-cont-%d", m.id), iconPlay, "继续", p, a.continueCurrent)
					a.inlineActionChip(c, fmt.Sprintf("stop-retry-%d", m.id), iconRotateCcw, "重试", p, a.retryLastTurn)
				}
			})
		}
		if isLast || m.text != "" {
			a.buildReplyActions(c, m, col, replyDurationBadge(m), sessionRunning, p)
		}
	})
}

func (a *app) buildThinkingBlock(c *ui.Context, m *chatMessage, p palette) {
	thinkingActive := !m.done && m.text == ""
	label := "已思考"
	if thinkingActive {
		label = "正在思考…"
	}
	box := ui.Column(c.Key(fmt.Sprintf("think-%d", m.id))).FillWidth().Radius(p.rBtn).
		Background(p.card).Border(1, p.lineSoft).Clip()
	box.Children(func() {
		hdr := ui.ButtonBase(c.Key(fmt.Sprintf("think-hdr-%d", m.id))).FillWidth().Height(30).Padding(0, 10).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(label)
		if hdr.Hovered() {
			hdr.Background(p.cardHover)
		}
		hdr.Transition(motion.HoverColors()).Children(func() {
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconSparkles).Size(13, 13).TextColor(p.inkMuted)
				if thinkingActive {
					plumeGlideText(c, label, 12.5, p.inkMuted, p.ink)
				} else {
					ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(p.inkMuted)
				}
				ui.Spacer(c)
				pose := ui.Pose{}
				if m.thinkingOpen {
					pose.Rotate = 90
				}
				ui.Icon(c, iconChevron).Size(12, 12).TextColor(p.inkFaint).
					AnimatePose(pose, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong})
			})
		})
		hdr.OnClick(func() { m.thinkingOpen = !m.thinkingOpen })

		a.collapsibleBlock(c, fmt.Sprintf("think-body-%d", m.id), m.thinkingOpen, func() {
			ui.Box(c).FillWidth().Padding(8, 12, 10, 12).BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft).Children(func() {
				ui.Text(c, m.thinking).FontSize(12.5).LineHeight(1.55).TextColor(p.inkMuted).Selectable()
			})
		})
	})
}

func (a *app) buildRetryRow(c *ui.Context, m *chatMessage, p palette) {
	n := m.retry
	if n == nil {
		return
	}
	summary := fmt.Sprintf("正在重试（第 %d/%d 次）· %s · %.0fs 后重发", n.Attempt, n.MaxAttempts, n.Reason, max(1.0, n.Delay.Seconds()))
	box := ui.Column(c.Key(fmt.Sprintf("retry-%d", m.id))).FillWidth().Radius(p.rBtn).
		Background(p.warning.Alpha(0.08)).Border(1, p.warning.Alpha(0.25)).Clip()
	box.Children(func() {
		btn := ui.ButtonBase(c.Key(fmt.Sprintf("retry-hdr-%d", m.id))).FillWidth().Padding(6, 10).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(summary)
		btn.Children(func() {
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconRotateCcw).Size(13, 13).TextColor(p.warning)
				ui.Text(c, summary).FontSize(12.5).TextColor(p.warning).SingleLine().Grow(1).MinWidth(0)
				if n.Detail != "" {
					ui.Text(c, "详情").FontSize(11.5).TextColor(p.inkFaint)
				}
			})
		})
		if n.Detail != "" {
			btn.OnClick(func() { m.retryExpanded = !m.retryExpanded })
		}
		if m.retryExpanded && n.Detail != "" {
			ui.Box(c).FillWidth().Padding(6, 10, 8, 10).BorderWidth(1, 0, 0, 0).BorderColor(p.warning.Alpha(0.20)).Children(func() {
				ui.Text(c, n.Detail).Font("monospace").FontSize(11.5).TextColor(p.inkMuted).Selectable()
			})
		}
	})
}

func (a *app) inlineActionChip(c *ui.Context, key string, icon *ui.SVG, label string, p palette, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Height(24).Padding(0, 8).Radius(p.rSM).Border(1, p.lineFloat).
		Center().Cursor(ui.CursorPointer).Label(label)
	bg := p.card
	if btn.Hovered() {
		bg = p.cardHover
	}
	btn.Background(bg).Transition(motion.HoverColors()).Children(func() {
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon).Size(11.5, 11.5).TextColor(p.inkMuted)
			ui.Text(c, label).FontSize(12).TextColor(p.ink).SingleLine()
		})
	})
	btn.OnClick(onClick)
}

func (a *app) buildUserMessageActions(c *ui.Context, m *chatMessage, hoverTarget ui.Element, isLastUser, sessionRunning bool, p palette) {
	reveal := ui.Pose{Fade: 1}
	if hoverTarget.Hovered() || c.Now().Before(m.copiedUntil) {
		reveal.Fade = 0
	}
	actions := ui.Row(c.Key(fmt.Sprintf("actions-%d", m.id))).Height(24).Gap(4).AlignItems(ui.Center).
		AnimatePose(reveal, ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut})
	actions.Children(func() {
		ui.Text(c, formatSentAt(m.createdAt, c.Now())).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").
			Tooltip(m.createdAt.Format("2006/01/02 15:04:05"))
		a.copyMiniButton(c, m, p)
		if m.seq >= 0 && !sessionRunning {
			if isLastUser {
				a.miniActionButton(c, fmt.Sprintf("edit-%d", m.id), iconPencil, "编辑重发", p, func() {
					a.beginEditUserMessage(c, m)
				})
			}
			a.miniActionButton(c, fmt.Sprintf("revert-%d", m.id), iconUndo, "撤回", p, func() {
				a.openRevertConfirm(m)
			})
		}
	})
}

func (a *app) buildReplyActions(c *ui.Context, m *chatMessage, hoverTarget ui.Element, badge string, sessionRunning bool, p palette) {
	reveal := ui.Pose{Fade: 1}
	if hoverTarget.Hovered() || c.Now().Before(m.copiedUntil) {
		reveal.Fade = 0
	}
	actions := ui.Row(c.Key(fmt.Sprintf("actions-%d", m.id))).Height(24).Gap(4).AlignItems(ui.Center).
		AnimatePose(reveal, ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut})
	actions.Children(func() {
		ui.Text(c, formatSentAt(m.createdAt, c.Now())).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").
			Tooltip(m.createdAt.Format("2006/01/02 15:04:05"))
		if badge != "" {
			ui.Text(c, badge).Font("monospace").FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum").Padding(2, 4)
		}
		a.copyMiniButton(c, m, p)
		if m.text != "" {
			a.miniActionButton(c, fmt.Sprintf("quote-%d", m.id), iconQuote, "引用到输入框", p, func() {
				a.quoteMessage(c, m)
			})
		}
		if m.seq >= 0 && !sessionRunning {
			a.miniActionButton(c, fmt.Sprintf("fork-%d", m.id), iconGitFork, "从此处分叉会话", p, func() {
				a.forkAtMessage(m)
			})
		}
	})
}

func (a *app) miniActionButton(c *ui.Context, key string, icon *ui.SVG, tip string, p palette, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Size(24, 24).Radius(p.rBtn).Center().Cursor(ui.CursorPointer).
		Label(tip).Tooltip(tip).Transition(motion.HoverColors())
	fg := p.inkFaint
	if btn.Hovered() {
		btn.Background(p.cardHover)
		fg = p.ink
	}
	btn.Children(func() {
		ui.Icon(c, icon).Size(12.5, 12.5).TextColor(fg)
	})
	btn.OnClick(onClick)
}

// formatSentAt 对齐旧 Plume 的 formatSentAt：月、日、时刻，年份只在不是今年时才写。
func formatSentAt(at, now time.Time) string {
	if at.Year() != now.Year() {
		return fmt.Sprintf("%d年%d月%d日 %s", at.Year(), at.Month(), at.Day(), at.Format("15:04"))
	}
	return fmt.Sprintf("%d月%d日 %s", at.Month(), at.Day(), at.Format("15:04"))
}

// replyDurationBadge 对齐旧 Plume 的 formatDurationBadge：墙钟耗时 · 按纯出字时间算的 tok/s。
func replyDurationBadge(m *chatMessage) string {
	if m.startedAt.IsZero() || m.finishedAt.IsZero() {
		return ""
	}
	total := m.finishedAt.Sub(m.startedAt)
	if total <= 0 {
		return ""
	}
	decode := total
	if !m.firstWordAt.IsZero() && m.finishedAt.After(m.firstWordAt) {
		decode = m.finishedAt.Sub(m.firstWordAt)
	}
	tokens := m.outputTokens
	if tokens == 0 {
		tokens = estimateTokens(m.text)
	}
	if tokens > 0 && decode > 0 {
		return fmt.Sprintf("%s · %.1f tok/s", formatSpan(total), float64(tokens)/decode.Seconds())
	}
	return formatSpan(total)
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

const (
	runningRowStall        = 2 * time.Second
	runningStreamStall     = 4 * time.Second
	runningSilentThreshold = 15 * time.Second
	runningPhraseInterval  = 4200 * time.Millisecond
	runningLongPatience    = 45 * time.Second

	charsPerToken  = 3.5
	liveRateWindow = 4 * time.Second
	liveRateSettle = 1200 * time.Millisecond

	streamTraceWidth     = 36
	streamTraceHeight    = 14
	streamTracePxPerSec  = 9.0
	streamTraceSpan      = 4 * time.Second
	streamTraceBin       = 200 * time.Millisecond
	streamTraceFullChars = 60.0
)

var (
	thinkingPhrases = []string{"Thinking", "Mulling", "Turning it over", "Chewing on it", "Working it out", "Pondering"}
	writingPhrases  = []string{"Writing", "Drafting", "Putting it down", "Getting it on paper", "Laying down code"}
	longPhrases     = []string{"Still at it", "This one's stubborn", "Taking its time", "Nearly there", "Wrestling with it"}
)

type rateSample struct {
	at    time.Time
	chars int
}

type textArrival struct {
	at    time.Time
	chars int
}

func estimateTokens(text string) int {
	return int(math.Round(float64(utf8.RuneCountInString(text)) / charsPerToken))
}

func observeReplyProgress(m *chatMessage, now time.Time) {
	if m.runStartedAt.IsZero() {
		m.runStartedAt = now
	}
	chars := utf8.RuneCountInString(m.text)
	if m.progressAt.IsZero() {
		m.progressAt = now
		m.progressLen = len(m.text)
		m.traceChars = chars
	}
	if len(m.text) != m.progressLen {
		m.progressLen = len(m.text)
		m.progressAt = now
		if grew := chars - m.traceChars; grew > 0 {
			m.arrivals = appendTextArrival(m.arrivals, now, grew)
		}
		m.traceChars = chars
	}
	if chars > 0 {
		m.rateSamples = pushRateSample(m.rateSamples, now, chars)
		if rateTrustworthy(m.rateSamples) {
			m.liveRate = rateFrom(m.rateSamples)
		}
	}
}

func appendTextArrival(arrivals []textArrival, now time.Time, chars int) []textArrival {
	cutoff := now.Add(-(streamTraceSpan + streamTraceBin))
	kept := arrivals[:0]
	for _, a := range arrivals {
		if !a.at.Before(cutoff) {
			kept = append(kept, a)
		}
	}
	return append(kept, textArrival{at: now, chars: chars})
}

func pushRateSample(samples []rateSample, at time.Time, chars int) []rateSample {
	if n := len(samples); n > 0 {
		last := samples[n-1]
		if chars < last.chars {
			return []rateSample{{at: at, chars: chars}}
		}
		if !at.After(last.at) {
			samples[n-1] = rateSample{at: at, chars: chars}
			return trimIdleRateHead(samples)
		}
	}
	next := append(samples, rateSample{at: at, chars: chars})
	cutoff := at.Add(-liveRateWindow)
	firstInside := len(next)
	for i, s := range next {
		if !s.at.Before(cutoff) {
			firstInside = i
			break
		}
	}
	if len(next)-firstInside >= 2 {
		next = compactRateSamples(next[firstInside:])
	} else if len(next) > 2 {
		next = compactRateSamples(next[len(next)-2:])
	}
	return trimIdleRateHead(next)
}

func trimIdleRateHead(samples []rateSample) []rateSample {
	head := 0
	for head+1 < len(samples) && samples[head+1].chars == samples[head].chars {
		head++
	}
	if limit := len(samples) - 2; head > limit {
		head = limit
	}
	if head <= 0 {
		return samples
	}
	return compactRateSamples(samples[head:])
}

func compactRateSamples(samples []rateSample) []rateSample {
	out := make([]rateSample, len(samples))
	copy(out, samples)
	return out
}

func rateFrom(samples []rateSample) float64 {
	if len(samples) < 2 {
		return 0
	}
	first, last := samples[0], samples[len(samples)-1]
	seconds := last.at.Sub(first.at).Seconds()
	if seconds <= 0 {
		return 0
	}
	chars := last.chars - first.chars
	if chars <= 0 {
		return 0
	}
	return float64(chars) / charsPerToken / seconds
}

func rateTrustworthy(samples []rateSample) bool {
	if len(samples) < 2 {
		return false
	}
	span := samples[len(samples)-1].at.Sub(samples[0].at)
	return span >= liveRateSettle && rateFrom(samples) > 0
}

func runningPhrase(writing bool, elapsed time.Duration) string {
	tick := max(0, int(elapsed/runningPhraseInterval))
	pool := thinkingPhrases
	if elapsed >= runningLongPatience {
		pool = longPhrases
	} else if writing {
		pool = writingPhrases
	}
	return pool[tick%len(pool)] + "…"
}

func runningStageStatus(awaiting bool, quiet time.Duration) (text string, warn bool) {
	if awaiting {
		if quiet >= runningSilentThreshold {
			return "静候回音", true
		}
		return "", false
	}
	if quiet >= runningStreamStall {
		return fmt.Sprintf("静候下文 %d 秒", int(quiet.Seconds())), quiet >= runningSilentThreshold
	}
	return "", false
}

func nextRunningWake(elapsed, quietFor time.Duration, awaiting bool) time.Duration {
	wait := time.Second - elapsed%time.Second
	if nextPhrase := runningPhraseInterval - elapsed%runningPhraseInterval; nextPhrase < wait {
		wait = nextPhrase
	}
	if elapsed < runningLongPatience {
		if toLong := runningLongPatience - elapsed; toLong < wait {
			wait = toLong
		}
	}
	switch {
	case awaiting && quietFor < runningSilentThreshold:
		if toSilent := runningSilentThreshold - quietFor; toSilent < wait {
			wait = toSilent
		}
	case !awaiting && quietFor < runningStreamStall:
		if toStall := runningStreamStall - quietFor; toStall < wait {
			wait = toStall
		}
	case !awaiting:
		if nextQuietSec := time.Second - quietFor%time.Second; nextQuietSec < wait {
			wait = nextQuietSec
		}
	}
	return wait
}

func drawStreamTrace(c *ui.Context, arrivals []textArrival, accent ui.Color) {
	snapshot := slices.Clone(arrivals)
	ui.Box(c).Size(streamTraceWidth, streamTraceHeight).Shrink(0).Clip().Draw(func(painter *ui.Painter, r ui.Rect) {
		if !painter.Preferences().ReduceMotion {
			painter.AnimationFrameRate(decorativeFrameRate)
		}
		nowMs := painter.Now().UnixMilli()
		spanMs := streamTraceSpan.Milliseconds()
		binMs := streamTraceBin.Milliseconds()
		bins := make(map[int64]int, len(snapshot))
		for _, a := range snapshot {
			atMs := a.at.UnixMilli()
			if nowMs-atMs > spanMs+binMs {
				continue
			}
			bins[atMs/binMs] += a.chars
		}
		for bin, count := range bins {
			endMs := min(nowMs, (bin+1)*binMs)
			ageMs := max(int64(0), nowMs-endMs)
			if ageMs >= spanMs {
				continue
			}
			barH := float32(2) + min(float32(1), float32(count)/streamTraceFullChars)*9.5
			grow := min(float32(1), max(float32(0), float32(nowMs-bin*binMs))/250.0)
			alpha := max(float32(0), 1-float32(ageMs)/float32(spanMs)) * 0.95
			h := barH * grow
			x := r.X + r.W - (float32(ageMs)/1000.0)*streamTracePxPerSec - 1.5
			y := r.Y + r.H - 1.5 - h
			painter.Fill(ui.Rect{X: x, Y: y, W: 1.5, H: h}, accent.Alpha(alpha), 0)
		}
	})
}

func (a *app) buildRunningIndicator(c *ui.Context, m *chatMessage, p palette) {
	now := c.Now()
	if !m.done {
		observeReplyProgress(m, now)
	}
	answering := strings.TrimSpace(m.text) != ""
	quietFor := time.Duration(0)
	if !m.progressAt.IsZero() {
		quietFor = max(now.Sub(m.progressAt), 0)
	}
	stalled := !m.done && answering && quietFor >= runningRowStall
	if m.done || (answering && !stalled) {
		if !m.done {
			c.After(runningRowStall - quietFor)
		}
		ui.Box(c.Key(fmt.Sprintf("run-slot-%d", m.id))).Height(24)
		return
	}

	elapsed := max(now.Sub(m.runStartedAt), 0)
	awaiting := !answering
	c.After(nextRunningWake(elapsed, quietFor, awaiting))

	phrase := runningPhrase(answering, elapsed)
	tokens := estimateTokens(m.text)
	streamStalled := !awaiting && quietFor >= runningStreamStall
	streaming := !awaiting && !streamStalled
	statusText, statusWarn := runningStageStatus(awaiting, quietFor)

	readout := func(text string) {
		ui.Text(c, "·").FontSize(13).TextColor(p.inkFaint)
		ui.Text(c, text).FontSize(13).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine()
	}

	row := ui.Row(c.Key(fmt.Sprintf("run-%d", m.id))).Height(24).Gap(8).AlignItems(ui.Center).Clip()
	animateFrom(c, row, ui.Pose{Fade: 1}, ui.Pose{}, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOut})
	row.Children(func() {
		drawThinkingOrb(c, 20, p)
		ui.Text(c, phrase).FontSize(13).TextColor(p.inkMuted).SingleLine()
		readout(formatElapsed(elapsed))
		if !awaiting && tokens > 0 {
			readout("↓ " + formatTokens(tokens) + " tokens")
		}
		if streaming && m.liveRate >= 0.05 {
			readout(fmt.Sprintf("%.1f tok/s", m.liveRate))
		}
		if streaming && len(m.arrivals) > 0 {
			ui.Text(c, "·").FontSize(13).TextColor(p.inkFaint)
			drawStreamTrace(c, m.arrivals, p.accent)
		}
		if statusText != "" {
			ui.Text(c, "·").FontSize(13).TextColor(p.inkFaint)
			baseCol, litCol := p.inkFaint, p.inkMuted
			if statusWarn {
				baseCol = p.warning
				litCol = p.warning.Mix(p.ink, 0.45)
			}
			plumeGlideText(c, statusText, 13, baseCol, litCol)
		}
	})
}

func (a *app) copyMiniButton(c *ui.Context, m *chatMessage, p palette) {
	button := ui.ButtonBase(c.Key(fmt.Sprintf("copy-%d", m.id))).Size(24, 24).Radius(p.rBtn).Center().Cursor(ui.CursorPointer).
		Label("复制").Tooltip("复制这条消息").Transition(motion.HoverColors())
	if button.Clicked() {
		mygo.Clipboard.WriteText(m.text)
		m.copiedUntil = c.Now().Add(1500 * time.Millisecond)
	}
	copied := c.Now().Before(m.copiedUntil)
	if copied {
		c.After(m.copiedUntil.Sub(c.Now()))
	}
	if button.Hovered() {
		button.Background(p.cardHover)
	}
	icon, color := iconCopy, p.inkFaint
	if copied {
		icon, color = iconCheck, p.ok
	}
	button.Children(func() {
		ui.Icon(c, icon).Size(12.5, 12.5).TextColor(color).ContentTransition(ui.ContentTransition{})
	})
}

// userInputHistory 收集当前会话用户发过的历史文案（最新在前），供空输入框 ↑/↓ 翻阅。
func (a *app) userInputHistory() []string {
	view := a.currentView()
	if view == nil {
		return nil
	}
	var out []string
	for i := len(view.messages) - 1; i >= 0; i-- {
		if view.messages[i].mine {
			if t := strings.TrimSpace(view.messages[i].text); t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}

// contextUsageSummary 计算当前会话最近一次回复的上下文占比与各项读数。
type contextUsageInfo struct {
	usedTokens  int
	windowTotal int
	ratio       float64
	input       int
	output      int
	cacheRead   int
	cacheWrite  int
}

func (a *app) currentContextUsage() (contextUsageInfo, bool) {
	model, ok := a.activeModel()
	if !ok || model.contextTokens <= 0 {
		return contextUsageInfo{}, false
	}
	view := a.currentView()
	if view == nil || len(view.messages) == 0 {
		return contextUsageInfo{}, false
	}
	lastUsageIdx := -1
	var lastUsage *llm.Usage
	for i := len(view.messages) - 1; i >= 0; i-- {
		if !view.messages[i].mine && view.messages[i].done && view.messages[i].usage != nil && view.messages[i].usage.Total > 0 {
			lastUsageIdx = i
			lastUsage = view.messages[i].usage
			break
		}
	}
	if lastUsage == nil {
		return contextUsageInfo{}, false
	}
	used := lastUsage.Total
	for i := lastUsageIdx + 1; i < len(view.messages); i++ {
		used += estimateTokens(view.messages[i].text)
	}
	return contextUsageInfo{
		usedTokens:  used,
		windowTotal: model.contextTokens,
		ratio:       float64(used) / float64(model.contextTokens),
		input:       lastUsage.Input,
		output:      lastUsage.Output,
		cacheRead:   lastUsage.CacheRead,
		cacheWrite:  lastUsage.CacheWrite,
	}, true
}

// buildComposer 画输入框：支持排队条、编辑提示条、引文条、附件条、↑/↓ 翻历史、粘贴图片、思考档位、上下文圆环和发送/停止。
func (a *app) buildComposer(c *ui.Context, p palette, centered bool) {
	view := a.currentView()
	running := view != nil && view.cancel != nil
	_, hasModel := a.activeModel()

	outer := ui.Row(c.Key("composer-dock")).FillWidth().Justify(ui.Center)
	maxW := a.chatMaxWidth()
	if centered {
		maxW = welcomeMaxWidth
	} else {
		// 和消息流一样量这一列自己的宽度（都是上一帧的布局），两边才拿到同一组留白。
		padLeft, padRight := chatColumnInsets(outer.Bounds().W, maxW)
		outer.Padding(0, padRight, 19, padLeft)
		if !a.composerArriveAt.IsZero() && !a.reduceMotion(c) {
			from := ui.Pose{}
			if c.Now().Sub(a.composerArriveAt) < freshWindow {
				from = ui.Pose{Y: 16, Fade: 1}
			}
			animateFrom(c, outer, from, ui.Pose{}, ui.Animation{Duration: 200 * time.Millisecond, Ease: easePlumeOut})
		}
	}

	outer.Children(func() {
		ui.Column(c.Key("composer-stack")).Grow(1).MaxWidth(maxW).Gap(8).Children(func() {
			a.buildApprovalBanner(c, p)
			if view != nil && len(view.queue) > 0 {
				a.buildQueueStrip(c, view, p)
			}
			ui.Box(c.Key("composer-tray-wrap")).FillWidth().Children(func() {
				if centered {
					a.buildWelcomePeek(c, p)
				}
				trayRadius := min(2*p.rBtn, 16)
				// 外层灰色托盘包住顶部工作区条与内部输入卡片，只由外层投射阴影避免两层间出现暗缝（对齐旧 Plume .plume-composer-tray）。
				ui.Column(c.Key("composer-tray")).FillWidth().Radius(trayRadius).
					Background(p.composerTray).
					Shadow(0, 20, 25, -5, ui.RGBA(0, 0, 0, 0.05)).
					Shadow(0, 8, 10, -6, ui.RGBA(0, 0, 0, 0.05)).
					Children(func() {
						a.buildComposerWorkspaceBar(c, p)

						card := ui.Column(c.Key("composer-card")).FillWidth().Radius(trayRadius).
							Background(p.float).
							Transition(motion.HoverColors()).
							Bind(&a.composerHandle)
						borderCol := p.ink.Alpha(0.10)
						if a.composerHandle.FocusWithin(c) {
							const accentWeight, inkAlpha = float32(0.34), float32(0.15)
							outAlpha := accentWeight + (1-accentWeight)*inkAlpha
							borderCol = p.ink.Mix(p.accent, accentWeight/outAlpha).Alpha(outAlpha)
						} else if card.Hovered() {
							borderCol = p.ink.Alpha(0.15)
						}
						card.Border(1, borderCol)

						card.Children(func() {
							if a.editingSeq >= 0 {
								ui.Row(c.Key("editing-banner")).FillWidth().Padding(6, 14).Gap(8).AlignItems(ui.Center).
									Background(p.accentDim).BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
									ui.Icon(c, iconPencil).Size(12, 12).TextColor(p.accent)
									ui.Text(c, "正在编辑上一条消息，发送后将替换并重发").FontSize(12).TextColor(p.inkMuted).Grow(1).MinWidth(0)
									cancelBtn := ui.ButtonBase(c.Key("editing-cancel")).Height(22).Padding(0, 8).Radius(p.rSM).
										Center().Cursor(ui.CursorPointer).Label("取消编辑")
									if cancelBtn.Hovered() {
										cancelBtn.Background(p.cardHover)
									}
									cancelBtn.Children(func() {
										ui.Text(c, "取消").FontSize(12).TextColor(p.inkMuted)
									})
									cancelBtn.OnClick(func() {
										a.editingSeq = -1
										a.input = ""
										a.attachments = nil
									})
								})
							}

							if a.inputHistoryCursor >= 0 {
								hist := a.userInputHistory()
								ui.Row(c.Key("history-banner")).FillWidth().Padding(4, 14, 0, 14).Gap(6).AlignItems(ui.Center).Children(func() {
									ui.Text(c, fmt.Sprintf("历史 %d/%d · Esc 清空", a.inputHistoryCursor+1, len(hist))).FontSize(11.5).TextColor(p.inkFaint)
								})
							}

							if a.quoteText != "" {
								a.buildQuoteChip(c, p)
							}
							if len(a.attachments) > 0 {
								a.buildAttachmentStrip(c, p)
							}

							placeholder := "输入消息…（Enter 发送，Shift+Enter 换行）"
							if running {
								placeholder = "正在生成…（Enter 加入排队，Esc 停止）"
							}
							input := ui.TextAreaBase(c.Key("composer-input"), &a.input).
								Label("消息").Placeholder(placeholder).
								PlaceholderColor(p.inkFaint).
								FontSize(a.prefs.fontSizeValue()).LineHeight(20.0/14.0).TextColor(p.ink).CaretColor(p.ink).
								Padding(12, 16, 12, 16).Lines(2, 8).AutoFocus().
								Bind(&a.inputHandle)
							if a.pendingDraft != "" {
								input.ReplaceText(0, math.MaxInt, a.pendingDraft)
								a.pendingDraft = ""
							}
							if a.pendingFocusEnd {
								n := utf8.RuneCountInString(a.input)
								input.SetTextSelection(n, n)
								a.pendingFocusEnd = false
							}
							if a.pendingFocus {
								a.inputHandle.Focus(c)
								a.pendingFocus = false
							}
							input.OnTextKey(func(key ui.TextKey) bool {
								if key.Key == ui.KeyV && key.Mods == ui.Cmd {
									if a.tryPasteClipboardImage() {
										return true
									}
									return false
								}
								if key.Key == ui.KeyUp && key.Mods == 0 && len(a.attachments) == 0 && (strings.TrimSpace(key.Text()) == "" || a.inputHistoryCursor >= 0) {
									hist := a.userInputHistory()
									if len(hist) > 0 {
										if a.inputHistoryCursor < 0 {
											a.inputHistoryBackup = key.Text()
											a.inputHistoryCursor = 0
										} else if a.inputHistoryCursor+1 < len(hist) {
											a.inputHistoryCursor++
										}
										key.SetText(hist[a.inputHistoryCursor])
										return true
									}
								}
								if key.Key == ui.KeyDown && key.Mods == 0 && a.inputHistoryCursor >= 0 {
									hist := a.userInputHistory()
									a.inputHistoryCursor--
									if a.inputHistoryCursor < 0 {
										key.SetText(a.inputHistoryBackup)
										a.inputHistoryBackup = ""
									} else if a.inputHistoryCursor < len(hist) {
										key.SetText(hist[a.inputHistoryCursor])
									}
									return true
								}
								if key.Key == ui.KeyEscape && key.Mods == 0 && a.inputHistoryCursor >= 0 {
									a.inputHistoryCursor = -1
									a.inputHistoryBackup = ""
									key.SetText("")
									return true
								}
								if key.Key == ui.KeyEnter && (key.Mods == 0 || key.Mods == ui.Cmd) {
									text := strings.TrimSpace(key.Text())
									if !hasModel || a.agent == nil || (text == "" && len(a.attachments) == 0) {
										return true
									}
									key.SetText("")
									a.sendFromComposer(text)
									return true
								}
								return false
							})

							hasPayload := strings.TrimSpace(a.input) != "" || len(a.attachments) > 0
							canSend := hasModel && a.agent != nil && hasPayload
							submit := func() {
								text := strings.TrimSpace(a.input)
								if !hasModel || a.agent == nil || (text == "" && len(a.attachments) == 0) {
									return
								}
								a.sendFromComposer(text)
							}

							ui.Row(c).Padding(0, 16, 12, 12).AlignItems(ui.Center).Gap(4).Children(func() {
								// 左侧工具栏：添加附件按钮。
								attBtn := ui.ButtonBase(c.Key("composer-attach")).Size(28, 28).Radius(p.rBtn).Center().
									Cursor(ui.CursorPointer).Label("添加附件").Tooltip("添加图片或文本文件（也支持拖拽与粘贴图片）").
									Transition(motion.HoverColors())
								attFg := p.inkMuted
								if attBtn.Hovered() {
									attBtn.Background(p.cardHover)
									attFg = p.ink
								}
								attBtn.Children(func() {
									ui.Icon(c, iconPaperclip).Size(14.5, 14.5).TextColor(attFg)
								})
								attBtn.OnClick(a.addAttachmentsFromDialog)
								a.buildPermissionTrigger(c, p)

								ui.Spacer(c)

								// 右侧工具栏：上下文圆环 + 模型选择 + 推理强度 + 发送/排队/停止。
								if ctxInfo, ok := a.currentContextUsage(); ok {
									a.buildContextRingTrigger(c, ctxInfo, p)
								}
								if hasModel {
									a.buildModelTrigger(c, p)
									a.buildThinkingTrigger(c, p)
								} else {
									a.buildConnectMagpieButton(c, p)
								}

								if running && canSend {
									qBtn := ui.ButtonBase(c.Key("queue-send")).Height(28).Padding(0, 8).Radius(p.rBtn).Center().
										Cursor(ui.CursorPointer).Background(p.accentDim).Label("加入排队").Tooltip("排到本轮之后发送 (Enter)").
										Transition(motion.HoverColors())
									qBtn.Children(func() {
										ui.Text(c, "排队").FontSize(12).FontWeight(500).TextColor(p.accent)
									})
									qBtn.OnClick(submit)
								}

								action := ui.ButtonBase(c.Key("send-stop")).Size(28, 28).Radius(p.rBtn).Center()
								icon, iconSize, iconColor := iconSend, float32(15), p.shell
								switch {
								case running:
									bg := p.elevated
									if action.Hovered() {
										bg = p.cardHover
									}
									action.Background(bg).Cursor(ui.CursorPointer).Label("停止").Tooltip("停止生成 (Esc)")
									icon, iconSize, iconColor = iconStop, 20, p.ink
									action.OnClick(a.stopCurrent)
								case canSend:
									bg := p.ink
									if action.Hovered() {
										bg = p.ink.Alpha(0.80)
									}
									action.Background(bg).Cursor(ui.CursorPointer).Label("发送").Tooltip("发送 (Enter)")
									action.OnClick(submit)
								default:
									action.Background(p.ink).Disabled(true).Label("发送").Tooltip("发送 (Enter)")
								}
								action.Children(func() {
									ui.Icon(c, icon).Size(iconSize, iconSize).TextColor(iconColor)
								})
							})
						})
					})
			})
		})
	})
}

func (a *app) buildQueueStrip(c *ui.Context, view *sessionView, p palette) {
	ui.Column(c.Key("queue-strip")).FillWidth().Radius(p.rCard).Background(p.card).Border(1, p.lineSoft).
		Padding(6, 10).Gap(4).Transition(motion.Collapse()).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, fmt.Sprintf("待发送队列（%d）", len(view.queue))).FontSize(11.5).FontWeight(500).TextColor(p.inkMuted)
		})
		for i, item := range view.queue {
			q := item
			idx := i
			preview := strings.TrimSpace(q.Text)
			if nl := strings.IndexAny(preview, "\r\n"); nl >= 0 {
				preview = preview[:nl]
			}
			if preview == "" && len(q.Attachments) > 0 {
				preview = fmt.Sprintf("[%d 个附件]", len(q.Attachments))
			}
			ui.Row(c.Key("qitem-"+q.ID)).FillWidth().Height(28).Padding(0, 6).Radius(p.rSM).
				Background(p.shell).Border(1, p.lineSoft).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, fmt.Sprintf("%d.", idx+1)).FontSize(11.5).TextColor(p.inkFaint).FontFeatures("tnum").Shrink(0)
				ui.Text(c, preview).FontSize(12.5).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
				a.miniActionButton(c, "qnow-"+q.ID, iconZap, "现在就发", p, func() { a.sendQueueItemNow(view, q.ID) })
				if idx > 0 {
					a.miniActionButton(c, "qup-"+q.ID, iconChevronUp, "上移", p, func() { a.moveQueueItem(view, q.ID, -1) })
				}
				if idx+1 < len(view.queue) {
					a.miniActionButton(c, "qdn-"+q.ID, iconChevronDown, "下移", p, func() { a.moveQueueItem(view, q.ID, 1) })
				}
				a.miniActionButton(c, "qedit-"+q.ID, iconPencil, "编辑", p, func() { a.editQueueItem(c, view, q.ID) })
				a.miniActionButton(c, "qdel-"+q.ID, iconClose, "移除", p, func() { a.removeQueueItem(view, q.ID) })
			})
		}
	})
}

func (a *app) buildQuoteChip(c *ui.Context, p palette) {
	firstLine := a.quoteText
	if nl := strings.IndexAny(firstLine, "\r\n"); nl >= 0 {
		firstLine = firstLine[:nl]
	}
	ui.Row(c.Key("composer-quote")).FillWidth().Padding(8, 12, 0, 12).Children(func() {
		ui.Row(c).FillWidth().Padding(6, 10).Gap(8).Radius(p.rBtn).Background(p.card).Border(1, p.lineSoft).
			AlignItems(ui.Center).Tooltip(a.quoteText).Transition(motion.TagPop()).Children(func() {
			ui.Icon(c, iconQuote).Size(12.5, 12.5).TextColor(p.inkFaint).Shrink(0)
			ui.Text(c, firstLine).FontSize(12.5).TextColor(p.inkMuted).SingleLine().Grow(1).MinWidth(0)
			rm := ui.ButtonBase(c.Key("quote-clear")).Size(20, 20).Radius(p.rSM).Center().Cursor(ui.CursorPointer).Label("移除引用")
			if rm.Hovered() {
				rm.Background(p.cardHover)
			}
			rm.Children(func() { ui.Icon(c, iconClose).Size(11, 11).TextColor(p.inkFaint) })
			rm.OnClick(func() { a.quoteText = "" })
		})
	})
}

func (a *app) buildAttachmentStrip(c *ui.Context, p palette) {
	ui.Row(c.Key("composer-attachments")).FillWidth().Wrap().Padding(8, 12, 0, 12).Gap(6).Children(func() {
		for _, item := range a.attachments {
			att := item
			ui.Row(c.Key("att-chip-"+att.id)).Height(30).Padding(0, 6, 0, 8).Gap(6).Radius(p.rBtn).
				Background(p.card).Border(1, p.lineSoft).AlignItems(ui.Center).Transition(motion.TagPop()).Children(func() {
				if att.isImage {
					if bmp := a.mediaBitmap(att.mediaPath); bmp != nil {
						ui.Box(c).Size(20, 20).Radius(p.rXS).Clip().Children(func() {
							ui.Image(c, bmp).Fill().Fit(ui.Cover)
						})
					} else {
						ui.Icon(c, iconImage).Size(13, 13).TextColor(p.inkMuted)
					}
				} else {
					ui.Icon(c, iconFileText).Size(13, 13).TextColor(p.inkMuted)
				}
				ui.Text(c, att.name).FontSize(12).TextColor(p.ink).MaxWidth(160).SingleLine()
				rm := ui.ButtonBase(c.Key("att-rm-"+att.id)).Size(18, 18).Radius(p.rSM).Center().Cursor(ui.CursorPointer).Label("移除附件 " + att.name)
				if rm.Hovered() {
					rm.Background(p.cardHover)
				}
				rm.Children(func() { ui.Icon(c, iconClose).Size(10.5, 10.5).TextColor(p.inkFaint) })
				rm.OnClick(func() {
					next := a.attachments[:0]
					for _, x := range a.attachments {
						if x.id != att.id {
							next = append(next, x)
						}
					}
					a.attachments = next
				})
			})
		}
	})
}

// buildContextRingTrigger 在模型按钮左侧画上下文用量小圆环，80% 及以上切警示红。
func (a *app) buildContextRingTrigger(c *ui.Context, info contextUsageInfo, p palette) {
	pct := int(math.Round(min(max(info.ratio, 0), 1) * 100))
	tip := fmt.Sprintf("上下文占用 %d%%（%s / %s）", pct, formatTokens(info.usedTokens), formatTokens(info.windowTotal))
	btn := ui.ButtonBase(c.Key("ctx-meter-btn")).Size(28, 28).Radius(p.rBtn).Center().
		Cursor(ui.CursorPointer).Label("上下文用量").Tooltip(tip).Transition(motion.HoverColors()).
		Bind(&a.contextBtnHandle)
	if a.contextMenuOpen || btn.Hovered() {
		btn.Background(p.cardHover)
	}

	ratio := float32(min(max(info.ratio, 0), 1))
	trackCol := p.ink.Alpha(0.14)
	arcCol := p.accent
	if info.ratio >= 0.80 {
		arcCol = p.danger
	}
	btn.Draw(func(painter *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		radius := float32(7.0)
		// 底环 + 按比例分段的弧线，纯矢量绘制零位图分配。
		const segs = 28
		for i := range segs {
			a0 := -math.Pi/2 + (2*math.Pi*float64(i))/segs
			a1 := -math.Pi/2 + (2*math.Pi*float64(i+1))/segs
			x0, y0 := cx+radius*float32(math.Cos(a0)), cy+radius*float32(math.Sin(a0))
			x1, y1 := cx+radius*float32(math.Cos(a1)), cy+radius*float32(math.Sin(a1))
			painter.Line(x0, y0, x1, y1, 1.8, trackCol)
		}
		filled := int(math.Round(float64(ratio) * segs))
		if ratio > 0 && filled == 0 {
			filled = 1
		}
		for i := range filled {
			a0 := -math.Pi/2 + (2*math.Pi*float64(i))/segs
			a1 := -math.Pi/2 + (2*math.Pi*float64(i+1))/segs
			x0, y0 := cx+radius*float32(math.Cos(a0)), cy+radius*float32(math.Sin(a0))
			x1, y1 := cx+radius*float32(math.Cos(a1)), cy+radius*float32(math.Sin(a1))
			painter.Line(x0, y0, x1, y1, 2.0, arcCol)
		}
	})
	btn.OnClick(func() {
		open := !a.contextMenuOpen
		a.closeTransientPopovers()
		a.contextMenuOpen = open
	})
}

// buildConnectMagpieButton 在还没有模型时占着模型按钮的位置，点开设置里的模型页。
func (a *app) buildConnectMagpieButton(c *ui.Context, p palette) {
	button := ui.ButtonBase(c.Key("connect-magpie")).Height(28).Padding(0, 8).Radius(p.rBtn).Gap(5).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("连接 Magpie").Transition(motion.HoverColors())
	if button.Hovered() {
		button.Background(p.cardHover)
	}
	button.Children(func() {
		ui.Icon(c, iconLayers).Size(13, 13).TextColor(p.inkMuted)
		ui.Text(c, "连接 Magpie").FontSize(13).TextColor(p.inkMuted).SingleLine()
	})
	button.OnClick(func() {
		a.settingsSection = secModels
		a.settingsOpen = true
	})
}
