// test_helpers_test.go 提供 panelctrl 无头单测所需的零互斥锁假页面驱动、假页面句柄与假面板控制器。
package panelctrl

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/desktop/bridge/web/chromesync"
	webpage "plume/internal/app/desktop/bridge/web/page"
	webprev "plume/internal/app/desktop/bridge/web/preview"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/ui/tokens/theme"
)

type fakeBrowserPage struct {
	binding        webpage.PageBinding
	urlVal         atomic.Value
	titleVal       atomic.Value
	loading        atomic.Bool
	closed         atomic.Bool
	crashed        atomic.Bool
	mounted        atomic.Bool
	offscreenMount atomic.Bool
	inspectOn      atomic.Bool
	devToolsCount  atomic.Int32
	recoverCount   atomic.Int32
	loopBlocked    atomic.Bool
	loopURL        atomic.Value
	loadErr        atomic.Value
	loadErrURL     atomic.Value
	fav            *ui.Bitmap
	testWV         *ui.TestWebView
	popHook        func(context.Context) (*deskweb.InspectCapture, bool)
}

func newFakeBrowserPage(req deskweb.BrowserPageCreateRequest, fav *ui.Bitmap, popHook func(context.Context) (*deskweb.InspectCapture, bool)) *fakeBrowserPage {
	p := &fakeBrowserPage{
		binding: req.Binding,
		fav:     fav,
		testWV:  &ui.TestWebView{},
		popHook: popHook,
	}
	p.urlVal.Store(req.Target.URL)
	p.titleVal.Store(req.Target.DisplayLabel)
	return p
}

func (p *fakeBrowserPage) Load(_ context.Context, target webpage.ResolvedTarget) error {
	p.urlVal.Store(target.URL)
	if target.DisplayLabel != "" {
		p.titleVal.Store(target.DisplayLabel)
	}
	return nil
}

func (p *fakeBrowserPage) URL() string {
	v, _ := p.urlVal.Load().(string)
	return v
}

func (p *fakeBrowserPage) Title() string {
	v, _ := p.titleVal.Load().(string)
	return v
}

func (p *fakeBrowserPage) IsLoading() bool    { return p.loading.Load() }
func (p *fakeBrowserPage) CanGoBack() bool    { return false }
func (p *fakeBrowserPage) CanGoForward() bool { return false }
func (p *fakeBrowserPage) SetAgentMode(bool)  {}
func (p *fakeBrowserPage) SetViewport(context.Context, deskweb.ViewportSpec) error {
	return nil
}
func (p *fakeBrowserPage) ReadSnapshot(context.Context, deskweb.PageReadRequest) (deskweb.PageSnapshot, error) {
	return deskweb.PageSnapshot{URL: p.URL(), Title: p.Title(), Text: "ok", TotalChars: 2}, nil
}
func (p *fakeBrowserPage) Act(context.Context, deskweb.ActRequest) (deskweb.ActOutcome, error) {
	return deskweb.ActOutcome{OK: true}, nil
}
func (p *fakeBrowserPage) Screenshot(context.Context) (deskweb.ScreenshotResult, error) {
	return deskweb.ScreenshotResult{PNG: []byte("png"), Width: 100, Height: 80, URL: p.URL(), Title: p.Title()}, nil
}
func (p *fakeBrowserPage) Close()                                               { p.closed.Store(true) }
func (p *fakeBrowserPage) WebView() *mygo.WebView                               { return nil }
func (p *fakeBrowserPage) NativeWebView() ui.NativeWebView                      { return p.testWV }
func (p *fakeBrowserPage) IsClosed() bool                                       { return p.closed.Load() }
func (p *fakeBrowserPage) IsCrashed() bool                                      { return p.crashed.Load() }
func (p *fakeBrowserPage) RecoverCrash()                                        { p.crashed.Store(false); p.recoverCount.Add(1) }
func (p *fakeBrowserPage) ToggleDevTools()                                      { p.devToolsCount.Add(1) }
func (p *fakeBrowserPage) SetMounted(v bool)                                    { p.mounted.Store(v) }
func (p *fakeBrowserPage) SetOffscreenMounted(v bool)                           { p.offscreenMount.Store(v) }
func (p *fakeBrowserPage) SyncViewportLayoutOnUI(deskweb.ViewportSpec, float32) {}
func (p *fakeBrowserPage) SyncScrollChrome(ui.Reader[theme.Palette])            {}
func (p *fakeBrowserPage) Favicon() *ui.Bitmap                                  { return p.fav }
func (p *fakeBrowserPage) SetInspectMode(v bool)                                { p.inspectOn.Store(v) }
func (p *fakeBrowserPage) LoadErrorState() (string, string) {
	msg, _ := p.loadErr.Load().(string)
	u, _ := p.loadErrURL.Load().(string)
	return msg, u
}
func (p *fakeBrowserPage) RedirectLoopState() (bool, string) {
	u, _ := p.loopURL.Load().(string)
	return p.loopBlocked.Load(), u
}
func (p *fakeBrowserPage) PopInspectCapture(ctx context.Context) (*deskweb.InspectCapture, bool) {
	if p.popHook != nil {
		return p.popHook(ctx)
	}
	return nil, false
}

type fakePreviewPage struct {
	destroyed atomic.Bool
	testWV    *ui.TestWebView
	gate      webpage.CaptureGate
}

func (p *fakePreviewPage) WebView() *mygo.WebView                  { return nil }
func (p *fakePreviewPage) NativeWebView() ui.NativeWebView         { return p.testWV }
func (p *fakePreviewPage) Page() *mygo.Page                        { return nil }
func (p *fakePreviewPage) SessionKind() webpage.WebViewSessionKind { return webpage.SessionEphemeral }
func (p *fakePreviewPage) Untrusted() bool                         { return true }
func (p *fakePreviewPage) DevToolsMode() mygo.DevTools             { return mygo.DevTools(0) }
func (p *fakePreviewPage) PreloadAllFrames() bool                  { return true }
func (p *fakePreviewPage) LoadURL(string) error                    { return nil }
func (p *fakePreviewPage) EvalContext(context.Context, string) (any, error) {
	return "", nil
}
func (p *fakePreviewPage) CapturePage() ([]byte, error)      { return []byte("png"), nil }
func (p *fakePreviewPage) CaptureGate() *webpage.CaptureGate { return &p.gate }
func (p *fakePreviewPage) IsDestroyed() bool                 { return p.destroyed.Load() }
func (p *fakePreviewPage) Destroy()                          { p.destroyed.Store(true) }

type fakeWebDriver struct {
	fav          *ui.Bitmap
	popHook      atomic.Pointer[func(context.Context) (*deskweb.InspectCapture, bool)]
	pages        sync.Map // tabID(string) -> *fakeBrowserPage
	previewPages sync.Map // snapID(string) -> *fakePreviewPage
}

func (d *fakeWebDriver) NewPreviewPage(_ context.Context, req webprev.PageCreateRequest) (webprev.PageHandle, error) {
	p := &fakePreviewPage{testWV: &ui.TestWebView{}}
	if !req.IsCheck {
		d.previewPages.Store(req.Binding.ResourceID, p)
	}
	return p, nil
}

func (d *fakeWebDriver) NewBrowserPage(_ context.Context, req deskweb.BrowserPageCreateRequest) (deskweb.BrowserPageHandle, error) {
	var hook func(context.Context) (*deskweb.InspectCapture, bool)
	if ptr := d.popHook.Load(); ptr != nil {
		hook = *ptr
	}
	p := newFakeBrowserPage(req, d.fav, hook)
	d.pages.Store(req.Binding.ResourceID, p)
	return p, nil
}

func (d *fakeWebDriver) page(tabID string) *fakeBrowserPage {
	raw, _ := d.pages.Load(tabID)
	p, _ := raw.(*fakeBrowserPage)
	return p
}

func (d *fakeWebDriver) previewPage(snapID string) *fakePreviewPage {
	raw, _ := d.previewPages.Load(snapID)
	p, _ := raw.(*fakePreviewPage)
	return p
}

func (d *fakeWebDriver) BrowserSession() *mygo.Session            { return nil }
func (d *fakeWebDriver) SetCookie(chromesync.SyncCookie) error    { return nil }
func (d *fakeWebDriver) DeleteCookie(chromesync.SyncCookie) error { return nil }
func (d *fakeWebDriver) ClearSiteData() error                     { return nil }
func (d *fakeWebDriver) Close()                                   {}

type fakePanelController struct {
	open         bool
	tabs         map[int]statewf.PanelTabRef
	order        []int
	popouts      map[int]bool
	activeTab    statewf.PanelTabRef
	hasActive    bool
	adoptedTo    []string
	closedTabs   []int
	popoutWinID  string
	popoutWVFunc func(mygo.WebViewOptions) *mygo.WebView
}

func newFakePanelController() *fakePanelController {
	return &fakePanelController{
		tabs:    map[int]statewf.PanelTabRef{},
		popouts: map[int]bool{},
	}
}

func (f *fakePanelController) addTab(ref statewf.PanelTabRef, popout bool) {
	if _, exists := f.tabs[ref.ID]; !exists {
		f.order = append(f.order, ref.ID)
	}
	f.tabs[ref.ID] = ref
	if popout {
		f.popouts[ref.ID] = true
	}
}

func (f *fakePanelController) TabByID(tabID int) (statewf.PanelTabRef, bool) {
	ref, ok := f.tabs[tabID]
	return ref, ok
}

func (f *fakePanelController) MainTabIDsByKind(kind statewf.PanelTabKind) []int {
	var out []int
	for _, id := range f.order {
		if ref, ok := f.tabs[id]; ok && ref.Kind == string(kind) && !f.popouts[id] {
			out = append(out, id)
		}
	}
	return out
}

func (f *fakePanelController) VisibleTabIDsByKind(kind statewf.PanelTabKind) []int {
	var out []int
	for _, id := range f.order {
		if ref, ok := f.tabs[id]; ok && ref.Kind == string(kind) {
			out = append(out, id)
		}
	}
	return out
}

func (f *fakePanelController) HasPopoutTab(tabID int) bool { return f.popouts[tabID] }
func (f *fakePanelController) ActiveTab() (statewf.PanelTabRef, bool) {
	return f.activeTab, f.hasActive
}
func (f *fakePanelController) IsPanelOpen() bool { return f.open }

func (f *fakePanelController) Close(tabID int, _ bool) bool {
	if _, ok := f.tabs[tabID]; !ok {
		return false
	}
	delete(f.tabs, tabID)
	delete(f.popouts, tabID)
	f.closedTabs = append(f.closedTabs, tabID)
	return true
}

func (f *fakePanelController) AdoptDraft(newSessionID string) {
	f.adoptedTo = append(f.adoptedTo, newSessionID)
	for id, ref := range f.tabs {
		if ref.Owner.SessionID == "" {
			ref.Owner.SessionID = newSessionID
			f.tabs[id] = ref
		}
	}
}

func (f *fakePanelController) ResolveWebViewTarget(
	tabID int,
	_ func(mygo.WebViewOptions) (*mygo.WebView, error),
) (bool, string, string, func(mygo.WebViewOptions) *mygo.WebView) {
	ref := f.tabs[tabID]
	if f.popouts[tabID] {
		return true, f.popoutWinID, ref.Owner.SessionID, f.popoutWVFunc
	}
	return false, state.MainWindowID, ref.Owner.SessionID, nil
}
