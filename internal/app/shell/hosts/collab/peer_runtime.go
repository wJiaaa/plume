// peer_runtime.go 提供向 turnctl/collab.Service 正向注入的工具清单查询、同伴实时态与来信刷新回调。
package collabbridge

import (
	"context"
	"strings"

	turncollab "plume/internal/app/shell/turnctl/collab"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
)

func (b *Bridge) listTools(ctx context.Context, sid string) ([]turncollab.ToolMetaSummary, error) {
	app := b.deps.App
	if app == nil || app.RT == nil || app.RT.Agent == nil || app.RT.Agent.Registry() == nil {
		return []turncollab.ToolMetaSummary{}, nil
	}
	isTopLevel := true
	if sid != "" && app.RT.Data != nil && app.RT.Data.Store != nil {
		if sum, err := app.RT.Data.Store.Get(ctx, sid); err == nil {
			isTopLevel = !sum.IsChild() && sum.SessionKind() == session.SessionKindTop
		}
	}
	agentFilter := app.RT.Agent.SessionToolFilter()
	var extFilter agent.SessionToolFilter
	if b.deps.PluginRuntime != nil {
		if pluginRT := b.deps.PluginRuntime(); pluginRT != nil {
			extFilter = pluginRT.ToolFilter()
		}
	}
	filter := func(sessionID string, t agent.Tool) bool {
		if agentFilter != nil && !agentFilter(sessionID, t) {
			return false
		}
		if extFilter != nil && !extFilter(sessionID, t) {
			return false
		}
		return true
	}
	metas := app.RT.Agent.Registry().ToolMetasForSession(sid, isTopLevel, filter)
	out := make([]turncollab.ToolMetaSummary, 0, len(metas))
	for _, m := range metas {
		out = append(out, turncollab.ToolMetaSummary{
			Name:     m.Name,
			Kind:     string(m.Kind),
			Plugin:   m.Plugin,
			Category: m.Category,
		})
	}
	return out, nil
}

func (b *Bridge) peerLiveStatuses(ctx context.Context, sessionIDs []string) map[string]turncollab.PeerLiveInfo {
	if len(sessionIDs) == 0 {
		return map[string]turncollab.PeerLiveInfo{}
	}
	app := b.deps.App
	if app == nil || app.RT == nil {
		return map[string]turncollab.PeerLiveInfo{}
	}
	out := make(map[string]turncollab.PeerLiveInfo, len(sessionIDs))
	wantIDs := make(map[string]struct{}, len(sessionIDs))
	for _, sid := range sessionIDs {
		wantIDs[sid] = struct{}{}
	}
	if !app.RT.CallUI(ctx, func() {
		b.fillPeerLiveStatusesOnUI(sessionIDs, wantIDs, out)
	}) {
		return b.fallbackPeerLiveStatuses(sessionIDs)
	}
	return out
}

func (b *Bridge) fillPeerLiveStatusesOnUI(sessionIDs []string, wantIDs map[string]struct{}, out map[string]turncollab.PeerLiveInfo) {
	app := b.deps.App
	for _, sid := range sessionIDs {
		v := app.Views[sid]
		running := v != nil && (v.Cancel != nil || v.Loading)
		var info turncollab.PeerLiveInfo
		info.Running = running
		if running {
			info.ActiveTurnID = strings.TrimSpace(b.activeTurnID(sid))
		}
		if b.deps.Turns != nil {
			perm, _, _ := b.deps.Turns.EffectivePermissionForSession(sid)
			info.Permission = string(perm)
			info.InboundPolicy = b.deps.Turns.EffectiveInboundPolicyForSession(sid)
		}
		if cwd := strings.TrimSpace(app.SessionCWD(sid)); cwd != "" {
			if st, ok := app.GitStatusFor(cwd); ok && st.IsRepo {
				info.WorktreeBranch = strings.TrimSpace(st.Branch)
			}
		}
		out[sid] = info
	}
	approvals := app.AgentRuntime.Approvals()
	approvalSIDs := make(map[string]bool, len(approvals))
	for _, pa := range approvals {
		if pa == nil {
			continue
		}
		sid := strings.TrimSpace(pa.Req.SessionID)
		// 另开会话的询问不占回合：会话正在跑就不算在等人，停下来以后才算。
		if sid == "" || (!pa.BlocksTurn() && out[sid].Running) {
			continue
		}
		approvalSIDs[sid] = true
		if _, wanted := wantIDs[sid]; wanted {
			info := out[sid]
			info.WaitingApproval = true
			if info.WaitingReason == "" {
				info.WaitingReason = strings.TrimSpace(pa.Req.Title)
			}
			if info.WaitingReason == "" {
				info.WaitingReason = strings.TrimSpace(pa.Req.Summary)
			}
			if info.WaitingReason == "" {
				info.WaitingReason = strings.TrimSpace(pa.Req.ToolName)
			}
			out[sid] = info
		}
	}
	for _, item := range app.Sessions {
		parent := strings.TrimSpace(item.ParentSessionID)
		if _, wanted := wantIDs[parent]; parent == "" || !wanted {
			continue
		}
		if approvalSIDs[item.ID] {
			info := out[parent]
			info.WaitingApproval = true
			out[parent] = info
		}
	}
}

func (b *Bridge) fallbackPeerLiveStatuses(sessionIDs []string) map[string]turncollab.PeerLiveInfo {
	out := make(map[string]turncollab.PeerLiveInfo, len(sessionIDs))
	app := b.deps.App
	if app != nil && app.RT != nil && app.RT.Agent != nil {
		bus := app.RT.Agent.DeliveryBus()
		for _, sid := range sessionIDs {
			if st := bus.State(sid); st == delivery.StateRunning || st == delivery.StateBackground {
				out[sid] = turncollab.PeerLiveInfo{Running: true}
			}
		}
	}
	return out
}

func (b *Bridge) onPeerLetterSent(letter delivery.PeerLetter, _ delivery.LetterReceipt) {
	app := b.deps.App
	if app == nil || app.RT == nil {
		return
	}
	fromSID := strings.TrimSpace(letter.FromSessionID)
	toSID := strings.TrimSpace(letter.ToSessionID)
	app.RT.Dispatch(func() {
		if sig := app.SessionSignal(fromSID); sig != nil {
			sig.BumpMessages()
		}
		if toSID != "" && toSID != fromSID {
			if sig := app.SessionSignal(toSID); sig != nil {
				sig.BumpMessages()
			}
		}
		app.BumpChatBanner()
	})
}
