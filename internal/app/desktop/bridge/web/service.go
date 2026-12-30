// Package web 提供 Plume 桌面原生 WebView 宿主桥接层：统一承载零互斥锁安全预渲染沙箱（PreviewHost）、
// 持久化内置浏览器管理与驱动（BrowserManager / MyGoDriver）、本地 HTML 防 TOCTOU 协议、Chrome Cookie 同步与后台搜索池。
//
// service.go 定义零互斥锁桌面 WebView 宿主统一服务 Service 与 ServiceOptions：
// 管理插件租约、表面 MountSeq 递增与移窗回收、桥接回调派发、外链路由与全量关闭。
package web

import (
	"context"
	"maps"
	"math"
	"reflect"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/app/desktop/bridge/web/chromesync"
	webpage "plume/internal/app/desktop/bridge/web/page"
	webprev "plume/internal/app/desktop/bridge/web/preview"
	websearchrunner "plume/internal/app/desktop/bridge/web/search"
	webstorage "plume/internal/app/desktop/bridge/web/storage"
)

// ServiceOptions 显式注入桌面宿主与壳层回调，严禁在生产结构体中持有 *state.App。
type ServiceOptions struct {
	DataDir             string
	LifeCtx             func() context.Context
	MainWindow          func() *mygo.Window
	DefaultNewWebView   webpage.WebViewFactory
	HasAnyWindowFocused func() bool
	ResolveSessionCWD   func(sessionID string) string
	ActiveSessionID     func() string
	// IsSessionReadOnly 判定目标会话是否只读；为 nil 时 fail-closed 按只读拦截 plume.send。
	IsSessionReadOnly     func(sessionID string) bool
	SendSessionMessage    func(ctx context.Context, sessionID, text string) error
	OpenExternalURL       func(rawURL, sessionID string, forceExternal bool) error
	WriteClipboardImage   func(png []byte) error
	CallUI                func(ctx context.Context, fn func()) bool
	PostUI                func(fn func())
	OnPreviewChange       func(sessionID, snapshotID string)
	OnPreviewPublished    func(snap webprev.PreviewSnapshot)
	OnPreviewPage         func(sessionID, snapshotID string, ev webprev.PreviewPageEvent)
	PreviewTheme          func() PageTheme
	NewCheckWebView       CheckWebViewFactory
	OnBrowserChange       func()
	OnBrowserPageMeta     func(sessionID, tabID string)
	OnBrowserPopupLogin   func(sessionID, tabID string, res PopupLoginResult)
	OnOpenVerificationTab func(sessionID string, target webpage.ResolvedTarget)
	OnChromeSyncStatus    func(chromesync.ChromeSyncStatus)
	PageDriver            PageDriver
	ChromeCookieReader    chromesync.ChromeCookieReader
	Now                   func() time.Time
	PopupSettle           func(ctx context.Context, opener PopupOpener) (PageSnapshot, error)
}

type surfaceKey struct {
	lease     webpage.Lease
	surfaceID string
}

type surfaceEntry struct {
	mountSeq   uint64
	isPanel    bool
	synced     bool
	windowID   string
	popout     bool
	factoryPtr uintptr
	create     webpage.WebViewFactory
}

type localTokenEntry struct {
	token      string
	filePath   string
	binding    webpage.PageBinding
	boundPage  *mygo.Page
	policyOpts webpage.PolicyOptions
}

type serviceState struct {
	activeLeases  map[webpage.Lease]struct{}
	revokedLeases map[webpage.Lease]struct{}
	surfaces      map[surfaceKey]surfaceEntry
	localTokens   map[string]*localTokenEntry
}

func newServiceState() *serviceState {
	return &serviceState{
		activeLeases:  map[webpage.Lease]struct{}{},
		revokedLeases: map[webpage.Lease]struct{}{},
		surfaces:      map[surfaceKey]surfaceEntry{},
		localTokens:   map[string]*localTokenEntry{},
	}
}

func (s *serviceState) clone() *serviceState {
	out := &serviceState{
		activeLeases:  maps.Clone(s.activeLeases),
		revokedLeases: maps.Clone(s.revokedLeases),
		surfaces:      maps.Clone(s.surfaces),
		localTokens:   maps.Clone(s.localTokens),
	}
	if out.activeLeases == nil {
		out.activeLeases = map[webpage.Lease]struct{}{}
	}
	if out.revokedLeases == nil {
		out.revokedLeases = map[webpage.Lease]struct{}{}
	}
	if out.surfaces == nil {
		out.surfaces = map[surfaceKey]surfaceEntry{}
	}
	if out.localTokens == nil {
		out.localTokens = map[string]*localTokenEntry{}
	}
	return out
}

// Service 收归预览沙箱、持久化内置浏览器、Chrome Cookie 同步与后台搜索池的桌面 WebView 宿主服务。
type Service struct {
	opts            ServiceOptions
	lifeCtx         context.Context
	lifeCancel      context.CancelFunc
	closed          atomic.Bool
	st              atomic.Pointer[serviceState]
	driver          PageDriver
	ownedDriver     *MyGoDriver
	previewStore    *webprev.PreviewStore
	previewHost     *webprev.PreviewHost
	browserSettings *webstorage.BrowserSettingsStore
	browserTabs     *webstorage.BrowserTabsStore
	browserMgr      *BrowserManager
	browserSyncer   *chromesync.ChromeSyncer
	cleanupIndexErr atomic.Pointer[error]
	searchRunner    *websearchrunner.Runner
}

// NewService 创建桌面 WebView 宿主统一服务实例。
func NewService(opts ServiceOptions) *Service {
	baseCtx := context.Background()
	if opts.LifeCtx != nil {
		if c := opts.LifeCtx(); c != nil {
			baseCtx = c
		}
	}
	lifeCtx, lifeCancel := context.WithCancel(baseCtx)
	svc := &Service{
		opts:            opts,
		lifeCtx:         lifeCtx,
		lifeCancel:      lifeCancel,
		previewStore:    webprev.NewPreviewStore(opts.DataDir),
		browserSettings: webstorage.NewBrowserSettingsStore(opts.DataDir),
		browserTabs:     webstorage.NewBrowserTabsStore(opts.DataDir),
	}
	svc.st.Store(newServiceState())
	if opts.PageDriver != nil {
		svc.driver = opts.PageDriver
	} else {
		drv := NewMyGoDriver(svc)
		svc.ownedDriver = drv
		svc.driver = drv
	}
	svc.previewHost = webprev.NewPreviewHost(webprev.HostOptions{
		Registry: svc, Store: svc.previewStore, LifeCtx: svc.lifeCtx, NewPreviewPage: svc.driver.NewPreviewPage,
		EnsureProtocols: RegisterProtocols, DefaultNewWebView: opts.DefaultNewWebView,
		Now: opts.Now, ResolveSessionCWD: opts.ResolveSessionCWD,
		OnPreviewPublished: opts.OnPreviewPublished, OnPreviewPage: opts.OnPreviewPage,
		PageTheme: svc.pageTheme, DataDir: opts.DataDir,
	})
	if opts.OnPreviewChange != nil {
		svc.previewStore.SetOnChange(opts.OnPreviewChange)
	}
	svc.browserMgr = NewBrowserManager(svc, svc.driver, svc.browserSettings)
	svc.browserMgr.AttachTabsStore(svc.browserTabs)
	if opts.OnBrowserChange != nil {
		svc.browserMgr.SetOnChange(opts.OnBrowserChange)
	}
	if svc.ownedDriver != nil {
		svc.ownedDriver.SetApprovedOriginChecker(svc.browserMgr.IsOriginApproved)
	}
	svc.browserSyncer = chromesync.NewChromeSyncer(opts.ChromeCookieReader, svc.driver)
	if opts.OnChromeSyncStatus != nil {
		svc.browserSyncer.SetOnStatus(opts.OnChromeSyncStatus)
	}
	svc.initChromeCleanupIndex()
	svc.searchRunner = websearchrunner.NewRunner(svc.searchRunnerDeps())
	return svc
}

// PreviewStore 返回交互网页预览持久化存储。
func (s *Service) PreviewStore() *webprev.PreviewStore { return s.previewStore }

// PreviewHost 返回交互网页沙箱 WebView 宿主控制器。
func (s *Service) PreviewHost() *webprev.PreviewHost { return s.previewHost }

// BrowserSettings 返回内置浏览器持久化配置存储。
func (s *Service) BrowserSettings() *webstorage.BrowserSettingsStore { return s.browserSettings }

// BrowserManager 返回内置浏览器多会话标签页与审批管理器。
func (s *Service) BrowserManager() *BrowserManager { return s.browserMgr }

// ChromeSyncer 返回 macOS Chrome Cookie 单向同步调度器。
func (s *Service) ChromeSyncer() *chromesync.ChromeSyncer { return s.browserSyncer }

// SearchRunner 返回 2 槽后台 WebView 搜索与动态页渲染执行器。
func (s *Service) SearchRunner() *websearchrunner.Runner { return s.searchRunner }

// PageDriver 返回当前生效的页面驱动。
func (s *Service) PageDriver() PageDriver { return s.driver }

// PoolStats 返回当前预览活跃 WebView 池的实时占用与硬上限统计。
func (s *Service) PoolStats() webprev.PoolStats {
	if s == nil || s.previewHost == nil {
		return webprev.PoolStats{MaxChatCards: webprev.MaxActiveChatCardWebViews, MaxPanels: webprev.MaxActivePanelWebViews}
	}
	return s.previewHost.PoolStats()
}

func (s *Service) now() time.Time {
	if s != nil && s.opts.Now != nil {
		return s.opts.Now()
	}
	return time.Now()
}

func (s *Service) loadState() *serviceState {
	if cur := s.st.Load(); cur != nil {
		return cur
	}
	return newServiceState()
}

func (s *Service) mutate(fn func(next *serviceState) bool) {
	for {
		cur := s.st.Load()
		base := newServiceState()
		if cur != nil {
			base = cur.clone()
		}
		if !fn(base) {
			return
		}
		if s.st.CompareAndSwap(cur, base) {
			return
		}
	}
}

// RegisterLease 登记一个有效的活跃插件实例租约；已显式撤销的旧租约不可复活。
func (s *Service) RegisterLease(lease webpage.Lease) bool {
	norm := lease.Normalize()
	if s == nil || s.closed.Load() || !norm.Valid() {
		return false
	}
	ok := false
	s.mutate(func(next *serviceState) bool {
		ok = false
		if _, revoked := next.revokedLeases[norm]; revoked {
			return false
		}
		next.activeLeases[norm] = struct{}{}
		ok = true
		return true
	})
	return ok
}

// IsLeaseActive 报告给定 (PluginID, InstanceGen) 租约当前是否有效且未被撤销。
func (s *Service) IsLeaseActive(lease webpage.Lease) bool {
	norm := lease.Normalize()
	if s == nil || s.closed.Load() || !norm.Valid() {
		return false
	}
	st := s.loadState()
	_, revoked := st.revokedLeases[norm]
	_, active := st.activeLeases[norm]
	return !revoked && active
}

// IsLeaseRevoked 以纯只读方式报告给定租约是否无效、服务已关闭或已被撤销（不写入 activeLeases）。
func (s *Service) IsLeaseRevoked(lease webpage.Lease) bool {
	norm := lease.Normalize()
	if s == nil || s.closed.Load() || !norm.Valid() {
		return true
	}
	_, revoked := s.loadState().revokedLeases[norm]
	return revoked
}

// EnsureSurfaceMountSeq 确保指定租约与表面已登记至少为 1 的 MountSeq。
func (s *Service) EnsureSurfaceMountSeq(lease webpage.Lease, surfaceID string, isPanel bool) uint64 {
	norm := lease.Normalize()
	surf := strings.TrimSpace(surfaceID)
	if s == nil || s.closed.Load() || !norm.Valid() || surf == "" {
		return 0
	}
	key := surfaceKey{lease: norm, surfaceID: surf}
	var seq uint64
	s.mutate(func(next *serviceState) bool {
		seq = 0
		if _, revoked := next.revokedLeases[norm]; revoked {
			return false
		}
		next.activeLeases[norm] = struct{}{}
		if cur, ok := next.surfaces[key]; ok && cur.mountSeq > 0 {
			seq = cur.mountSeq
			return false
		}
		next.surfaces[key] = surfaceEntry{mountSeq: 1, isPanel: isPanel}
		seq = 1
		return true
	})
	return seq
}

// CurrentSurfaceMountSeq 返回指定租约与表面当前的最新 MountSeq（租约失效或未登记返回 0）。
func (s *Service) CurrentSurfaceMountSeq(lease webpage.Lease, surfaceID string) uint64 {
	norm := lease.Normalize()
	surf := strings.TrimSpace(surfaceID)
	if s == nil || s.closed.Load() || !norm.Valid() || surf == "" {
		return 0
	}
	st := s.loadState()
	if _, revoked := st.revokedLeases[norm]; revoked {
		return 0
	}
	if _, active := st.activeLeases[norm]; !active {
		return 0
	}
	return st.surfaces[surfaceKey{lease: norm, surfaceID: surf}].mountSeq
}

// BumpSurfaceMountSeq 递增指定租约与表面的 MountSeq、更新移窗工厂，
// 立即销毁该表面上所有旧 MountSeq 句柄并失效旧协议令牌与回调。
func (s *Service) BumpSurfaceMountSeq(
	lease webpage.Lease, surfaceID string, isPanel bool,
	windowID string, popout bool, newWebView webpage.WebViewFactory,
) uint64 {
	var ptr uintptr
	if newWebView != nil {
		ptr = reflect.ValueOf(newWebView).Pointer()
	}
	seq, _ := s.syncSurfaceMountSeq(lease, surfaceID, isPanel, 0, windowID, popout, true, ptr, newWebView)
	return seq
}

// SyncSurfaceMountSeq 同步指定租约与表面的窗口归属及 WebView 工厂：
// 首次挂载登记至少为 max(1, minSeq) 的 MountSeq；窗口、弹出态或工厂切换时递增 MountSeq 并立即失效旧句柄与旧令牌。
func (s *Service) SyncSurfaceMountSeq(
	lease webpage.Lease, surfaceID string, isPanel bool, minSeq uint64,
	windowID string, popout bool, newWV func(mygo.WebViewOptions) *mygo.WebView,
) (uint64, bool) {
	var ptr uintptr
	var create webpage.WebViewFactory
	if newWV != nil {
		ptr = reflect.ValueOf(newWV).Pointer()
		create = func(opts mygo.WebViewOptions) (*mygo.WebView, error) {
			if wv := newWV(opts); wv != nil {
				return wv, nil
			}
			return nil, webpage.ErrDriverUnavailable
		}
	}
	return s.syncSurfaceMountSeq(lease, surfaceID, isPanel, minSeq, windowID, popout, false, ptr, create)
}

func (s *Service) syncSurfaceMountSeq(
	lease webpage.Lease, surfaceID string, isPanel bool, minSeq uint64,
	windowID string, popout, forceBump bool, ptr uintptr, create webpage.WebViewFactory,
) (uint64, bool) {
	norm := lease.Normalize()
	surf := strings.TrimSpace(surfaceID)
	winID := strings.TrimSpace(windowID)
	if s == nil || s.closed.Load() || !norm.Valid() || surf == "" {
		return 0, false
	}
	key := surfaceKey{lease: norm, surfaceID: surf}
	var seq uint64
	var changed, promoted bool
	s.mutate(func(next *serviceState) bool {
		seq, changed, promoted = 0, false, false
		if _, revoked := next.revokedLeases[norm]; revoked {
			return false
		}
		next.activeLeases[norm] = struct{}{}
		prev, existed := next.surfaces[key]
		switch {
		case forceBump:
			seq, changed = max(prev.mountSeq, minSeq)+1, true
		case !existed || (!prev.synced && prev.popout == popout):
			seq = max(uint64(1), max(prev.mountSeq, minSeq))
			// 首次主窗 UI 同步若把未同步表面从 EnsureSurfaceMountSeq 晋升到更高 minSeq，保持句柄存活并同步晋升绑定。
			promoted = existed && !prev.synced && !prev.popout && !popout && seq > prev.mountSeq
		case prev.popout != popout ||
			((prev.windowID != "" || winID != "") && prev.windowID != winID) ||
			(prev.windowID == "" && winID == "" && prev.factoryPtr != ptr):
			// 因为 Manager 已作为唯一单调 MountSeq 分配源，调用方传入更高 minSeq 时直接采用不再二次 +1。
			seq, changed = max(minSeq, prev.mountSeq+1), true
		default:
			seq = max(prev.mountSeq, minSeq)
			if seq == prev.mountSeq && prev.isPanel == isPanel && prev.factoryPtr == ptr {
				return false
			}
			// 同窗同弹出态同工厂下关闭并重开面板导致 minSeq 单调前进时，保持主窗活页存活并同步晋升绑定。
			promoted = seq > prev.mountSeq
		}
		if changed || promoted {
			for tok, entry := range next.localTokens {
				if entry.binding.Lease == norm && entry.binding.SurfaceID == surf && entry.binding.MountSeq < seq {
					if changed {
						delete(next.localTokens, tok)
					} else {
						cp := *entry
						cp.binding.MountSeq = seq
						next.localTokens[tok] = &cp
					}
				}
			}
		}
		next.surfaces[key] = surfaceEntry{mountSeq: seq, isPanel: isPanel, synced: true, windowID: winID, popout: popout, factoryPtr: ptr, create: create}
		return true
	})
	if changed {
		if s.previewHost != nil {
			s.previewHost.InvalidateSurfaceMountSeq(norm, surf, seq)
		}
		if s.browserMgr != nil {
			s.browserMgr.invalidateSurfaceMountSeq(norm, surf, seq)
		}
	} else if promoted {
		if s.previewHost != nil {
			s.previewHost.PromoteSurfaceMountSeq(norm, surf, seq)
		}
		if s.browserMgr != nil {
			s.browserMgr.promoteSurfaceMountSeq(norm, surf, seq)
		}
	}
	return seq, changed
}

// ResolveSurfaceFactory 返回指定租约与表面绑定的 WebView 创建工厂及当前 MountSeq，未登记或未自定义时回落默认工厂。
func (s *Service) ResolveSurfaceFactory(lease webpage.Lease, surfaceID string) (webpage.WebViewFactory, uint64) {
	st := s.loadState()
	key := surfaceKey{lease: lease.Normalize(), surfaceID: strings.TrimSpace(surfaceID)}
	if entry, ok := st.surfaces[key]; ok {
		if entry.create != nil {
			return entry.create, entry.mountSeq
		}
		return s.opts.DefaultNewWebView, entry.mountSeq
	}
	return s.opts.DefaultNewWebView, 0
}

// RevokeLease 仅撤销精确匹配 (PluginID, InstanceGen) 的租约与资源句柄，绝不误伤其他租约。
func (s *Service) RevokeLease(lease webpage.Lease) {
	norm := lease.Normalize()
	if s == nil || !norm.Valid() {
		return
	}
	s.mutate(func(next *serviceState) bool {
		delete(next.activeLeases, norm)
		next.revokedLeases[norm] = struct{}{}
		for k := range next.surfaces {
			if k.lease == norm {
				delete(next.surfaces, k)
			}
		}
		for tok, entry := range next.localTokens {
			if entry.binding.Lease == norm {
				delete(next.localTokens, tok)
			}
		}
		return true
	})
	if s.previewHost != nil {
		s.previewHost.RevokeLease(norm)
	}
	if s.browserMgr != nil {
		s.browserMgr.revokeLease(norm)
	}
}

// RevokePlugin 撤销指定插件 ID 下的全部活跃租约、表面映射、本地令牌与底层 WebView 句柄。
func (s *Service) RevokePlugin(pluginID string) {
	s.RevokePluginBefore(pluginID, math.MaxUint64)
}

// RevokePluginBefore 仅撤销插件实例代际 <= maxInstanceGen 的活跃租约、表面映射、本地令牌与底层句柄，
// 防止异步停用回调误伤随后重启用产生的新代际页面与标签。
func (s *Service) RevokePluginBefore(pluginID string, maxInstanceGen uint64) {
	pid := strings.TrimSpace(pluginID)
	if s == nil || pid == "" {
		return
	}
	s.revokePluginStateBefore(pid, maxInstanceGen)
	var detached []webpage.Lease
	if s.previewHost != nil {
		detached = append(detached, s.previewHost.RevokePluginBefore(pid, maxInstanceGen)...)
	}
	if s.browserMgr != nil {
		detached = append(detached, s.browserMgr.revokePluginBefore(pid, maxInstanceGen)...)
	}
	s.recordRevokedPositiveLeases(detached)
}

// OnSessionDeleted 级联清理指定会话的预览快照、浏览器标签、本地令牌与窗口工厂。
func (s *Service) OnSessionDeleted(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if s == nil || sid == "" {
		return
	}
	s.RevokeLocalHTMLBySession(sid)
	if s.previewStore != nil {
		snaps := s.previewStore.ListForSession(sid)
		ids := make([]string, 0, len(snaps))
		for _, snap := range snaps {
			ids = append(ids, snap.ID)
		}
		if s.previewHost != nil {
			s.previewHost.DisposeSnapshots(ids...)
		}
		_ = s.previewStore.DeleteSession(sid)
	}
	if s.browserMgr != nil {
		s.browserMgr.OnSessionDeleted(sid)
	}
	if s.ownedDriver != nil {
		s.ownedDriver.ClearSessionFactory(sid)
	}
}

// Close 停止后台搜索与同步、撤销全部租约与本地令牌并销毁全部 WebView 句柄。
func (s *Service) Close() {
	if s == nil || !s.closed.CompareAndSwap(false, true) {
		return
	}
	if activeService.Load() == s {
		activeService.CompareAndSwap(s, nil)
	}
	if s.lifeCancel != nil {
		s.lifeCancel()
	}
	if s.searchRunner != nil {
		s.searchRunner.Close()
	}
	if s.browserSyncer != nil {
		s.browserSyncer.Stop()
	}
	if s.browserMgr != nil {
		// 必须先冻结并同步刷出当前有效标签快照，再 CloseAll 清空内存会话池，严防退出时写空 tabs.json。
		s.browserMgr.FlushAndStopTabsPersistence()
		s.browserMgr.CloseAll()
	}
	if s.previewHost != nil {
		s.previewHost.DisposeAll()
	}
	s.mutate(func(next *serviceState) bool {
		for lease := range next.activeLeases {
			next.revokedLeases[lease] = struct{}{}
		}
		next.activeLeases = map[webpage.Lease]struct{}{}
		next.surfaces = map[surfaceKey]surfaceEntry{}
		next.localTokens = map[string]*localTokenEntry{}
		return true
	})
	if s.driver != nil {
		s.driver.Close()
	}
}

// IsPanelSurface 报告指定租约与表面是否登记为侧栏面板表面（非对话正文内嵌页）。
func (s *Service) IsPanelSurface(lease webpage.Lease, surfaceID string) bool {
	if s == nil {
		return false
	}
	key := surfaceKey{lease: lease.Normalize(), surfaceID: strings.TrimSpace(surfaceID)}
	return s.loadState().surfaces[key].isPanel
}

// ReleaseTemporarySurface 原子删除未同步且 MountSeq 仍匹配的临时预览表面登记项。
func (s *Service) ReleaseTemporarySurface(binding webpage.PageBinding) {
	key := surfaceKey{lease: binding.Lease, surfaceID: binding.SurfaceID}
	s.mutate(func(next *serviceState) bool {
		entry := next.surfaces[key]
		if entry.mountSeq != binding.MountSeq || entry.synced {
			return false
		}
		delete(next.surfaces, key)
		return true
	})
}

func (s *Service) revokePluginStateBefore(pid string, maxInstanceGen uint64) {
	s.mutate(func(next *serviceState) bool {
		changed := false
		for lease := range next.activeLeases {
			if lease.PluginID == pid && lease.InstanceGen <= maxInstanceGen {
				delete(next.activeLeases, lease)
				// 仅永久封禁单调运行实例代际，保证停用后重启用产生的新代际可正常使用。
				if lease.InstanceGen > 0 {
					next.revokedLeases[lease] = struct{}{}
				}
				changed = true
			}
		}
		for k := range next.surfaces {
			if k.lease.PluginID == pid && k.lease.InstanceGen <= maxInstanceGen {
				if k.lease.InstanceGen > 0 {
					next.revokedLeases[k.lease] = struct{}{}
				}
				delete(next.surfaces, k)
				changed = true
			}
		}
		for tok, entry := range next.localTokens {
			if entry.binding.Lease.PluginID == pid && entry.binding.Lease.InstanceGen <= maxInstanceGen {
				if entry.binding.Lease.InstanceGen > 0 {
					next.revokedLeases[entry.binding.Lease] = struct{}{}
				}
				delete(next.localTokens, tok)
				changed = true
			}
		}
		return changed
	})
}

func (s *Service) recordRevokedPositiveLeases(leases []webpage.Lease) {
	if s == nil || len(leases) == 0 {
		return
	}
	s.mutate(func(next *serviceState) bool {
		changed := false
		for _, raw := range leases {
			if norm := raw.Normalize(); norm.Valid() && norm.InstanceGen > 0 {
				delete(next.activeLeases, norm)
				if _, exists := next.revokedLeases[norm]; !exists {
					next.revokedLeases[norm] = struct{}{}
					changed = true
				}
			}
		}
		return changed
	})
}
