// chat_transcript.go 负责虚拟化对话流列表渲染、条目签名缓存与跨元素选区文本拼接。
package transcript

import (
	"fmt"
	"plume/internal/app/state/kit"
	"strings"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func transcriptItemsSignature(v *state.SessionView, running, showThinking bool) uint64 {
	messages := v.Messages
	h := uint64(14695981039346656037)
	h = kit.FnvMixBool(h, running)
	h = kit.FnvMixBool(h, showThinking)
	if v.LastStop != nil {
		h = kit.FnvMixString(h, string(v.LastStop.Reason))
		h = kit.FnvMixString(h, v.LastStop.Error)
	}
	h = kit.FnvMixUint64(h, uint64(len(v.CompactionRuns)))
	for _, r := range v.CompactionRuns {
		h = kit.FnvMixString(h, r.ID)
		h = kit.FnvMixString(h, r.Status)
		h = kit.FnvMixString(h, r.Via)
		h = kit.FnvMixString(h, r.Note)
		h = kit.FnvMixString(h, r.Error)
		h = kit.FnvMixUint64(h, uint64(r.BeforeMsgs))
		h = kit.FnvMixUint64(h, uint64(r.AfterMsgs))
		h = kit.FnvMixUint64(h, uint64(r.AfterSeq))
	}
	h = kit.FnvMixUint64(h, uint64(len(messages)))
	for _, m := range messages {
		h = kit.FnvMixUint64(h, uint64(m.Id))
		h = kit.FnvMixUint64(h, uint64(m.Seq))
		h = kit.FnvMixBool(h, m.Mine)
		h = kit.FnvMixBool(h, m.Steered)
		h = kit.FnvMixString(h, m.ModelID)
		h = kit.FnvMixBool(h, m.Done)
		h = kit.FnvMixBool(h, m.ReplyChunkReady())
		h = kit.FnvMixBool(h, m.Stopped)
		h = kit.FnvMixBool(h, m.Failed != "")
		h = kit.FnvMixUint64(h, uint64(len(m.Text)))
		h = kit.FnvMixUint64(h, uint64(len(m.DisplayText)))
		h = kit.FnvMixUint64(h, uint64(len(m.FileRefs)))
		h = kit.FnvMixUint64(h, uint64(len(m.Images)))
		h = kit.FnvMixBool(h, strings.TrimSpace(m.Text) != "")
		h = kit.FnvMixBool(h, m.Thinking != "")
		h = kit.FnvMixBool(h, hasVisibleRetryRows(m))
		h = kit.FnvMixUint64(h, uint64(m.CreatedAt.UnixNano()))
		h = kit.FnvMixUint64(h, uint64(m.StartedAt.UnixNano()))
		h = kit.FnvMixUint64(h, uint64(m.FirstWordAt.UnixNano()))
		h = kit.FnvMixUint64(h, uint64(m.FinishedAt.UnixNano()))
		h = kit.FnvMixUint64(h, uint64(m.OutputTokens))
		h = kit.FnvMixUint64(h, uint64(len(m.ToolCalls)))
		for _, tc := range m.ToolCalls {
			h = kit.FnvMixString(h, tc.Id)
			h = kit.FnvMixString(h, tc.Name)
			h = kit.FnvMixBool(h, tc.Pending)
			h = kit.FnvMixBool(h, tc.Done)
			h = kit.FnvMixBool(h, chattools.IsUnclassifiedPendingTool(tc))
			h = kit.FnvMixString(h, tc.Category())
			if tc.Changes != nil {
				h = kit.FnvMixUint64(h, uint64(len(tc.Changes.IDs)))
				h = kit.FnvMixString(h, tc.Changes.Warning)
			}
		}
	}
	return h
}

func SessionTranscriptItemsCached(v *state.SessionView, running, showThinking bool) []state.TranscriptItem {
	sig := transcriptItemsSignature(v, running, showThinking)
	if v.TranscriptCacheValid && v.TranscriptCacheSig == sig && v.TranscriptCacheCount == len(v.Messages) {
		return v.TranscriptCacheItems[:len(v.TranscriptCacheItems):len(v.TranscriptCacheItems)]
	}
	items := BuildTranscriptItemsForView(v, running, showThinking)
	v.TranscriptCacheItems = items
	v.TranscriptCacheSig = sig
	v.TranscriptCacheCount = len(v.Messages)
	v.TranscriptCacheValid = true
	return items[:len(items):len(items)]
}

// buildTranscript 画消息流：时间分隔线、回合归并、顶部/底部轻渐隐、左侧放大镜问题导航、划词引用和正圆「回到底部」。
func (a *view) buildTranscript(c *ui.Context, view *state.SessionView, p theme.Palette) {
	msgs := locales.In(c.Locale())
	a.Md.Theme = chatmd.ReplyMarkdownTheme(a.App, p)
	a.Md.WrapCode = true
	a.Md.ShareSelection = true
	// 出字的节奏归 streamPace（buildReplySegment 只交给它放出来的前缀）：
	// Direct 直接放出当前前缀、不叠第二层 CatchUp/carry 抖动；
	// CompleteTail 对齐 Electron stream-tail.ts 补齐/暂缓末尾未闭合标记并在露出时从 0% 起淡入；
	// Phrase=32ms 配合 Fade=400ms 让 60/120Hz 屏上新字首帧透明度压在 ≤8%（消除 100ms 大组末字 25–30% 实色蹦出）；
	// Rush=120ms 在流式结束时干净收尾。
	a.Md.Reveal = &markdown.Reveal{
		Unit:         markdown.ByCharacter,
		Fade:         anim.PaceFade,
		Phrase:       32 * time.Millisecond,
		Rush:         120 * time.Millisecond,
		Direct:       true,
		CompleteTail: true,
	}
	reduced := a.ReduceMotion(c)
	if reduced {
		a.Md.Reveal.Fade = -1
	}
	now := c.Now()
	a.syncReturnToBottom(view, now)
	running := view.Cancel != nil
	items := SessionTranscriptItemsCached(view, running, a.Prefs.ShowThinking)
	pendingPlan, pendingPlanExtra := chattools.PendingPlanApprovalForSession(a.App, view.Id)
	items = spliceTranscriptPlanItem(items, pendingPlan)

	maxW := a.ChatMaxWidth()
	sessionKey := view.UiKey()
	wrap := ui.Box(c.Key("transcript-wrap")).Grow(1).MinHeight(0).FillWidth()
	// 记录上一帧 itemSlack 是否实际参与构建与测量：若在视口和 overscan 之外，它未按 view.slack 计入 MaxY，
	// 此时视口下方已有足够正文，锁定结束后可直接清零，避免用虚拟列表估算行高算出假余量。
	slackMeasured := ui.Local(wrap, "slack-measured-"+sessionKey, func() float32 { return 0 })

	// 读者刚点开、收起了一段时按住位置；末尾还垫着空白时也不跟，新内容先填进空白，填满了才往下推。
	holding := now.Before(view.HoldUntil)
	if holding {
		c.After(view.HoldUntil.Sub(now))
	} else if view.Slack > 0 {
		// 空白只留视口里还用得着的那截：当前位置要它撑着的部分。往上滚、内容长高都让它缩，只缩不长。
		// Y、MaxY 是上一帧带着这块空白排出来的；已在顶部、整页放得下或空白行不在视口附近时无需垫底空白。
		needed := float32(0)
		if *slackMeasured > 0 && view.ScrollState.Y > 0.5 && view.ScrollState.MaxY > 0.5 {
			needed = max(0, view.ScrollState.Y-view.ScrollState.MaxY+*slackMeasured)
		}
		if needed < view.Slack-0.5 {
			view.Slack = needed
		}
		if view.Slack < 0.5 {
			view.Slack = 0
		}
	}
	if view.Slack > 0 {
		items = append(items, state.TranscriptItem{
			Kind: state.ItemSlack,
			Key:  "transcript-slack",
		})
	}
	view.ListState.Key = func(i int) any {
		if i >= 0 && i < len(items) {
			return items[i].Key
		}
		return i
	}
	view.ListState.FollowEnd = !holding && view.Slack == 0
	if reduced {
		view.ListState.FollowAnimation = nil
	} else {
		view.ListState.FollowAnimation = updateSessionFollowAnimation(view, now)
	}

	// 优先采用当前帧对话列实际宽度，避免滞后一帧读 Bounds() 造成留白错拍或二次重排；
	// 仅在无主框架上下文时依次回退到 wrap 与 chat-pane 的几何宽度。
	width := a.ChatSplit.StageW
	if width <= 0 {
		width = wrap.Bounds().W
	}
	if width <= 0 {
		width = a.ChatPaneHandle.Bounds(c).W
	}
	padLeft, padRight := kit.ChatColumnInsets(width, maxW)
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
		sessionHost := ui.Box(c.Key("transcript-session-" + sessionKey)).Fill().Clip()
		freshMount := anim.IsFreshMount(c, sessionHost)
		var listEl ui.Element
		chipCopyMap := map[uint64]map[int]string{}
		sessionHost.Children(func() {
			listEl = ui.List(c.Key("transcript-"+sessionKey), &view.ListState, len(items), func(i int) {
				it := items[i]
				if it.Kind == state.ItemSlack {
					*slackMeasured = view.Slack
					ui.Box(c).FillWidth().Height(view.Slack)
					return
				}
				topGap := it.TopGap
				if it.Kind == state.ItemReply && it.ReplyDoc != nil && it.ReplyChunkIdx > 0 {
					topGap = it.ReplyDoc.ChunkTopGap(c, it.ReplyChunkIdx, a.Md.Theme)
				}
				rowEl := ui.Row(c).FillWidth().Justify(ui.Center).Padding(topGap, padRight, 0, padLeft)
				if it.Kind != state.ItemUser && rowEl.Hovered() {
					hoveredTurn = it.Turn
				}
				if rowEl.FocusWithin() {
					if it.Kind == state.ItemUser {
						selectedFrom = "user"
					}
					focusedRowRect = rowEl.Bounds()
				}
				rowEl.Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).MaxWidth(maxW).Children(func() {
						switch it.Kind {
						case state.ItemUser:
							if it.ShowTimeSep {
								a.buildConversationTime(c, it.Msg.CreatedAt, now, p)
							}
							a.buildUserBubble(c, view, it.Msg, it.IsLastUser, running, freshMount, bubbleColMaxW, p, chipCopyMap)
						case state.ItemThinking:
							a.buildThinkingBlock(c, view, it.Msg, it.ThinkingLive, p)
						case state.ItemToolGroup:
							chattools.BuildToolGroup(a.App, c, view, it.GroupKey, it.GroupMembers, it.SessionActive, p)
						case state.ItemCompaction:
							a.buildCompactionRow(c, it.Compaction, p)
						case state.ItemModelSwitch:
							a.buildModelSwitchRow(c, it.Key, it.FromModel, it.ToModel, p)
						case state.ItemRetry:
							a.buildRetryRow(c, view, it.Msg, p)
						case state.ItemReply:
							if it.ReplyDoc != nil {
								a.buildReplyChunkSegment(c, it.Msg, it.ReplyDoc, it.ReplyChunkIdx, it.ShowActions, hoveredTurn == it.Turn, it.TurnStats, running, p)
							} else {
								revealed := a.buildReplySegment(c, view, it.Msg, it.ShowActions, it.TurnStats, running, p)
								if it.IsTurnTail {
									lastReplyRevealed = revealed
								}
							}
						case state.ItemFooter:
							footer := ui.Column(c.Key(fmt.Sprintf("footer-wrap-%d", it.Msg.Id))).FillWidth()
							turnHovered := hoveredTurn == it.Turn
							footer.Children(func() {
								a.buildReplyActions(c, it.Msg, footer, turnHovered, it.TurnStats, running, p)
							})
						case state.ItemDelivery:
							cards.BuildDeliveryCard(a.App, c, view, it.Key, it.TurnMessages, p)
						case state.ItemPlanApproval:
							ui.Column(c).FillWidth().Padding(12, 0, 12, 0).Children(func() {
								chattools.BuildPlanApprovalCard(a.App, c, pendingPlan, pendingPlanExtra, p)
							})
						case state.ItemTail:
							a.buildTranscriptTail(c, view, it.TurnMessages, it.LastReplyMsg, it.SessionActive, lastReplyRevealed, p)
						}
						if it.HasTail {
							ui.Column(c.Key("embedded-tail")).FillWidth().Padding(6, 0, 0, 0).Children(func() {
								a.buildTranscriptTail(c, view, it.TurnMessages, it.LastReplyMsg, it.SessionActive, lastReplyRevealed, p)
							})
						}
					})
				})
			}).Fill().Padding(20, 0, transcriptBottomInset, 0).TrackScroll(&view.ScrollState).Selectable().
				Scrollbars(false)
		})
		listRect := listEl.Bounds()
		view.SelQuote.ListRect = listRect
		listEl.ObserveInput(func(ev ui.InputEvent) {
			view.SelQuote.ObserveListInput(ev, view.ScrollState.Y)
		})
		// 挂载 macOS 原生橡皮筋回弹、外接鼠标平滑阻尼与独立统一 Overlay 滚动块。
		anim.AttachNativeListPhysics(c, p, "transcript-thumb-"+sessionKey, wrap, listEl, &view.ScrollState, anim.NativeScrollOptions{
			Reduced:     reduced,
			TopInset:    6,
			BottomInset: 6,
		})

		// 划词复制与引用：还原用户气泡中的内联附件芯片占位符并清理链接图标残留占位字符。
		listEl.CopyData(func(parts []ui.SelectedText) transfer.Data {
			return display.CopyDataForSelection(parts, chipCopyMap)
		})
		selectedParts := listEl.SelectedTexts()
		selectedQuote := display.FormatSelectedTexts(selectedParts, chipCopyMap)
		listEl.ContextMenu(func(m *ui.Menu) {
			if selectedQuote != "" {
				if m.Item(msgs.ChatQuoteToComposer()).Chosen() {
					a.Bus.AddQuote(c, selectedQuote, selectedFrom)
					view.SelQuote.Dismiss()
				}
				m.Separator()
			}
			m.EditItems()
		})

		if view.Returning && !view.ScrollState.Scrolling() {
			view.Returning = false
			view.ListState.ScrollToEnd()
		}

		// 到达底部时清零离底未读计数。
		distanceToBottom := view.ScrollState.MaxY - view.ScrollState.Y
		away := !view.ListState.AtEnd() && !view.Returning && distanceToBottom > backToLatestThreshold
		if view.ListState.AtEnd() || distanceToBottom <= 8 {
			view.UnreadWhileAway = 0
		}

		// 顶/底 8 段 ease-out 滚动渐隐：高度随已滚距离线性长出（顶 0→32px、底 0→48px，对齐 scroll.css）。
		if view.ScrollState.Y > 0.5 {
			topFadeH := min(float32(32), view.ScrollState.Y)
			ui.Box(c.Key("transcript-fade-top")).Absolute().Top(0).Left(0).Right(0).Height(topFadeH).
				IgnoreInput(true).ZIndex(10).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.FillGradient(r, anim.PlumeEdgeFadeGradient(p.Shell, 180), 0)
			})
		}
		if distanceToBottom > 1 && !view.ListState.AtEnd() {
			botFadeH := min(float32(48), distanceToBottom)
			ui.Box(c.Key("transcript-fade-bottom")).Absolute().Bottom(0).Left(0).Right(0).Height(botFadeH).
				IgnoreInput(true).ZIndex(10).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.FillGradient(r, anim.PlumeEdgeFadeGradient(p.Shell, 0), 0)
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
			if view.UnreadWhileAway > 0 {
				tip = msgs.ChatScrollNewContent()
			}
			back := ui.ButtonBase(c.Key("scroll-bottom")).Size(32, 32).Radius(16).
				Background(p.Float).Center().Cursor(ui.CursorPointer).
				Shadow(0, 20, 25, -5, ui.RGBA(0, 0, 0, 0.05)).
				Shadow(0, 8, 10, -6, ui.RGBA(0, 0, 0, 0.05)).
				Label(msgs.ChatScrollBottomLabel()).Tooltip(tip)
			p.Motion(back, anim.BackToLatestTransition())
			borderCol := p.LineSoft
			iconCol := p.InkMuted
			if back.Hovered() {
				borderCol = p.Ink.Alpha(0.15)
				iconCol = p.Ink
			}
			back.Border(1, borderCol)
			back.Children(func() {
				p.Hover(ui.Icon(c, icons.ArrowDown).Size(14, 14).TextColor(iconCol))
				if view.UnreadWhileAway > 0 {
					ui.Box(c).Absolute().Top(5).Right(5).Size(6, 6).Radius(3).Background(p.Accent).IgnoreInput(true)
				}
			})
			reduced := a.ReduceMotion(c)
			back.OnClick(func() {
				view.UnreadWhileAway = 0
				a.returnToBottom(view, now, reduced)
			})
		})

		// 右上角实底环境卡片浮层（空处点击穿透至下方消息流，不占用正文列宽）。
		a.Bus.BuildEnvironmentCard(c, view, width, p)
		// 宽列 >=772px 时在右上角悬浮渲染待办清单卡（结合转录区实测高度避让环境卡且永不被底边裁切）。
		stageH := wrap.Bounds().H
		if stageH <= 0 {
			stageH = a.ChatPaneHandle.Bounds(c).H
		}
		cards.BuildFloatingTodoCard(a.App, c, view, width, stageH, p)
	})
}

func joinSelectedTexts(parts []ui.SelectedText) string {
	return display.FormatSelectedTexts(parts, nil)
}
