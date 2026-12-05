// mygo_driver.go 实现基于 MyGo v0.10.0 WebView 的 BrowserDriver 适配：
// 独立持久化分区 mygo.NewSession("plume-browser")、Cookie 同步接收器、站点数据清理以及无 WebView 优雅降级。
package browser

import (
	"context"
	"strings"
	"sync"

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

// MyGoDriver 把领域层 BrowserDriver 绑定到 Plume 的独立分区 WebView 会话。
type MyGoDriver struct {
	app        *state.App
	mu         sync.Mutex
	session    *mygo.Session
	onBgOpen   func(sessionID, rawURL string)
	onPageNote func()
}

// NewMyGoDriver 构造 MyGo 原生 WebView 驱动。
func NewMyGoDriver(a *state.App, onBgOpen func(sessionID, rawURL string), onPageNote func()) *MyGoDriver {
	return &MyGoDriver{
		app:        a,
		onBgOpen:   onBgOpen,
		onPageNote: onPageNote,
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

// NewPage 创建一个绑定到当前窗口与独立分区的浏览器页面句柄；无 WebView 环境自动降级为只读占位句柄。
func (d *MyGoDriver) NewPage(_ context.Context, sessionID, _ string, target domain.ResolvedTarget) (domain.PageHandle, error) {
	loadURL := resolveNavURL(target)
	if d.app == nil || d.app.NewWebView == nil || !mygo.WebViewAvailable() {
		return &fallbackPage{url: target.URL, title: target.DisplayLabel}, nil
	}
	wv, err := d.app.NewWebView(mygo.WebViewOptions{
		URL: loadURL,
		Page: mygo.PageOptions{
			Session:          d.Session(),
			DevTools:         mygo.DevToolsEnabled,
			PreloadScript:    PreloadScript(),
			PreloadAllFrames: true,
			SwipeNavigation:  true,
		},
	})
	if err != nil || wv == nil {
		return &fallbackPage{url: target.URL, title: target.DisplayLabel}, nil
	}
	mp := &mygoPage{
		driver:    d,
		sessionID: sessionID,
		wv:        wv,
		lastURL:   target.URL,
		lastTitle: target.DisplayLabel,
	}
	mp.wireEvents()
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

func resolveNavURL(target domain.ResolvedTarget) string {
	if target.Kind == domain.TargetLocalHTML && target.LocalPath != "" {
		if u := RegisterLocalHTML(target.LocalPath); u != "" {
			return u
		}
	}
	return target.URL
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
