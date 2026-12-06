// cards_state.go 提供对话流已开启过程行的运行/失败状态判定与会话内 dismiss_task 撤回记录扫描。
package spawnsession

import (
	"encoding/json"
	"strings"

	"plume/internal/app/state"
	domain "plume/internal/plugin/builtin/collab/spawnsession"
)

type startedRowStatus struct {
	running bool
	failed  bool
}

// inspectStartedRowStatus 对齐 Electron useStatus：在跑看实时运行态，失败仅在侧栏未读失败记号仍在时提示，用户点开看过即清除。
func (p *Plugin) inspectStartedRowStatus(sessionID string) startedRowStatus {
	sid := strings.TrimSpace(sessionID)
	if p.app == nil || sid == "" {
		return startedRowStatus{}
	}
	if v := p.app.Views[sid]; v != nil && v.Cancel != nil {
		return startedRowStatus{running: true}
	}
	if p.app.SessionActivity(sid) == state.ActivityFailed {
		return startedRowStatus{failed: true}
	}
	return startedRowStatus{}
}

// collectWithdrawnIDs 收集当前会话视图中模型经 dismiss_task 撤回的 proposal_id 以及内存中已登记的撤回 ID。
func (p *Plugin) collectWithdrawnIDs(sessionID, callID, propID string) map[string]bool {
	var out map[string]bool
	mark := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if out == nil {
			out = map[string]bool{}
		}
		out[id] = true
	}
	if p.svc != nil {
		if p.svc.IsWithdrawn(callID) {
			mark(callID)
		}
		if propID != "" && p.svc.IsWithdrawn(propID) {
			mark(propID)
		}
	}
	if p.app == nil || strings.TrimSpace(sessionID) == "" {
		return out
	}
	view := p.app.Views[sessionID]
	if view == nil {
		return out
	}
	for _, msg := range view.Messages {
		if msg == nil {
			continue
		}
		for _, tc := range msg.ToolCalls {
			if tc == nil || tc.Name != domain.ToolDismissTask || !tc.Done || tc.IsError {
				continue
			}
			var in struct {
				ProposalID string `json:"proposal_id"`
			}
			if len(tc.Input) > 0 && json.Unmarshal(tc.Input, &in) == nil && strings.TrimSpace(in.ProposalID) != "" {
				mark(in.ProposalID)
				continue
			}
			var det struct {
				ProposalID string `json:"proposalId"`
			}
			if len(tc.Details) > 0 && json.Unmarshal(tc.Details, &det) == nil && strings.TrimSpace(det.ProposalID) != "" {
				mark(det.ProposalID)
			}
		}
	}
	return out
}
