// browser_page.go 实现内置浏览器单页原生 WebView 句柄 browserPage：
// 权限全拒、15s 崩溃自动重载、Windows 安全打开 DevTools、元素检视、DOM 快照、动作执行与 CaptureGate 防死锁截图。
package web

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/extensions/browserdata"
)

const (
	crashAutoReloadWindow      = 15 * time.Second
	visibleScreenshotTimeout   = 8 * time.Second
	hiddenWinScreenshotTimeout = 2 * time.Second
	emptyScreenshotMaxRetries  = 4
	emptyScreenshotRetryStep   = 120 * time.Millisecond
)

type browserPageState struct {
	sessionID                                               string
	surfaceID                                               string
	policyOpts                                              webpage.PolicyOptions
	lastURL, lastTitle, localToken                          string
	agentMode, agentModeSynced                              bool
	lockState                                               AgentLockState
	lastBlockedNav                                          string
	crashed, inspectOn                                      bool
	lastCrashAt                                             time.Time
	loading, canGoBack, canGoForward                        bool
	lastPopupLogin                                          *PopupLoginResult
	mountSeq                                                uint64
	viewport                                                ViewportSpec
	containerW                                              float32
	lastAppliedZoom                                         float64
	scaleApplied                                            bool
	scrollChromeJSON, scrollChromePushed                    string
	favicon                                                 *ui.Bitmap
	faviconOrigin, loadError, loadErrorURL, redirectLoopURL string
	redirectLoopBlocked                                     bool
	autoNavTimes                                            []time.Time
	sec                                                     *browserPageSecurityState
}

type browserPage struct {
	driver                          *MyGoDriver
	svc                             *Service
	binding                         webpage.PageBinding
	wv                              *mygo.WebView
	st                              atomic.Pointer[browserPageState]
	mounted, offscreenMount, closed atomic.Bool
	audible, userMuted, hiddenMuted atomic.Bool
	lockPushPending                 atomic.Pointer[string]
	lockPushBusy                    atomic.Bool
	metaSyncGen                     atomic.Uint64
	closeOnce                       sync.Once
	stopCh                          chan struct{}
	routeWakeCh                     chan struct{}
	captureGate                     webpage.CaptureGate
	captureFn                       func() ([]byte, error)
	zoomApplyFn                     func(float64)
	liveURLFn                       func() string
	evalFn                          func(context.Context, string) (any, error)
	offs                            []func()
}

func newBrowserPage(
	driver *MyGoDriver, svc *Service, binding webpage.PageBinding, wv *mygo.WebView,
	lastURL, lastTitle string, polOpts webpage.PolicyOptions, fromAgent bool,
) *browserPage {
	normBind := binding.Normalize()
	initURL := strings.TrimSpace(lastURL)
	if webpage.IsBlankOrUncommittedURL(initURL) {
		initURL = ""
	}
	bp := &browserPage{
		driver:      driver,
		svc:         svc,
		binding:     normBind,
		wv:          wv,
		stopCh:      make(chan struct{}),
		routeWakeCh: make(chan struct{}, 1),
	}
	bp.st.Store(&browserPageState{
		sessionID: normBind.SessionID, surfaceID: normBind.SurfaceID, policyOpts: polOpts, lastURL: initURL, lastTitle: lastTitle,
		agentMode: fromAgent, mountSeq: normBind.MountSeq,
		viewport: browserdata.NormalizeViewport(ViewportSpec{}), lastAppliedZoom: 1.0,
	})
	return bp
}

func (p *browserPage) loadState() browserPageState {
	if s := p.st.Load(); s != nil {
		return *s
	}
	return browserPageState{}
}

func (p *browserPage) updateState(fn func(*browserPageState)) browserPageState {
	for {
		cur := p.st.Load()
		var next browserPageState
		if cur != nil {
			next = *cur
		}
		fn(&next)
		if p.st.CompareAndSwap(cur, &next) {
			return next
		}
	}
}

func (p *browserPage) wireEvents() {
	pg := p.wv.Page()
	if pg == nil {
		return
	}
	p.wireSecurityHandlers(pg)
	pg.SetWindowOpenHandler(p.handleWindowOpen)

	p.offs = append(p.offs,
		pg.OnWillNavigate(func(e *mygo.NavigateEvent) {
			if e == nil {
				return
			}
			allowed, loopTripped, reason := p.evaluateWillNavigate(e.URL, e.UserInitiated, time.Now())
			if !allowed {
				e.PreventDefault()
				if loopTripped {
					pg.Stop()
				}
				if loopTripped || reason != "" {
					p.notifyUI()
				}
			}
		}),
		pg.OnDidNavigate(func(u string) {
			p.handleDidNavigate(u, pg.CanGoBack(), pg.CanGoForward())
		}),
		pg.OnPageTitleUpdated(func(e *mygo.TitleEvent) {
			if e != nil {
				p.syncPageRoute(pg, e.Title)
				p.wakeRouteSync()
			}
		}),
		pg.OnAudibleChanged(func(a bool) {
			if p.audible.Swap(a) != a {
				p.notifyUI()
			}
		}),
		pg.OnDidFinishLoad(func() {
			applied, metaChanged := p.handleDidFinishLoadWithURL(pg.URL(), pg.CanGoBack(), pg.CanGoForward())
			if !applied {
				return
			}
			st := p.loadState()
			if st.agentMode {
				p.evalAsyncWithTimeout("window.__plumeBrowserSetMode && window.__plumeBrowserSetMode(true)", 1500*time.Millisecond)
				p.updateState(func(s *browserPageState) { s.agentModeSynced = true })
			}
			if st.lockState.Locked {
				p.pushLockOverlayAsync(st.lockState)
			}
			p.applyEffectiveZoom(true, true)
			p.pushScrollChromeAsync(true)
			p.schedulePageMetaAndFaviconSync()
			p.wakeRouteSync()
			if metaChanged {
				p.notifyMetaUI()
				return
			}
			p.notifyUI()
		}),
		pg.OnDidFailLoad(func(loadErr *mygo.LoadError) {
			if p.recordLoadFailure(loadErr) {
				back, fwd := pg.CanGoBack(), pg.CanGoForward()
				p.updateState(func(s *browserPageState) {
					s.canGoBack = back
					s.canGoForward = fwd
				})
				p.notifyUI()
			}
		}),
		pg.OnRenderProcessGone(func(_ string) {
			now := time.Now()
			if p.svc != nil {
				now = p.svc.now()
			}
			var canAutoReload bool
			p.updateState(func(s *browserPageState) {
				canAutoReload = s.lastCrashAt.IsZero() || now.Sub(s.lastCrashAt) > crashAutoReloadWindow
				s.lastCrashAt = now
				s.loading = canAutoReload
				s.crashed = !canAutoReload
			})
			if canAutoReload {
				pg.Reload()
			}
			p.notifyUI()
		}),
	)
	if !hasCommittedTarget(p.loadState()) || !webpage.IsBlankOrUncommittedURL(pg.URL()) {
		back, fwd, initLoading := pg.CanGoBack(), pg.CanGoForward(), pg.IsLoading()
		p.updateState(func(s *browserPageState) {
			s.canGoBack = back
			s.canGoForward = fwd
			s.loading = initLoading
		})
	}
	p.startRouteSyncLoop(pg)
}

// applyPageURL 将合法非空白、非本地协议 URL 写入状态，并在跨源时清理旧站点 Favicon；返回是否发生可见变更。
func applyPageURL(s *browserPageState, rawURL string) bool {
	u := strings.TrimSpace(rawURL)
	if webpage.IsBlankOrUncommittedURL(u) || strings.HasPrefix(u, webpage.LocalScheme+"://") {
		return false
	}
	changed := false
	if s.lastURL != u {
		s.lastURL = u
		changed = true
	}
	if nextOrigin := pageOriginKey(u); nextOrigin != "" && s.faviconOrigin != "" && s.faviconOrigin != nextOrigin {
		s.favicon = nil
		s.faviconOrigin = ""
		changed = true
	}
	return changed
}

func (p *browserPage) activePage() *mygo.Page {
	if p == nil || p.closed.Load() || p.wv == nil || p.wv.IsDestroyed() {
		return nil
	}
	return p.wv.Page()
}

func (p *browserPage) handleDidNavigate(rawURL string, back, fwd bool) {
	if p == nil || p.closed.Load() {
		return
	}
	u := strings.TrimSpace(rawURL)
	if webpage.IsBlankOrUncommittedURL(u) {
		// 因为建页先以 about:blank 占位再 LoadURL，所以已有真实目标时必须忽略迟到的空白导航回调。
		if !hasCommittedTarget(p.loadState()) {
			p.updateState(func(s *browserPageState) {
				s.canGoBack = back
				s.canGoForward = fwd
			})
		}
		return
	}
	metaChanged := false
	p.metaSyncGen.Add(1)
	p.updateState(func(s *browserPageState) {
		resetNavErrorState(s, u)
		metaChanged = applyPageURL(s, u)
		s.agentModeSynced = false
		s.crashed = false
		s.canGoBack = back
		s.canGoForward = fwd
	})
	p.wakeRouteSync()
	if metaChanged {
		p.notifyMetaUI()
		return
	}
	p.notifyUI()
}

func (p *browserPage) handleDidFinishLoadWithURL(curURL string, back, fwd bool) (applied bool, metaChanged bool) {
	if p == nil || p.closed.Load() {
		return false, false
	}
	u := strings.TrimSpace(curURL)
	// 初始 about:blank / about:srcdoc 占位页完成加载时，若已有真实目标则绝不提前清 loading 或推空态。
	if webpage.IsBlankOrUncommittedURL(u) && hasCommittedTarget(p.loadState()) {
		return false, false
	}
	p.updateState(func(s *browserPageState) {
		s.loading = false
		s.canGoBack = back
		s.canGoForward = fwd
		metaChanged = applyPageURL(s, u)
	})
	return true, metaChanged
}

func (p *browserPage) WebView() *mygo.WebView { return p.wv }
func (p *browserPage) IsCrashed() bool        { return p.loadState().crashed }
func (p *browserPage) TabID() string          { return p.binding.ResourceID }
func (p *browserPage) Title() string          { return p.loadState().lastTitle }
func (p *browserPage) IsLoading() bool        { return p.loadState().loading }
func (p *browserPage) CanGoBack() bool        { return p.loadState().canGoBack }
func (p *browserPage) CanGoForward() bool     { return p.loadState().canGoForward }
func (p *browserPage) StopLoading()           { p.StopLoadingNonBlocking() }
func (p *browserPage) IsClosed() bool {
	return p == nil || p.closed.Load() || (p.wv != nil && p.wv.IsDestroyed())
}

func (p *browserPage) SessionID() string {
	if sid := strings.TrimSpace(p.loadState().sessionID); sid != "" {
		return sid
	}
	return p.binding.SessionID
}

func (p *browserPage) currentBinding() webpage.PageBinding {
	st := p.loadState()
	b := p.binding
	if sid := strings.TrimSpace(st.sessionID); sid != "" {
		b.SessionID = sid
	}
	if surf := strings.TrimSpace(st.surfaceID); surf != "" {
		b.SurfaceID = surf
	}
	if st.mountSeq > 0 {
		b.MountSeq = st.mountSeq
	}
	return b
}

func (p *browserPage) rebindSurface(surfaceID string, mountSeq uint64) {
	surf := strings.TrimSpace(surfaceID)
	p.updateState(func(s *browserPageState) {
		if surf != "" {
			s.surfaceID = surf
		}
		if mountSeq > 0 {
			s.mountSeq = mountSeq
		}
	})
}

func (p *browserPage) promoteMountSeq(seq uint64) {
	p.updateState(func(s *browserPageState) {
		if seq > s.mountSeq {
			s.mountSeq = seq
		}
	})
}

func (p *browserPage) RecoverCrash() {
	p.updateState(func(s *browserPageState) {
		s.crashed = false
		s.loading = true
	})
	if pg := p.activePage(); pg != nil {
		pg.Reload()
	}
	p.wakeRouteSync()
	p.notifyUI()
}

func (p *browserPage) ToggleDevTools() {
	pg := p.activePage()
	if pg == nil {
		return
	}
	if runtime.GOOS == "windows" {
		pg.OpenDevTools()
		return
	}
	pg.ToggleDevTools()
}

func (p *browserPage) SetInspectMode(on bool) {
	p.updateState(func(s *browserPageState) { s.inspectOn = on })
	p.evalAsyncWithTimeout(fmt.Sprintf("window.__plumeSetInspect && window.__plumeSetInspect(%t)", on), 2*time.Second)
}

func (p *browserPage) PopInspectCapture(ctx context.Context) (*InspectCapture, bool) {
	var capData InspectCapture
	ok, err := p.evalJSON(ctx, "window.__plumePopInspect ? window.__plumePopInspect() : ''", &capData)
	if err != nil || !ok {
		return nil, false
	}
	p.updateState(func(s *browserPageState) { s.inspectOn = false })
	return &capData, true
}

func (p *browserPage) Load(_ context.Context, target webpage.ResolvedTarget) error {
	pg := p.wv.Page()
	if pg == nil {
		return webpage.ErrDriverUnavailable
	}
	oldTok := ""
	var polOpts webpage.PolicyOptions
	curSID := p.SessionID()
	if p.svc != nil {
		polOpts = p.svc.policyOptionsFor(curSID, target.AllowedRoots)
	}
	p.updateState(func(s *browserPageState) {
		oldTok = s.localToken
		s.localToken = ""
		s.lastURL = target.URL
		s.lastBlockedNav = ""
		s.crashed = false
		resetLoadState(s)
		if p.svc == nil {
			polOpts = s.policyOpts
			polOpts.ExtraRoots = append([]string(nil), target.AllowedRoots...)
		}
		s.policyOpts = polOpts
	})
	if oldTok != "" && p.svc != nil {
		p.svc.RevokeLocalHTMLToken(oldTok)
	}
	navURL := target.URL
	newTok := ""
	if target.Kind == webpage.TargetLocalHTML && target.LocalPath != "" {
		if p.svc == nil {
			return webpage.ErrInvalidLocalHTML
		}
		binding := p.currentBinding()
		tok, localURL := p.svc.RegisterLocalHTML(binding, target.LocalPath, pg, polOpts)
		if tok == "" || localURL == "" {
			return webpage.ErrInvalidLocalHTML
		}
		newTok, navURL = tok, localURL
	}
	p.updateState(func(s *browserPageState) {
		if newTok != "" {
			s.localToken = newTok
		}
		s.loading = true
	})
	if err := pg.LoadURL(navURL); err != nil {
		p.updateState(func(s *browserPageState) { s.loading = false })
		return err
	}
	p.wakeRouteSync()
	return nil
}

func (p *browserPage) URL() string {
	if p == nil {
		return ""
	}
	live := ""
	if p.liveURLFn != nil {
		live = strings.TrimSpace(p.liveURLFn())
	} else if pg := p.activePage(); pg != nil {
		live = strings.TrimSpace(pg.URL())
	}
	// 优先读取实时 WebView URL（SPA history.pushState/replaceState 后原生 URL 已更新），
	// 若为真实非空白、非 plume-local 地址则同步回写原子缓存；仅在实时值为空或空白占位页时回退缓存。
	if !webpage.IsBlankOrUncommittedURL(live) && !strings.HasPrefix(live, webpage.LocalScheme+"://") {
		if p.loadState().lastURL != live {
			p.updateState(func(s *browserPageState) { applyPageURL(s, live) })
		}
		return live
	}
	if u := strings.TrimSpace(p.loadState().lastURL); !webpage.IsBlankOrUncommittedURL(u) {
		return u
	}
	return ""
}

func (p *browserPage) Close() {
	p.closed.Store(true)
	p.metaSyncGen.Add(1)
	p.closeOnce.Do(func() {
		if p.stopCh != nil {
			close(p.stopCh)
		}
		var tok string
		p.updateState(func(s *browserPageState) {
			tok = s.localToken
			s.localToken = ""
			s.loading = false
		})
		if tok != "" && p.svc != nil {
			p.svc.RevokeLocalHTMLToken(tok)
		}
		for _, off := range p.offs {
			if off != nil {
				off()
			}
		}
		p.offs = nil
		p.silenceBeforeDestroy()
		if p.wv != nil && !p.wv.IsDestroyed() {
			p.wv.Destroy()
		}
	})
}

type routeSyncSchedule struct {
	activeInterval time.Duration
	activeTicks    int
	calmInterval   time.Duration
	calmTicks      int
	idleInterval   time.Duration
}

var defaultRouteSync = routeSyncSchedule{
	activeInterval: 350 * time.Millisecond,
	activeTicks:    14,
	calmInterval:   2 * time.Second,
	calmTicks:      3,
	idleInterval:   5 * time.Second,
}

func (s routeSyncSchedule) delayFor(idleStreak int) time.Duration {
	if idleStreak < s.activeTicks {
		return s.activeInterval
	}
	if idleStreak < s.activeTicks+s.calmTicks {
		return s.calmInterval
	}
	return s.idleInterval
}

// SetMounted 切换当前页签的前台挂载可见态，并在显隐变更时立即唤醒或停钟路由同步协程。
func (p *browserPage) SetMounted(v bool) {
	if p != nil && p.mounted.Swap(v) != v {
		p.wakeRouteSync()
	}
}

func (p *browserPage) wakeRouteSync() {
	if p == nil || p.routeWakeCh == nil {
		return
	}
	select {
	case p.routeWakeCh <- struct{}{}:
	default:
	}
}

func (p *browserPage) startRouteSyncLoop(pg *mygo.Page) {
	if p == nil || pg == nil || p.stopCh == nil {
		return
	}
	go p.runRouteSyncLoop(func() bool {
		if p.activePage() == nil {
			return false
		}
		return p.syncPageRoute(pg, "")
	}, defaultRouteSync)
}

// runRouteSyncLoop 在未挂载时彻底停钟（零唤醒），挂载活跃期按 350ms 跟踪 SPA 路由并随静置逐级退避至 5s。
func (p *browserPage) runRouteSyncLoop(syncOnce func() bool, sched routeSyncSchedule) {
	var timer *time.Timer
	var timerC <-chan time.Time
	defer stopRouteSyncTimer(&timer, &timerC)

	wasMounted := p.mounted.Load()
	idleStreak := 0
	if wasMounted {
		armRouteSyncTimer(&timer, &timerC, sched.activeInterval)
	}

	for {
		select {
		case <-p.stopCh:
			return
		case <-p.routeWakeCh:
			if !p.mounted.Load() {
				wasMounted = false
				idleStreak = 0
				stopRouteSyncTimer(&timer, &timerC)
				continue
			}
			idleStreak = 0
			if !wasMounted {
				wasMounted = true
				syncOnce()
			}
			armRouteSyncTimer(&timer, &timerC, sched.activeInterval)
		case <-timerC:
			timerC = nil
			if !p.mounted.Load() {
				wasMounted = false
				idleStreak = 0
				continue
			}
			if syncOnce() {
				idleStreak = 0
			} else {
				idleStreak++
			}
			armRouteSyncTimer(&timer, &timerC, sched.delayFor(idleStreak))
		}
	}
}

func stopRouteSyncTimer(timer **time.Timer, timerC *<-chan time.Time) {
	if *timer != nil {
		(*timer).Stop()
	}
	*timerC = nil
}

func armRouteSyncTimer(timer **time.Timer, timerC *<-chan time.Time, d time.Duration) {
	if d <= 0 {
		d = time.Millisecond
	}
	if *timer == nil {
		*timer = time.NewTimer(d)
	} else {
		(*timer).Reset(d)
	}
	*timerC = (*timer).C
}
