// chat_tool_cards.go 渲染对话流中的插件工具卡片与混合工具组段落，并维护无重建结构签名与实时增量推送。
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
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
)

func (a *view) buildToolCardReqFor(cp *pane.ChatPane, sid string, tc *statetranscript.ToolCallEntry, width float32) stateplugins.ToolCardReq {
	popout, windowID, newWebView := state.ResolveSessionWebViewTarget(a.app, cp)
	vp := a.app.TranscriptViewportFor(cp, a.app.ViewForPane(cp))
	return stateplugins.ToolCardReq{
		PaneID: paneID(cp), SessionID: sid, CallID: tc.Id, ToolName: tc.Name,
		Input: tc.EffectiveInput(), Partial: tc.PartialInputText(), LiveOutput: tc.LiveOutput,
		Result: tc.Result, Details: tc.Details, Summary: tc.Summary, Status: tc.Status,
		Pending: tc.Pending, Done: tc.Done, IsError: tc.IsError, DurationMs: tc.DurationMs, StartedAt: tc.StartedAt,
		Width: width, Popout: popout, WindowID: windowID, NewWebView: newWebView,
		VisibleHeight: vp.WatchVisibleHeight, TrackBlock: vp.TrackInlineBlock,
	}
}

func (a *view) isLiveToolCard(req stateplugins.ToolCardReq) bool {
	return a != nil && a.host != nil && a.host.Cards != nil &&
		a.host.Cards.IsLiveToolCard != nil && a.host.Cards.SyncToolCard != nil &&
		a.host.Cards.IsLiveToolCard(req)
}

func (a *view) hasSpecialToolGroupMembers(cp *pane.ChatPane, sid string, members []statetranscript.ToolGroupMember) (hasPlugin, hasAnsweredBy bool) {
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
func (a *view) buildToolGroupOrPluginCardsFor(
	view *state.SessionView,
	cp *pane.ChatPane,
	groupKey string,
	members []statetranscript.ToolGroupMember,
	tailLive bool,
	width float32,
) {
	a.buildToolGroupOrPluginCardsLiveFor(
		view,
		cp,
		groupKey,
		func() []statetranscript.ToolGroupMember { return members },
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
	readMembers func() []statetranscript.ToolGroupMember,
	readTailLive func() bool,
	readWidth func() float32,
) {
	sid := paneSessionID(cp, view)
	specialMemo := ui.NewMemo(func() bool {
		_ = a.app.ViewSignal(sid, view).WatchMessages()
		_ = a.app.PluginsSignals().WatchCatalog()
		members := readMembers()
		for _, mb := range members {
			if mb.Call != nil && !mb.Call.Done && !strings.EqualFold(strings.TrimSpace(mb.Call.Name), "preview") {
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
		seenPreviewWaiting := map[string]bool{}
		ui.DynamicOn(specialSig.Get, func(uint64) {
			a.buildSpecialToolGroupSegments(view, cp, sid, groupKey, readMembers, readTailLive, readWidth, seenPreviewWaiting)
		})
	})
}

func markPreviewArrival(seen map[string]bool, tc *statetranscript.ToolCallEntry) bool {
	if tc == nil || !strings.EqualFold(strings.TrimSpace(tc.Name), "preview") {
		return false
	}
	pkey := tc.StableKey()
	if !tc.Done {
		seen[pkey] = true
		return false
	}
	if !seen[pkey] {
		return false
	}
	delete(seen, pkey)
	return true
}

func (a *view) buildSpecialToolGroupSegments(
	view *state.SessionView,
	cp *pane.ChatPane,
	sid, groupKey string,
	readMembers func() []statetranscript.ToolGroupMember,
	readTailLive func() bool,
	readWidth func() float32,
	seenPreviewWaiting map[string]bool,
) {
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
		var pending, nonPluginMembers, pluginMembers []statetranscript.ToolGroupMember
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
					singleMember := []statetranscript.ToolGroupMember{mb}
					fbKey := fmt.Sprintf("%s-fb-%d", groupKey, idx)
					req.BuildFallback = func() {
						chattools.BuildToolGroupFor(a.app, a.host.Tools, view, cp, fbKey, singleMember, false)
					}
					topGap := segmentTopGap(segKindPlugin)
					prevKind = segKindPlugin
					req.Arriving = markPreviewArrival(seenPreviewWaiting, mb.Call)
					cardKey := fmt.Sprintf("tcard-%s-%d-%s", groupKey, idx, mb.Call.StableKey())
					a.buildPluginToolCardSegment(cp, sid, cardKey, req, mb.Call, width, topGap)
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
}

func (a *view) buildPluginToolCardSegment(
	cp *pane.ChatPane,
	sid, cardKey string,
	req stateplugins.ToolCardReq,
	watchTC *statetranscript.ToolCallEntry,
	width, topGap float32,
) {
	liveCard := a.isLiveToolCard(req)
	ui.Column().Key(paneScopedKey(cp, cardKey)).Style(s.Width(s.Fill), s.Padding(topGap, 0, 0, 0), s.Gap(3)).Children(func() {
		cards.TryBuildPluginToolCard(a.host.Cards, req)
		// 仅未完成的外部 TSX 实时工具卡订阅该调用自身的 DeltaRev；历史已完成卡片绝不订阅会话消息流，避免 O(N×token) 序列化。
		if liveCard && !watchTC.Done {
			firstSync := true
			ui.Watch(watchTC.WatchDeltaRev, func(_, _ uint64) {
				// 首帧已由上方 TryBuildPluginToolCard 注入初始上下文，跳过 Watch 首帧同步回调防重复推送。
				if firstSync {
					firstSync = false
					return
				}
				a.host.Cards.SyncToolCard(a.buildToolCardReqFor(cp, sid, watchTC, width))
			})
		}
		if strings.TrimSpace(watchTC.AnsweredBy) != "" {
			cards.BuildAnsweredBy(watchTC.AnsweredBy)
		}
	})
}

// specialToolGroupSig 计算含插件工具卡/AnsweredBy 成员组的无分配结构签名，
// 排除易变的容器宽度，避免后台广播或拖拽缩放导致插件卡片卸载重建；
// 对支持原位事件推送的外部 TSX 工具卡仅纳入结构身份（由卡片内 ui.Watch 原位推送 host.tool_card.updated），绝不拆毁重建 JS 会话。
func (a *view) specialToolGroupSig(cp *pane.ChatPane, sid string, view *state.SessionView, members []statetranscript.ToolGroupMember, tailLive bool) uint64 {
	h := kit.FnvMixBool(kit.FnvMixUint64(14695981039346656037, uint64(len(members))), tailLive)
	hasNonPlugin := false
	hasPlugin := false
	for _, mb := range members {
		if mb.ThinkingMsg != nil {
			h = kit.FnvMixBool(kit.FnvMixUint64(h, uint64(mb.ThinkingMsg.Id)<<32|uint64(len(mb.ThinkingMsg.Thinking))), mb.ThinkingLive)
		}
		tc := mb.Call
		if tc == nil {
			continue
		}
		req := a.buildToolCardReqFor(cp, sid, tc, 0)
		hasPluginCard := a.matchToolCard(req)
		isLiveCard := hasPluginCard && a.isLiveToolCard(req)
		if hasPluginCard {
			hasPlugin = true
		} else {
			hasNonPlugin = true
		}
		if isLiveCard {
			for _, sv := range [3]string{tc.Id, tc.Name, tc.AnsweredBy} {
				h = kit.FnvMixString(h, sv)
			}
			h = kit.FnvMixBool(kit.FnvMixBool(h, hasPluginCard), isLiveCard)
			continue
		}
		// preview 在整个未完成周期（流式吐参 + 落定 Input + 后台执行检查）始终维持同一条安静占位，不因 Pending/Input/DeltaRev 拆毁重挂。
		previewWaiting := hasPluginCard && !tc.Done && strings.EqualFold(strings.TrimSpace(tc.Name), "preview")
		if !tc.Done && !previewWaiting {
			h = kit.FnvMixUint64(h, tc.WatchDeltaRev())
		}
		for _, sv := range [5]string{tc.Id, tc.Name, tc.Status, tc.Summary, tc.AnsweredBy} {
			h = kit.FnvMixString(h, sv)
		}
		pendingSig := tc.Pending && !previewWaiting
		h = kit.FnvMixBool(kit.FnvMixBool(kit.FnvMixBool(kit.FnvMixBool(h, pendingSig), tc.Done), tc.IsError), hasPluginCard)
		inputBytes, partialBytes := 0, 0
		if !previewWaiting {
			inputBytes = len(tc.Input)
			partialBytes, _ = tc.PartialInputMetrics()
		}
		h = kit.FnvMixUint64(h, uint64(inputBytes)<<32|uint64(partialBytes))
		h = kit.FnvMixUint64(h, uint64(len(tc.Result))<<32|uint64(len(tc.LiveOutput)))
		h = kit.FnvMixUint64(h, uint64(len(tc.Details)))
	}
	if !hasNonPlugin {
		return h
	}
	if !hasPlugin {
		return kit.FnvMixString(h, cards.ToolMediaStripSignature(view, members, nil))
	}
	var nonPluginMembers, pluginMembers []statetranscript.ToolGroupMember
	for _, mb := range members {
		if mb.Call != nil && a.matchToolCard(a.buildToolCardReqFor(cp, sid, mb.Call, 0)) {
			pluginMembers = append(pluginMembers, mb)
		} else {
			nonPluginMembers = append(nonPluginMembers, mb)
		}
	}
	return kit.FnvMixString(h, cards.ToolMediaStripSignature(view, nonPluginMembers, pluginMembers))
}
