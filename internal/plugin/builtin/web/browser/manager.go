// manager.go 实现多会话浏览器标签管理器 Manager 的生命周期、每会话 ≤20 页且同页去重、
// 仅保活最近 3 个会话 + 当前轮在用浏览器会话的 LRU 卸载与重载。
package browser

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Manager 管理所有会话的浏览器标签页、Agent/用户双视角、20 页去重与 3 会话 LRU 保活卸载。
type Manager struct {
	mu           sync.Mutex
	driver       BrowserDriver
	settings     *SettingsStore
	sessions     map[string]*sessionPool
	turnActive   map[string]bool
	touchSeq     atomic.Int64
	nextTabSeq   atomic.Int64
	onChange     func()
	stableWaitFn func(ctx context.Context, h PageHandle, maxWait time.Duration) (PageSnapshot, error)
}

// NewManager 构造绑定指定驱动与设置存储的浏览器标签管理器。
func NewManager(driver BrowserDriver, settings *SettingsStore) *Manager {
	if settings == nil {
		settings = NewSettingsStore("")
	}
	return &Manager{
		driver:     driver,
		settings:   settings,
		sessions:   map[string]*sessionPool{},
		turnActive: map[string]bool{},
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

// MarkTurnUsingBrowser 标记指定会话在当前轮次中正在使用浏览器，确保不被 LRU 卸载。
func (m *Manager) MarkTurnUsingBrowser(sessionID string) {
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	m.turnActive[sid] = true
	if pool := m.sessions[sid]; pool != nil {
		pool.lastTouched = m.touchSeq.Add(1)
	}
	m.mu.Unlock()
}

// OnTurnFinished 在轮次结束后解除该会话的轮次保活锁并执行一次 LRU 检查。
func (m *Manager) OnTurnFinished(sessionID string) {
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	delete(m.turnActive, sid)
	toClose := m.evictExcessSessionsLocked()
	cb := m.onChange
	m.mu.Unlock()
	closeHandles(toClose)
	if len(toClose) > 0 && cb != nil {
		cb()
	}
}

// OnSessionDeleted 在会话删除时关闭并清理该会话的全部标签页与资源。
func (m *Manager) OnSessionDeleted(sessionID string) {
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	delete(m.turnActive, sid)
	pool := m.sessions[sid]
	delete(m.sessions, sid)
	var toClose []PageHandle
	if pool != nil {
		for _, t := range pool.tabs {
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
	if cb != nil {
		cb()
	}
}

// CloseAll 关闭全部会话的 WebView 句柄（应用退出或测试收尾调用）。
func (m *Manager) CloseAll() {
	m.mu.Lock()
	var toClose []PageHandle
	for _, pool := range m.sessions {
		for _, t := range pool.tabs {
			if t.handle != nil {
				toClose = append(toClose, t.handle)
				t.handle = nil
				t.loaded = false
			}
		}
	}
	clear(m.sessions)
	clear(m.turnActive)
	m.mu.Unlock()
	closeHandles(toClose)
}

// OpenTab 按会话打开或去重复用标签页；fromAgent 为 true 时不抢夺用户当前激活视角（除非尚无用户激活页）。
func (m *Manager) OpenTab(ctx context.Context, sessionID string, target ResolvedTarget, newTab bool, fromAgent bool) (TabInfo, PageHandle, error) {
	sid := normalizeSessionID(sessionID)
	urlKey := CanonicalURLKey(target.URL)

	m.mu.Lock()
	driver := m.driver
	if driver == nil {
		m.mu.Unlock()
		return TabInfo{}, nil, ErrDriverUnavailable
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
	if tab == nil {
		if len(pool.tabs) >= MaxTabsPerSession {
			m.mu.Unlock()
			return TabInfo{}, nil, ErrTabLimitReached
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
		pool.userActiveID = tab.id
		if pool.agentActiveID == "" {
			pool.agentActiveID = tab.id
		}
	}
	handle, tabID, vp := tab.handle, tab.id, tab.viewport
	toEvict := m.evictExcessSessionsLocked()
	cb := m.onChange
	m.mu.Unlock()

	closeHandles(toEvict)

	if handle == nil {
		h, err := driver.NewPage(ctx, sid, tabID, target)
		if err != nil {
			return TabInfo{}, nil, err
		}
		handle = h
		m.mu.Lock()
		tab.handle = handle
		tab.loaded = true
		postEvict := m.evictExcessSessionsLocked()
		m.mu.Unlock()
		closeHandles(postEvict)
		if vp.Preset != ViewportResponsive || vp.Zoom != 1.0 || vp.Width > 0 {
			_ = handle.SetViewport(ctx, vp)
		}
	} else if err := handle.Load(ctx, target); err != nil {
		return TabInfo{}, nil, err
	}
	handle.SetAgentMode(fromAgent)
	m.syncTabMeta(sid, tabID, handle)
	if cb != nil {
		cb()
	}
	info, _ := m.TabInfoByID(sid, tabID)
	return info, handle, nil
}

// ResolveHandle 获取指定会话与标签页的活句柄；若该会话此前被 LRU 卸载，则自动按原目标重载。
func (m *Manager) ResolveHandle(ctx context.Context, sessionID, tabID string, forAgent bool) (TabInfo, PageHandle, error) {
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	driver := m.driver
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
	handle, target, vp, resolvedID := tab.handle, tab.target, tab.viewport, tab.id
	toEvict := m.evictExcessSessionsLocked()
	m.mu.Unlock()

	closeHandles(toEvict)

	if handle == nil {
		if driver == nil {
			return TabInfo{}, nil, ErrDriverUnavailable
		}
		h, err := driver.NewPage(ctx, sid, resolvedID, target)
		if err != nil {
			return TabInfo{}, nil, err
		}
		handle = h
		m.mu.Lock()
		tab.handle = handle
		tab.loaded = true
		postEvict := m.evictExcessSessionsLocked()
		m.mu.Unlock()
		closeHandles(postEvict)
		if vp.Preset != ViewportResponsive || vp.Zoom != 1.0 || vp.Width > 0 {
			_ = handle.SetViewport(ctx, vp)
		}
	}
	handle.SetAgentMode(forAgent)
	m.syncTabMeta(sid, resolvedID, handle)
	info, _ := m.TabInfoByID(sid, resolvedID)
	return info, handle, nil
}

func (m *Manager) ensurePoolLocked(sid string) *sessionPool {
	pool := m.sessions[sid]
	if pool == nil {
		pool = &sessionPool{sessionID: sid}
		m.sessions[sid] = pool
	}
	return pool
}

func (m *Manager) syncTabMeta(sid, tabID string, h PageHandle) {
	if h == nil {
		return
	}
	u := strings.TrimSpace(h.URL())
	title := strings.TrimSpace(h.Title())
	m.mu.Lock()
	if pool := m.sessions[sid]; pool != nil {
		if t := findTabLocked(pool, tabID); t != nil {
			if u != "" && !strings.HasPrefix(u, LocalScheme+"://") {
				t.url = u
			}
			if title != "" {
				t.title = title
			}
		}
	}
	m.mu.Unlock()
}

func (m *Manager) evictExcessSessionsLocked() []PageHandle {
	type candidate struct {
		sid   string
		touch int64
	}
	var evictable []candidate
	for sid, pool := range m.sessions {
		if m.turnActive[sid] {
			continue
		}
		for _, t := range pool.tabs {
			if t.loaded && t.handle != nil {
				evictable = append(evictable, candidate{sid: sid, touch: pool.lastTouched})
				break
			}
		}
	}
	if len(evictable) <= MaxWarmSessions {
		return nil
	}
	slices.SortFunc(evictable, func(a, b candidate) int {
		if a.touch > b.touch {
			return -1
		}
		if a.touch < b.touch {
			return 1
		}
		return strings.Compare(a.sid, b.sid)
	})
	var toClose []PageHandle
	for _, c := range evictable[MaxWarmSessions:] {
		for _, t := range m.sessions[c.sid].tabs {
			if t.handle != nil {
				toClose = append(toClose, t.handle)
				t.handle = nil
				t.loaded = false
			}
		}
	}
	return toClose
}
