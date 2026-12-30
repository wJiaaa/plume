// browser_locks.go 承载内置浏览器标签页级操作闸门、多 Agent 租约状态更新、
// 会话级锁态摘要汇总与跨句柄锁态增量推送辅助。
package web

import (
	"context"
	"strings"
	"time"

	"plume/internal/app/state/extensions/browserdata"
)

type tabLockSyncItem struct {
	handle BrowserPageHandle
	state  AgentLockState
}

type sessionIDSetter interface {
	SetSessionID(sessionID string)
}

func collectTabLockSync(t *managedTab, reason string) (AgentLockState, *tabLockSyncItem) {
	st := browserdata.ComputeTabLockFromLeases(t.id, t.leases, reason)
	if t == nil || t.handle == nil {
		return st, nil
	}
	sig := browserdata.MakeLockPushSig(st)
	if t.lastPushedLock == sig {
		return st, nil
	}
	t.lastPushedLock = sig
	return st, &tabLockSyncItem{handle: t.handle, state: st}
}

func pushTabLockSyncs(items []tabLockSyncItem) {
	for _, it := range items {
		if sp, ok := it.handle.(AgentLockSyncPage); ok && sp != nil {
			sp.SyncAgentLock(it.state)
		}
	}
}

func hasAnyPoolLease(pool *sessionPool) bool {
	if pool == nil {
		return false
	}
	for _, t := range pool.tabs {
		if len(t.leases) > 0 {
			return true
		}
	}
	return false
}

func refreshSessionLockSummary(st *browserManagerState, poolSID string) {
	pool := st.sessions[poolSID]
	if pool == nil {
		delete(st.agentLocks, poolSID)
		return
	}
	var best AgentLockState
	found := false
	totalAgents := map[string]struct{}{}
	queuedCount := 0
	for _, t := range pool.tabs {
		if len(t.leases) == 0 {
			continue
		}
		for _, ls := range t.leases {
			totalAgents[ls.AgentID] = struct{}{}
			if ls.Phase == LockPhaseQueued {
				queuedCount++
			}
		}
		cand := browserdata.ComputeTabLockFromLeases(t.id, t.leases, "")
		if !found ||
			browserdata.LeasePhaseRank(cand.Phase) < browserdata.LeasePhaseRank(best.Phase) ||
			(browserdata.LeasePhaseRank(cand.Phase) == browserdata.LeasePhaseRank(best.Phase) && cand.UpdatedAt.After(best.UpdatedAt)) {
			best = cand
			found = true
		}
	}
	if !found {
		if prev, ok := st.agentLocks[poolSID]; ok && prev.Locked && prev.TabID == "" {
			return
		}
		delete(st.agentLocks, poolSID)
		return
	}
	best.ActiveCount = len(totalAgents)
	best.QueuedCount = queuedCount
	st.agentLocks[poolSID] = best
}

func clearAllTabLeases(st *browserManagerState, poolSID, reason string) (bool, []tabLockSyncItem) {
	changed := false
	var syncs []tabLockSyncItem
	if prev, ok := st.agentLocks[poolSID]; ok && prev.Locked {
		changed = true
	}
	delete(st.agentLocks, poolSID)
	if pool := st.sessions[poolSID]; pool != nil {
		for _, t := range pool.tabs {
			if len(t.leases) == 0 {
				continue
			}
			clear(t.leases)
			changed = true
			if _, item := collectTabLockSync(t, reason); item != nil {
				syncs = append(syncs, *item)
			}
		}
	}
	return changed, syncs
}

// AcquireTabOp 为指定标签页获取细粒度可取消操作闸门：不同标签页真并行，同标签页有序串行并展示 queued 排队态。
func (m *BrowserManager) AcquireTabOp(
	ctx context.Context, sessionID, tabID string, actor AgentActor,
	actionLabel string, stepIndex, stepTotal int, trackLease bool,
) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	poolSID, normActor := m.ResolveActor(sessionID, actor.ID, actor.Label)
	tid := strings.TrimSpace(tabID)
	if tid == "" {
		return func() {}, nil
	}
	var gate chan struct{}
	if t := findTab(m.loadState().sessions[poolSID], tid); t == nil {
		return nil, ErrTabNotFound
	} else if t.opGate != nil {
		gate = t.opGate
	} else {
		m.mutate(func(next *browserManagerState) bool {
			t2 := findTab(next.sessions[poolSID], tid)
			if t2 == nil {
				gate = nil
				return false
			}
			if t2.opGate == nil {
				t2.opGate = make(chan struct{}, 1)
			}
			gate = t2.opGate
			return true
		})
		if gate == nil {
			return nil, ErrTabNotFound
		}
	}
	acquired := false
	select {
	case gate <- struct{}{}:
		acquired = true
	default:
	}
	if !acquired {
		if trackLease {
			m.upsertTabLease(poolSID, tid, normActor, LockPhaseQueued, actionLabel, stepIndex, stepTotal)
		}
		select {
		case gate <- struct{}{}:
			acquired = true
		case <-ctx.Done():
			if trackLease {
				m.ReleaseTabAgentLock(poolSID, tid, normActor.ID, "cancelled")
			}
			return nil, ctx.Err()
		}
	}
	if trackLease {
		m.upsertTabLease(poolSID, tid, normActor, LockPhaseActing, actionLabel, stepIndex, stepTotal)
	}
	released := false
	return func() {
		if released {
			return
		}
		released = true
		<-gate
	}, nil
}

func (m *BrowserManager) upsertTabLease(
	poolSID, tabID string, actor AgentActor, phase, actionLabel string, stepIndex, stepTotal int,
) AgentLockState {
	now := time.Now()
	var (
		res   AgentLockState
		syncs []tabLockSyncItem
	)
	m.mutate(func(next *browserManagerState) bool {
		res = AgentLockState{}
		syncs = syncs[:0]
		pool := next.sessions[poolSID]
		t := findTab(pool, tabID)
		if t == nil {
			return false
		}
		if t.leases == nil {
			t.leases = map[string]*AgentLease{}
		}
		t.leases[actor.ID] = &AgentLease{
			AgentID: actor.ID, AgentLabel: actor.Label, ColorIndex: actor.ColorIndex,
			Phase: phase, ActionLabel: strings.TrimSpace(actionLabel),
			StepIndex: stepIndex, StepTotal: stepTotal, UpdatedAt: now,
		}
		next.turnActive[poolSID] = true
		touch := m.touchSeq.Add(1)
		pool.lastTouched, t.lastTouched, t.seenAt = touch, touch, now
		st, item := collectTabLockSync(t, "")
		res = st
		if item != nil {
			syncs = append(syncs, *item)
		}
		refreshSessionLockSummary(next, poolSID)
		return true
	})
	pushTabLockSyncs(syncs)
	m.notifyActivity()
	return res
}

// SetTabAgentLock 开启或更新指定 Agent 在指定标签页上的操作锁定状态（仅向该目标标签页增量同步）。
func (m *BrowserManager) SetTabAgentLock(sessionID, tabID string, actor AgentActor, actionLabel string, stepIndex, stepTotal int) AgentLockState {
	poolSID, normActor := m.ResolveActor(sessionID, actor.ID, actor.Label)
	st := m.loadState()
	resolvedTab := strings.TrimSpace(tabID)
	if resolvedTab == "" {
		if pool := st.sessions[poolSID]; pool != nil {
			if mapped := pool.agentTabs[normActor.ID]; mapped != "" && findTab(pool, mapped) != nil {
				resolvedTab = mapped
			} else {
				resolvedTab = pool.agentActiveID
			}
		}
	}
	if resolvedTab == "" {
		if prev, ok := st.agentLocks[poolSID]; ok {
			resolvedTab = prev.TabID
		}
	}
	if pool := st.sessions[poolSID]; pool != nil && resolvedTab != "" && findTab(pool, resolvedTab) != nil {
		return m.upsertTabLease(poolSID, resolvedTab, normActor, LockPhaseActing, actionLabel, stepIndex, stepTotal)
	}
	nextLock := AgentLockState{
		Locked: true, Phase: LockPhaseActing, TabID: resolvedTab,
		AgentID: normActor.ID, AgentLabel: normActor.Label, ColorIndex: normActor.ColorIndex,
		ActionLabel: strings.TrimSpace(actionLabel), StepIndex: stepIndex, StepTotal: stepTotal,
		ActiveCount: 1, UpdatedAt: time.Now(),
	}
	m.mutate(func(next *browserManagerState) bool {
		next.agentLocks[poolSID] = nextLock
		next.turnActive[poolSID] = true
		return true
	})
	m.notifyActivity()
	return nextLock
}

// SetTabAgentThinking 将指定 Agent 在指定标签页上的锁态切换为思考态，不影响同页或其他页的其他 Agent。
func (m *BrowserManager) SetTabAgentThinking(sessionID, tabID string, actor AgentActor) AgentLockState {
	poolSID, normActor := m.ResolveActor(sessionID, actor.ID, actor.Label)
	var (
		res     AgentLockState
		syncs   []tabLockSyncItem
		updated bool
	)
	m.mutate(func(next *browserManagerState) bool {
		res, updated = AgentLockState{}, false
		syncs = syncs[:0]
		pool := next.sessions[poolSID]
		resolvedTab := strings.TrimSpace(tabID)
		if resolvedTab == "" && pool != nil {
			resolvedTab = firstNonEmptyString(pool.agentTabs[normActor.ID], pool.agentActiveID)
		}
		if t := findTab(pool, resolvedTab); t != nil && t.leases != nil {
			if existing := t.leases[normActor.ID]; existing != nil {
				existing.Phase, existing.ActionLabel = LockPhaseThinking, ""
				existing.StepIndex, existing.StepTotal, existing.UpdatedAt = 0, 0, time.Now()
				st, item := collectTabLockSync(t, "")
				res, updated = st, true
				if item != nil {
					syncs = append(syncs, *item)
				}
				refreshSessionLockSummary(next, poolSID)
				return true
			}
		}
		cur, ok := next.agentLocks[poolSID]
		if !ok || !cur.Locked {
			return false
		}
		if resolvedTab == "" {
			resolvedTab = cur.TabID
		}
		res = AgentLockState{
			Locked: true, Phase: LockPhaseThinking, TabID: resolvedTab,
			AgentID: normActor.ID, AgentLabel: normActor.Label, ColorIndex: normActor.ColorIndex,
			ActiveCount: max(1, cur.ActiveCount), UpdatedAt: time.Now(),
		}
		next.agentLocks[poolSID] = res
		updated = true
		return true
	})
	if !updated {
		return AgentLockState{}
	}
	pushTabLockSyncs(syncs)
	m.notifyActivity()
	return res
}

// ReleaseTabAgentLock 仅释放指定 Agent 在指定标签页上的租约；若同页仍有其他 Agent 协作则保持锁定。
func (m *BrowserManager) ReleaseTabAgentLock(sessionID, tabID, agentID, reason string) bool {
	poolSID, normActor := m.ResolveActor(sessionID, agentID, "")
	targetAgent := firstNonEmptyString(agentID, normActor.ID)
	var (
		changed bool
		syncs   []tabLockSyncItem
	)
	m.mutate(func(next *browserManagerState) bool {
		changed = false
		syncs = syncs[:0]
		t := findTab(next.sessions[poolSID], strings.TrimSpace(tabID))
		if t == nil || len(t.leases) == 0 {
			return false
		}
		if _, existed := t.leases[targetAgent]; !existed {
			return false
		}
		delete(t.leases, targetAgent)
		t.seenAt, t.lastTouched = m.now(), m.touchSeq.Add(1)
		if _, item := collectTabLockSync(t, reason); item != nil {
			syncs = append(syncs, *item)
		}
		refreshSessionLockSummary(next, poolSID)
		changed = true
		return true
	})
	if !changed {
		return false
	}
	pushTabLockSyncs(syncs)
	m.notifyActivity()
	return true
}

// ReleaseAgentLockForActor 释放指定 Agent 在工作区内全部标签页上的租约；agentID 为空时释放全部 Agent 锁。
func (m *BrowserManager) ReleaseAgentLockForActor(sessionID, agentID, reason string) bool {
	poolSID, _ := m.ResolveActor(sessionID, agentID, "")
	targetAgent := strings.TrimSpace(agentID)
	var (
		changed bool
		syncs   []tabLockSyncItem
	)
	m.mutate(func(next *browserManagerState) bool {
		changed = false
		syncs = syncs[:0]
		if pool := next.sessions[poolSID]; pool != nil {
			for _, t := range pool.tabs {
				if len(t.leases) == 0 {
					continue
				}
				if targetAgent == "" {
					clear(t.leases)
					changed = true
				} else if _, ok := t.leases[targetAgent]; ok {
					delete(t.leases, targetAgent)
					t.seenAt, t.lastTouched = m.now(), m.touchSeq.Add(1)
					changed = true
				} else {
					continue
				}
				if _, item := collectTabLockSync(t, reason); item != nil {
					syncs = append(syncs, *item)
				}
			}
		}
		if prev, ok := next.agentLocks[poolSID]; ok && prev.Locked {
			if targetAgent == "" || prev.AgentID == targetAgent || prev.TabID == "" {
				delete(next.agentLocks, poolSID)
				changed = true
			}
		}
		refreshSessionLockSummary(next, poolSID)
		return changed
	})
	if !changed {
		return false
	}
	pushTabLockSyncs(syncs)
	m.notifyActivity()
	return true
}

// TabLockState 返回单个标签页的实时聚合锁定态。
func (m *BrowserManager) TabLockState(sessionID, tabID string) AgentLockState {
	t := findTab(m.loadState().sessions[m.resolvePoolSID(sessionID)], strings.TrimSpace(tabID))
	if t == nil || len(t.leases) == 0 {
		return AgentLockState{}
	}
	return browserdata.ComputeTabLockFromLeases(t.id, t.leases, "")
}

// ActiveAgentSessions 返回当前浏览器工作区中所有活跃/排队中的 Agent 列表。
func (m *BrowserManager) ActiveAgentSessions(sessionID string) []ActiveAgentEntry {
	pool := m.loadState().sessions[m.resolvePoolSID(sessionID)]
	if pool == nil {
		return nil
	}
	var out []ActiveAgentEntry
	for _, t := range pool.tabs {
		for _, ls := range browserdata.SnapshotTabLeases(t.leases) {
			out = append(out, ActiveAgentEntry{
				AgentID: ls.AgentID, AgentLabel: ls.AgentLabel, ColorIndex: ls.ColorIndex,
				TabID: t.id, TabTitle: firstNonEmptyString(t.title, t.url), TabURL: t.url,
				Phase: ls.Phase, ActionLabel: ls.ActionLabel,
				StepIndex: ls.StepIndex, StepTotal: ls.StepTotal, UpdatedAt: ls.UpdatedAt,
			})
		}
	}
	browserdata.SortActiveAgentEntries(out)
	return out
}

// MigrateSession 将 fromSID（通常为空串草稿池 "_default"）中的全部网页标签、已加载句柄、工厂、

// AgentLock 返回指定会话工作区当前的聚合 Agent 锁定状态快照。
func (m *BrowserManager) AgentLock(sessionID string) AgentLockState {
	return m.loadState().agentLocks[m.resolvePoolSID(sessionID)]
}

// SetAgentLock 兼容单 Agent 签名，把默认调用会话作为 Actor 写入 Per-Tab 锁态。
func (m *BrowserManager) SetAgentLock(sessionID, tabID, actionLabel string, stepIndex, stepTotal int) AgentLockState {
	return m.SetTabAgentLock(sessionID, tabID, AgentActor{}, actionLabel, stepIndex, stepTotal)
}

// ReleaseAgentLock 幂等解除指定会话工作区中所有 Agent 的操作锁。
func (m *BrowserManager) ReleaseAgentLock(sessionID, reason string) bool {
	return m.ReleaseAgentLockForActor(sessionID, "", reason)
}
