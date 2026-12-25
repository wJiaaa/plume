// viewport_stack_test.go 验证停靠多浏览器面板的持久 WebView 栈保活、后台 Opacity(0.004) 无障碍隐藏、ZIndex(1) 挡板与独立弹出窗严格隔离：
// 1) 主窗停靠浏览器面板切页或展示 0 标签起始页时，同主窗兄弟停靠面板的活标签保留在后台保活栈中（防 macOS 切页黑屏）；
// 2) 主窗停靠栈严格排除独立弹出窗的标签，独立弹出窗栈亦严格仅含自身 surfaceID，绝不跨窗混挂；
// 3) 激活态标签可被无障碍树访问且接收指针，后台 Opacity(0.004) 标签被 AccessHidden 彻底隐藏且由 ZIndex(1) 实底挡板拦截透穿。
package web

import (
	"context"
	"math"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/state"
	"plume/internal/app/state/extensions/browserdata"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/ui/tokens/theme"
)

type fakeStackBrowserPage struct {
	*fakeBrowserPage
	testWV         *ui.TestWebView
	mounted        atomic.Bool
	offscreenMount atomic.Bool
}

func (p *fakeStackBrowserPage) WebView() *mygo.WebView          { return nil }
func (p *fakeStackBrowserPage) NativeWebView() ui.NativeWebView { return p.testWV }
func (p *fakeStackBrowserPage) IsClosed() bool                  { return p.closed.Load() }
func (p *fakeStackBrowserPage) SetMounted(v bool)               { p.mounted.Store(v) }
func (p *fakeStackBrowserPage) SetOffscreenMounted(v bool)      { p.offscreenMount.Store(v) }
func (p *fakeStackBrowserPage) SyncViewportLayoutOnUI(deskweb.ViewportSpec, float32) {
}
func (p *fakeStackBrowserPage) SyncScrollChrome(ui.Reader[theme.Palette]) {}

type stackTestWebDriver struct {
	*fakeWebDriver
	pages map[string]*fakeStackBrowserPage
}

func (d *stackTestWebDriver) NewBrowserPage(ctx context.Context, req deskweb.BrowserPageCreateRequest) (deskweb.BrowserPageHandle, error) {
	raw, err := d.fakeWebDriver.NewBrowserPage(ctx, req)
	if err != nil {
		return nil, err
	}
	fp := &fakeStackBrowserPage{
		fakeBrowserPage: raw.(*fakeBrowserPage),
		testWV:          &ui.TestWebView{},
	}
	d.pages[req.Binding.ResourceID] = fp
	return fp, nil
}

func collectWebViewAccessWidths(tt *ui.Tester) []float32 {
	var widths []float32
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleGroup && info.Focusable && info.Bounds.W > 0 {
			widths = append(widths, info.Bounds.W)
		}
	}
	return widths
}

func TestBuildBrowserPersistentWebViewStackAccessHiddenAndBackdropShield(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	drv := &stackTestWebDriver{
		fakeWebDriver: newFakeWebDriver(t),
		pages:         map[string]*fakeStackBrowserPage{},
	}
	svc := deskweb.NewService(deskweb.ServiceOptions{DataDir: dataDir, PageDriver: drv})
	defer svc.Close()

	lease := deskweb.Lease{PluginID: "plume.browser", InstanceGen: 1}
	svc.RegisterLease(lease)
	mgr := svc.BrowserManager()

	const (
		sid   = "sess-a11y"
		surf1 = "ext:plume.browser:browser-panel:1"
	)
	u1, _ := deskweb.ResolveTarget("https://active.example.com/1", deskweb.PolicyOptions{DataDir: dataDir})
	u2, _ := deskweb.ResolveTarget("https://background.example.com/2", deskweb.PolicyOptions{DataDir: dataDir})

	tab1, _, err := mgr.OpenTabWithLease(ctx, lease, sid, surf1, u1, true, false)
	if err != nil {
		t.Fatal(err)
	}
	tab2, _, err := mgr.OpenTabWithLease(ctx, lease, sid, surf1, u2, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if tab1.ID == tab2.ID {
		t.Fatalf("expected distinct tab IDs, got %q", tab1.ID)
	}
	// 为 tab2 设置固定宽度视口，以便在无障碍树中按几何宽度精确区分两个标签页的 WebView 节点。
	if _, err := mgr.UpdateViewport(ctx, sid, tab2.ID, deskweb.ViewportSpec{
		Preset: browserdata.ViewportMobile, Width: 390, Height: 600, Zoom: 1,
	}, false); err != nil {
		t.Fatal(err)
	}

	page1, page2 := drv.pages[tab1.ID], drv.pages[tab2.ID]
	if page1 == nil || page2 == nil {
		t.Fatalf("expected stack test pages created: p1=%v p2=%v", page1, page2)
	}

	ctrl := newFakePanelController()
	ctrl.addTab(statewf.PanelTabRef{ID: 1, Kind: "ext:plume.browser:browser-panel", Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid}}, false)
	bctrl := NewBrowserPanelController()

	pal := theme.Compute(false, s.Hex("#3B82F6"), 0.5)
	pal.Reduced = true
	activeSig := ui.NewSignal(tab1.ID)
	suppressedSig := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		host := ui.Box().Style(s.Width(600), s.Height(400), s.Position(s.Relative), s.Overflow(s.Clip))
		stageSize := host.Size()
		host.Children(func() {
			BuildBrowserPersistentWebViewStack(
				theme.Reader(), svc, ctrl, bctrl,
				func() string { return sid }, surf1, false,
				stageSize, activeSig, suppressedSig,
			)
		})
	}, 600, 400)
	defer tt.Close()
	tt.Frame()

	center := ui.Point{X: 300, Y: 200}

	// 1. tab1 激活、tab2 位于后台 Opacity(0.004)：无障碍树仅暴露 tab1（宽 600），tab2 必须 AccessHidden；中心指针命中 tab1。
	widths := collectWebViewAccessWidths(tt)
	if len(widths) != 1 || math.Abs(float64(widths[0]-600)) > 1 {
		t.Fatalf("tab1 激活时无障碍树应仅暴露 tab1(w=600) 并隐藏后台 tab2，实际 widths=%v", widths)
	}
	if got := tt.WebViewAt(center); got != page1.testWV {
		t.Fatalf("tab1 激活时中心点应命中 tab1 WebView，got=%v", got)
	}
	if !page1.mounted.Load() || page1.offscreenMount.Load() || page2.mounted.Load() || !page2.offscreenMount.Load() {
		t.Fatalf("前后台挂载状态异常：p1=(%v,%v) p2=(%v,%v)",
			page1.mounted.Load(), page1.offscreenMount.Load(), page2.mounted.Load(), page2.offscreenMount.Load())
	}

	// 2. 切换至 tab2 激活、tab1 退入后台 Opacity(0.004)：无障碍树立即切换为仅暴露 tab2（宽 390），tab1 被 AccessHidden 隐藏。
	activeSig.Set(tab2.ID)
	tt.Frame()
	widths = collectWebViewAccessWidths(tt)
	if len(widths) != 1 || math.Abs(float64(widths[0]-390)) > 1 {
		t.Fatalf("tab2 激活时无障碍树应仅暴露 tab2(w=390) 并隐藏后台 tab1，实际 widths=%v", widths)
	}
	if got := tt.WebViewAt(center); got != page2.testWV {
		t.Fatalf("tab2 激活时中心点应命中 tab2 WebView，got=%v", got)
	}

	// 3. 切至空激活态（全部标签退入 ZIndex(0)/Opacity(0.004) 后台保活）：无障碍树零暴露，且 ZIndex(1) 实底挡板拦截指针不透穿。
	activeSig.Set("")
	tt.Frame()
	if widths = collectWebViewAccessWidths(tt); len(widths) != 0 {
		t.Fatalf("全后台保活态下所有 Opacity(0.004) 槽位必须 AccessHidden，实际暴露 widths=%v", widths)
	}
	if got := tt.WebViewAt(center); got != nil {
		t.Fatalf("ZIndex(1) 实底挡板必须拦截后台 ZIndex(0) WebView 指针透穿，got=%v", got)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected Untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("unexpected OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected StaticEffects: %v", se)
	}
}

func TestSelectPersistentBrowserWebViewsKeepsSiblingDockedWarmAndIsolatesPopout(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	drv := newFakeWebDriver(t)
	svc := deskweb.NewService(deskweb.ServiceOptions{DataDir: dataDir, PageDriver: drv})
	defer svc.Close()

	lease := deskweb.Lease{PluginID: "plume.browser", InstanceGen: 1}
	svc.RegisterLease(lease)
	mgr := svc.BrowserManager()

	const (
		sid      = "sess-stack"
		surfDoc1 = "ext:plume.browser:browser-panel:1"
		surfDoc2 = "ext:plume.browser:browser-panel:2"
		surfPop3 = "ext:plume.browser:browser-panel:3"
	)
	u1, _ := deskweb.ResolveTarget("https://mdn.example.com/1", deskweb.PolicyOptions{DataDir: dataDir})
	u2, _ := deskweb.ResolveTarget("https://elastic.example.com/2", deskweb.PolicyOptions{DataDir: dataDir})
	u3, _ := deskweb.ResolveTarget("https://github.example.com/3", deskweb.PolicyOptions{DataDir: dataDir})

	tab1, _, err := mgr.OpenTabWithLease(ctx, lease, sid, surfDoc1, u1, true, false)
	if err != nil {
		t.Fatal(err)
	}
	tab2, _, err := mgr.OpenTabWithLease(ctx, lease, sid, surfDoc2, u2, true, false)
	if err != nil {
		t.Fatal(err)
	}
	tab3, _, err := mgr.OpenTabWithLease(ctx, lease, sid, surfPop3, u3, true, false)
	if err != nil {
		t.Fatal(err)
	}

	ctrl := newFakePanelController()
	ctrl.addTab(statewf.PanelTabRef{ID: 1, Kind: "ext:plume.browser:browser-panel", Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid}}, false)
	ctrl.addTab(statewf.PanelTabRef{ID: 2, Kind: "ext:plume.browser:browser-panel", Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid}}, false)
	ctrl.addTab(statewf.PanelTabRef{ID: 3, Kind: "ext:plume.browser:browser-panel", Owner: statewf.PanelOwnerKey{WindowID: "panel-pop-3", SessionID: sid}}, true)

	allReady := func(string) bool { return true }

	// 1. 主窗停靠面板 2（Elastic）渲染时：除自身 tab2 外，必须保活同主窗停靠面板 1（MDN），且严格排除弹出窗 3（GitHub）。
	docked2 := selectPersistentBrowserTabIDs(mgr, ctrl, sid, surfDoc2, false, tab2.ID, allReady)
	if !slices.Equal(docked2, []string{tab2.ID, tab1.ID}) {
		t.Fatalf("主窗停靠面板 2 应保活 [tab2, tab1] 并排除弹出窗 tab3，实际=%v", docked2)
	}

	// 2. 主窗 0 标签空白起始页（activeID=""）渲染时：仍应保活同主窗已加载停靠标签 [tab1, tab2] 在 ZIndex(0) 后台槽位。
	emptyDocked := selectPersistentBrowserTabIDs(mgr, ctrl, sid, "ext:plume.browser:browser-panel:4", false, "", allReady)
	if !slices.Equal(emptyDocked, []string{tab1.ID, tab2.ID}) {
		t.Fatalf("主窗 0 标签停靠浏览器面板应继续保活同主窗 2 个停靠标签，实际=%v", emptyDocked)
	}

	// 3. 独立弹出窗 3（popout=true）严格仅挂载自身 tab3，绝不混入主窗停靠标签。
	popout3 := selectPersistentBrowserTabIDs(mgr, ctrl, sid, surfPop3, true, tab3.ID, allReady)
	if !slices.Equal(popout3, []string{tab3.ID}) {
		t.Fatalf("独立弹出窗 3 必须严格只挂载自身 tab3，实际=%v", popout3)
	}
}
