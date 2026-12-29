// viewport_stack_test.go 验证持久 WebView 保活栈、后台无障碍隐藏、ZIndex(1) 实底挡板、
// 独立弹出窗隔离、主窗模态门控以及重定向循环熔断状态投影（RedirectLoopState (bool, string)）。
package panelctrl

import (
	"context"
	"math"
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	deskweb "plume/internal/app/desktop/bridge/web"
	webpage "plume/internal/app/desktop/bridge/web/page"
	webprev "plume/internal/app/desktop/bridge/web/preview"
	"plume/internal/app/state"
	"plume/internal/app/state/extensions/browserdata"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/ui/tokens/theme"
)

func collectWebViewAccessWidths(tt *ui.Tester) []float32 {
	var widths []float32
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleGroup && info.Focusable && info.Bounds.W > 0 {
			widths = append(widths, info.Bounds.W)
		}
	}
	return widths
}

func TestRedirectLoopStateProjectionInSnapshotAndTabErrorState(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	drv := &fakeWebDriver{}
	svc := deskweb.NewService(deskweb.ServiceOptions{DataDir: dataDir, PageDriver: drv})
	defer svc.Close()

	ctrl := New(Deps{Service: svc})
	defer ctrl.Close()

	const sid = "sess-loop"
	const surf = "browser:1"
	tgt, err := webpage.ResolveTarget("https://loop.example.com/start", webpage.PolicyOptions{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	tab, _, err := svc.BrowserManager().OpenTabWithLease(ctx, ctrl.BrowserLease(), sid, surf, tgt, true, false)
	if err != nil {
		t.Fatal(err)
	}

	page := drv.page(tab.ID)
	if page == nil {
		t.Fatal("expected fake browser page to be created")
	}
	page.loopBlocked.Store(true)
	page.loopURL.Store("https://loop.example.com/bounce")
	page.loadErr.Store("ERR_TOO_MANY_REDIRECTS")
	page.loadErrURL.Store("https://loop.example.com/bounce")

	snap := ctrl.SampleBrowserSnapshot(sid, surf)
	if !snap.RedirectLoopBlocked || snap.RedirectLoopURL != "https://loop.example.com/bounce" {
		t.Fatalf("SampleBrowserSnapshot 必须正确断言 RedirectLoopState()(bool,string)：got blocked=%v url=%q",
			snap.RedirectLoopBlocked, snap.RedirectLoopURL)
	}
	if snap.ActiveTab == nil || !snap.ActiveTab.RedirectLoopBlocked || snap.ActiveTab.RedirectLoopURL != "https://loop.example.com/bounce" {
		t.Fatalf("ActiveTab 必须投影重定向循环熔断态：got=%+v", snap.ActiveTab)
	}

	loadErr, loadURL, loopBlocked, loopURL := ctrl.tabErrorState(sid, tab.ID)
	if !loopBlocked || loopURL != "https://loop.example.com/bounce" || loadErr != "ERR_TOO_MANY_REDIRECTS" || loadURL != "https://loop.example.com/bounce" {
		t.Fatalf("TabErrorState 投影结果异常：err=%q url=%q blocked=%v loopURL=%q", loadErr, loadURL, loopBlocked, loopURL)
	}
}

func TestBuildBrowserPersistentWebViewStackAccessHiddenAndBackdropShield(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	drv := &fakeWebDriver{}
	svc := deskweb.NewService(deskweb.ServiceOptions{DataDir: dataDir, PageDriver: drv})
	defer svc.Close()

	pctrl := newFakePanelController()
	bctrl := New(Deps{Service: svc, PanelCtrl: pctrl})
	defer bctrl.Close()

	const (
		sid   = "sess-a11y"
		surf1 = "browser:1"
	)
	u1, _ := webpage.ResolveTarget("https://active.example.com/1", webpage.PolicyOptions{DataDir: dataDir})
	u2, _ := webpage.ResolveTarget("https://background.example.com/2", webpage.PolicyOptions{DataDir: dataDir})

	tab1, _, err := svc.BrowserManager().OpenTabWithLease(ctx, bctrl.BrowserLease(), sid, surf1, u1, true, false)
	if err != nil {
		t.Fatal(err)
	}
	tab2, _, err := svc.BrowserManager().OpenTabWithLease(ctx, bctrl.BrowserLease(), sid, surf1, u2, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.BrowserManager().UpdateViewport(ctx, sid, tab2.ID, deskweb.ViewportSpec{
		Preset: browserdata.ViewportMobile, Width: 390, Height: 600, Zoom: 1,
	}, false); err != nil {
		t.Fatal(err)
	}
	page1, page2 := drv.page(tab1.ID), drv.page(tab2.ID)
	pctrl.addTab(statewf.PanelTabRef{ID: 1, Kind: string(statewf.PanelBrowser), Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid}}, false)

	pal := theme.Compute(false, s.Hex("#3B82F6"), 0.5)
	pal.Reduced = true
	activeSig := ui.NewSignal(tab1.ID)
	suppressedSig := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		host := ui.Box().Style(s.Width(600), s.Height(400), s.Position(s.Relative), s.Overflow(s.Clip))
		stageSize := host.Size()
		host.Children(func() {
			bctrl.BuildBrowserViewportStack(theme.Reader(), func() string { return sid }, surf1, false, stageSize, activeSig, suppressedSig)
		})
	}, 600, 400)
	defer tt.Close()
	tt.Frame()

	center := ui.Point{X: 300, Y: 200}
	widths := collectWebViewAccessWidths(tt)
	if len(widths) != 1 || math.Abs(float64(widths[0]-600)) > 1 {
		t.Fatalf("tab1 激活时无障碍树应仅暴露 tab1(w=600)，实际 widths=%v", widths)
	}
	if got := tt.WebViewAt(center); got != page1.testWV {
		t.Fatalf("tab1 激活时中心点应命中 tab1 WebView，got=%v", got)
	}
	if !page1.mounted.Load() || page1.offscreenMount.Load() || page2.mounted.Load() || !page2.offscreenMount.Load() {
		t.Fatalf("前后台挂载状态异常：p1=(%v,%v) p2=(%v,%v)",
			page1.mounted.Load(), page1.offscreenMount.Load(), page2.mounted.Load(), page2.offscreenMount.Load())
	}

	activeSig.Set(tab2.ID)
	tt.Frame()
	widths = collectWebViewAccessWidths(tt)
	if len(widths) != 1 || math.Abs(float64(widths[0]-390)) > 1 {
		t.Fatalf("tab2 激活时无障碍树应仅暴露 tab2(w=390)，实际 widths=%v", widths)
	}
	if got := tt.WebViewAt(center); got != page2.testWV {
		t.Fatalf("tab2 激活时中心点应命中 tab2 WebView，got=%v", got)
	}

	activeSig.Set("")
	tt.Frame()
	if widths = collectWebViewAccessWidths(tt); len(widths) != 0 {
		t.Fatalf("全后台保活态下所有 Opacity(0.004) 槽位必须 AccessHidden，实际 widths=%v", widths)
	}
	if got := tt.WebViewAt(center); got != nil {
		t.Fatalf("ZIndex(1) 实底挡板必须拦截后台 WebView 指针透穿，got=%v", got)
	}
	if len(tt.Untracked()) > 0 || len(tt.OwnedWrites()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("unexpected MyGo diagnostics: untracked=%v owned=%v static=%v", tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects())
	}
}

func TestSelectPersistentBrowserTabIDsKeepsSiblingDockedAndIsolatesPopout(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	drv := &fakeWebDriver{}
	svc := deskweb.NewService(deskweb.ServiceOptions{DataDir: dataDir, PageDriver: drv})
	defer svc.Close()

	bctrl := New(Deps{Service: svc})
	defer bctrl.Close()
	mgr := svc.BrowserManager()

	const (
		sid      = "sess-stack"
		surfDoc1 = "browser:1"
		surfDoc2 = "browser:2"
		surfPop3 = "browser:3"
	)
	u1, _ := webpage.ResolveTarget("https://mdn.example.com/1", webpage.PolicyOptions{DataDir: dataDir})
	u2, _ := webpage.ResolveTarget("https://elastic.example.com/2", webpage.PolicyOptions{DataDir: dataDir})
	u3, _ := webpage.ResolveTarget("https://github.example.com/3", webpage.PolicyOptions{DataDir: dataDir})

	tab1, _, err := mgr.OpenTabWithLease(ctx, bctrl.BrowserLease(), sid, surfDoc1, u1, true, false)
	if err != nil {
		t.Fatal(err)
	}
	tab2, _, err := mgr.OpenTabWithLease(ctx, bctrl.BrowserLease(), sid, surfDoc2, u2, true, false)
	if err != nil {
		t.Fatal(err)
	}
	tab3, _, err := mgr.OpenTabWithLease(ctx, bctrl.BrowserLease(), sid, surfPop3, u3, true, false)
	if err != nil {
		t.Fatal(err)
	}

	pctrl := newFakePanelController()
	kind := string(statewf.PanelBrowser)
	pctrl.addTab(statewf.PanelTabRef{ID: 1, Kind: kind, Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid}}, false)
	pctrl.addTab(statewf.PanelTabRef{ID: 2, Kind: kind, Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid}}, false)
	pctrl.addTab(statewf.PanelTabRef{ID: 3, Kind: kind, Owner: statewf.PanelOwnerKey{WindowID: "panel-pop-3", SessionID: sid}}, true)

	allReady := func(string) bool { return true }
	docked2 := selectPersistentBrowserTabIDs(mgr, pctrl, sid, kind, surfDoc2, false, tab2.ID, allReady)
	if !slices.Equal(docked2, []string{tab2.ID, tab1.ID}) {
		t.Fatalf("主窗停靠面板 2 应保活 [tab2, tab1] 并排除弹出窗 tab3，实际=%v", docked2)
	}
	emptyDocked := selectPersistentBrowserTabIDs(mgr, pctrl, sid, kind, "browser:4", false, "", allReady)
	if !slices.Equal(emptyDocked, []string{tab1.ID, tab2.ID}) {
		t.Fatalf("主窗 0 标签停靠面板应继续保活兄弟停靠标签，实际=%v", emptyDocked)
	}
	popout3 := selectPersistentBrowserTabIDs(mgr, pctrl, sid, kind, surfPop3, true, tab3.ID, allReady)
	if !slices.Equal(popout3, []string{tab3.ID}) {
		t.Fatalf("独立弹出窗必须严格仅挂载自身 tab3，实际=%v", popout3)
	}
}

func TestMainModalBackdropGatesBrowserAndPreviewWithoutDestroying(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	drv := &fakeWebDriver{}
	svc := deskweb.NewService(deskweb.ServiceOptions{DataDir: dataDir, PageDriver: drv})
	defer svc.Close()

	modalSig := ui.NewSignal(false)
	pctrl := newFakePanelController()
	bctrl := New(Deps{
		Service:   svc,
		PanelCtrl: pctrl,
		ModalBackdrop: func(popout bool) ui.Reader[bool] {
			if popout {
				return nil
			}
			return modalSig
		},
	})
	defer bctrl.Close()

	const (
		sid         = "sess-modal"
		mainSurf    = "browser:1"
		popSurf     = "browser:2"
		previewMain = "web-preview:3"
		previewPop  = "web-preview:4"
	)
	uMain, _ := webpage.ResolveTarget("https://main.example.com", webpage.PolicyOptions{DataDir: dataDir})
	uPop, _ := webpage.ResolveTarget("https://pop.example.com", webpage.PolicyOptions{DataDir: dataDir})
	mainTab, _, err := svc.BrowserManager().OpenTabWithLease(ctx, bctrl.BrowserLease(), sid, mainSurf, uMain, true, false)
	if err != nil {
		t.Fatal(err)
	}
	popTab, _, err := svc.BrowserManager().OpenTabWithLease(ctx, bctrl.BrowserLease(), sid, popSurf, uPop, true, false)
	if err != nil {
		t.Fatal(err)
	}
	pctrl.addTab(statewf.PanelTabRef{ID: 1, Kind: string(statewf.PanelBrowser), Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid}}, false)
	pctrl.addTab(statewf.PanelTabRef{ID: 2, Kind: string(statewf.PanelBrowser), Owner: statewf.PanelOwnerKey{WindowID: "pop-2", SessionID: sid}}, true)

	const snapID = "snap-modal"
	if _, _, err := svc.PreviewHost().CreateOrUpdate(ctx, bctrl.PreviewLease(), webprev.PreviewCreateRequest{
		ID: snapID, SessionID: sid, Title: "Demo", HTML: "<h1>hi</h1>",
	}); err != nil {
		t.Fatal(err)
	}
	if err := bctrl.PreviewActivateInChat(ctx, sid, previewMain, snapID); err != nil {
		t.Fatal(err)
	}
	mainPage, popPage, prevPage := drv.page(mainTab.ID), drv.page(popTab.ID), drv.previewPage(snapID)

	pal := theme.Compute(false, s.Hex("#3B82F6"), 0.5)
	pal.Reduced = true
	mainActive := ui.NewSignal(mainTab.ID)
	popActive := ui.NewSignal(popTab.ID)
	suppressed := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(400), s.Height(400)).Children(func() {
			ui.Row().Style(s.Width(400), s.Height(200)).Children(func() {
				bMain := ui.Box().Style(s.Width(200), s.Height(200), s.Position(s.Relative), s.Overflow(s.Clip))
				bMainSz := bMain.Size()
				bMain.Children(func() {
					bctrl.BuildBrowserViewportStack(theme.Reader(), func() string { return sid }, mainSurf, false, bMainSz, mainActive, suppressed)
				})
				bPop := ui.Box().Style(s.Width(200), s.Height(200), s.Position(s.Relative), s.Overflow(s.Clip))
				bPopSz := bPop.Size()
				bPop.Children(func() {
					bctrl.BuildBrowserViewportStack(theme.Reader(), func() string { return sid }, popSurf, true, bPopSz, popActive, suppressed)
				})
			})
			ui.Row().Style(s.Width(400), s.Height(200)).Children(func() {
				ui.Column().Style(s.Width(200), s.Height(200), s.Overflow(s.Clip)).Children(func() {
					bctrl.BuildPreviewViewport(previewMain, snapID, 0, false)
				})
				ui.Column().Style(s.Width(200), s.Height(200), s.Overflow(s.Clip)).Children(func() {
					bctrl.BuildPreviewViewport(previewPop, snapID, 0, true)
				})
			})
		})
	}, 400, 400)
	defer tt.Close()
	tt.Frame()

	ptBM, ptBP, ptPM, ptPP := ui.Point{X: 100, Y: 100}, ui.Point{X: 300, Y: 100}, ui.Point{X: 100, Y: 300}, ui.Point{X: 300, Y: 300}
	if tt.WebViewAt(ptBM) != mainPage.testWV || tt.WebViewAt(ptBP) != popPage.testWV ||
		tt.WebViewAt(ptPM) != prevPage.testWV || tt.WebViewAt(ptPP) != prevPage.testWV {
		t.Fatal("无模态时 4 处 WebView 均应进入 placement")
	}

	modalSig.Set(true)
	tt.Frame()
	if tt.WebViewAt(ptBM) != nil || tt.WebViewAt(ptPM) != nil {
		t.Fatal("主窗模态打开时主窗浏览器与预览 WebView 必须退出 placement")
	}
	if tt.WebViewAt(ptBP) != popPage.testWV || tt.WebViewAt(ptPP) != prevPage.testWV {
		t.Fatal("主窗模态不得影响 popout 独立窗 WebView")
	}
	if mainPage.IsClosed() || prevPage.IsDestroyed() {
		t.Fatal("退 placement 期间底层 WebView 实例必须保活不销毁")
	}

	modalSig.Set(false)
	tt.Frame()
	if tt.WebViewAt(ptBM) != mainPage.testWV || tt.WebViewAt(ptPM) != prevPage.testWV {
		t.Fatal("主窗模态关闭后主窗 WebView 必须原地恢复 placement")
	}
}
