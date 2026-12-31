// lifecycle.go 承载协作运行时级联挂载（含 OnDeletedWithInfo 删前捕获 ParentSessionID）、
// 派生 Offer 审批入队/尾流显现对齐/撤回，以及模块热停用全链路同步收尾（HotDisableModule）。
package collab

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

const (
	// TaskStopModuleDisabled 表示因所属协作模块或插件热停用而强制终止活跃任务。
	TaskStopModuleDisabled = "module_disabled"

	defaultOfferToolName = "spawn_session"
)

// OfferPendingRequest 描述将挂起的派生 Offer 推入宿主统一审批队列的参数。
type OfferPendingRequest struct {
	OfferID         string
	ToolCallID      string
	SessionID       string
	Owner           string
	ToolName        string
	Title           string
	WaitingText     string
	ExpiresAtUnixMs int64
	OnDismiss       func()
}

// OfferResolvedRequest 描述将已作答、取消或过期的派生 Offer 从审批队列移出的参数。
type OfferResolvedRequest struct {
	OfferID   string
	SessionID string
	Reason    string
}

type pendingOfferRecord struct {
	offerID   string
	owner     string
	sessionID string
}

// HotDisableResult 汇总热停用单次清理中实际中止的子会话、收敛的任务、撤下的 Offer、清空的队列项与封锁的唤醒会话。
type HotDisableResult struct {
	ModuleID              string
	StoppedSessionIDs     []string
	CancelledTaskIDs      []string
	WithdrawnOfferIDs     []string
	ClearedQueueIDs       []string
	CancelledWakeSessions []string
}

// moduleDisabledCell 返回外部插件键对应的无锁原子停用标记单元。
func (s *Service) moduleDisabledCell(key string) *atomic.Bool {
	if raw, ok := s.disabledModules.Load(key); ok {
		return raw.(*atomic.Bool)
	}
	cell := &atomic.Bool{}
	actual, _ := s.disabledModules.LoadOrStore(key, cell)
	return actual.(*atomic.Bool)
}

// MarkModuleDisabled 同步置位外部插件停用标记，在后台全链路清理执行前即刻阻断自动唤醒与新派生。
func (s *Service) MarkModuleDisabled(moduleID string) {
	key := normalizeModuleKey(moduleID)
	if s == nil || key == "" {
		return
	}
	s.moduleDisabledCell(key).Store(true)
}

// EnableModule 解除指定外部插件的停用封锁，允许后续重新派生、登记 Offer 与自动唤醒。
func (s *Service) EnableModule(moduleID string) {
	key := normalizeModuleKey(moduleID)
	if s == nil || key == "" {
		return
	}
	s.moduleDisabledCell(key).Store(false)
	hub := s.collabHub()
	if hub == nil {
		return
	}
	if st := s.store(); st != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if all, err := st.List(ctx); err == nil {
			for _, sum := range all {
				if normalizeModuleKey(sum.Owner) == key {
					hub.SetStopped(sum.ID, false)
				}
			}
		}
	}
}

// IsModuleDisabled 报告指定外部插件当前是否已被停用。
func (s *Service) IsModuleDisabled(moduleID string) bool {
	key := normalizeModuleKey(moduleID)
	if s == nil || key == "" {
		return false
	}
	raw, ok := s.disabledModules.Load(key)
	if !ok {
		return false
	}
	return raw.(*atomic.Bool).Load()
}

func normalizeModuleKey(id string) string {
	return strings.ToLower(strings.TrimSpace(id))
}

// AttachRuntime 恢复已落盘角色策略，挂载 Agent 工具过滤/Hook/RoleResolver 以及存储截断/删前级联清理订阅。
// 通过 store.OnDeletedWithInfo 在 SQL DELETE 前捕获 ParentSessionID，彻底打通删除子会话清理父队列的路径。
func (s *Service) AttachRuntime(
	store *session.Store,
	baseToolFilter agent.SessionToolFilter,
	onTruncated TruncateCallback,
) func() {
	if s == nil || s.rt == nil {
		return func() {}
	}
	if prev := s.detachRuntime.Swap(nil); prev != nil && *prev != nil {
		(*prev)()
	}
	if store == nil {
		store = s.store()
	} else {
		s.SetStoreOverride(store)
	}
	s.roles.Restore(store)

	var detachAgent func()
	if s.rt.Agent != nil {
		detachAgent = s.roles.AttachAgent(s.rt.Agent, baseToolFilter, store)
	}

	unsubTrunc, unsubDel := func() {}, func() {}
	if store != nil {
		unsubTrunc = store.OnTruncated(func(sessionID string, removedToolCallIDs []string) {
			sid := strings.TrimSpace(sessionID)
			if sid == "" {
				return
			}
			copiedIDs := slices.Clone(removedToolCallIDs)
			s.runCascadeAsync("collab truncate cascade", sid, false, func(ctx context.Context) error {
				sum, sErr := store.Get(ctx, sid)
				isSide := sErr == nil && s.isSideChatChild(sum)
				parentID, childID := sid, ""
				var err error
				if isSide {
					parentID, childID = strings.TrimSpace(sum.ParentSessionID), sid
					_, err = s.CascadeSideChatTruncated(ctx, parentID, childID, copiedIDs)
				} else {
					var truncRes ParentCascadeResult
					truncRes, err = s.CascadeParentTruncated(ctx, sid, copiedIDs)
					s.patchArchivedSessionsAsync(truncRes.ArchivedSessionIDs)
				}
				if onTruncated != nil {
					onTruncated(ctx, sid, parentID, childID, isSide, copiedIDs)
				}
				return err
			})
		})
		// 使用 OnDeletedWithInfo 接收 SQL DELETE 前捕获的 ParentSessionID，确保删除子会话时精准清理父队列。
		unsubDel = store.OnDeletedWithInfo(func(info session.DeletedSessionInfo) {
			sid := strings.TrimSpace(info.SessionID)
			if sid == "" {
				return
			}
			parentID := strings.TrimSpace(info.ParentSessionID)
			if err := s.roles.Delete(sid); err != nil {
				logCollabErr("collab clear role policy on delete", sid, err)
			}
			if rep := s.spawnedReports(); rep != nil {
				rep.ForgetSession(sid)
			}
			s.runCascadeAsync("collab delete cascade", sid, true, func(ctx context.Context) error {
				_, err := s.CascadeParentDeleted(ctx, sid, parentID)
				return err
			})
		})
	}

	var cleaned atomic.Bool
	var detachFn func()
	detachFn = func() {
		if !cleaned.CompareAndSwap(false, true) {
			return
		}
		s.detachRuntime.CompareAndSwap(&detachFn, nil)
		unsubTrunc()
		unsubDel()
		s.roles.ClearAll()
		if detachAgent != nil {
			detachAgent()
		}
	}
	s.detachRuntime.Store(&detachFn)
	return detachFn
}

func (s *Service) isSideChatChild(sum session.Summary) bool {
	if !sum.IsChild() {
		return false
	}
	if s.deps.IsSideChatOwner != nil && s.deps.IsSideChatOwner(sum.Owner) {
		return true
	}
	if ledger := s.taskLedger(); ledger != nil {
		if rec, ok := ledger.FindBySession(sum.ID); ok && rec.Origin == delivery.TaskOriginSidechat {
			return true
		}
	}
	return false
}

func (s *Service) runCascadeAsync(op, sid string, isDelete bool, fn func(context.Context) error) {
	// 因为 store 回调可能在主线程或后台触发，所以将含 CallUI 的级联停跑与清队交由受管后台任务执行，避免主线程自锁。
	s.spawnOp(10*time.Second, func(ctx context.Context, r *state.Runtime) {
		logCollabErr(op, sid, fn(ctx))
		r.Dispatch(func() {
			if s.app == nil {
				return
			}
			s.app.PanelSignals().BumpFrame()
			if isDelete {
				s.app.SidebarSignals().BumpSessions()
				s.app.ForgetSessionSignal(sid)
				s.app.BumpViewsRev()
			} else if sig := s.app.SessionSignal(sid); sig != nil {
				sig.BumpMessages()
				sig.BumpRunning()
				sig.BumpQueue()
			}
			s.app.SyncAnyRunning()
			for _, cp := range s.app.DraftPanes() {
				if cp != nil {
					cp.EnsureComposer().ComposerSignals().BumpDraft()
				}
			}
		})
	})
}

// OfferPending 将派生 Offer 推入统一审批队列，先对齐尾流显现再落入 UI，并登记归属以便热停用同步撤回。
func (s *Service) OfferPending(ctx context.Context, req OfferPendingRequest) error {
	if s == nil {
		return fmt.Errorf("%w: collab service unavailable", ErrUnsupported)
	}
	offerID := strings.TrimSpace(req.OfferID)
	sid := strings.TrimSpace(req.SessionID)
	owner := strings.TrimSpace(req.Owner)
	if !isSafeCollabID(offerID) || !isSafeCollabID(sid) {
		return fmt.Errorf("%w: valid offerId and sessionId are required", ErrInvalidArgument)
	}
	if s.IsModuleDisabled(owner) {
		return fmt.Errorf("%w: collab module %q is disabled", ErrPermissionDenied, owner)
	}
	if s.rt != nil && s.rt.HasDispatch() {
		if err := turnhost.WaitForTrailingReplyReveal(ctx, s.app, s.rt.Dispatch, sid); err != nil {
			return err
		}
	}
	// 等待尾流期间模块可能已被热停用，入队前复核避免晚到 Offer 泄漏进审批队列。
	if s.IsModuleDisabled(owner) {
		return fmt.Errorf("%w: collab module %q is disabled", ErrPermissionDenied, owner)
	}

	toolName := cmp.Or(strings.TrimSpace(req.ToolName), defaultOfferToolName)
	title := strings.TrimSpace(req.Title)
	waitingText := strings.TrimSpace(req.WaitingText)
	callID := strings.TrimSpace(req.ToolCallID)
	onDismiss := req.OnDismiss
	if onDismiss == nil && s.deps.OnOfferDismiss != nil {
		cb := s.deps.OnOfferDismiss
		onDismiss = func() { cb(owner, sid, offerID) }
	}

	if err := s.callUISync(ctx, func() {
		if s.app == nil {
			return
		}
		var expiresAt time.Time
		if req.ExpiresAtUnixMs > 0 {
			expiresAt = time.UnixMilli(req.ExpiresAtUnixMs)
		}
		pa := &state.PendingApproval{
			Kind:        statewf.RequestKindOffer,
			WaitingText: waitingText,
			ExpiresAt:   expiresAt,
			Req: agent.ApprovalRequest{
				ID:        offerID,
				CallID:    callID,
				SessionID: sid,
				ToolName:  toolName,
				Title:     title,
				Summary:   title,
			},
			OnDismiss: onDismiss,
		}
		s.app.AgentRuntime.ReplaceApproval(func(cur *state.PendingApproval) bool {
			return cur != nil && cur.Req.ID == offerID
		}, pa)
		s.app.SyncHumanWaitMetrics(sid, s.now())
		s.app.NotifyApprovalDesktop(sid, offerID, locales.NotifyDesktopApprovalTitle(), cmp.Or(title, waitingText))
		s.app.SidebarSignals().BumpSessions()
		if sig := s.app.SessionSignal(sid); sig != nil {
			sig.BumpMeta()
		}
	}); err != nil {
		return err
	}
	s.pendingOffers.Store(offerID, pendingOfferRecord{offerID: offerID, owner: owner, sessionID: sid})
	return nil
}

// OfferResolved 在 Offer 结案、超时或撤回时将其从审批队列移除并清理折叠态与归属跟踪。
func (s *Service) OfferResolved(ctx context.Context, req OfferResolvedRequest) error {
	if s == nil {
		return nil
	}
	oid := strings.TrimSpace(req.OfferID)
	if oid == "" {
		return nil
	}
	if !isSafeCollabID(oid) {
		return fmt.Errorf("%w: invalid offerId", ErrInvalidArgument)
	}
	s.pendingOffers.Delete(oid)
	return s.removePendingApprovalsByIDs(ctx, []string{oid})
}

func (s *Service) removePendingApprovalsByIDs(ctx context.Context, offerIDs []string) error {
	if s == nil || len(offerIDs) == 0 {
		return nil
	}
	idSet := make(map[string]bool, len(offerIDs))
	for _, id := range offerIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			idSet[trimmed] = true
		}
	}
	if len(idSet) == 0 {
		return nil
	}
	return s.callUISync(ctx, func() {
		if s.app == nil {
			return
		}
		affected := map[string]bool{}
		removed := s.app.AgentRuntime.RemoveApprovalsWhere(func(pa *state.PendingApproval) bool {
			if pa != nil && idSet[pa.Req.ID] {
				if pa.Req.SessionID != "" {
					affected[pa.Req.SessionID] = true
				}
				s.app.ClearCollapsedApprovalID(pa.Req.ID)
				return true
			}
			return false
		})
		if removed == 0 {
			return
		}
		now := s.now()
		for sid := range affected {
			s.app.SyncHumanWaitMetrics(sid, now)
			if sig := s.app.SessionSignal(sid); sig != nil {
				sig.BumpMeta()
			}
		}
		s.app.SidebarSignals().BumpSessions()
	})
}

// HotDisableModule 对被热停用的协作模块或插件执行同步全链路收尾：
// 置停用位、收敛活跃任务账本为 stopped、中止运行中子会话、撤下挂起 Offer、清除父队列未出队项并阻断自动唤醒。
func (s *Service) HotDisableModule(ctx context.Context, moduleID string) HotDisableResult {
	id := strings.TrimSpace(moduleID)
	res := HotDisableResult{ModuleID: id}
	if s == nil || id == "" {
		return res
	}
	if ctx == nil {
		ctx = context.Background()
	}
	key := normalizeModuleKey(id)
	s.MarkModuleDisabled(id)

	ownedSessions, parentSessions := s.collectModuleSessions(ctx, id)
	cancelledTaskSet := map[string]bool{}
	if ledger := s.taskLedger(); ledger != nil {
		for _, rec := range ledger.ListAll() {
			if !rec.OwnedBy(id) {
				continue
			}
			if cid := strings.TrimSpace(rec.ChildSessionID); cid != "" {
				ownedSessions[cid] = true
			}
			if pid := strings.TrimSpace(rec.ParentSessionID); pid != "" {
				parentSessions[pid] = true
			}
			if !rec.State.IsActive() {
				continue
			}
			if _, changed := ledger.Cancel(rec.ID, TaskStopModuleDisabled); changed {
				res.CancelledTaskIDs = append(res.CancelledTaskIDs, rec.ID)
				cancelledTaskSet[rec.ID] = true
			}
		}
	}

	ownedIDs := sortedKeys(ownedSessions)
	for _, sid := range ownedIDs {
		if err := s.StopSessionSync(ctx, sid); err != nil {
			logCollabErr("hot disable stop session", sid, err)
		}
		res.StoppedSessionIDs = append(res.StoppedSessionIDs, sid)
	}
	res.WithdrawnOfferIDs = s.withdrawModuleOffers(ctx, key, ownedSessions)
	res.ClearedQueueIDs = s.purgeModuleParentQueues(ctx, key, parentSessions, ownedSessions, cancelledTaskSet)
	res.CancelledWakeSessions = s.blockModuleHubWakes(ownedIDs, parentSessions)
	return res
}

func (s *Service) collectModuleSessions(ctx context.Context, moduleID string) (owned map[string]bool, parents map[string]bool) {
	owned, parents = map[string]bool{}, map[string]bool{}
	key := normalizeModuleKey(moduleID)
	if st := s.store(); st != nil {
		if all, err := st.List(ctx); err == nil {
			for _, sum := range all {
				if normalizeModuleKey(sum.Owner) == key {
					owned[sum.ID] = true
					if pid := strings.TrimSpace(sum.ParentSessionID); pid != "" {
						parents[pid] = true
					}
					continue
				}
				if !sum.IsChild() {
					parents[sum.ID] = true
				}
			}
		}
	}
	if s.app != nil && s.rt != nil {
		_ = s.callUISync(ctx, func() {
			for _, sum := range s.app.Sessions {
				if normalizeModuleKey(sum.Owner) == key {
					owned[sum.ID] = true
					if pid := strings.TrimSpace(sum.ParentSessionID); pid != "" {
						parents[pid] = true
					}
				} else if !sum.IsChild() {
					parents[sum.ID] = true
				}
			}
			for sid := range s.app.Views {
				if !owned[sid] {
					parents[sid] = true
				}
			}
		})
	}
	return owned, parents
}

func (s *Service) withdrawModuleOffers(ctx context.Context, moduleKey string, ownedSessions map[string]bool) []string {
	var offerIDs []string
	s.pendingOffers.Range(func(k, v any) bool {
		rec, ok := v.(pendingOfferRecord)
		if !ok {
			return true
		}
		if normalizeModuleKey(rec.owner) == moduleKey || ownedSessions[rec.sessionID] {
			s.pendingOffers.Delete(k)
			offerIDs = append(offerIDs, rec.offerID)
		}
		return true
	})
	slices.Sort(offerIDs)
	if len(offerIDs) > 0 {
		if err := s.removePendingApprovalsByIDs(ctx, offerIDs); err != nil {
			logCollabErr("hot disable withdraw offers", moduleKey, err)
		}
	}
	return offerIDs
}

func (s *Service) purgeModuleParentQueues(
	ctx context.Context,
	moduleKey string,
	parentSessions map[string]bool,
	ownedSessions map[string]bool,
	cancelledTasks map[string]bool,
) []string {
	st := s.store()
	if st == nil {
		return nil
	}
	var cleared []string
	for _, pid := range sortedKeys(parentSessions) {
		removed, _, err := s.removeMatchingQueueItems(ctx, st, pid, func(it session.QueueItem) bool {
			return queueItemOwnedByModule(it, moduleKey, ownedSessions, cancelledTasks)
		})
		if err != nil {
			logCollabErr("hot disable clear parent queue", pid, err)
		}
		cleared = append(cleared, removed...)
	}
	return cleared
}

func queueItemOwnedByModule(
	it session.QueueItem,
	moduleKey string,
	ownedSessions map[string]bool,
	cancelledTasks map[string]bool,
) bool {
	if normalizeModuleKey(it.FromPlugin) == moduleKey {
		return true
	}
	if it.Delivery != nil && normalizeModuleKey(it.Delivery.FromPlugin) == moduleKey {
		return true
	}
	if cid := strings.TrimSpace(it.ChildID); cid != "" && ownedSessions[cid] {
		return true
	}
	if tid := queueItemTaskID(it); tid != "" && cancelledTasks[tid] {
		return true
	}
	return false
}

func (s *Service) blockModuleHubWakes(ownedIDs []string, parentSessions map[string]bool) []string {
	hub := s.collabHub()
	if hub == nil || len(ownedIDs) == 0 {
		return nil
	}
	parentIDs := sortedKeys(parentSessions)
	for _, sid := range ownedIDs {
		hub.CancelSession(sid, delivery.CancelClosed)
		hub.SetStopped(sid, true)
		for _, pid := range parentIDs {
			hub.InvalidateChild(pid, sid)
		}
		if rep := s.spawnedReports(); rep != nil {
			rep.ForgetSession(sid)
		}
	}
	return ownedIDs
}

// CancelLocalSubagentsOnUI 须在 UI 主线程调用：将父会话下全部本地托管子智能体（排除独立侧聊、派生会话与外部原生）
// 按真实执行态收敛，返回受影响任务数与已立即转终态的任务 ID，供调度器即时释放旧运行态槽位。
func (s *Service) CancelLocalSubagentsOnUI(parentID, reason string, queuedIDs, runningIDs []string) (int, []string) {
	pid := strings.TrimSpace(parentID)
	ledger := s.taskLedger()
	if s == nil || ledger == nil || pid == "" {
		return 0, nil
	}
	targets, terminalIDs, queuedSet := s.collectLocalSubagentCancelTargets(ledger, pid, queuedIDs, runningIDs)
	affected := 0
	for _, rec := range targets {
		stopSession := !(queuedSet[rec.ID] && rec.State == delivery.TaskQueued)
		updated, changed := s.cancelSingleTaskOnUI(ledger, rec, reason, stopSession)
		if !changed {
			continue
		}
		affected++
		if updated.State.IsTerminal() {
			terminalIDs = append(terminalIDs, updated.ID)
		}
	}
	return affected, terminalIDs
}

func (s *Service) collectLocalSubagentCancelTargets(
	ledger *delivery.TaskLedger, pid string, queuedIDs, runningIDs []string,
) (targets []delivery.TaskRecord, terminalIDs []string, queuedSet map[string]bool) {
	seen := make(map[string]bool)
	queuedSet = make(map[string]bool, len(queuedIDs))
	addTarget := func(rec delivery.TaskRecord) {
		if rec.ID == "" || seen[rec.ID] || !rec.State.IsActive() {
			return
		}
		if !collabdata.IsSubagentTaskRecord(rec) || rec.IsProviderNative() || s.isSideChatTaskRecord(rec) {
			return
		}
		seen[rec.ID] = true
		targets = append(targets, rec)
	}
	for _, rec := range ledger.ListForParent(pid) {
		addTarget(rec)
	}
	for _, id := range queuedIDs {
		tid := strings.TrimSpace(id)
		if tid == "" {
			continue
		}
		queuedSet[tid] = true
		if rec, ok := ledger.Get(tid); ok && rec.ParentSessionID == pid {
			addTarget(rec)
		}
	}
	for _, id := range runningIDs {
		tid := strings.TrimSpace(id)
		if tid == "" || seen[tid] {
			continue
		}
		if rec, ok := ledger.Get(tid); !ok || rec.State.IsTerminal() {
			seen[tid] = true
			terminalIDs = append(terminalIDs, tid)
		} else if rec.ParentSessionID == pid {
			addTarget(rec)
		}
	}
	return targets, terminalIDs, queuedSet
}

func sortedKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		if k != "" {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}
