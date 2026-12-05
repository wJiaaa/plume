// builtin_test.go 验证内置插件总装初始化、热启停双向同步 Agent 注册表与偏好持久化、外部目录合并及 Hook 异步转发与竞态安全。
package builtin

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	prefstore "plume/internal/infra/storage/prefs"
	pluginhost "plume/internal/plugin/host"
	pluginruntime "plume/internal/plugin/runtime"
)

type stubTool struct {
	name string
}

func (t stubTool) Definition() llm.ToolDefinition { return llm.ToolDefinition{Name: t.name} }
func (t stubTool) ReadOnly() bool                 { return true }
func (t stubTool) Execute(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	return agent.ToolOutput{Content: t.name}
}

type testBuiltinPlugin struct {
	manifest      stateplugins.BuiltinManifest
	priority      int
	tools         []agent.Tool
	hooks         []agent.Hook
	blockedSessID string
	onActivate    func(ctx stateplugins.HostContext)
	onDeactivate  func(id string)

	mu        sync.Mutex
	events    []stateplugins.SessionEvent
	activates atomic.Int32
}

func (p *testBuiltinPlugin) Manifest() stateplugins.BuiltinManifest { return p.manifest }
func (p *testBuiltinPlugin) Priority() int                          { return p.priority }

func (p *testBuiltinPlugin) Activate(ctx stateplugins.HostContext) error {
	p.activates.Add(1)
	if p.onActivate != nil {
		p.onActivate(ctx)
	}
	return nil
}

func (p *testBuiltinPlugin) Deactivate(_ context.Context) error {
	if p.onDeactivate != nil {
		p.onDeactivate(p.manifest.ID)
	}
	return nil
}

func (p *testBuiltinPlugin) AgentTools() []agent.Tool { return p.tools }
func (p *testBuiltinPlugin) AgentHooks() []agent.Hook { return p.hooks }
func (p *testBuiltinPlugin) AllowToolForSession(sessionID, _ string) bool {
	return p.blockedSessID == "" || sessionID != p.blockedSessID
}

func (p *testBuiltinPlugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	p.mu.Lock()
	p.events = append(p.events, ev)
	p.mu.Unlock()
}

type hookCaptureAdapter struct {
	ch chan pluginapi.HookEvent
}

func (a *hookCaptureAdapter) Invoke(_ context.Context, _ pluginapi.ToolCall) (pluginapi.ToolResult, error) {
	return pluginapi.ToolResult{}, nil
}
func (a *hookCaptureAdapter) OnHook(_ context.Context, ev pluginapi.HookEvent) error {
	select {
	case a.ch <- ev:
	default:
	}
	return nil
}
func (a *hookCaptureAdapter) OnAction(_ context.Context, _ uischema.ActionEvent) error { return nil }

func newTestApp(t *testing.T) (*state.App, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := session.Open(context.Background(), filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	reg := agent.NewRegistry()
	ag := agent.NewWithRegistry(store, reg)
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dir, Store: store})
	rt.Agent = ag
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })

	return &state.App{
		RT:      rt,
		DataDir: dir,
	}, dir
}

func writeSignedExternalManifest(t *testing.T, pluginsDir, id, displayName string, priv ed25519.PrivateKey) {
	t.Helper()
	target := pluginhost.CurrentPlatform()
	artPath := "bin/" + target + "/plugin"
	dir := filepath.Join(pluginsDir, id)
	fullArt := filepath.Join(dir, filepath.FromSlash(artPath))
	if err := os.MkdirAll(filepath.Dir(fullArt), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullArt, []byte("stub"), 0o700); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{
  "manifestVersion": 1,
  "id": "` + id + `",
  "version": "1.0.0",
  "displayName": "` + displayName + `",
  "api": {"major": 1, "minMinor": 0, "maxMinor": 0},
  "artifacts": {
    "` + target + `": {
      "path": "` + artPath + `",
      "sha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
    }
  },
  "tools": [
    {
      "name": "ext_ping",
      "title": "Ping",
      "description": "ping",
      "timeoutMs": 5000,
      "inputSchema": {"type": "object", "properties": {}, "required": [], "additionalProperties": false},
      "outputSchema": {"type": "object", "properties": {}, "required": [], "additionalProperties": false}
    }
  ],
  "hooks": [],
  "capabilities": []
}`)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if priv != nil {
		sig, err := pluginhost.SignManifest(raw, "k1", priv)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "manifest.sig"), sig, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInitHotToggleSyncsAgentPrefsAndShutdownOrder(t *testing.T) {
	a, dir := newTestApp(t)
	// 预先在偏好里停用 plume.second，验证 Init 加载偏好后不激活它且其工具在 agent.Registry 不可见。
	a.Prefs.SetPluginEnabled("plume.second", false)

	var openedSessions []string
	bh := &Host{OpenSession: func(id string) { openedSessions = append(openedSessions, id) }}

	var deactOrder []string
	var deactMu sync.Mutex
	recordDeact := func(id string) {
		deactMu.Lock()
		deactOrder = append(deactOrder, id)
		deactMu.Unlock()
	}

	var firstCtx stateplugins.HostContext
	pFirst := &testBuiltinPlugin{
		manifest: stateplugins.BuiltinManifest{
			ID:             "plume.first",
			Version:        "1.0.0",
			Name:           func(locales.Messages) string { return "First" },
			Category:       stateplugins.CategoryWorkspace,
			DefaultEnabled: true,
			CanDisable:     true,
		},
		priority:      1,
		tools:         []agent.Tool{stubTool{name: "first_tool"}},
		hooks:         []agent.Hook{{Name: "first_hook"}},
		blockedSessID: "child-blocked",
		onActivate: func(ctx stateplugins.HostContext) {
			firstCtx = ctx
			ctx.RegisterAgentHook(agent.Hook{Name: "first_hook"}) // 具名钩子去重
		},
		onDeactivate: recordDeact,
	}
	pSecond := &testBuiltinPlugin{
		manifest: stateplugins.BuiltinManifest{
			ID:             "plume.second",
			Version:        "1.0.0",
			Name:           func(locales.Messages) string { return "Second" },
			Category:       stateplugins.CategoryWorkflow,
			DefaultEnabled: true,
			CanDisable:     true,
		},
		priority:     2,
		tools:        []agent.Tool{stubTool{name: "second_tool"}},
		onDeactivate: recordDeact,
	}

	if err := InitWithPlugins(a, nil, bh, pSecond, pFirst); err != nil {
		t.Fatalf("InitWithPlugins failed: %v", err)
	}

	reg := a.RT.Plugins
	agentReg := a.RT.Agent.Registry()
	if !reg.IsEnabled("plume.first") || reg.IsEnabled("plume.second") {
		t.Fatalf("unexpected initial states: first=%v second=%v", reg.IsEnabled("plume.first"), reg.IsEnabled("plume.second"))
	}
	if !agentReg.IsPluginEnabled("plume.first") || agentReg.IsPluginEnabled("plume.second") {
		t.Fatalf("agent.Registry initial states mismatch: first=%v second=%v",
			agentReg.IsPluginEnabled("plume.first"), agentReg.IsPluginEnabled("plume.second"))
	}
	if _, ok := agentReg.LookupFor("top-1", "first_tool", reg.SessionToolFilter()); !ok {
		t.Fatal("expected first_tool visible for top-1")
	}
	if _, ok := agentReg.LookupFor("child-blocked", "first_tool", reg.SessionToolFilter()); ok {
		t.Fatal("expected first_tool filtered out for child-blocked")
	}
	if _, ok := agentReg.LookupFor("top-1", "second_tool", reg.SessionToolFilter()); ok {
		t.Fatal("expected disabled second_tool hidden initially")
	}

	// 验证 HostContext 能力：DataDir、Prefs Save/Load、Toast、OpenSession、Subscribe。
	hc, ok := firstCtx.(*HostContext)
	if !ok || hc.DataDir() != dir || hc.Store() != a.RT.Store || hc.AgentRegistry() != agentReg {
		t.Fatalf("HostContext metadata mismatch: hc=%+v", hc)
	}
	type cfg struct {
		Ratio float64 `json:"ratio"`
	}
	if err := hc.Prefs().Save(cfg{Ratio: 0.65}); err != nil {
		t.Fatalf("Prefs.Save failed: %v", err)
	}
	var loaded cfg
	if err := hc.Prefs().Load(&loaded); err != nil || loaded.Ratio != 0.65 {
		t.Fatalf("Prefs.Load mismatch: loaded=%+v err=%v", loaded, err)
	}
	hc.NotifyToast("hello plugin", false)
	if len(a.PendingToasts) != 1 || a.PendingToasts[0].Title != "hello plugin" {
		t.Fatalf("expected toast queued, got %+v", a.PendingToasts)
	}
	hc.OpenSession("sess-open-1", stateplugins.OpenSessionOptions{})
	if !slices.Equal(openedSessions, []string{"sess-open-1"}) {
		t.Fatalf("expected OpenSession dispatched, got %v", openedSessions)
	}

	// 热停用 plume.first 并热启用 plume.second，校验 agent.Registry 与 Prefs 同步落盘。
	if err := SetPluginEnabled(a, bh, "plume.first", false); err != nil {
		t.Fatalf("disable first failed: %v", err)
	}
	if agentReg.IsPluginEnabled("plume.first") || a.Prefs.PluginEnabled("plume.first", true) {
		t.Fatal("disabling first must update agent.Registry and Prefs")
	}
	if err := a.AgentRuntime.PluginToggleFn("plume.second", true); err != nil {
		t.Fatalf("enable second via PluginToggleFn failed: %v", err)
	}
	if !agentReg.IsPluginEnabled("plume.second") || !a.Prefs.PluginEnabled("plume.second", false) {
		t.Fatal("enabling second must update agent.Registry and Prefs")
	}
	if _, ok := agentReg.LookupFor("top-1", "second_tool", reg.SessionToolFilter()); !ok {
		t.Fatal("second_tool should become visible immediately after hot enable")
	}
	if err := SetPluginEnabled(a, bh, "plume.first", true); err != nil {
		t.Fatalf("re-enable first failed: %v", err)
	}

	// 验证落盘到 preferences.json。
	a.RT.PrefsWriter.Close()
	rawPrefs, err := os.ReadFile(prefstore.Path(dir))
	if err != nil {
		t.Fatalf("read persisted preferences failed: %v", err)
	}
	if !strings.Contains(string(rawPrefs), `"plume.second"`) || !strings.Contains(string(rawPrefs), `"ratio": 0.65`) {
		t.Fatalf("persisted preferences missing expected plugin fields: %s", string(rawPrefs))
	}

	// 验证 Shutdown 按注册逆序停用（plume.second 在 plume.first 之前）。
	deactOrder = nil
	if err := Shutdown(context.Background(), a); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}
	if !slices.Equal(deactOrder, []string{"plume.second", "plume.first"}) {
		t.Fatalf("expected reverse shutdown order [plume.second plume.first], got %v", deactOrder)
	}
}

func TestAttachExternalRuntimeMergesCatalogAndForwardsHooks(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a, dir := newTestApp(t)
	writeSignedExternalManifest(t, filepath.Join(dir, "plugins"), "vendor.signed", "Signed Ext", priv)

	rt := pluginruntime.NewWithConfig(pluginhost.Config{
		DataDir:  dir,
		Launcher: pluginhost.DenySandboxLauncher{},
		TrustPolicy: pluginhost.TrustPolicy{
			Keys: []pluginhost.TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"vendor."}}},
		},
	}, nil)
	defer rt.Close(context.Background())

	adapter := &hookCaptureAdapter{ch: make(chan pluginapi.HookEvent, 8)}
	if err := rt.Host().RegisterBuiltin(pluginapi.Manifest{
		ManifestVersion: 1,
		ID:              "plume.hook-sink",
		Version:         "1.0.0",
		DisplayName:     "Hook Sink",
		API:             pluginapi.V1Range,
		Hooks:           []pluginapi.Hook{pluginapi.HookSessionOpened, pluginapi.HookSessionClosed, pluginapi.HookTurnFinished},
	}, adapter); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Host().Refresh(context.Background()); err != nil {
		t.Fatalf("external refresh failed: %v", err)
	}

	pBuiltin := &testBuiltinPlugin{
		manifest: stateplugins.BuiltinManifest{
			ID:             "plume.builtin-demo",
			Version:        "1.0.0",
			Name:           func(locales.Messages) string { return "Builtin Demo" },
			Category:       stateplugins.CategoryWorkspace,
			DefaultEnabled: true,
			CanDisable:     true,
		},
	}
	if err := InitWithPlugins(a, rt, nil, pBuiltin); err != nil {
		t.Fatalf("InitWithPlugins failed: %v", err)
	}
	defer Shutdown(context.Background(), a)

	// 1. 验证 Catalog 合并内置与外部条目，且外部条目带 unavailable + isolation_unavailable。
	cat := a.RT.Plugins.Catalog(locales.In("zh-Hans"))
	if len(cat) != 2 {
		t.Fatalf("expected 2 merged catalog entries (1 builtin + 1 external), got %+v", cat)
	}
	if cat[0].Source != stateplugins.SourceBuiltin || cat[0].ID != "plume.builtin-demo" {
		t.Fatalf("unexpected builtin entry: %+v", cat[0])
	}
	if cat[1].Source != stateplugins.SourceExternal || cat[1].ID != "vendor.signed" ||
		cat[1].Status != stateplugins.StatusUnavailable || !strings.Contains(cat[1].Reason, "isolation_unavailable") {
		t.Fatalf("unexpected external entry: %+v", cat[1])
	}

	// 2. 验证 PublishEvent 将 session.opened / session.closed / turn.finished 转发至 pluginruntime.Runtime。
	PublishEvent(a, stateplugins.SessionEvent{Kind: stateplugins.EventPaneFocusChanged, SessionID: "s-ignore"})
	PublishEvent(a, stateplugins.SessionEvent{
		Kind:      stateplugins.EventSessionOpened,
		SessionID: "s-1",
		Metadata:  map[string]string{"eventId": "ev-1"},
	})
	PublishEvent(a, stateplugins.SessionEvent{
		Kind:      stateplugins.EventSessionClosed,
		SessionID: "s-1",
		Metadata:  map[string]string{"eventId": "ev-2"},
	})
	PublishEvent(a, stateplugins.SessionEvent{
		Kind:      stateplugins.EventTurnFinished,
		SessionID: "s-1",
		TurnID:    "t-9",
		Outcome:   "cancelled",
		Metadata:  map[string]string{"eventId": "ev-3"},
	})

	waitHook := func() pluginapi.HookEvent {
		t.Helper()
		select {
		case ev := <-adapter.ch:
			return ev
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for forwarded external hook")
			return pluginapi.HookEvent{}
		}
	}

	ev1 := waitHook()
	ev2 := waitHook()
	ev3 := waitHook()
	if ev1.Name != pluginapi.HookSessionOpened || ev1.SessionRef != "s-1" || ev1.EventID != "ev-1" {
		t.Fatalf("unexpected opened hook: %+v", ev1)
	}
	if ev2.Name != pluginapi.HookSessionClosed || ev2.SessionRef != "s-1" || ev2.EventID != "ev-2" {
		t.Fatalf("unexpected closed hook: %+v", ev2)
	}
	if ev3.Name != pluginapi.HookTurnFinished || ev3.SessionRef != "s-1" || ev3.TurnRef != "t-9" || ev3.Outcome != pluginapi.OutcomeCancelled {
		t.Fatalf("unexpected turn finished hook: %+v", ev3)
	}
}

func TestBuiltinConcurrentRaceSafety(t *testing.T) {
	a, _ := newTestApp(t)
	rt := pluginruntime.New(t.TempDir(), nil)
	defer rt.Close(context.Background())

	p := &testBuiltinPlugin{
		manifest: stateplugins.BuiltinManifest{
			ID:             "plume.race-target",
			Version:        "1.0.0",
			Name:           func(locales.Messages) string { return "Race Target" },
			DefaultEnabled: true,
			CanDisable:     true,
		},
		tools: []agent.Tool{stubTool{name: "race_tool"}},
	}
	if err := InitWithPlugins(a, rt, nil, p); err != nil {
		t.Fatal(err)
	}
	defer Shutdown(context.Background(), a)

	hc := NewHostContext(a, nil, a.RT.Plugins, p.manifest.ID)
	// 主线程串行改写插件启停与偏好，同时后台多协程并发读取 Catalog / 订阅 / 广播事件，验证零锁无竞态。
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				_ = a.RT.Plugins.Catalog(locales.Messages{})
				unsub := hc.Subscribe(func(stateplugins.SessionEvent) {})
				PublishTurnStarted(a.RT, "sess-race", "", "")
				unsub()
			}
		}()
	}
	for i := 0; i < 30; i++ {
		_ = SetPluginEnabled(a, nil, p.manifest.ID, i%2 == 0)
		_ = hc.Prefs().Save(map[string]int{"n": i})
		var dst map[string]int
		_ = hc.Prefs().Load(&dst)
	}
	wg.Wait()
}

func TestInitRegistersDefaultSplitViewPlugin(t *testing.T) {
	a, _ := newTestApp(t)
	if err := Init(a, nil, nil); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	defer Shutdown(context.Background(), a)

	reg := a.RT.Plugins
	if reg == nil {
		t.Fatal("expected plugin registry initialized")
	}
	if !reg.IsEnabled("plume.split-view") {
		t.Fatal("expected plume.split-view registered and enabled by default")
	}
	if reg.SettingsContributorFor("plume.split-view") != nil {
		t.Fatal("plume.split-view must not expose a SettingsContributor card (aligned with Electron)")
	}
	if len(reg.StageLayoutContributors()) == 0 || len(reg.SidebarContributors()) == 0 {
		t.Fatal("expected plume.split-view stage/sidebar contributors enabled")
	}

	// 热停用后应立即注销并可重新启用。
	if err := SetPluginEnabled(a, nil, "plume.split-view", false); err != nil {
		t.Fatalf("disable plume.split-view failed: %v", err)
	}
	if reg.IsEnabled("plume.split-view") || len(reg.StageLayoutContributors()) != 0 {
		t.Fatal("expected plume.split-view contributors removed after hot disable")
	}
	if err := SetPluginEnabled(a, nil, "plume.split-view", true); err != nil {
		t.Fatalf("re-enable plume.split-view failed: %v", err)
	}
	if !reg.IsEnabled("plume.split-view") {
		t.Fatal("expected plume.split-view enabled after re-enable")
	}

	// 验证默认注册的全部 17 个进程内原生内置插件均已激活就绪。
	wantIDs := []string{
		"plume.split-view",
		"plume.subagents",
		"plume.side-chat",
		"plume.spawn-session",
		"plume.sessions",
		"plume.review",
		"plume.scheduled",
		"plume.worktree",
		"plume.pull-requests",
		"plume.native-ui",
		"plume.ssh",
		"plume.usage",
		"plume.browser",
		"plume.preview",
		"plume.daily-quote",
		"plume.image",
		"plume.screenshot",
	}
	noSettingsIDs := map[string]bool{
		"plume.split-view":  true,
		"plume.preview":     true,
		"plume.daily-quote": true,
		"plume.image":       true,
	}
	if got := len(reg.Catalog(locales.In("zh-Hans"))); got != len(wantIDs) {
		t.Fatalf("expected %d default builtin plugins in catalog, got %d", len(wantIDs), got)
	}
	for _, id := range wantIDs {
		if !reg.IsEnabled(id) {
			t.Fatalf("expected default builtin plugin %q enabled after Init", id)
		}
		if !noSettingsIDs[id] && reg.SettingsContributorFor(id) == nil {
			t.Fatalf("expected default builtin plugin %q to implement SettingsContributor", id)
		}
	}
	// plume.browser 不可停用（CanDisable: false）。
	if err := SetPluginEnabled(a, nil, "plume.browser", false); err == nil {
		t.Fatal("expected plume.browser to reject disabling (CanDisable=false)")
	}
	// plume.preview 可热停用并重新启用。
	if err := SetPluginEnabled(a, nil, "plume.preview", false); err != nil {
		t.Fatalf("disable plume.preview failed: %v", err)
	}
	if reg.IsEnabled("plume.preview") {
		t.Fatal("expected plume.preview disabled")
	}
	if err := SetPluginEnabled(a, nil, "plume.preview", true); err != nil {
		t.Fatalf("re-enable plume.preview failed: %v", err)
	}
	if _, ok := reg.Plugin("plume.worktree"); !ok || !reg.IsEnabled("plume.worktree") {
		t.Fatal("expected plume.worktree registered and enabled after Init")
	}
	if _, _, _, ok := SessionWorktreeMark(a, "nonexistent"); ok {
		t.Fatal("expected SessionWorktreeMark false for nonexistent session")
	}
	if cwd, err := PrepareSessionWorktreeBeforeSend(a, "", "", ""); err != nil || cwd != "" {
		t.Fatalf("expected empty PrepareSessionWorktreeBeforeSend no-op, got cwd=%q err=%v", cwd, err)
	}
	if len(reg.RailPageContributors()) != 4 {
		t.Fatalf("expected 4 RailPageContributors (plume.scheduled + plume.pull-requests + plume.ssh + plume.image), got %d", len(reg.RailPageContributors()))
	}
	if reg.ActiveWelcomeLineContributor() == nil {
		t.Fatal("expected ActiveWelcomeLineContributor (plume.daily-quote) enabled after Init")
	}
}

func TestDefaultBuiltinPluginsPreserveNilHostCallbacks(t *testing.T) {
	a, _ := newTestApp(t)
	a.CurrentID = "top-1"
	a.Sessions = []session.Summary{{ID: "top-1", CWD: a.DataDir}}
	a.Views = map[string]*state.SessionView{"top-1": {Id: "top-1"}}

	var submitted []string
	bh := &Host{
		SubmitComposer: func(raw string, _ bool, _ func(string)) {
			submitted = append(submitted, raw)
		},
	}
	if err := Init(a, nil, bh); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	t.Cleanup(func() { _ = Shutdown(context.Background(), a) })

	if !a.RT.Plugins.ExecuteSlashCommand("top-1", "review", "") {
		t.Fatal("expected /review slash command consumed")
	}
	if len(submitted) != 1 || !strings.Contains(submitted[0], "review") {
		t.Fatalf("SendMessageToViewWithDelivery 为 nil 时，/review 应回退调用 SubmitComposer，got=%v", submitted)
	}
}
