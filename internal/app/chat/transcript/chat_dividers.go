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
	m := locales.In(c.Locale())
	var text string
	col := p.InkFaint
	switch run.Status {
	case "running":
		text = m.CompactRunning()
		col = p.Accent
	case "failed":
		text = m.CompactFailed(run.Error)
		col = p.Danger
	case "cancelled":
		text = m.CompactCancelled()
	default:
		if run.Via == "fallback" || run.Via == "dropped" {
			text = m.CompactDoneLocal(run.BeforeMsgs, run.AfterMsgs)
		} else {
			text = m.CompactDoneSummary(run.BeforeMsgs, run.AfterMsgs)
		}
	}
	detail := strings.TrimSpace(run.Note)
	display.DividerRow(c, p, display.DividerRowSpec{
		Key:    paneScopedKey(cp, "cmp-div-"+run.ID),
		Icon:   icons.Minimize2,
		Text:   text,
		Detail: detail,
		Color:  col,
	})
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
	if a.Bus.OpenSession != nil {
		onOpen = a.Bus.OpenSession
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
	if a.Bus.OpenSession != nil {
		onOpen = a.Bus.OpenSession
	}
	cards.BuildDeliveryRow(a.App, c, p, msgs, cards.DeliveryRowSpec{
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

func buildToolCardReqFor(cp *pane.ChatPane, sid string, tc *state.ToolCallEntry, width float32) stateplugins.ToolCardReq {
	paneID := ""
	if cp != nil {
		paneID = cp.ID
	}
	return stateplugins.ToolCardReq{
		PaneID:     paneID,
		SessionID:  sid,
		CallID:     tc.Id,
		ToolName:   tc.Name,
		Input:      tc.EffectiveInput(),
		Partial:    tc.PartialInput,
		Result:     tc.Result,
		Details:    tc.Details,
		Summary:    tc.Summary,
		Status:     tc.Status,
		Pending:    tc.Pending,
		Done:       tc.Done,
		IsError:    tc.IsError,
		DurationMs: tc.DurationMs,
		Width:      width,
	}
}

// buildToolGroupOrPluginCardsFor 优先将匹配 ChatCardContributor 的工具调用交由插件自绘并附带 AnsweredBy 注脚；
// 无插件命中且无代答标记时直接走原生 BuildToolGroupFor，保持既有工具组 DOM 零变化。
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
		if !hasPlugin && a.AgentRuntime.Plugins != nil {
			if a.AgentRuntime.Plugins.FindToolCardContributor(buildToolCardReqFor(cp, sid, mb.Call, width)) != nil {
				hasPlugin = true
			}
		}
	}
	if !hasPlugin && !hasAnsweredBy {
		chattools.BuildToolGroupFor(a.App, c, view, cp, groupKey, members, tailLive, p)
		return
	}

	msgs := locales.In(c.Locale())
	ui.Column(paneKey(cp, c, "tgrp-collab-"+groupKey)).FillWidth().Gap(6).Children(func() {
		var pending []state.ToolGroupMember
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
			chattools.BuildToolGroupFor(a.App, c, view, cp, subKey, pending, isTail, p)
			for _, pmb := range pending {
				if pmb.Call != nil && strings.TrimSpace(pmb.Call.AnsweredBy) != "" {
					cards.BuildAnsweredBy(c, p, msgs, pmb.Call.AnsweredBy)
				}
			}
			pending = nil
		}

		for idx, mb := range members {
			if mb.Call != nil && a.AgentRuntime.Plugins != nil {
				req := buildToolCardReqFor(cp, sid, mb.Call, width)
				if a.AgentRuntime.Plugins.FindToolCardContributor(req) != nil {
					flushPending(false)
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
		}
		flushPending(tailLive)
	})
}
