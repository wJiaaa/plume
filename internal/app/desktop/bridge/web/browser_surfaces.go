// browser_surfaces.go 实现多浏览器窗口/多面板实例按 surfaceID 与持久化 windowKey 的标签隔离查询、
// 归属绑定、单窗关闭、单页跨窗迁移（MoveTabToSurface）、按窗静音与可见性保护（零互斥锁 CAS）。
package web

import (
	"maps"
	"strings"
	"time"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/extensions/browserdata"
)

type surfaceRebindPage interface {
	rebindSurface(surfaceID string, mountSeq uint64)
}

type tabSurfaceRebind struct {
	tabID    string
	handle   surfaceRebindPage
	mountSeq uint64
}

func makeTabSurfaceRebind(t *managedTab, mountSeq uint64) tabSurfaceRebind {
	item := tabSurfaceRebind{tabID: t.id, mountSeq: mountSeq}
	if rp, ok := t.handle.(surfaceRebindPage); ok && rp != nil {
		item.handle = rp
	}
	return item
}

func (m *BrowserManager) applyTabSurfaceRebinds(sid, surf string, items []tabSurfaceRebind) {
	if m == nil || surf == "" || len(items) == 0 {
		return
	}
	for _, item := range items {
		if item.tabID == "" {
			continue
		}
		if m.svc != nil {
			m.svc.RebindLocalHTMLSurface(sid, item.tabID, surf, item.mountSeq)
		}
		if item.handle != nil {
			item.handle.rebindSurface(surf, item.mountSeq)
		}
	}
}

func clonePoolSurfaceMaps(dst, src *sessionPool) {
	dst.surfaceActiveID = maps.Clone(src.surfaceActiveID)
	dst.surfaceWindowKeys = maps.Clone(src.surfaceWindowKeys)
	dst.visibleSurfaces = maps.Clone(src.visibleSurfaces)
}

func mergePoolSurfaceMaps(dst, src *sessionPool) {
	if dst == nil || src == nil {
		return
	}
	for k, v := range src.surfaceActiveID {
		if dst.surfaceActiveID == nil {
			dst.surfaceActiveID = map[string]string{}
		}
		if _, exists := dst.surfaceActiveID[k]; !exists {
			dst.surfaceActiveID[k] = v
		}
	}
	for k, v := range src.surfaceWindowKeys {
		if dst.surfaceWindowKeys == nil {
			dst.surfaceWindowKeys = map[string]string{}
		}
		if _, exists := dst.surfaceWindowKeys[k]; !exists {
			dst.surfaceWindowKeys[k] = v
		}
	}
	for k, v := range src.visibleSurfaces {
		if !v {
			continue
		}
		if dst.visibleSurfaces == nil {
			dst.visibleSurfaces = map[string]bool{}
		}
		dst.visibleSurfaces[k] = true
	}
}

func (p *sessionPool) setSurfaceActive(surfaceID, tabID string) {
	surf := strings.TrimSpace(surfaceID)
	if p == nil || surf == "" {
		return
	}
	if tabID == "" {
		delete(p.surfaceActiveID, surf)
		return
	}
	if p.surfaceActiveID == nil {
		p.surfaceActiveID = map[string]string{}
	}
	p.surfaceActiveID[surf] = tabID
}

func (p *sessionPool) activeIDForSurface(surfaceID string) string {
	surf := strings.TrimSpace(surfaceID)
	if p == nil || len(p.tabs) == 0 {
		return ""
	}
	if surf == "" {
		return p.userActiveID
	}
	if aid := p.surfaceActiveID[surf]; aid != "" {
		if t := findTab(p, aid); t != nil && t.surfaceID == surf {
			return aid
		}
	}
	if p.userActiveID != "" {
		if t := findTab(p, p.userActiveID); t != nil && t.surfaceID == surf {
			return p.userActiveID
		}
	}
	for _, t := range p.tabs {
		if t.surfaceID == surf {
			return t.id
		}
	}
	return ""
}

func (p *sessionPool) reconcileSurfaceActive(surfaceID string) {
	surf := strings.TrimSpace(surfaceID)
	if p == nil || surf == "" {
		return
	}
	if aid := p.surfaceActiveID[surf]; aid != "" {
		if t := findTab(p, aid); t != nil && t.surfaceID == surf {
			return
		}
	}
	if p.userActiveID != "" {
		if t := findTab(p, p.userActiveID); t != nil && t.surfaceID == surf {
			p.setSurfaceActive(surf, t.id)
			return
		}
	}
	for _, t := range p.tabs {
		if t.surfaceID == surf {
			p.setSurfaceActive(surf, t.id)
			return
		}
	}
	delete(p.surfaceActiveID, surf)
}

func (p *sessionPool) reconcileAllSurfaceActives() {
	if p == nil || len(p.surfaceActiveID) == 0 {
		return
	}
	for surf := range p.surfaceActiveID {
		p.reconcileSurfaceActive(surf)
	}
}

// ListTabsForSurface 返回归属指定浏览器窗口表面 surfaceID 的标签页快照；surfaceID 为空时返回整个会话池。
func (m *BrowserManager) ListTabsForSurface(sessionID, surfaceID string) []TabInfo {
	surf := strings.TrimSpace(surfaceID)
	if surf == "" {
		return m.ListTabs(sessionID)
	}
	pool := m.loadState().sessions[m.resolvePoolSID(sessionID)]
	if pool == nil || len(pool.tabs) == 0 {
		return nil
	}
	out := make([]TabInfo, 0, len(pool.tabs))
	for _, t := range pool.tabs {
		if t.surfaceID != surf {
			continue
		}
		info, h := tabToInfoForSurface(pool, t, surf)
		hydrateTabInfoFromHandle(&info, h)
		out = append(out, info)
	}
	return out
}

// TryResolveHandleForSurface 在指定窗口表面内非阻塞解析活跃或指定标签页句柄，专供多窗口 UI 帧读取。
func (m *BrowserManager) TryResolveHandleForSurface(sessionID, surfaceID, tabID string) (TabInfo, BrowserPageHandle, bool, bool) {
	surf := strings.TrimSpace(surfaceID)
	if surf == "" {
		return m.TryResolveHandle(sessionID, tabID)
	}
	pool := m.loadState().sessions[m.resolvePoolSID(sessionID)]
	if pool == nil || len(pool.tabs) == 0 {
		return TabInfo{}, nil, false, false
	}
	targetID := strings.TrimSpace(tabID)
	if targetID == "" {
		targetID = pool.activeIDForSurface(surf)
	}
	var t *managedTab
	if targetID != "" {
		if cand := findTab(pool, targetID); cand != nil && cand.surfaceID == surf {
			t = cand
		}
	}
	if t == nil {
		for i := len(pool.tabs) - 1; i >= 0; i-- {
			if pool.tabs[i].surfaceID == surf {
				t = pool.tabs[i]
				break
			}
		}
	}
	if t == nil {
		return TabInfo{}, nil, false, false
	}
	info, h := tabToInfoForSurface(pool, t, surf)
	needsReload := h == nil && !t.creating
	hydrateTabInfoFromHandle(&info, h)
	return info, h, needsReload, true
}

// BindSurfaceWindowKey 登记运行期窗口表面 surfaceID 与持久化面板键 windowKey 的映射，
// 并按 windowKey 重绑启动恢复的休眠标签；adoptUnassigned 为真时一并收编尚未分配具体窗口的无主标签。
// detachHandles 为真（如弹出副窗收编原主窗标签）时同时安全销毁旧窗句柄并撤销本地令牌，由目标窗按自身工厂重建。
func (m *BrowserManager) BindSurfaceWindowKey(sessionID, surfaceID, windowKey string, adoptUnassigned, detachHandles bool) bool {
	if m == nil {
		return false
	}
	surf := strings.TrimSpace(surfaceID)
	wkey := strings.TrimSpace(windowKey)
	if surf == "" {
		return false
	}
	sid := m.resolvePoolSID(sessionID)
	rebound := false
	var (
		toClose   []BrowserPageHandle
		toRebind  []tabSurfaceRebind
		revokeIDs []string
	)
	m.mutate(func(next *browserManagerState) bool {
		rebound = false
		toClose, toRebind, revokeIDs = toClose[:0], toRebind[:0], revokeIDs[:0]
		pool := ensurePool(next, sid)
		changed := false
		if wkey != "" {
			if pool.surfaceWindowKeys == nil {
				pool.surfaceWindowKeys = map[string]string{}
			}
			if pool.surfaceWindowKeys[surf] != wkey {
				pool.surfaceWindowKeys[surf] = wkey
				changed = true
			}
		}
		rebindTab := func(t *managedTab) {
			oldSurf := t.surfaceID
			t.surfaceID = surf
			if t.lease.Valid() && m.svc != nil {
				if curSeq := m.svc.CurrentSurfaceMountSeq(t.lease, surf); curSeq > 0 {
					t.mountSeq = curSeq
				}
			}
			if detachHandles && t.handle != nil {
				t.gen++
				toClose = append(toClose, t.handle)
				t.handle, t.loaded = nil, false
				revokeIDs = append(revokeIDs, t.id)
			} else if oldSurf != surf {
				toRebind = append(toRebind, makeTabSurfaceRebind(t, t.mountSeq))
			}
			rebound = true
			changed = true
		}
		for _, t := range pool.tabs {
			if wkey != "" && t.windowKey == wkey && t.surfaceID != surf {
				rebindTab(t)
				continue
			}
			if adoptUnassigned && isUnassignedBrowserSurface(t.surfaceID) && (t.windowKey == "" || (wkey != "" && t.windowKey == wkey)) {
				if wkey != "" && t.windowKey == "" {
					t.windowKey = wkey
				}
				rebindTab(t)
			}
		}
		if rebound {
			pool.reconcileSurfaceActive(surf)
		}
		return changed
	})
	if m.svc != nil {
		for _, id := range revokeIDs {
			m.svc.RevokeLocalHTMLByTab(sid, id)
		}
	}
	m.applyTabSurfaceRebinds(sid, surf, toRebind)
	closeBrowserHandles(toClose)
	if rebound {
		m.notifyChange()
	}
	return rebound
}

func collectVisibleTabsLocked(st *browserManagerState) map[browserdata.SleepTabKey]struct{} {
	visible := map[browserdata.SleepTabKey]struct{}{}
	for sid, pool := range st.sessions {
		for surf, vis := range pool.visibleSurfaces {
			if !vis {
				continue
			}
			if actID := pool.activeIDForSurface(surf); actID != "" {
				visible[browserdata.SleepTabKey{SessionID: sid, TabID: actID}] = struct{}{}
			}
		}
	}
	return visible
}

// SetSurfaceVisible 记录指定浏览器窗口表面是否处于可见挂载态，
// 防止屏幕可见面板与独立弹出窗被休眠或跨会话 LRU 误回收，并在退场时同步执行空闲休眠与定时排程。
func (m *BrowserManager) SetSurfaceVisible(sessionID, surfaceID string, visible bool) {
	if m == nil {
		return
	}
	surf := strings.TrimSpace(surfaceID)
	if surf == "" {
		return
	}
	sid := m.resolvePoolSID(sessionID)
	now := m.now()
	var (
		evicted []evictedTabHandle
		nextDue time.Time
	)
	m.mutate(func(next *browserManagerState) bool {
		var changed bool
		evicted, nextDue, changed = m.applySurfaceVisibilityLocked(next, sid, surf, visible, now)
		return changed
	})
	m.finalizeEvictedTabs(evicted)
	m.scheduleSleepTimer(nextDue)
}

// CloseSurfaceTabs 关闭并销毁归属指定浏览器窗口表面 surfaceID 的全部标签页，绝不影响同会话其他窗口。
func (m *BrowserManager) CloseSurfaceTabs(sessionID, surfaceID string) int {
	if m == nil {
		return 0
	}
	surf := strings.TrimSpace(surfaceID)
	if surf == "" {
		return 0
	}
	sid := m.resolvePoolSID(sessionID)
	var (
		closedIDs []string
		handles   []BrowserPageHandle
		syncs     []tabLockSyncItem
	)
	m.mutate(func(next *browserManagerState) bool {
		closedIDs, handles, syncs = closedIDs[:0], handles[:0], syncs[:0]
		pool := next.sessions[sid]
		if pool == nil {
			return false
		}
		hadMeta := false
		if _, ok := pool.surfaceActiveID[surf]; ok {
			delete(pool.surfaceActiveID, surf)
			hadMeta = true
		}
		if _, ok := pool.surfaceWindowKeys[surf]; ok {
			delete(pool.surfaceWindowKeys, surf)
			hadMeta = true
		}
		if _, ok := pool.visibleSurfaces[surf]; ok {
			delete(pool.visibleSurfaces, surf)
			hadMeta = true
		}
		kept := pool.tabs[:0]
		for _, t := range pool.tabs {
			if t.surfaceID == surf {
				closedIDs = append(closedIDs, t.id)
				t.gen++
				if t.handle != nil {
					handles = append(handles, t.handle)
				}
				if len(t.leases) > 0 {
					clear(t.leases)
					if _, item := collectTabLockSync(t, "surface_closed"); item != nil {
						syncs = append(syncs, *item)
					}
				}
				continue
			}
			kept = append(kept, t)
		}
		if len(closedIDs) == 0 {
			return hadMeta
		}
		pool.tabs = kept
		closedSet := make(map[string]struct{}, len(closedIDs))
		for _, id := range closedIDs {
			closedSet[id] = struct{}{}
		}
		fallback := fallbackTabID(pool.tabs, 0)
		if _, gone := closedSet[pool.userActiveID]; gone {
			pool.userActiveID = fallback
		}
		if _, gone := closedSet[pool.agentActiveID]; gone {
			pool.agentActiveID = fallback
		}
		for aid, mapped := range pool.agentTabs {
			if _, gone := closedSet[mapped]; gone {
				if fallback != "" {
					pool.agentTabs[aid] = fallback
				} else {
					delete(pool.agentTabs, aid)
				}
			}
		}
		if prev, ok := next.agentLocks[sid]; ok && prev.Locked {
			if _, gone := closedSet[prev.TabID]; gone || len(pool.tabs) == 0 {
				delete(next.agentLocks, sid)
			}
		}
		refreshSessionLockSummary(next, sid)
		if !hasAnyPoolLease(pool) {
			delete(next.turnActive, sid)
		}
		return true
	})
	if m.svc != nil {
		for _, id := range closedIDs {
			m.svc.RevokeLocalHTMLByTab(sid, id)
		}
	}
	pushTabLockSyncs(syncs)
	closeBrowserHandles(handles)
	m.rescheduleSleepTimerFromState()
	if len(closedIDs) > 0 {
		m.persistTabsAsync()
		m.notifyChange()
	}
	return len(closedIDs)
}

// ReleaseSurfaceOwnership 在关闭会话最后一个浏览器窗口但保留休眠标签时，清除该失效表面与旧 windowKey 的绑定，
// 使下次重新打开浏览器面板时新窗口可通过 adoptUnassigned 重新认领历史休眠标签，避免沦为孤儿标签。
func (m *BrowserManager) ReleaseSurfaceOwnership(sessionID, surfaceID string) {
	if m == nil {
		return
	}
	surf := strings.TrimSpace(surfaceID)
	if surf == "" {
		return
	}
	sid := m.resolvePoolSID(sessionID)
	changed := false
	m.mutate(func(next *browserManagerState) bool {
		changed = false
		pool := next.sessions[sid]
		if pool == nil {
			return false
		}
		if _, ok := pool.surfaceActiveID[surf]; ok {
			delete(pool.surfaceActiveID, surf)
			changed = true
		}
		if _, ok := pool.surfaceWindowKeys[surf]; ok {
			delete(pool.surfaceWindowKeys, surf)
			changed = true
		}
		if _, ok := pool.visibleSurfaces[surf]; ok {
			delete(pool.visibleSurfaces, surf)
			changed = true
		}
		for _, t := range pool.tabs {
			if t.surfaceID == surf {
				t.surfaceID = ""
				t.windowKey = ""
				changed = true
			}
		}
		return changed
	})
	if changed {
		m.persistTabsAsync()
		m.notifyChange()
	}
}

// MoveTabToSurface 将单个网页标签迁移至目标浏览器窗口表面 (newSurfaceID, newWindowKey)，
// 安全卸载旧窗 WebView 句柄并重绑新表面 MountSeq，供新独立弹出窗按自身工厂懒唤醒，不干扰原窗其余标签。
func (m *BrowserManager) MoveTabToSurface(
	sessionID, tabID string,
	lease webpage.Lease,
	newSurfaceID, newWindowKey string,
) (TabInfo, error) {
	if m == nil {
		return TabInfo{}, ErrTabNotFound
	}
	surf := strings.TrimSpace(newSurfaceID)
	wkey := strings.TrimSpace(newWindowKey)
	tid := strings.TrimSpace(tabID)
	if surf == "" || tid == "" {
		return TabInfo{}, ErrTabNotFound
	}
	sid := m.resolvePoolSID(sessionID)
	normLease := lease.Normalize()
	var mountSeq uint64
	if normLease.Valid() && m.svc != nil {
		mountSeq = m.svc.EnsureSurfaceMountSeq(normLease, surf, true)
		if mountSeq == 0 {
			return TabInfo{}, webpage.ErrLeaseRevoked
		}
	}
	if m.svc != nil {
		m.svc.RevokeLocalHTMLByTab(sid, tid)
	}
	var (
		oldHandle BrowserPageHandle
		info      TabInfo
		found     bool
	)
	m.mutate(func(next *browserManagerState) bool {
		oldHandle, info, found = nil, TabInfo{}, false
		pool := next.sessions[sid]
		t := findTab(pool, tid)
		if t == nil {
			return false
		}
		found = true
		oldSurf := t.surfaceID
		t.gen++
		if t.handle != nil {
			oldHandle = t.handle
			t.handle = nil
			t.loaded = false
		}
		t.slept = false
		t.surfaceID = surf
		if wkey != "" {
			t.windowKey = wkey
			if pool.surfaceWindowKeys == nil {
				pool.surfaceWindowKeys = map[string]string{}
			}
			pool.surfaceWindowKeys[surf] = wkey
		}
		if normLease.Valid() {
			t.lease = normLease
			t.mountSeq = mountSeq
		}
		if oldSurf != "" && oldSurf != surf {
			pool.reconcileSurfaceActive(oldSurf)
		}
		pool.setSurfaceActive(surf, t.id)
		pool.userActiveID = t.id
		pool.lastTouched = m.touchSeq.Add(1)
		info, _ = tabToInfoForSurface(pool, t, surf)
		return true
	})
	if !found {
		return TabInfo{}, ErrTabNotFound
	}
	if oldHandle != nil {
		oldHandle.Close()
	}
	m.persistTabsAsync()
	m.notifyChange()
	return info, nil
}

func (m *BrowserManager) promoteSurfaceMountSeq(lease webpage.Lease, surfaceID string, newSeq uint64) {
	var toPromote []interface{ promoteMountSeq(uint64) }
	m.mutate(func(next *browserManagerState) bool {
		toPromote = toPromote[:0]
		changed := false
		for _, pool := range next.sessions {
			for _, t := range pool.tabs {
				if t.lease == lease && t.surfaceID == surfaceID && t.mountSeq < newSeq {
					t.mountSeq = newSeq
					if p, ok := t.handle.(interface{ promoteMountSeq(uint64) }); ok && p != nil {
						toPromote = append(toPromote, p)
					}
					changed = true
				}
			}
		}
		return changed
	})
	for _, p := range toPromote {
		p.promoteMountSeq(newSeq)
	}
}

func (m *BrowserManager) matchesTabOwnership(sessionID, tabID string, lease webpage.Lease) bool {
	sid := m.resolvePoolSID(sessionID)
	t := findTab(m.loadState().sessions[sid], tabID)
	return t != nil && t.lease.Valid() && t.lease == lease
}

func (m *BrowserManager) invalidateSurfaceMountSeq(lease webpage.Lease, surfaceID string, newSeq uint64) {
	var toClose []BrowserPageHandle
	m.mutate(func(next *browserManagerState) bool {
		toClose = toClose[:0]
		changed := false
		for _, pool := range next.sessions {
			for _, t := range pool.tabs {
				if t.lease == lease && t.surfaceID == surfaceID && t.mountSeq < newSeq {
					t.gen++
					t.mountSeq = newSeq
					t.lastPushedLock = browserdata.LockPushSig{}
					if t.handle != nil {
						toClose = append(toClose, t.handle)
						t.handle, t.loaded = nil, false
					}
					changed = true
				}
			}
		}
		return changed
	})
	closeBrowserHandles(toClose)
	if len(toClose) > 0 {
		m.notifyChange()
	}
}
