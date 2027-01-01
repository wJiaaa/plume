// launch.go 实现 plume.spawn-session 的原子派生会话启动与防重入围栏。
package spawnsession

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/session"
)

type launchOverrides struct {
	model         string
	effort        string
	useWT         bool
	toolCallID    string
	separateStep2 bool
}

type launchSpec struct {
	originSessionID string
	originSum       session.Summary
	proposalID      string
	toolCallID      string
	initiation      Initiation
	title           string
	prompt          string
	background      string
	summary         string
	contextMode     ContextMode
	name            string
	useWorktree     bool
	model           string
	thinkingEffort  string
	reportBack      bool
	autoArchive     bool
	callIn          string
	separateStep2   bool
}

func (m *Module) launchSpawnedSession(ctx context.Context, spec launchSpec) (collab.LaunchResult, error) {
	if m == nil || m.svc == nil {
		return collab.LaunchResult{}, fmt.Errorf("%w: collab service unavailable", collab.ErrUnsupported)
	}
	originID := strings.TrimSpace(spec.originSessionID)
	title := strings.TrimSpace(spec.title)
	if originID == "" || title == "" {
		return collab.LaunchResult{}, fmt.Errorf("%w: originSessionId and title are required", collab.ErrInvalidArgument)
	}
	name := DeriveSpawnName(spec.name, title)
	if name != "" && !IsValidSpawnName(name) {
		return collab.LaunchResult{}, fmt.Errorf("%w: invalid spawn name %q", collab.ErrInvalidArgument, name)
	}
	if strings.TrimSpace(spec.proposalID) != "" || strings.TrimSpace(spec.toolCallID) != "" {
		if existingID, busy := m.acquireLaunchFence(spec.proposalID, spec.toolCallID); existingID != "" {
			return collab.LaunchResult{SessionID: existingID}, errProposalAlreadyStarted
		} else if busy {
			return collab.LaunchResult{}, errProposalStarting
		}
		defer m.releaseLaunchFence(spec.proposalID, spec.toolCallID)
	}
	originSum := spec.originSum
	if originSum.ID == "" {
		if st := m.sessionStore(); st != nil {
			if fetched, err := st.Get(ctx, originID); err == nil {
				originSum = fetched
			}
		}
	}
	forkFrom := ""
	if spec.contextMode == ContextFork {
		forkFrom = originID
	}
	promptText := strings.TrimSpace(spec.prompt)
	model := strings.TrimSpace(spec.model)
	effort := strings.TrimSpace(spec.thinkingEffort)
	resp, err := m.svc.Launch(ctx, collab.LaunchRequest{
		CallerOwner:        ModuleID,
		ParentSessionID:    originID,
		ProjectID:          originSum.ProjectID,
		CWD:                originSum.CWD,
		Owner:              ModuleID,
		Role:               RoleSpawnedID,
		Kind:               "spawn",
		Title:              title,
		Name:               name,
		Prompt:             promptText,
		StartTurn:          promptText != "",
		Model:              model,
		ThinkingEffort:     effort,
		PinModel:           model != "",
		ForkFromSessionID:  forkFrom,
		UseWorktree:        spec.useWorktree,
		RunWorktreeInit:    spec.useWorktree,
		ReportBack:         spec.reportBack,
		OriginLabel:        cmp.Or(originSum.Title, originID),
		CallIn:             strings.TrimSpace(spec.callIn),
		ToolCallID:         cmp.Or(spec.toolCallID, spec.proposalID),
		Description:        strings.TrimSpace(spec.summary),
		SystemPromptAppend: spawnRoleDuty,
	})
	if err != nil {
		m.recordLaunchFailure(spec.proposalID, spec.toolCallID, err.Error())
		return collab.LaunchResult{}, err
	}
	m.recordLaunchSuccess(spec, resp, title, name, model, effort)
	return resp, nil
}

func (m *Module) acquireLaunchFence(proposalID, toolCallID string) (string, bool) {
	pid := strings.TrimSpace(proposalID)
	cid := strings.TrimSpace(toolCallID)
	var existingID string
	var busy bool
	m.mutate(func(st *runtimeState) bool {
		if existing := cmp.Or(st.startedByProposal[pid], st.startedByProposal[cid]); existing != "" {
			existingID = existing
			return false
		}
		if (pid != "" && st.startingProposals[pid]) || (cid != "" && st.startingProposals[cid]) {
			busy = true
			return false
		}
		// 因为 Launch 会在初始化脚本与 LIFO 回滚前先写 SQLite，递增 launchRev 可让并发水合丢弃过期快照。
		st.launchRev++
		if pid != "" {
			st.startingProposals[pid] = true
		}
		if cid != "" {
			st.startingProposals[cid] = true
		}
		return true
	})
	return existingID, busy
}

func (m *Module) releaseLaunchFence(proposalID, toolCallID string) {
	pid := strings.TrimSpace(proposalID)
	cid := strings.TrimSpace(toolCallID)
	m.mutate(func(st *runtimeState) bool {
		changed := false
		for _, key := range []string{pid, cid} {
			if key != "" && st.startingProposals[key] {
				delete(st.startingProposals, key)
				changed = true
			}
		}
		if !changed {
			return false
		}
		st.launchRev++
		return true
	})
}

func (m *Module) recordLaunchFailure(proposalID, toolCallID, errMsg string) {
	msg := strings.TrimSpace(errMsg)
	if msg == "" {
		return
	}
	changed := false
	m.mutate(func(st *runtimeState) bool {
		for _, k := range []string{strings.TrimSpace(proposalID), strings.TrimSpace(toolCallID)} {
			if k == "" {
				continue
			}
			prop, ok := st.proposals[k]
			if !ok || prop.Status != collabdata.ProposalPending {
				continue
			}
			prop.ErrorText = msg
			putProposalLocked(st, prop)
			changed = true
		}
		return changed
	})
	if changed {
		m.notifySubscribers()
	}
}

func (m *Module) recordLaunchSuccess(spec launchSpec, resp collab.LaunchResult, title, name, model, effort string) {
	childID := strings.TrimSpace(resp.SessionID)
	linkPropID := strings.TrimSpace(spec.proposalID)
	if spec.separateStep2 && strings.TrimSpace(spec.toolCallID) != "" {
		linkPropID = strings.TrimSpace(spec.toolCallID)
	}
	link := Link{
		ChildSessionID:  childID,
		OriginSessionID: strings.TrimSpace(spec.originSessionID),
		CallIn:          strings.TrimSpace(spec.callIn),
		ProposalID:      linkPropID,
		ToolCallID:      strings.TrimSpace(spec.toolCallID),
		Name:            cmp.Or(resp.Name, name),
		Title:           cmp.Or(resp.Title, title),
		ReportBack:      spec.reportBack,
		AutoArchive:     spec.autoArchive,
		UseWorktree:     spec.useWorktree || strings.TrimSpace(resp.WorktreePath) != "",
		WorktreePath:    strings.TrimSpace(resp.WorktreePath),
		WorktreeBranch:  strings.TrimSpace(resp.WorktreeBranch),
		Model:           cmp.Or(resp.Model, model),
		ThinkingEffort:  effort,
		CreatedAt:       m.now().UnixMilli(),
		Status:          "running",
	}
	m.mutate(func(st *runtimeState) bool {
		st.links[childID] = link
		if tid := strings.TrimSpace(resp.TurnID); tid != "" {
			tr := st.sessions[childID]
			tr.activeTurnID = tid
			st.sessions[childID] = tr
		}
		applyLaunchedProposalsLocked(st, spec, link, childID)
		return true
	})
	m.notifySubscribers()
}

func applyLaunchedProposalsLocked(st *runtimeState, spec launchSpec, link Link, childID string) {
	for _, k := range []string{strings.TrimSpace(spec.proposalID), strings.TrimSpace(spec.toolCallID)} {
		if k == "" {
			continue
		}
		st.startedByProposal[k] = childID
		prop, exists := st.proposals[k]
		if !exists {
			continue
		}
		if spec.separateStep2 && prop.Initiation == string(InitiationOffer) && spec.toolCallID != "" && prop.CallID != spec.toolCallID {
			prop.Status = collabdata.ProposalOfferAccepted
			prop.LaunchedByCallID = spec.toolCallID
			prop.ErrorText = ""
		} else {
			prop.Status = collabdata.ProposalStarted
			prop.StartedSessionID = childID
			prop.ErrorText = ""
			prop.LaunchedByCallID = cmp.Or(spec.toolCallID, prop.CallID)
			prop.WorktreePath = link.WorktreePath
			prop.WorktreeBranch = link.WorktreeBranch
			prop.Model = link.Model
			prop.ThinkingEffort = link.ThinkingEffort
			prop.UseWorktree = link.UseWorktree
		}
		putProposalLocked(st, prop)
	}
}
