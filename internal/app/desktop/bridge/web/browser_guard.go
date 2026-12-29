// browser_guard.go 实现内置浏览器真弹窗安全守卫、登录回写稳定收敛、主标签导航守卫
// 以及云元数据/WHATWG IPv4 SSRF 黑名单判定。
package web

import (
	"context"
	"fmt"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/extensions/browserdata"
)

const (
	pendingPopupTTL          = 10 * time.Second
	popupSettleTimeout       = 8 * time.Second
	popupSettleInterval      = 80 * time.Millisecond
	macBrowserSafariUASuffix = "Version/18.3 Safari/605.1.15"
)

// PopupOpener 抽象登录弹窗来源页的重载、快照读取与回写接口，便于无头回归测试。
type PopupOpener interface {
	SessionID() string
	TabID() string
	IsClosed() bool
	ReloadForPopupWriteback()
	ReadSnapshot(ctx context.Context, req PageReadRequest) (PageSnapshot, error)
	IsLoading() bool
	URL() string
	Title() string
	ApplyPopupWriteback(res PopupLoginResult)
}

type popupPageAdapter interface {
	SetPermissionHandler(fn func(req mygo.PermissionRequest) bool)
	SetWindowOpenHandler(fn func(req mygo.WindowOpenRequest) *mygo.WindowOptions)
	OnWillNavigate(fn func(e *mygo.NavigateEvent)) (off func())
}

type pendingPopupEntry struct {
	createdAt  time.Time
	opener     PopupOpener
	initialURL string
}

func (d *MyGoDriver) ensurePopupWindowGuard() {
	if d.popupHookOff.Load() != nil {
		return
	}
	off := mygo.App.OnWindowCreated(func(w *mygo.Window) {
		if w == nil || w.Page() == nil {
			return
		}
		entry, ok := d.consumePendingPopup()
		if !ok {
			return
		}
		d.attachPopupWindow(w.Page(), w.OnClosed, entry)
	})
	if !d.popupHookOff.CompareAndSwap(nil, &off) && off != nil {
		off()
	}
}

func (d *MyGoDriver) attachPopupWindow(pg popupPageAdapter, onClosed func(func()) func(), entry pendingPopupEntry) {
	var lastPopupURL atomic.Pointer[string]
	if initURL := strings.TrimSpace(entry.initialURL); initURL != "" {
		cp := initURL
		lastPopupURL.Store(&cp)
	}
	configurePopupPageWithTracker(pg, func(u string) {
		cp := u
		lastPopupURL.Store(&cp)
	})
	d.wirePopupSecurityHandlers(pg)
	if onClosed == nil || entry.opener == nil {
		return
	}
	var once sync.Once
	onClosed(func() {
		once.Do(func() {
			popupURL := ""
			if ptr := lastPopupURL.Load(); ptr != nil {
				popupURL = *ptr
			}
			d.handlePopupClosed(entry, popupURL)
		})
	})
}

func (d *MyGoDriver) handlePopupClosed(entry pendingPopupEntry, popupURL string) {
	if d.closed.Load() || entry.opener == nil || entry.opener.IsClosed() {
		return
	}
	entry.opener.ReloadForPopupWriteback()
	baseCtx := d.closeCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, popupSettleTimeout)
		defer cancel()
		snap, err := d.settlePopupOpener(ctx, entry.opener)
		if err != nil || d.closed.Load() || entry.opener.IsClosed() || ctx.Err() != nil {
			return
		}
		wall := browserdata.DetectWall(snap.WallSignals)
		res := PopupLoginResult{
			PopupURL:    popupURL,
			OpenerURL:   firstNonEmptyString(snap.URL, entry.opener.URL()),
			OpenerTitle: firstNonEmptyString(snap.Title, entry.opener.Title()),
			Wall:        wall.Wall,
			WallCleared: wall.Wall == WallNone,
			CompletedAt: d.now(),
		}
		entry.opener.ApplyPopupWriteback(res)
		if d.svc != nil {
			if d.svc.browserMgr != nil {
				d.svc.browserMgr.RecordPopupLoginResult(entry.opener.SessionID(), entry.opener.TabID(), res)
			}
			if d.svc.opts.OnBrowserPopupLogin != nil {
				d.svc.opts.OnBrowserPopupLogin(entry.opener.SessionID(), entry.opener.TabID(), res)
			}
		}
	}()
}

func (d *MyGoDriver) settlePopupOpener(ctx context.Context, opener PopupOpener) (PageSnapshot, error) {
	if d.svc != nil && d.svc.opts.PopupSettle != nil {
		return d.svc.opts.PopupSettle(ctx, opener)
	}
	ticker := time.NewTicker(popupSettleInterval)
	defer ticker.Stop()
	var lastSnap PageSnapshot
	var lastSig string
	stableHits := 0
	sample := func() (PageSnapshot, bool, error) {
		if opener.IsClosed() {
			return PageSnapshot{}, false, context.Canceled
		}
		snap, err := opener.ReadSnapshot(ctx, PageReadRequest{MaxChars: DefaultReadChars})
		if err != nil {
			return lastSnap, false, err
		}
		lastSnap = snap
		sig := fmt.Sprintf("%s|%s|%d|%d", snap.URL, snap.Title, snap.TotalChars, len(snap.Elements))
		hasContent := snap.TotalChars > 0 || len(snap.Elements) > 0 || strings.TrimSpace(snap.Title) != ""
		if !opener.IsLoading() && sig == lastSig && hasContent {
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
	for {
		select {
		case <-ctx.Done():
			return lastSnap, nil
		case <-ticker.C:
			snap, done, err := sample()
			if err != nil {
				return lastSnap, err
			}
			if done {
				return snap, nil
			}
		}
	}
}

func (d *MyGoDriver) markPendingPopup(opener PopupOpener, initialURL string) {
	d.ensurePopupWindowGuard()
	now := d.now()
	entry := pendingPopupEntry{createdAt: now, opener: opener, initialURL: strings.TrimSpace(initialURL)}
	for {
		cur := d.pendingPopups.Load()
		var base []pendingPopupEntry
		if cur != nil {
			base = *cur
		}
		next := append(prunePendingPopupsSlice(base, now), entry)
		if d.pendingPopups.CompareAndSwap(cur, &next) {
			return
		}
	}
}

func (d *MyGoDriver) consumePendingPopup() (pendingPopupEntry, bool) {
	now := d.now()
	for {
		cur := d.pendingPopups.Load()
		var base []pendingPopupEntry
		if cur != nil {
			base = *cur
		}
		kept := prunePendingPopupsSlice(base, now)
		if len(kept) == 0 {
			if cur == nil || d.pendingPopups.CompareAndSwap(cur, nil) {
				return pendingPopupEntry{}, false
			}
			continue
		}
		first := kept[0]
		next := kept[1:]
		var nextPtr *[]pendingPopupEntry
		if len(next) > 0 {
			nextPtr = &next
		}
		if d.pendingPopups.CompareAndSwap(cur, nextPtr) {
			return first, true
		}
	}
}

func prunePendingPopupsSlice(src []pendingPopupEntry, now time.Time) []pendingPopupEntry {
	if len(src) == 0 {
		return nil
	}
	cutoff := now.Add(-pendingPopupTTL)
	keep := make([]pendingPopupEntry, 0, len(src))
	for _, entry := range src {
		if !entry.createdAt.Before(cutoff) {
			keep = append(keep, entry)
		}
	}
	return keep
}

// browserUserAgentSuffix 返回当前平台内置浏览器补全主流浏览器标识所需的 UserAgentSuffix。
// macOS 裸 WKWebView 默认 UA 缺少 Version/... Safari/605.1.15，易被站点降级为旧版布局并暴露默认聚焦外框；
// Windows（WebView2）与 Linux（WebKitGTK）默认 UA 已携带完整主流浏览器标识，保持为空。
func browserUserAgentSuffix() string {
	return browserUserAgentSuffixForOS(runtime.GOOS)
}

func browserUserAgentSuffixForOS(goos string) string {
	if goos == "darwin" {
		return macBrowserSafariUASuffix
	}
	return ""
}

// buildBrowserPageOptions 构造内置浏览器主标签 WebView 的安全页面配置：持久化独立分区 + Untrusted:true + 全帧预载 + 高刷。
func buildBrowserPageOptions(sess *mygo.Session) mygo.PageOptions {
	return mygo.PageOptions{
		Session:          sess,
		Untrusted:        true,
		DevTools:         mygo.DevToolsEnabled,
		UserAgentSuffix:  browserUserAgentSuffix(),
		PreloadScript:    BrowserPreloadScript(),
		PreloadAllFrames: true,
		SwipeNavigation:  true,
		HighRefreshRate:  true,
	}
}

func buildPopupWindowOptions(req mygo.WindowOpenRequest, parent *mygo.Window, sess *mygo.Session) *mygo.WindowOptions {
	target, err := webpage.ResolveTarget(req.URL, webpage.PolicyOptions{})
	if err != nil || target.Kind != webpage.TargetHTTP || IsCloudMetadataURL(target.URL) {
		return nil
	}
	w, h := max(req.Width, 360), max(req.Height, 260)
	return &mygo.WindowOptions{
		Title: target.DisplayLabel, Width: w, Height: h, Parent: parent,
		Page: mygo.PageOptions{
			Session:         sess,
			Untrusted:       true,
			DevTools:        mygo.DevToolsEnabled,
			UserAgentSuffix: browserUserAgentSuffix(),
			HighRefreshRate: true,
		},
	}
}

func isAllowedPopupNavURL(rawURL string) bool {
	trimmed := strings.TrimSpace(rawURL)
	if strings.EqualFold(trimmed, "about:blank") {
		return true
	}
	_, _, _, ok := NormalizeOrigin(trimmed)
	return ok && !IsCloudMetadataURL(trimmed)
}

func configurePopupPageWithTracker(pg popupPageAdapter, onAllowedURL func(string)) {
	if pg == nil {
		return
	}
	pg.SetPermissionHandler(func(mygo.PermissionRequest) bool { return false })
	pg.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions { return nil })
	pg.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if e == nil {
			return
		}
		if !isAllowedPopupNavURL(e.URL) {
			e.PreventDefault()
			return
		}
		if onAllowedURL != nil && strings.TrimSpace(e.URL) != "" {
			onAllowedURL(strings.TrimSpace(e.URL))
		}
	})
}

func hasCommittedTarget(st browserPageState) bool {
	return !isBlankOrUncommittedURL(st.lastURL) || st.localToken != ""
}

func resetLoadState(s *browserPageState) {
	resetNavErrorState(s, "")
	s.redirectLoopBlocked = false
	s.redirectLoopURL = ""
	s.autoNavTimes = nil
}

func (p *browserPage) ReloadForPopupWriteback() { p.ReloadNonBlocking() }

func (p *browserPage) ApplyPopupWriteback(res PopupLoginResult) {
	if p == nil {
		return
	}
	cp := res
	p.updateState(func(s *browserPageState) {
		s.lastPopupLogin = &cp
		applyPageURL(s, res.OpenerURL)
		if title := strings.TrimSpace(res.OpenerTitle); title != "" {
			s.lastTitle = title
		}
	})
	p.notifyMetaUI()
}

func (p *browserPage) popBlockedNavigation() string {
	var reason string
	p.updateState(func(s *browserPageState) {
		reason = s.lastBlockedNav
		s.lastBlockedNav = ""
	})
	return reason
}

func (p *browserPage) handleWindowOpen(req mygo.WindowOpenRequest) *mygo.WindowOptions {
	rawURL := strings.TrimSpace(req.URL)
	if rawURL == "" {
		return nil
	}
	if p.loadState().agentMode {
		allowed, reason := p.shouldAllowNavigation(rawURL)
		if !allowed {
			if reason == "" {
				reason = "Agent 模式下已拦截未获批的 window.open 跳转"
			}
			p.updateState(func(s *browserPageState) { s.lastBlockedNav = reason })
			p.notifyUI()
			return nil
		}
	}
	if req.Width > 0 || req.Height > 0 {
		var parent *mygo.Window
		if p.svc != nil && p.svc.opts.MainWindow != nil {
			parent = p.svc.opts.MainWindow()
		}
		var sess *mygo.Session
		if p.driver != nil {
			sess = p.driver.BrowserSession()
		}
		opts := buildPopupWindowOptions(req, parent, sess)
		if opts == nil {
			return nil
		}
		if p.driver != nil {
			p.driver.markPendingPopup(p, rawURL)
		}
		return opts
	}
	if p.driver != nil {
		go p.driver.openBackgroundTab(p.binding, rawURL)
	}
	return nil
}

func (p *browserPage) shouldAllowNavigation(rawURL string) (bool, string) {
	trimmed := strings.TrimSpace(rawURL)
	lower := strings.ToLower(trimmed)
	st := p.loadState()
	if lower == "about:blank" || lower == "about:srcdoc" {
		return true, ""
	}
	if strings.HasPrefix(lower, LocalScheme+"://") {
		u, err := url.Parse(lower)
		if err == nil && st.localToken != "" && strings.EqualFold(u.Host, st.localToken) {
			return true, ""
		}
		return false, "跨页或未授权的 plume-local 跳转已被拦截"
	}
	if _, _, _, isHTTP := NormalizeOrigin(trimmed); !isHTTP {
		return false, "已拦截非 http/https 协议跳转"
	}
	if !st.agentMode {
		return true, ""
	}
	curURL := st.lastURL
	if st.localToken != "" && curURL == "" {
		curURL = LocalHTMLURL(st.localToken)
	}
	return CheckAgentNavigation(curURL, trimmed, func(origin string) bool {
		return p.driver != nil && p.driver.isOriginApproved(p.SessionID(), origin)
	})
}

// IsCloudMetadataURL 判断 http/https URL 的目标主机是否命中云元数据/SSRF 黑名单。
func IsCloudMetadataURL(rawURL string) bool {
	_, _, host, ok := NormalizeOrigin(rawURL)
	return ok && browserdata.IsCloudMetadataHost(host)
}

func isBingOfficialHost(host string) bool {
	switch host {
	case "bing.com", "www.bing.com", "cn.bing.com", "global.bing.com":
		return true
	default:
		return false
	}
}

// 仅接受搜索站点公布的完整后缀，未知后缀默认拒绝。来源 https://www.google.com/supported_domains
var googleSearchSuffixes = strings.Fields(`
com ad ae com.af com.ag al am co.ao com.ar as at com.au az ba com.bd be bf bg com.bh bi bj com.bn com.bo com.br bs bt co.bw by
com.bz ca cd cf cg ch ci co.ck cl cm cn com.co co.cr com.cu cv com.cy cz de dj dk dm com.do dz com.ec ee com.eg es com.et fi
com.fj fm fr ga ge gg com.gh com.gi gl gm gr com.gt gy com.hk hn hr ht hu co.id ie co.il im co.in iq is it je com.jm jo co.jp
co.ke com.kh ki kg co.kr com.kw kz la com.lb li lk co.ls lt lu lv com.ly co.ma md me mg mk ml com.mm mn com.mt mu mv mw com.mx
com.my co.mz com.na com.ng com.ni ne nl no com.np nr nu co.nz com.om com.pa com.pe com.pg com.ph com.pk pl pn com.pr ps pt
com.py com.qa ro ru rw com.sa com.sb sc se com.sg sh si sk com.sl sn so sm sr st com.sv td tg co.th com.tj tl tm tn to com.tr
tt com.tw co.tz com.ua co.ug co.uk com.uy co.uz com.vc co.ve co.vi com.vn vu ws rs co.za co.zm co.zw cat
`)

func isGoogleSearchHost(host string) bool {
	for len(host) > 0 && len(host) <= 253 {
		label, suffix, _ := strings.Cut(host, ".")
		if !browserdata.IsSingleLabelHostname(label) {
			return false
		}
		if label == "google" && slices.Contains(googleSearchSuffixes, suffix) {
			return true
		}
		host = suffix
	}
	return false
}

func isAllowedEngineHost(engineID, configuredOrigin, host string) bool {
	switch strings.ToLower(strings.TrimSpace(engineID)) {
	case "bing":
		return host == "bing.com" || strings.HasSuffix(host, ".bing.com") || strings.HasSuffix(host, ".microsoft.com")
	case "google":
		return isGoogleSearchHost(host)
	case "duckduckgo":
		return host == "duckduckgo.com" || strings.HasSuffix(host, ".duckduckgo.com")
	case "baidu":
		return host == "baidu.com" || strings.HasSuffix(host, ".baidu.com")
	default:
		_, _, cfgHost, ok := NormalizeOrigin(configuredOrigin)
		return ok && strings.TrimPrefix(host, "www.") == strings.TrimPrefix(cfgHost, "www.")
	}
}
