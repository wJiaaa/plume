// test_helpers_test.go 提供 tools 无头单测所需的零互斥锁假页面驱动、假页面句柄、有效 PNG 构造与审批记录器。
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/desktop/bridge/web/chromesync"
	webpage "plume/internal/app/desktop/bridge/web/page"
	webprev "plume/internal/app/desktop/bridge/web/preview"
	"plume/internal/core/agent"
	"plume/internal/core/workspace"
)

func makeTinyPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: 40, G: 120, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test png: %v", err)
	}
	return buf.Bytes()
}

type recordedActList struct {
	items []deskweb.ActRequest
}

type fakeBrowserPage struct {
	binding     webpage.PageBinding
	urlVal      atomic.Value
	titleVal    atomic.Value
	loading     atomic.Bool
	closed      atomic.Bool
	crashed     atomic.Bool
	loadCount   *atomic.Int32
	redirectVal atomic.Value
	shotPNG     []byte
	actHook     func(context.Context, deskweb.ActRequest) (deskweb.ActOutcome, error)
	acts        atomic.Pointer[recordedActList]
	testWV      *ui.TestWebView
}

func newFakeBrowserPage(
	req deskweb.BrowserPageCreateRequest,
	loadCount *atomic.Int32,
	redirectURL string,
	shotPNG []byte,
	actHook func(context.Context, deskweb.ActRequest) (deskweb.ActOutcome, error),
) *fakeBrowserPage {
	p := &fakeBrowserPage{
		binding:   req.Binding,
		loadCount: loadCount,
		shotPNG:   shotPNG,
		actHook:   actHook,
		testWV:    &ui.TestWebView{},
	}
	p.acts.Store(&recordedActList{})
	if redirectURL != "" {
		p.redirectVal.Store(redirectURL)
	}
	targetURL := req.Target.URL
	if redirectURL != "" {
		targetURL = redirectURL
	}
	p.urlVal.Store(targetURL)
	p.titleVal.Store(req.Target.DisplayLabel)
	return p
}

func (p *fakeBrowserPage) Load(_ context.Context, target webpage.ResolvedTarget) error {
	if p.loadCount != nil {
		p.loadCount.Add(1)
	}
	u := target.URL
	if redir, _ := p.redirectVal.Load().(string); redir != "" {
		u = redir
	}
	p.urlVal.Store(u)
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
	return deskweb.PageSnapshot{
		URL:            p.URL(),
		Title:          p.Title(),
		Text:           "sample page body",
		TotalChars:     16,
		ViewportWidth:  1280,
		ViewportHeight: 800,
	}, nil
}

func (p *fakeBrowserPage) Act(ctx context.Context, req deskweb.ActRequest) (deskweb.ActOutcome, error) {
	for {
		cur := p.acts.Load()
		next := &recordedActList{items: append(slices.Clone(cur.items), req)}
		if p.acts.CompareAndSwap(cur, next) {
			break
		}
	}
	if p.actHook != nil {
		return p.actHook(ctx, req)
	}
	return deskweb.ActOutcome{OK: true, Message: "ok"}, nil
}

func (p *fakeBrowserPage) RecordedActs() []deskweb.ActRequest {
	cur := p.acts.Load()
	if cur == nil {
		return nil
	}
	return slices.Clone(cur.items)
}

func (p *fakeBrowserPage) Screenshot(context.Context) (deskweb.ScreenshotResult, error) {
	return deskweb.ScreenshotResult{
		PNG:    bytes.Clone(p.shotPNG),
		Width:  32,
		Height: 24,
		URL:    p.URL(),
		Title:  p.Title(),
	}, nil
}

func (p *fakeBrowserPage) Close()                          { p.closed.Store(true) }
func (p *fakeBrowserPage) WebView() *mygo.WebView          { return nil }
func (p *fakeBrowserPage) NativeWebView() ui.NativeWebView { return p.testWV }
func (p *fakeBrowserPage) IsClosed() bool                  { return p.closed.Load() }
func (p *fakeBrowserPage) IsCrashed() bool                 { return p.crashed.Load() }
func (p *fakeBrowserPage) RecoverCrash()                   { p.crashed.Store(false) }

type fakePreviewPage struct {
	destroyed atomic.Bool
	testWV    *ui.TestWebView
	gate      webpage.CaptureGate
	evalJSON  string
	shotPNG   []byte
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
	return p.evalJSON, nil
}
func (p *fakePreviewPage) CapturePage() ([]byte, error)      { return bytes.Clone(p.shotPNG), nil }
func (p *fakePreviewPage) CaptureGate() *webpage.CaptureGate { return &p.gate }
func (p *fakePreviewPage) IsDestroyed() bool                 { return p.destroyed.Load() }
func (p *fakePreviewPage) Destroy()                          { p.destroyed.Store(true) }

type fakeToolsDriver struct {
	browserCreateCount atomic.Int32
	browserLoadCount   atomic.Int32
	previewCreateCount atomic.Int32
	nextRedirectURL    atomic.Value
	nextPreviewEval    atomic.Value
	actHook            atomic.Pointer[func(context.Context, deskweb.ActRequest) (deskweb.ActOutcome, error)]
	shotPNG            []byte
	pages              sync.Map // tabID -> *fakeBrowserPage
}

func newFakeToolsDriver(t *testing.T) *fakeToolsDriver {
	d := &fakeToolsDriver{shotPNG: makeTinyPNG(t, 32, 24)}
	d.nextPreviewEval.Store(`{"width":640,"height":420,"exceptions":[],"consoleErrors":[]}`)
	return d
}

func (d *fakeToolsDriver) SetNextRedirectURL(u string) {
	d.nextRedirectURL.Store(u)
}

func (d *fakeToolsDriver) SetPreviewMeasureJSON(raw string) {
	d.nextPreviewEval.Store(raw)
}

func (d *fakeToolsDriver) SetActHook(fn func(context.Context, deskweb.ActRequest) (deskweb.ActOutcome, error)) {
	if fn == nil {
		d.actHook.Store(nil)
		return
	}
	cp := fn
	d.actHook.Store(&cp)
}

func (d *fakeToolsDriver) NewPreviewPage(_ context.Context, _ webprev.PageCreateRequest) (webprev.PageHandle, error) {
	d.previewCreateCount.Add(1)
	evalJSON, _ := d.nextPreviewEval.Load().(string)
	return &fakePreviewPage{
		testWV:   &ui.TestWebView{},
		evalJSON: evalJSON,
		shotPNG:  d.shotPNG,
	}, nil
}

func (d *fakeToolsDriver) NewBrowserPage(_ context.Context, req deskweb.BrowserPageCreateRequest) (deskweb.BrowserPageHandle, error) {
	d.browserCreateCount.Add(1)
	d.browserLoadCount.Add(1)
	redir, _ := d.nextRedirectURL.Load().(string)
	var hook func(context.Context, deskweb.ActRequest) (deskweb.ActOutcome, error)
	if ptr := d.actHook.Load(); ptr != nil {
		hook = *ptr
	}
	p := newFakeBrowserPage(req, &d.browserLoadCount, redir, d.shotPNG, hook)
	d.pages.Store(req.Binding.ResourceID, p)
	return p, nil
}

func (d *fakeToolsDriver) LastBrowserPage(tabID string) *fakeBrowserPage {
	v, ok := d.pages.Load(tabID)
	if !ok {
		return nil
	}
	p, _ := v.(*fakeBrowserPage)
	return p
}

func (d *fakeToolsDriver) BrowserSession() *mygo.Session            { return nil }
func (d *fakeToolsDriver) SetCookie(chromesync.SyncCookie) error    { return nil }
func (d *fakeToolsDriver) DeleteCookie(chromesync.SyncCookie) error { return nil }
func (d *fakeToolsDriver) ClearSiteData() error                     { return nil }
func (d *fakeToolsDriver) Close()                                   {}

type approvalLog struct {
	reqs []agent.ApprovalRequest
}

type recordingApprover struct {
	log     atomic.Pointer[approvalLog]
	decide  func(idx int, req agent.ApprovalRequest) (agent.ApprovalDecision, error)
	counter atomic.Int32
}

func newRecordingApprover(decide func(idx int, req agent.ApprovalRequest) (agent.ApprovalDecision, error)) *recordingApprover {
	r := &recordingApprover{decide: decide}
	r.log.Store(&approvalLog{})
	return r
}

func (r *recordingApprover) Fn() agent.Approver {
	return func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		idx := int(r.counter.Add(1)) - 1
		for {
			cur := r.log.Load()
			next := &approvalLog{reqs: append(slices.Clone(cur.reqs), req)}
			if r.log.CompareAndSwap(cur, next) {
				break
			}
		}
		if r.decide != nil {
			return r.decide(idx, req)
		}
		return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman}, nil
	}
}

func (r *recordingApprover) Requests() []agent.ApprovalRequest {
	cur := r.log.Load()
	if cur == nil {
		return nil
	}
	return slices.Clone(cur.reqs)
}

type testHarness struct {
	svc     *deskweb.Service
	drv     *fakeToolsDriver
	tk      *Toolkit
	cwd     string
	dataDir string
	homeDir string
}

func newTestHarness(t *testing.T, extraOpts ...func(*Options)) *testHarness {
	t.Helper()
	cwd := t.TempDir()
	dataDir := t.TempDir()
	homeDir := t.TempDir()
	drv := newFakeToolsDriver(t)
	svc := deskweb.NewService(deskweb.ServiceOptions{
		DataDir:           dataDir,
		PageDriver:        drv,
		ResolveSessionCWD: func(string) string { return cwd },
	})
	t.Cleanup(func() { svc.Close() })
	opts := Options{
		Service:           svc,
		DataDir:           dataDir,
		HomeDir:           homeDir,
		ResolveSessionCWD: func(string) string { return cwd },
	}
	for _, fn := range extraOpts {
		if fn != nil {
			fn(&opts)
		}
	}
	tk := New(opts)
	return &testHarness{svc: svc, drv: drv, tk: tk, cwd: cwd, dataDir: dataDir, homeDir: homeDir}
}

func (h *testHarness) tool(t *testing.T, name string) agent.Tool {
	t.Helper()
	for _, tl := range h.tk.AllTools() {
		if tl.Definition().Name == name {
			return tl
		}
	}
	t.Fatalf("tool %q not found", name)
	return nil
}

func (h *testHarness) toolCtx(sid string, perm agent.PermissionMode, readOnly bool, appr *recordingApprover) *agent.ToolContext {
	tc := &agent.ToolContext{
		SessionID:         sid,
		Scope:             workspace.Scope{CWD: h.cwd, DataDir: h.dataDir},
		Permission:        perm,
		EffectiveReadOnly: readOnly,
	}
	if appr != nil {
		tc.SetApprover(appr.Fn())
	}
	return tc
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal input: %v", err)
	}
	return b
}
