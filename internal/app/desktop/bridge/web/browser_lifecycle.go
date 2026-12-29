// browser_lifecycle.go 实现 BrowserManager 的生命周期回收、移窗 MountSeq 失效、租约撤销、
// 零互斥锁多 Agent 并发操作闸门与 Per-Tab 租约同步以及草稿会话原子过继。
package web

import (
	"strings"
	"time"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/core/workspace"
)

func (m *BrowserManager) revokeLease(lease webpage.Lease) {
	_ = m.revokeMatching(func(target webpage.Lease) bool { return target == lease })
}

func (m *BrowserManager) revokePluginBefore(pluginID string, maxInstanceGen uint64) []webpage.Lease {
	if pluginID == "" {
		return nil
	}
	return m.revokeMatching(func(target webpage.Lease) bool {
		return target.PluginID == pluginID && target.InstanceGen <= maxInstanceGen
	})
}

func (m *BrowserManager) revokeMatching(match func(webpage.Lease) bool) []webpage.Lease {
	var toClose []BrowserPageHandle
	var syncs []tabLockSyncItem
	var detachedLeases []webpage.Lease
	m.mutate(func(next *browserManagerState) bool {
		toClose, syncs, detachedLeases = toClose[:0], syncs[:0], detachedLeases[:0]
		changed := false
		for sid, pool := range next.sessions {
			kept := pool.tabs[:0]
			removedAny := false
			for _, t := range pool.tabs {
				if match(t.lease) {
					removedAny = true
					if t.lease.InstanceGen > 0 {
						detachedLeases = append(detachedLeases, t.lease)
					}
					t.gen++
					if len(t.leases) > 0 {
						clear(t.leases)
						if _, it := collectTabLockSync(t, "lease_revoked"); it != nil {
							syncs = append(syncs, *it)
						}
					}
					if t.handle != nil {
						toClose = append(toClose, t.handle)
						t.handle, t.loaded = nil, false
					}
					continue
				}
				kept = append(kept, t)
			}
			if !removedAny {
				continue
			}
			changed = true
			pool.tabs = kept
			if findTab(pool, pool.userActiveID) == nil {
				pool.userActiveID = fallbackTabID(pool.tabs, 0)
			}
			pool.reconcileAllSurfaceActives()
			if findTab(pool, pool.agentActiveID) == nil {
				pool.agentActiveID = fallbackTabID(pool.tabs, 0)
			}
			if len(pool.tabs) == 0 {
				_, extra := clearAllTabLeases(next, sid, "lease_revoked")
				syncs = append(syncs, extra...)
				delete(next.sessions, sid)
			} else {
				refreshSessionLockSummary(next, sid)
			}
		}
		return changed
	})
	pushTabLockSyncs(syncs)
	closeBrowserHandles(toClose)
	if len(toClose) > 0 || len(syncs) > 0 {
		m.notifyChange()
	}
	return detachedLeases
}

// OnTurnFinished 在轮次结束后仅释放对应会话/子 Agent 自身租约（绝不误伤同池其他并发 Agent），
// 仅当整个池无任何活跃租约时才解除轮次保活并执行 LRU 回收。
func (m *BrowserManager) OnTurnFinished(sessionID string) {
	rawSID := webpage.NormalizeSessionID(sessionID)
	poolSID, actor := m.ResolveActor(sessionID, "", "")
	isChild := poolSID != rawSID
	var (
		wasLocked bool
		syncs     []tabLockSyncItem
		toClose   []evictedTabHandle
		nextDue   time.Time
	)
	now := m.now()
	m.mutate(func(next *browserManagerState) bool {
		wasLocked = false
		syncs = syncs[:0]
		toClose, nextDue = nil, time.Time{}
		if pool := next.sessions[poolSID]; pool != nil {
			for _, t := range pool.tabs {
				if t.leases == nil {
					continue
				}
				if _, ok := t.leases[actor.ID]; ok {
					delete(t.leases, actor.ID)
					t.seenAt, t.lastTouched = now, m.touchSeq.Add(1)
					wasLocked = true
					if _, item := collectTabLockSync(t, "turn_finished"); item != nil {
						syncs = append(syncs, *item)
					}
				}
			}
		}
		if prev, ok := next.agentLocks[poolSID]; ok && prev.Locked {
			if prev.AgentID == actor.ID || (!isChild && (prev.AgentID == "" || prev.TabID == "")) {
				delete(next.agentLocks, poolSID)
				wasLocked = true
			}
		}
		refreshSessionLockSummary(next, poolSID)
		if !hasAnyPoolLease(next.sessions[poolSID]) {
			if next.turnActive[poolSID] {
				touchPoolLoadedTabsLocked(next.sessions[poolSID], now)
			}
			delete(next.turnActive, poolSID)
		}
		toClose, nextDue = m.evictExcessTabsLocked(next, now, "", "")
		return true
	})
	pushTabLockSyncs(syncs)
	m.finalizeEvictedTabs(toClose)
	m.scheduleSleepTimer(nextDue)
	if len(toClose) == 0 && wasLocked {
		m.notifyActivity()
	}
}

// OnSessionDeleted 在会话删除时关闭并清理该会话的全部标签页（子会话删除仅释放其自身租约，不误删父池标签）。
func (m *BrowserManager) OnSessionDeleted(sessionID string) {
	rawSID := webpage.NormalizeSessionID(sessionID)
	poolSID, actor := m.ResolveActor(sessionID, "", "")
	if poolSID != rawSID {
		m.ReleaseAgentLockForActor(sessionID, actor.ID, "session_deleted")
		m.mutate(func(next *browserManagerState) bool {
			if pool := next.sessions[poolSID]; pool != nil && pool.agentTabs != nil {
				if _, exists := pool.agentTabs[actor.ID]; exists {
					delete(pool.agentTabs, actor.ID)
					return true
				}
			}
			return false
		})
		return
	}
	sid := poolSID
	var toClose []BrowserPageHandle
	m.mutate(func(next *browserManagerState) bool {
		toClose = toClose[:0]
		delete(next.turnActive, sid)
		delete(next.agentLocks, sid)
		delete(next.approvedOrigins, sid)
		delete(next.approvedFiles, sid)
		pool := next.sessions[sid]
		delete(next.sessions, sid)
		if pool != nil {
			for _, t := range pool.tabs {
				t.gen++
				clear(t.leases)
				if t.handle != nil {
					toClose = append(toClose, t.handle)
				}
			}
		}
		return true
	})
	if m.svc != nil {
		m.svc.RevokeLocalHTMLBySession(sid)
	}
	closeBrowserHandles(toClose)
	m.rescheduleSleepTimerFromState()
	m.persistTabsAsync()
	m.notifyChange()
}

// CloseAll 关闭全部会话的 WebView 句柄并清空状态。
func (m *BrowserManager) CloseAll() {
	m.closed.Store(true)
	m.cancelSleepTimer()
	var toClose []BrowserPageHandle
	m.mutate(func(next *browserManagerState) bool {
		toClose = toClose[:0]
		next.epoch++
		for _, pool := range next.sessions {
			for _, t := range pool.tabs {
				t.gen++
				if t.handle != nil {
					toClose = append(toClose, t.handle)
				}
			}
		}
		next.sessions = map[string]*sessionPool{}
		next.turnActive = map[string]bool{}
		next.agentLocks = map[string]AgentLockState{}
		next.approvedOrigins = map[string]map[string]struct{}{}
		next.approvedFiles = map[string]map[string]struct{}{}
		return true
	})
	if m.svc != nil {
		m.svc.RevokeAllLocalHTML()
	}
	closeBrowserHandles(toClose)
}

// plume-local 令牌与会话级白名单原子过继给新正式会话 toSID，不销毁或重建任何 WebView 句柄。
func (m *BrowserManager) MigrateSession(fromSID, toSID string) bool {
	fromTrim, toTrim := strings.TrimSpace(fromSID), strings.TrimSpace(toSID)
	fromID, toID := webpage.NormalizeSessionID(fromTrim), webpage.NormalizeSessionID(toTrim)
	if fromID == toID || toTrim == "" {
		return false
	}
	var (
		changed bool
		handles []BrowserPageHandle
	)
	m.mutate(func(next *browserManagerState) bool {
		changed, handles = false, handles[:0]
		if fromPool := next.sessions[fromID]; fromPool != nil {
			changed = len(fromPool.tabs) > 0
			handles = mergeMigratedPool(next, fromPool, toID, m.touchSeq.Add(1))
			delete(next.sessions, fromID)
		}
		if mergeStringSetMap(next.approvedOrigins, fromID, toID) {
			changed = true
		}
		if mergeStringSetMap(next.approvedFiles, fromID, toID) {
			changed = true
		}
		if next.turnActive[fromID] {
			next.turnActive[toID] = true
			delete(next.turnActive, fromID)
			changed = true
		}
		if lk, ok := next.agentLocks[fromID]; ok {
			if _, exists := next.agentLocks[toID]; !exists {
				next.agentLocks[toID] = lk
			}
			delete(next.agentLocks, fromID)
			changed = true
		}
		return changed
	})
	for _, h := range handles {
		if setter, ok := h.(sessionIDSetter); ok {
			setter.SetSessionID(toID)
		}
	}
	if m.svc != nil {
		m.svc.MigrateLocalHTMLTokens(fromTrim, toID)
		if fromID != fromTrim {
			m.svc.MigrateLocalHTMLTokens(fromID, toID)
		}
		if m.svc.ownedDriver != nil {
			m.svc.ownedDriver.MigrateSessionFactory(fromTrim, toID)
			if fromID != fromTrim {
				m.svc.ownedDriver.MigrateSessionFactory(fromID, toID)
			}
		}
	}
	if changed {
		m.persistTabsAsync()
		m.notifyChange()
	}
	return changed
}

func mergeMigratedPool(next *browserManagerState, fromPool *sessionPool, toID string, touch int64) []BrowserPageHandle {
	// 源请求只会向旧会话提交并关闭自己的通道，迁入的标签必须能立即重新建页。
	for _, t := range fromPool.tabs {
		if t.creating {
			t.gen++
			t.creating, t.createDone = false, nil
		}
	}
	var handles []BrowserPageHandle
	if toPool := next.sessions[toID]; toPool == nil {
		fromPool.sessionID, fromPool.lastTouched, fromPool.restoredOnly = toID, touch, false
		for _, t := range fromPool.tabs {
			t.sessionID = toID
			if t.handle != nil {
				handles = append(handles, t.handle)
			}
		}
		next.sessions[toID] = fromPool
		return handles
	}
	toPool := next.sessions[toID]
	toPool.lastTouched = touch
	toPool.restoredOnly = false
	existingIDs := make(map[string]struct{}, len(toPool.tabs))
	for _, t := range toPool.tabs {
		existingIDs[t.id] = struct{}{}
		// 目标池在途建页按已有标签代际重试，其他会话继续提交。
		if t.creating {
			t.gen++
		}
	}
	for _, t := range fromPool.tabs {
		if _, dup := existingIDs[t.id]; dup || len(toPool.tabs) >= MaxTabsPerSession {
			continue
		}
		t.sessionID = toID
		toPool.tabs = append(toPool.tabs, t)
		existingIDs[t.id] = struct{}{}
		if t.handle != nil {
			handles = append(handles, t.handle)
		}
	}
	if toPool.userActiveID == "" {
		toPool.userActiveID = fromPool.userActiveID
	}
	if toPool.agentActiveID == "" {
		toPool.agentActiveID = fromPool.agentActiveID
	}
	for agID, tid := range fromPool.agentTabs {
		if _, exists := toPool.agentTabs[agID]; !exists {
			toPool.agentTabs[agID] = tid
		}
	}
	mergePoolSurfaceMaps(toPool, fromPool)
	return handles
}

// UnloadSessionHandles 关闭并卸载指定会话的全部已加载标签页句柄（移窗或工厂切换时调用）。
func (m *BrowserManager) UnloadSessionHandles(sessionID string) int {
	sid := m.resolvePoolSID(sessionID)
	var toClose []BrowserPageHandle
	m.mutate(func(next *browserManagerState) bool {
		toClose = toClose[:0]
		pool := next.sessions[sid]
		if pool == nil {
			return false
		}
		for _, t := range pool.tabs {
			t.gen++
			t.lastPushedLock = browserdata.LockPushSig{}
			if t.handle != nil {
				toClose = append(toClose, t.handle)
				t.handle, t.loaded = nil, false
			}
		}
		return true
	})
	closeBrowserHandles(toClose)
	if len(toClose) > 0 {
		m.notifyChange()
	}
	return len(toClose)
}

// PruneSessions 仅清除启动恢复的休眠池中不属于 keepSessionIDs 的已删会话并同步回写 tabs.json，
// 绝不误删启动后在异步窗口内新创建的正式会话标签池。
func (m *BrowserManager) PruneSessions(keepSessionIDs map[string]bool) int {
	if m == nil {
		return 0
	}
	var (
		pruned  int
		toClose []BrowserPageHandle
	)
	m.mutate(func(next *browserManagerState) bool {
		pruned = 0
		toClose = toClose[:0]
		for sid, pool := range next.sessions {
			if sid == "" || sid == "_default" || keepSessionIDs[sid] || pool == nil || !pool.restoredOnly {
				continue
			}
			delete(next.sessions, sid)
			delete(next.turnActive, sid)
			delete(next.agentLocks, sid)
			delete(next.approvedOrigins, sid)
			delete(next.approvedFiles, sid)
			for _, t := range pool.tabs {
				t.gen++
				if t.handle != nil {
					toClose = append(toClose, t.handle)
				}
			}
			pruned++
		}
		return pruned > 0
	})
	closeBrowserHandles(toClose)
	if pruned > 0 {
		m.persistTabsAsync()
		m.notifyChange()
	}
	return pruned
}

// ApproveOrigin 将已审批的 http/https 站点 origin 记入指定会话工作区白名单。
func (m *BrowserManager) ApproveOrigin(sessionID, rawURL string) {
	_, origin, _, ok := webpage.NormalizeOrigin(rawURL)
	if !ok {
		return
	}
	sid := m.resolvePoolSID(sessionID)
	m.mutate(func(next *browserManagerState) bool {
		if next.approvedOrigins[sid] == nil {
			next.approvedOrigins[sid] = map[string]struct{}{}
		}
		next.approvedOrigins[sid][origin] = struct{}{}
		return true
	})
}

// IsOriginApproved 判断给定 URL 或 origin 是否位于指定会话工作区的已获批站点集合（兼容规范镜像站）。
func (m *BrowserManager) IsOriginApproved(sessionID, rawURL string) bool {
	_, origin, _, ok := webpage.NormalizeOrigin(rawURL)
	if !ok {
		return false
	}
	set := m.loadState().approvedOrigins[m.resolvePoolSID(sessionID)]
	if _, allowed := set[origin]; allowed {
		return true
	}
	for approved := range set {
		if webpage.IsCanonicalMirrorOrigin(approved, origin) {
			return true
		}
	}
	return false
}

// ApproveFile 将已审批的本地单 .html 规范路径记入指定会话工作区白名单。
func (m *BrowserManager) ApproveFile(sessionID, localPath string) {
	canon := workspace.CanonicalizePath(localPath)
	if canon == "" {
		return
	}
	sid := m.resolvePoolSID(sessionID)
	m.mutate(func(next *browserManagerState) bool {
		if next.approvedFiles[sid] == nil {
			next.approvedFiles[sid] = map[string]struct{}{}
		}
		next.approvedFiles[sid][canon] = struct{}{}
		return true
	})
}

// IsFileApproved 判断本地文件路径是否已位于指定会话工作区获批集合中。
func (m *BrowserManager) IsFileApproved(sessionID, localPath string) bool {
	canon := workspace.CanonicalizePath(localPath)
	if canon == "" {
		return false
	}
	_, ok := m.loadState().approvedFiles[m.resolvePoolSID(sessionID)][canon]
	return ok
}

// CheckPageApproved 统一复核当前页面是否处于会话获批集合并返回规范页面标识；
// 对 about:blank / about:srcdoc / 空地址等未提交空白页（且无本地 HTML 路径）返回 ("", false)，绝不将其视为可审批站点。
func (m *BrowserManager) CheckPageApproved(sessionID, curURL, infoLocalPath string) (string, bool) {
	trimmed := strings.TrimSpace(curURL)
	if _, origin, _, isHTTP := webpage.NormalizeOrigin(trimmed); isHTTP {
		return origin, m.IsOriginApproved(sessionID, origin)
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "file://") {
		if extracted, ok := webpage.ExtractFileURLPath(trimmed); ok {
			canon := workspace.CanonicalizePath(extracted)
			return canon, canon != "" && m.IsFileApproved(sessionID, canon)
		}
		return trimmed, false
	}
	if strings.TrimSpace(infoLocalPath) != "" && (webpage.IsBlankOrUncommittedURL(trimmed) || strings.HasPrefix(lower, webpage.LocalScheme+"://")) {
		canon := workspace.CanonicalizePath(infoLocalPath)
		return canon, canon != "" && m.IsFileApproved(sessionID, canon)
	}
	if webpage.IsBlankOrUncommittedURL(trimmed) {
		return "", false
	}
	return trimmed, false
}
