// chat_dividers.go 渲染对话流中的上下文压缩/模型切换分隔行、协作来信/投递行与插件工具卡片派发。
package transcript

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildCompactionRowFor(cp *pane.ChatPane, run *session.CompactionRun) {
	if run == nil {
		return
	}
	cards.BuildCompactionRow(paneScopedKey(cp, "cmp-div-"+run.ID), run, ui.Untrack(a.reducedReader(theme.Reader())))
}
func (a *view) buildModelSwitchRowFor(cp *pane.ChatPane, key, fromModel, toModel string) {
	display.DividerRow(display.DividerRowSpec{
		Key:  paneScopedKey(cp, "msw-div-"+key),
		Icon: icons.RefreshCw,
		Text: func() string { return locales.ModelSwitchDivider(fromModel, toModel) },
	})
}

func (a *view) buildPeerLetterMessageFor(cp *pane.ChatPane, msg *state.ChatMessage) {
	if msg == nil || msg.Peer == nil || len(msg.Peer.Letters) == 0 {
		return
	}
	body := strings.TrimSpace(msg.SpokenText())
	if body == "" {
		body = strings.TrimSpace(msg.Text)
	}
	baseKey := paneScopedKey(cp, fmt.Sprintf("peer-msg-%d", msg.Id))
	specs := cards.ExtractPeerLetterSpecs(baseKey, msg.Peer, body, msg.CreatedAt, ui.Untrack(a.reducedReader(theme.Reader())), a.host.OpenSession)
	if len(specs) == 0 {
		return
	}
	cards.BuildPeerLetterGroup(baseKey, specs)
}

func (a *view) buildCollabMessageRowsFor(view *state.SessionView, cp *pane.ChatPane, msg *state.ChatMessage, width float32, showDelivery, showPeer bool) {
	if showDelivery {
		a.buildDeliveryMessageFor(view, cp, msg, width)
	}
	if showPeer {
		a.buildPeerLetterMessageFor(cp, msg)
	}
}

func (a *view) buildDeliveryMessageFor(view *state.SessionView, cp *pane.ChatPane, msg *state.ChatMessage, width float32) {
	if msg == nil {
		return
	}
	rawBody := strings.TrimSpace(msg.SpokenText())
	if rawBody == "" {
		rawBody = strings.TrimSpace(msg.Text)
	}
	parsedTitle, cleanBody, parsedReport := cards.StripSpawnedReportEnvelope(rawBody)
	if msg.Delivery == nil && !parsedReport {
		return
	}
	body := rawBody
	if parsedReport {
		body = cleanBody
	}
	sid := paneSessionID(cp, view)
	spec := cards.DeliveryRowSpec{
		Key: paneScopedKey(cp, fmt.Sprintf("deliv-msg-%d", msg.Id)), PaneID: paneID(cp), SessionID: sid, MessageSeq: msg.Seq,
		Body: body, Width: width, Reduced: ui.Untrack(a.reducedReader(theme.Reader())), OnOpenSource: a.host.OpenSession,
	}
	if msg.Delivery != nil {
		d := msg.Delivery
		spec.DeliveryKind = d.Kind
		spec.SourceSession = d.SourceSession
		spec.TargetSession = d.TargetSession
		spec.ToolCallID = d.ToolCallID
		spec.Status = d.Status
		spec.Summary = d.Summary
		spec.Details = d.Details
	} else {
		spec.DeliveryKind = "spawned_report"
		spec.Status = "done"
		spec.Summary = parsedTitle
		spec.Title = parsedTitle
	}
	if spec.Summary == "" {
		spec.Summary = parsedTitle
	}
	if spec.Title == "" {
		spec.Title = parsedTitle
	}
	specs := cards.ExtractSpawnedReportSpecs(spec, rawBody)
	for i := range specs {
		if specs[i].SourceSession == "" {
			matchTitle := strings.TrimSpace(specs[i].Title)
			if matchTitle == "" {
				matchTitle = strings.TrimSpace(specs[i].Summary)
			}
			for _, sum := range a.app.Sessions {
				if matchTitle == "" || sum.SpawnOriginID() != sid {
					continue
				}
				matchedMeta := sum.SpawnedFromMeta != nil && strings.EqualFold(strings.TrimSpace(sum.SpawnedFromMeta.Name), matchTitle)
				matchedTitle := strings.EqualFold(strings.TrimSpace(sum.Title), matchTitle)
				if matchedMeta || matchedTitle {
					specs[i].SourceSession = sum.ID
					break
				}
			}
		}
	}
	if len(specs) == 1 {
		cards.BuildDeliveryRow(a.app, a.host.Cards, specs[0])
		return
	}
	ui.Column().Key(spec.Key+"-multi").Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		for _, sp := range specs {
			cards.BuildDeliveryRow(a.app, a.host.Cards, sp)
		}
	})
}
func (a *view) buildToolCardReqFor(cp *pane.ChatPane, sid string, tc *state.ToolCallEntry, width float32) stateplugins.ToolCardReq {
	popout, windowID, newWebView := state.ResolveSessionWebViewTarget(a.app, cp)
	return stateplugins.ToolCardReq{
		PaneID: paneID(cp), SessionID: sid, CallID: tc.Id, ToolName: tc.Name,
		Input: tc.EffectiveInput(), Partial: tc.PartialInput, LiveOutput: tc.LiveOutput,
		Result: tc.Result, Details: tc.Details, Summary: tc.Summary, Status: tc.Status,
		Pending: tc.Pending, Done: tc.Done, IsError: tc.IsError, DurationMs: tc.DurationMs, StartedAt: tc.StartedAt,
		Width: width, Popout: popout, WindowID: windowID, NewWebView: newWebView,
	}
}
func (a *view) hasSpecialToolGroupMembers(cp *pane.ChatPane, sid string, members []state.ToolGroupMember) (hasPlugin, hasAnsweredBy bool) {
	for _, mb := range members {
		if mb.Call == nil {
			continue
		}
		hasAnsweredBy = hasAnsweredBy || strings.TrimSpace(mb.Call.AnsweredBy) != ""
		if !hasPlugin && a.matchToolCard(a.buildToolCardReqFor(cp, sid, mb.Call, 0)) {
			hasPlugin = true
		}
	}
	return hasPlugin, hasAnsweredBy
}

// buildToolGroupOrPluginCardsFor 以静态快照渲染工具组或插件工具卡（供非虚拟列表测试或局部复用）。
func (a *view) buildToolGroupOrPluginCardsFor(view *state.SessionView, cp *pane.ChatPane, groupKey string, members []state.ToolGroupMember, tailLive bool, width float32) {
	a.buildToolGroupOrPluginCardsLiveFor(
		view,
		cp,
		groupKey,
		func() []state.ToolGroupMember { return members },
		func() bool { return tailLive },
		func() float32 { return width },
	)
}

// buildToolGroupOrPluginCardsLiveFor 优先将常规工具组直连 tools.BuildToolGroupForLive 以保持流式跨步动画零重建，
// 仅在命中插件工具卡片或协作 AnsweredBy 注脚时按段落派发插件卡与媒体预览条。
func (a *view) buildToolGroupOrPluginCardsLiveFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	groupKey string,
	readMembers func() []state.ToolGroupMember,
	readTailLive func() bool,
	readWidth func() float32,
) {
	sid := paneSessionID(cp, view)
	specialMemo := ui.NewMemo(func() bool {
		_ = a.app.ViewSignal(sid, view).WatchMessages()
		_ = a.app.PluginsSignals().WatchCatalog()
		members := readMembers()
		for _, mb := range members {
			if mb.Call != nil && !mb.Call.Done {
				_ = mb.Call.WatchDeltaRev()
			}
		}
		hp, ha := a.hasSpecialToolGroupMembers(cp, sid, members)
		return hp || ha
	})
	ui.DynamicOn(specialMemo.Get, func(isSpecial bool) {
		if !isSpecial {
			chattools.BuildToolGroupForLive(a.app, a.host.Tools, view, cp, groupKey, readMembers, readTailLive)
			mediaSig := ui.NewMemo(func() string {
				_ = a.app.ViewSignal(sid, view).WatchMessages()
				return cards.ToolMediaStripSignature(view, readMembers(), nil)
			})
			ui.DynamicOn(mediaSig.Get, func(sig string) {
				if sig != "" {
					cards.BuildToolMediaStripForGroup(a.app, a.host.Cards, view, cp, sid, groupKey, ui.Untrack(readMembers))
				}
			})
			return
		}
		specialSig := ui.NewMemo(func() uint64 {
			if sig := a.app.ViewSignal(sid, view); sig != nil {
				_, _ = sig.WatchMessages(), sig.WatchRunning()
			}
			_ = a.app.PluginsSignals().WatchCatalog()
			return a.specialToolGroupSig(cp, sid, view, readMembers(), readTailLive != nil && readTailLive())
		})
		ui.DynamicOn(specialSig.Get, func(uint64) {
			members := ui.Untrack(readMembers)
			var width float32
			if readWidth != nil {
				// 宽度仅作首次挂载时的初始估算回退；后续拖拽缩放由插件卡片容器 Fill 与原生 box.Size() 响应式驱动，绝不重建外壳。
				width = ui.Untrack(readWidth)
			}
			tailLive := readTailLive != nil && ui.Untrack(readTailLive)
			hasPlugin, _ := a.hasSpecialToolGroupMembers(cp, sid, members)
			ui.Column().Key(paneScopedKey(cp, "tgrp-collab-"+groupKey)).Style(s.Width(s.Fill)).Children(func() {
				const (
					segKindNone uint8 = iota
					segKindTools
					segKindPlugin
					// toolGroupSiblingGap 用于连续同类单行协作插件卡的紧凑纵向间距。
					toolGroupSiblingGap float32 = 3
					// toolGroupCrossSegmentGap 用于混合工具组中插件卡片与普通工具胶囊切换时的块级间距，与 ItemToolGroup.TopGap(10) 对齐。
					toolGroupCrossSegmentGap float32 = 10
				)
				var pending, nonPluginMembers, pluginMembers []state.ToolGroupMember
				segIdx := 0
				prevKind := segKindNone
				segmentTopGap := func(curKind uint8) float32 {
					if prevKind == segKindNone {
						return 0
					}
					if prevKind != curKind {
						return toolGroupCrossSegmentGap
					}
					return toolGroupSiblingGap
				}
				flushPending := func(isTail bool) {
					if len(pending) == 0 {
						return
					}
					subKey := groupKey
					if hasPlugin || segIdx > 0 {
						subKey = fmt.Sprintf("%s-seg-%d", groupKey, segIdx)
					}
					topGap := segmentTopGap(segKindTools)
					prevKind = segKindTools
					segIdx++
					segMembers := pending
					pending = nil
					ui.Column().Key(paneScopedKey(cp, "tgrp-seg-wrap-"+subKey)).Style(s.Width(s.Fill), s.Padding(topGap, 0, 0, 0), s.Gap(3)).Children(func() {
						chattools.BuildToolGroupFor(a.app, a.host.Tools, view, cp, subKey, segMembers, isTail)
						for _, pmb := range segMembers {
							if pmb.Call != nil && strings.TrimSpace(pmb.Call.AnsweredBy) != "" {
								cards.BuildAnsweredBy(pmb.Call.AnsweredBy)
							}
						}
					})
				}
				for idx, mb := range members {
					if mb.Call != nil {
						req := a.buildToolCardReqFor(cp, sid, mb.Call, width)
						if a.matchToolCard(req) {
							flushPending(false)
							pluginMembers = append(pluginMembers, mb)
							singleMember := []state.ToolGroupMember{mb}
							fbKey := fmt.Sprintf("%s-fb-%d", groupKey, idx)
							req.BuildFallback = func() {
								chattools.BuildToolGroupFor(a.app, a.host.Tools, view, cp, fbKey, singleMember, false)
							}
							topGap := segmentTopGap(segKindPlugin)
							prevKind = segKindPlugin
							cardKey := fmt.Sprintf("tcard-%s-%d-%s", groupKey, idx, mb.Call.StableKey())
							ui.Column().Key(paneScopedKey(cp, cardKey)).Style(s.Width(s.Fill), s.Padding(topGap, 0, 0, 0), s.Gap(3)).Children(func() {
								cards.TryBuildPluginToolCard(a.host.Cards, req)
								if strings.TrimSpace(mb.Call.AnsweredBy) != "" {
									cards.BuildAnsweredBy(mb.Call.AnsweredBy)
								}
							})
							continue
						}
					}
					pending = append(pending, mb)
					nonPluginMembers = append(nonPluginMembers, mb)
				}
				flushPending(tailLive)
				if len(nonPluginMembers) > 0 {
					cards.BuildToolMediaStripForGroupExcluding(a.app, a.host.Cards, view, cp, sid, groupKey, nonPluginMembers, pluginMembers)
				}
			})
		})
	})
}

// thinkingStillWriting 对齐旧 Plume turn-blocks.ts thinkingLive：推理还在写，后面什么都还没有。
func thinkingStillWriting(m *state.ChatMessage) bool {
	return !m.Done && strings.TrimSpace(m.Text) == "" && len(m.ToolCalls) == 0
}

// ensureFooterAfterAgentStatus 在状态胶囊插入回合后整理紧邻尾槽与间距：
// 拆离前置行上内嵌的 HasTail 为胶囊之后的独立 ItemTail，回填同回合 Turn 以保持整回合悬停连贯，
// 并规范紧随胶囊之后的 ItemFooter 与 ItemTail 顶距。
func ensureFooterAfterAgentStatus(items []state.TranscriptItem) []state.TranscriptItem {
	out := make([]state.TranscriptItem, 0, len(items)+1)
	for i := 0; i < len(items); {
		if items[i].Kind == state.ItemAgentStatus && len(out) > 0 {
			prev := &out[len(out)-1]
			tail, hasTail := detachEmbeddedTail(prev)
			for i < len(items) && items[i].Kind == state.ItemAgentStatus {
				status := items[i]
				if status.Turn < 0 && status.RoundIdx >= 0 && prev.RoundIdx == status.RoundIdx && prev.Turn >= 0 {
					status.Turn = prev.Turn
				}
				out = append(out, status)
				i++
			}
			if hasTail {
				out = append(out, tail)
			}
			if i < len(items) && items[i].Kind == state.ItemFooter && items[i].TopGap < 6 {
				normalized := items[i]
				normalized.TopGap = 6
				out = append(out, normalized)
				i++
			}
			if i < len(items) && items[i].Kind == state.ItemTail && items[i].TopGap != tailDefaultTopGap {
				// 状态胶囊插在原独立等待行前时，尾槽不再紧跟用户消息，恢复紧凑 6pt 间距。
				normalized := items[i]
				normalized.TopGap = tailDefaultTopGap
				out = append(out, normalized)
				i++
			}
			continue
		}
		out = append(out, items[i])
		i++
	}
	return out
}

// spliceTranscriptBeforeTail 将单张末尾流式卡片插入消息流末尾并置于运行行（ItemTail）之前。
func spliceTranscriptBeforeTail(items []state.TranscriptItem, card state.TranscriptItem) []state.TranscriptItem {
	out := make([]state.TranscriptItem, 0, len(items)+2)
	out = append(out, items...)
	if len(out) > 0 {
		last := &out[len(out)-1]
		if last.Kind == state.ItemTail {
			tail := *last
			tail.TopGap = tailDefaultTopGap
			out[len(out)-1] = card
			return append(out, tail)
		}
		if tail, ok := detachEmbeddedTail(last); ok {
			return append(out, card, tail)
		}
	}
	return append(out, card)
}

// buildTranscriptWindowButtonFor 渲染消息流顶部「显示更早」与底部「显示后面」窗口翻页按钮。
func (a *view) buildTranscriptWindowButtonFor(cp *pane.ChatPane, vp *state.TranscriptViewport, it state.TranscriptItem, readSnap func() transcriptSnap, bumpWindow func()) {
	if vp == nil || it.WindowHiddenCount <= 0 {
		return
	}
	step := it.WindowStepCount
	if step <= 0 {
		step = kit.DefaultTranscriptWindowTurns
	}
	switch it.Kind {
	case state.ItemShowEarlier:
		labelFn := func() string { return locales.ChatShowEarlierRest(it.WindowHiddenCount) }
		if it.WindowHiddenCount > step {
			labelFn = func() string { return locales.ChatShowEarlier(step, it.WindowHiddenCount) }
		}
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(0, 0, 4, 0)).Children(func() {
			action.Button(action.ButtonSpec{
				Key:      paneScopedKey(cp, "transcript-show-earlier"),
				Label:    labelFn,
				Icon:     icons.ChevronUp,
				IconSize: 14,
				Tone:     action.ToneGhost,
				Size:     action.SizeSM,
				OnClick: func() {
					sn := ui.Untrack(readSnap)
					if vp.Window.HasLater(sn.totalRounds) || vp.ListEl == nil || !vp.ListEl.AtEnd() {
						for _, row := range sn.items {
							if row.Kind != state.ItemShowEarlier && row.Kind != state.ItemShowLater && row.Kind != state.ItemSlack {
								vp.PendingAnchorKey = row.Key
								break
							}
						}
					}
					if len(sn.roundWeights) > 0 {
						vp.Window.EarlierWithStep(sn.roundWeights, step)
					} else {
						vp.Window.Earlier(sn.totalRounds)
					}
					vp.Returning = false
					if bumpWindow != nil {
						bumpWindow()
					}
				},
			})
		})
	case state.ItemShowLater:
		step = min(step, it.WindowHiddenCount)
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(4, 0, 4, 0)).Children(func() {
			action.Button(action.ButtonSpec{
				Key:      paneScopedKey(cp, "transcript-show-later"),
				Label:    func() string { return locales.ChatShowLater(step) },
				Icon:     icons.ChevronDown,
				IconSize: 14,
				Tone:     action.ToneGhost,
				Size:     action.SizeSM,
				OnClick: func() {
					sn := ui.Untrack(readSnap)
					vp.Returning = false
					if vp.ListEl != nil {
						vp.ListEl.HoldPlace()
					}
					if len(sn.roundWeights) > 0 {
						vp.Window.LaterWithStep(sn.roundWeights, step)
					} else {
						vp.Window.Later(sn.totalRounds)
					}
					if bumpWindow != nil {
						bumpWindow()
					}
				},
			})
		})
	}
}
func (a *view) buildExternalTurnFooterFor(cp *pane.ChatPane, sid string, msgID int) {
	if a == nil || a.host.HasTurnFooter == nil || a.host.BuildTurnFooter == nil || !a.host.HasTurnFooter(sid) {
		return
	}
	ui.Row().Key(paneScopedKey(cp, fmt.Sprintf("ext-turn-footer-%d", msgID))).Style(s.Width(s.Fill), s.Padding(2, 0, 0, 0)).Children(func() {
		a.host.BuildTurnFooter(sid)
	})
}

func (a *view) buildConversationCardsFor(view *state.SessionView, cp *pane.ChatPane, width float32) {
	if cp != nil && cp.IsChild() && cp.Child.RenderTurnFooter != nil {
		cp.Child.RenderTurnFooter(width)
		return
	}
	if a == nil || a.host.BuildConversationCards == nil {
		return
	}
	sid := paneSessionID(cp, view)
	popout, windowID, newWebView := state.ResolveSessionWebViewTarget(a.app, cp)
	cardID := sid
	if cardID == "" && view != nil {
		cardID = view.UiKey()
	}
	ui.Column().Key(paneScopedKey(cp, "plugin-conv-cards-"+cardID)).Style(s.Width(s.Fill), s.Padding(8, 0, 6, 0)).Children(func() {
		a.host.BuildConversationCards(stateplugins.ConversationCardReq{
			SessionID:     sid,
			CardID:        cardID,
			Width:         width,
			Popout:        popout,
			WindowID:      windowID,
			NewWebView:    newWebView,
			BuildFallback: func() {},
		})
	})
}

// buildTranscriptAgentStatusFor 在对话流归属回合的独立稳定行渲染任务状态胶囊（单一路径消费 TaskProjection）。
func (a *view) buildTranscriptAgentStatusFor(view *state.SessionView, cp *pane.ChatPane, it state.TranscriptItem, readSnap func() transcriptSnap) {
	if a == nil || a.host.TaskProjection == nil {
		return
	}
	rowKey := it.Key
	ui.Column().Key(paneScopedKey(cp, "agent-status-row-"+rowKey)).Style(s.Width(s.Fill), s.Padding(2, 0, 4, 0)).Children(func() {
		a.buildTaskStatusCapsuleFor(view, cp, it, readSnap)
	})
}

func watchStreamBootstrap(a *view, sv *state.SessionView, bump func()) {
	ui.Watch(func() [2]uint64 {
		if a != nil && a.app != nil {
			_ = a.app.ViewSignal(sv.Id, sv).WatchMessages()
		}
		var h, n uint64
		for _, msg := range sv.Messages {
			if msg == nil || msg.Done {
				continue
			}
			ss, bits := msg.EnsureStream(), uint64(0)
			if ss.HasText.Get() {
				bits |= 1
			}
			if ss.HasThinking.Get() {
				bits |= 2
			}
			if ss.Done.Get() {
				bits |= 4
			}
			h, n = kit.FnvMixUint64(h, uint64(msg.Id)<<4|bits), n+1
		}
		return [2]uint64{h, n}
	}, func(_, _ [2]uint64) { bump() })
}

// specialToolGroupSig 计算含插件工具卡/AnsweredBy 成员组的无分配结构签名，
// 排除易变的容器宽度，避免后台广播或拖拽缩放导致插件卡片卸载重建；并对运行中工具订阅 DeltaRev。
func (a *view) specialToolGroupSig(cp *pane.ChatPane, sid string, view *state.SessionView, members []state.ToolGroupMember, tailLive bool) uint64 {
	h := kit.FnvMixBool(kit.FnvMixUint64(14695981039346656037, uint64(len(members))), tailLive)
	for _, mb := range members {
		if mb.ThinkingMsg != nil {
			h = kit.FnvMixBool(kit.FnvMixUint64(h, uint64(mb.ThinkingMsg.Id)<<32|uint64(len(mb.ThinkingMsg.Thinking))), mb.ThinkingLive)
		}
		tc := mb.Call
		if tc == nil {
			continue
		}
		if !tc.Done {
			_ = tc.WatchDeltaRev()
		}
		for _, sv := range [5]string{tc.Id, tc.Name, tc.Status, tc.Summary, tc.AnsweredBy} {
			h = kit.FnvMixString(h, sv)
		}
		hasPluginCard := a.matchToolCard(a.buildToolCardReqFor(cp, sid, tc, 0))
		h = kit.FnvMixBool(kit.FnvMixBool(kit.FnvMixBool(kit.FnvMixBool(h, tc.Pending), tc.Done), tc.IsError), hasPluginCard)
		h = kit.FnvMixUint64(h, uint64(len(tc.Input))<<32|uint64(len(tc.PartialInput)))
		h = kit.FnvMixUint64(h, uint64(len(tc.Result))<<32|uint64(len(tc.LiveOutput)))
		h = kit.FnvMixUint64(h, uint64(len(tc.Details)))
	}
	return kit.FnvMixString(h, cards.ToolMediaStripSignature(view, members, nil))
}
