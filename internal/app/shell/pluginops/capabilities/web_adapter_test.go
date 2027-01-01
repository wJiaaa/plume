// web_adapter_test.go 验证 pluginops/capabilities.WebAdapter 对外部插件受控 Web 能力（8 预览 + 5 浏览器动作）、
// 媒体落盘、只读阻断、截图路径安全校验及租约撤销的透传契约。
package capabilities

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	webpage "plume/internal/app/desktop/bridge/web/page"
	webtools "plume/internal/app/desktop/bridge/web/tools"
	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/capext/webhost"
	"plume/internal/plugin/runtime/capimpl"
)

type stubExternalWebOps struct {
	lastCtx        ExternalWebContext
	revoked        map[webhost.WebLease]bool
	pngBytes       []byte
	sentTexts      []string
	saveScreenshot func(wctx ExternalWebContext, savePath string, pngBytes []byte) (string, error)
	resolveSession func(preferredSID, tabID string) string
	browserCalls   int
}

func (s *stubExternalWebOps) PreviewCreate(_ context.Context, _ webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebPreviewCreateRequest) (pluginapi.WebPreviewCreateResponse, []byte, error) {
	s.lastCtx = wctx
	return pluginapi.WebPreviewCreateResponse{
		Artifact: pluginapi.PreviewArtifactView{SnapshotID: "snap-1", SessionID: wctx.SessionID, Title: req.Title, Published: true},
		OK:       true,
	}, s.pngBytes, nil
}

func (s *stubExternalWebOps) PreviewGet(_ context.Context, _ webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebPreviewGetRequest) (pluginapi.PreviewArtifactView, error) {
	s.lastCtx = wctx
	return pluginapi.PreviewArtifactView{SnapshotID: req.SnapshotID, SessionID: wctx.SessionID, Title: "Demo"}, nil
}

func (s *stubExternalWebOps) PreviewList(_ context.Context, _ webhost.WebLease, wctx ExternalWebContext, _ pluginapi.WebPreviewListRequest) (pluginapi.WebPreviewListResponse, error) {
	s.lastCtx = wctx
	return pluginapi.WebPreviewListResponse{Items: []pluginapi.PreviewArtifactView{}, Limit: 20}, nil
}

func (s *stubExternalWebOps) PreviewSetTweaks(_ context.Context, _ webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebPreviewSetTweaksRequest) (pluginapi.PreviewArtifactView, error) {
	s.lastCtx = wctx
	return pluginapi.PreviewArtifactView{SnapshotID: req.SnapshotID, SessionID: wctx.SessionID, Title: "Demo"}, nil
}

func (s *stubExternalWebOps) PreviewCapturePNG(_ context.Context, _ webhost.WebLease, wctx ExternalWebContext, _ pluginapi.WebPreviewCaptureRequest) (string, []byte, error) {
	s.lastCtx = wctx
	return wctx.SessionID, s.pngBytes, nil
}

func (s *stubExternalWebOps) PreviewDrainDirty(_ context.Context, _ webhost.WebLease, wctx ExternalWebContext, _ pluginapi.WebPreviewDrainDirtyRequest) (pluginapi.WebPreviewDrainDirtyResponse, error) {
	s.lastCtx = wctx
	return pluginapi.WebPreviewDrainDirtyResponse{SessionID: wctx.SessionID, Changes: []pluginapi.PreviewStateChangeView{}}, nil
}

func (s *stubExternalWebOps) PreviewControl(_ context.Context, _ webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebPreviewControlRequest) (pluginapi.PreviewArtifactView, error) {
	s.lastCtx = wctx
	return pluginapi.PreviewArtifactView{SnapshotID: req.SnapshotID, SessionID: wctx.SessionID, Title: "Demo"}, nil
}

func (s *stubExternalWebOps) PreviewDeleteSession(_ context.Context, _ webhost.WebLease, wctx ExternalWebContext, _ pluginapi.WebPreviewDeleteSessionRequest) error {
	s.lastCtx = wctx
	return nil
}

func (s *stubExternalWebOps) BrowserOpen(_ context.Context, _ webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebBrowserOpenRequest) (pluginapi.WebBrowserOpenResponse, error) {
	s.lastCtx = wctx
	return pluginapi.WebBrowserOpenResponse{Tab: pluginapi.BrowserTabView{ID: "tab-1", SessionID: wctx.SessionID, URL: req.URL}}, nil
}

func (s *stubExternalWebOps) BrowserAct(_ context.Context, _ webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebBrowserActRequest) (pluginapi.WebBrowserActResponse, error) {
	s.browserCalls++
	s.lastCtx = wctx
	return pluginapi.WebBrowserActResponse{TabID: "tab-1", Action: req.Action, OK: true}, nil
}

func (s *stubExternalWebOps) BrowserTabs(_ context.Context, _ webhost.WebLease, wctx ExternalWebContext, _ pluginapi.WebBrowserTabsRequest) (pluginapi.WebBrowserTabsResponse, error) {
	s.lastCtx = wctx
	return pluginapi.WebBrowserTabsResponse{Tabs: []pluginapi.BrowserTabView{}}, nil
}

func (s *stubExternalWebOps) BrowserViewport(_ context.Context, _ webhost.WebLease, wctx ExternalWebContext, req pluginapi.WebBrowserViewportRequest) (pluginapi.BrowserTabView, error) {
	s.browserCalls++
	s.lastCtx = wctx
	return pluginapi.BrowserTabView{ID: "tab-1", SessionID: wctx.SessionID, Viewport: req.Viewport}, nil
}

func (s *stubExternalWebOps) BrowserScreenshotPNG(_ context.Context, _ webhost.WebLease, wctx ExternalWebContext, _ pluginapi.WebBrowserScreenshotRequest) (ExternalBrowserScreenshot, error) {
	s.browserCalls++
	s.lastCtx = wctx
	return ExternalBrowserScreenshot{TabID: "tab-1", URL: "https://example.com", Title: "Ex", Width: 4, Height: 4, PNG: s.pngBytes}, nil
}

func (s *stubExternalWebOps) SaveBrowserScreenshot(wctx ExternalWebContext, savePath string, pngBytes []byte) (string, error) {
	s.lastCtx = wctx
	if s.saveScreenshot != nil {
		return s.saveScreenshot(wctx, savePath, pngBytes)
	}
	return saveScreenshotViaWebtools("", wctx, savePath, pngBytes)
}

func saveScreenshotViaWebtools(homeDir string, wctx ExternalWebContext, savePath string, pngBytes []byte) (string, error) {
	saved, err := webtools.SaveBrowserScreenshotToFile(wctx.CWD, homeDir, wctx.DataDir, savePath, pngBytes)
	switch {
	case err == nil:
		return saved, nil
	case errors.Is(err, webpage.ErrPathTraversal), errors.Is(err, webpage.ErrSensitivePath), errors.Is(err, os.ErrPermission):
		return "", webhost.ErrWebPermissionDenied
	case errors.Is(err, webtools.ErrScreenshotWorkspaceRequired):
		return "", webhost.ErrWebInvalidArgument
	default:
		return "", err
	}
}

func (s *stubExternalWebOps) ResolveSessionForTab(preferredSID, tabID string) string {
	if s.resolveSession != nil {
		return s.resolveSession(preferredSID, tabID)
	}
	return preferredSID
}
func (s *stubExternalWebOps) RevokeLease(lease webhost.WebLease)         { s.revoked[lease] = true }
func (s *stubExternalWebOps) IsLeaseRevoked(lease webhost.WebLease) bool { return s.revoked[lease] }

func makeTinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 12, G: 34, B: 56, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestWebAdapterMediaClipboardSavePathAndLease(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "appdata")
	workDir := filepath.Join(dir, "workspace")
	for _, d := range []string{dataDir, workDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	pngRaw := makeTinyPNG(t)
	ops := &stubExternalWebOps{revoked: map[webhost.WebLease]bool{}, pngBytes: pngRaw}

	sessStore, err := session.Open(context.Background(), filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatalf("open sessions.db: %v", err)
	}
	t.Cleanup(func() { _ = sessStore.Close() })

	var clipboardCalled bool
	var readOnly bool
	rt := &state.Runtime{}
	app := &state.App{
		RT:        rt,
		DataDir:   dataDir,
		Sessions:  []session.Summary{{ID: "sess-1", CWD: workDir}},
		CurrentID: "sess-1",
	}
	backend := NewBackend(BackendDeps{RT: rt, Store: sessStore, DataDir: dataDir})
	desk := NewDesktop(backend, DesktopDeps{
		App:               app,
		ExternalWeb:       ops,
		IsSessionReadOnly: func(string) bool { return readOnly },
		WriteClipboardPNG: func(raw []byte) error {
			clipboardCalled = len(raw) == len(pngRaw)
			return nil
		},
	})

	wh := desk.WebHost()
	if wh == nil {
		t.Fatal("expected non-nil WebHost adapter when ExternalWeb is provided")
	}
	lease := webhost.WebLease{PluginID: "com.demo.web", InstanceGen: 1}
	ctx := webhost.WithWebSessionID(context.Background(), "sess-1")

	// 1. PreviewCreate 将首帧海报写入媒体库。
	createResp, err := wh.PreviewCreate(ctx, lease, pluginapi.WebPreviewCreateRequest{Title: "Card", HTML: "<p>hi</p>", Check: true})
	if err != nil || !strings.HasPrefix(createResp.ScreenshotRef, "media://") || createResp.Artifact.PosterMediaRef != createResp.ScreenshotRef {
		t.Fatalf("unexpected PreviewCreate response: %+v err=%v", createResp, err)
	}

	// 2. PreviewCapture 整页截图写媒体库并同步写剪贴板。
	capResp, err := wh.PreviewCapture(ctx, lease, pluginapi.WebPreviewCaptureRequest{SnapshotID: "snap-1", FullPage: true})
	if err != nil || !strings.HasPrefix(capResp.MediaRef, "media://") || !clipboardCalled {
		t.Fatalf("unexpected PreviewCapture response: %+v clipboard=%v err=%v", capResp, clipboardCalled, err)
	}

	// 3. BrowserScreenshot 工作区内合法路径落盘与只读拦截。
	absShot := filepath.Join(workDir, "out", "page.png")
	wantAbsShot := absShot
	if realWork, err := filepath.EvalSymlinks(workDir); err == nil {
		wantAbsShot = filepath.Join(realWork, "out", "page.png")
	}
	shotResp, err := wh.BrowserScreenshot(ctx, lease, pluginapi.WebBrowserScreenshotRequest{TabID: "tab-1", SavePath: absShot})
	if err != nil || shotResp.SavedPath != wantAbsShot || !strings.HasPrefix(shotResp.MediaRef, "media://") {
		t.Fatalf("unexpected BrowserScreenshot response: %+v wantSaved=%q err=%v", shotResp, wantAbsShot, err)
	}
	if _, statErr := os.Stat(absShot); statErr != nil {
		t.Fatalf("expected screenshot file written at %q: %v", absShot, statErr)
	}
	relResp, err := wh.BrowserScreenshot(ctx, lease, pluginapi.WebBrowserScreenshotRequest{TabID: "tab-1", SavePath: filepath.Join("out", "rel.png")})
	if err != nil || !strings.HasSuffix(relResp.SavedPath, filepath.Join("out", "rel.png")) {
		t.Fatalf("unexpected relative BrowserScreenshot response: %+v err=%v", relResp, err)
	}
	readOnly = true
	roTarget := filepath.Join(workDir, "out", "readonly.png")
	if _, err := wh.BrowserScreenshot(ctx, lease, pluginapi.WebBrowserScreenshotRequest{TabID: "tab-1", SavePath: roTarget}); !errors.Is(err, webhost.ErrWebPermissionDenied) {
		t.Fatalf("expected read-only screenshot save rejected, got %v", err)
	}
	if _, statErr := os.Stat(roTarget); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("read-only rejected target must not exist, statErr=%v", statErr)
	}

	// 4. 租约撤销透传。
	if wh.IsLeaseRevoked(lease) {
		t.Fatal("lease should not be revoked initially")
	}
	wh.RevokeLease(lease)
	if !wh.IsLeaseRevoked(lease) {
		t.Fatal("expected RevokeLease to propagate")
	}
}

func TestWebAdapterBrowserScreenshotPathPolicyDeny(t *testing.T) {
	baseDir := t.TempDir()
	workDir := filepath.Join(baseDir, "workspace")
	outsideDir := filepath.Join(baseDir, "outside")
	homeDir := filepath.Join(baseDir, "home")
	dataDir := filepath.Join(baseDir, "appdata")
	for _, d := range []string{workDir, outsideDir, filepath.Join(homeDir, ".ssh"), dataDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	pngRaw := makeTinyPNG(t)
	ops := &stubExternalWebOps{
		revoked:  map[webhost.WebLease]bool{},
		pngBytes: pngRaw,
		saveScreenshot: func(wctx ExternalWebContext, savePath string, raw []byte) (string, error) {
			return saveScreenshotViaWebtools(homeDir, wctx, savePath, raw)
		},
	}

	sessStore, err := session.Open(context.Background(), filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatalf("open sessions.db: %v", err)
	}
	t.Cleanup(func() { _ = sessStore.Close() })

	rt := &state.Runtime{}
	app := &state.App{
		RT:      rt,
		DataDir: dataDir,
		Sessions: []session.Summary{
			{ID: "sess-ws", CWD: workDir},
			{ID: "sess-home", CWD: homeDir},
			{ID: "sess-data", CWD: dataDir},
			{ID: "sess-nocwd", CWD: ""},
		},
	}
	backend := NewBackend(BackendDeps{RT: rt, Store: sessStore, DataDir: dataDir})
	desk := NewDesktop(backend, DesktopDeps{App: app, ExternalWeb: ops})
	wh := desk.WebHost()
	lease := webhost.WebLease{PluginID: "com.demo.web", InstanceGen: 1}

	assertDeniedNoFile := func(name, sid, savePath, checkPath string, wantErr error) {
		t.Helper()
		ctx := webhost.WithApprovalCall(webhost.WithWebSessionID(context.Background(), sid), capimpl.ApprovalCall{SessionID: sid})
		if _, err := wh.BrowserScreenshot(ctx, lease, pluginapi.WebBrowserScreenshotRequest{TabID: "tab-1", SavePath: savePath}); !errors.Is(err, wantErr) {
			t.Fatalf("%s: savePath=%q err=%v, want %v", name, savePath, err, wantErr)
		}
		if checkPath != "" {
			if _, statErr := os.Stat(checkPath); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("%s: denied target %q must not be created, statErr=%v", name, checkPath, statErr)
			}
		}
	}

	// 1. 不含 ".." 的工作区外绝对路径（含模拟宿主目录 dotfiles）必须拒绝且不落盘。
	outsideAbs := filepath.Join(outsideDir, "outside.png")
	assertDeniedNoFile("outside_abs", "sess-ws", outsideAbs, outsideAbs, webhost.ErrWebPermissionDenied)
	homeRC := filepath.Join(homeDir, ".zshrc")
	assertDeniedNoFile("outside_home_rc", "sess-ws", homeRC, homeRC, webhost.ErrWebPermissionDenied)

	// 2. 相对路径遍历必须拒绝且不落盘。
	assertDeniedNoFile("rel_traversal", "sess-ws", filepath.Join("..", "escape.png"), filepath.Join(baseDir, "escape.png"), webhost.ErrWebPermissionDenied)

	// 3. 工作区内目录与文件软链逃逸必须拒绝且不落盘。
	symDir := filepath.Join(workDir, "linked_out")
	if err := os.Symlink(outsideDir, symDir); err == nil {
		assertDeniedNoFile("symlink_dir_escape", "sess-ws", filepath.Join("linked_out", "leak.png"), filepath.Join(outsideDir, "leak.png"), webhost.ErrWebPermissionDenied)
	}
	symFileTarget := filepath.Join(outsideDir, "file_leak.png")
	symFile := filepath.Join(workDir, "link.png")
	if err := os.Symlink(symFileTarget, symFile); err == nil {
		assertDeniedNoFile("symlink_file_escape", "sess-ws", "link.png", symFileTarget, webhost.ErrWebPermissionDenied)
	}

	// 4. 敏感路径（工作区内 .env、~/.ssh、dataDir）即便落在允许根内也必须被敏感策略拒绝且不落盘。
	dotEnvPath := filepath.Join(workDir, ".env")
	assertDeniedNoFile("sensitive_dotenv", "sess-ws", dotEnvPath, dotEnvPath, webhost.ErrWebPermissionDenied)
	sshPath := filepath.Join(homeDir, ".ssh", "shot.png")
	assertDeniedNoFile("sensitive_ssh", "sess-home", sshPath, sshPath, webhost.ErrWebPermissionDenied)
	dataPath := filepath.Join(dataDir, "shot.png")
	assertDeniedNoFile("sensitive_datadir", "sess-data", dataPath, dataPath, webhost.ErrWebPermissionDenied)

	// 5. 缺少工作区 CWD 时传入外部绝对路径同样必须拒绝且不落盘。
	noCwdAbs := filepath.Join(outsideDir, "nocwd.png")
	assertDeniedNoFile("missing_cwd_abs", "sess-nocwd", noCwdAbs, noCwdAbs, webhost.ErrWebInvalidArgument)
}

func TestWebAdapterOnlyServesTheCallersSession(t *testing.T) {
	ctx := t.Context()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	newSession := func(owner string) string {
		sess, err := store.CreateWithOptions(ctx, session.CreateOptions{Owner: owner})
		if err != nil {
			t.Fatal(err)
		}
		return sess.ID
	}
	current, other, owned := newSession(""), newSession(""), newSession("com.demo.web")

	rt := &state.Runtime{}
	ops := &stubExternalWebOps{revoked: map[webhost.WebLease]bool{}}
	desk := NewDesktop(NewBackend(BackendDeps{RT: rt, Store: store}), DesktopDeps{
		App: &state.App{RT: rt, CurrentID: current}, ExternalWeb: ops, IsSessionReadOnly: func(string) bool { return false },
	})
	web, lease := desk.WebHost(), webhost.WebLease{PluginID: "com.demo.web", InstanceGen: 1}
	inCall := func(sid string) context.Context {
		return webhost.WithApprovalCall(webhost.WithWebSessionID(ctx, sid), capimpl.ApprovalCall{SessionID: sid})
	}
	cases := []struct {
		name    string
		ctx     context.Context
		session string
		want    bool
	}{
		{name: "界面里操作当前会话", ctx: ctx, session: current, want: true},
		{name: "界面里写别的会话编号", ctx: ctx, session: other},
		{name: "整个请求冒充别的会话", ctx: webhost.WithWebSessionID(ctx, other)},
		{name: "插件自己的会话", ctx: ctx, session: owned, want: true},
		{name: "工具调用所在的会话", ctx: inCall(other), want: true},
		{name: "工具调用里写别的会话编号", ctx: inCall(other), session: current},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := map[string]func() error{
				"列表": func() error {
					_, err := web.PreviewList(tc.ctx, lease, pluginapi.WebPreviewListRequest{SessionID: tc.session})
					return err
				},
				"取状态变更": func() error {
					_, err := web.PreviewDrainDirty(tc.ctx, lease, pluginapi.WebPreviewDrainDirtyRequest{SessionID: tc.session})
					return err
				},
				"清空": func() error {
					return web.PreviewDeleteSession(tc.ctx, lease, pluginapi.WebPreviewDeleteSessionRequest{SessionID: tc.session})
				},
				"打开网页": func() error {
					_, err := web.BrowserOpen(tc.ctx, lease, pluginapi.WebBrowserOpenRequest{SessionID: tc.session, URL: "https://example.com"})
					return err
				},
			}
			for name, call := range calls {
				if err := call(); (err == nil) != tc.want || (!tc.want && !errors.Is(err, webhost.ErrWebNotFound)) {
					t.Errorf("%s：得到 %v，期望放行=%v", name, err, tc.want)
				}
			}
		})
	}
}

func TestWebAdapterBrowserTabCrossSessionIDORDenied(t *testing.T) {
	ctx := t.Context()
	dataDir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	newSession := func(owner string) string {
		sess, err := store.CreateWithOptions(ctx, session.CreateOptions{Owner: owner})
		if err != nil {
			t.Fatal(err)
		}
		return sess.ID
	}
	current, victim, owned := newSession(""), newSession(""), newSession("com.demo.web")

	rt := &state.Runtime{}
	ops := &stubExternalWebOps{
		revoked:  map[webhost.WebLease]bool{},
		pngBytes: makeTinyPNG(t),
		resolveSession: func(preferredSID, tabID string) string {
			switch tabID {
			case "tab-victim":
				return victim
			case "tab-owned":
				return owned
			default:
				return preferredSID
			}
		},
	}
	desk := NewDesktop(NewBackend(BackendDeps{RT: rt, Store: store, DataDir: dataDir}), DesktopDeps{
		App: &state.App{RT: rt, DataDir: dataDir, CurrentID: current}, ExternalWeb: ops, IsSessionReadOnly: func(string) bool { return false },
	})
	web, lease := desk.WebHost(), webhost.WebLease{PluginID: "com.demo.web", InstanceGen: 1}
	inCall := webhost.WithApprovalCall(webhost.WithWebSessionID(ctx, current), capimpl.ApprovalCall{SessionID: current})

	// 1. 跨会话 tabID 反查出受害会话时，三个动作均必须在进入 ops 前被拒绝并返回 ErrWebNotFound。
	for _, callCtx := range []context.Context{ctx, inCall} {
		if _, err := web.BrowserAct(callCtx, lease, pluginapi.WebBrowserActRequest{TabID: "tab-victim", Action: "click"}); !errors.Is(err, webhost.ErrWebNotFound) {
			t.Fatalf("BrowserAct cross-session IDOR got err=%v, want ErrWebNotFound", err)
		}
		if _, err := web.BrowserViewport(callCtx, lease, pluginapi.WebBrowserViewportRequest{TabID: "tab-victim", Viewport: pluginapi.BrowserViewportSpec{Preset: "mobile"}}); !errors.Is(err, webhost.ErrWebNotFound) {
			t.Fatalf("BrowserViewport cross-session IDOR got err=%v, want ErrWebNotFound", err)
		}
		if _, err := web.BrowserScreenshot(callCtx, lease, pluginapi.WebBrowserScreenshotRequest{TabID: "tab-victim"}); !errors.Is(err, webhost.ErrWebNotFound) {
			t.Fatalf("BrowserScreenshot cross-session IDOR got err=%v, want ErrWebNotFound", err)
		}
	}
	if ops.browserCalls != 0 {
		t.Fatalf("cross-session IDOR must not invoke ops browser handlers, got %d calls", ops.browserCalls)
	}

	// 2. 归属本插件会话的 tabID 正常放行。
	if _, err := web.BrowserAct(ctx, lease, pluginapi.WebBrowserActRequest{TabID: "tab-owned", Action: "click"}); err != nil {
		t.Fatalf("owned tab BrowserAct failed: %v", err)
	}
	if _, err := web.BrowserViewport(ctx, lease, pluginapi.WebBrowserViewportRequest{TabID: "tab-owned", Viewport: pluginapi.BrowserViewportSpec{Preset: "desktop"}}); err != nil {
		t.Fatalf("owned tab BrowserViewport failed: %v", err)
	}
	if _, err := web.BrowserScreenshot(ctx, lease, pluginapi.WebBrowserScreenshotRequest{TabID: "tab-owned"}); err != nil {
		t.Fatalf("owned tab BrowserScreenshot failed: %v", err)
	}
	if ops.browserCalls != 3 {
		t.Fatalf("expected 3 authorized browser calls, got %d", ops.browserCalls)
	}
}
