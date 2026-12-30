// browser_types.go 定义内置浏览器的页面句柄与可选能力接口、browserdata 类型别名、标签快照模型，
// 以及与页面句柄协作的稳定等待（含无回流 QuickProbe）、条件轮询、导航收敛与视觉节拍辅助函数。
package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/extensions/browserdata"
)

const (
	// MaxTabsPerSession 限制单个会话内最多同时打开的标签页数量。
	MaxTabsPerSession = 20
	// MaxWarmSessions 限制后台保活的最近使用会话数量（不含当前轮正在使用浏览器的会话）。
	MaxWarmSessions = 3
	// DefaultReadChars 是单次读取正文默认返回字符上限。
	DefaultReadChars = 8000
	// MaxReadChars 是单次读取正文允许的最大字符上限。
	MaxReadChars = 40000
	// MaxInteractiveElements 是单次返回页面可操作元素的硬上限。
	MaxInteractiveElements = 120
	// DefaultStableWaitMs 是等待正文稳定的默认最大时长（5 秒）。
	DefaultStableWaitMs = 5000
	// MaxActSteps 限制单次批量动作流水线最多包含的步骤数。
	MaxActSteps = 20
	// DefaultWaitForTimeoutMs 是 wait_for 条件等待默认超时时长（5 秒）。
	DefaultWaitForTimeoutMs = 5000
	// MaxWaitForTimeoutMs 是 wait_for 条件等待允许的最大超时时长（10 秒）。
	MaxWaitForTimeoutMs = 10000
)

var (
	// ErrTabNotFound 表示目标标签页不存在。
	ErrTabNotFound = errors.New("browser: tab not found")
	// ErrTabLimitReached 表示当前会话已达到每会话 20 页上限。
	ErrTabLimitReached = fmt.Errorf("browser: tab limit reached (max %d per session)", MaxTabsPerSession)
)

func mergeStringSetMap(store map[string]map[string]struct{}, fromSID, toSID string) bool {
	src := store[fromSID]
	if len(src) == 0 {
		delete(store, fromSID)
		return false
	}
	dst := store[toSID]
	if dst == nil {
		store[toSID] = src
	} else {
		for k := range src {
			dst[k] = struct{}{}
		}
	}
	delete(store, fromSID)
	return true
}

func ensurePool(st *browserManagerState, sid string) *sessionPool {
	pool := st.sessions[sid]
	if pool == nil {
		pool = &sessionPool{sessionID: sid, agentTabs: map[string]string{}}
		st.sessions[sid] = pool
	} else if pool.agentTabs == nil {
		pool.agentTabs = map[string]string{}
	}
	return pool
}

func findTab(pool *sessionPool, tabID string) *managedTab {
	if pool == nil {
		return nil
	}
	for _, t := range pool.tabs {
		if t.id == tabID {
			return t
		}
	}
	return nil
}

func rollbackNewTab(pool *sessionPool, tabID, prevUser, prevAgent string) {
	for i, t := range pool.tabs {
		if t.id != tabID {
			continue
		}
		pool.tabs = append(pool.tabs[:i], pool.tabs[i+1:]...)
		pool.reconcileSurfaceActive(t.surfaceID)
		if pool.userActiveID == tabID {
			pool.userActiveID = fallbackOrPrev(pool, prevUser, i)
		}
		if pool.agentActiveID == tabID {
			pool.agentActiveID = fallbackOrPrev(pool, prevAgent, i)
		}
		return
	}
}

func fallbackOrPrev(pool *sessionPool, prev string, idx int) string {
	if prev != "" && findTab(pool, prev) != nil {
		return prev
	}
	return fallbackTabID(pool.tabs, idx)
}

func fallbackTabID(tabs []*managedTab, removedIdx int) string {
	if len(tabs) == 0 {
		return ""
	}
	if removedIdx >= len(tabs) {
		removedIdx = len(tabs) - 1
	}
	return tabs[removedIdx].id
}

func closeBrowserHandles(handles []BrowserPageHandle) {
	for _, h := range handles {
		if h != nil {
			h.Close()
		}
	}
}

func newBrowserManagerState() *browserManagerState {
	return &browserManagerState{
		sessions: map[string]*sessionPool{}, turnActive: map[string]bool{}, agentLocks: map[string]AgentLockState{},
		approvedOrigins: map[string]map[string]struct{}{}, approvedFiles: map[string]map[string]struct{}{},
	}
}

func cloneNestedSet(src map[string]map[string]struct{}) map[string]map[string]struct{} {
	out := make(map[string]map[string]struct{}, len(src))
	for k, inner := range src {
		out[k] = maps.Clone(inner)
	}
	return out
}

func (s *browserManagerState) clone() *browserManagerState {
	out := &browserManagerState{
		epoch: s.epoch, sessions: make(map[string]*sessionPool, len(s.sessions)),
		turnActive: maps.Clone(s.turnActive), agentLocks: maps.Clone(s.agentLocks),
		approvedOrigins: cloneNestedSet(s.approvedOrigins), approvedFiles: cloneNestedSet(s.approvedFiles),
	}
	for sid, pool := range s.sessions {
		if pool != nil {
			out.sessions[sid] = pool.clone()
		}
	}
	if out.turnActive == nil {
		out.turnActive = map[string]bool{}
	}
	if out.agentLocks == nil {
		out.agentLocks = map[string]AgentLockState{}
	}
	return out
}

func tabToInfo(pool *sessionPool, t *managedTab) (TabInfo, BrowserPageHandle) {
	var popupCopy *PopupLoginResult
	if t.lastPopupLogin != nil {
		cp := *t.lastPopupLogin
		popupCopy = &cp
	}
	return TabInfo{
		ID: t.id, SessionID: t.sessionID, SurfaceID: t.surfaceID, WindowKey: t.windowKey, URL: t.url, Title: t.title, LocalPath: t.target.LocalPath,
		ActiveForUser: pool.userActiveID == t.id, ActiveForBot: pool.agentActiveID == t.id || len(t.leases) > 0,
		ActiveAgents: browserdata.SnapshotTabLeases(t.leases),
		Loaded:       t.loaded && t.handle != nil, Sleeping: t.slept && !t.loaded && t.handle == nil && !t.creating,
		Creating: t.creating, Viewport: t.viewport, LastPopupLogin: popupCopy,
	}, t.handle
}

// BrowserPageHandle 是内置浏览器底层真实 WebView 或无头测试 Fake 页面的最小抽象接口。
type BrowserPageHandle interface {
	Load(ctx context.Context, target webpage.ResolvedTarget) error
	URL() string
	Title() string
	IsLoading() bool
	CanGoBack() bool
	CanGoForward() bool
	SetAgentMode(agentActive bool)
	ReadSnapshot(ctx context.Context, req PageReadRequest) (PageSnapshot, error)
	Act(ctx context.Context, req ActRequest) (ActOutcome, error)
	SetViewport(ctx context.Context, vp ViewportSpec) error
	Screenshot(ctx context.Context) (ScreenshotResult, error)
	Close()
}

// AgentLockSyncPage 是可选页面锁态同步接口，由真实 WebView 句柄实现以驱动虚拟光标与防误触遮罩。
type AgentLockSyncPage interface {
	SyncAgentLock(state AgentLockState)
}

// QuickProbePage 是可选的高性能无回流轻探针接口，由真实 WebView 句柄实现以降低 WaitStable 轮询回流。
type QuickProbePage interface {
	ProbeStable(ctx context.Context) (QuickProbe, bool)
}

// MediaControlPage 是可选的页面音视频控制接口，用于杜绝隐藏/关闭后后台出声及标签页静音切换。
type MediaControlPage interface {
	PauseAndMuteMedia()
	RestoreHiddenMute()
	SetUserMuted(muted bool)
	IsAudible() bool
	IsAudioMuted() bool
}

// SessionStatePage 是可选的页面会话状态快照接口，供标签休眠前抓取后退栈与滚动位置。
type SessionStatePage interface {
	SessionState() ([]byte, error)
}

// 多智能体协作、墙检测、视口/快照/动作与起始页配置类型别名（与 browserdata 共享权威定义，零跨包复制）。
type (
	AgentActor          = browserdata.AgentActor
	AgentLease          = browserdata.AgentLease
	ActiveAgentEntry    = browserdata.ActiveAgentEntry
	AgentLockState      = browserdata.AgentLockState
	SessionPoolResolver = browserdata.SessionPoolResolver
	QuickProbe          = browserdata.QuickProbe
	SearchEnginePreset  = browserdata.SearchEnginePreset
	StartPageApp        = browserdata.StartPageApp
	StartPageBackground = browserdata.StartPageBackground
	StartPageConfig     = browserdata.StartPageConfig
	WallKind            = browserdata.WallKind
	WallInputSignal     = browserdata.WallInputSignal
	WallWidgetSignal    = browserdata.WallWidgetSignal
	WallSignals         = browserdata.WallSignals
	WallResult          = browserdata.WallResult
	InspectCapture      = browserdata.InspectCapture
	ViewportPreset      = browserdata.ViewportPreset
	ViewportSpec        = browserdata.ViewportSpec
	InteractiveElement  = browserdata.InteractiveElement
	PopupLoginResult    = browserdata.PopupLoginResult
	PageReadRequest     = browserdata.PageReadRequest
	DialogRecord        = browserdata.DialogRecord
	PageSnapshot        = browserdata.PageSnapshot
	ActRequest          = browserdata.ActRequest
	ActOutcome          = browserdata.ActOutcome
	ScreenshotResult    = browserdata.ScreenshotResult
	TabInfo             = browserdata.TabInfo
	BrowserPanelTabSnap = browserdata.BrowserPanelTabSnap
)

const (
	// MaxHiddenBrowserTabs 限制全应用非屏幕可见后台浏览器标签的同时保活数量。
	MaxHiddenBrowserTabs = browserdata.MaxHiddenBrowserTabs
	// BrowserTabIdleTTL 限制后台浏览器标签的最长空闲保活时长。
	BrowserTabIdleTTL = browserdata.BrowserTabIdleTTL

	LockPhaseActing   = browserdata.LockPhaseActing
	LockPhaseThinking = browserdata.LockPhaseThinking
	LockPhaseQueued   = browserdata.LockPhaseQueued

	WallNone         = browserdata.WallNone
	WallSignIn       = browserdata.WallSignIn
	WallVerification = browserdata.WallVerification

	ViewportResponsive = browserdata.ViewportResponsive
	ViewportDesktop    = browserdata.ViewportDesktop
	ViewportTablet     = browserdata.ViewportTablet
	ViewportMobile     = browserdata.ViewportMobile
	ViewportCustom     = browserdata.ViewportCustom

	MinCustomViewportWidth  = browserdata.MinCustomViewportWidth
	MaxCustomViewportWidth  = browserdata.MaxCustomViewportWidth
	MinCustomViewportHeight = browserdata.MinCustomViewportHeight
	MaxCustomViewportHeight = browserdata.MaxCustomViewportHeight
)

// PreparedOpenTab 保存 PrepareOpenTab 同步预留的标签页槽位状态，供后台协程完成建页。
type PreparedOpenTab struct {
	Info            TabInfo
	sessionID       string
	tabID           string
	target          webpage.ResolvedTarget
	fromAgent       bool
	hadHandle       bool
	createdNewTab   bool
	prevUserActive  string
	prevAgentActive string
	toEvict         []evictedTabHandle
	nextSleepDue    time.Time
}

// SetSessionPoolResolver 注册会话到共享浏览器标签池的路由解析器（如让子 Agent 共享父会话的浏览器标签池）。
func (m *BrowserManager) SetSessionPoolResolver(fn SessionPoolResolver) {
	if fn == nil {
		m.poolResolver.Store(nil)
		return
	}
	cp := fn
	m.poolResolver.Store(&cp)
}

// ResolveActor 解析调用方 sessionID 与可选显式 Agent 标识对应的共享标签池 ID 与规范化 AgentActor。
func (m *BrowserManager) ResolveActor(sessionID, explicitAgentID, explicitLabel string) (string, AgentActor) {
	rawSID := webpage.NormalizeSessionID(sessionID)
	poolSID := rawSID
	actor := AgentActor{ID: rawSID, ColorIndex: browserdata.AgentColorIndex(rawSID)}
	if ptr := m.poolResolver.Load(); ptr != nil && *ptr != nil {
		if resolvedPool, resolvedActor := (*ptr)(strings.TrimSpace(sessionID)); strings.TrimSpace(resolvedPool) != "" {
			poolSID = webpage.NormalizeSessionID(resolvedPool)
			if id := strings.TrimSpace(resolvedActor.ID); id != "" {
				actor.ID = id
			}
			if lbl := strings.TrimSpace(resolvedActor.Label); lbl != "" {
				actor.Label = lbl
			}
			actor.ColorIndex = browserdata.AgentColorIndex(actor.ID)
		}
	}
	if id := strings.TrimSpace(explicitAgentID); id != "" {
		actor.ID = id
		actor.ColorIndex = browserdata.AgentColorIndex(id)
	}
	if lbl := strings.TrimSpace(explicitLabel); lbl != "" {
		actor.Label = lbl
	}
	if actor.ID == "" {
		actor.ID = poolSID
		actor.ColorIndex = browserdata.AgentColorIndex(poolSID)
	}
	return poolSID, actor
}

func (m *BrowserManager) resolvePoolSID(sessionID string) string {
	poolSID, _ := m.ResolveActor(sessionID, "", "")
	return poolSID
}

type managedTab struct {
	id             string
	sessionID      string
	lease          webpage.Lease
	surfaceID      string
	windowKey      string
	mountSeq       uint64
	target         webpage.ResolvedTarget
	url            string
	title          string
	viewport       ViewportSpec
	handle         BrowserPageHandle
	loaded         bool
	slept          bool
	creating       bool
	createDone     chan struct{}
	gen            uint64
	lastTouched    int64
	seenAt         time.Time
	sessionState   []byte
	cachedFavicon  *ui.Bitmap
	opGate         chan struct{}
	leases         map[string]*AgentLease
	lastPushedLock browserdata.LockPushSig
	lastPopupLogin *PopupLoginResult
}

func (t *managedTab) clone() *managedTab {
	cp := *t
	if len(t.sessionState) > 0 {
		cp.sessionState = bytes.Clone(t.sessionState)
	}
	if t.lastPopupLogin != nil {
		p := *t.lastPopupLogin
		cp.lastPopupLogin = &p
	}
	if len(t.leases) > 0 {
		cp.leases = make(map[string]*AgentLease, len(t.leases))
		for k, v := range t.leases {
			if v != nil {
				lv := *v
				cp.leases[k] = &lv
			}
		}
	} else {
		// 租约清空后可能残留非 nil 空 map，必须显式归一为 nil，避免克隆快照与后续写入共享可变 map。
		cp.leases = nil
	}
	return &cp
}

func (t *managedTab) pageBinding(mountSeq uint64) webpage.PageBinding {
	seq := mountSeq
	if seq == 0 {
		seq = t.mountSeq
	}
	return webpage.PageBinding{
		Lease:      t.lease,
		SessionID:  t.sessionID,
		ResourceID: t.id,
		SurfaceID:  t.surfaceID,
		MountSeq:   seq,
	}
}

type sessionPool struct {
	sessionID         string
	tabs              []*managedTab
	userActiveID      string
	agentActiveID     string
	agentTabs         map[string]string
	surfaceActiveID   map[string]string
	surfaceWindowKeys map[string]string
	visibleSurfaces   map[string]bool
	lastTouched       int64
	restoredOnly      bool
}

func (p *sessionPool) clone() *sessionPool {
	cp := &sessionPool{
		sessionID: p.sessionID, userActiveID: p.userActiveID, agentActiveID: p.agentActiveID,
		agentTabs: maps.Clone(p.agentTabs), lastTouched: p.lastTouched, restoredOnly: p.restoredOnly,
	}
	clonePoolSurfaceMaps(cp, p)
	if cp.agentTabs == nil {
		cp.agentTabs = map[string]string{}
	}
	if len(p.tabs) > 0 {
		cp.tabs = make([]*managedTab, len(p.tabs))
		for i, t := range p.tabs {
			cp.tabs[i] = t.clone()
		}
	}
	return cp
}

type browserManagerState struct {
	epoch           uint64
	sessions        map[string]*sessionPool
	turnActive      map[string]bool
	agentLocks      map[string]AgentLockState
	approvedOrigins map[string]map[string]struct{}
	approvedFiles   map[string]map[string]struct{}
}

func isUnassignedBrowserSurface(surfaceID string) bool {
	s := strings.TrimSpace(surfaceID)
	return s == "" || s == webpage.BrowserPanelKind
}

func matchesSurfaceForOpen(existingSurf, reqSurf string, fromAgent bool) bool {
	if fromAgent || reqSurf == "" {
		return true
	}
	return existingSurf == reqSurf || isUnassignedBrowserSurface(existingSurf)
}

func findReusableTabForOpen(
	pool *sessionPool,
	normLease webpage.Lease,
	normActor AgentActor,
	surf, urlKey string,
	newTab, fromAgent bool,
) *managedTab {
	if pool == nil {
		return nil
	}
	for _, existing := range pool.tabs {
		if urlKey != "" && webpage.CanonicalURLKey(existing.url) == urlKey &&
			matchesSurfaceForOpen(existing.surfaceID, surf, fromAgent) &&
			(!normLease.Valid() || !existing.lease.Valid() || existing.lease == normLease) {
			return existing
		}
	}
	if newTab {
		return nil
	}
	if fromAgent {
		candID := firstNonEmptyString(pool.agentTabs[normActor.ID], pool.agentActiveID)
		if cand := findTab(pool, candID); cand != nil && !otherAgentOwnsManagedTab(cand, normActor.ID) &&
			(!normLease.Valid() || !cand.lease.Valid() || cand.lease == normLease) {
			return cand
		}
		return nil
	}
	candID := pool.userActiveID
	if surf != "" {
		candID = pool.activeIDForSurface(surf)
	}
	if cand := findTab(pool, candID); cand != nil &&
		(surf == "" || cand.surfaceID == surf || isUnassignedBrowserSurface(cand.surfaceID)) &&
		(!normLease.Valid() || !cand.lease.Valid() || cand.lease == normLease) {
		return cand
	}
	return nil
}

func otherAgentOwnsManagedTab(t *managedTab, actorID string) bool {
	if t == nil || len(t.leases) == 0 {
		return false
	}
	for id := range t.leases {
		if id != actorID {
			return true
		}
	}
	return false
}

func tabToInfoForSurface(pool *sessionPool, t *managedTab, surfaceID string) (TabInfo, BrowserPageHandle) {
	info, h := tabToInfo(pool, t)
	if surf := strings.TrimSpace(surfaceID); surf != "" {
		info.ActiveForUser = pool.activeIDForSurface(surf) == t.id
	}
	return info, h
}
