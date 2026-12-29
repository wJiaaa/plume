// browser_sleep.go 实现内置浏览器后台标签页保活配额、空闲休眠扫描、
// 休眠快照采集/回写与单次唤醒定时器调度。
package web

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/extensions/browserdata"
)

type evictedTabHandle struct {
	sid, tabID string
	targetKind webpage.TargetKind
	gen        uint64
	handle     BrowserPageHandle
}

type evictedTabSnapshot struct {
	sid, tabID   string
	targetKind   webpage.TargetKind
	gen          uint64
	url, title   string
	fav          *ui.Bitmap
	sessionState []byte
}

func (m *BrowserManager) now() time.Time {
	if m != nil && m.svc != nil {
		return m.svc.now()
	}
	return time.Now()
}

// SleepLimits 返回当前生效的后台标签保活数量上限与空闲休眠时长（默认 5 个 / 20 分钟）。
func (m *BrowserManager) SleepLimits() (maxHidden int, idleTTL time.Duration) {
	if m == nil || !m.sleepLimitsSet.Load() {
		return MaxHiddenBrowserTabs, BrowserTabIdleTTL
	}
	return int(m.maxHiddenTabs.Load()), time.Duration(m.idleTTLNs.Load())
}

// SetSleepLimits 调整后台标签保活数量上限与空闲休眠时长，并立即触发一次休眠扫描与重排。
func (m *BrowserManager) SetSleepLimits(maxHidden int, idleTTL time.Duration) {
	if m == nil {
		return
	}
	m.maxHiddenTabs.Store(int32(max(maxHidden, 0)))
	m.idleTTLNs.Store(int64(max(idleTTL, 0)))
	m.sleepLimitsSet.Store(true)
	m.SweepIdleTabs()
}

// CachedTabFavicon 返回指定标签页休眠前缓存的站点图标位图，使休眠态顶栏标签继续展示真实站点 Logo。
func (m *BrowserManager) CachedTabFavicon(sessionID, tabID string) *ui.Bitmap {
	if m == nil || strings.TrimSpace(tabID) == "" {
		return nil
	}
	t := findTab(m.loadState().sessions[m.resolvePoolSID(sessionID)], strings.TrimSpace(tabID))
	if t == nil {
		return nil
	}
	return t.cachedFavicon
}

// SweepIdleTabs 立即扫描并休眠超出后台保活上限或已到空闲时限的标签，同时按最早到期时间重排单次唤醒定时器。
func (m *BrowserManager) SweepIdleTabs() int {
	if m == nil || m.closed.Load() {
		return 0
	}
	var (
		evicted []evictedTabHandle
		nextDue time.Time
	)
	now := m.now()
	m.mutate(func(next *browserManagerState) bool {
		evicted, nextDue = m.evictExcessTabsLocked(next, now, "", "")
		return len(evicted) > 0
	})
	m.finalizeEvictedTabs(evicted)
	m.scheduleSleepTimer(nextDue)
	return len(evicted)
}

func (m *BrowserManager) evictExcessTabsLocked(st *browserManagerState, now time.Time, keepSID, keepTabID string) ([]evictedTabHandle, time.Time) {
	evicted := evictExcessSessionsLocked(st, keepSID, keepTabID)
	maxHidden, idleTTL := m.SleepLimits()
	candidates := collectSleepCandidates(st, now, maxHidden, keepSID, keepTabID, true)
	toSleep, nextDue := browserdata.SelectSleepingTabs(candidates, maxHidden, idleTTL, now)
	for _, key := range toSleep {
		t := findTab(st.sessions[key.SessionID], key.TabID)
		if ev, ok := detachTabForSleepLocked(key.SessionID, t); ok {
			evicted = append(evicted, ev)
		}
	}
	return evicted, nextDue
}

func collectSleepCandidates(st *browserManagerState, now time.Time, maxHidden int, keepSID, keepTabID string, stampZeroSeen bool) []browserdata.SleepTabCandidate {
	visibleTabs := collectVisibleTabsLocked(st)
	var candidates []browserdata.SleepTabCandidate
	for sid, pool := range st.sessions {
		for _, t := range pool.tabs {
			if isTabSleepExempt(st, sid, t, visibleTabs) || (maxHidden == 0 && sid == keepSID && t.id == keepTabID) {
				continue
			}
			seen := t.seenAt
			if seen.IsZero() {
				seen = now
				if stampZeroSeen {
					t.seenAt = now
				}
			}
			candidates = append(candidates, browserdata.SleepTabCandidate{
				SessionID: sid, TabID: t.id, LastSeenAt: seen, TouchSeq: t.lastTouched,
			})
		}
	}
	return candidates
}

func evictExcessSessionsLocked(st *browserManagerState, keepSID, keepTabID string) []evictedTabHandle {
	var evictable []browserdata.SleepSessionCandidate
	for sid, pool := range st.sessions {
		if st.turnActive[sid] || len(pool.visibleSurfaces) > 0 {
			continue
		}
		for _, t := range pool.tabs {
			if t.loaded && t.handle != nil {
				evictable = append(evictable, browserdata.SleepSessionCandidate{SessionID: sid, TouchSeq: pool.lastTouched})
				break
			}
		}
	}
	excess := browserdata.SelectExcessSessions(evictable, MaxWarmSessions)
	var evicted []evictedTabHandle
	for _, sid := range excess {
		for _, t := range st.sessions[sid].tabs {
			if isSessionTabProtectedFromEvict(sid, t, keepSID, keepTabID) {
				continue
			}
			if ev, ok := detachTabForSleepLocked(sid, t); ok {
				evicted = append(evicted, ev)
			}
		}
	}
	return evicted
}

func isSessionTabProtectedFromEvict(sid string, t *managedTab, keepSID, keepTabID string) bool {
	if t == nil || t.handle == nil {
		return true
	}
	if (sid == keepSID && t.id == keepTabID) || len(t.leases) > 0 || t.creating {
		return true
	}
	return isHandlePlayingAudio(t.handle) || hasPendingSecurityPrompt(t.handle)
}

func isHandlePlayingAudio(h BrowserPageHandle) bool {
	mp, ok := h.(MediaControlPage)
	return ok && mp != nil && mp.IsAudible() && !mp.IsAudioMuted()
}

func isTabSleepExempt(st *browserManagerState, sid string, t *managedTab, visibleTabs map[browserdata.SleepTabKey]struct{}) bool {
	if t == nil || !t.loaded || t.handle == nil || t.creating || st.turnActive[sid] || len(t.leases) > 0 {
		return true
	}
	if _, vis := visibleTabs[browserdata.SleepTabKey{SessionID: sid, TabID: t.id}]; vis {
		return true
	}
	return isHandlePlayingAudio(t.handle) || hasPendingSecurityPrompt(t.handle)
}

func (m *BrowserManager) applySurfaceVisibilityLocked(next *browserManagerState, sid, surf string, visible bool, now time.Time) ([]evictedTabHandle, time.Time, bool) {
	pool := next.sessions[sid]
	if pool == nil {
		if !visible {
			return nil, time.Time{}, false
		}
		pool = ensurePool(next, sid)
	}
	if visible {
		if pool.visibleSurfaces == nil {
			pool.visibleSurfaces = map[string]bool{}
		}
		changed := !pool.visibleSurfaces[surf]
		pool.visibleSurfaces[surf] = true
		if act := findTab(pool, pool.activeIDForSurface(surf)); act != nil {
			touch := m.touchSeq.Add(1)
			pool.lastTouched, act.lastTouched, act.seenAt = touch, touch, now
			changed = true
		}
		_, nextDue := m.evictExcessTabsLocked(next, now, "", "")
		return nil, nextDue, changed
	}
	if !pool.visibleSurfaces[surf] {
		return nil, time.Time{}, false
	}
	delete(pool.visibleSurfaces, surf)
	if act := findTab(pool, pool.activeIDForSurface(surf)); act != nil {
		act.seenAt = now
	}
	evicted, nextDue := m.evictExcessTabsLocked(next, now, "", "")
	return evicted, nextDue, true
}

func detachTabForSleepLocked(sid string, t *managedTab) (evictedTabHandle, bool) {
	if t == nil || t.handle == nil {
		return evictedTabHandle{}, false
	}
	t.gen++
	ev := evictedTabHandle{sid: sid, tabID: t.id, targetKind: t.target.Kind, gen: t.gen, handle: t.handle}
	t.handle, t.loaded, t.slept = nil, false, true
	t.lastPushedLock = browserdata.LockPushSig{}
	return ev, true
}

func (m *BrowserManager) finalizeEvictedTabs(evicted []evictedTabHandle) {
	if len(evicted) == 0 {
		return
	}
	snaps := make([]evictedTabSnapshot, 0, len(evicted))
	for _, ev := range evicted {
		if ev.handle != nil {
			snaps = append(snaps, captureAndCloseEvictedTab(ev))
		}
	}
	if len(snaps) == 0 {
		return
	}
	var dataDir string
	if m.tabsStore != nil {
		dataDir = m.tabsStore.dataDir
	}
	metaChanged := false
	m.mutate(func(next *browserManagerState) bool {
		metaChanged = false
		applied := false
		for _, snap := range snaps {
			t := findTab(next.sessions[snap.sid], snap.tabID)
			if t == nil || t.gen != snap.gen || t.handle != nil {
				continue
			}
			if applyEvictedSnapshotLocked(t, snap, dataDir) {
				metaChanged = true
			}
			applied = true
		}
		return applied
	})
	if metaChanged {
		m.persistTabsAsync()
	}
	m.notifyChange()
}

// SessionState 抓取当前底层页面的会话状态快照（后退/前进栈与滚动位置），供标签休眠唤醒无感恢复。
func (p *browserPage) SessionState() ([]byte, error) {
	pg := p.activePage()
	if pg == nil {
		return nil, webpage.ErrDriverUnavailable
	}
	return pg.SessionState()
}

func captureAndCloseEvictedTab(ev evictedTabHandle) evictedTabSnapshot {
	snap := evictedTabSnapshot{
		sid: ev.sid, tabID: ev.tabID, targetKind: ev.targetKind, gen: ev.gen,
		url: strings.TrimSpace(ev.handle.URL()), title: strings.TrimSpace(ev.handle.Title()),
	}
	if fp, ok := ev.handle.(interface{ Favicon() *ui.Bitmap }); ok && fp != nil {
		snap.fav = fp.Favicon()
	}
	// 仅对 http/https 页面抓取内存级 SessionState；本地 HTML 依赖单次临时令牌，唤醒时由新令牌重新注册。
	if ev.targetKind == webpage.TargetHTTP {
		if sp, ok := ev.handle.(SessionStatePage); ok && sp != nil {
			if state, err := sp.SessionState(); err == nil && len(state) > 0 {
				snap.sessionState = state
			}
		}
	}
	ev.handle.Close()
	return snap
}

func applyEvictedSnapshotLocked(t *managedTab, snap evictedTabSnapshot, dataDir string) bool {
	metaChanged := false
	if snap.url != "" && !strings.HasPrefix(snap.url, LocalScheme+"://") && !isBlankOrUncommittedURL(snap.url) && t.url != snap.url {
		t.url = snap.url
		if t.target.Kind == webpage.TargetHTTP {
			if res, err := webpage.ResolveTarget(snap.url, webpage.PolicyOptions{DataDir: dataDir}); err == nil && res.Kind == webpage.TargetHTTP {
				t.target = res
			}
		}
		metaChanged = true
	}
	if snap.title != "" && t.title != snap.title {
		t.title = snap.title
		metaChanged = true
	}
	if snap.fav != nil {
		t.cachedFavicon = snap.fav
	}
	if len(snap.sessionState) > 0 {
		t.sessionState = snap.sessionState
	}
	return metaChanged
}

func (m *BrowserManager) scheduleSleepTimer(due time.Time) {
	if m == nil || m.closed.Load() {
		return
	}
	m.sleepTimer.Schedule(due, m.now(), func() { m.SweepIdleTabs() })
}

func (m *BrowserManager) cancelSleepTimer() {
	if m != nil {
		m.sleepTimer.Close()
	}
}

func (m *BrowserManager) rescheduleSleepTimerFromState() {
	if m == nil || m.closed.Load() {
		return
	}
	maxHidden, idleTTL := m.SleepLimits()
	if idleTTL <= 0 {
		m.sleepTimer.Cancel()
		return
	}
	now := m.now()
	candidates := collectSleepCandidates(m.loadState(), now, maxHidden, "", "", false)
	_, nextDue := browserdata.SelectSleepingTabs(candidates, maxHidden, idleTTL, now)
	m.scheduleSleepTimer(nextDue)
}
