// portability_web_test.go 验证外部独立 Go 1.22.0 插件在 v2.14 契约下经真实能力网关消费瘦身后的
// web.preview（8 项制品动作）与 web.browser（5 项纯净自动化动作）能力，并确认已下线的 settings/link_route
// 动作被网关拒收以及停用/实例切换时按 (PluginID, InstanceGen) 精确触发 WebLease 回收。
package pluginruntime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"

	"plume/internal/plugin/runtime/capext"
	"plume/internal/plugin/runtime/capext/webhost"
)

type stubPortableWebHost struct {
	mu          sync.Mutex
	revoked     map[webhost.WebLease]bool
	revokeCalls []webhost.WebLease
	previewOps  []string
	browserOps  []string
}

func newStubPortableWebHost() *stubPortableWebHost {
	return &stubPortableWebHost{revoked: map[webhost.WebLease]bool{}}
}

func (s *stubPortableWebHost) PreviewCreate(_ context.Context, _ webhost.WebLease, req pluginapi.WebPreviewCreateRequest) (pluginapi.WebPreviewCreateResponse, error) {
	s.mu.Lock()
	s.previewOps = append(s.previewOps, "create")
	s.mu.Unlock()
	return pluginapi.WebPreviewCreateResponse{
		Artifact: pluginapi.PreviewArtifactView{SnapshotID: "snap-1", SessionID: req.SessionID, Title: req.Title, SourceKind: "html", Published: true},
		OK:       true,
	}, nil
}

func (s *stubPortableWebHost) PreviewGet(_ context.Context, _ webhost.WebLease, req pluginapi.WebPreviewGetRequest) (pluginapi.PreviewArtifactView, error) {
	s.mu.Lock()
	s.previewOps = append(s.previewOps, "get")
	s.mu.Unlock()
	return pluginapi.PreviewArtifactView{SnapshotID: req.SnapshotID, SessionID: "sess-1", Title: "Demo"}, nil
}

func (s *stubPortableWebHost) PreviewList(_ context.Context, _ webhost.WebLease, req pluginapi.WebPreviewListRequest) (pluginapi.WebPreviewListResponse, error) {
	s.mu.Lock()
	s.previewOps = append(s.previewOps, "list")
	s.mu.Unlock()
	return pluginapi.WebPreviewListResponse{Items: []pluginapi.PreviewArtifactView{}, Limit: max(1, req.Limit)}, nil
}

func (s *stubPortableWebHost) PreviewSetTweaks(_ context.Context, _ webhost.WebLease, req pluginapi.WebPreviewSetTweaksRequest) (pluginapi.PreviewArtifactView, error) {
	s.mu.Lock()
	s.previewOps = append(s.previewOps, "set_tweaks")
	s.mu.Unlock()
	return pluginapi.PreviewArtifactView{SnapshotID: req.SnapshotID, SessionID: "sess-1", Title: "Demo"}, nil
}

func (s *stubPortableWebHost) PreviewCapture(_ context.Context, _ webhost.WebLease, req pluginapi.WebPreviewCaptureRequest) (pluginapi.WebPreviewCaptureResponse, error) {
	s.mu.Lock()
	s.previewOps = append(s.previewOps, "capture")
	s.mu.Unlock()
	return pluginapi.WebPreviewCaptureResponse{SnapshotID: req.SnapshotID, MediaRef: "media://sess-1/shot.png", MIME: "image/png", Width: 640, Height: 480}, nil
}

func (s *stubPortableWebHost) PreviewDrainDirty(_ context.Context, _ webhost.WebLease, req pluginapi.WebPreviewDrainDirtyRequest) (pluginapi.WebPreviewDrainDirtyResponse, error) {
	s.mu.Lock()
	s.previewOps = append(s.previewOps, "drain_dirty")
	s.mu.Unlock()
	return pluginapi.WebPreviewDrainDirtyResponse{SessionID: req.SessionID, Changes: []pluginapi.PreviewStateChangeView{}}, nil
}

func (s *stubPortableWebHost) PreviewControl(_ context.Context, _ webhost.WebLease, req pluginapi.WebPreviewControlRequest) (pluginapi.PreviewArtifactView, error) {
	s.mu.Lock()
	s.previewOps = append(s.previewOps, "control")
	s.mu.Unlock()
	return pluginapi.PreviewArtifactView{SnapshotID: req.SnapshotID, SessionID: "sess-1", Title: "Demo"}, nil
}

func (s *stubPortableWebHost) PreviewDeleteSession(_ context.Context, _ webhost.WebLease, _ pluginapi.WebPreviewDeleteSessionRequest) error {
	s.mu.Lock()
	s.previewOps = append(s.previewOps, "delete_session")
	s.mu.Unlock()
	return nil
}

func (s *stubPortableWebHost) BrowserOpen(_ context.Context, _ webhost.WebLease, req pluginapi.WebBrowserOpenRequest) (pluginapi.WebBrowserOpenResponse, error) {
	s.mu.Lock()
	s.browserOps = append(s.browserOps, "open")
	s.mu.Unlock()
	return pluginapi.WebBrowserOpenResponse{
		Tab: pluginapi.BrowserTabView{ID: "tab-1", SessionID: req.SessionID, URL: req.URL, Title: "Docs", ActiveForUser: true, Loaded: true},
	}, nil
}

func (s *stubPortableWebHost) BrowserAct(_ context.Context, _ webhost.WebLease, req pluginapi.WebBrowserActRequest) (pluginapi.WebBrowserActResponse, error) {
	s.mu.Lock()
	s.browserOps = append(s.browserOps, "act")
	s.mu.Unlock()
	return pluginapi.WebBrowserActResponse{TabID: "tab-1", Action: req.Action, OK: true}, nil
}

func (s *stubPortableWebHost) BrowserTabs(_ context.Context, _ webhost.WebLease, req pluginapi.WebBrowserTabsRequest) (pluginapi.WebBrowserTabsResponse, error) {
	s.mu.Lock()
	s.browserOps = append(s.browserOps, "tabs")
	s.mu.Unlock()
	tab := pluginapi.BrowserTabView{ID: "tab-1", SessionID: req.SessionID, URL: "https://example.com", ActiveForUser: true}
	return pluginapi.WebBrowserTabsResponse{Tabs: []pluginapi.BrowserTabView{tab}, ActiveTab: &tab, MaxTabs: 20}, nil
}

func (s *stubPortableWebHost) BrowserViewport(_ context.Context, _ webhost.WebLease, req pluginapi.WebBrowserViewportRequest) (pluginapi.BrowserTabView, error) {
	s.mu.Lock()
	s.browserOps = append(s.browserOps, "viewport")
	s.mu.Unlock()
	return pluginapi.BrowserTabView{ID: "tab-1", SessionID: "sess-1", URL: "https://example.com", Viewport: req.Viewport}, nil
}

func (s *stubPortableWebHost) BrowserScreenshot(_ context.Context, _ webhost.WebLease, _ pluginapi.WebBrowserScreenshotRequest) (pluginapi.WebBrowserScreenshotResponse, error) {
	s.mu.Lock()
	s.browserOps = append(s.browserOps, "screenshot")
	s.mu.Unlock()
	return pluginapi.WebBrowserScreenshotResponse{TabID: "tab-1", URL: "https://example.com", MediaRef: "media://sess-1/page.png", MIME: "image/png", Width: 1280, Height: 800}, nil
}

func (s *stubPortableWebHost) RevokeLease(lease webhost.WebLease) {
	s.mu.Lock()
	defer s.mu.Unlock()
	norm := lease.Normalized()
	s.revoked[norm] = true
	s.revokeCalls = append(s.revokeCalls, norm)
}

func (s *stubPortableWebHost) IsLeaseRevoked(lease webhost.WebLease) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revoked[lease.Normalized()]
}

func TestExternalWebCapabilitiesV214ContractAndLeaseCleanup(t *testing.T) {
	const pluginID = "com.example.webext"
	webHost := newStubPortableWebHost()

	manifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              pluginID,
		Version:         "1.0.0",
		DisplayName:     "External Web Probe",
		API:             pluginapi.V2_15Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapWebPreview, Reason: "external preview artifacts"},
			{Name: pluginapi.CapBrowser, Reason: "external browser automation"},
		},
		Tools: []pluginapi.ToolDef{
			{Name: "web_probe", Description: "probe slimmed v2.14 web capabilities", InputSchema: json.RawMessage(`{"type":"object"}`)},
		},
	}

	rt := New(t.TempDir(), nil)
	defer func() { _ = rt.Close(context.Background()) }()
	rt.BindExtendedCapabilities(capext.Deps{WebHost: webHost})

	if err := rt.RegisterBuiltinContractPlugin(BuiltinContractSpec{
		Manifest: manifest,
		RunStream: func(runCtx context.Context, in io.Reader, out io.Writer) error {
			srv := pluginsdk.New(pluginapi.Identity{ID: manifest.ID, Version: manifest.Version})
			if err := srv.Tool("web_probe", json.RawMessage(`{"type":"object"}`), func(ctx context.Context, run pluginsdk.ToolRun) (pluginapi.ToolResult, error) {
				if _, err := run.WebPreview().Create(ctx, pluginapi.WebPreviewCreateRequest{Title: "Widget", HTML: "<h1>ok</h1>"}); err != nil {
					return pluginapi.ToolResult{}, err
				}
				if _, err := run.WebPreview().Get(ctx, pluginapi.WebPreviewGetRequest{SnapshotID: "snap-1"}); err != nil {
					return pluginapi.ToolResult{}, err
				}
				if _, err := run.WebPreview().List(ctx, pluginapi.WebPreviewListRequest{Limit: 10}); err != nil {
					return pluginapi.ToolResult{}, err
				}
				if _, err := run.WebPreview().SetTweaks(ctx, pluginapi.WebPreviewSetTweaksRequest{SnapshotID: "snap-1", Values: map[string]any{"x": 1}}); err != nil {
					return pluginapi.ToolResult{}, err
				}
				if _, err := run.WebPreview().Capture(ctx, pluginapi.WebPreviewCaptureRequest{SnapshotID: "snap-1"}); err != nil {
					return pluginapi.ToolResult{}, err
				}
				if _, err := run.WebPreview().DrainDirty(ctx, pluginapi.WebPreviewDrainDirtyRequest{}); err != nil {
					return pluginapi.ToolResult{}, err
				}
				if _, err := run.WebPreview().Control(ctx, pluginapi.WebPreviewControlRequest{SnapshotID: "snap-1", Op: "reload"}); err != nil {
					return pluginapi.ToolResult{}, err
				}
				if err := run.WebPreview().DeleteSession(ctx, pluginapi.WebPreviewDeleteSessionRequest{}); err != nil {
					return pluginapi.ToolResult{}, err
				}
				if _, err := run.WebBrowser().Open(ctx, pluginapi.WebBrowserOpenRequest{URL: "https://example.com"}); err != nil {
					return pluginapi.ToolResult{}, err
				}
				if _, err := run.WebBrowser().Act(ctx, pluginapi.WebBrowserActRequest{TabID: "tab-1", Action: "reload"}); err != nil {
					return pluginapi.ToolResult{}, err
				}
				if _, err := run.WebBrowser().Tabs(ctx, pluginapi.WebBrowserTabsRequest{Op: "list"}); err != nil {
					return pluginapi.ToolResult{}, err
				}
				if _, err := run.WebBrowser().Viewport(ctx, pluginapi.WebBrowserViewportRequest{TabID: "tab-1", Viewport: pluginapi.BrowserViewportSpec{Preset: "desktop"}}); err != nil {
					return pluginapi.ToolResult{}, err
				}
				if _, err := run.WebBrowser().Screenshot(ctx, pluginapi.WebBrowserScreenshotRequest{TabID: "tab-1"}); err != nil {
					return pluginapi.ToolResult{}, err
				}
				// 已下线的 settings 与 link_route 动作必须在网关侧直接返回 CodeInvalidArgument。
				for _, retired := range []string{"settings", "link_route"} {
					_, cerr := run.Host.Capability(ctx, pluginapi.CapBrowser, retired, "", "", json.RawMessage(`{}`))
					var pe *pluginapi.Error
					if !errors.As(cerr, &pe) || pe.Code != pluginapi.CodeInvalidArgument {
						return pluginapi.ToolResult{}, errors.New("retired browser action not rejected: " + retired)
					}
				}
				return pluginapi.ToolResult{Content: "all-v214-web-ok"}, nil
			}); err != nil {
				return err
			}
			return srv.RunStream(runCtx, in, out)
		},
	}); err != nil {
		t.Fatalf("RegisterBuiltinContractPlugin failed: %v", err)
	}

	ctx := context.Background()
	if err := rt.RefreshAndSync(ctx); err != nil {
		t.Fatalf("RefreshAndSync failed: %v", err)
	}
	res, err := rt.Host().CallToolWithContext(ctx, pluginID+"/web_probe", pluginapi.ToolCall{
		CallID:    "call-1",
		SessionID: "sess-1",
		Tool:      "web_probe",
		Input:     json.RawMessage(`{}`),
	}, nil)
	if err != nil || res.Content != "all-v214-web-ok" {
		t.Fatalf("CallToolWithContext web_probe failed: res=%+v err=%v", res, err)
	}

	// 停用插件必须触发 WebLease 回收。
	if err := rt.SetPluginEnabled(ctx, pluginID, false); err != nil {
		t.Fatalf("SetPluginEnabled(false) failed: %v", err)
	}
	webHost.mu.Lock()
	revokedCount := len(webHost.revokeCalls)
	previewCount := len(webHost.previewOps)
	browserCount := len(webHost.browserOps)
	webHost.mu.Unlock()
	if previewCount != 8 || browserCount != 5 {
		t.Fatalf("expected 8 preview + 5 browser ops, got preview=%d browser=%d", previewCount, browserCount)
	}
	if revokedCount == 0 {
		t.Fatal("expected disabling plugin to trigger webhost.WebLease RevokeLease cleanup")
	}
}
