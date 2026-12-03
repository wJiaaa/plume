// chat_transcript.go 负责虚拟化对话流列表渲染、条目签名缓存与跨元素选区文本拼接。
package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/markdown"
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

func transcriptItemsSignature(messages []*chatMessage, running, showThinking bool) uint64 {
	h := uint64(14695981039346656037)
	h = fnvMixBool(h, running)
	h = fnvMixBool(h, showThinking)
	h = fnvMixUint64(h, uint64(len(messages)))
	for _, m := range messages {
		h = fnvMixUint64(h, uint64(m.id))
		h = fnvMixBool(h, m.mine)
		h = fnvMixBool(h, m.done)
		h = fnvMixBool(h, m.replyChunkReady())
		h = fnvMixBool(h, m.stopped)
		h = fnvMixBool(h, m.failed != "")
		h = fnvMixUint64(h, uint64(len(m.text)))
		h = fnvMixBool(h, strings.TrimSpace(m.text) != "")
		h = fnvMixBool(h, m.thinking != "")
		h = fnvMixBool(h, hasVisibleRetryRows(m))
		h = fnvMixUint64(h, uint64(m.createdAt.UnixNano()))
		h = fnvMixUint64(h, uint64(m.startedAt.UnixNano()))
		h = fnvMixUint64(h, uint64(m.firstWordAt.UnixNano()))
		h = fnvMixUint64(h, uint64(m.finishedAt.UnixNano()))
		h = fnvMixUint64(h, uint64(m.outputTokens))
		h = fnvMixUint64(h, uint64(len(m.toolCalls)))
		for _, tc := range m.toolCalls {
			h = fnvMixString(h, tc.id)
			h = fnvMixString(h, tc.name)
			h = fnvMixBool(h, tc.pending)
			h = fnvMixBool(h, tc.done)
			h = fnvMixBool(h, isUnclassifiedPendingTool(tc))
			h = fnvMixString(h, tc.category())
		}
	}
	return h
}

func (v *sessionView) transcriptItemsCached(running, showThinking bool) []transcriptItem {
	sig := transcriptItemsSignature(v.messages, running, showThinking)
	if v.transcriptCacheValid && v.transcriptCacheSig == sig && v.transcriptCacheCount == len(v.messages) {
		return v.transcriptCacheItems[:len(v.transcriptCacheItems):len(v.transcriptCacheItems)]
	}
	items := buildTranscriptItems(v.messages, running, showThinking)
	v.transcriptCacheItems = items
	v.transcriptCacheSig = sig
	v.transcriptCacheCount = len(v.messages)
	v.transcriptCacheValid = true
	return items[:len(items):len(items)]
}

// buildTranscript 画消息流：时间分隔线、回合归并、顶部/底部轻渐隐、左侧放大镜问题导航、划词引用和正圆「回到底部」。
func (a *app) buildTranscript(c *ui.Context, view *sessionView, p palette) {
	msgs := locales.In(c.Locale())
	a.md.Theme = a.replyMarkdownTheme(p)
	a.md.WrapCode = true
	a.md.ShareSelection = true
	// 出字的节奏归 streamPace（buildReplySegment 只交给它放出来的前缀）：
	// Direct 直接放出当前前缀、不叠第二层 CatchUp/carry 抖动；
	// CompleteTail 对齐 Electron stream-tail.ts 补齐/暂缓末尾未闭合标记并在露出时从 0% 起淡入；
	// Phrase=32ms 配合 Fade=400ms 让 60/120Hz 屏上新字首帧透明度压在 ≤8%（消除 100ms 大组末字 25–30% 实色蹦出）；
	// Rush=120ms 在流式结束时干净收尾。
	a.md.Reveal = &markdown.Reveal{
		Unit:         markdown.ByCharacter,
		Fade:         paceFade,
		Phrase:       32 * time.Millisecond,
		Rush:         120 * time.Millisecond,
		Direct:       true,
		CompleteTail: true,
	}
	reduced := a.reduceMotion(c)
	if reduced {
		a.md.Reveal.Fade = -1
	}
	now := c.Now()
	a.syncReturnToBottom(view, now)
	running := view.cancel != nil
	items := view.transcriptItemsCached(running, a.prefs.ShowThinking)

	maxW := a.chatMaxWidth()
	sessionKey := view.uiKey()
	wrap := ui.Box(c.Key("transcript-wrap")).Grow(1).MinHeight(0).FillWidth()
	// 记录上一帧 itemSlack 是否实际参与构建与测量：若在视口和 overscan 之外，它未按 view.slack 计入 MaxY，
	// 此时视口下方已有足够正文，锁定结束后可直接清零，避免用虚拟列表估算行高算出假余量。
	slackMeasured := ui.Local(wrap, "slack-measured-"+sessionKey, func() float32 { return 0 })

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
	if reduced {
		view.listState.FollowAnimation = nil
	} else {
		view.listState.FollowAnimation = view.updateFollowAnimation(now)
	}

	// 优先采用当前帧对话列实际宽度，避免滞后一帧读 Bounds() 造成留白错拍或二次重排；
	// 仅在无主框架上下文时依次回退到 wrap 与 chat-pane 的几何宽度。
	width := a.chatSplit.stageW
	if width <= 0 {
		width = wrap.Bounds().W
	}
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
		sessionHost := ui.Box(c.Key("transcript-session-" + sessionKey)).Fill()
		freshMount := isFreshMount(c, sessionHost)
		var listEl ui.Element
		sessionHost.Children(func() {
			listEl = ui.List(c.Key("transcript-"+sessionKey), &view.listState, len(items), func(i int) {
				it := items[i]
				if it.kind == itemSlack {
					*slackMeasured = view.slack
					ui.Box(c).FillWidth().Height(view.slack)
					return
				}
				topGap := it.topGap
				if it.kind == itemReply && it.replyDoc != nil && it.replyChunkIdx > 0 {
					topGap = it.replyDoc.ChunkTopGap(c, it.replyChunkIdx, a.md.Theme)
				}
				rowEl := ui.Row(c).FillWidth().Justify(ui.Center).Padding(topGap, padRight, 0, padLeft)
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
					ui.Column(c).Grow(1).MinWidth(0).MaxWidth(maxW).Children(func() {
						switch it.kind {
						case itemUser:
							if it.showTimeSep {
								a.buildConversationTime(c, it.msg.createdAt, now, p)
							}
							a.buildUserBubble(c, view, it.msg, it.isLastUser, running, freshMount, bubbleColMaxW, p)
						case itemThinking:
							a.buildThinkingBlock(c, view, it.msg, it.thinkingLive, p)
						case itemToolGroup:
							a.buildToolGroup(c, view, it.groupKey, it.groupMembers, it.sessionActive, p)
						case itemRetry:
							a.buildRetryRow(c, view, it.msg, p)
						case itemReply:
							if it.replyDoc != nil {
								a.buildReplyChunkSegment(c, it.msg, it.replyDoc, it.replyChunkIdx, it.showActions, hoveredTurn == it.turn, it.turnStats, running, p)
							} else {
								revealed := a.buildReplySegment(c, view, it.msg, it.showActions, it.turnStats, running, p)
								if it.isTurnTail {
									lastReplyRevealed = revealed
								}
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
						if it.hasTail {
							ui.Column(c.Key("embedded-tail")).FillWidth().Padding(6, 0, 0, 0).Children(func() {
								a.buildTranscriptTail(c, view, it.turnMessages, it.lastReplyMsg, it.sessionActive, lastReplyRevealed, p)
							})
						}
					})
				})
			}).Fill().Padding(20, 0, transcriptBottomInset, 0).TrackScroll(&view.scrollState).Selectable().
				Scrollbars(false)
		})
		listRect := listEl.Bounds()
		view.selQuote.listRect = listRect
		listEl.ObserveInput(func(ev ui.InputEvent) {
			view.selQuote.observeListInput(ev, view.scrollState.Y)
		})
		// 内置滚动条悬停不加宽，换成自绘的 .plume-thumb（见 plumeScrollThumb）。
		plumeScrollThumb(c, "transcript-thumb-"+sessionKey, &view.scrollState, listRect.H, wrap.Hovered(), a.reduceMotion(c), p)

		// 划词右键菜单：有选中文字时首项提供「引用到输入框」，并保留原生复制与全选（对齐 QuoteMenu）。
		selectedParts := listEl.SelectedTexts()
		selectedQuote := joinSelectedTexts(selectedParts)
		listEl.ContextMenu(func(m *ui.Menu) {
			if selectedQuote != "" {
				if m.Item(msgs.ChatQuoteToComposer()).Chosen() {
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
			tip := msgs.ChatScrollLatest()
			if view.unreadWhileAway > 0 {
				tip = msgs.ChatScrollNewContent()
			}
			back := ui.ButtonBase(c.Key("scroll-bottom")).Size(32, 32).Radius(16).
				Background(p.float).Center().Cursor(ui.CursorPointer).
				Shadow(0, 20, 25, -5, ui.RGBA(0, 0, 0, 0.05)).
				Shadow(0, 8, 10, -6, ui.RGBA(0, 0, 0, 0.05)).
				Label(msgs.ChatScrollBottomLabel()).Tooltip(tip)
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

		// 右上角实底环境卡片浮层（空处点击穿透至下方消息流，不占用正文列宽）。
		a.buildEnvironmentCard(c, view, width, p)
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
