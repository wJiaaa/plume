// registry_test.go 验证内置插件注册校验、热启停生命周期、外部目录合并、事件广播、确定性排序与并发安全。
package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/environment"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type stubTool struct {
	name string
}

func (t stubTool) Definition() llm.ToolDefinition { return llm.ToolDefinition{Name: t.name} }
func (t stubTool) ReadOnly() bool                 { return true }
func (t stubTool) Execute(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	return agent.ToolOutput{Content: t.name}
}

type stubHostContext struct {
	pluginID string
	reg      *Registry
}

func (h stubHostContext) Context() context.Context                   { return context.Background() }
func (h stubHostContext) PluginID() string                           { return h.pluginID }
func (h stubHostContext) Prefs() PluginPrefStore                     { return nil }
func (h stubHostContext) DataDir() string                            { return "" }
func (h stubHostContext) IsPluginEnabled(id string) bool             { return h.reg.IsEnabled(id) }
func (h stubHostContext) OpenSession(_ string, _ OpenSessionOptions) {}
func (h stubHostContext) EmitEvent(ev SessionEvent)                  { h.reg.PublishEvent(ev) }
func (h stubHostContext) NotifyToast(_ string, _ bool)               {}
func (h stubHostContext) RequestRepaint()                            {}
func (h stubHostContext) RegisterAgentTool(_ agent.Tool)             {}
func (h stubHostContext) RegisterAgentHook(_ agent.Hook)             {}

type fullStubPlugin struct {
	manifest        BuiltinManifest
	priority        int
	activateErr     atomic.Pointer[error]
	activateCalls   atomic.Int32
	deactivateCalls atomic.Int32
	onActivate      func(ctx HostContext)

	mu            sync.Mutex
	events        []SessionEvent
	stageActive   bool
	activeSessID  string
	visibleSess   []string
	panelKind     string
	railPageID    string
	blockedSessID string
	tools         []agent.Tool
}

func (p *fullStubPlugin) Manifest() BuiltinManifest { return p.manifest }
func (p *fullStubPlugin) Priority() int             { return p.priority }

func (p *fullStubPlugin) Activate(ctx HostContext) error {
	p.activateCalls.Add(1)
	if p.onActivate != nil {
		p.onActivate(ctx)
	}
	if ep := p.activateErr.Load(); ep != nil && *ep != nil {
		return *ep
	}
	return nil
}

func (p *fullStubPlugin) Deactivate(_ context.Context) error {
	p.deactivateCalls.Add(1)
	return nil
}

func (p *fullStubPlugin) AgentTools() []agent.Tool { return p.tools }
func (p *fullStubPlugin) AgentHooks() []agent.Hook { return nil }
func (p *fullStubPlugin) AllowToolForSession(sessionID, _ string) bool {
	return p.blockedSessID == "" || sessionID != p.blockedSessID
}

func (p *fullStubPlugin) IsStageActive() bool         { return p.stageActive }
func (p *fullStubPlugin) ActiveSessionID() string     { return p.activeSessID }
func (p *fullStubPlugin) VisibleSessionIDs() []string { return slices.Clone(p.visibleSess) }
func (p *fullStubPlugin) BuildStageBody(_ *ui.Context, _ theme.Palette, _, _ float32, _ func(PaneRenderReq)) bool {
	return p.stageActive
}

func (p *fullStubPlugin) SessionBadges(_ SidebarSessionReq, _ theme.Palette, _ locales.Messages) []SidebarBadge {
	return []SidebarBadge{{Key: p.manifest.ID, Label: p.manifest.ID}}
}

func (p *fullStubPlugin) SessionMenuItems(_ SidebarSessionReq, _ locales.Messages) []SidebarMenuItem {
	return []SidebarMenuItem{{Key: p.manifest.ID, Placement: SidebarMenuOpenIn, Title: p.manifest.ID}}
}

func (p *fullStubPlugin) InterceptSessionClick(_ *ui.Context, _ string, _ ui.Modifiers) bool {
	return false
}

func (p *fullStubPlugin) MatchToolCard(req ToolCardReq) bool { return req.ToolName == p.manifest.ID }
func (p *fullStubPlugin) BuildToolCard(_ *ui.Context, _ theme.Palette, _ locales.Messages, _ ToolCardReq) {
}
func (p *fullStubPlugin) MatchDeliveryRow(req DeliveryRowReq) bool {
	return req.DeliveryKind == p.manifest.ID
}
func (p *fullStubPlugin) BuildDeliveryRow(_ *ui.Context, _ theme.Palette, _ locales.Messages, _ DeliveryRowReq) {
}

func (p *fullStubPlugin) PanelSpecs(_ locales.Messages) []PluginPanelSpec {
	if p.panelKind == "" {
		return nil
	}
	return []PluginPanelSpec{{Kind: p.panelKind, Title: p.manifest.ID, Order: p.priority}}
}
func (p *fullStubPlugin) BuildPanelBody(_ *ui.Context, _ theme.Palette, _ locales.Messages, _ PanelBodyReq) {
}
func (p *fullStubPlugin) CleanupPanelTab(_ int, _ string)                         {}
func (p *fullStubPlugin) PanelConsumesEscape(_ *ui.Context, _ int, _ string) bool { return false }

func (p *fullStubPlugin) CmdKEntries(_ string, _ locales.Messages) []PluginCmdKEntry {
	return []PluginCmdKEntry{{ID: p.manifest.ID, Title: p.manifest.ID}}
}
func (p *fullStubPlugin) SlashCommands(_ locales.Messages) []commands.Entry {
	return []commands.Entry{{Name: p.manifest.ID}}
}
func (p *fullStubPlugin) HandleGlobalShortcut(_ *ui.Context, _ string) bool { return false }

func (p *fullStubPlugin) MentionItems(_ MentionQuery, _ locales.Messages) []MentionItem {
	return []MentionItem{{ID: p.manifest.ID, InsertText: "@" + p.manifest.ID, Priority: p.priority}}
}
func (p *fullStubPlugin) SelectionActions(_ SelectionActionReq, _ locales.Messages) []SelectionActionItem {
	return []SelectionActionItem{{Key: p.manifest.ID, Label: p.manifest.ID}}
}
func (p *fullStubPlugin) QueueActions(_ QueueActionReq, _ locales.Messages) []QueueActionItem {
	return []QueueActionItem{{Key: p.manifest.ID, Label: p.manifest.ID}}
}
func (p *fullStubPlugin) BuildComposerAbove(_ *ui.Context, _ theme.Palette, _ locales.Messages, _ ComposerAboveReq) {
}
func (p *fullStubPlugin) EnvironmentSections(_ EnvironmentSectionReq, _ locales.Messages) []environment.SectionSnapshot {
	return []environment.SectionSnapshot{{ID: environment.SectionID(p.manifest.ID), Place: environment.PlaceBackground}}
}
func (p *fullStubPlugin) RailPages(_ locales.Messages) []RailPageSpec {
	if p.railPageID == "" {
		return nil
	}
	return []RailPageSpec{{ID: p.railPageID, Title: p.manifest.ID, Order: p.priority}}
}
func (p *fullStubPlugin) BuildRailPage(_ *ui.Context, _ theme.Palette, _ locales.Messages, _ string, _, _ float32) {
}
func (p *fullStubPlugin) NotificationItems(_ theme.Palette, _ locales.Messages) []NotificationItem {
	return []NotificationItem{{ID: p.manifest.ID, Title: p.manifest.ID, Priority: p.priority}}
}
func (p *fullStubPlugin) BuildSettingsBody(_ *ui.Context, _ theme.Palette, _ locales.Messages) {}

func (p *fullStubPlugin) OnSessionEvent(ev SessionEvent) {
	p.mu.Lock()
	p.events = append(p.events, ev)
	p.mu.Unlock()
}

func (p *fullStubPlugin) receivedEvents() []SessionEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.events)
}

func TestRegistryRegistrationValidation(t *testing.T) {
	reg := NewRegistry()

	if err := reg.Register(nil); !errors.Is(err, ErrNilPlugin) {
		t.Fatalf("nil plugin should fail with ErrNilPlugin, got %v", err)
	}
	for _, badID := range []string{"", "plume", "plume.", "external.foo", "plume.BadCase", "plume.a..b", "plume.foo bar"} {
		err := reg.Register(&fullStubPlugin{manifest: BuiltinManifest{ID: badID}})
		if !errors.Is(err, ErrInvalidPluginID) {
			t.Fatalf("id %q should fail with ErrInvalidPluginID, got %v", badID, err)
		}
	}

	okPlugin := &fullStubPlugin{manifest: BuiltinManifest{ID: "plume.split-view", DefaultEnabled: true, CanDisable: true}}
	if err := reg.Register(okPlugin); err != nil {
		t.Fatalf("valid plugin register failed: %v", err)
	}
	if err := reg.Register(okPlugin); !errors.Is(err, ErrDuplicatePlugin) {
		t.Fatalf("duplicate register should fail with ErrDuplicatePlugin, got %v", err)
	}
}

func TestRegistryLifecycleHotToggleAndCanDisable(t *testing.T) {
	reg := NewRegistry()
	factory := func(id string) HostContext { return stubHostContext{pluginID: id, reg: reg} }

	var reentrantEnabled bool
	pLocked := &fullStubPlugin{
		manifest: BuiltinManifest{ID: "plume.core-locked", DefaultEnabled: true, CanDisable: false},
	}
	pToggle := &fullStubPlugin{
		manifest: BuiltinManifest{ID: "plume.side-chat", DefaultEnabled: true, CanDisable: true},
		onActivate: func(ctx HostContext) {
			// 验证 Activate 内重入 IsPluginEnabled 不会触发死锁。
			reentrantEnabled = ctx.IsPluginEnabled("plume.core-locked")
		},
	}
	pOff := &fullStubPlugin{
		manifest: BuiltinManifest{ID: "plume.scheduled", DefaultEnabled: false, CanDisable: true},
	}

	for _, p := range []*fullStubPlugin{pLocked, pToggle, pOff} {
		if err := reg.Register(p); err != nil {
			t.Fatal(err)
		}
	}

	var changes []string
	var changeMu sync.Mutex
	reg.SetStateChangeHook(func(id string, enabled bool) {
		changeMu.Lock()
		state := "off"
		if enabled {
			state = "on"
		}
		changes = append(changes, id+":"+state)
		changeMu.Unlock()
	})

	if err := reg.ActivateAll(factory); err != nil {
		t.Fatalf("ActivateAll failed: %v", err)
	}
	if !reentrantEnabled {
		t.Fatal("expected reentrant IsPluginEnabled to return true during Activate")
	}
	if pLocked.activateCalls.Load() != 1 || pToggle.activateCalls.Load() != 1 || pOff.activateCalls.Load() != 0 {
		t.Fatalf("unexpected activate calls: locked=%d toggle=%d off=%d",
			pLocked.activateCalls.Load(), pToggle.activateCalls.Load(), pOff.activateCalls.Load())
	}

	// CanDisable=false 不可停用。
	if err := reg.SetEnabled("plume.core-locked", false, factory); !errors.Is(err, ErrCannotDisable) {
		t.Fatalf("expected ErrCannotDisable, got %v", err)
	}
	if !reg.IsEnabled("plume.core-locked") {
		t.Fatal("core-locked must remain enabled")
	}

	// 热停用 plume.side-chat。
	if err := reg.SetEnabled("plume.side-chat", false, factory); err != nil {
		t.Fatalf("disable side-chat failed: %v", err)
	}
	if reg.IsEnabled("plume.side-chat") || pToggle.deactivateCalls.Load() != 1 {
		t.Fatal("expected side-chat disabled and deactivated once")
	}

	// 热启用失败时置为 unavailable 并记录原因，恢复后重新启用成功。
	boom := errors.New("init failed")
	pOff.activateErr.Store(&boom)
	if err := reg.SetEnabled("plume.scheduled", true, factory); !errors.Is(err, boom) {
		t.Fatalf("expected init error, got %v", err)
	}
	if reg.IsEnabled("plume.scheduled") {
		t.Fatal("failed activation must leave plugin disabled")
	}
	cat := reg.Catalog(locales.Messages{})
	var foundScheduled PluginOverview
	for _, ov := range cat {
		if ov.ID == "plume.scheduled" {
			foundScheduled = ov
		}
	}
	if foundScheduled.Status != StatusUnavailable || foundScheduled.Reason != "init failed" {
		t.Fatalf("expected unavailable status with reason, got %+v", foundScheduled)
	}

	var nilErr error
	pOff.activateErr.Store(&nilErr)
	if err := reg.SetEnabled("plume.scheduled", true, factory); err != nil {
		t.Fatalf("re-enable scheduled failed: %v", err)
	}
	if !reg.IsEnabled("plume.scheduled") {
		t.Fatal("expected scheduled enabled after recovery")
	}

	if err := reg.ShutdownAll(context.Background()); err != nil {
		t.Fatalf("ShutdownAll failed: %v", err)
	}
	if pLocked.deactivateCalls.Load() != 1 || pOff.deactivateCalls.Load() != 1 {
		t.Fatalf("expected active plugins deactivated on ShutdownAll")
	}
}

func TestRegistryDeterministicOrderCatalogAndEvents(t *testing.T) {
	reg := NewRegistry()

	pZ := &fullStubPlugin{
		manifest: BuiltinManifest{
			ID: "plume.zeta", Version: "1.0.0", Category: CategoryWorkflow,
			Name: func(locales.Messages) string { return "Zeta" }, DefaultEnabled: true, CanDisable: true,
		},
		priority:     10,
		panelKind:    "zeta-panel",
		railPageID:   "zeta-page",
		stageActive:  true,
		activeSessID: "sess-z",
		visibleSess:  []string{"sess-z"},
		tools:        []agent.Tool{stubTool{name: "zeta_tool"}},
	}
	pB := &fullStubPlugin{
		manifest: BuiltinManifest{
			ID: "plume.beta", Version: "1.0.0", Category: CategoryCollaboration,
			Name: func(locales.Messages) string { return "Beta" }, DefaultEnabled: true, CanDisable: true,
		},
		priority:      5,
		panelKind:     "beta-panel",
		railPageID:    "beta-page",
		blockedSessID: "child-1",
		tools:         []agent.Tool{stubTool{name: "beta_tool"}},
	}
	pA := &fullStubPlugin{
		manifest: BuiltinManifest{
			ID: "plume.alpha", Version: "1.0.0", Category: CategoryWorkspace,
			Name: func(locales.Messages) string { return "Alpha" }, DefaultEnabled: true, CanDisable: true,
		},
		priority:     5,
		panelKind:    "alpha-panel",
		railPageID:   "alpha-page",
		stageActive:  true,
		activeSessID: "sess-a",
		visibleSess:  []string{"sess-a", "sess-b"},
	}

	// 故意乱序注册。
	for _, p := range []*fullStubPlugin{pZ, pB, pA} {
		if err := reg.Register(p); err != nil {
			t.Fatal(err)
		}
	}

	// 验证确定性排序：(5, plume.alpha) < (5, plume.beta) < (10, plume.zeta)。
	enabled := reg.EnabledPlugins()
	gotIDs := make([]string, len(enabled))
	for i, p := range enabled {
		gotIDs[i] = p.Manifest().ID
	}
	wantIDs := []string{"plume.alpha", "plume.beta", "plume.zeta"}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("EnabledPlugins order = %v, want %v", gotIDs, wantIDs)
	}

	// 验证外部目录合并、按 ID 排序与去重（不覆盖内置 ID）。
	reg.SetExternalProvider(func() []PluginOverview {
		return []PluginOverview{
			{ID: "ext.z", Name: "Ext Z", Status: StatusUnavailable, Reason: "isolation_unavailable", ToolCount: 2},
			{ID: "plume.alpha", Name: "Spoof", Status: StatusEnabled},
			{ID: "ext.a", Name: "Ext A", Status: StatusEnabled, ToolCount: 1},
		}
	})
	cat := reg.Catalog(locales.Messages{})
	var catIDs []string
	for _, c := range cat {
		catIDs = append(catIDs, c.ID)
	}
	wantCat := []string{"plume.alpha", "plume.beta", "plume.zeta", "ext.a", "ext.z"}
	if !slices.Equal(catIDs, wantCat) {
		t.Fatalf("Catalog IDs = %v, want %v", catIDs, wantCat)
	}
	if cat[3].Source != SourceExternal || cat[4].Source != SourceExternal {
		t.Fatalf("expected external source on merged entries: %+v", cat[3:])
	}

	// 验证各 Contributor 确定性派发。
	if got := reg.ActiveStageSessionID(); got != "sess-a" {
		t.Fatalf("ActiveStageSessionID = %q, want sess-a", got)
	}
	if vis := reg.VisibleStageSessionIDs(); !slices.Equal(vis, []string{"sess-a", "sess-b"}) {
		t.Fatalf("VisibleStageSessionIDs = %v", vis)
	}
	if badges := reg.SidebarBadges(SidebarSessionReq{SessionID: "s1"}, theme.Palette{}, locales.Messages{}); len(badges) != 3 || badges[0].Key != "plume.alpha" {
		t.Fatalf("unexpected badges: %+v", badges)
	}
	if menus := reg.SidebarMenuItems(SidebarSessionReq{SessionID: "s1"}, locales.Messages{}); len(menus) != 3 || menus[0].Key != "plume.alpha" {
		t.Fatalf("unexpected menus: %+v", menus)
	}
	if reg.FindToolCardContributor(ToolCardReq{ToolName: "plume.beta"}) == nil {
		t.Fatal("expected FindToolCardContributor match")
	}
	if reg.FindDeliveryRowContributor(DeliveryRowReq{DeliveryKind: "plume.zeta"}) == nil {
		t.Fatal("expected FindDeliveryRowContributor match")
	}
	if pc := reg.PanelTabContributorFor("beta-panel", locales.Messages{}); pc == nil {
		t.Fatal("expected PanelTabContributorFor match")
	}
	if len(reg.CmdKEntries("s1", locales.Messages{})) != 3 || len(reg.SlashCommands(locales.Messages{})) != 3 {
		t.Fatal("expected 3 CmdK and SlashCommand entries")
	}
	if len(reg.MentionItems(MentionQuery{Query: "a"}, locales.Messages{})) != 3 {
		t.Fatal("expected 3 MentionItems")
	}
	if len(reg.SelectionActions(SelectionActionReq{SelectedText: "hi"}, locales.Messages{})) != 3 {
		t.Fatal("expected 3 SelectionActions")
	}
	if len(reg.QueueActions(QueueActionReq{ItemID: "q1"}, locales.Messages{})) != 3 {
		t.Fatal("expected 3 QueueActions")
	}
	if len(reg.EnvironmentSections(EnvironmentSectionReq{SessionID: "s1"}, locales.Messages{})) != 3 {
		t.Fatal("expected 3 EnvironmentSections")
	}
	if reg.RailPageContributorFor("alpha-page", locales.Messages{}) == nil {
		t.Fatal("expected RailPageContributorFor match")
	}
	if len(reg.NotificationItems(theme.Palette{}, locales.Messages{})) != 3 {
		t.Fatal("expected 3 NotificationItems")
	}
	if reg.SettingsContributorFor("plume.alpha") == nil {
		t.Fatal("expected SettingsContributorFor match")
	}

	filter := reg.SessionToolFilter()
	if filter("child-1", stubTool{name: "beta_tool"}) {
		t.Fatal("expected SessionToolFilter to reject child-1")
	}
	if !filter("top-1", stubTool{name: "beta_tool"}) {
		t.Fatal("expected SessionToolFilter to allow top-1")
	}

	// 验证事件广播仅送达已启用订阅者，并同步送达通用订阅者与外部转发钩子。
	var subEvents []SessionEvent
	unsub := reg.Subscribe(func(ev SessionEvent) {
		subEvents = append(subEvents, ev)
	})
	var extEvents []SessionEvent
	reg.SetExternalEventHook(func(ev SessionEvent) {
		extEvents = append(extEvents, ev)
	})
	if err := reg.SetEnabled("plume.beta", false, nil); err != nil {
		t.Fatal(err)
	}
	reg.PublishEvent(SessionEvent{Kind: EventSessionOpened, SessionID: "s1"})
	if len(pA.receivedEvents()) != 1 || len(pZ.receivedEvents()) != 1 || len(pB.receivedEvents()) != 0 {
		t.Fatalf("unexpected event counts: a=%d b=%d z=%d", len(pA.receivedEvents()), len(pB.receivedEvents()), len(pZ.receivedEvents()))
	}
	if pA.receivedEvents()[0].Timestamp.IsZero() {
		t.Fatal("expected PublishEvent to populate Timestamp")
	}
	if len(subEvents) != 1 || subEvents[0].SessionID != "s1" || len(extEvents) != 1 || extEvents[0].Kind != EventSessionOpened {
		t.Fatalf("unexpected listener/external hook events: sub=%+v ext=%+v", subEvents, extEvents)
	}
	unsub()
	reg.SetExternalEventHook(nil)
	reg.PublishEvent(SessionEvent{Kind: EventSessionClosed, SessionID: "s1"})
	if len(subEvents) != 1 || len(extEvents) != 1 {
		t.Fatalf("unsubscribed listener or cleared external hook should not fire: sub=%d ext=%d", len(subEvents), len(extEvents))
	}
}

func TestRegistryConcurrentRaceSafety(t *testing.T) {
	reg := NewRegistry()
	factory := func(id string) HostContext { return stubHostContext{pluginID: id, reg: reg} }

	for _, id := range []string{"plume.one", "plume.two", "plume.three"} {
		if err := reg.Register(&fullStubPlugin{
			manifest: BuiltinManifest{ID: id, DefaultEnabled: true, CanDisable: true},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.ActivateAll(factory); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				_ = reg.SetEnabled("plume.two", (i+idx)%2 == 0, factory)
				_ = reg.IsEnabled("plume.two")
				_ = reg.EnabledPlugins()
				_ = reg.Catalog(locales.Messages{})
				reg.PublishEvent(SessionEvent{Kind: EventPaneFocusChanged, SessionID: "s1"})
				_ = reg.SidebarBadges(SidebarSessionReq{SessionID: "s1"}, theme.Palette{}, locales.Messages{})
			}
		}(g)
	}
	wg.Wait()
}
