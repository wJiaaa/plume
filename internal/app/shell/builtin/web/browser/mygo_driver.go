// mygo_driver.go 实现基于 MyGo v0.10.0 WebView 的 BrowserDriver 适配：
// 独立持久化分区 mygo.NewSession("plume-browser")、强制 Untrusted:true、弹出窗跨窗 WebView 工厂切换、
// 真弹窗安全守卫、Cookie 同步接收器、站点数据清理以及无 WebView 优雅降级。
package browser

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/app/state"
	domain "plume/internal/plugin/builtin/web/browser"
)

// InspectCapture 表示元素检查模式捕获到的页面元素结构化信息。
type InspectCapture struct {
	URL       string            `json:"url"`
	Title     string            `json:"title"`
	Selector  string            `json:"selector"`
	Tag       string            `json:"tag"`
	Text      string            `json:"text"`
	OuterHTML string            `json:"outerHTML"`
	Styles    map[string]string `json:"styles"`
}

const pendingPopupTTL = 10 * time.Second

type sessionWebViewFactory struct {
	popout     bool
	windowID   string
	factoryPtr uintptr
	create     func(mygo.WebViewOptions) (*mygo.WebView, error)
}

// MyGoDriver 把领域层 BrowserDriver 绑定到 Plume 的独立分区 WebView 会话。
type MyGoDriver struct {
	app              *state.App
	mu               sync.Mutex
	session          *mygo.Session
	sessionFactories map[string]sessionWebViewFactory
	approvedCheck    func(sessionID, rawURL string) bool
	onBgOpen         func(sessionID, rawURL string)
	onPageNote       func()
	pendingPopups    []time.Time
	nowFn            func() time.Time
	popupHookOff     func()
}

// NewMyGoDriver 构造 MyGo 原生 WebView 驱动。
func NewMyGoDriver(a *state.App, onBgOpen func(sessionID, rawURL string), onPageNote func()) *MyGoDriver {
	return &MyGoDriver{
		app:              a,
		sessionFactories: map[string]sessionWebViewFactory{},
		onBgOpen:         onBgOpen,
		onPageNote:       onPageNote,
	}
}

// SetApprovedOriginChecker 注入当前会话已获批站点的校验函数（供 Agent 模式 OnWillNavigate 拦截跨源跳转）。
func (d *MyGoDriver) SetApprovedOriginChecker(fn func(sessionID, rawURL string) bool) {
	d.mu.Lock()
	d.approvedCheck = fn
	d.mu.Unlock()
}

// BindSessionFactory 绑定或切换指定会话渲染窗口的 WebView 工厂；
// 优先以非空 windowID 判定窗口切换（避免不同窗口闭包共享同一代码指针碰撞），切换时返回 true。
func (d *MyGoDriver) BindSessionFactory(sessionID string, popout bool, windowID string, reqFactory func(mygo.WebViewOptions) *mygo.WebView) bool {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = "_default"
	}
	winID := strings.TrimSpace(windowID)
	var ptr uintptr
	var wrapped func(mygo.WebViewOptions) (*mygo.WebView, error)
	if reqFactory != nil {
		ptr = reflect.ValueOf(reqFactory).Pointer()
		wrapped = func(opts mygo.WebViewOptions) (*mygo.WebView, error) {
			wv := reqFactory(opts)
			if wv == nil {
				return nil, domain.ErrDriverUnavailable
			}
			return wv, nil
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	prev, seen := d.sessionFactories[sid]
	changed := seen && isSessionFactoryChanged(prev, popout, winID, ptr)
	d.sessionFactories[sid] = sessionWebViewFactory{
		popout:     popout,
		windowID:   winID,
		factoryPtr: ptr,
		create:     wrapped,
	}
	return changed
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
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	d.mu.Lock()
	delete(d.sessionFactories, sid)
	d.mu.Unlock()
}

// Close 释放驱动注册的全局真弹窗守卫回调并清理工厂缓存与挂起记录。
func (d *MyGoDriver) Close() {
	d.mu.Lock()
	off := d.popupHookOff
	d.popupHookOff = nil
	d.pendingPopups = nil
	clear(d.sessionFactories)
	d.mu.Unlock()
	if off != nil {
		off()
	}
}

func (d *MyGoDriver) resolveFactory(sessionID string) func(mygo.WebViewOptions) (*mygo.WebView, error) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = "_default"
	}
	d.mu.Lock()
	entry := d.sessionFactories[sid]
	d.mu.Unlock()
	if entry.create != nil {
		return entry.create
	}
	if d.app != nil && d.app.NewWebView != nil {
		return d.app.NewWebView
	}
	return nil
}

func (d *MyGoDriver) now() time.Time {
	if d.nowFn != nil {
		return d.nowFn()
	}
	return time.Now()
}

func (d *MyGoDriver) prunePendingPopupsLocked(now time.Time) {
	if len(d.pendingPopups) == 0 {
		return
	}
	cutoff := now.Add(-pendingPopupTTL)
	keep := d.pendingPopups[:0]
	for _, ts := range d.pendingPopups {
		if !ts.Before(cutoff) {
			keep = append(keep, ts)
		}
	}
	d.pendingPopups = keep
}

func (d *MyGoDriver) ensurePopupWindowGuard() {
	d.mu.Lock()
	if d.popupHookOff == nil {
		d.popupHookOff = mygo.App.OnWindowCreated(func(w *mygo.Window) {
			if w == nil || w.Page() == nil {
				return
			}
			if !d.consumePendingPopup() {
				return
			}
			configurePopupPage(w.Page())
		})
	}
	d.mu.Unlock()
}

func (d *MyGoDriver) markPendingPopup() {
	d.ensurePopupWindowGuard()
	now := d.now()
	d.mu.Lock()
	d.prunePendingPopupsLocked(now)
	d.pendingPopups = append(d.pendingPopups, now)
	d.mu.Unlock()
}

func (d *MyGoDriver) consumePendingPopup() bool {
	now := d.now()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.prunePendingPopupsLocked(now)
	if len(d.pendingPopups) == 0 {
		return false
	}
	d.pendingPopups = d.pendingPopups[1:]
	return true
}

func (d *MyGoDriver) isOriginApproved(sessionID, rawURL string) bool {
	d.mu.Lock()
	fn := d.approvedCheck
	d.mu.Unlock()
	if fn == nil {
		return false
	}
	return fn(sessionID, rawURL)
}

// buildBrowserPageOptions 构造内置浏览器主标签 WebView 的安全页面配置：强制 Untrusted:true。
func buildBrowserPageOptions(sess *mygo.Session) mygo.PageOptions {
	return mygo.PageOptions{
		Session:          sess,
		Untrusted:        true,
		DevTools:         mygo.DevToolsEnabled,
		PreloadScript:    PreloadScript(),
		PreloadAllFrames: true,
		SwipeNavigation:  true,
	}
}

// Session 返回或懒创建独立持久化分区 "plume-browser"（无 WebView 环境返回 nil 零 panic）。
func (d *MyGoDriver) Session() *mygo.Session {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.session == nil && mygo.WebViewAvailable() {
		d.session = mygo.NewSession("plume-browser")
	}
	return d.session
}

// SetCookie 实现 domain.SessionCookieSink，向独立分区写入同步 Cookie。
func (d *MyGoDriver) SetCookie(c domain.SyncCookie) error {
	sess := d.Session()
	if sess == nil {
		return nil
	}
	return sess.Cookies.Set(toMyGoCookie(c))
}

// DeleteCookie 实现 domain.SessionCookieSink，从独立分区移除指定 Cookie。
func (d *MyGoDriver) DeleteCookie(c domain.SyncCookie) error {
	sess := d.Session()
	if sess == nil {
		return nil
	}
	return sess.Cookies.Delete(toMyGoCookie(c))
}

// ClearSiteData 清空 plume-browser 独立分区内的全部 Cookie、存储与缓存。
func (d *MyGoDriver) ClearSiteData() error {
	sess := d.Session()
	if sess == nil {
		return nil
	}
	return sess.ClearData(mygo.SiteDataAll)
}

func (d *MyGoDriver) policyOptionsFor(sessionID string, extraRoots []string) domain.PolicyOptions {
	var opts domain.PolicyOptions
	if d.app != nil {
		opts.CWD = d.app.SessionCWD(sessionID)
		opts.DataDir = d.app.DataDir
	}
	if len(extraRoots) > 0 {
		opts.ExtraRoots = append([]string(nil), extraRoots...)
	}
	return opts
}

// NewPage 创建一个绑定到当前窗口与独立分区的浏览器页面句柄；无 WebView 环境自动降级为只读占位句柄。
func (d *MyGoDriver) NewPage(_ context.Context, sessionID, tabID string, target domain.ResolvedTarget) (domain.PageHandle, error) {
	factory := d.resolveFactory(sessionID)
	if factory == nil || !mygo.WebViewAvailable() {
		return &fallbackPage{url: target.URL, title: target.DisplayLabel}, nil
	}
	// 本地 HTML 先建 about:blank 拿到 *mygo.Page 后强绑定令牌，再 LoadURL，杜绝 CallerPage 未绑定竞态。
	initialURL := target.URL
	if target.Kind == domain.TargetLocalHTML {
		initialURL = "about:blank"
	}
	wv, err := factory(mygo.WebViewOptions{
		URL:  initialURL,
		Page: buildBrowserPageOptions(d.Session()),
	})
	if err != nil || wv == nil {
		return &fallbackPage{url: target.URL, title: target.DisplayLabel}, nil
	}
	polOpts := d.policyOptionsFor(sessionID, target.AllowedRoots)
	mp := &mygoPage{
		driver:     d,
		sessionID:  sessionID,
		tabID:      tabID,
		wv:         wv,
		lastURL:    target.URL,
		lastTitle:  target.DisplayLabel,
		policyOpts: polOpts,
	}
	mp.wireEvents()
	if target.Kind == domain.TargetLocalHTML && target.LocalPath != "" {
		if pg := wv.Page(); pg != nil {
			tok, localURL := RegisterLocalHTMLForPage(target.LocalPath, sessionID, tabID, pg, polOpts)
			if tok == "" || localURL == "" {
				mp.Close()
				return nil, domain.ErrInvalidLocalHTML
			}
			mp.mu.Lock()
			mp.localToken = tok
			mp.mu.Unlock()
			if lErr := pg.LoadURL(localURL); lErr != nil {
				mp.Close()
				return nil, lErr
			}
		}
	}
	return mp, nil
}

// fallbackPage 在无原生 WebView（headless 测试或未启用 WebView）环境下提供零 panic 只读占位。
type fallbackPage struct {
	mu       sync.Mutex
	url      string
	title    string
	viewport domain.ViewportSpec
}

func (f *fallbackPage) Load(_ context.Context, target domain.ResolvedTarget) error {
	f.mu.Lock()
	f.url, f.title = target.URL, target.DisplayLabel
	f.mu.Unlock()
	return nil
}
func (f *fallbackPage) URL() string        { f.mu.Lock(); defer f.mu.Unlock(); return f.url }
func (f *fallbackPage) Title() string      { f.mu.Lock(); defer f.mu.Unlock(); return f.title }
func (f *fallbackPage) IsLoading() bool    { return false }
func (f *fallbackPage) CanGoBack() bool    { return false }
func (f *fallbackPage) CanGoForward() bool { return false }
func (f *fallbackPage) SetAgentMode(bool)  {}
func (f *fallbackPage) Close()             {}
func (f *fallbackPage) SetViewport(_ context.Context, vp domain.ViewportSpec) error {
	f.mu.Lock()
	f.viewport = vp
	f.mu.Unlock()
	return nil
}
func (f *fallbackPage) ReadSnapshot(_ context.Context, _ domain.PageReadRequest) (domain.PageSnapshot, error) {
	return domain.PageSnapshot{URL: f.URL(), Title: f.Title(), Text: "[WebView unavailable in headless mode]"}, nil
}
func (f *fallbackPage) Act(_ context.Context, _ domain.ActRequest) (domain.ActOutcome, error) {
	return domain.ActOutcome{OK: false, Message: "native WebView unavailable"}, nil
}
func (f *fallbackPage) Screenshot(_ context.Context) (domain.ScreenshotResult, error) {
	return domain.ScreenshotResult{}, domain.ErrDriverUnavailable
}

func toMyGoCookie(c domain.SyncCookie) mygo.Cookie {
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
