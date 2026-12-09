// manager.go 实现多会话浏览器标签管理器 Manager 的生命周期、每会话 ≤20 页且同页去重、
// 仅保活最近 3 个会话 + 当前轮在用浏览器会话的 LRU 卸载与重载。
package browser

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Manager 管理所有会话的浏览器标签页、Agent/用户双视角、20 页去重与 3 会话 LRU 保活卸载。
type Manager struct {
	mu              sync.Mutex
	driver          BrowserDriver
	settings        *SettingsStore
	sessions        map[string]*sessionPool
	turnActive      map[string]bool
	approvedOrigins map[string]map[string]struct{}
	approvedFiles   map[string]map[string]struct{}
	epoch           uint64
	touchSeq        atomic.Int64
	nextTabSeq      atomic.Int64
	onChange        func()
	onTabRevoke     func(sessionID, tabID string)
	onSessionRevoke func(sessionID string)
	onAllRevoke     func()
	stableWaitFn    func(ctx context.Context, h PageHandle, maxWait time.Duration) (PageSnapshot, error)
}

// NewManager 构造绑定指定驱动与设置存储的浏览器标签管理器。
func NewManager(driver BrowserDriver, settings *SettingsStore) *Manager {
	if settings == nil {
		settings = NewSettingsStore("")
	}
	return &Manager{
		driver:          driver,
		settings:        settings,
		sessions:        map[string]*sessionPool{},
		turnActive:      map[string]bool{},
		approvedOrigins: map[string]map[string]struct{}{},
		approvedFiles:   map[string]map[string]struct{}{},
	}
}

// SetDriver 替换或延迟绑定底层页面驱动。
func (m *Manager) SetDriver(driver BrowserDriver) {
	m.mu.Lock()
	m.driver = driver
	m.mu.Unlock()
}

// SetOnChange 注册标签集合或状态变更通知回调。
func (m *Manager) SetOnChange(fn func()) {
	m.mu.Lock()
	m.onChange = fn
	m.mu.Unlock()
}

// Settings 返回绑定的配置存储。
func (m *Manager) Settings() *SettingsStore { return m.settings }

// PrepareOpenTab 同步预留或更新标签页槽位（纯内存无阻塞，严禁调用 PageHandle/BrowserDriver），
// 供 UI 主线程零阻塞开页后交由后台协程调用 CompleteOpenTab 完成 WebView 创建与导航。
func (m *Manager) PrepareOpenTab(sessionID string, target ResolvedTarget, newTab bool, fromAgent bool) (PreparedOpenTab, error) {
	sid := normalizeSessionID(sessionID)
	urlKey := CanonicalURLKey(target.URL)

	m.mu.Lock()
	if m.driver == nil {
		m.mu.Unlock()
		return PreparedOpenTab{}, ErrDriverUnavailable
	}
	pool := m.ensurePoolLocked(sid)
	pool.lastTouched = m.touchSeq.Add(1)
	if fromAgent {
		m.turnActive[sid] = true
	}

	var tab *managedTab
	for _, existing := range pool.tabs {
		if CanonicalURLKey(existing.url) == urlKey && urlKey != "" {
			tab = existing
			break
		}
	}
	if tab == nil && !newTab {
		if fromAgent && pool.agentActiveID != "" {
			tab = findTabLocked(pool, pool.agentActiveID)
		} else if !fromAgent && pool.userActiveID != "" {
			tab = findTabLocked(pool, pool.userActiveID)
		}
	}
	createdNewTab := false
	prevUserActive, prevAgentActive := pool.userActiveID, pool.agentActiveID
	if tab == nil {
		if len(pool.tabs) >= MaxTabsPerSession {
			m.mu.Unlock()
			return PreparedOpenTab{}, ErrTabLimitReached
		}
		tab = &managedTab{
			id:        fmt.Sprintf("tab-%d", m.nextTabSeq.Add(1)),
			sessionID: sid,
			target:    target,
			url:       target.URL,
			title:     target.DisplayLabel,
			viewport:  NormalizeViewport(ViewportSpec{}),
		}
		pool.tabs = append(pool.tabs, tab)
		createdNewTab = true
	} else {
		tab.target = target
		tab.url = target.URL
		if tab.title == "" {
			tab.title = target.DisplayLabel
		}
	}
	if fromAgent {
		pool.agentActiveID = tab.id
		if pool.userActiveID == "" {
			pool.userActiveID = tab.id
		}
	} else {
		// 用户手动开页绝不默认写入 pool.agentActiveID，避免 Agent 误接管或操控用户自开页面。
		pool.userActiveID = tab.id
	}
	info, existingHandle := tabToInfoLocked(pool, tab)
	prep := PreparedOpenTab{
		Info:            info,
		sessionID:       sid,
		tabID:           tab.id,
		target:          target,
		fromAgent:       fromAgent,
		hadHandle:       existingHandle != nil,
		createdNewTab:   createdNewTab,
		prevUserActive:  prevUserActive,
		prevAgentActive: prevAgentActive,
		toEvict:         m.evictExcessSessionsLocked(),
	}
	cb := m.onChange
	m.mu.Unlock()

	if existingHandle != nil {
		prep.Info.Loading = existingHandle.IsLoading()
	}
	if cb != nil {
		cb()
	}
	return prep, nil
}

// CompleteOpenTab 在后台协程（或同步 OpenTab）中完成预留标签页的句柄创建、导航加载、模式同步与状态刷新。
func (m *Manager) CompleteOpenTab(ctx context.Context, prep PreparedOpenTab) (TabInfo, PageHandle, error) {
	closeHandles(prep.toEvict)

	handle, createdNow, err := m.ensureTabHandle(
		ctx, prep.sessionID, prep.tabID, prep.target,
		prep.createdNewTab, prep.prevUserActive, prep.prevAgentActive,
	)
	if err != nil {
		return TabInfo{}, nil, err
	}
	if prep.hadHandle && !createdNow {
		if err := handle.Load(ctx, prep.target); err != nil {
			return TabInfo{}, nil, err
		}
	}
	handle.SetAgentMode(prep.fromAgent)
	m.syncTabMeta(prep.sessionID, prep.tabID, handle)
	m.notifyChange()
	info, _ := m.TabInfoByID(prep.sessionID, prep.tabID)
	return info, handle, nil
}

// OpenTab 按会话打开或去重复用标签页；fromAgent 为 true 时不抢夺用户当前激活视角（除非尚无用户激活页）。
func (m *Manager) OpenTab(ctx context.Context, sessionID string, target ResolvedTarget, newTab bool, fromAgent bool) (TabInfo, PageHandle, error) {
	prep, err := m.PrepareOpenTab(sessionID, target, newTab, fromAgent)
	if err != nil {
		return TabInfo{}, nil, err
	}
	return m.CompleteOpenTab(ctx, prep)
}

func (m *Manager) notifyChange() {
	m.mu.Lock()
	cb := m.onChange
	m.mu.Unlock()
	if cb != nil {
		cb()
	}
}

// ResolveHandle 获取指定会话与标签页的活句柄；若该会话此前被 LRU 卸载，则自动按原目标重载。
func (m *Manager) ResolveHandle(ctx context.Context, sessionID, tabID string, forAgent bool) (TabInfo, PageHandle, error) {
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	pool := m.sessions[sid]
	if pool == nil || len(pool.tabs) == 0 {
		m.mu.Unlock()
		return TabInfo{}, nil, ErrTabNotFound
	}
	pool.lastTouched = m.touchSeq.Add(1)
	if forAgent {
		m.turnActive[sid] = true
	}
	targetID := strings.TrimSpace(tabID)
	if targetID == "" {
		if forAgent {
			targetID = pool.agentActiveID
		} else {
			targetID = pool.userActiveID
		}
	}
	tab := findTabLocked(pool, targetID)
	if tab == nil {
		tab = pool.tabs[len(pool.tabs)-1]
	}
	target, resolvedID := tab.target, tab.id
	toEvict := m.evictExcessSessionsLocked()
	m.mu.Unlock()

	closeHandles(toEvict)

	handle, _, err := m.ensureTabHandle(ctx, sid, resolvedID, target, false, "", "")
	if err != nil {
		return TabInfo{}, nil, err
	}
	handle.SetAgentMode(forAgent)
	m.syncTabMeta(sid, resolvedID, handle)
	info, _ := m.TabInfoByID(sid, resolvedID)
	return info, handle, nil
}

// ensureTabHandle 单飞创建标签页句柄，防止并发重复建页泄漏、销毁后游离回写及建页失败残留空壳占用配额。
func (m *Manager) ensureTabHandle(
	ctx context.Context,
	sid, tabID string,
	target ResolvedTarget,
	rollbackOnFail bool,
	prevUserActive, prevAgentActive string,
) (PageHandle, bool, error) {
	for {
		m.mu.Lock()
		pool := m.sessions[sid]
		if pool == nil {
			m.mu.Unlock()
			return nil, false, ErrTabNotFound
		}
		tab := findTabLocked(pool, tabID)
		if tab == nil {
			m.mu.Unlock()
			return nil, false, ErrTabNotFound
		}
		if tab.handle != nil {
			h := tab.handle
			m.mu.Unlock()
			return h, false, nil
		}
		if tab.creating {
			waitCh := tab.createDone
			m.mu.Unlock()
			select {
			case <-waitCh:
				continue
			case <-ctx.Done():
				return nil, false, ctx.Err()
			}
		}
		driver := m.driver
		if driver == nil {
			if rollbackOnFail {
				m.rollbackNewTabLocked(pool, tab, prevUserActive, prevAgentActive)
			}
			m.mu.Unlock()
			return nil, false, ErrDriverUnavailable
		}
		tab.creating = true
		doneCh := make(chan struct{})
		tab.createDone = doneCh
		createEpoch := m.epoch
		createGen := tab.gen
		curTarget := tab.target
		if curTarget.URL == "" {
			curTarget = target
		}
		m.mu.Unlock()

		h, err := driver.NewPage(ctx, sid, tabID, curTarget)

		m.mu.Lock()
		tab.creating = false
		tab.createDone = nil
		close(doneCh)

		if err != nil {
			rolledBack := false
			if rollbackOnFail && m.epoch == createEpoch && m.sessions[sid] == pool && tab.handle == nil && tab.gen == createGen {
				m.rollbackNewTabLocked(pool, tab, prevUserActive, prevAgentActive)
				rolledBack = true
			}
			cb := m.onChange
			m.mu.Unlock()
			if rolledBack && cb != nil {
				cb()
			}
			return nil, false, err
		}

		// 回锁校验宿主未被 CloseAll、会话与标签页仍存活、未经历窗口工厂切换且尚无句柄，否则立即销毁防泄漏。
		curPool := m.sessions[sid]
		stillAlive := m.epoch == createEpoch && curPool == pool && findTabLocked(curPool, tabID) == tab
		if !stillAlive || tab.gen != createGen || tab.handle != nil {
			existing := tab.handle
			m.mu.Unlock()
			if h != nil {
				h.Close()
			}
			if stillAlive && tab.gen == createGen && existing != nil {
				return existing, false, nil
			}
			if stillAlive && tab.gen != createGen {
				continue
			}
			return nil, false, ErrTabNotFound
		}

		tab.handle = h
		tab.loaded = true
		vp := tab.viewport
		latestTarget := tab.target
		postEvict := m.evictExcessSessionsLocked()
		cb := m.onChange
		m.mu.Unlock()

		closeHandles(postEvict)
		if latestTarget.URL != "" && latestTarget.URL != curTarget.URL {
			_ = h.Load(ctx, latestTarget)
		}
		if vp.Preset != ViewportResponsive || vp.Zoom != 1.0 || vp.Width > 0 {
			_ = h.SetViewport(ctx, vp)
		}
		if cb != nil {
			cb()
		}
		return h, true, nil
	}
}

// UnloadSessionHandles 关闭并卸载指定会话的全部已加载标签页句柄（弹出/收回窗或 WebView 工厂切换时调用）。
func (m *Manager) UnloadSessionHandles(sessionID string) int {
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	pool := m.sessions[sid]
	var toClose []PageHandle
	if pool != nil {
		for _, t := range pool.tabs {
			t.gen++
			if t.handle != nil {
				toClose = append(toClose, t.handle)
				t.handle = nil
				t.loaded = false
			}
		}
	}
	cb := m.onChange
	m.mu.Unlock()
	closeHandles(toClose)
	if len(toClose) > 0 && cb != nil {
		cb()
	}
	return len(toClose)
}
