// chat_dividers.go 渲染对话流中的上下文压缩/模型切换分隔行以及 M2 协作来信/投递行与插件工具卡片派发。
package transcript

import (
	"fmt"
	"strings"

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

func (a *view) buildCompactionRowFor(c *ui.Context, cp *pane.ChatPane, run *session.CompactionRun, p theme.Palette) {
	if run == nil {
		return
	}
	cards.BuildCompactionRow(c, p, locales.In(c.Locale()), paneScopedKey(cp, "cmp-div-"+run.ID), run, a.ReduceMotion(c))
}

func (a *view) buildModelSwitchRowFor(c *ui.Context, cp *pane.ChatPane, key, fromModel, toModel string, p theme.Palette) {
	m := locales.In(c.Locale())
	display.DividerRow(c, p, display.DividerRowSpec{
		Key:   paneScopedKey(cp, "msw-div-"+key),
		Icon:  icons.RefreshCw,
		Text:  m.ModelSwitchDivider(fromModel, toModel),
		Color: p.InkFaint,
	})
}

func (a *view) buildPeerLetterMessageFor(c *ui.Context, cp *pane.ChatPane, msg *state.ChatMessage, p theme.Palette) {
	if msg == nil || msg.Peer == nil {
		return
	}
	msgs := locales.In(c.Locale())
	body := strings.TrimSpace(msg.SpokenText())
	if body == "" {
		body = strings.TrimSpace(msg.Text)
	}
	var onOpen func(string)
	if a.host.OpenSession != nil {
		onOpen = a.host.OpenSession
	}
	cards.BuildPeerLetterRow(c, p, msgs, cards.PeerLetterSpec{
		Key:           paneScopedKey(cp, fmt.Sprintf("peer-msg-%d", msg.Id)),
		FromSessionID: msg.Peer.FromSessionID,
		FromLabel:     msg.Peer.FromLabel,
		Body:          body,
		SentAt:        msg.CreatedAt,
		Reduced:       a.ReduceMotion(c),
		OnOpenSource:  onOpen,
	})
}

func (a *view) buildDeliveryMessageFor(c *ui.Context, view *state.SessionView, cp *pane.ChatPane, msg *state.ChatMessage, width float32, p theme.Palette) {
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
	msgs := locales.In(c.Locale())
	paneID := ""
	if cp != nil {
		paneID = cp.ID
	}
	sid := paneSessionID(cp, view)
	var onOpen func(string)
	if a.host.OpenSession != nil {
		onOpen = a.host.OpenSession
	}
	spec := cards.DeliveryRowSpec{
		Key:          paneScopedKey(cp, fmt.Sprintf("deliv-msg-%d", msg.Id)),
		PaneID:       paneID,
		SessionID:    sid,
		MessageSeq:   msg.Seq,
		Body:         body,
		Width:        width,
		Reduced:      a.ReduceMotion(c),
		OnOpenSource: onOpen,
	}
	if msg.Delivery != nil {
		spec.DeliveryKind = msg.Delivery.Kind
		spec.SourceSession = msg.Delivery.SourceSession
		spec.TargetSession = msg.Delivery.TargetSession
		spec.ToolCallID = msg.Delivery.ToolCallID
		spec.Status = msg.Delivery.Status
		spec.Summary = msg.Delivery.Summary
		spec.Details = msg.Delivery.Details
	} else {
		spec.DeliveryKind = "spawned_report"
		spec.Status = "done"
		spec.Summary = parsedTitle
		spec.Title = parsedTitle
	}
	if spec.Summary == "" && parsedTitle != "" {
		spec.Summary = parsedTitle
	}
	if spec.Title == "" && parsedTitle != "" {
		spec.Title = parsedTitle
	}
	specs := cards.ExtractSpawnedReportSpecs(spec, rawBody)
	for i := range specs {
		if specs[i].SourceSession == "" && a.App != nil {
			matchTitle := strings.TrimSpace(specs[i].Title)
			if matchTitle == "" {
				matchTitle = strings.TrimSpace(specs[i].Summary)
			}
			if matchTitle != "" {
				for _, s := range a.Sessions {
					if s.SpawnOriginID() != sid {
						continue
					}
					if (s.SpawnedFromMeta != nil && strings.EqualFold(strings.TrimSpace(s.SpawnedFromMeta.Name), matchTitle)) ||
						strings.EqualFold(strings.TrimSpace(s.Title), matchTitle) {
						specs[i].SourceSession = s.ID
						break
					}
				}
			}
		}
	}
	if len(specs) > 1 {
		ui.Column(c.Key(spec.Key + "-multi")).FillWidth().Gap(4).Children(func() {
			for _, sp := range specs {
				cards.BuildDeliveryRow(a.App, a.host.Cards, c, p, msgs, sp)
			}
		})
		return
	}
	cards.BuildDeliveryRow(a.App, a.host.Cards, c, p, msgs, specs[0])
}

func (a *view) buildToolCardReqFor(c *ui.Context, cp *pane.ChatPane, sid string, tc *state.ToolCallEntry, width float32) stateplugins.ToolCardReq {
	paneID := ""
	if cp != nil {
		paneID = cp.ID
	}
	popout, windowID, newWebView := state.ResolveSessionWebViewTarget(a.App, c, cp)
	return stateplugins.ToolCardReq{
		PaneID:     paneID,
		SessionID:  sid,
		CallID:     tc.Id,
		ToolName:   tc.Name,
		Input:      tc.EffectiveInput(),
		Partial:    tc.PartialInput,
		LiveOutput: tc.LiveOutput,
		Result:     tc.Result,
		Details:    tc.Details,
		Summary:    tc.Summary,
		Status:     tc.Status,
		Pending:    tc.Pending,
		Done:       tc.Done,
		IsError:    tc.IsError,
		DurationMs: tc.DurationMs,
		StartedAt:  tc.StartedAt,
		Width:      width,
		Popout:     popout,
		WindowID:   windowID,
		NewWebView: newWebView,
	}
}

// buildToolGroupOrPluginCardsFor 优先将匹配 ChatCardContributor 的工具调用交由插件自绘并附带 AnsweredBy 注脚；
// 并在工具卡片下方统一挂载工具结果图片缩略图与 MCP 嵌入文档预览卡。
func (a *view) buildToolGroupOrPluginCardsFor(c *ui.Context, view *state.SessionView, cp *pane.ChatPane, groupKey string, members []state.ToolGroupMember, tailLive bool, width float32, p theme.Palette) {
	sid := paneSessionID(cp, view)
	hasPlugin := false
	hasAnsweredBy := false
	for _, mb := range members {
		if mb.Call == nil {
			continue
		}
		if strings.TrimSpace(mb.Call.AnsweredBy) != "" {
			hasAnsweredBy = true
		}
		if !hasPlugin && a.RT != nil && a.RT.Plugins != nil {
			if a.RT.Plugins.FindToolCardContributor(a.buildToolCardReqFor(c, cp, sid, mb.Call, width)) != nil {
				hasPlugin = true
			}
		}
	}
	if !hasPlugin && !hasAnsweredBy {
		chattools.BuildToolGroupFor(a.App, a.host.Tools, c, view, cp, groupKey, members, tailLive, p)
		cards.BuildToolMediaStripForGroup(a.App, a.host.Cards, c, view, cp, sid, groupKey, members, p)
		return
	}

	msgs := locales.In(c.Locale())
	ui.Column(paneKey(cp, c, "tgrp-collab-"+groupKey)).FillWidth().Gap(6).Children(func() {
		var pending []state.ToolGroupMember
		var nonPluginMembers []state.ToolGroupMember
		var pluginMembers []state.ToolGroupMember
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
			chattools.BuildToolGroupFor(a.App, a.host.Tools, c, view, cp, subKey, pending, isTail, p)
			for _, pmb := range pending {
				if pmb.Call != nil && strings.TrimSpace(pmb.Call.AnsweredBy) != "" {
					cards.BuildAnsweredBy(c, p, msgs, pmb.Call.AnsweredBy)
				}
			}
			pending = nil
		}

		for idx, mb := range members {
			if mb.Call != nil && a.RT != nil && a.RT.Plugins != nil {
				req := a.buildToolCardReqFor(c, cp, sid, mb.Call, width)
				if a.RT.Plugins.FindToolCardContributor(req) != nil {
					flushPending(false)
					pluginMembers = append(pluginMembers, mb)
					singleMember := []state.ToolGroupMember{mb}
					fbKey := fmt.Sprintf("%s-fb-%d", groupKey, idx)
					req.BuildFallback = func() {
						chattools.BuildToolGroupFor(a.App, a.host.Tools, c, view, cp, fbKey, singleMember, false, p)
					}
					cardKey := fmt.Sprintf("tcard-%s-%d-%s", groupKey, idx, mb.Call.Id)
					ui.Column(paneKey(cp, c, cardKey)).FillWidth().Children(func() {
						cards.TryBuildPluginToolCard(a.App, c, p, msgs, req)
						if strings.TrimSpace(mb.Call.AnsweredBy) != "" {
							cards.BuildAnsweredBy(c, p, msgs, mb.Call.AnsweredBy)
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
			cards.BuildToolMediaStripForGroupExcluding(a.App, a.host.Cards, c, view, cp, sid, groupKey, nonPluginMembers, pluginMembers, p)
		}
	})
}

// spliceTranscriptBeforeTail 将单张末尾流式卡片（计划审批卡或嵌入消息流末尾的待办清单）插入消息流末尾并置于运行行（ItemTail）之前。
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
				Kind:          state.ItemTail,
				Key:           "transcript-tail",
				TopGap:        6,
				RoundIdx:      -1,
				TurnMessages:  last.TurnMessages,
				LastReplyMsg:  last.LastReplyMsg,
				SessionActive: last.SessionActive,
			}
			last.HasTail = false
			return append(out, card, tail)
		}
	}
	return append(out, card)
}

// buildTranscriptWindowButtonFor 渲染消息流顶部「显示更早」与底部「显示后面」窗口翻页按钮。
func (a *view) buildTranscriptWindowButtonFor(c *ui.Context, cp *pane.ChatPane, vp *state.TranscriptViewport, it state.TranscriptItem, items []state.TranscriptItem, totalRounds int, roundWeights []int, p theme.Palette) {
	if vp == nil || it.WindowHiddenCount <= 0 {
		return
	}
	msgs := locales.In(c.Locale())
	step := it.WindowStepCount
	if step <= 0 {
		step = kit.DefaultTranscriptWindowTurns
	}
	switch it.Kind {
	case state.ItemShowEarlier:
		label := msgs.ChatShowEarlierRest(it.WindowHiddenCount)
		if it.WindowHiddenCount > step {
			label = msgs.ChatShowEarlier(step, it.WindowHiddenCount)
		}
		ui.Row(c).FillWidth().Justify(ui.Center).Padding(0, 0, 4, 0).Children(func() {
			action.Button(c, p, action.ButtonSpec{
				Key:      paneScopedKey(cp, "transcript-show-earlier"),
				Label:    label,
				Icon:     icons.ChevronUp,
				IconSize: 14,
				Tone:     action.ToneGhost,
				Size:     action.SizeSM,
				OnClick: func() {
					if vp.Window.HasLater(totalRounds) || !vp.ListState.AtEnd() {
						for _, row := range items {
							if row.Kind != state.ItemShowEarlier && row.Kind != state.ItemShowLater && row.Kind != state.ItemSlack {
								vp.PendingAnchorKey = row.Key
								break
							}
						}
					}
					if len(roundWeights) > 0 {
						vp.Window.EarlierWithStep(roundWeights, step)
					} else {
						vp.Window.Earlier(totalRounds)
					}
					vp.Returning = false
				},
			})
		})
	case state.ItemShowLater:
		step = min(step, it.WindowHiddenCount)
		ui.Row(c).FillWidth().Justify(ui.Center).Padding(4, 0, 4, 0).Children(func() {
			action.Button(c, p, action.ButtonSpec{
				Key:      paneScopedKey(cp, "transcript-show-later"),
				Label:    msgs.ChatShowLater(step),
				Icon:     icons.ChevronDown,
				IconSize: 14,
				Tone:     action.ToneGhost,
				Size:     action.SizeSM,
				OnClick: func() {
					vp.Returning = false
					vp.ListState.HoldPlace()
					if len(roundWeights) > 0 {
						vp.Window.LaterWithStep(roundWeights, step)
					} else {
						vp.Window.Later(totalRounds)
					}
				},
			})
		})
	}
}

func (a *view) buildExternalTurnFooterFor(c *ui.Context, cp *pane.ChatPane, sid string, msgID int, p theme.Palette) {
	if a == nil || a.RT == nil || a.RT.Plugins == nil || !a.RT.Plugins.HasTurnFooter(sid) {
		return
	}
	ui.Row(paneKey(cp, c, fmt.Sprintf("ext-turn-footer-%d", msgID))).FillWidth().Padding(2, 0, 0, 0).Children(func() {
		a.RT.Plugins.BuildTurnFooter(c, p, sid)
	})
}

func (a *view) buildConversationCardsFor(c *ui.Context, view *state.SessionView, cp *pane.ChatPane, width float32, p theme.Palette) {
	if cp != nil && cp.IsChild() && cp.Child.RenderTurnFooter != nil {
		cp.Child.RenderTurnFooter(c, p, width)
		return
	}
	if a == nil || a.RT == nil || a.RT.Plugins == nil {
		return
	}
	sid := paneSessionID(cp, view)
	popout, windowID, newWebView := state.ResolveSessionWebViewTarget(a.App, c, cp)
	cardID := sid
	if cardID == "" && view != nil {
		cardID = view.UiKey()
	}
	ui.Column(paneKey(cp, c, "plugin-conv-cards-"+cardID)).FillWidth().Padding(8, 0, 6, 0).Children(func() {
		a.RT.Plugins.BuildConversationCards(c, p, stateplugins.ConversationCardReq{
			SessionID: sid, CardID: cardID, Width: width,
			Popout: popout, WindowID: windowID, NewWebView: newWebView,
			BuildFallback: func() {},
		})
	})
}
