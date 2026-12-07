// chat_transcript.go 负责面向指定 ChatPane 的虚拟化对话流列表渲染、浮层键隔离与子会话布局裁剪。
package transcript

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildTranscriptFor 为目标 ChatPane 渲染消息流：时间分隔线、回合归并、顶部/底部轻渐隐、左侧问题导航、划词引用与「回到底部」。
func (a *view) buildTranscriptFor(c *ui.Context, view *state.SessionView, cp *pane.ChatPane, p theme.Palette) {
	if cp == nil {
		cp = a.ActivePane()
	}
	if cp == nil {
		cp = pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	}
	msgs := locales.In(c.Locale())
	isLegacy := a.IsLegacyPrimaryPane(cp)
	isChild := cp.Mode == pane.ModeChild
	sid := paneSessionID(cp, view)
	cwd := a.paneCWD(cp, view)

	// 严格使用目标窗格独占的 Markdown 选项槽，彻底停止原地覆写全局 a.Md。
	mdOpts := chatmd.OptionsForPane(a.App, a.host.Markdown, c, cp, p, cwd, 0, chatmd.KindReply)
	reduced := a.ReduceMotion(c)
	// 出字的节奏归 streamPace（buildReplySegmentFor 只交给它放出来的前缀）：
	// Direct 直接放出当前前缀、不叠第二层 CatchUp/carry 抖动；
	// CompleteTail 对齐 Electron stream-tail.ts 补齐/暂缓末尾未闭合标记并在露出时从 0% 起淡入；
	// Phrase=32ms 配合 Fade=400ms 让 60/120Hz 屏上新字首帧透明度压在 ≤8%；Rush=120ms 在流式结束时干净收尾。
	revealFade := anim.PaceFade
	if reduced {
		revealFade = -1
	}
	mdOpts.Reveal = &markdown.Reveal{
		Unit:         markdown.ByCharacter,
		Fade:         revealFade,
		Phrase:       32 * time.Millisecond,
		Rush:         120 * time.Millisecond,
		Direct:       true,
		CompleteTail: true,
	}
	if isLegacy {
		syncLegacyMarkdownOptions(&a.Composer.Md, mdOpts)
	}

	vp := a.TranscriptViewportFor(cp, view)
	envState := a.EnvCardStateFor(cp)
	now := c.Now()
	a.syncReturnToBottom(vp, now)
	running := view.Cancel != nil
	items, startRound, endRound, totalRounds, roundWeights := sessionTranscriptItemsWindowedForApp(a.App, view, vp, running, a.Prefs.ShowThinking, isChild)
	hasLater := endRound < totalRounds
	pendingPlan, pendingPlanExtra := chattools.PendingPlanApprovalForSession(a.App, sid)
	if !hasLater {
		if pendingPlan != nil {
			items = spliceTranscriptBeforeTail(items, state.TranscriptItem{
				Kind: state.ItemPlanApproval, Key: "plan-approval-" + pendingPlan.Req.ID, RoundIdx: -1,
			})
		}
		if !isChild && a.Prefs.TodoInTranscript() && cards.HasOpenSessionTodos(a.App, view) {
			items = spliceTranscriptBeforeTail(items, state.TranscriptItem{
				Kind: state.ItemTodoCard, Key: "todo-transcript-" + view.UiKey(), RoundIdx: -1,
			})
		}
		if (!isChild && a.RT != nil && a.RT.Plugins != nil && a.RT.Plugins.HasConversationCards(sid)) || (isChild && cp.Child.RenderTurnFooter != nil) {
			items = spliceTranscriptBeforeTail(items, state.TranscriptItem{
				Kind: state.ItemConversationCard, Key: "plugin-conv-cards-" + view.UiKey(), RoundIdx: -1,
			})
		}
	}

	maxW := a.ChatMaxWidth()
	sessionKey := view.UiKey()
	wrap := ui.Box(paneKey(cp, c, "transcript-wrap")).Grow(1).MinHeight(0).FillWidth()
	// 记录上一帧 itemSlack 是否实际参与构建与测量：若在视口和 overscan 之外，它未按 vp.Slack 计入 MaxY，
	// 此时视口下方已有足够正文，锁定结束后可直接清零，避免用虚拟列表估算行高算出假余量。
	slackMeasured := ui.Local(wrap, paneScopedKey(cp, "slack-measured-"+sessionKey), func() float32 { return 0 })

	// 读者刚点开、收起了一段时按住位置；末尾还垫着空白时也不跟，新内容先填进空白，填满了才往下推。
	holding := now.Before(vp.HoldUntil)
	if holding {
		c.After(vp.HoldUntil.Sub(now))
	} else if vp.Slack > 0 {
		needed := float32(0)
		if *slackMeasured > 0 && vp.ScrollState.Y > 0.5 && vp.ScrollState.MaxY > 0.5 {
			needed = max(0, vp.ScrollState.Y-vp.ScrollState.MaxY+*slackMeasured)
		}
		if needed < vp.Slack-0.5 {
			vp.Slack = needed
		}
		if vp.Slack < 0.5 {
			vp.Slack = 0
		}
	}
	if vp.Slack > 0 {
		items = append(items, state.TranscriptItem{
			Kind: state.ItemSlack, Key: "transcript-slack", RoundIdx: -1,
		})
	}
	vp.ListState.Key = func(i int) any {
		if i >= 0 && i < len(items) {
			return items[i].Key
		}
		return i
	}
	vp.ListState.FollowEnd = !holding && vp.Slack == 0 && !hasLater
	if reduced {
		vp.ListState.FollowAnimation = nil
	} else {
		vp.ListState.FollowAnimation = updateSessionFollowAnimation(vp, now)
	}

	// 优先采用目标窗格当前帧舞台宽度，单屏回落全局 ChatSplit.StageW、wrap 与窗格容器句柄宽度。
	width := cp.StageW
	if width <= 0 && isLegacy {
		width = a.ChatSplit.StageW
	}
	if width <= 0 {
		width = wrap.Bounds().W
	}
	if width <= 0 {
		width = cp.PaneHandle.Bounds(c).W
	}
	if width <= 0 && isLegacy {
		width = a.ChatPaneHandle.Bounds(c).W
	}
	// 对齐旧版 Electron ChildConversation 直接复用 Transcript（conversation.css `.plume-transcript-view`）：
	// 主会话与子会话共用 ChatColumnInsets（<520px 左右 28px，>=520px 左 48px / 右 24–48px）与最大内容列宽。
	padLeft, padRight := kit.ChatColumnInsets(width, maxW)
	minColW := float32(240)
	if isChild {
		minColW = 200
	}
	bubbleColMaxW := max(minColW, min(maxW, max(minColW, width-padLeft-padRight)))

	// 跟踪末尾流式渐显是否完成，防止答完后末尾还在淡入时提前把运行行收走或闪回。
	lastReplyRevealed := true
	// 指针停在第几轮的哪一行上：单独成行的收尾页脚跟着整轮悬停显出来（对齐旧 Plume group/turn）。
	hoveredTurn := -1
	selectedFrom := "assistant"
	var focusedRowRect ui.Rect

	*slackMeasured = 0
	wrap.Children(func() {
		sessionHost := ui.Box(paneKey(cp, c, "transcript-session-"+sessionKey)).Fill().Clip()
		freshMount := anim.IsFreshMount(c, sessionHost)
		var listEl ui.Element
		chipCopyMap := map[uint64]map[int]string{}
		trackCards := a.host.SyncVisiblePluginCards != nil
		var visibleCards VisiblePluginCards
		if trackCards {
			visibleCards = VisiblePluginCards{CallIDs: map[string]struct{}{}, DeliverySeqs: map[int]struct{}{}, ConversationCardIDs: map[string]struct{}{}}
		}
		sessionHost.Children(func() {
			applyTranscriptWindowPendingScroll(vp, items)
			listEl = ui.List(paneKey(cp, c, "transcript-"+sessionKey), &vp.ListState, len(items), func(i int) {
				it := items[i]
				if trackCards {
					recordVisiblePluginCardItem(it, sid, view, &visibleCards)
				}
				if it.Kind == state.ItemSlack {
					*slackMeasured = vp.Slack
					ui.Box(c).FillWidth().Height(vp.Slack)
					return
				}
				topGap := it.TopGap
				if it.Kind == state.ItemReply && it.ReplyDoc != nil && it.ReplyChunkIdx > 0 {
					topGap = it.ReplyDoc.ChunkTopGap(c, it.ReplyChunkIdx, mdOpts.Theme)
				}
				rowEl := ui.Row(c).FillWidth().Justify(ui.Center).Padding(topGap, padRight, 0, padLeft)
				if it.Kind != state.ItemUser && it.Kind != state.ItemShowEarlier && it.Kind != state.ItemShowLater && it.Turn >= 0 && rowEl.Hovered() {
					hoveredTurn = it.Turn
				}
				if rowEl.FocusWithin() {
					if it.Kind == state.ItemUser {
						selectedFrom = "user"
					}
					focusedRowRect = rowEl.Bounds()
				}
				rowEl.Children(func() {
					innerCol := ui.Column(c).Grow(1).MinWidth(0).MaxWidth(maxW)
					innerCol.Children(func() {
						switch it.Kind {
						case state.ItemShowEarlier, state.ItemShowLater:
							a.buildTranscriptWindowButtonFor(c, cp, vp, it, items, totalRounds, roundWeights, p)
						case state.ItemUser:
							if it.ShowTimeSep && !isChildFirstUserMsg(view, cp, it.Msg) {
								a.buildConversationTime(c, it.Msg.CreatedAt, now, p)
							}
							if it.Msg != nil && it.Msg.Peer != nil {
								a.buildPeerLetterMessageFor(c, cp, it.Msg, p)
							} else if it.Msg != nil && (it.Msg.Delivery != nil || cards.IsSpawnedReportDelivery(it.Msg)) {
								a.buildDeliveryMessageFor(c, view, cp, it.Msg, bubbleColMaxW, p)
							} else if isChildFirstUserMsg(view, cp, it.Msg) && cp.Child.RenderFirstUserMsg(c, p, it.Msg.SpokenText(), it.Msg.Id, bubbleColMaxW) {
							} else {
								a.buildUserBubbleFor(c, view, cp, it.Msg, it.IsLastUser, running, freshMount, bubbleColMaxW, p, chipCopyMap)
							}
						case state.ItemThinking:
							a.buildThinkingBlockFor(c, view, cp, it.Msg, it.ThinkingLive, p)
						case state.ItemToolGroup:
							a.buildToolGroupOrPluginCardsFor(c, view, cp, it.GroupKey, it.GroupMembers, it.SessionActive, bubbleColMaxW, p)
						case state.ItemCompaction:
							a.buildCompactionRowFor(c, cp, it.Compaction, p)
						case state.ItemModelSwitch:
							a.buildModelSwitchRowFor(c, cp, it.Key, it.FromModel, it.ToModel, p)
						case state.ItemRetry:
							a.buildRetryRowFor(c, view, cp, it.Msg, p)
						case state.ItemReply:
							if it.Msg != nil && it.ReplyChunkIdx == 0 && it.Msg.Peer != nil {
								a.buildPeerLetterMessageFor(c, cp, it.Msg, p)
							} else if it.Msg != nil && it.ReplyChunkIdx == 0 && it.Msg.Delivery != nil {
								a.buildDeliveryMessageFor(c, view, cp, it.Msg, bubbleColMaxW, p)
							} else if it.ReplyDoc != nil {
								a.buildReplyChunkSegmentFor(c, view, cp, mdOpts, it.Msg, it.ReplyDoc, it.ReplyChunkIdx, it.UserSeq, it.IsLastRound, it.ShowActions, hoveredTurn == it.Turn, it.TurnStats, running, p)
							} else {
								revealed := a.buildReplySegmentFor(c, view, cp, mdOpts, it.Msg, it.UserSeq, it.IsLastRound, it.ShowActions, it.TurnStats, running, p)
								if it.IsTurnTail {
									lastReplyRevealed = revealed
								}
							}
						case state.ItemFooter:
							if !isChildSuppressedReply(view, cp, it.Msg) {
								footer := ui.Column(paneKey(cp, c, fmt.Sprintf("footer-wrap-%d", it.Msg.Id))).FillWidth()
								footer.Children(func() {
									a.buildReplyActionsFor(c, view, cp, it.Msg, footer, it.UserSeq, it.IsLastRound, hoveredTurn == it.Turn, it.TurnStats, running, p)
								})
							}
						case state.ItemDelivery:
							cards.BuildDeliveryCard(a.App, a.host.Cards, c, view, it.Key, it.TurnMessages, p)
						case state.ItemPlanApproval:
							ui.Column(c).FillWidth().Padding(12, 0, 12, 0).Children(func() {
								chattools.BuildPlanApprovalCardFor(a.App, a.host.Tools, c, cp, pendingPlan, pendingPlanExtra, p)
							})
						case state.ItemTodoCard:
							ui.Column(c).FillWidth().Padding(10, 0, 6, 0).Children(func() {
								cards.BuildTranscriptTodoCard(a.App, a.host.Cards, c, view, p)
							})
						case state.ItemConversationCard:
							a.buildConversationCardsFor(c, view, cp, bubbleColMaxW, p)
						case state.ItemTail:
							a.buildTranscriptTailFor(c, view, cp, it.TurnMessages, it.LastReplyMsg, it.SessionActive, lastReplyRevealed, p)
						}
						if it.HasTail {
							ui.Column(paneKey(cp, c, "embedded-tail")).FillWidth().Padding(6, 0, 0, 0).Children(func() {
								a.buildTranscriptTailFor(c, view, cp, it.TurnMessages, it.LastReplyMsg, it.SessionActive, lastReplyRevealed, p)
							})
						}
					})
				})
			}).Fill().Padding(20, 0, transcriptBottomInset, 0).TrackScroll(&vp.ScrollState).Selectable().
				Scrollbars(false)
		})
		if trackCards {
			a.host.SyncVisiblePluginCards(paneID(cp), sid, visibleCards)
		}
		listRect := listEl.Bounds()
		vp.SelQuote.ListRect = listRect
		listEl.ObserveInput(func(ev ui.InputEvent) {
			vp.SelQuote.ObserveListInput(ev, vp.ScrollState.Y)
		})
		// 挂载 macOS 原生橡皮筋回弹、外接鼠标平滑阻尼与独立统一 Overlay 滚动块（按窗格视口隔离状态与 Key）。
		anim.AttachNativeListPhysics(c, p, paneScopedKey(cp, "transcript-thumb-"+sessionKey), wrap, listEl, &vp.ScrollState, anim.NativeScrollOptions{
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
					a.addQuoteForPane(c, cp, selectedQuote, selectedFrom)
					vp.SelQuote.Dismiss()
				}
				m.Separator()
			}
			m.EditItems()
		})

		if vp.Returning && !vp.ScrollState.Scrolling() {
			vp.Returning = false
			vp.ListState.ScrollToEnd()
		}

		// 到达底部时清零离底未读计数，并按需收回视口上方多余已展开旧轮。
		distanceToBottom := vp.ScrollState.MaxY - vp.ScrollState.Y
		away := hasLater || (!vp.ListState.AtEnd() && !vp.Returning && distanceToBottom > backToLatestThreshold)
		if !hasLater && (vp.ListState.AtEnd() || distanceToBottom <= 8) {
			vp.UnreadWhileAway = 0
		}
		syncTranscriptWindowTrim(c, vp, items, startRound, endRound, totalRounds, roundWeights, listRect.H, distanceToBottom, holding)

		// 顶/底 8 段 ease-out 滚动渐隐：高度随已滚距离线性长出（顶 0→32px、底 0→48px，对齐 scroll.css）。
		if vp.ScrollState.Y > 0.5 {
			topFadeH := min(float32(32), vp.ScrollState.Y)
			ui.Box(paneKey(cp, c, "transcript-fade-top")).Absolute().Top(0).Left(0).Right(0).Height(topFadeH).
				IgnoreInput(true).ZIndex(10).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.FillGradient(r, anim.PlumeEdgeFadeGradient(p.Shell, 180), 0)
			})
		}
		if distanceToBottom > 1 && !vp.ListState.AtEnd() {
			botFadeH := min(float32(48), distanceToBottom)
			ui.Box(paneKey(cp, c, "transcript-fade-bottom")).Absolute().Bottom(0).Left(0).Right(0).Height(botFadeH).
				IgnoreInput(true).ZIndex(10).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.FillGradient(r, anim.PlumeEdgeFadeGradient(p.Shell, 0), 0)
			})
		}

		// 划词选中后在选区正上方浮出「引用到输入框」及插件扩展动作浮条。
		a.buildSelectionQuotePopoverFor(c, view, cp, listEl, listRect, focusedRowRect, selectedQuote, selectedFrom, now, p)

		// 左侧放大镜式问题导航（对齐 Electron Transcript.tsx：主会话、分屏、独立窗与子会话 >= 2 个用户提问时均显示）。
		a.buildQuestionNavFor(c, view, cp, items, startRound, totalRounds, roundWeights, width, p)

		// 正圆「回到底部」按钮（带离底新内容强调色提示点，常驻居中容器保证原位退场不塌陷）。
		ui.Row(paneKey(cp, c, "scroll-bottom-wrap")).Absolute().Left(0).Right(0).Bottom(12).Height(32).Justify(ui.Center).PassThrough().ZIndex(20).Children(func() {
			if !away {
				return
			}
			tip := msgs.ChatScrollLatest()
			if vp.UnreadWhileAway > 0 {
				tip = msgs.ChatScrollNewContent()
			}
			back := ui.ButtonBase(paneKey(cp, c, "scroll-bottom")).Size(32, 32).Radius(16).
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
				if vp.UnreadWhileAway > 0 {
					ui.Box(c).Absolute().Top(5).Right(5).Size(6, 6).Radius(3).Background(p.Accent).IgnoreInput(true)
				}
			})
			back.OnClick(func() {
				if hasLater {
					vp.ResetToLatest()
					return
				}
				vp.UnreadWhileAway = 0
				vp.PendingJumpMsgID = 0
				vp.PendingAnchorKey = ""
				vp.Window.Latest()
				a.returnToBottom(vp, now, reduced)
			})
		})

		activePane := a.ActivePane()
		ownsEnvCard := !isChild && envState != nil && (cp.IsPopout() || !a.Composer.Panes.IsSplit() || activePane == nil || activePane.ID == cp.ID)
		if !isChild && !(ownsEnvCard && envState.DockedActive) {
			if ownsEnvCard && a.host.BuildEnvironmentCard != nil {
				prev := a.Overlays.RenderPane
				a.Overlays.RenderPane = cp
				a.host.BuildEnvironmentCard(c, view, width, p)
				a.Overlays.RenderPane = prev
			}
			stageH := wrap.Bounds().H
			if stageH <= 0 {
				stageH = cp.PaneHandle.Bounds(c).H
			}
			if stageH <= 0 && isLegacy {
				stageH = a.ChatPaneHandle.Bounds(c).H
			}
			prev := a.Overlays.RenderPane
			a.Overlays.RenderPane = cp
			cards.BuildFloatingTodoCard(a.App, a.host.Cards, c, view, width, stageH, p)
			a.Overlays.RenderPane = prev
		}
	})
}
