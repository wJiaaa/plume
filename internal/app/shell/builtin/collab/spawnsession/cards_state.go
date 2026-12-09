// cards_state.go 提供对话流已开启过程行的运行/失败状态判定与会话内 dismiss_task 撤回记录扫描。
package spawnsession

import (
	"encoding/json"
	"strings"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/core/session"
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

func (p *Plugin) resolveCardProposal(req stateplugins.ToolCardReq) domain.Proposal {
	var curSum session.Summary
	var allSums []session.Summary
	if p.app != nil {
		allSums = p.app.Sessions
		if found, ok := p.app.FindSession(req.SessionID); ok {
			curSum = found
		} else {
			curSum.ID = req.SessionID
		}
	} else {
		curSum.ID = req.SessionID
	}

	var rawPropID string
	if len(req.Details) > 0 {
		var det struct {
			ProposalID string `json:"proposalId"`
		}
		if json.Unmarshal(req.Details, &det) == nil {
			rawPropID = strings.TrimSpace(det.ProposalID)
		}
	}
	withdrawn := p.collectWithdrawnIDs(req.SessionID, req.CallID, rawPropID)
	prop := domain.ResolveProposalStateWithWithdrawn(curSum, req.CallID, req.Input, req.Details, allSums, withdrawn, p.svc.Dismissed(), p.svc.Now())
	if prop.Status == domain.ProposalPending || prop.Status == domain.ProposalOfferAccepted {
		if sid := p.svc.StartedSessionForProposal(prop.ToolCallID); sid != "" {
			prop.StartedSessionID = sid
			prop.Status = domain.ProposalStarted
		} else if sid := p.svc.StartedSessionForProposal(prop.ID); sid != "" {
			prop.StartedSessionID = sid
			prop.Status = domain.ProposalStarted
		}
	}
	return prop
}

func (p *Plugin) startProposalFromCard(originSessionID string, prop domain.Proposal, draft *cardDraftState) {
	if !prop.CanStart() || draft.starting {
		return
	}
	draft.starting = true
	draft.errText = ""
	draft.bump()
	modelID := draft.modelID
	effort := draft.thinkingEffort
	useWT := draft.useWorktree && p.canShowWorktreeOption(originSessionID)

	run := func(async bool) {
		_, err := p.svc.StartProposal(p.lifeContext(), originSessionID, prop, modelID, effort, useWT)
		apply := func() {
			draft.starting = false
			if err != nil {
				draft.errText = err.Error()
			}
			draft.bump()
		}
		if async {
			p.dispatchUI(apply)
		} else {
			apply()
		}
		if err != nil {
			p.notifyToast(err.Error(), true)
			p.requestRepaint()
			return
		}
		// 对齐 Electron：点「开始」留在原对话不动，卡片就地缩成 Started 过程行并由输入框上方监控条跟进进度。
		p.requestRepaint()
	}

	if p.app != nil && p.app.RT.HasDispatch() {
		p.app.RT.Spawn(func() { run(true) })
		return
	}
	run(false)
}

func (p *Plugin) ensureCardDraft(key string, defaultWT bool) *cardDraftState {
	st := p.cardOpts[key]
	if st == nil {
		st = &cardDraftState{
			initialized: true,
			useWorktree: defaultWT,
		}
		p.cardOpts[key] = st
	}
	return st
}

func (p *Plugin) spawnModelPickerOptions() []modelpicker.Option {
	if p.app == nil || len(p.app.Models) == 0 {
		return nil
	}
	opts := make([]modelpicker.Option, 0, len(p.app.Models))
	for _, mdl := range p.app.Models {
		id := strings.TrimSpace(mdl.Id)
		if id == "" {
			continue
		}
		opts = append(opts, modelpicker.Option{
			ID:       id,
			ModelID:  strings.TrimSpace(mdl.ModelID),
			Name:     strings.TrimSpace(mdl.Name),
			Provider: strings.TrimSpace(mdl.Provider),
			Window:   strings.TrimSpace(mdl.Window),
		})
	}
	return opts
}
