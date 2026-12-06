// manager_ops.go 实现 Manager 的标签查询、不抢视角切换、关闭、视口更新、正文稳定等待与重载辅助操作。
package browser

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ListTabs 返回指定会话的所有标签页快照。
func (m *Manager) ListTabs(sessionID string) []TabInfo {
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	defer m.mu.Unlock()
	pool := m.sessions[sid]
	if pool == nil {
		return nil
	}
	out := make([]TabInfo, 0, len(pool.tabs))
	for _, t := range pool.tabs {
		out = append(out, tabToInfo(pool, t))
	}
	return out
}

// TabInfoByID 返回单个标签页只读快照。
func (m *Manager) TabInfoByID(sessionID, tabID string) (TabInfo, bool) {
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	defer m.mu.Unlock()
	pool := m.sessions[sid]
	if pool == nil {
		return TabInfo{}, false
	}
	t := findTabLocked(pool, tabID)
	if t == nil {
		return TabInfo{}, false
	}
	return tabToInfo(pool, t), true
}

// HandleByID 返回指定标签页当前已加载的底层 PageHandle（不触发自动重载，供 UI 帧安全读取）。
func (m *Manager) HandleByID(sessionID, tabID string) PageHandle {
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	defer m.mu.Unlock()
	pool := m.sessions[sid]
	if pool == nil {
		return nil
	}
	t := findTabLocked(pool, tabID)
	if t == nil {
		return nil
	}
	return t.handle
}

// ReloadTabHandle 关闭指定标签的旧句柄并按原地址重建 WebView（用于弹出独立窗或收回主面板时重载）。
func (m *Manager) ReloadTabHandle(ctx context.Context, sessionID, tabID string) (TabInfo, PageHandle, error) {
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	pool := m.sessions[sid]
	if pool == nil {
		m.mu.Unlock()
		return TabInfo{}, nil, ErrTabNotFound
	}
	t := findTabLocked(pool, tabID)
	if t == nil {
		m.mu.Unlock()
		return TabInfo{}, nil, ErrTabNotFound
	}
	old := t.handle
	t.handle = nil
	t.loaded = false
	m.mu.Unlock()
	if old != nil {
		old.Close()
	}
	return m.ResolveHandle(ctx, sid, tabID, false)
}

// SwitchTab 切换目标页；forAgent == true 时仅切换 Agent 目标页，绝不抢占用户当前可见标签页。
func (m *Manager) SwitchTab(sessionID, tabID string, forAgent bool) (TabInfo, error) {
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	pool := m.sessions[sid]
	if pool == nil {
		m.mu.Unlock()
		return TabInfo{}, ErrTabNotFound
	}
	t := findTabLocked(pool, tabID)
	if t == nil {
		m.mu.Unlock()
		return TabInfo{}, ErrTabNotFound
	}
	pool.lastTouched = m.touchSeq.Add(1)
	if forAgent {
		pool.agentActiveID = t.id
	} else {
		pool.userActiveID = t.id
	}
	info := tabToInfo(pool, t)
	cb := m.onChange
	m.mu.Unlock()
	if cb != nil {
		cb()
	}
	return info, nil
}

// CloseTab 关闭并销毁单个标签页。
func (m *Manager) CloseTab(sessionID, tabID string) error {
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	pool := m.sessions[sid]
	if pool == nil {
		m.mu.Unlock()
		return ErrTabNotFound
	}
	idx := -1
	for i, t := range pool.tabs {
		if t.id == tabID {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.mu.Unlock()
		return ErrTabNotFound
	}
	removed := pool.tabs[idx]
	pool.tabs = append(pool.tabs[:idx], pool.tabs[idx+1:]...)
	if pool.userActiveID == removed.id {
		pool.userActiveID = fallbackTabID(pool.tabs, idx)
	}
	if pool.agentActiveID == removed.id {
		pool.agentActiveID = fallbackTabID(pool.tabs, idx)
	}
	handle := removed.handle
	removed.handle = nil
	removed.loaded = false
	cb := m.onChange
	revokeTab := m.onTabRevoke
	m.mu.Unlock()
	if revokeTab != nil {
		revokeTab(sid, removed.id)
	}
	if handle != nil {
		handle.Close()
	}
	if cb != nil {
		cb()
	}
	return nil
}

// UpdateViewport 记录并应用标签页视口与缩放配置。
func (m *Manager) UpdateViewport(ctx context.Context, sessionID, tabID string, vp ViewportSpec, forAgent bool) (TabInfo, error) {
	norm := NormalizeViewport(vp)
	info, handle, err := m.ResolveHandle(ctx, sessionID, tabID, forAgent)
	if err != nil {
		return TabInfo{}, err
	}
	if err := handle.SetViewport(ctx, norm); err != nil {
		return TabInfo{}, err
	}
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	if pool := m.sessions[sid]; pool != nil {
		if t := findTabLocked(pool, info.ID); t != nil {
			t.viewport = norm
		}
	}
	cb := m.onChange
	m.mu.Unlock()
	if cb != nil {
		cb()
	}
	updated, _ := m.TabInfoByID(sid, info.ID)
	return updated, nil
}

// WaitStable 在最长 maxWait（默认 5 秒）内等待页面正文稳定并返回最新快照。
func (m *Manager) WaitStable(ctx context.Context, h PageHandle, maxWait time.Duration) (PageSnapshot, error) {
	if h == nil {
		return PageSnapshot{}, ErrDriverUnavailable
	}
	if maxWait <= 0 {
		maxWait = time.Duration(DefaultStableWaitMs) * time.Millisecond
	}
	if m.stableWaitFn != nil {
		return m.stableWaitFn(ctx, h, maxWait)
	}
	deadline := time.NewTimer(maxWait)
	defer deadline.Stop()
	ticker := time.NewTicker(120 * time.Millisecond)
	defer ticker.Stop()

	var lastSnap PageSnapshot
	var collectedDialogs []DialogRecord
	var lastSig string
	stableHits := 0
	attachDialogs := func(snap PageSnapshot) PageSnapshot {
		if len(collectedDialogs) > 0 {
			snap.Dialogs = append([]DialogRecord(nil), collectedDialogs...)
		}
		return snap
	}
	sample := func() (PageSnapshot, bool, error) {
		snap, err := h.ReadSnapshot(ctx, PageReadRequest{MaxChars: DefaultReadChars})
		if err != nil {
			return PageSnapshot{}, false, err
		}
		if len(snap.Dialogs) > 0 {
			collectedDialogs = append(collectedDialogs, snap.Dialogs...)
		}
		lastSnap = attachDialogs(snap)
		sig := fmt.Sprintf("%s|%d|%d", snap.Title, snap.TotalChars, len(snap.Elements))
		if !h.IsLoading() && sig == lastSig && (snap.TotalChars > 0 || len(snap.Elements) > 0 || snap.Title != "") {
			stableHits++
			if stableHits >= 2 {
				return lastSnap, true, nil
			}
		} else {
			lastSig = sig
			stableHits = 0
		}
		return lastSnap, false, nil
	}
	if snap, done, err := sample(); err != nil {
		return PageSnapshot{}, err
	} else if done {
		return snap, nil
	}
	for {
		select {
		case <-ctx.Done():
			return attachDialogs(lastSnap), ctx.Err()
		case <-deadline.C:
			return attachDialogs(lastSnap), nil
		case <-ticker.C:
			if snap, done, err := sample(); err != nil {
				return attachDialogs(lastSnap), err
			} else if done {
				return snap, nil
			}
		}
	}
}

// WarmSessionIDs 返回当前至少有 1 个已加载 WebView 的会话 ID 列表（供 LRU 回归测试核验）。
func (m *Manager) WarmSessionIDs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []string
	for sid, pool := range m.sessions {
		for _, t := range pool.tabs {
			if t.loaded && t.handle != nil {
				ids = append(ids, sid)
				break
			}
		}
	}
	slices.Sort(ids)
	return ids
}

// SetRevokeCallbacks 注册在关闭标签、删除会话或全量关闭时的协议令牌吊销回调。
func (m *Manager) SetRevokeCallbacks(onTab func(sessionID, tabID string), onSession func(sessionID string), onAll func()) {
	m.mu.Lock()
	m.onTabRevoke = onTab
	m.onSessionRevoke = onSession
	m.onAllRevoke = onAll
	m.mu.Unlock()
}

// ApproveOrigin 将已通过用户审批的 http/https 站点 origin 记入指定会话的获批白名单。
func (m *Manager) ApproveOrigin(sessionID, rawURL string) {
	_, origin, _, ok := NormalizeOrigin(rawURL)
	if !ok {
		return
	}
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	set := m.approvedOrigins[sid]
	if set == nil {
		set = map[string]struct{}{}
		m.approvedOrigins[sid] = set
	}
	set[origin] = struct{}{}
	m.mu.Unlock()
}

// IsOriginApproved 判断给定 URL 或 origin 是否已位于指定会话的已获批站点集合中。
func (m *Manager) IsOriginApproved(sessionID, rawURL string) bool {
	_, origin, _, ok := NormalizeOrigin(rawURL)
	if !ok {
		return false
	}
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	defer m.mu.Unlock()
	set := m.approvedOrigins[sid]
	if set == nil {
		return false
	}
	_, allowed := set[origin]
	return allowed
}

// ApproveFile 将已通过用户审批的本地单 .html 规范绝对路径记入指定会话的获批文件白名单。
func (m *Manager) ApproveFile(sessionID, localPath string) {
	canon := canonicalizePath(localPath)
	if canon == "" {
		return
	}
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	set := m.approvedFiles[sid]
	if set == nil {
		set = map[string]struct{}{}
		m.approvedFiles[sid] = set
	}
	set[canon] = struct{}{}
	m.mu.Unlock()
}

// IsFileApproved 判断给定本地文件路径是否已位于指定会话的已获批文件集合中。
func (m *Manager) IsFileApproved(sessionID, localPath string) bool {
	canon := canonicalizePath(localPath)
	if canon == "" {
		return false
	}
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	defer m.mu.Unlock()
	set := m.approvedFiles[sid]
	if set == nil {
		return false
	}
	_, allowed := set[canon]
	return allowed
}

// checkPageApproved 统一复核当前页面（http/https origin 或本地 .html 规范路径）是否处于会话已获批集合，
// 并返回用于审批与 TOCTOU 严格比对的规范页面标识（origin 或规范本地路径）。
func (m *Manager) checkPageApproved(sessionID, curURL, infoLocalPath string) (string, bool) {
	trimmed := strings.TrimSpace(curURL)
	if _, origin, _, isHTTP := NormalizeOrigin(trimmed); isHTTP {
		return origin, m.IsOriginApproved(sessionID, origin)
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "file://") {
		if extracted, ok := extractFileURLPath(trimmed); ok {
			canon := canonicalizePath(extracted)
			return canon, canon != "" && m.IsFileApproved(sessionID, canon)
		}
		return trimmed, false
	}
	if strings.TrimSpace(infoLocalPath) != "" && (trimmed == "" || strings.HasPrefix(lower, LocalScheme+"://")) {
		canon := canonicalizePath(infoLocalPath)
		return canon, canon != "" && m.IsFileApproved(sessionID, canon)
	}
	return trimmed, false
}

// IsTurnActive 返回指定会话当前是否被标记为 Agent 轮次保活状态（供防泄漏回归测试核验）。
func (m *Manager) IsTurnActive(sessionID string) bool {
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.turnActive[sid]
}

// UnloadSessionHandles 关闭并卸载指定会话的全部已加载标签页句柄（弹出/收回窗或 WebView 工厂切换时调用）。
func (m *Manager) UnloadSessionHandles(sessionID string) int {
	sid := normalizeSessionID(sessionID)
	m.mu.Lock()
	pool := m.sessions[sid]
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
	if len(toClose) > 0 && cb != nil {
		cb()
	}
	return len(toClose)
}
