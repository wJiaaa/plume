// bridge_test.go 验证原生 Web 宿主桥服务构造、线程安全会话只读/CWD 校验、
// 外部预览控制契约、弹出窗新空白页路由与检视按需截图附件。
package webbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/desktop/bridge/web/chromesync"
	webpage "plume/internal/app/desktop/bridge/web/page"
	webprev "plume/internal/app/desktop/bridge/web/preview"
	webtools "plume/internal/app/desktop/bridge/web/tools"
	panelbrowser "plume/internal/app/panel/browser"
	"plume/internal/app/shell/pluginops/capabilities"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/plugin/runtime/capext/webhost"
	"plume/internal/ui/tokens/theme"
)

func newTestBridgeApp(t *testing.T) *state.App {
	t.Helper()
	dir := t.TempDir()
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dir})
	// 在 t.TempDir 删除目录前先关闭 Runtime 并排空后台缩略图/落盘协程，避免临时目录清理时报 directory not empty。
	t.Cleanup(func() { rt.Close(2*time.Second, nil, nil) })
	return &state.App{
		DataDir: dir,
		RT:      rt,
		Prefs:   prefs.NewStore(prefs.DefaultPreferences()),
	}
}

func TestEnsureServiceWiresDefaultMainWindowWebViewFactory(t *testing.T) {
	var mainWin *mygo.Window

	b := New(Deps{
		App:        newTestBridgeApp(t),
		MainWindow: func() *mygo.Window { return mainWin },
	})
	b.WireRuntime()
	defer b.Close()

	svc := b.EnsureService()
	if svc == nil {
		t.Fatal("EnsureService returned nil")
	}

	// 冷启动未经历 SyncSurfaceMount 时，通用槽位表面必须能回落到主窗默认工厂而非 nil。
	factory, _ := svc.ResolveSurfaceFactory(b.PanelCtrl().BrowserLease(), webpage.BrowserPanelKind)
	if factory == nil {
		t.Fatal("EnsureService 必须为 deskweb.Service 注入 DefaultNewWebView 主窗默认工厂")
	}
	if wv, err := factory(mygo.WebViewOptions{}); wv != nil || !errors.Is(err, webpage.ErrDriverUnavailable) {
		t.Fatalf("主窗尚未就绪时默认工厂应安全返回 ErrDriverUnavailable，got wv=%v err=%v", wv, err)
	}

	// 未注入 MainWindow 提供方时，不伪造可用工厂。
	bNoWin := New(Deps{App: newTestBridgeApp(t)})
	bNoWin.WireRuntime()
	defer bNoWin.Close()
	svcNoWin := bNoWin.EnsureService()
	if svcNoWin == nil {
		t.Fatal("EnsureService without MainWindow returned nil")
	}
	if f, _ := svcNoWin.ResolveSurfaceFactory(bNoWin.PanelCtrl().BrowserLease(), webpage.BrowserPanelKind); f != nil {
		t.Fatal("未注入 MainWindow 时 DefaultNewWebView 应保持 nil")
	}
}

func testPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 12, G: 120, B: 240, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func newTestBridgeAppWithStore(t *testing.T) (*state.App, *session.Store, *agent.Kernel) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	kernel := agent.NewKernel(store, nil)
	app := &state.App{
		DataDir: dir,
		RT:      state.NewRuntime(state.RuntimeOptions{DataDir: dir}),
		Prefs:   prefs.NewStore(prefs.DefaultPreferences()),
	}
	// 按 LIFO 在 store.Close() 与 t.TempDir() 清理之前先排空后台媒体缩略图与写盘协程。
	t.Cleanup(func() { app.RT.Close(2*time.Second, nil, nil) })
	app.RT.Data.Store = store
	app.RT.Agent = kernel
	return app, store, kernel
}

func startTestUILoop(t *testing.T, rt *state.Runtime) (drain func()) {
	t.Helper()
	ch := make(chan func(), 64)
	rt.BindDispatch(func(fn func()) {
		if fn != nil {
			ch <- fn
		}
	})
	return func() {
		for {
			select {
			case fn := <-ch:
				fn()
			default:
				return
			}
		}
	}
}

func waitForCondition(t *testing.T, msg string, drain func(), cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if drain != nil {
			drain()
		}
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal(msg)
		}
		<-ticker.C
	}
}

type stubBridgePreviewPage struct {
	destroyed  atomic.Bool
	loadCount  atomic.Int32
	lastURL    atomic.Value
	gate       webpage.CaptureGate
	captureRaw []byte
}

func (p *stubBridgePreviewPage) WebView() *mygo.WebView { return nil }
func (p *stubBridgePreviewPage) Page() *mygo.Page       { return nil }
func (p *stubBridgePreviewPage) SessionKind() webpage.WebViewSessionKind {
	return webpage.SessionEphemeral
}
func (p *stubBridgePreviewPage) Untrusted() bool             { return true }
func (p *stubBridgePreviewPage) DevToolsMode() mygo.DevTools { return mygo.DevTools(0) }
func (p *stubBridgePreviewPage) PreloadAllFrames() bool      { return true }
func (p *stubBridgePreviewPage) LoadURL(u string) error {
	p.loadCount.Add(1)
	p.lastURL.Store(u)
	return nil
}
func (p *stubBridgePreviewPage) EvalContext(context.Context, string) (any, error) { return "", nil }
func (p *stubBridgePreviewPage) CapturePage() ([]byte, error)                     { return p.captureRaw, nil }
func (p *stubBridgePreviewPage) CaptureGate() *webpage.CaptureGate                { return &p.gate }
func (p *stubBridgePreviewPage) IsDestroyed() bool                                { return p.destroyed.Load() }
func (p *stubBridgePreviewPage) Destroy()                                         { p.destroyed.Store(true) }

type stubBridgeBrowserPage struct {
	url       string
	title     string
	shotPNG   []byte
	closed    atomic.Bool
	devTools  atomic.Int32
	inspect   atomic.Pointer[deskweb.InspectCapture]
	shotCalls atomic.Int32
}

func (p *stubBridgeBrowserPage) Load(_ context.Context, target webpage.ResolvedTarget) error {
	p.url = target.URL
	p.title = target.DisplayLabel
	return nil
}
func (p *stubBridgeBrowserPage) URL() string                                             { return p.url }
func (p *stubBridgeBrowserPage) Title() string                                           { return p.title }
func (p *stubBridgeBrowserPage) IsLoading() bool                                         { return false }
func (p *stubBridgeBrowserPage) CanGoBack() bool                                         { return false }
func (p *stubBridgeBrowserPage) CanGoForward() bool                                      { return false }
func (p *stubBridgeBrowserPage) SetAgentMode(bool)                                       {}
func (p *stubBridgeBrowserPage) SetViewport(context.Context, deskweb.ViewportSpec) error { return nil }
func (p *stubBridgeBrowserPage) ReadSnapshot(context.Context, deskweb.PageReadRequest) (deskweb.PageSnapshot, error) {
	return deskweb.PageSnapshot{URL: p.url, Title: p.title}, nil
}
func (p *stubBridgeBrowserPage) Act(context.Context, deskweb.ActRequest) (deskweb.ActOutcome, error) {
	return deskweb.ActOutcome{OK: true}, nil
}
func (p *stubBridgeBrowserPage) Screenshot(context.Context) (deskweb.ScreenshotResult, error) {
	p.shotCalls.Add(1)
	return deskweb.ScreenshotResult{PNG: p.shotPNG, Width: 2, Height: 2, URL: p.url, Title: p.title}, nil
}
func (p *stubBridgeBrowserPage) Close()              { p.closed.Store(true) }
func (p *stubBridgeBrowserPage) ToggleDevTools()     { p.devTools.Add(1) }
func (p *stubBridgeBrowserPage) SetInspectMode(bool) {}
func (p *stubBridgeBrowserPage) PopInspectCapture(context.Context) (*deskweb.InspectCapture, bool) {
	capData := p.inspect.Swap(nil)
	return capData, capData != nil
}

type stubBridgeWebDriver struct {
	shotPNG     []byte
	lastPreview atomic.Pointer[stubBridgePreviewPage]
	lastBrowser atomic.Pointer[stubBridgeBrowserPage]
}

func (d *stubBridgeWebDriver) NewPreviewPage(_ context.Context, _ webprev.PageCreateRequest) (webprev.PageHandle, error) {
	p := &stubBridgePreviewPage{captureRaw: d.shotPNG}
	d.lastPreview.Store(p)
	return p, nil
}
func (d *stubBridgeWebDriver) NewBrowserPage(_ context.Context, req deskweb.BrowserPageCreateRequest) (deskweb.BrowserPageHandle, error) {
	p := &stubBridgeBrowserPage{url: req.Target.URL, title: req.Target.DisplayLabel, shotPNG: d.shotPNG}
	d.lastBrowser.Store(p)
	return p, nil
}
func (d *stubBridgeWebDriver) BrowserSession() *mygo.Session            { return nil }
func (d *stubBridgeWebDriver) SetCookie(chromesync.SyncCookie) error    { return nil }
func (d *stubBridgeWebDriver) DeleteCookie(chromesync.SyncCookie) error { return nil }
func (d *stubBridgeWebDriver) ClearSiteData() error                     { return nil }
func (d *stubBridgeWebDriver) Close()                                   {}

func TestSessionReadOnlyAndCWDSafeFailClosed(t *testing.T) {
	ctx := context.Background()

	// 空依赖必须 fail-closed 返回 true，且 resolveSessionCWDSafe 返回空串。
	bEmpty := New(Deps{App: newTestBridgeApp(t)})
	if !bEmpty.IsSessionReadOnly("sess-any") {
		t.Fatal("缺少 Store/Agent 时 IsSessionReadOnly 必须 fail-closed 返回 true")
	}
	if got := bEmpty.resolveSessionCWDSafe(ctx, "sess-any"); got != "" {
		t.Fatalf("缺少 Store 时 resolveSessionCWDSafe 应返回空串，got=%q", got)
	}

	app, store, kernel := newTestBridgeAppWithStore(t)
	writable, err := store.CreateInProject(ctx, "proj-1", "/tmp/proj-a")
	if err != nil {
		t.Fatal(err)
	}
	archived, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetArchived(ctx, archived.ID, true); err != nil {
		t.Fatal(err)
	}
	child, err := store.CreateWithOptions(ctx, session.CreateOptions{ParentID: writable.ID, Owner: "plume.sidechat"})
	if err != nil {
		t.Fatal(err)
	}
	planPersisted, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveContext(ctx, planPersisted.ID, session.ContextRecord{PlanMode: true}); err != nil {
		t.Fatal(err)
	}
	planLive, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	kernel.SetLivePlanMode(planLive.ID, true)

	// 即使 UI Sessions 列表中塞有伪造 CWD，resolveSessionCWDSafe 也不得回退读取 UI 主线程。
	app.ReplaceSessionList([]session.Summary{{ID: "ui-only", CWD: "/tmp/should-not-leak"}})

	b := New(Deps{App: app})
	if !b.IsSessionReadOnly("") || !b.IsSessionReadOnly("missing-id") {
		t.Fatal("空 ID 或不存在会话必须 fail-closed 返回 true")
	}
	if !b.IsSessionReadOnly(archived.ID) || !b.IsSessionReadOnly(child.ID) ||
		!b.IsSessionReadOnly(planPersisted.ID) || !b.IsSessionReadOnly(planLive.ID) {
		t.Fatal("已归档、子会话、持久化/实时计划模式会话必须判定只读")
	}
	if b.IsSessionReadOnly(writable.ID) {
		t.Fatal("正常可写顶层会话应判定可写")
	}
	if got := b.resolveSessionCWDSafe(ctx, writable.ID); got != "/tmp/proj-a" {
		t.Fatalf("resolveSessionCWDSafe 应直查 SQLite 返回 CWD，got=%q", got)
	}
	if got := b.resolveSessionCWDSafe(ctx, "ui-only"); got != "" {
		t.Fatalf("resolveSessionCWDSafe 不得回退读取 UI app.SessionCWD，got=%q", got)
	}
}

func TestExternalPreviewControlAndSetTweaksContracts(t *testing.T) {
	ctx := context.Background()
	app, store, _ := newTestBridgeAppWithStore(t)
	writable, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	archived, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetArchived(ctx, archived.ID, true); err != nil {
		t.Fatal(err)
	}

	drv := &stubBridgeWebDriver{shotPNG: testPNGBytes(t)}
	b := New(Deps{App: app})
	b.WireRuntime()
	defer b.Close()
	svc := b.EnsureServiceWithDriver(drv)
	if svc == nil {
		t.Fatal("EnsureServiceWithDriver returned nil")
	}

	lease := webhost.WebLease{PluginID: "ext.demo", InstanceGen: 1}
	deskLease := toDeskWebLease(lease)
	svc.RegisterLease(deskLease)
	seq, _ := svc.SyncSurfaceMountSeq(deskLease, "ext:demo:card", false, 2, "win-main", false, nil)
	snap, _, err := svc.PreviewHost().CreateOrUpdate(ctx, deskLease, webprev.PreviewCreateRequest{
		ID:        "snap-ext-1",
		SessionID: writable.ID,
		Title:     "Demo",
		HTML:      "<html><body>hello</body></html>",
		State:     json.RawMessage(`{"kept":true}`),
	})
	if err != nil {
		t.Fatal(err)
	}

	ext := b.ExternalOps()
	wctx := capabilities.ExternalWebContext{SessionID: writable.ID}
	roCtx := capabilities.ExternalWebContext{SessionID: writable.ID, ReadOnly: true}

	// 旧编造操作必须拒绝。
	for _, badOp := range []string{"return_to_chat", "deactivate_chat"} {
		if _, err := ext.PreviewControl(ctx, lease, wctx, pluginapi.WebPreviewControlRequest{
			SnapshotID: snap.ID, Op: badOp,
		}); !errors.Is(err, webhost.ErrWebInvalidArgument) {
			t.Fatalf("旧操作 %q 应返回 ErrWebInvalidArgument，got=%v", badOp, err)
		}
	}

	// MountSeq 校验：空表面与不匹配序号必须拒绝。
	if _, err := ext.PreviewControl(ctx, lease, wctx, pluginapi.WebPreviewControlRequest{
		SnapshotID: snap.ID, Op: "activate", MountSeq: seq,
	}); !errors.Is(err, webhost.ErrWebInvalidArgument) {
		t.Fatalf("携带 MountSeq 但缺 SurfaceID 应拒绝，got=%v", err)
	}
	if _, err := ext.PreviewControl(ctx, lease, wctx, pluginapi.WebPreviewControlRequest{
		SnapshotID: snap.ID, Op: "activate", SurfaceID: "ext:demo:card", MountSeq: seq + 9,
	}); !errors.Is(err, webhost.ErrWebPermissionDenied) {
		t.Fatalf("错误 MountSeq 应拒绝，got=%v", err)
	}

	// activate 与真实 reload（不得销毁句柄）。
	if _, err := ext.PreviewControl(ctx, lease, wctx, pluginapi.WebPreviewControlRequest{
		SnapshotID: snap.ID, Op: "activate", SurfaceID: "ext:demo:card", MountSeq: seq,
	}); err != nil {
		t.Fatalf("activate 失败：%v", err)
	}
	live := drv.lastPreview.Load()
	if live == nil || live.IsDestroyed() {
		t.Fatal("activate 后应存在未销毁句柄")
	}
	if _, err := ext.PreviewControl(ctx, lease, wctx, pluginapi.WebPreviewControlRequest{
		SnapshotID: snap.ID, Op: "reload", SurfaceID: "ext:demo:card", MountSeq: seq,
	}); err != nil {
		t.Fatalf("reload 失败：%v", err)
	}
	if live.IsDestroyed() || live.loadCount.Load() != 1 {
		t.Fatalf("reload 应原地重载而非销毁句柄：destroyed=%v loads=%d", live.IsDestroyed(), live.loadCount.Load())
	}

	// 只读会话拦截 close 与无 SendText 的 PreviewSetTweaks（含空 SID 与陈旧 wctx.ReadOnly=false）。
	if !b.external.isReadOnlyForSnapshot(capabilities.ExternalWebContext{}, "") {
		t.Fatal("wctx.SessionID 与 snapSessionID 均为空时必须 fail-closed 返回 true")
	}
	archSnap, _, err := svc.PreviewHost().CreateOrUpdate(ctx, deskLease, webprev.PreviewCreateRequest{
		ID:        "snap-ext-ro",
		SessionID: archived.ID,
		Title:     "Archived",
		HTML:      "<html><body>ro</body></html>",
	})
	if err != nil {
		t.Fatal(err)
	}
	staleWritableCtx := capabilities.ExternalWebContext{SessionID: archived.ID, ReadOnly: false}
	for _, tc := range []struct {
		name string
		ctx  capabilities.ExternalWebContext
		id   string
	}{
		{"roCtx", roCtx, snap.ID},
		{"staleWritableOnArchived", staleWritableCtx, archSnap.ID},
	} {
		if _, err := ext.PreviewControl(ctx, lease, tc.ctx, pluginapi.WebPreviewControlRequest{
			SnapshotID: tc.id, Op: "close",
		}); !errors.Is(err, webhost.ErrWebPermissionDenied) {
			t.Fatalf("%s close 必须返回 ErrWebPermissionDenied，got=%v", tc.name, err)
		}
		if _, err := ext.PreviewSetTweaks(ctx, lease, tc.ctx, pluginapi.WebPreviewSetTweaksRequest{
			SnapshotID: tc.id, Values: map[string]any{"speed": 2},
		}); !errors.Is(err, webhost.ErrWebPermissionDenied) {
			t.Fatalf("%s 非 SendText PreviewSetTweaks 必须返回 ErrWebPermissionDenied，got=%v", tc.name, err)
		}
	}

	// 仅传 Values 不得覆盖原有 State，且返回最新快照与 TweakDirty=true。
	art, err := ext.PreviewSetTweaks(ctx, lease, wctx, pluginapi.WebPreviewSetTweaksRequest{
		SnapshotID: snap.ID, Values: map[string]any{"speed": 2},
	})
	if err != nil {
		t.Fatalf("PreviewSetTweaks 失败：%v", err)
	}
	if !art.TweakDirty || string(art.State) != `{"kept":true}` {
		t.Fatalf("PreviewSetTweaks 应保留原 State 并标记 TweakDirty：%+v state=%s", art, string(art.State))
	}

	// resize 后应重查最新快照并返回新高度。
	resized, err := ext.PreviewControl(ctx, lease, wctx, pluginapi.WebPreviewControlRequest{
		SnapshotID: snap.ID, Op: "resize", Height: 540,
	})
	if err != nil || resized.Height != 540 {
		t.Fatalf("resize 应持久化并重查返回最新高度：art=%+v err=%v", resized, err)
	}
}

func TestSendInspectCapturesAndAttachesScreenshot(t *testing.T) {
	ctx := context.Background()
	app, store, _ := newTestBridgeAppWithStore(t)
	drainUI := startTestUILoop(t, app.RT)
	sess, err := store.CreateInProject(ctx, "proj-1", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	drv := &stubBridgeWebDriver{shotPNG: testPNGBytes(t)}
	sessions := sessionctl.New(app)
	b := New(Deps{App: app, Sessions: sessions})
	b.WireRuntime()
	defer b.Close()

	svc := b.EnsureServiceWithDriver(drv)
	target, err := webpage.ResolveTarget("https://example.com/buy", webpage.PolicyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tab, _, err := svc.BrowserManager().OpenTabWithLease(ctx, b.PanelCtrl().BrowserLease(), sess.ID, "browser:2", target, true, false)
	if err != nil {
		t.Fatal(err)
	}
	page := drv.lastBrowser.Load()
	page.inspect.Store(&deskweb.InspectCapture{TabID: tab.ID, URL: target.URL, Selector: "#buy", Tag: "button"})
	if !b.PanelCtrl().StartInspect(sess.ID, "browser:2", tab.ID, 0) {
		t.Fatal("StartInspect 应启动成功")
	}
	waitForCondition(t, "等待元素检视捕获超时", drainUI, func() bool {
		return b.PanelCtrl().InspectCapture(sess.ID) != nil
	})

	browserHost := b.BuildBrowserPanelDeps(nil)
	if err := browserHost.SendInspect(2, sess.ID, tab.ID, true); err != nil {
		t.Fatalf("SendInspect 失败：%v", err)
	}
	var gotText string
	var gotAttachments int
	waitForCondition(t, "等待 SendInspect 回填草稿与截图超时", drainUI, func() bool {
		d := app.SavedDraft(app.DraftTarget(sess.ID))
		if d.Text != "" || len(d.Attachments) > 0 {
			gotText = d.Text
			gotAttachments = len(d.Attachments)
			return true
		}
		return false
	})
	if !strings.Contains(gotText, "#buy") || gotAttachments != 1 || page.shotCalls.Load() != 1 {
		t.Fatalf("SendInspect 应写入提示词与 1 张截图附件：text=%q attachments=%d shots=%d", gotText, gotAttachments, page.shotCalls.Load())
	}
}

func TestPopoutNewBlankTabAndSlashCommands(t *testing.T) {
	ctx := context.Background()
	app, store, _ := newTestBridgeAppWithStore(t)
	drainUI := startTestUILoop(t, app.RT)
	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	drv := &stubBridgeWebDriver{shotPNG: testPNGBytes(t)}
	b := New(Deps{App: app})
	b.WireRuntime()
	defer b.Close()

	svc := b.EnsureServiceWithDriver(drv)
	target, _ := webpage.ResolveTarget("https://example.com", webpage.PolicyOptions{})
	if _, _, err := svc.BrowserManager().OpenTabWithLease(ctx, b.PanelCtrl().BrowserLease(), sess.ID, "browser:7", target, true, false); err != nil {
		t.Fatal(err)
	}

	host := panelbrowser.Host{Deps: b.BuildBrowserPanelDeps(nil)}
	b.browserHostRef = &host
	ref1 := statewf.PanelTabRef{ID: 1, Kind: panelbrowser.PanelKind, Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sess.ID}}
	ref7 := statewf.PanelTabRef{ID: 7, Kind: panelbrowser.PanelKind, Owner: statewf.PanelOwnerKey{WindowID: "popout:7", SessionID: sess.ID}}
	leaf := panelbrowser.NewLeaf(app, b.browserHostRef)
	if err := leaf.Restore(ref1, statewf.PanelRestoreVersionV1, json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err := leaf.Restore(ref7, statewf.PanelRestoreVersionV1, json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	b.PanelCtrl().BindPanelTabSession(7, sess.ID)

	pal := theme.Compute(false, theme.AccentBlue, 0.6)
	palSig := ui.NewSignal(pal)
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Row().Children(func() {
			panelbrowser.BuildBrowserPane(app, b.browserHostRef, ref1)
			panelbrowser.BuildBrowserPane(app, b.browserHostRef, ref7)
		})
	}, 900, 600)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. 副窗 + 按钮应按 surfID=browser:7 路由到 tab 7 并置位用户锁定。
	meta := b.PanelCtrl().BrowserPanelTabMeta(7, locales.In("zh-Hans"))
	meta.OnNewInlineTab()
	tt.Frame()
	if !b.PanelCtrl().IsUserPinnedTab("browser:7") || b.PanelCtrl().IsUserPinnedTab("browser:1") {
		t.Fatalf("副窗 + 按钮应仅路由到 browser:7：pin7=%v pin1=%v",
			b.PanelCtrl().IsUserPinnedTab("browser:7"), b.PanelCtrl().IsUserPinnedTab("browser:1"))
	}

	// 2. /browser-devtools 与裸 /new-tab 均已接通。
	b.PanelCtrl().SetUserPinnedTab("browser:7", false)
	if _, err := b.Tools().ExecuteBrowserCommand(ctx, webtools.CommandRequest{Name: webtools.CmdBrowserDevTools, SessionID: sess.ID}); err != nil {
		t.Fatalf("/browser-devtools failed: %v", err)
	}
	drainUI()
	if drv.lastBrowser.Load().devTools.Load() != 1 {
		t.Fatalf("期望 DevTools 被调用 1 次，got=%d", drv.lastBrowser.Load().devTools.Load())
	}
	if _, err := b.Tools().ExecuteBrowserCommand(ctx, webtools.CommandRequest{Name: webtools.CmdNewTab, SessionID: sess.ID}); err != nil {
		t.Fatalf("裸 /new-tab failed: %v", err)
	}
	drainUI()
	tt.Frame()
	if !b.PanelCtrl().IsUserPinnedTab("browser:7") {
		t.Fatal("裸 /new-tab 应经 OnStartNewBlankTab 触发当前会话浏览器新建空白页")
	}
}
