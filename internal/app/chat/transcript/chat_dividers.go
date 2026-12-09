// chat_dividers.go 渲染对话流中的上下文压缩/模型切换分隔行以及 M2 协作来信/投递行与插件工具卡片派发。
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
	ui.DynamicOn(ui.Current().Locale, func(loc string) {
		cards.BuildCompactionRow(locales.In(loc), paneScopedKey(cp, "cmp-div-"+run.ID), run, ui.Untrack(a.reducedReader(theme.Reader())))
	})
}
func (a *view) buildModelSwitchRowFor(cp *pane.ChatPane, key, fromModel, toModel string) {
	display.DividerRow(display.DividerRowSpec{
		Key:      paneScopedKey(cp, "msw-div-"+key),
		Icon:     icons.RefreshCw,
		TextFunc: func() string { return locales.ModelSwitchDivider(fromModel, toModel) },
	})
}

func (a *view) buildPeerLetterMessageFor(cp *pane.ChatPane, msg *state.ChatMessage) {
	if msg == nil || msg.Peer == nil {
		return
	}
	body := strings.TrimSpace(msg.SpokenText())
	if body == "" {
		body = strings.TrimSpace(msg.Text)
	}
	ui.DynamicOn(ui.Current().Locale, func(loc string) {
		cards.BuildPeerLetterRow(locales.In(loc), cards.PeerLetterSpec{
			Key: paneScopedKey(cp, fmt.Sprintf("peer-msg-%d", msg.Id)), FromSessionID: msg.Peer.FromSessionID,
			FromLabel: msg.Peer.FromLabel, Body: body, SentAt: msg.CreatedAt,
			Reduced: ui.Untrack(a.reducedReader(theme.Reader())), OnOpenSource: a.host.OpenSession,
		})
	})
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
		spec.DeliveryKind, spec.SourceSession, spec.TargetSession, spec.ToolCallID = d.Kind, d.SourceSession, d.TargetSession, d.ToolCallID
		spec.Status, spec.Summary, spec.Details = d.Status, d.Summary, d.Details
	} else {
		spec.DeliveryKind, spec.Status, spec.Summary, spec.Title = "spawned_report", "done", parsedTitle, parsedTitle
	}
	if spec.Summary == "" {
		spec.Summary = parsedTitle
	}
	if spec.Title == "" {
		spec.Title = parsedTitle
	}
	specs := cards.ExtractSpawnedReportSpecs(spec, rawBody)
	for i := range specs {
		if specs[i].SourceSession == "" && a.App != nil {
			matchTitle := strings.TrimSpace(specs[i].Title)
			if matchTitle == "" {
				matchTitle = strings.TrimSpace(specs[i].Summary)
			}
			for _, sum := range a.Sessions {
				if matchTitle != "" && sum.SpawnOriginID() == sid && ((sum.SpawnedFromMeta != nil && strings.EqualFold(strings.TrimSpace(sum.SpawnedFromMeta.Name), matchTitle)) || strings.EqualFold(strings.TrimSpace(sum.Title), matchTitle)) {
					specs[i].SourceSession = sum.ID
					break
				}
			}
		}
	}
	ui.DynamicOn(ui.Current().Locale, func(loc string) {
		if len(specs) == 1 {
			cards.BuildDeliveryRow(a.App, a.host.Cards, locales.In(loc), specs[0])
			return
		}
		ui.Column().Key(spec.Key+"-multi").Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			for _, sp := range specs {
				cards.BuildDeliveryRow(a.App, a.host.Cards, locales.In(loc), sp)
			}
		})
	})
}

func (a *view) buildToolCardReqFor(cp *pane.ChatPane, sid string, tc *state.ToolCallEntry, width float32) stateplugins.ToolCardReq {
	popout, windowID, newWebView := state.ResolveSessionWebViewTarget(a.App, cp)
	return stateplugins.ToolCardReq{
		PaneID: paneID(cp), SessionID: sid, CallID: tc.Id, ToolName: tc.Name,
		Input: tc.EffectiveInput(), Partial: tc.PartialInput, LiveOutput: tc.LiveOutput,
		Result: tc.Result, Details: tc.Details, Summary: tc.Summary, Status: tc.Status,
		Pending: tc.Pending, Done: tc.Done, IsError: tc.IsError, DurationMs: tc.DurationMs, StartedAt: tc.StartedAt,
		Width: width, Popout: popout, WindowID: windowID, NewWebView: newWebView,
	}
}

func (a *view) hasSpecialToolGroupMembers(cp *pane.ChatPane, sid string, members []state.ToolGroupMember, width float32) (hasPlugin, hasAnsweredBy bool) {
	for _, mb := range members {
		if mb.Call == nil {
			continue
		}
		hasAnsweredBy = hasAnsweredBy || strings.TrimSpace(mb.Call.AnsweredBy) != ""
		if !hasPlugin && a.RT != nil && a.RT.Plugins != nil && a.RT.Plugins.FindToolCardContributor(a.buildToolCardReqFor(cp, sid, mb.Call, width)) != nil {
			hasPlugin = true
		}
	}
	return hasPlugin, hasAnsweredBy
}

// buildToolGroupOrPluginCardsFor 以静态快照渲染工具组或插件工具卡（供非虚拟列表测试或局部复用）。
func (a *view) buildToolGroupOrPluginCardsFor(view *state.SessionView, cp *pane.ChatPane, groupKey string, members []state.ToolGroupMember, tailLive bool, width float32) {
	a.buildToolGroupOrPluginCardsLiveFor(view, cp, groupKey, func() []state.ToolGroupMember { return members }, func() bool { return tailLive }, func() float32 { return width })
}

// buildToolGroupOrPluginCardsLiveFor 优先将常规工具组直连 tools.BuildToolGroupForLive 以保持流式跨步动画零重建，
// 仅在命中插件 ChatCardContributor 或协作 AnsweredBy 注脚时按段落派发插件卡与媒体预览条。
func (a *view) buildToolGroupOrPluginCardsLiveFor(view *state.SessionView, cp *pane.ChatPane, groupKey string, readMembers func() []state.ToolGroupMember, readTailLive func() bool, readWidth func() float32) {
	c, sid := ui.Current(), paneSessionID(cp, view)
	specialMemo := ui.NewMemo(func() bool {
		a.watchDomains(kit.DomainChat, kit.DomainPlugins)
		hp, ha := a.hasSpecialToolGroupMembers(cp, sid, readMembers(), readWidth())
		return hp || ha
	})
	ui.DynamicOn(specialMemo.Get, func(isSpecial bool) {
		if !isSpecial {
			chattools.BuildToolGroupForLive(a.App, a.host.Tools, view, cp, groupKey, readMembers, readTailLive)
			mediaSig := ui.NewMemo(func() string {
				a.watchDomains(kit.DomainChat)
				return cards.ToolMediaStripSignature(view, readMembers(), nil)
			})
			ui.DynamicOn(mediaSig.Get, func(sig string) {
				if sig != "" {
					cards.BuildToolMediaStripForGroup(a.App, a.host.Cards, view, cp, sid, groupKey, ui.Untrack(readMembers))
				}
			})
			return
		}
		specialSig := ui.NewMemo(func() uint64 {
			a.watchDomains(kit.DomainChat, kit.DomainPlugins)
			return a.specialToolGroupSig(cp, sid, view, readMembers(), readTailLive != nil && readTailLive(), readWidth())
		})
		ui.DynamicOn(specialSig.Get, func(uint64) {
			members, width := ui.Untrack(readMembers), ui.Untrack(readWidth)
			tailLive := readTailLive != nil && ui.Untrack(readTailLive)
			hasPlugin, _ := a.hasSpecialToolGroupMembers(cp, sid, members, width)
			ui.Column().Key(paneScopedKey(cp, "tgrp-collab-"+groupKey)).Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				var pending, nonPluginMembers, pluginMembers []state.ToolGroupMember
				segIdx := 0
				flushPending := func(isTail bool) {
					if len(pending) == 0 {
						return
					}
					subKey := groupKey
					if hasPlugin || segIdx > 0 {
						subKey = fmt.Sprintf("%s-seg-%d", groupKey, segIdx)
					}
					segIdx++
					chattools.BuildToolGroupFor(a.App, a.host.Tools, view, cp, subKey, pending, isTail)
					for _, pmb := range pending {
						if pmb.Call != nil && strings.TrimSpace(pmb.Call.AnsweredBy) != "" {
							ui.DynamicOn(c.Locale, func(loc string) { cards.BuildAnsweredBy(locales.In(loc), pmb.Call.AnsweredBy) })
						}
					}
					pending = nil
				}
				for idx, mb := range members {
					if mb.Call != nil && a.RT != nil && a.RT.Plugins != nil {
						req := a.buildToolCardReqFor(cp, sid, mb.Call, width)
						if a.RT.Plugins.FindToolCardContributor(req) != nil {
							flushPending(false)
							pluginMembers = append(pluginMembers, mb)
							singleMember := []state.ToolGroupMember{mb}
							fbKey := fmt.Sprintf("%s-fb-%d", groupKey, idx)
							req.BuildFallback = func() {
								chattools.BuildToolGroupFor(a.App, a.host.Tools, view, cp, fbKey, singleMember, false)
							}
							cardKey := fmt.Sprintf("tcard-%s-%d-%s", groupKey, idx, mb.Call.Id)
							ui.Column().Key(paneScopedKey(cp, cardKey)).Style(s.Width(s.Fill)).Children(func() {
								ui.DynamicOn(c.Locale, func(loc string) {
									cards.TryBuildPluginToolCard(a.App, locales.In(loc), req)
									if strings.TrimSpace(mb.Call.AnsweredBy) != "" {
										cards.BuildAnsweredBy(locales.In(loc), mb.Call.AnsweredBy)
									}
								})
							})
							continue
						}
					}
					pending = append(pending, mb)
					nonPluginMembers = append(nonPluginMembers, mb)
				}
				flushPending(tailLive)
				if len(nonPluginMembers) > 0 {
					cards.BuildToolMediaStripForGroupExcluding(a.App, a.host.Cards, view, cp, sid, groupKey, nonPluginMembers, pluginMembers)
				}
			})
		})
	})
}

// spliceUnifiedPlanInContext 将唯一稳定计划卡片挂载在对话流正文/状态行之下、运行尾行（ItemTail）/底部操作栏（ItemFooter）与交付卡之上。
func spliceUnifiedPlanInContext(items []state.TranscriptItem, card state.TranscriptItem) []state.TranscriptItem {
	// 先剥离末尾 ItemTail 或内嵌 HasTail，确保计划卡落位在运行行上方且不破坏后续 spliceTranscriptBeforeTail。
	var detachedTail *state.TranscriptItem
	work := items
	if n := len(work); n > 0 {
		last := work[n-1]
		if last.Kind == state.ItemTail {
			cp := last
			detachedTail = &cp
			work = work[:n-1]
		} else if last.HasTail {
			cp := make([]state.TranscriptItem, n)
			copy(cp, work)
			tail := state.TranscriptItem{
				Kind: state.ItemTail, Key: "transcript-tail", TopGap: 6, RoundIdx: -1,
				TurnMessages: cp[n-1].TurnMessages, LastReplyMsg: cp[n-1].LastReplyMsg, SessionActive: cp[n-1].SessionActive,
			}
			cp[n-1].HasTail = false
			detachedTail = &tail
			work = cp
		}
	}
	appendTail := func(res []state.TranscriptItem) []state.TranscriptItem {
		if detachedTail != nil {
			return append(res, *detachedTail)
		}
		return res
	}
	tailStart := len(work)
	for tailStart > 0 && work[tailStart-1].Kind == state.ItemDelivery {
		tailStart--
	}
	if tailStart > 0 && work[tailStart-1].Kind == state.ItemFooter {
		insertAt := tailStart - 1
		out := make([]state.TranscriptItem, 0, len(work)+2)
		return appendTail(append(append(append(out, work[:insertAt]...), card), work[insertAt:]...))
	}
	if tailStart > 0 && work[tailStart-1].Kind == state.ItemReply && work[tailStart-1].ShowActions && work[tailStart-1].Msg != nil {
		replyIdx := tailStart - 1
		rep := work[replyIdx]
		footer := state.TranscriptItem{
			Kind: state.ItemFooter, Key: fmt.Sprintf("footer-%d", rep.Msg.Id), TopGap: 6,
			Turn: rep.Turn, RoundIdx: rep.RoundIdx, UserSeq: rep.UserSeq, IsLastRound: rep.IsLastRound, Msg: rep.Msg, TurnStats: rep.TurnStats,
		}
		rep.ShowActions, rep.TurnStats = false, nil
		out := make([]state.TranscriptItem, 0, len(work)+3)
		return appendTail(append(append(out, work[:replyIdx]...), append([]state.TranscriptItem{rep, card, footer}, work[tailStart:]...)...))
	}
	return appendTail(append(append(make([]state.TranscriptItem, 0, len(work)+2), work...), card))
}

// spliceTranscriptBeforeTail 将单张末尾流式卡片插入消息流末尾并置于运行行（ItemTail）之前。
func spliceTranscriptBeforeTail(items []state.TranscriptItem, card state.TranscriptItem) []state.TranscriptItem {
	out := make([]state.TranscriptItem, 0, len(items)+2)
	out = append(out, items...)
	if len(out) > 0 {
		last := &out[len(out)-1]
		if last.Kind == state.ItemTail {
			tail := *last
			out[len(out)-1] = card
			return append(out, tail)
		}
		if last.HasTail {
			tail := state.TranscriptItem{
				Kind: state.ItemTail, Key: "transcript-tail", TopGap: 6, RoundIdx: -1,
				TurnMessages: last.TurnMessages, LastReplyMsg: last.LastReplyMsg, SessionActive: last.SessionActive,
			}
			last.HasTail = false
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
				Key: paneScopedKey(cp, "transcript-show-earlier"), LabelFunc: labelFn,
				Icon: icons.ChevronUp, IconSize: 14, Tone: action.ToneGhost, Size: action.SizeSM,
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
				Key: paneScopedKey(cp, "transcript-show-later"), LabelFunc: func() string { return locales.ChatShowLater(step) },
				Icon: icons.ChevronDown, IconSize: 14, Tone: action.ToneGhost, Size: action.SizeSM,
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
	if a == nil || a.RT == nil || a.RT.Plugins == nil || !a.RT.Plugins.HasTurnFooter(sid) {
		return
	}
	ui.Row().Key(paneScopedKey(cp, fmt.Sprintf("ext-turn-footer-%d", msgID))).Style(s.Width(s.Fill), s.Padding(2, 0, 0, 0)).Children(func() { a.RT.Plugins.BuildTurnFooter(sid) })
}

func (a *view) buildConversationCardsFor(view *state.SessionView, cp *pane.ChatPane, width float32) {
	if cp != nil && cp.IsChild() && cp.Child.RenderTurnFooter != nil {
		cp.Child.RenderTurnFooter(width)
		return
	}
	if a == nil || a.RT == nil || a.RT.Plugins == nil {
		return
	}
	sid := paneSessionID(cp, view)
	popout, windowID, newWebView := state.ResolveSessionWebViewTarget(a.App, cp)
	cardID := sid
	if cardID == "" && view != nil {
		cardID = view.UiKey()
	}
	ui.Column().Key(paneScopedKey(cp, "plugin-conv-cards-"+cardID)).Style(s.Width(s.Fill), s.Padding(8, 0, 6, 0)).Children(func() {
		a.RT.Plugins.BuildConversationCards(stateplugins.ConversationCardReq{SessionID: sid, CardID: cardID, Width: width, Popout: popout, WindowID: windowID, NewWebView: newWebView, BuildFallback: func() {}})
	})
}

// buildTranscriptAgentStatusFor 在对话流归属回合的独立稳定行渲染插件状态胶囊（按回合独立 Key 与响应式任务子集）。
func (a *view) buildTranscriptAgentStatusFor(view *state.SessionView, cp *pane.ChatPane, it state.TranscriptItem, readSnap func() transcriptSnap) {
	if a == nil || a.RT == nil || a.RT.Plugins == nil {
		return
	}
	c, sid, cwd, isChild, rowKey := ui.Current(), paneSessionID(cp, view), a.paneCWD(cp, view), cp != nil && cp.IsChild(), it.Key
	readTaskIDs := func() []string { return readSnap().statusGroups[rowKey] }
	ui.Column().Key(paneScopedKey(cp, "agent-status-row-"+rowKey)).Style(s.Width(s.Fill), s.Padding(2, 0, 2, 0)).Children(func() {
		ui.DynamicOn(c.Locale, func(loc string) {
			a.RT.Plugins.BuildTranscriptStatus(locales.In(loc), stateplugins.TranscriptStatusReq{
				PaneID: paneID(cp), SessionID: sid, CWD: cwd, IsChild: isChild,
				RoundIdx: it.RoundIdx, GroupKey: it.GroupKey, ReadTaskIDs: readTaskIDs,
			})
		})
	})
}

func watchStreamBootstrap(a *view, sv *state.SessionView, bump func()) {
	ui.Watch(func() [2]uint64 {
		a.watchDomains(kit.DomainChat)
		var h, n uint64
		for _, msg := range sv.Messages {
			if msg == nil || msg.Done {
				continue
			}
			ss, bits := msg.EnsureStream(), uint64(0)
			if strings.TrimSpace(ss.Text.Get()) != "" {
				bits |= 1
			}
			if ss.Thinking.Get() != "" {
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
