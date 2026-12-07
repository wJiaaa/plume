// chat_dividers.go 渲染对话流中的上下文压缩/模型切换分隔行以及 M2 协作来信/投递行与插件工具卡片派发。
package transcript

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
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
	if msg == nil || msg.Delivery == nil {
		return
	}
	msgs := locales.In(c.Locale())
	body := strings.TrimSpace(msg.SpokenText())
	if body == "" {
		body = strings.TrimSpace(msg.Text)
	}
	paneID := ""
	if cp != nil {
		paneID = cp.ID
	}
	var onOpen func(string)
	if a.host.OpenSession != nil {
		onOpen = a.host.OpenSession
	}
	cards.BuildDeliveryRow(a.App, a.host.Cards, c, p, msgs, cards.DeliveryRowSpec{
		Key:           paneScopedKey(cp, fmt.Sprintf("deliv-msg-%d", msg.Id)),
		PaneID:        paneID,
		SessionID:     paneSessionID(cp, view),
		MessageSeq:    msg.Seq,
		DeliveryKind:  msg.Delivery.Kind,
		SourceSession: msg.Delivery.SourceSession,
		TargetSession: msg.Delivery.TargetSession,
		ToolCallID:    msg.Delivery.ToolCallID,
		Status:        msg.Delivery.Status,
		Summary:       msg.Delivery.Summary,
		Body:          body,
		Details:       msg.Delivery.Details,
		Width:         width,
		Reduced:       a.ReduceMotion(c),
		OnOpenSource:  onOpen,
	})
}

func wrapToolCardWebViewFactory(fn func(mygo.WebViewOptions) (*mygo.WebView, error)) func(mygo.WebViewOptions) *mygo.WebView {
	if fn == nil {
		return nil
	}
	return func(opts mygo.WebViewOptions) *mygo.WebView {
		wv, err := fn(opts)
		if err != nil {
			return nil
		}
		return wv
	}
}

func extractSessionPopoutWebViewFactory(win state.PopoutWindow) func(mygo.WebViewOptions) *mygo.WebView {
	if win == nil {
		return nil
	}
	if f, ok := win.(interface {
		NewWebView(mygo.WebViewOptions) *mygo.WebView
	}); ok {
		return f.NewWebView
	}
	if f, ok := win.(interface {
		NewWebView(mygo.WebViewOptions) (*mygo.WebView, error)
	}); ok {
		return wrapToolCardWebViewFactory(f.NewWebView)
	}
	return nil
}

func (a *view) resolvePopoutWindowForToolCard(c *ui.Context, cp *pane.ChatPane) (*state.SessionPopoutWindow, string, bool) {
	if a == nil || a.App == nil {
		return nil, "", false
	}
	if sw := state.WindowPopout(c); sw != nil {
		return sw, sw.SessionID, true
	}
	for _, cand := range []*pane.ChatPane{a.Overlays.RenderPane, cp} {
		if cand == nil || !cand.IsPopout() {
			continue
		}
		if sw := a.PopoutWindowForPane(cand.ID); sw != nil {
			return sw, sw.SessionID, true
		}
		if cand.SessionID != "" {
			if sw := a.Panels.SessionWindows[cand.SessionID]; sw != nil {
				return sw, sw.SessionID, true
			}
			return nil, cand.SessionID, true
		}
		return nil, "", true
	}
	return nil, "", false
}

func (a *view) buildToolCardReqFor(c *ui.Context, cp *pane.ChatPane, sid string, tc *state.ToolCallEntry, width float32) stateplugins.ToolCardReq {
	paneID := ""
	if cp != nil {
		paneID = cp.ID
	}
	popout := false
	windowID := "main"
	var newWebView func(mygo.WebViewOptions) *mygo.WebView
	if a != nil && a.App != nil {
		if sw, popSID, isPopout := a.resolvePopoutWindowForToolCard(c, cp); isPopout {
			popout = true
			windowID = fmt.Sprintf("session-%s", popSID)
			if sw != nil {
				newWebView = extractSessionPopoutWebViewFactory(sw.Win)
			}
		} else {
			newWebView = wrapToolCardWebViewFactory(a.Host.NewWebView)
		}
	}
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

// buildArcReplyCoreControlsFor 渲染对齐 Arc 参考图的极简回复操作栏（< 1 / 2 > 版本切换、复制、重试、赞、踩）。
func (a *view) buildArcReplyCoreControlsFor(c *ui.Context, view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage, sid string, userSeq int, isLastRound, sessionRunning bool, metaTip string, p theme.Palette) {
	msgs := locales.In(c.Locale())
	reduced := a.ReduceMotion(c)
	if active, total := view.TurnVersionInfo(userSeq); total >= 2 {
		verBtn := func(key string, icon *ui.SVG, label string, disabled bool, delta int) {
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key: key, Icon: icon, Label: label, Tooltip: label,
				Size: 26, IconSize: 13.5, Radius: p.RSM, Disabled: disabled,
				OnClick: func() {
					if view.SwitchTurnVersion(userSeq, delta) {
						c.Invalidate()
					}
				},
			})
		}
		ui.Row(paneKey(cp, c, fmt.Sprintf("versions-%d-%d", userSeq, m.Id))).Height(30).Gap(2).AlignItems(ui.Center).
			Label(msgs.ChatVersionStatus(active+1, total)).Children(func() {
			verBtn(paneScopedKey(cp, fmt.Sprintf("ver-prev-%d", m.Id)), icons.ChevronLeft, msgs.ChatVersionPrev(), sessionRunning || active <= 0, -1)
			ui.Text(c, fmt.Sprintf("%d / %d", active+1, total)).FontSize(12).TextColor(p.InkMuted).
				FontFeatures("tnum").Padding(0, 4).SingleLine().Unselectable()
			verBtn(paneScopedKey(cp, fmt.Sprintf("ver-next-%d", m.Id)), icons.Chevron, msgs.ChatVersionNext(), sessionRunning || active >= total-1, +1)
		})
	}
	a.copyMiniButtonWithTipFor(c, view, cp, m, metaTip, p)
	hasTailStopRow := m.Stopped || m.Failed != "" ||
		(view != nil && view.LastStop != nil && view.LastStop.Reason != "" && view.LastStop.Reason != session.StopReasonDone)
	if isLastRound && !sessionRunning && !hasTailStopRow && a.host.RetryLastTurnFor != nil && sid != "" {
		kit.IconButton(c, p, kit.IconButtonSpec{
			Key: paneScopedKey(cp, fmt.Sprintf("reply-retry-%d", m.Id)), Icon: icons.RotateCcw,
			Label: msgs.RetryConfirmButton(), Tooltip: msgs.ChatRegenerateTooltip(),
			Size: 30, IconSize: 15, Radius: p.RBtn, OnClick: func() { a.host.RetryLastTurnFor(sid) },
		})
	}
	feedbackBtn := func(suffix string, active bool, offIcon, onIcon *ui.SVG, label string, val int) {
		ic := offIcon
		if active {
			ic = onIcon
		}
		btn := kit.IconButton(c, p, kit.IconButtonSpec{
			Key: paneScopedKey(cp, fmt.Sprintf("reply-%s-%d", suffix, m.Id)), Icon: ic,
			Label: label, Tooltip: label, Size: 30, IconSize: 15, Radius: p.RBtn, Emphasis: active,
			OnClick: func() {
				if m.Feedback == val {
					m.Feedback = 0
				} else {
					m.Feedback = val
				}
			},
		})
		if !reduced {
			prev := ui.Local(btn, "fb-prev", func() bool { return active })
			if active && !*prev {
				btn.Scale(1.22, 1.22)
				c.AnimationFrame()
			}
			*prev = active
		}
	}
	feedbackBtn("up", m.Feedback > 0, icons.ThumbsUp, icons.ThumbsUpFilled, msgs.ChatGoodResponse(), 1)
	feedbackBtn("down", m.Feedback < 0, icons.ThumbsDown, icons.ThumbsDownFilled, msgs.ChatBadResponse(), -1)
}
