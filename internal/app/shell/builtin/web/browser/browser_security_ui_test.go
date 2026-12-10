// browser_security_ui_test.go 覆盖内置浏览器 L3 壳层的全套安全、多窗、生命周期与快捷键回归测试：
// L2-01(Untrusted:true)、L2-02(Agent 跨源导航守卫与 preload 锁定)、L2-03(真弹窗与后台标签绕过)、
// L2-04(关闭/删会话/停用吊销令牌)、L2-10(Deactivate 取消 runCtx)、L4-03(弹出窗工厂切换卸载全部标签)、
// L4-11(新标签聚焦与回车新开)、L4-15(显式 Host.OpenExternal 分流零递归) 与 L1-07(OpenURL scheme 白名单)。
package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/browser"
	"plume/internal/ui/tokens/theme"
)

type fakePopupPage struct {
	permFn func(mygo.PermissionRequest) bool
	openFn func(mygo.WindowOpenRequest) *mygo.WindowOptions
	navFn  func(*mygo.NavigateEvent)
}

func (f *fakePopupPage) SetPermissionHandler(fn func(mygo.PermissionRequest) bool) { f.permFn = fn }
func (f *fakePopupPage) SetWindowOpenHandler(fn func(mygo.WindowOpenRequest) *mygo.WindowOptions) {
	f.openFn = fn
}
func (f *fakePopupPage) OnWillNavigate(fn func(*mygo.NavigateEvent)) func() {
	f.navFn = fn
	return func() {}
}

func TestBrowserUntrustedOptionsPopupGuardAndPreloadLock(t *testing.T) {
	// L2-01: 主浏览器页强制 Untrusted: true。
	opts := buildBrowserPageOptions(nil)
	if !opts.Untrusted {
		t.Fatal("buildBrowserPageOptions must enforce Untrusted: true")
	}

	// L2-01 & L2-03: 真弹窗仅放行 http/https 且强制 Untrusted: true，严禁 file:///javascript:/plume-preview://。
	for _, badURL := range []string{
		"file:///etc/passwd",
		"javascript:alert(1)",
		"plume-preview://snap-1/index.html",
		"plume-local://tok/index.html",
		"data:text/html,<script>alert(1)</script>",
	} {
		if winOpts := buildPopupWindowOptions(mygo.WindowOpenRequest{URL: badURL, Width: 500, Height: 400}, nil, nil); winOpts != nil {
			t.Fatalf("expected popup rejected for %q, got %+v", badURL, winOpts)
		}
	}
	okWin := buildPopupWindowOptions(mygo.WindowOpenRequest{URL: "https://oauth.example.com/auth", Width: 500, Height: 600}, nil, nil)
	if okWin == nil || !okWin.Page.Untrusted {
		t.Fatalf("expected https popup allowed with Untrusted: true, got %+v", okWin)
	}

	// L2-03: 真弹窗页面强制挂全拒权限、禁止二次弹窗与 OnWillNavigate 白名单。
	fp := &fakePopupPage{}
	configurePopupPage(fp)
	if fp.permFn == nil || fp.permFn(mygo.PermissionRequest{}) {
		t.Fatal("popup must deny all web permissions")
	}
	if fp.openFn == nil || fp.openFn(mygo.WindowOpenRequest{URL: "https://nested.example.com", Width: 400, Height: 300}) != nil {
		t.Fatal("popup must deny nested window.open")
	}
	if fp.navFn == nil {
		t.Fatal("popup must wire OnWillNavigate guard")
	}
	for _, blocked := range []string{"file:///etc/passwd", "javascript:void(0)", "plume-preview://s1/index.html", "plume-local://t1/index.html"} {
		ev := &mygo.NavigateEvent{URL: blocked}
		fp.navFn(ev)
		if !ev.DefaultPrevented() {
			t.Fatalf("popup OnWillNavigate must block %q", blocked)
		}
	}
	okEv := &mygo.NavigateEvent{URL: "https://oauth.example.com/callback"}
	fp.navFn(okEv)
	if okEv.DefaultPrevented() {
		t.Fatal("popup OnWillNavigate should allow https callback")
	}

	// L2-21: preload.js 使用 Object.defineProperty(writable:false, configurable:false) 锁定桥接方法。
	js := PreloadScript()
	if !strings.Contains(js, "Object.defineProperty") || !strings.Contains(js, "writable: false") || !strings.Contains(js, "configurable: false") {
		t.Fatal("preload.js must lock bridge methods with writable:false, configurable:false")
	}
}

func TestMyGoPageAgentNavigationGuard(t *testing.T) {
	_, p, _ := newTestAppAndPlugin(t)
	p.mgr.ApproveOrigin("sess-ui-1", "https://safe.example.com")
	p.mgr.ApproveOrigin("sess-ui-1", "http://127.0.0.1:4321")

	mp := newMyGoPage(p.driver, "sess-ui-1", "", nil, "https://safe.example.com/page1", "", domain.PolicyOptions{})
	mp.updateState(func(s *mygoPageState) {
		s.agentMode = true
		s.localToken = "tok-self"
	})

	if ok, _ := mp.shouldAllowNavigation("https://safe.example.com/page2"); !ok {
		t.Fatal("same-origin navigation should be allowed in agent mode")
	}
	if ok, _ := mp.shouldAllowNavigation("http://127.0.0.1:4321/api"); !ok {
		t.Fatal("explicitly approved loopback origin should be allowed")
	}
	for _, bad := range []string{
		"https://evil.example.com/steal",
		"http://127.0.0.1:8080/internal",
		"http://[::1]:9222/json",
		"http://169.254.169.254/latest",
		"plume-local://tok-other/index.html",
		"plume-preview://snap-1/index.html",
		"file:///etc/passwd",
	} {
		if ok, _ := mp.shouldAllowNavigation(bad); ok {
			t.Fatalf("expected agent navigation to %q blocked", bad)
		}
	}
}

func TestBackgroundWindowOpenRejectsLocalHTMLAndPreservesAgentAndLRU(t *testing.T) {
	_, p, _ := newTestAppAndPlugin(t)
	dir := t.TempDir()
	localHTML := filepath.Join(dir, "leak.html")
	if err := os.WriteFile(localHTML, []byte("<h1>secret</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Agent 先在 sess-ui-1 打开主工作页，随后轮次结束解除 turnActive。
	targetA, _ := domain.ResolveTarget("https://agent.example.com/work", domain.PolicyOptions{})
	tabA, _, err := p.mgr.OpenTab(context.Background(), "sess-ui-1", targetA, true, true)
	if err != nil {
		t.Fatal(err)
	}
	p.mgr.OnTurnFinished("sess-ui-1")
	if p.mgr.IsTurnActive("sess-ui-1") {
		t.Fatal("turnActive should be cleared after OnTurnFinished")
	}

	// 1. 后台 window.open 尝试打开本地 HTML 必须拦截。
	p.openBackgroundTab("sess-ui-1", "file://"+localHTML)
	if got := len(p.mgr.ListTabs("sess-ui-1")); got != 1 {
		t.Fatalf("openBackgroundTab must reject TargetLocalHTML, got %d tabs", got)
	}

	// 2. 后台 window.open 打开 https 链接 -> 必须以 fromAgent:false 打开，绝不劫持 agentActiveID 且绝不置位 turnActive。
	p.openBackgroundTab("sess-ui-1", "https://popup.example.com/ad")
	tabs := p.mgr.ListTabs("sess-ui-1")
	if len(tabs) != 2 {
		t.Fatalf("expected 2 tabs after https background open, got %d", len(tabs))
	}
	for _, tb := range tabs {
		if tb.ID == tabA.ID && !tb.ActiveForBot {
			t.Fatal("openBackgroundTab must NOT hijack agentActiveID")
		}
		if tb.ID != tabA.ID && tb.ActiveForBot {
			t.Fatal("background popup tab must NOT become activeForAgent")
		}
	}
	if p.mgr.IsTurnActive("sess-ui-1") {
		t.Fatal("openBackgroundTab must NOT permanently set turnActive[sid] and block LRU eviction")
	}
}

func TestOpenURLSchemeWhitelistAndExternalFallback(t *testing.T) {
	a, p, external := newTestAppAndPlugin(t)

	// 1. 严禁把 file://、smb://、UNC \\host\share、javascript:、data: 交给 OpenExternal（L1-07）。
	for _, bad := range []string{
		"file:///etc/passwd",
		"smb://evil.local/share/payload",
		`\\evil.local\share\run.exe`,
		"javascript:alert(1)",
		"data:text/html,hi",
		"mailto:test@example.com",
	} {
		if err := p.OpenURL(bad, "sess-ui-1", false); err == nil {
			t.Fatalf("expected OpenURL(%q, forceExternal=false) rejected", bad)
		}
		if err := p.OpenURL(bad, "sess-ui-1", true); err == nil {
			t.Fatalf("expected OpenURL(%q, forceExternal=true) rejected", bad)
		}
	}
	if len(*external) != 0 {
		t.Fatalf("blocked schemes must NEVER reach OpenExternal, got %v", *external)
	}

	// 2. 注入显式 Host.OpenExternal 回调：普通链接走内置浏览器，Shift 强外链走新 fallback 且零递归（L4-15）。
	var newFallbackURLs []string
	p2 := New(a, &Host{
		OpenExternal: func(rawURL, _ string, _ bool) error {
			newFallbackURLs = append(newFallbackURLs, rawURL)
			return nil
		},
	})
	if err := p2.Activate(nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p2.Deactivate(context.Background()) })
	if err := p2.OpenURL("https://rewired.example.com/inapp", "sess-ui-1", false); err != nil {
		t.Fatalf("in-app OpenURL failed: %v", err)
	}
	if len(newFallbackURLs) != 0 {
		t.Fatalf("in-app url should not hit fallback, got %v", newFallbackURLs)
	}
	if err := p2.OpenURL("https://rewired.example.com/ext", "sess-ui-1", true); err != nil {
		t.Fatalf("external OpenURL failed: %v", err)
	}
	if len(newFallbackURLs) != 1 || newFallbackURLs[0] != "https://rewired.example.com/ext" {
		t.Fatalf("expected new fallback invoked once, got %v", newFallbackURLs)
	}
}

func TestBrowserPopoutFactorySwitchUnloadsAllSessionTabs(t *testing.T) {
	_, p, _ := newTestAppAndPlugin(t)
	if err := p.OpenURLInPanel("sess-ui-1", "https://tab1.example.com", true); err != nil {
		t.Fatal(err)
	}
	if err := p.OpenURLInPanel("sess-ui-1", "https://tab2.example.com", true); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(2 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	var tabs []domain.TabInfo
	for {
		tabs = p.mgr.ListTabs("sess-ui-1")
		if len(tabs) == 2 && tabs[0].Loaded && tabs[1].Loaded {
			break
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("expected both tabs initially loaded, got %+v", tabs)
		}
	}

	mZH := locales.In("zh-Hans")
	pal := theme.Compute(false, theme.AccentBlue, 0.6)
	pal.Reduced = true

	// 首帧主窗绑定。
	t1 := ui.NewTester(func() {
		theme.With(pal, func() {
			p.BuildPanelBody(mZH, stateplugins.PanelBodyReq{
				TabID: 10, Kind: domain.PanelKind, SessionID: "sess-ui-1", PanelW: 640, PanelH: 720, Shown: true, Popout: false,
			})
		})
	}, 640, 720)
	t1.Frame()
	assertCleanBrowserSignals(t, t1)

	// 弹出到独立窗并传入新窗工厂：该会话除当前展示重建的活跃页外，其余标签旧句柄必须全部卸载。
	popoutFactory := func(mygo.WebViewOptions) *mygo.WebView { return nil }
	t2 := ui.NewTester(func() {
		theme.With(pal, func() {
			p.BuildPanelBody(mZH, stateplugins.PanelBodyReq{
				TabID: 10, Kind: domain.PanelKind, SessionID: "sess-ui-1", PanelW: 640, PanelH: 720, Shown: false, Popout: true, NewWebView: popoutFactory,
			})
		})
	}, 640, 720)
	t2.Frame()
	assertCleanBrowserSignals(t, t2)

	after := p.mgr.ListTabs("sess-ui-1")
	for _, tb := range after {
		if tb.Loaded {
			t.Fatalf("expected ALL session tab handles unloaded on popout/factory switch, got %+v", after)
		}
	}
}

func TestBrowserNewTabShortcutFocusesAddressBarAndOpensNewTabOnEnter(t *testing.T) {
	_, p, _ := newTestAppAndPlugin(t)
	if err := p.OpenURLInPanel("sess-ui-1", "https://first.example.com", true); err != nil {
		t.Fatal(err)
	}
	p.startNewBlankTab("sess-ui-1")

	focusedBefore := p.addrFocused["sess-ui-1"]
	pendingBefore := p.pendingNewTab["sess-ui-1"]
	if !focusedBefore || !pendingBefore {
		t.Fatalf("startNewBlankTab must mark addrFocused and pendingNewTab, got focused=%v pending=%v", focusedBefore, pendingBefore)
	}

	mZH := locales.In("zh-Hans")
	pal := theme.Compute(false, theme.AccentBlue, 0.6)
	pal.Reduced = true
	tester := ui.NewTester(func() {
		theme.With(pal, func() {
			p.BuildPanelBody(mZH, stateplugins.PanelBodyReq{
				TabID: 11, Kind: domain.PanelKind, SessionID: "sess-ui-1", PanelW: 640, PanelH: 720, Shown: true,
			})
		})
	}, 640, 720)
	tester.Frame()
	assertCleanBrowserSignals(t, tester)

	focusedAfter := p.addrFocused["sess-ui-1"]
	if focusedAfter {
		t.Fatal("toolbar must consume addrFocused[sid] and call inEl.Focus()")
	}

	// 模拟回车提交：消费 pendingNewTab 以 newTab=true 新开第 2 个标签页，绝不覆写第 1 个标签页。
	openNew := p.consumePendingNewTab("sess-ui-1")
	if !openNew {
		t.Fatal("expected pendingNewTab consumed as true")
	}
	p.navigateFromOmnibox(mZH, "sess-ui-1", "", "https://second.example.com", openNew)
	tabs := p.mgr.ListTabs("sess-ui-1")
	if len(tabs) != 2 {
		t.Fatalf("expected new tab created instead of overwriting existing tab, got %d tabs: %+v", len(tabs), tabs)
	}
}

func TestBrowserDeactivateCancelsRunCtxAndRevokesLocalTokens(t *testing.T) {
	_, p, _ := newTestAppAndPlugin(t)
	dir := t.TempDir()
	htmlPath := filepath.Join(dir, "doc.html")
	if err := os.WriteFile(htmlPath, []byte("<p>ok</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	pg := new(mygo.Page)
	_, u := RegisterLocalHTMLForPage(htmlPath, "sess-ui-1", "tab-9", pg, domain.PolicyOptions{CWD: dir})
	origCaller := callerPageFn
	t.Cleanup(func() { callerPageFn = origCaller })
	callerPageFn = func(context.Context) *mygo.Page { return pg }

	runCtx := p.lifeCtx()
	if runCtx.Err() != nil {
		t.Fatal("runCtx should be active before Deactivate")
	}
	if err := p.Deactivate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if runCtx.Err() == nil {
		t.Fatal("Deactivate must cancel plugin runCtx immediately")
	}
	rec := httptest.NewRecorder()
	LocalHTMLHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, u, nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("Deactivate must revoke all plume-local tokens, got status %d", rec.Code)
	}
}
