// hydrate.go 实现 plume.spawn-session 的无 KV 重启恢复、单次异步会话/链路水合、历史提案与两步 Offer 扫描。
package spawnsession

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"strings"

	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
)

type historyScanResult struct {
	props         map[string]proposalRecord
	withdrawn     map[string]bool
	results       map[string]collabdata.SpawnProposalView
	answers       map[string]string
	step2ByStep1  map[string]string
	failedStep2ID map[string]bool
}

func (m *Module) hydrationCtx(ctx context.Context) context.Context {
	if m != nil && m.opts.BaseCtx != nil {
		if base := m.opts.BaseCtx(); base != nil {
			return base
		}
	}
	if ctx != nil {
		return context.WithoutCancel(ctx)
	}
	return context.Background()
}

func (m *Module) runAsync(fn func()) {
	if m != nil && m.opts.Spawn != nil {
		m.opts.Spawn(fn)
		return
	}
	go fn()
}

func (m *Module) scheduleLinksHydration(ctx context.Context) {
	if m == nil || m.sessionStore() == nil {
		return
	}
	started := false
	m.mutate(func(st *runtimeState) bool {
		if st.linksHydrated || st.linksHydrating {
			return false
		}
		st.linksHydrating = true
		started = true
		return true
	})
	if !started {
		return
	}
	hctx := m.hydrationCtx(ctx)
	m.runAsync(func() {
		changed := m.hydrateLinksNow(hctx, true)
		if changed {
			m.notifySubscribers()
		}
	})
}

func (m *Module) ensureLinksHydrated(ctx context.Context) {
	if m == nil || m.sessionStore() == nil || m.loadState().linksHydrated {
		return
	}
	if m.hydrateLinksNow(ctx, false) {
		m.notifySubscribers()
	}
}

func (m *Module) hydrateLinksNow(ctx context.Context, clearFlag bool) bool {
	store := m.sessionStore()
	if store == nil {
		if clearFlag {
			m.clearLinksHydrating()
		}
		return false
	}
	startRev := m.loadState().launchRev
	all, err := store.List(ctx)
	if err != nil {
		if clearFlag {
			m.clearLinksHydrating()
		}
		return false
	}
	byCall := collectSpawnedByCall(all)
	changed := false
	m.mutate(func(st *runtimeState) bool {
		if clearFlag {
			st.linksHydrating = false
		}
		// 若读库期间有 Launch 启动、提交或回滚，则放弃本次快照以免把已回滚的临时子会话写回内存。
		if st.launchRev != startRev {
			return clearFlag
		}
		if mergeSpawnLinksLocked(st, byCall, all) {
			changed = true
		}
		st.linksHydrated = true
		return true
	})
	return changed
}

func (m *Module) clearLinksHydrating() {
	m.mutate(func(st *runtimeState) bool {
		if !st.linksHydrating {
			return false
		}
		st.linksHydrating = false
		return true
	})
}

func (m *Module) scheduleSessionHydration(ctx context.Context, sid string) {
	sid = strings.TrimSpace(sid)
	if m == nil || sid == "" || m.sessionStore() == nil {
		return
	}
	started := false
	m.mutate(func(st *runtimeState) bool {
		if st.hydrated[sid] || st.hydrating[sid] {
			return false
		}
		st.hydrating[sid] = true
		started = true
		return true
	})
	if !started {
		return
	}
	hctx := m.hydrationCtx(ctx)
	m.runAsync(func() {
		changed := m.hydrateSessionNow(hctx, sid, true)
		if changed {
			m.notifySubscribers()
		}
	})
}

func (m *Module) ensureSessionHydrated(ctx context.Context, sid string) {
	sid = strings.TrimSpace(sid)
	if m == nil || sid == "" || m.sessionStore() == nil || m.loadState().hydrated[sid] {
		return
	}
	if m.hydrateSessionNow(ctx, sid, false) {
		m.notifySubscribers()
	}
}

func (m *Module) scheduleWorktreeProbe(ctx context.Context, sid string) {
	sid = strings.TrimSpace(sid)
	if m == nil || sid == "" || m.sessionStore() == nil {
		return
	}
	if m.opts.WorktreeAvailable != nil && !m.opts.WorktreeAvailable() {
		return
	}
	started := false
	m.mutate(func(st *runtimeState) bool {
		if _, cached := st.wtSupported[sid]; cached || st.wtProbing[sid] {
			return false
		}
		st.wtProbing[sid] = true
		started = true
		return true
	})
	if !started {
		return
	}
	hctx := m.hydrationCtx(ctx)
	m.runAsync(func() {
		defer m.clearWorktreeProbing(sid)
		if m.WorktreeSupported(hctx, sid) != nil {
			m.notifySubscribers()
		}
	})
}

func (m *Module) clearWorktreeProbing(sid string) {
	m.mutate(func(st *runtimeState) bool {
		if !st.wtProbing[sid] {
			return false
		}
		delete(st.wtProbing, sid)
		return true
	})
}

func (m *Module) hydrateSessionNow(ctx context.Context, sid string, clearFlag bool) bool {
	store := m.sessionStore()
	if store == nil || sid == "" {
		if clearFlag {
			m.clearSessionHydrating(sid)
		}
		return false
	}
	startRev := m.loadState().launchRev
	curSum, sumErr := store.Get(ctx, sid)
	isForked := sumErr == nil && (curSum.ForkedFrom != "" || curSum.SpawnOriginID() != "")
	var all []session.Summary
	var listErr error
	all, listErr = store.List(ctx)
	byCall := collectSpawnedByCall(all)
	recs, recErr := store.Records(ctx, sid)
	if recErr != nil && listErr != nil {
		if clearFlag {
			m.clearSessionHydrating(sid)
		}
		return false
	}

	var scan historyScanResult
	if recErr == nil {
		scan = scanHistoryProposals(recs, sid, curSum, isForked)
	}
	var wtKnown bool
	var wtVal bool
	if sumErr == nil && (m.opts.WorktreeAvailable == nil || m.opts.WorktreeAvailable()) {
		wtVal = m.computeWorktreeSupported(ctx, curSum)
		wtKnown = true
	}

	changed := false
	m.mutate(func(st *runtimeState) bool {
		if clearFlag {
			delete(st.hydrating, sid)
		}
		staleLaunch := st.launchRev != startRev
		if listErr == nil && !staleLaunch {
			if mergeSpawnLinksLocked(st, byCall, all) {
				changed = true
			}
			st.linksHydrated = true
		}
		if recErr == nil && !staleLaunch {
			if mergeRecoveredProposalsLocked(st, byCall, scan) {
				changed = true
			}
			// 仅当会话记录与链路列表都读取成功且无并发 Launch 状态切换时才锁定 hydrated。
			if listErr == nil {
				st.hydrated[sid] = true
			}
		}
		if wtKnown {
			if prev, ok := st.wtSupported[sid]; !ok || prev != wtVal {
				st.wtSupported[sid] = wtVal
				changed = true
			}
		}
		return true
	})
	return changed
}

func (m *Module) clearSessionHydrating(sid string) {
	m.mutate(func(st *runtimeState) bool {
		if !st.hydrating[sid] {
			return false
		}
		delete(st.hydrating, sid)
		return true
	})
}

func (m *Module) computeWorktreeSupported(ctx context.Context, sum session.Summary) bool {
	commonDir := m.opts.CommonDirFn
	if commonDir == nil {
		commonDir = gitutil.CommonDir
	}
	isGit := false
	if cwd := strings.TrimSpace(sum.CWD); cwd != "" {
		if dir, gErr := commonDir(ctx, cwd); gErr == nil && strings.TrimSpace(dir) != "" {
			isGit = true
		}
	}
	return strings.TrimSpace(sum.ProjectID) != "" && isGit
}

func (m *Module) recordWorktreeSupported(sid string, supported bool) bool {
	changed := false
	m.mutate(func(st *runtimeState) bool {
		if prev, ok := st.wtSupported[sid]; ok && prev == supported {
			return false
		}
		st.wtSupported[sid] = supported
		changed = true
		return true
	})
	return changed
}

func (m *Module) cachedWorktreeSupported(ctx context.Context, sid string) *bool {
	if m.opts.WorktreeAvailable != nil && !m.opts.WorktreeAvailable() {
		f := false
		return &f
	}
	sid = strings.TrimSpace(sid)
	if sid == "" {
		return nil
	}
	if val, ok := m.loadState().wtSupported[sid]; ok {
		v := val
		return &v
	}
	m.scheduleWorktreeProbe(ctx, sid)
	return nil
}

func collectSpawnedByCall(all []session.Summary) map[string]session.Summary {
	byCall := map[string]session.Summary{}
	for _, item := range all {
		if item.SpawnedFromMeta != nil && strings.TrimSpace(item.SpawnedFromMeta.ToolCallID) != "" {
			byCall[strings.TrimSpace(item.SpawnedFromMeta.ToolCallID)] = item
		}
	}
	return byCall
}

func mergeSpawnLinksLocked(st *runtimeState, byCall map[string]session.Summary, all []session.Summary) bool {
	changed := false
	for cid, child := range byCall {
		if st.startingProposals[cid] {
			continue
		}
		if _, ok := st.startedByProposal[cid]; !ok {
			st.startedByProposal[cid] = child.ID
			changed = true
		}
	}
	for _, child := range all {
		sf := child.SpawnedFromMeta
		if sf == nil || strings.TrimSpace(child.ID) == "" {
			continue
		}
		cid := strings.TrimSpace(sf.ToolCallID)
		if cid != "" && st.startingProposals[cid] {
			continue
		}
		if _, ok := st.links[child.ID]; ok {
			continue
		}
		status := "started"
		if child.Archived {
			status = "archived"
		}
		st.links[child.ID] = Link{
			ChildSessionID:  child.ID,
			OriginSessionID: strings.TrimSpace(sf.SessionID),
			CallIn:          sf.CallIn,
			ProposalID:      cid,
			ToolCallID:      cid,
			Name:            cmp.Or(sf.Name, DeriveSpawnName("", child.Title)),
			Title:           cmp.Or(child.Title, sf.Name, child.ID),
			ReportBack:      sf.ReportBack,
			Model:           strings.TrimSpace(child.Model),
			ThinkingEffort:  strings.TrimSpace(child.ThinkingEffort),
			CreatedAt:       child.CreatedAt,
			Status:          status,
		}
		changed = true
	}
	return changed
}

func mergeRecoveredProposalsLocked(st *runtimeState, byCall map[string]session.Summary, scan historyScanResult) bool {
	changed := false
	for wid := range scan.withdrawn {
		if !st.withdrawnIDs[wid] {
			st.withdrawnIDs[wid] = true
			changed = true
		}
	}
	for _, prop := range scan.props {
		inFlight := st.startingProposals[prop.ProposalID] || (prop.CallID != "" && st.startingProposals[prop.CallID])
		child := byCall[prop.CallID]
		if inFlight {
			child = session.Summary{}
		}
		prop = applyRecoveredDetails(prop, child, scan.results[prop.CallID], scan.withdrawn)
		if answer := scan.answers[prop.ProposalID]; answer != "" && prop.Status == collabdata.ProposalOfferWaiting {
			prop.Status = collabdata.NormalizeProposalStatus(answer)
		}
		if existing, ok := st.proposals[prop.ProposalID]; !ok {
			putProposalLocked(st, prop)
			changed = true
		} else if existing.LaunchedByCallID == "" && prop.LaunchedByCallID != "" {
			existing.LaunchedByCallID = prop.LaunchedByCallID
			putProposalLocked(st, existing)
			changed = true
		}
		if prop.StartedSessionID != "" && !inFlight {
			if _, ok := st.startedByProposal[prop.ProposalID]; !ok {
				st.startedByProposal[prop.ProposalID] = prop.StartedSessionID
				changed = true
			}
			if prop.CallID != "" {
				if _, ok := st.startedByProposal[prop.CallID]; !ok {
					st.startedByProposal[prop.CallID] = prop.StartedSessionID
					changed = true
				}
			}
		}
	}
	for step1ID, step2ID := range scan.step2ByStep1 {
		if st.startingProposals[step1ID] || st.startingProposals[step2ID] {
			continue
		}
		if !isSuccessfulStep2(step2ID, byCall, scan.results, scan.failedStep2ID) {
			continue
		}
		prop, ok := st.proposals[step1ID]
		if !ok || prop.LaunchedByCallID != "" {
			continue
		}
		prop.LaunchedByCallID = step2ID
		putProposalLocked(st, prop)
		changed = true
	}
	return changed
}

func isSuccessfulStep2(
	step2ID string,
	byCall map[string]session.Summary,
	results map[string]collabdata.SpawnProposalView,
	failed map[string]bool,
) bool {
	if step2ID == "" || failed[step2ID] {
		return false
	}
	if byCall[step2ID].ID != "" {
		return true
	}
	det, ok := results[step2ID]
	return ok && (det.StartedSessionID != "" || collabdata.NormalizeProposalStatus(string(det.Status)) == collabdata.ProposalStarted)
}

func scanHistoryProposals(
	recs []session.Record, sid string, curSum session.Summary, isForked bool,
) historyScanResult {
	res := historyScanResult{
		props:         map[string]proposalRecord{},
		withdrawn:     map[string]bool{},
		results:       map[string]collabdata.SpawnProposalView{},
		answers:       map[string]string{},
		step2ByStep1:  map[string]string{},
		failedStep2ID: map[string]bool{},
	}
	for _, rec := range recs {
		maps.Copy(res.answers, delivery.RecordOfferAnswers(rec))
		for _, c := range rec.Message.Content {
			if c.Type == "tool_result" && c.ToolUseID != "" {
				if c.IsError {
					res.failedStep2ID[c.ToolUseID] = true
					continue
				}
				if len(c.Details) > 0 {
					var det collabdata.SpawnProposalView
					if json.Unmarshal(c.Details, &det) == nil {
						res.results[c.ToolUseID] = det
					}
				}
				continue
			}
			if c.Type != "tool_use" {
				continue
			}
			originSID := sid
			if isForked && curSum.CreatedAt > 0 && rec.Message.Timestamp > 0 && rec.Message.Timestamp < curSum.CreatedAt {
				originSID = cmp.Or(curSum.ForkedFrom, curSum.SpawnOriginID())
			}
			scanToolUseProposal(c, originSID, rec.Message.Timestamp, &res)
		}
	}
	return res
}

func scanToolUseProposal(c llm.Content, originSID string, ts int64, res *historyScanResult) {
	switch canonicalToolShortName(c.Name) {
	case ToolSpawnSession:
		var in spawnToolArgs
		if len(c.Input) == 0 || json.Unmarshal(c.Input, &in) != nil {
			return
		}
		callID := strings.TrimSpace(c.ID)
		step1ID := strings.TrimSpace(in.ProposalID)
		if step1ID != "" && callID != "" && step1ID != callID {
			res.step2ByStep1[step1ID] = callID
		}
		pid := cmp.Or(callID, step1ID)
		if pid == "" {
			return
		}
		res.props[pid] = proposalRecord{
			SpawnProposalView: collabdata.SpawnProposalView{
				ProposalID:      pid,
				CallID:          callID,
				OriginSessionID: originSID,
				Initiation:      string(in.Initiation),
				Title:           strings.TrimSpace(in.Title),
				Prompt:          strings.TrimSpace(in.Prompt),
				Background:      strings.TrimSpace(in.Background),
				Summary:         strings.TrimSpace(in.Summary),
				Context:         string(in.Context),
				Name:            DeriveSpawnName(in.Name, in.Title),
				UseWorktree:     in.UseWorktree,
				Model:           strings.TrimSpace(in.Model),
				ThinkingEffort:  normalizeEffort(in.ThinkingEffort),
				CreatedAt:       ts,
				Status:          collabdata.ProposalPending,
			},
		}
	case ToolHandOffToSession:
		var in handOffToolArgs
		if len(c.Input) == 0 || json.Unmarshal(c.Input, &in) != nil {
			return
		}
		callID := strings.TrimSpace(c.ID)
		if callID == "" {
			return
		}
		plan := cmp.Or(strings.TrimSpace(in.Plan), strings.TrimSpace(in.Prompt))
		res.props[callID] = proposalRecord{
			SpawnProposalView: collabdata.SpawnProposalView{
				ProposalID:      callID,
				CallID:          callID,
				OriginSessionID: originSID,
				Initiation:      string(InitiationUserAsked),
				Title:           strings.TrimSpace(in.Title),
				Prompt:          plan,
				Context:         string(ContextFork),
				Name:            DeriveSpawnName(in.Name, in.Title),
				UseWorktree:     in.UseWorktree,
				Model:           strings.TrimSpace(in.Model),
				ThinkingEffort:  normalizeEffort(in.ThinkingEffort),
				CreatedAt:       ts,
				Status:          collabdata.ProposalPending,
				IsHandOff:       true,
			},
		}
	case ToolDismissTask:
		var in struct {
			ProposalID string `json:"proposal_id"`
		}
		if len(c.Input) > 0 && json.Unmarshal(c.Input, &in) == nil && strings.TrimSpace(in.ProposalID) != "" {
			res.withdrawn[strings.TrimSpace(in.ProposalID)] = true
		}
	}
}

func applyRecoveredDetails(
	prop proposalRecord, child session.Summary, det collabdata.SpawnProposalView, withdrawn map[string]bool,
) proposalRecord {
	prop.OriginSessionID = cmp.Or(strings.TrimSpace(det.OriginSessionID), prop.OriginSessionID)
	prop.StartedSessionID = cmp.Or(strings.TrimSpace(det.StartedSessionID), prop.StartedSessionID)
	prop.ProposalID = cmp.Or(strings.TrimSpace(det.ProposalID), prop.ProposalID)
	prop.Model = cmp.Or(strings.TrimSpace(det.Model), prop.Model)
	prop.ThinkingEffort = cmp.Or(normalizeEffort(det.ThinkingEffort), prop.ThinkingEffort)
	prop.WorktreePath = cmp.Or(strings.TrimSpace(det.WorktreePath), prop.WorktreePath)
	prop.WorktreeBranch = cmp.Or(strings.TrimSpace(det.WorktreeBranch), prop.WorktreeBranch)
	prop.IsHandOff = prop.IsHandOff || det.IsHandOff
	if det.CreatedAt > 0 {
		prop.CreatedAt = det.CreatedAt
	}
	prop.ExpiresAt = cmp.Or(det.ExpiresAt, prop.ExpiresAt)
	// 严禁把视图态 ProposalInherited 写入共享提案记录，继承态仅在按 viewSessionID 构造视图时动态派生。
	if det.Status != "" {
		if norm := collabdata.NormalizeProposalStatus(string(det.Status)); norm != collabdata.ProposalInherited {
			prop.Status = norm
		}
	}
	if child.ID != "" {
		prop.StartedSessionID = cmp.Or(prop.StartedSessionID, child.ID)
		prop.Status = collabdata.ProposalStarted
	}
	if (withdrawn[prop.ProposalID] || withdrawn[prop.CallID]) && prop.Status != collabdata.ProposalStarted {
		prop.Status = collabdata.ProposalWithdrawn
	}
	return prop
}

func cloneBoolMap(src map[string]bool) map[string]bool {
	if src == nil {
		return map[string]bool{}
	}
	return maps.Clone(src)
}
