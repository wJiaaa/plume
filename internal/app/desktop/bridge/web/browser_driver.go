// browser_driver.go 实现内嵌全帧 Preload 垫片与 MyGo 原生 WebView 驱动 MyGoDriver：
// 严格区分预览零落盘临时会话与内置浏览器持久化分区 "plume-browser"，均强制 Untrusted:true，
// 并承载真弹窗安全守卫、登录回写、Cookie 同步接收器与无 WebView 降级占位页。
package web

import (
	"context"
	_ "embed"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/app/desktop/bridge/web/chromesync"
	webpage "plume/internal/app/desktop/bridge/web/page"
	webprev "plume/internal/app/desktop/bridge/web/preview"
	"plume/internal/app/desktop/bridge/web/preview/pagekit"
)

//go:embed preload_overlay.js
var browserPreloadOverlayJS string

//go:embed preload.js
var browserPreloadJS string

//go:embed serp_extract.js
var browserSERPExtractJS string

// BrowserPreloadScript 返回内置浏览器主标签页的全帧 Preload 脚本文本。
func BrowserPreloadScript() string {
	return browserPreloadOverlayJS + "\n" + browserPreloadJS
}

// SearchPreloadScript 返回后台搜索与渲染兜底 WebView 专用的 Preload 脚本文本（含 SERP 与正文提取器）。
func SearchPreloadScript() string {
	return browserPreloadOverlayJS + "\n" + browserPreloadJS + "\n" + browserSERPExtractJS
}

type sessionWebViewFactory struct {
	popout     bool
	windowID   string
	factoryPtr uintptr
	create     webpage.WebViewFactory
}

type realWVHandle struct {
	wv               *mygo.WebView
	sessionKind      webpage.WebViewSessionKind
	untrusted        bool
	devTools         mygo.DevTools
	preloadAllFrames bool
	captureGate      webpage.CaptureGate
	onDestroy        func()
	resize           func(width int)
}

func (h *realWVHandle) Resize(width int) bool {
	if h == nil || h.resize == nil {
		return false
	}
	h.resize(width)
	return true
}

func (h *realWVHandle) WebView() *mygo.WebView                  { return h.wv }
func (h *realWVHandle) Page() *mygo.Page                        { return h.wv.Page() }
func (h *realWVHandle) SessionKind() webpage.WebViewSessionKind { return h.sessionKind }
func (h *realWVHandle) Untrusted() bool                         { return h.untrusted }
func (h *realWVHandle) DevToolsMode() mygo.DevTools             { return h.devTools }
func (h *realWVHandle) PreloadAllFrames() bool                  { return h.preloadAllFrames }
func (h *realWVHandle) LoadURL(rawURL string) error {
	if pg := h.wv.Page(); pg != nil {
		return pg.LoadURL(rawURL)
	}
	return webpage.ErrDriverUnavailable
}
func (h *realWVHandle) EvalContext(ctx context.Context, code string) (any, error) {
	if pg := h.wv.Page(); pg != nil {
		return pg.EvalContext(ctx, code)
	}
	return nil, webpage.ErrDriverUnavailable
}
func (h *realWVHandle) CapturePage() ([]byte, error)      { return h.wv.CapturePage() }
func (h *realWVHandle) CaptureGate() *webpage.CaptureGate { return &h.captureGate }
func (h *realWVHandle) IsDestroyed() bool                 { return h.wv == nil || h.wv.IsDestroyed() }
func (h *realWVHandle) Destroy() {
	if h.wv != nil && !h.wv.IsDestroyed() {
		if pg := h.wv.Page(); pg != nil {
			pg.SetAudioMuted(true)
			// 销毁前加载空白页切断后台音视频解码，失败时仍继续释放 WebView。
			_ = pg.LoadURL("about:blank")
		}
		h.wv.Destroy()
	}
	if h.onDestroy != nil {
		h.onDestroy()
		h.onDestroy = nil
	}
}

// MyGoDriver 实现 PageDriver 与 chromesync.SessionCookieSink，将预览与内置浏览器分别绑定到物理隔离的 MyGo Session。
type MyGoDriver struct {
	svc              *Service
	session          atomic.Pointer[mygo.Session]
	sessionOnce      sync.Once
	sessionFactories sync.Map // string -> sessionWebViewFactory
	approvedCheck    atomic.Pointer[func(sessionID, rawURL string) bool]
	pendingPopups    atomic.Pointer[[]pendingPopupEntry]
	popupHookOff     atomic.Pointer[func()]
	securityPrompts  browserSecurityStore
	closed           atomic.Bool
	closeCtx         context.Context
	closeCancel      context.CancelFunc
}

// NewMyGoDriver 构造绑定到指定桌面 WebView 宿主服务的原生驱动。
func NewMyGoDriver(svc *Service) *MyGoDriver {
	baseCtx := context.Background()
	if svc != nil && svc.lifeCtx != nil {
		baseCtx = svc.lifeCtx
	}
	closeCtx, closeCancel := context.WithCancel(baseCtx)
	return &MyGoDriver{
		svc:         svc,
		closeCtx:    closeCtx,
		closeCancel: closeCancel,
	}
}

// SetApprovedOriginChecker 注入会话已获批站点校验函数（供 Agent 模式 OnWillNavigate 拦截跨源跳转）。
func (d *MyGoDriver) SetApprovedOriginChecker(fn func(sessionID, rawURL string) bool) {
	if d == nil {
		return
	}
	if fn == nil {
		d.approvedCheck.Store(nil)
		return
	}
	cp := fn
	d.approvedCheck.Store(&cp)
}

// BindSessionFactory 绑定或切换指定会话渲染窗口的 WebView 工厂；窗口实际切换时返回 true。
func (d *MyGoDriver) BindSessionFactory(
	sessionID string,
	popout bool,
	windowID string,
	reqFactory func(mygo.WebViewOptions) *mygo.WebView,
) bool {
	if d == nil {
		return false
	}
	sid := webpage.NormalizeSessionID(sessionID)
	winID := strings.TrimSpace(windowID)
	var ptr uintptr
	var wrapped webpage.WebViewFactory
	if reqFactory != nil {
		ptr = reflect.ValueOf(reqFactory).Pointer()
		wrapped = func(opts mygo.WebViewOptions) (*mygo.WebView, error) {
			wv := reqFactory(opts)
			if wv == nil {
				return nil, webpage.ErrDriverUnavailable
			}
			return wv, nil
		}
	}
	next := sessionWebViewFactory{popout: popout, windowID: winID, factoryPtr: ptr, create: wrapped}
	prevAny, seen := d.sessionFactories.Swap(sid, next)
	if !seen {
		return false
	}
	prev, _ := prevAny.(sessionWebViewFactory)
	return isSessionFactoryChanged(prev, popout, winID, ptr)
}

func isSessionFactoryChanged(prev sessionWebViewFactory, popout bool, winID string, ptr uintptr) bool {
	if prev.popout != popout {
		return true
	}
	if prev.windowID != "" || winID != "" {
		return prev.windowID != winID
	}
	return prev.factoryPtr != ptr
}

// ClearSessionFactory 清理指定会话的弹出窗 WebView 工厂缓存。
func (d *MyGoDriver) ClearSessionFactory(sessionID string) {
	if d == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	d.sessionFactories.Delete(sid)
}

// Close 释放全局真弹窗守卫并清理工厂缓存与挂起弹窗记录。
func (d *MyGoDriver) Close() {
	if d == nil {
		return
	}
	d.closed.Store(true)
	if d.closeCancel != nil {
		d.closeCancel()
	}
	oldOff := d.popupHookOff.Swap(nil)
	d.pendingPopups.Store(nil)
	d.securityPrompts.clear()
	d.sessionFactories.Range(func(k, _ any) bool {
		d.sessionFactories.Delete(k)
		return true
	})
	if oldOff != nil && *oldOff != nil {
		(*oldOff)()
	}
}

func (d *MyGoDriver) resolveFactory(sessionID string) webpage.WebViewFactory {
	if d == nil {
		return nil
	}
	sid := webpage.NormalizeSessionID(sessionID)
	if v, ok := d.sessionFactories.Load(sid); ok {
		if entry, ok := v.(sessionWebViewFactory); ok && entry.create != nil {
			return entry.create
		}
	}
	if d.svc != nil {
		return d.svc.opts.DefaultNewWebView
	}
	return nil
}

func (d *MyGoDriver) now() time.Time {
	if d != nil && d.svc != nil {
		return d.svc.now()
	}
	return time.Now()
}

func (d *MyGoDriver) isOriginApproved(sessionID, rawURL string) bool {
	fnPtr := d.approvedCheck.Load()
	if fnPtr == nil || *fnPtr == nil {
		return false
	}
	return (*fnPtr)(sessionID, rawURL)
}

// BrowserSession 返回或懒创建内置浏览器独立持久化分区 "plume-browser"（无 WebView 环境返回 nil 零 panic）。
func (d *MyGoDriver) BrowserSession() *mygo.Session {
	if d == nil {
		return nil
	}
	if sess := d.session.Load(); sess != nil {
		return sess
	}
	if !mygo.WebViewAvailable() {
		return nil
	}
	d.sessionOnce.Do(func() {
		d.session.Store(mygo.NewSession(string(webpage.SessionPersistentBrowser)))
	})
	return d.session.Load()
}

// NewPreviewPage 在零落盘临时隔离会话与 Untrusted:true 下创建沙箱预览页（协议注册先于建页、绑定先于 LoadURL）。
func (d *MyGoDriver) NewPreviewPage(ctx context.Context, req webprev.PageCreateRequest) (webprev.PageHandle, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	RegisterProtocols()
	if !mygo.WebViewAvailable() {
		return nil, nil
	}
	// 初始 URL 留空，拿到 *mygo.Page 完成五元组绑定、同源导航守卫与加载监听后再 LoadURL，杜绝竞态。
	win, err := d.newPreviewWebView(req)
	wv := win.WebView
	if err != nil || wv == nil {
		return nil, err
	}
	handle := &realWVHandle{
		wv:          wv,
		sessionKind: webpage.SessionEphemeral,
		untrusted:   true,
		devTools:    mygo.DevToolsDisabled,
		onDestroy:   win.Close,
		resize:      win.Resize,
	}
	if pg := wv.Page(); pg != nil {
		if req.OnBeforeLoad != nil {
			if bErr := req.OnBeforeLoad(pg); bErr != nil {
				handle.Destroy()
				return nil, bErr
			}
		}
		pg.SetPermissionHandler(func(mygo.PermissionRequest) bool { return false })
		pg.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions { return nil })
		pg.OnFileChooser(func(fc *mygo.FileChooser) { fc.Cancel() })
		wantPrefix := webprev.PreviewScheme + "://" + strings.ToLower(strings.TrimSpace(req.Binding.ResourceID)) + "/"
		pg.OnWillNavigate(func(e *mygo.NavigateEvent) {
			if e != nil && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(e.URL)), wantPrefix) {
				e.PreventDefault()
			}
		})
		if req.OnFinishLoad != nil {
			var off func()
			off = pg.OnDidFinishLoad(func() {
				select {
				case req.OnFinishLoad <- struct{}{}:
				default:
				}
				if off != nil {
					off()
				}
			})
		}
		targetURL := strings.TrimSpace(req.URL)
		if targetURL == "" {
			targetURL = webprev.SnapshotURL(req.Binding.ResourceID)
		}
		if lErr := pg.LoadURL(targetURL); lErr != nil {
			handle.Destroy()
			return nil, lErr
		}
	}
	return handle, nil
}

// NewBrowserPage 创建绑定到持久化分区 "plume-browser" 的浏览器页面句柄；无 WebView 环境降级为只读占位页。
func (d *MyGoDriver) NewBrowserPage(ctx context.Context, req BrowserPageCreateRequest) (BrowserPageHandle, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	RegisterProtocols()
	factory := req.Factory
	if factory == nil {
		factory = d.resolveFactory(req.Binding.SessionID)
	}
	if factory == nil || !mygo.WebViewAvailable() {
		return newFallbackPage(req.Target.URL, req.Target.DisplayLabel), nil
	}
	// 休眠的 http/https 用户页优先复用内存 SessionState 恢复后退栈与滚动位置；其余路径仍先建 about:blank 防首跳竞态。
	pageOpts := buildBrowserPageOptions(d.BrowserSession())
	initURL := "about:blank"
	restoringState := false
	if len(req.SessionState) > 0 && req.Target.Kind == webpage.TargetHTTP && !req.FromAgent {
		pageOpts.SessionState = req.SessionState
		initURL = req.Target.URL
		restoringState = true
	}
	wv, err := factory(mygo.WebViewOptions{
		URL:  initURL,
		Page: pageOpts,
	})
	if err != nil || wv == nil {
		return newFallbackPage(req.Target.URL, req.Target.DisplayLabel), nil
	}
	bp := newBrowserPage(d, d.svc, req.Binding, wv, req.Target.URL, req.Target.DisplayLabel, req.PolicyOpts, req.FromAgent)
	if pg := wv.Page(); pg != nil {
		navURL := req.Target.URL
		if req.Target.Kind == webpage.TargetLocalHTML && req.Target.LocalPath != "" {
			tok, localURL := d.svc.RegisterLocalHTML(req.Binding, req.Target.LocalPath, pg, req.PolicyOpts)
			if tok == "" || localURL == "" {
				bp.Close()
				return nil, webpage.ErrInvalidLocalHTML
			}
			bp.updateState(func(s *browserPageState) { s.localToken = tok })
			navURL = localURL
		}
		// 因为初始建页是 about:blank 或异步恢复 SessionState，所以先置入加载态与令牌再挂接事件。
		if strings.TrimSpace(navURL) != "" {
			bp.updateState(func(s *browserPageState) { s.loading = true })
		}
		bp.wireEvents()
		if !restoringState && strings.TrimSpace(navURL) != "" {
			if lErr := pg.LoadURL(navURL); lErr != nil {
				bp.Close()
				return nil, lErr
			}
		}
	}
	return bp, nil
}

// SetCookie 实现 chromesync.SessionCookieSink，向 plume-browser 独立分区写入同步 Cookie。
func (d *MyGoDriver) SetCookie(c chromesync.SyncCookie) error {
	sess := d.BrowserSession()
	if sess == nil {
		return webpage.ErrDriverUnavailable
	}
	return chromesync.NormalizeSetCookieErr(sess.Cookies.Set(toMyGoCookie(c)))
}

// DeleteCookie 实现 chromesync.SessionCookieSink，从 plume-browser 独立分区移除指定 Cookie。
func (d *MyGoDriver) DeleteCookie(c chromesync.SyncCookie) error {
	sess := d.BrowserSession()
	if sess == nil {
		return webpage.ErrDriverUnavailable
	}
	return sess.Cookies.Delete(toMyGoCookie(c))
}

// ClearSiteData 清空 plume-browser 独立分区内的全部 Cookie、存储、缓存与会话级证书/凭据/权限缓存。
func (d *MyGoDriver) ClearSiteData() error {
	d.securityPrompts.clear()
	sess := d.BrowserSession()
	if sess == nil {
		return nil
	}
	return sess.ClearData(mygo.SiteDataAll)
}

func (d *MyGoDriver) openBackgroundTab(binding webpage.PageBinding, rawURL string) {
	if d == nil || d.svc == nil || d.svc.browserMgr == nil || d.closed.Load() {
		return
	}
	target, err := webpage.ResolveTarget(rawURL, webpage.PolicyOptions{})
	if err != nil || target.Kind != webpage.TargetHTTP {
		return
	}
	_, _, _ = d.svc.browserMgr.OpenTabWithLease(
		d.closeCtx, binding.Lease, binding.SessionID, binding.SurfaceID, target, true, false,
	)
}

func toMyGoCookie(c chromesync.SyncCookie) mygo.Cookie {
	ss := mygo.CookieSameSiteLax
	switch strings.ToLower(c.SameSite) {
	case "none":
		ss = mygo.CookieSameSiteNone
	case "strict":
		ss = mygo.CookieSameSiteStrict
	}
	return mygo.Cookie{
		Name:     c.Name,
		Value:    c.Value,
		Domain:   c.Domain,
		Path:     c.Path,
		Expires:  c.Expires,
		Secure:   c.Secure,
		HTTPOnly: c.HTTPOnly,
		SameSite: ss,
	}
}

type fallbackPageState struct {
	url      string
	title    string
	viewport ViewportSpec
}

// fallbackPage 在无原生 WebView 环境下提供零 panic、无锁只读占位句柄。
type fallbackPage struct {
	st atomic.Pointer[fallbackPageState]
}

func newFallbackPage(rawURL, title string) *fallbackPage {
	fp := &fallbackPage{}
	fp.st.Store(&fallbackPageState{url: rawURL, title: title})
	return fp
}

func (f *fallbackPage) loadState() fallbackPageState {
	if s := f.st.Load(); s != nil {
		return *s
	}
	return fallbackPageState{}
}

func (f *fallbackPage) Load(_ context.Context, target webpage.ResolvedTarget) error {
	for {
		cur := f.st.Load()
		var next fallbackPageState
		if cur != nil {
			next = *cur
		}
		next.url = target.URL
		next.title = target.DisplayLabel
		if f.st.CompareAndSwap(cur, &next) {
			return nil
		}
	}
}

func (f *fallbackPage) URL() string        { return f.loadState().url }
func (f *fallbackPage) Title() string      { return f.loadState().title }
func (f *fallbackPage) IsLoading() bool    { return false }
func (f *fallbackPage) CanGoBack() bool    { return false }
func (f *fallbackPage) CanGoForward() bool { return false }
func (f *fallbackPage) SetAgentMode(bool)  {}
func (f *fallbackPage) Close()             {}

func (f *fallbackPage) SetViewport(_ context.Context, vp ViewportSpec) error {
	for {
		cur := f.st.Load()
		var next fallbackPageState
		if cur != nil {
			next = *cur
		}
		next.viewport = vp
		if f.st.CompareAndSwap(cur, &next) {
			return nil
		}
	}
}

func (f *fallbackPage) ReadSnapshot(_ context.Context, _ PageReadRequest) (PageSnapshot, error) {
	return PageSnapshot{URL: f.URL(), Title: f.Title(), Text: "[WebView unavailable in headless mode]"}, nil
}

func (f *fallbackPage) Act(_ context.Context, _ ActRequest) (ActOutcome, error) {
	return ActOutcome{OK: false, Message: "native WebView unavailable"}, nil
}

func (f *fallbackPage) Screenshot(_ context.Context) (ScreenshotResult, error) {
	return ScreenshotResult{}, webpage.ErrDriverUnavailable
}

// MigrateSessionFactory 在草稿会话转正时将旧会话（"" / "_default"）绑定的 WebView 工厂原子过继给新正式会话，
// 防止新会话首帧 BindSessionFactory 误判窗口切换而销毁已打开的原生 WebView。
func (d *MyGoDriver) MigrateSessionFactory(fromSID, toSID string) {
	if d == nil {
		return
	}
	fromKey := strings.TrimSpace(fromSID)
	if fromKey == "" {
		fromKey = "_default"
	}
	toKey := strings.TrimSpace(toSID)
	if toKey == "" || fromKey == toKey {
		return
	}
	if v, ok := d.sessionFactories.LoadAndDelete(fromKey); ok {
		d.sessionFactories.LoadOrStore(toKey, v)
	}
}

// LifeCtx 返回受桌面 WebView 宿主服务生命周期约束的根上下文。
func (s *Service) LifeCtx() context.Context {
	if s == nil || s.lifeCtx == nil {
		return context.Background()
	}
	return s.lifeCtx
}

// CheckWindow 是检查网页用的看不见的窗口；不需要改变宽度或没有独立窗口时，对应函数为 nil。
type CheckWindow struct {
	WebView *mygo.WebView
	Resize  func(width int)
	Close   func()
}

// CheckWebViewFactory 在看不见的窗口里按给定尺寸创建网页。
type CheckWebViewFactory func(opts mygo.WebViewOptions, width, height int) (CheckWindow, error)

// newPreviewWebView 按用途创建网页：检查用的放进看不见的窗口，正文中的把滚轮交给对话。
// 网页背后是窗口底色或系统材质，不是正文，因此底色一律铺成与正文相同的实色，不用透明网页。
func (d *MyGoDriver) newPreviewWebView(req webprev.PageCreateRequest) (CheckWindow, error) {
	opts := mygo.WebViewOptions{
		BackgroundColor: d.pageColor(), ScrollToContainer: req.Inline,
		Page: mygo.PageOptions{
			Session: mygo.NewEphemeralSession(), Untrusted: true, DevTools: mygo.DevToolsDisabled, HighRefreshRate: true,
		},
	}
	if req.IsCheck && d.svc != nil && d.svc.opts.NewCheckWebView != nil {
		return d.svc.opts.NewCheckWebView(opts, pagekit.CheckWidth, pagekit.CheckHeight)
	}
	factory := req.Factory
	if factory == nil && d.svc != nil {
		factory = d.svc.opts.DefaultNewWebView
	}
	if factory == nil {
		return CheckWindow{}, nil
	}
	wv, err := factory(opts)
	return CheckWindow{WebView: wv}, err
}

// PageTheme 是正文中的网页跟随的配色，由宿主按当前主题给出。
type PageTheme = pagekit.Theme

// DefaultPageTheme 返回宿主还没给出主题时使用的浅色配色。
func DefaultPageTheme() PageTheme { return pagekit.DefaultTheme() }

func (s *Service) pageTheme() PageTheme {
	if s != nil && s.opts.PreviewTheme != nil {
		return s.opts.PreviewTheme()
	}
	return DefaultPageTheme()
}

func (d *MyGoDriver) pageColor() string { return d.svc.pageTheme().Page }

// BrowserPageCreateRequest 描述内置浏览器标签页的创建参数（携带五元组绑定、策略上下文与可选休眠会话快照）。
type BrowserPageCreateRequest struct {
	Binding      webpage.PageBinding
	Target       webpage.ResolvedTarget
	PolicyOpts   webpage.PolicyOptions
	Factory      webpage.WebViewFactory
	FromAgent    bool
	SessionState []byte
}

// PageDriver 抽象底层 WebView 页面与浏览器会话创建驱动，允许生产 MyGo 驱动与无头测试夹具互换。
type PageDriver interface {
	NewPreviewPage(ctx context.Context, req webprev.PageCreateRequest) (webprev.PageHandle, error)
	NewBrowserPage(ctx context.Context, req BrowserPageCreateRequest) (BrowserPageHandle, error)
	BrowserSession() *mygo.Session
	SetCookie(c chromesync.SyncCookie) error
	DeleteCookie(c chromesync.SyncCookie) error
	ClearSiteData() error
	Close()
}
