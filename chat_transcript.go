// 消息流虚拟列表滚动视口（buildTranscript）、时间分隔线与平滑回到底部状态控制。
package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// chatColumnInsets 给出对话列宽 width 下消息流和输入框共用的左右留白，两者靠同一组数在任何栏宽下都左右对齐。
// 栏窄于 520 时问题导航贴边，两边对称 28；放得开时左边留 48 给问题导航，右边按剩余空间在 24 到 48 之间补齐，
// 栏宽够放正文上限加两侧 48 时正文居中。旧 Plume 的输入框固定左右 24，栏宽小于 maxW+96 时会和正文错开，这里不照搬。
func chatColumnInsets(width, maxW float32) (left, right float32) {
	if width < 520 {
		return 28, 28
	}
	return 48, min(max(width-maxW-48, 24), 48)
}

// buildTranscript 画消息流：时间分隔线、回合归并、顶部/底部轻渐隐、左侧放大镜问题导航、划词引用和正圆「回到底部」。
func (a *app) buildTranscript(c *ui.Context, view *sessionView, p palette) {
	a.md.Theme = a.replyMarkdownTheme(p)
	a.md.WrapCode = true
	a.md.ShareSelection = true
	// 出字的节奏归 streamPace（buildReplySegment 只交给它放出来的前缀）：Reveal 只管放出来的字淡入，
	// 自己不再按积压量追——它那样追，上游一阵一阵来时屏幕也一阵一阵出。
	a.md.Reveal = &markdown.Reveal{
		Unit:    markdown.ByCharacter,
		CatchUp: time.Millisecond,
		Fade:    paceFade,
	}
	now := c.Now()
	a.syncReturnToBottom(view, now)
	running := view.cancel != nil
	items := buildTranscriptItems(view.messages, running, a.prefs.ShowThinking)

	maxW := a.chatMaxWidth()
	wrap := ui.Box(c.Key("transcript-wrap")).Grow(1).MinHeight(0).FillWidth()
	// 记录上一帧 itemSlack 是否实际参与构建与测量：若在视口和 overscan 之外，它未按 view.slack 计入 MaxY，
	// 此时视口下方已有足够正文，锁定结束后可直接清零，避免用虚拟列表估算行高算出假余量。
	slackMeasured := ui.Local(wrap, "slack-measured-"+view.id, func() float32 { return 0 })

	// 读者刚点开、收起了一段时按住位置；末尾还垫着空白时也不跟，新内容先填进空白，填满了才往下推。
	holding := now.Before(view.holdUntil)
	if holding {
		c.After(view.holdUntil.Sub(now))
	} else if view.slack > 0 {
		// 空白只留视口里还用得着的那截：当前位置要它撑着的部分。往上滚、内容长高都让它缩，只缩不长。
		// Y、MaxY 是上一帧带着这块空白排出来的；已在顶部、整页放得下或空白行不在视口附近时无需垫底空白。
		needed := float32(0)
		if *slackMeasured > 0 && view.scrollState.Y > 0.5 && view.scrollState.MaxY > 0.5 {
			needed = max(0, view.scrollState.Y-view.scrollState.MaxY+*slackMeasured)
		}
		if needed < view.slack-0.5 {
			view.slack = needed
		}
		if view.slack < 0.5 {
			view.slack = 0
		}
	}
	if view.slack > 0 {
		items = append(items, transcriptItem{
			kind: itemSlack,
			key:  "transcript-slack",
		})
	}
	view.listState.Key = func(i int) any {
		if i >= 0 && i < len(items) {
			return items[i].key
		}
		return i
	}
	view.listState.FollowEnd = !holding && view.slack == 0
	view.listState.FollowAnimation = &ui.Smooth

	// 从欢迎页刚切回会话的首帧，新挂载的 transcript-wrap 尚未提交几何尺寸，回退到常驻的 chat-pane 宽度，
	// 避免首帧按 0 宽度退化到窄窗留白 (28,28) 与 240px 气泡宽度并在下一帧水平/滚动闪跳。
	width := wrap.Bounds().W
	if width <= 0 {
		width = a.chatPaneHandle.Bounds(c).W
	}
	padLeft, padRight := chatColumnInsets(width, maxW)
	bubbleColMaxW := max(float32(240), min(maxW, max(float32(240), width-padLeft-padRight)))

	// 跟踪末尾流式渐显是否完成，防止答完后末尾还在淡入时提前把运行行收走或闪回。
	lastReplyRevealed := true
	// 指针停在第几轮的哪一行上：单独成行的收尾页脚跟着整轮悬停显出来（对齐旧 Plume group/turn）。
	// 页脚是那一轮的最后一行，同一轮的行都先于它构建；开这一轮的那句人话不在过程里，不算。
	hoveredTurn := -1
	selectedFrom := "assistant"
	var focusedRowRect ui.Rect

	*slackMeasured = 0
	wrap.Children(func() {
		listEl := ui.List(c.Key("transcript-"+view.id), &view.listState, len(items), func(i int) {
			it := items[i]
			if it.kind == itemSlack {
				*slackMeasured = view.slack
				ui.Box(c).FillWidth().Height(view.slack)
				return
			}
			rowEl := ui.Row(c).FillWidth().Justify(ui.Center).Padding(it.topGap, padRight, 0, padLeft)
			if it.kind != itemUser && rowEl.Hovered() {
				hoveredTurn = it.turn
			}
			if rowEl.FocusWithin() {
				if it.kind == itemUser {
					selectedFrom = "user"
				}
				focusedRowRect = rowEl.Bounds()
			}
			rowEl.Children(func() {
				ui.Column(c).Grow(1).MaxWidth(maxW).Children(func() {
					switch it.kind {
					case itemUser:
						if it.showTimeSep {
							a.buildConversationTime(c, it.msg.createdAt, now, p)
						}
						a.buildUserBubble(c, view, it.msg, it.isLastUser, running, bubbleColMaxW, p)
					case itemThinking:
						a.buildThinkingBlock(c, view, it.msg, it.thinkingLive, p)
					case itemToolGroup:
						a.buildToolGroup(c, view, it.groupKey, it.groupMembers, p)
					case itemRetry:
						a.buildRetryRow(c, view, it.msg, p)
					case itemReply:
						revealed := a.buildReplySegment(c, it.msg, it.showActions, it.turnStats, running, p)
						if it.isTurnTail {
							lastReplyRevealed = revealed
						}
					case itemFooter:
						footer := ui.Column(c.Key(fmt.Sprintf("footer-wrap-%d", it.msg.id))).FillWidth()
						turnHovered := hoveredTurn == it.turn
						footer.Children(func() {
							a.buildReplyActions(c, it.msg, footer, turnHovered, it.turnStats, running, p)
						})
					case itemTail:
						a.buildTranscriptTail(c, view, it.turnMessages, it.lastReplyMsg, it.sessionActive, lastReplyRevealed, p)
					}
				})
			})
		}).Fill().Padding(20, 0, transcriptBottomInset, 0).TrackScroll(&view.scrollState).Selectable().
			Scrollbars(false)
		listRect := listEl.Bounds()
		view.selQuote.listRect = listRect
		listEl.ObserveInput(func(ev ui.InputEvent) {
			view.selQuote.observeListInput(ev, view.scrollState.Y)
		})
		// 内置滚动条悬停不加宽，换成自绘的 .plume-thumb（见 plumeScrollThumb）。
		plumeScrollThumb(c, "transcript-thumb-"+view.id, &view.scrollState, listRect.H, wrap.Hovered(), a.reduceMotion(c), p)

		// 划词右键菜单：有选中文字时首项提供「引用到输入框」，并保留原生复制与全选（对齐 QuoteMenu）。
		selectedParts := listEl.SelectedTexts()
		selectedQuote := joinSelectedTexts(selectedParts)
		listEl.ContextMenu(func(m *ui.Menu) {
			if selectedQuote != "" {
				if m.Item("引用到输入框").Chosen() {
					a.addQuote(c, selectedQuote, selectedFrom)
					view.selQuote.dismiss()
				}
				m.Separator()
			}
			m.EditItems()
		})

		if view.returning && !view.scrollState.Scrolling() {
			view.returning = false
			view.listState.ScrollToEnd()
		}

		// 到达底部时清零离底未读计数。
		distanceToBottom := view.scrollState.MaxY - view.scrollState.Y
		away := !view.listState.AtEnd() && !view.returning && distanceToBottom > backToLatestThreshold
		if view.listState.AtEnd() || distanceToBottom <= 8 {
			view.unreadWhileAway = 0
		}

		// 顶/底 8 段 ease-out 滚动渐隐：高度随已滚距离线性长出（顶 0→32px、底 0→48px，对齐 scroll.css）。
		if view.scrollState.Y > 0.5 {
			topFadeH := min(float32(32), view.scrollState.Y)
			ui.Box(c.Key("transcript-fade-top")).Absolute().Top(0).Left(0).Right(0).Height(topFadeH).
				IgnoreInput(true).ZIndex(10).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.FillGradient(r, plumeEdgeFadeGradient(p.shell, 180), 0)
			})
		}
		if distanceToBottom > 1 && !view.listState.AtEnd() {
			botFadeH := min(float32(48), distanceToBottom)
			ui.Box(c.Key("transcript-fade-bottom")).Absolute().Bottom(0).Left(0).Right(0).Height(botFadeH).
				IgnoreInput(true).ZIndex(10).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.FillGradient(r, plumeEdgeFadeGradient(p.shell, 0), 0)
			})
		}

		// 划词选中后在选区正上方浮出「引用到输入框」浮条（与右键菜单互补，空间不足自动翻到下方并随滚动更新）。
		a.buildSelectionQuotePopover(c, view, listEl, listRect, focusedRowRect, selectedQuote, selectedFrom, now, p)

		// 左侧放大镜式问题导航（>= 2 个用户提问时显示，对齐旧 Plume QuestionNav.tsx）。
		a.buildQuestionNav(c, view, items, width, p)

		// 正圆「回到底部」按钮（带离底新内容强调色提示点，常驻居中容器保证原位退场不塌陷）。
		ui.Row(c.Key("scroll-bottom-wrap")).Absolute().Left(0).Right(0).Bottom(12).Height(32).Justify(ui.Center).PassThrough().ZIndex(20).Children(func() {
			if !away {
				return
			}
			tip := "回到最新"
			if view.unreadWhileAway > 0 {
				tip = "有新内容"
			}
			back := ui.ButtonBase(c.Key("scroll-bottom")).Size(32, 32).Radius(16).
				Background(p.float).Center().Cursor(ui.CursorPointer).
				Shadow(0, 20, 25, -5, ui.RGBA(0, 0, 0, 0.05)).
				Shadow(0, 8, 10, -6, ui.RGBA(0, 0, 0, 0.05)).
				Label("回到底部").Tooltip(tip)
			p.motion(back, backToLatestTransition())
			borderCol := p.lineSoft
			iconCol := p.inkMuted
			if back.Hovered() {
				borderCol = p.ink.Alpha(0.15)
				iconCol = p.ink
			}
			back.Border(1, borderCol)
			back.Children(func() {
				p.hover(ui.Icon(c, iconArrowDown).Size(14, 14).TextColor(iconCol))
				if view.unreadWhileAway > 0 {
					ui.Box(c).Absolute().Top(5).Right(5).Size(6, 6).Radius(3).Background(p.accent).IgnoreInput(true)
				}
			})
			reduced := a.reduceMotion(c)
			back.OnClick(func() {
				view.unreadWhileAway = 0
				a.returnToBottom(view, now, reduced)
			})
		})
	})
}

func joinSelectedTexts(parts []ui.SelectedText) string {
	if len(parts) == 0 {
		return ""
	}
	var out []string
	for _, part := range parts {
		runes := []rune(part.Text)
		start := min(max(part.Start, 0), len(runes))
		end := min(max(part.End, start), len(runes))
		if end > start {
			if s := strings.TrimSpace(string(runes[start:end])); s != "" {
				out = append(out, s)
			}
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// buildConversationTime 对齐旧 Plume QuestionNav.tsx 的 ConversationTime：居中极淡时间分隔线。
func (a *app) buildConversationTime(c *ui.Context, at, now time.Time, p palette) {
	ui.Row(c).FillWidth().Padding(8, 0).Justify(ui.Center).Children(func() {
		ui.Text(c, formatConversationTime(at, now)).FontSize(12).TextColor(p.inkFaint).FontFeatures("tnum")
	})
}

// formatConversationTime 对齐旧 Plume conversationTime：「今天 14:28」「昨天 9:05」「3月2日 9:05」，非今年带年份。
func formatConversationTime(at, now time.Time) string {
	timePart := fmt.Sprintf("%d:%02d", at.Hour(), at.Minute())
	if sameCalendarDay(at, now) {
		return "今天 " + timePart
	}
	if sameCalendarDay(at, now.AddDate(0, 0, -1)) {
		return "昨天 " + timePart
	}
	if at.Year() != now.Year() {
		return fmt.Sprintf("%d年%d月%d日 %s", at.Year(), at.Month(), at.Day(), timePart)
	}
	return fmt.Sprintf("%d月%d日 %s", at.Month(), at.Day(), timePart)
}

// transcriptHoldDuration 对齐旧 Plume useFollowBottom HOLD_MS：盖住 300ms 的展开动画再加上图片落位，
// 又不长到把后面一次无关的长高也按住。
const transcriptHoldDuration = 900 * time.Millisecond

// holdTranscript 在读者点开、收起转录里的一段时调用（对齐旧 Plume useFollowBottom hold）：接下来
// transcriptHoldDuration 里不跟随底部，点中的那块留在原处，点开的内容往下长、不把整页往上顶。
// shrinking 是这一下最多会收短多少（点开时为 0）：先全数垫进末尾空白，免得贴底收起时整页往下掉，
// 按住结束后再修剪到位置真正用得着的那截（见 buildTranscript）。
func (v *sessionView) holdTranscript(now time.Time, shrinking float32) {
	if v == nil {
		return
	}
	v.listState.HoldPlace()
	v.holdUntil = now.Add(transcriptHoldDuration)
	if shrinking <= 0 || v.scrollState.Y <= 0.5 {
		return
	}
	v.slack += shrinking
	// 视口内可见行收起后最多只需要一屏末尾空白即可稳住当前位置，避免连续折叠把空白无限累加。
	if viewH := v.selQuote.listRect.H; viewH > 0 && v.slack > viewH {
		v.slack = viewH
	}
}

// returnToBottom 启动点「回到底部」后的 420ms 平滑滑行；减少动态效果或已在底部时一步到位。
func (a *app) returnToBottom(view *sessionView, now time.Time, reduced bool) {
	// 贴底收起留下的空白垫先撤掉：回去要落在真正的末尾，不然刚发的话停在视口中间、下面一块空。
	view.slack = 0
	view.holdUntil = time.Time{}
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
