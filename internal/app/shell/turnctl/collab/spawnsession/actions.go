// actions.go 实现原生开新会话模块的 UI 直调操作（Offer 裁决、提案批准/覆盖/忽略）、Cmd+K 快捷命令与回合生命周期同步。
package spawnsession

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/infra/locales"
)

// ProposalView 返回指定提案在目标会话视角下的纯值快照（UI 读路径零同步 SQLite，未水合时触发单次后台水合）。
func (m *Module) ProposalView(ctx context.Context, viewSessionID, proposalID string) (collabdata.SpawnProposalView, bool) {
	pid := strings.TrimSpace(proposalID)
	if m == nil || pid == "" {
		return collabdata.SpawnProposalView{}, false
	}
	sid := strings.TrimSpace(viewSessionID)
	if sid != "" && !m.loadState().hydrated[sid] {
		m.scheduleSessionHydration(ctx, sid)
	}
	prop, ok := m.lookupProposalAny(pid)
	if !ok {
		return collabdata.SpawnProposalView{}, false
	}
	return m.buildProposalViewCached(ctx, prop, viewSessionID), true
}

// UpdateProposalOptions 在待开启提案卡上记录工作树、模型或思考档位覆写，并返回最新视图快照。
func (m *Module) UpdateProposalOptions(
	ctx context.Context, sessionID, proposalID string, opts collabdata.SpawnProposalUpdate,
) (collabdata.SpawnProposalView, error) {
	pid := strings.TrimSpace(proposalID)
	sid := strings.TrimSpace(sessionID)
	if m == nil || pid == "" {
		return collabdata.SpawnProposalView{}, fmt.Errorf("%w: proposalId is required", collab.ErrInvalidArgument)
	}
	if _, ok := m.lookupProposalAny(pid); (!ok || !m.loadState().hydrated[sid]) && sid != "" {
		m.ensureSessionHydrated(ctx, sid)
	}
	var updated proposalRecord
	found := false
	denied := false
	m.mutate(func(st *runtimeState) bool {
		prop, ok := st.proposals[pid]
		if !ok {
			return false
		}
		if sid != "" && prop.OriginSessionID != "" && prop.OriginSessionID != sid {
			denied = true
			return false
		}
		if m.effectiveProposalStatusLocked(st, prop, cmp.Or(prop.OriginSessionID, sid)) != collabdata.ProposalPending {
			return false
		}
		if opts.UseWorktree != nil {
			prop.UseWorktree = *opts.UseWorktree
			prop.WorktreeExplicit = true
		}
		if opts.Model != nil {
			prop.Model = strings.TrimSpace(*opts.Model)
			prop.ModelExplicit = true
		}
		if opts.ThinkingEffort != nil {
			prop.ThinkingEffort = normalizeEffort(*opts.ThinkingEffort)
			prop.EffortExplicit = true
		}
		putProposalLocked(st, prop)
		updated = prop
		found = true
		return true
	})
	if denied {
		return collabdata.SpawnProposalView{}, fmt.Errorf("%w: proposal belongs to another session", collab.ErrPermissionDenied)
	}
	if !found {
		return collabdata.SpawnProposalView{}, fmt.Errorf("%w: pending proposal %q not found", collab.ErrNotFound, pid)
	}
	m.notifySubscribers()
	return m.buildProposalView(ctx, updated, cmp.Or(sid, updated.OriginSessionID)), nil
}

// ApproveProposal 由原生建议卡直调批准并原子派生会话，已启动时幂等返回 alreadyStarted=true。
func (m *Module) ApproveProposal(
	ctx context.Context, sessionID, proposalID string, opts collabdata.SpawnProposalUpdate,
) (collab.LaunchResult, bool, error) {
	pid := strings.TrimSpace(proposalID)
	sid := strings.TrimSpace(sessionID)
	if m == nil || pid == "" {
		return collab.LaunchResult{}, false, fmt.Errorf("%w: proposalId is required", collab.ErrInvalidArgument)
	}
	prop, ok := m.lookupProposalAny(pid)
	if (!ok || !m.loadState().hydrated[sid]) && sid != "" {
		m.ensureSessionHydrated(ctx, sid)
		prop, ok = m.lookupProposalAny(pid)
	}
	if !ok {
		return collab.LaunchResult{}, false, fmt.Errorf("%w: proposal %q not found", collab.ErrNotFound, pid)
	}
	if sid != "" && prop.OriginSessionID != "" && prop.OriginSessionID != sid {
		return collab.LaunchResult{}, false, fmt.Errorf("%w: proposal belongs to another session", collab.ErrPermissionDenied)
	}
	originSID := cmp.Or(prop.OriginSessionID, sid)
	status := m.effectiveProposalStatus(prop, originSID)
	if status == collabdata.ProposalStarted {
		startedID := cmp.Or(prop.StartedSessionID, m.startedSessionForProposal(prop.ProposalID), m.startedSessionForProposal(prop.CallID))
		return collab.LaunchResult{
			SessionID:      startedID,
			WorktreePath:   prop.WorktreePath,
			WorktreeBranch: prop.WorktreeBranch,
		}, true, nil
	}
	if status != collabdata.ProposalPending {
		return collab.LaunchResult{}, false, fmt.Errorf("%w: proposal %q is not startable (status=%s)", collab.ErrInvalidArgument, prop.ProposalID, status)
	}
	useWT := prop.UseWorktree
	model := prop.Model
	effort := prop.ThinkingEffort
	if opts.UseWorktree != nil {
		useWT = *opts.UseWorktree
	}
	if opts.Model != nil {
		model = strings.TrimSpace(*opts.Model)
	}
	if opts.ThinkingEffort != nil {
		effort = normalizeEffort(*opts.ThinkingEffort)
	}
	resp, err := m.launchSpawnedSession(ctx, launchSpec{
		originSessionID: originSID,
		proposalID:      prop.ProposalID,
		toolCallID:      cmp.Or(prop.CallID, prop.ProposalID),
		initiation:      Initiation(prop.Initiation),
		title:           prop.Title,
		prompt:          buildApprovedProposalPrompt(prop),
		background:      prop.Background,
		summary:         prop.Summary,
		contextMode:     ContextMode(prop.Context),
		name:            prop.Name,
		useWorktree:     useWT,
		model:           model,
		thinkingEffort:  effort,
		reportBack:      true,
	})
	if err != nil {
		if errors.Is(err, errProposalAlreadyStarted) && resp.SessionID != "" {
			return resp, true, nil
		}
		if errors.Is(err, errProposalStarting) {
			return collab.LaunchResult{}, false, fmt.Errorf("%w: proposal is already starting", collab.ErrBusy)
		}
		return collab.LaunchResult{}, false, err
	}
	return resp, false, nil
}

// DismissProposal 将待开启建议卡标记为已忽略并记入 200 条 FIFO 清单。
func (m *Module) DismissProposal(ctx context.Context, sessionID, proposalID string) error {
	pid := strings.TrimSpace(proposalID)
	sid := strings.TrimSpace(sessionID)
	if m == nil || pid == "" {
		return fmt.Errorf("%w: proposalId is required", collab.ErrInvalidArgument)
	}
	prop, ok := m.lookupProposalAny(pid)
	if (!ok || !m.loadState().hydrated[sid]) && sid != "" {
		m.ensureSessionHydrated(ctx, sid)
		prop, ok = m.lookupProposalAny(pid)
	}
	if !ok {
		return fmt.Errorf("%w: proposal %q not found", collab.ErrNotFound, pid)
	}
	if sid != "" && prop.OriginSessionID != "" && prop.OriginSessionID != sid {
		return fmt.Errorf("%w: proposal belongs to another session", collab.ErrPermissionDenied)
	}
	if m.effectiveProposalStatus(prop, cmp.Or(prop.OriginSessionID, sid)) == collabdata.ProposalStarted {
		return fmt.Errorf("%w: started proposal cannot be dismissed", collab.ErrInvalidArgument)
	}
	var snap []string
	m.mutate(func(st *runtimeState) bool {
		prop.Status = collabdata.ProposalDismissed
		prop.ErrorText = ""
		putProposalLocked(st, prop)
		st.addDismissed(prop.ProposalID)
		st.addDismissed(prop.CallID)
		snap = slices.Clone(st.dismissed)
		return true
	})
	if m.opts.SaveDismissedIDs != nil {
		m.opts.SaveDismissedIDs(snap)
	}
	m.notifySubscribers()
	return nil
}

// ClearDismissed 清空已忽略建议卡记录，返回清空前是否存在条目。
func (m *Module) ClearDismissed() bool {
	if m == nil {
		return false
	}
	had := false
	m.mutate(func(st *runtimeState) bool {
		if len(st.dismissed) == 0 {
			return false
		}
		had = true
		st.dismissed = nil
		return true
	})
	if had {
		if m.opts.SaveDismissedIDs != nil {
			m.opts.SaveDismissedIDs(nil)
		}
		m.notifySubscribers()
	}
	return had
}

// Stats 返回设置页所需的另开会话开关、已忽略建议计数与活跃回传关联计数。
func (m *Module) Stats() collabdata.SpawnModuleStats {
	if m == nil {
		return collabdata.SpawnModuleStats{OffersEnabled: true, MaxDismissed: MaxDismissedIDs}
	}
	if !m.loadState().linksHydrated {
		m.scheduleLinksHydration(nil)
	}
	st := m.loadState()
	active := 0
	for _, link := range st.links {
		if link.ReportBack && link.Status != "archived" {
			active++
		}
	}
	return collabdata.SpawnModuleStats{
		OffersEnabled:  m.OffersEnabled(),
		DismissedCount: len(st.dismissed),
		MaxDismissed:   MaxDismissedIDs,
		ActiveLinks:    active,
	}
}

// WorktreeSupported 查询指定会话所在目录是否满足独立 Git Worktree 启用条件。
// 插件停用时显式返回 &false，消除 nil 在调用方被误判为可用的语义反转，并缓存探测结果供 UI 路径零阻塞读取。
func (m *Module) WorktreeSupported(ctx context.Context, sessionID string) *bool {
	if m == nil {
		return nil
	}
	if m.opts.WorktreeAvailable != nil && !m.opts.WorktreeAvailable() {
		supported := false
		return &supported
	}
	sid := strings.TrimSpace(sessionID)
	store := m.sessionStore()
	if sid == "" || store == nil {
		return nil
	}
	sum, err := store.Get(ctx, sid)
	if err != nil {
		return nil
	}
	supported := m.computeWorktreeSupported(ctx, sum)
	m.recordWorktreeSupported(sid, supported)
	return &supported
}

// LinkedChildren 返回指定源会话派生或分叉出的全部关联子会话列表（按创建时间有序）。
func (m *Module) LinkedChildren(ctx context.Context, sessionID string) []Link {
	sid := strings.TrimSpace(sessionID)
	if m == nil || sid == "" {
		return nil
	}
	byID := map[string]Link{}
	for _, item := range m.loadState().links {
		if item.OriginSessionID == sid && item.ChildSessionID != "" && item.ChildSessionID != sid {
			byID[item.ChildSessionID] = item
		}
	}
	if store := m.sessionStore(); store != nil {
		if all, err := store.List(ctx); err == nil {
			for _, sum := range all {
				if sum.ID == "" || sum.ID == sid {
					continue
				}
				fromSpawn := sum.SpawnedFromMeta != nil && strings.TrimSpace(sum.SpawnedFromMeta.SessionID) == sid
				if !fromSpawn && strings.TrimSpace(sum.ForkedFrom) != sid {
					continue
				}
				cur, exists := byID[sum.ID]
				if !exists {
					cur = Link{
						ChildSessionID:  sum.ID,
						OriginSessionID: sid,
						Title:           cmp.Or(sum.Title, sum.ID),
						CreatedAt:       sum.CreatedAt,
						Status:          "started",
					}
					if sf := sum.SpawnedFromMeta; sf != nil {
						cur.Name = sf.Name
						cur.CallIn = sf.CallIn
						cur.ToolCallID = sf.ToolCallID
						cur.ReportBack = sf.ReportBack
					}
				} else {
					cur.Title = cmp.Or(sum.Title, cur.Title)
				}
				if sum.Archived {
					cur.Status = "archived"
					cur.WaitingApproval = false
				}
				byID[sum.ID] = cur
			}
		}
	}
	out := make([]Link, 0, len(byID))
	for _, ch := range byID {
		out = append(out, ch)
	}
	slices.SortFunc(out, func(a, b Link) int {
		return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), strings.Compare(a.ChildSessionID, b.ChildSessionID))
	})
	return out
}

// Commands 返回开新会话模块暴露给 Cmd+K 的静态与动态活跃关联会话快捷命令清单。
func (m *Module) Commands() []collab.CommandDecl {
	if m == nil {
		return nil
	}
	msg := locales.In(collab.ResolveLocale(m.opts.Locale))
	decls := []collab.CommandDecl{
		{Name: CmdViewLinked, Title: msg.SpawnCmdViewLinkedTitle(), Description: msg.SpawnCmdViewLinkedDesc()},
	}
	if !m.loadState().linksHydrated {
		m.scheduleLinksHydration(nil)
	}
	var active []Link
	for _, link := range m.loadState().links {
		if link.Status == "running" || link.Status == "waiting" || link.WaitingApproval {
			active = append(active, link)
		}
	}
	slices.SortFunc(active, compareLinkPriority)
	targets := make(map[string]string, min(len(active), maxDynamicCmds))
	for i := 0; i < min(len(active), maxDynamicCmds); i++ {
		ch := active[i]
		slot := fmt.Sprintf("%s%d", CmdOpenPrefix, i+1)
		targets[slot] = ch.ChildSessionID
		decls = append(decls, collab.CommandDecl{
			Name:        slot,
			Title:       fmt.Sprintf("%s: %s", msg.SpawnCmdOpenLinkedTitle(), sanitizeSingleLine(cmp.Or(ch.Title, ch.Name, ch.ChildSessionID), 48)),
			Description: ch.ChildSessionID,
		})
	}
	m.mutate(func(st *runtimeState) bool {
		st.cmdTargets = targets
		return true
	})
	return decls
}

// ExecuteCommand 执行 spawnsession-view-linked、spawnsession-open 及动态 spawnsession-open-1..8 命令。
func (m *Module) ExecuteCommand(ctx context.Context, req collab.CommandRequest) (collab.CommandResult, error) {
	if m == nil {
		return collab.CommandResult{}, nil
	}
	cmd := strings.TrimSpace(req.Command)
	msg := locales.In(collab.ResolveLocale(m.opts.Locale))
	switch {
	case cmd == CmdViewLinked:
		target, found := m.pickPriorityLinkedTarget(ctx, strings.TrimSpace(req.SessionID))
		if !found {
			return collab.CommandResult{Handled: true, Output: msg.SpawnCmdNoLinked()}, nil
		}
		raw, _ := json.Marshal(map[string]any{
			"action":    "open_session",
			"sessionId": target.ChildSessionID,
			"title":     cmp.Or(target.Title, target.Name, target.ChildSessionID),
		})
		return collab.CommandResult{Handled: true, Data: raw}, nil
	case cmd == CmdOpenSession || strings.HasPrefix(cmd, CmdOpenPrefix):
		targetID := cmp.Or(strings.TrimSpace(req.Args), m.loadState().cmdTargets[cmd])
		if targetID == "" {
			return collab.CommandResult{Handled: true, Output: msg.SpawnCmdNoLinked()}, nil
		}
		raw, _ := json.Marshal(map[string]any{"action": "open_session", "sessionId": targetID})
		return collab.CommandResult{Handled: true, Data: raw}, nil
	default:
		return collab.CommandResult{}, nil
	}
}

// OnTurnStarted 记录权威 turnId、清空本轮提案计数并同步派生链路运行态。
func (m *Module) OnTurnStarted(sessionID, turnID string) {
	sid := strings.TrimSpace(sessionID)
	tid := strings.TrimSpace(turnID)
	if m == nil || sid == "" {
		return
	}
	if !m.loadState().linksHydrated {
		m.scheduleLinksHydration(nil)
	}
	changed := false
	m.mutate(func(st *runtimeState) bool {
		tr := st.sessions[sid]
		if tid != "" {
			if tr.lastFinishedTurnID != "" && tr.lastFinishedTurnID != tid {
				tr.lastFinishedTurnID = ""
			}
			if tr.activeTurnID != tid {
				tr.activeTurnID = tid
				tr.turnProposalCount = 0
			}
			st.sessions[sid] = tr
		}
		if link, ok := st.links[sid]; ok && !(link.Status == "waiting" && link.WaitingApproval) {
			if link.Status != "running" || link.WaitingApproval {
				link.Status = "running"
				link.WaitingApproval = false
				st.links[sid] = link
				changed = true
			}
		}
		return true
	})
	if changed {
		m.notifySubscribers()
	}
}

// OnTurnFinished 在回合结束时结算归档、刷新派生状态并回收未完成第二步拉起的两步式 Offer。
func (m *Module) OnTurnFinished(ctx context.Context, sessionID, turnID, outcome string) {
	sid := strings.TrimSpace(sessionID)
	tid := strings.TrimSpace(turnID)
	if m == nil || sid == "" {
		return
	}
	m.ensureLinksHydrated(ctx)
	m.ensureSessionHydrated(ctx, sid)
	var wantArchive bool
	var hasLink bool
	var ignored bool
	var link Link
	m.mutate(func(st *runtimeState) bool {
		tr := st.sessions[sid]
		if tid != "" && tr.activeTurnID != "" && tr.activeTurnID != tid {
			ignored = true
			return false
		}
		if tid != "" {
			tr.lastFinishedTurnID = tid
		}
		wantArchive = tr.pendingArchive
		tr.pendingArchive = false
		tr.activeTurnID = ""
		tr.turnProposalCount = 0
		st.sessions[sid] = tr
		link, hasLink = st.links[sid]
		return true
	})
	if ignored {
		return
	}
	if hasLink && link.AutoArchive {
		wantArchive = true
	}
	nextStatus := "done"
	switch strings.ToLower(strings.TrimSpace(outcome)) {
	case "failed":
		nextStatus = "failed"
	case "cancelled":
		nextStatus = "stopped"
	}
	if wantArchive && (outcome == "" || strings.EqualFold(outcome, "completed")) {
		if store := m.sessionStore(); store != nil {
			if change, err := store.SetArchived(ctx, sid, true); err == nil {
				nextStatus = "archived"
				if m.opts.OnSessionArchivedUI != nil {
					m.opts.OnSessionArchivedUI(change)
				}
			} else if !errors.Is(err, context.Canceled) {
				log.Printf("spawnsession auto archive %s warning: %v", sid, err)
			}
		}
	}
	if hasLink {
		m.mutate(func(st *runtimeState) bool {
			cur, ok := st.links[sid]
			if !ok {
				return false
			}
			cur.Status = nextStatus
			cur.WaitingApproval = false
			st.links[sid] = cur
			return true
		})
	}
	m.recoverUnstartedAcceptedOffers(sid)
	m.notifySubscribers()
}

// OnSessionLive 经单调 Seq 屏障消费实时运行态头，同步派生会话 running/waiting/done 状态。
func (m *Module) OnSessionLive(sessionID, turnID string, seq uint64, running bool, waitingCount int, done bool) {
	sid := strings.TrimSpace(sessionID)
	tid := strings.TrimSpace(turnID)
	if m == nil || sid == "" {
		return
	}
	if !m.loadState().linksHydrated {
		m.scheduleLinksHydration(nil)
	}
	changed := false
	m.mutate(func(st *runtimeState) bool {
		tr := st.sessions[sid]
		if seq > 0 && tr.lastLiveSeq >= seq {
			return false
		}
		if seq > 0 {
			tr.lastLiveSeq = seq
		}
		if tid != "" && (tr.lastFinishedTurnID == tid || (tr.activeTurnID != "" && tr.activeTurnID != tid && !running && waitingCount == 0)) {
			return false
		}
		if tid != "" && (running || waitingCount > 0) && tr.activeTurnID == "" {
			tr.activeTurnID = tid
		}
		st.sessions[sid] = tr
		link, ok := st.links[sid]
		if !ok {
			return true
		}
		nextSt := link.Status
		nextWait := link.WaitingApproval
		switch {
		case waitingCount > 0:
			nextSt = "waiting"
			nextWait = true
		case running:
			nextSt = "running"
			nextWait = false
		case done || link.Status == "running" || link.Status == "waiting" || link.WaitingApproval:
			nextSt = "done"
			nextWait = false
		}
		if link.Status != nextSt || link.WaitingApproval != nextWait {
			link.Status = nextSt
			link.WaitingApproval = nextWait
			st.links[sid] = link
			changed = true
		}
		return true
	})
	if changed {
		m.notifySubscribers()
	}
}

// OnSessionArchived 在会话归档或恢复时同步取消挂起 Offer 并更新关联状态。
func (m *Module) OnSessionArchived(sessionID string, archived bool) {
	sid := strings.TrimSpace(sessionID)
	if m == nil || sid == "" {
		return
	}
	if archived {
		m.closeOffers(sid, collabdata.ProposalDismissed, false, nil)
	} else {
		m.RestoreOffers(sid)
	}
	m.mutate(func(st *runtimeState) bool {
		if archived {
			delete(st.sessions, sid)
			if link, ok := st.links[sid]; ok {
				link.Status = "archived"
				link.WaitingApproval = false
				st.links[sid] = link
			}
		} else if link, ok := st.links[sid]; ok {
			link.Status = "started"
			st.links[sid] = link
		}
		return true
	})
	m.notifySubscribers()
}

// OnSessionDeleted 在会话永久删除时撤销挂起 Offer 并清理内存索引。
func (m *Module) OnSessionDeleted(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if m == nil || sid == "" {
		return
	}
	m.closeOffers(sid, collabdata.ProposalDismissed, false, nil)
	m.mutate(func(st *runtimeState) bool {
		delete(st.sessions, sid)
		delete(st.links, sid)
		return true
	})
	m.notifySubscribers()
}
