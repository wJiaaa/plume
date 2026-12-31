// test_helpers_test.go 提供 pluginui 单元测试共用的假 WebView、假运行时夹具与手势令牌校验辅助。
package pluginui

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginui/htmlhost"
	"plume/internal/app/state/environment"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
)

type fakeWebView struct {
	mu          sync.Mutex
	pg          *mygo.Page
	testWV      *ui.TestWebView
	opts        mygo.WebViewOptions
	loadedURLs  []string
	evalScripts []string
	destroyed   atomic.Bool
}

func newFakeWebView(opts mygo.WebViewOptions) *fakeWebView {
	return &fakeWebView{pg: new(mygo.Page), opts: opts}
}

func (f *fakeWebView) WebView() *mygo.WebView { return nil }
func (f *fakeWebView) NativeWebView() ui.NativeWebView {
	if f == nil || f.testWV == nil {
		return nil
	}
	return f.testWV
}
func (f *fakeWebView) Page() *mygo.Page  { return f.pg }
func (f *fakeWebView) IsDestroyed() bool { return f.destroyed.Load() }
func (f *fakeWebView) Destroy()          { f.destroyed.Store(true) }

func (f *fakeWebView) LoadURL(rawURL string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loadedURLs = append(f.loadedURLs, rawURL)
	return nil
}

func (f *fakeWebView) Eval(js string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.evalScripts = append(f.evalScripts, js)
	return nil
}

type stagedFixture struct {
	dir    string
	gen    string
	assets []pluginapi.AssetDigest
}

type fakeRuntime struct {
	mu          sync.Mutex
	staged      map[string]stagedFixture
	mountCh     chan pluginapi.UIMountRequest
	mountFn     func(ctx context.Context, pluginID string, req pluginapi.UIMountRequest) (json.RawMessage, string, error)
	unmountFn   func(pluginID, instanceGeneration string, body pluginapi.UIUnmountBody) error
	activeGenFn func(pluginID string) (string, bool)
	instanceGen string
	unmounts    []pluginapi.UIUnmountBody
	unmountGens []string
	rpcs        []pluginapi.UIRPCRequest
	rpcGens     []string
	rpcSeqs     []uint64
	rpcFn       func(pluginID string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error)
	caps        []pluginapi.Capability
}

func newFakeRuntime() *fakeRuntime {
	return &fakeRuntime{
		staged:      map[string]stagedFixture{},
		mountCh:     make(chan pluginapi.UIMountRequest, 32),
		instanceGen: "inst-gen-1",
	}
}

func (r *fakeRuntime) StagedUIAssets(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f, ok := r.staged[pluginID]
	return f.dir, f.gen, append([]pluginapi.AssetDigest(nil), f.assets...), ok
}

func (r *fakeRuntime) MountUI(ctx context.Context, pluginID string, req pluginapi.UIMountRequest) (json.RawMessage, string, error) {
	select {
	case r.mountCh <- req:
	default:
	}
	r.mu.Lock()
	fn := r.mountFn
	gen := r.instanceGen
	r.mu.Unlock()
	if fn != nil {
		return fn(ctx, pluginID, req)
	}
	if gen == "" {
		gen = "inst-gen-1"
	}
	return json.RawMessage(`{"mounted":true}`), gen, nil
}

func (r *fakeRuntime) UnmountUI(_ context.Context, pluginID, instanceGeneration string, body pluginapi.UIUnmountBody) error {
	r.mu.Lock()
	r.unmounts = append(r.unmounts, body)
	r.unmountGens = append(r.unmountGens, instanceGeneration)
	fn := r.unmountFn
	r.mu.Unlock()
	if fn != nil {
		return fn(pluginID, instanceGeneration, body)
	}
	return nil
}

func (r *fakeRuntime) InstanceGeneration(pluginID string) (string, bool) {
	r.mu.Lock()
	fn := r.activeGenFn
	r.mu.Unlock()
	if fn != nil {
		return fn(pluginID)
	}
	return "", false
}

func (r *fakeRuntime) InvokeUIRPC(_ context.Context, pluginID, instanceGeneration string, mountSeq uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
	r.mu.Lock()
	r.rpcs = append(r.rpcs, req)
	r.rpcGens = append(r.rpcGens, instanceGeneration)
	r.rpcSeqs = append(r.rpcSeqs, mountSeq)
	fn := r.rpcFn
	r.mu.Unlock()
	if fn != nil {
		return fn(pluginID, req)
	}
	return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
}

func (r *fakeRuntime) InvokeCapability(_ context.Context, _ string, cap pluginapi.Capability, _, _ string, _ json.RawMessage) (json.RawMessage, error) {
	r.mu.Lock()
	r.caps = append(r.caps, cap)
	r.mu.Unlock()
	return json.RawMessage(`{"ok":true}`), nil
}

func newTestHarness(t *testing.T, extra ...func(*htmlhost.ManagerConfig)) (*htmlhost.Manager, *fakeRuntime, *[]*fakeWebView) {
	t.Helper()
	rt := newFakeRuntime()
	var created []*fakeWebView
	var mu sync.Mutex
	cfg := htmlhost.ManagerConfig{
		Runtime:     rt,
		SessionIDFn: func() string { return "sess-active" },
		WebViewFactory: func(_ *mygo.Window, opts mygo.WebViewOptions) (htmlhost.WebViewHandle, error) {
			if !opts.Page.Untrusted || opts.Page.Session == nil || opts.Page.DevTools != mygo.DevToolsDisabled {
				return nil, fmt.Errorf("isolation options violated: %+v", opts.Page)
			}
			fw := newFakeWebView(opts)
			mu.Lock()
			created = append(created, fw)
			mu.Unlock()
			return fw, nil
		},
	}
	for _, fn := range extra {
		fn(&cfg)
	}
	mgr := htmlhost.NewManager(cfg)
	t.Cleanup(mgr.Close)
	return mgr, rt, &created
}

func isHostGestureTokenHex(tok string) bool {
	if len(tok) != 32 {
		return false
	}
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func hasStatusOverlay(tt *ui.Tester) bool {
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleStatus {
			return true
		}
	}
	return false
}

func TestExternalUIAdapterZeroOutputAndDualLayerSlots(t *testing.T) {
	mgr, _, _ := newTestHarness(t)
	surfState := pluginsurface.NewState(nil)
	var slots []ExternalSlotEntry
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager: mgr, Surfaces: surfState, CatalogFn: func() []ExternalSlotEntry { return slots },
	})
	m := locales.Messages{}

	if len(adapter.RailPages(m)) != 0 || len(adapter.PanelSpecs(m)) != 0 ||
		len(adapter.EnvironmentSections(stateplugins.EnvironmentSectionReq{}, m)) != 0 ||
		len(adapter.SessionBadges(stateplugins.SidebarSessionReq{}, m)) != 0 ||
		len(adapter.SessionMenuItems(stateplugins.SidebarSessionReq{}, m)) != 0 ||
		adapter.MatchToolCard(stateplugins.ToolCardReq{ToolName: "x"}) {
		t.Fatal("adapter with no external slots must produce zero output")
	}

	slots = []ExternalSlotEntry{
		{PluginID: "com.demo.ext", DisplayName: "Demo", Generation: "g1", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPage, ID: "home", Title: "Home", Entry: "ui/index.html", Order: 10}},
		{PluginID: "com.demo.ext", DisplayName: "Demo", Generation: "g1", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "inspect", Title: "Inspect", Entry: "ui/panel.html", MultiInstance: true}},
		{PluginID: "com.demo.ext", DisplayName: "Demo", Generation: "g1", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotToolCard, ID: "jira", Title: "Jira", Entry: "ui/card.html", Tools: []string{"jira_issue"}}},
	}
	surfState.SetSurfaces([]pluginsurface.Surface{{
		Owner: "com.demo.ext", OwnerName: "Demo", Generation: "g1", Revision: 1,
		Document: uischema.Document{
			SchemaVersion: uischema.SchemaVersion, Slot: uischema.SlotEnvSection, ID: "status",
			Title: "Cluster", Position: uischema.EnvPositionTop, Nodes: []uischema.Node{{Kind: uischema.NodeText, Text: "healthy"}},
		},
	}})

	if pages := adapter.RailPages(m); len(pages) != 1 || pages[0].ID != "ext:com.demo.ext:home" {
		t.Fatalf("unexpected RailPages: %+v", pages)
	}
	if panels := adapter.PanelSpecs(m); len(panels) != 1 || !panels[0].Multiple || !htmlhost.IsValidSurfaceID(htmlhost.PanelSurfaceID(panels[0].Kind, 7, true)) {
		t.Fatalf("unexpected PanelSpecs or invalid surfaceId: %+v", panels)
	}
	if !adapter.MatchToolCard(stateplugins.ToolCardReq{ToolName: "jira_issue"}) {
		t.Fatal("expected MatchToolCard to match declared tool")
	}
	if secs := adapter.EnvironmentSections(stateplugins.EnvironmentSectionReq{}, m); len(secs) != 1 || secs[0].Place != environment.PlaceHead {
		t.Fatalf("unexpected EnvironmentSections: %+v", secs)
	}
}
