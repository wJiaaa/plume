// light_slots_coexistence_test.go 验证 4 个保留轻槽位（mentions / session_mark / quote_action / link_opener）
// 的原生项与外部项共存顺序、溢出裁剪及卸载重挂行为，以及非 Bots 外部插件独立页的通用 session:// 深链路由。
package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/chat/composer/mentions"
	"plume/internal/app/shell/pluginops/actions"
	"plume/internal/app/shell/pluginui"
	"plume/internal/app/shell/pluginui/htmlhost"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/engines/pluginsurface"
)

func TestMentionsCoexistenceOrderOverflowAndRemount(t *testing.T) {
	var mu sync.Mutex
	extEnabled := true

	alphaItems := make([]stateplugins.MentionItem, 30)
	for i := range alphaItems {
		alphaItems[i] = stateplugins.MentionItem{
			ID:         fmt.Sprintf("alpha-%02d", i),
			Title:      fmt.Sprintf("alpha-item-%02d", i),
			InsertText: fmt.Sprintf("@alpha-%02d", i),
		}
	}
	betaItems := []stateplugins.MentionItem{
		{ID: "beta-1", Title: "beta-one", InsertText: "@beta-1"},
		{ID: "beta-2", Title: "beta-two", InsertText: "@beta-2"},
	}
	extProviders := []mentions.ExternalProvider{
		{
			PluginID: "com.acme.alpha", Title: "Alpha", Order: 10,
			Query: func(_ context.Context, _ mentions.Query) ([]stateplugins.MentionItem, error) {
				return slices.Clone(alphaItems), nil
			},
		},
		{
			PluginID: "com.acme.beta", Title: "Beta", Order: 20,
			Query: func(_ context.Context, _ mentions.Query) ([]stateplugins.MentionItem, error) {
				return slices.Clone(betaItems), nil
			},
		},
	}

	updateCh := make(chan struct{}, 4)
	agg := mentions.NewAggregator(mentions.Config{
		Debounce: time.Millisecond,
		Now:      time.Now,
		Spawn:    func(fn func()) { go fn() },
		Dispatch: func(fn func()) { fn() },
		OnUpdate: func() {
			select {
			case updateCh <- struct{}{}:
			default:
			}
		},
		NativeRoles: func(string) []subagent.RoleSpec {
			return []subagent.RoleSpec{{Name: "explore", Description: "Explore code"}}
		},
		Files: func(string, string) []mentions.FileCandidate {
			return []mentions.FileCandidate{{Rel: "README.md", Abs: "/ws/README.md"}}
		},
		Providers: func() []mentions.ExternalProvider {
			mu.Lock()
			defer mu.Unlock()
			if !extEnabled {
				return nil
			}
			return slices.Clone(extProviders)
		},
	})
	defer agg.Close()

	m := locales.In("zh-Hans")
	req := mentions.Query{SessionID: "s1", CWD: "/ws"}

	// 1. 首次查询先触发异步外部加载，待回填后二次查询拿到完整共存分节。
	_ = agg.Query(req, m)
	select {
	case <-updateCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for external mentions fill")
	}
	res := agg.Query(req, m)
	if len(res.Sections) != 4 {
		t.Fatalf("expected 4 sections (native roles, files, alpha, beta), got %d (%+v)", len(res.Sections), res.Sections)
	}
	if res.Sections[0].Kind != mentions.SectionSubagents ||
		res.Sections[1].Kind != mentions.SectionFiles ||
		res.Sections[2].PluginID != "com.acme.alpha" ||
		res.Sections[3].PluginID != "com.acme.beta" {
		t.Fatalf("unexpected section order: %+v", res.Sections)
	}
	if len(res.Sections[2].Items) != 25 {
		t.Fatalf("external section overflow must clip to 25 items, got %d", len(res.Sections[2].Items))
	}
	if len(res.Sections[3].Items) != 2 {
		t.Fatalf("beta section count = %d, want 2", len(res.Sections[3].Items))
	}

	// 2. 卸载/停用外部插件并 Invalidate：外部节立即消失，原生角色与工作区文件毫发无损。
	mu.Lock()
	extEnabled = false
	mu.Unlock()
	agg.Invalidate()
	afterDisable := agg.Query(req, m)
	if len(afterDisable.Sections) != 2 ||
		afterDisable.Sections[0].Kind != mentions.SectionSubagents ||
		afterDisable.Sections[1].Kind != mentions.SectionFiles {
		t.Fatalf("disabling external mentions must preserve native sections only, got %+v", afterDisable.Sections)
	}

	// 3. 重新挂载外部插件并 Invalidate：恢复原生在前、外部在后顺序。
	mu.Lock()
	extEnabled = true
	mu.Unlock()
	agg.Invalidate()
	_ = agg.Query(req, m)
	select {
	case <-updateCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for remounted external mentions fill")
	}
	afterRemount := agg.Query(req, m)
	if len(afterRemount.Sections) != 4 || afterRemount.Sections[0].Kind != mentions.SectionSubagents || afterRemount.Sections[2].PluginID != "com.acme.alpha" {
		t.Fatalf("remounting external mentions did not restore order, got %+v", afterRemount.Sections)
	}
}

func TestSessionMarkCoexistenceOrderOverflowAndRemount(t *testing.T) {
	h := newHarness(t)
	h.app.extUI = pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{
		Surfaces: h.app.PluginSurfaces,
	})
	h.settle()

	sess, err := h.app.RT.Data.Store.CreateWithOptions(context.Background(), session.CreateOptions{
		Title: "Mark Coexistence Session",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	h.app.InsertSessionSummary(sess, len(h.app.Sessions))
	h.app.SessionList.Activity[sess.ID] = statenav.ActivityDone
	h.app.SidebarSignals().BumpSessions()

	// 注入 2 个针对同一会话的 row: 外部 session_mark（验证单行额外槽位溢出裁剪为 1 个）+ 1 个非 row: 侧栏角标。
	extMarks := []pluginsurface.Surface{
		{
			Owner: "com.acme.first", OwnerName: "First", Generation: "g1", SurfaceID: "mark-row-1", Revision: 1,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				Slot:          uischema.SlotSessionMark,
				ID:            "row:" + sess.ID,
				Priority:      10,
				SessionMark:   &uischema.SessionMarkSpec{Tone: uischema.ToneInfo, PillText: "EXT-A", PillIcon: "sparkles"},
			},
		},
		{
			Owner: "com.acme.second", OwnerName: "Second", Generation: "g1", SurfaceID: "mark-row-2", Revision: 1,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				Slot:          uischema.SlotSessionMark,
				ID:            "row:" + sess.ID,
				Priority:      20,
				SessionMark:   &uischema.SessionMarkSpec{Tone: uischema.ToneWarning, PillText: "EXT-B", PillIcon: "bell"},
			},
		},
		{
			Owner: "com.acme.badge", OwnerName: "Badge", Generation: "g1", SurfaceID: "mark-badge", Revision: 1,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				Slot:          uischema.SlotSessionMark,
				ID:            "global-badge",
				SessionMark:   &uischema.SessionMarkSpec{Tone: uischema.ToneSuccess, PillText: "SYNC", PillIcon: "check"},
			},
		},
	}
	h.app.PluginSurfaces.SetSurfaces(extMarks)
	h.app.PluginsSignals().BumpSessionMark()
	h.settle()

	// 1. row: 外部标记仅裁剪选取优先级最高 1 条，且不重复出现在 SessionBadges 中。
	dec, ok := h.app.PluginSurfaces.SessionRowDecoration(sess.ID)
	if !ok || dec.PillText != "EXT-A" {
		t.Fatalf("expected highest-priority external row mark EXT-A, ok=%v dec=%+v", ok, dec)
	}
	badges := h.app.extUI.SessionBadges(stateplugins.SidebarSessionReq{SessionID: sess.ID}, locales.In("zh-Hans"))
	if len(badges) != 1 || badges[0].Label != "SYNC" {
		t.Fatalf("expected 1 non-row external badge SYNC without row: duplication, got %+v", badges)
	}
	if !h.tester.HasText("EXT-A") || h.tester.HasText("EXT-B") {
		t.Fatalf("sidebar row must show primary EXT-A and clip overflow EXT-B, texts=%q", h.tester.Texts())
	}

	// 2. 卸载外部 session_mark 后外部文案立即消失，会话行本身仍完整保留。
	h.app.PluginSurfaces.SetSurfaces(nil)
	h.app.PluginsSignals().BumpSessionMark()
	h.settle()
	if h.tester.HasText("EXT-A") || !h.tester.HasText("Mark Coexistence Session") {
		t.Fatalf("unmounting session_mark must remove external mark while preserving native row, texts=%q", h.tester.Texts())
	}

	// 3. 重新挂载外部 session_mark 恢复渲染。
	h.app.PluginSurfaces.SetSurfaces(extMarks)
	h.app.PluginsSignals().BumpSessionMark()
	h.settle()
	if !h.tester.HasText("EXT-A") || !h.tester.HasText("SYNC") {
		t.Fatalf("remounting session_mark must restore external mark and badge, texts=%q", h.tester.Texts())
	}
}

func TestQuoteActionCoexistenceOrderAndRemount(t *testing.T) {
	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{})
	defer mgr.Close()

	var catalog []pluginui.ExternalSlotEntry
	adapter := pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{
		Manager:   mgr,
		CatalogFn: func() []pluginui.ExternalSlotEntry { return slices.Clone(catalog) },
	})

	// 1. 注册 4 个外部 quote_action（乱序 Order），确认预编译索引严格按 Order 排序。
	catalog = []pluginui.ExternalSlotEntry{
		{PluginID: "com.acme.q4", Origin: "marketplace", DisplayName: "Q4", Generation: "g1", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotQuoteAction, ID: "q4", Title: "Ext-4", Order: 40}},
		{PluginID: "com.acme.q1", Origin: "marketplace", DisplayName: "Q1", Generation: "g1", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotQuoteAction, ID: "q1", Title: "Ext-1", Order: 5}},
		{PluginID: "com.acme.q3", Origin: "marketplace", DisplayName: "Q3", Generation: "g1", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotQuoteAction, ID: "q3", Title: "Ext-3", Order: 20}},
		{PluginID: "com.acme.q2", Origin: "marketplace", DisplayName: "Q2", Generation: "g1", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotQuoteAction, ID: "q2", Title: "Ext-2", Order: 10}},
	}
	adapter.InvalidateCatalogCache()

	got := adapter.SelectionActions(stateplugins.SelectionActionReq{SessionID: "s1", SelectedText: "hello"})
	wantLabels := []string{"Ext-1", "Ext-2", "Ext-3", "Ext-4"}
	if len(got) != len(wantLabels) {
		t.Fatalf("SelectionActions len = %d, want %d", len(got), len(wantLabels))
	}
	for i, w := range wantLabels {
		if got[i].Label != w {
			t.Fatalf("SelectionActions[%d] = %q, want %q", i, got[i].Label, w)
		}
	}

	// 2. 卸载外部插件后立即归零；重挂后恢复排序返回。
	catalog = nil
	adapter.InvalidateCatalogCache()
	if got := adapter.SelectionActions(stateplugins.SelectionActionReq{SessionID: "s1", SelectedText: "hello"}); len(got) != 0 {
		t.Fatalf("unmounting quote_action must clear external actions, got %+v", got)
	}

	catalog = []pluginui.ExternalSlotEntry{
		{PluginID: "com.acme.q1", Origin: "marketplace", DisplayName: "Q1", Generation: "g1", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotQuoteAction, ID: "q1", Title: "Ext-1", Order: 5}},
	}
	adapter.InvalidateCatalogCache()
	if got := adapter.SelectionActions(stateplugins.SelectionActionReq{SessionID: "s1", SelectedText: "hello"}); len(got) != 1 || got[0].Label != "Ext-1" {
		t.Fatalf("remounting quote_action must restore external action, got %+v", got)
	}
}

func TestLinkOpenerCoexistencePriorityFallbackAndRemount(t *testing.T) {
	ctx := context.Background()
	rt := pluginruntime.New(t.TempDir(), nil)
	defer func() { _ = rt.Close(context.Background()) }()

	var callsMu sync.Mutex
	var callOrder []string
	registerLinkPlugin := func(id string, order int, handle bool) {
		m := pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              id,
			Version:         "1.0.0",
			DisplayName:     id,
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			UISlots:         []pluginapi.UISlotDecl{{Kind: pluginapi.UISlotLinkOpener, ID: "open", Title: "Open", Order: order}},
		}
		if err := rt.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
			Manifest: m,
			RunStream: func(runCtx context.Context, in io.Reader, out io.Writer) error {
				srv := pluginsdk.New(pluginapi.Identity{ID: m.ID, Version: m.Version})
				_ = srv.OnUIRPC(func(_ context.Context, req pluginapi.UIRPCRequest, _ *pluginsdk.Host) (pluginapi.UIRPCResponse, error) {
					callsMu.Lock()
					callOrder = append(callOrder, id)
					callsMu.Unlock()
					raw, _ := json.Marshal(map[string]any{"handled": handle})
					return pluginapi.UIRPCResponse{Result: raw}, nil
				})
				return srv.RunStream(runCtx, in, out)
			},
		}); err != nil {
			t.Fatalf("RegisterTestInProcessPlugin(%s): %v", id, err)
		}
	}

	registerLinkPlugin("com.acme.link-first", 5, false)
	registerLinkPlugin("com.acme.link-second", 10, true)

	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{Runtime: rt})
	defer mgr.Close()
	adapter := pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{
		Manager: mgr,
		CatalogFn: func() []pluginui.ExternalSlotEntry {
			var out []pluginui.ExternalSlotEntry
			for _, e := range rt.CatalogSnapshot() {
				if e.Status != "enabled" {
					continue
				}
				for _, sl := range e.UISlots {
					out = append(out, pluginui.ExternalSlotEntry{
						PluginID: e.ID, Origin: e.Origin, DisplayName: e.Name, Generation: e.Generation, Slot: sl,
					})
				}
			}
			return out
		},
	})

	nativeOpened := 0
	externalOpened := 0
	actHost := actions.New(actions.Deps{
		PluginRT:    func() *pluginruntime.Runtime { return rt },
		PluginUIMgr: func() *htmlhost.Manager { return mgr },
		ExtUI:       func() *pluginui.ExternalUIAdapter { return adapter },
		NativeOpenLink: func(string, string, bool) (bool, error) {
			nativeOpened++
			return true, nil
		},
		OpenExternal: func(string) error {
			externalOpened++
			return nil
		},
	})

	// 1. 外部按 Order 依次尝试：link-first 返回 handled=false 后无缝落至 link-second（handled=true），不触发原生。
	if err := actHost.OpenURL("https://example.com/docs", "s1", false); err != nil {
		t.Fatalf("OpenURL failed: %v", err)
	}
	if !slices.Equal(callOrder, []string{"com.acme.link-first", "com.acme.link-second"}) || nativeOpened != 0 || externalOpened != 0 {
		t.Fatalf("expected external priority order [first, second] without native fallback, order=%v native=%d ext=%d", callOrder, nativeOpened, externalOpened)
	}

	// 2. forceExternal=true 强制跳过全部外部 link_opener 与原生浏览器，直达系统外链打开防止递归。
	if err := actHost.OpenURL("https://example.com/raw", "s1", true); err != nil {
		t.Fatalf("OpenURL(forceExternal) failed: %v", err)
	}
	if externalOpened != 1 || nativeOpened != 0 {
		t.Fatalf("forceExternal must route directly to system opener, ext=%d native=%d", externalOpened, nativeOpened)
	}

	// 3. 停用接管的外部 link_opener 后立即回退到原生浏览器；重新启用后立即恢复外部优先。
	if err := rt.SetPluginEnabled(ctx, "com.acme.link-second", false); err != nil {
		t.Fatalf("disable link-second: %v", err)
	}
	adapter.InvalidateCatalogCache()
	if err := actHost.OpenURL("https://example.com/native", "s1", false); err != nil {
		t.Fatalf("OpenURL after disable failed: %v", err)
	}
	if nativeOpened != 1 {
		t.Fatalf("disabling external link_opener must fall back to native browser, nativeOpened=%d", nativeOpened)
	}

	if err := rt.SetPluginEnabled(ctx, "com.acme.link-second", true); err != nil {
		t.Fatalf("re-enable link-second: %v", err)
	}
	adapter.InvalidateCatalogCache()
	callOrder = nil
	if err := actHost.OpenURL("https://example.com/remount", "s1", false); err != nil {
		t.Fatalf("OpenURL after remount failed: %v", err)
	}
	if !slices.Equal(callOrder, []string{"com.acme.link-first", "com.acme.link-second"}) || nativeOpened != 1 {
		t.Fatalf("re-enabling external link_opener must reclaim priority, order=%v nativeOpened=%d", callOrder, nativeOpened)
	}
}

func TestGenericOwnedSessionLinkRoutingForNonBotsPlugin(t *testing.T) {
	h := newHarness(t)
	h.settle()

	const (
		orchID    = "com.acme.orchestrator"
		plainID   = "com.acme.plain-owner"
		orchPage  = "hub"
		plainPage = "home"
	)

	slots := []pluginui.ExternalSlotEntry{
		{
			PluginID: orchID, Origin: "marketplace", DisplayName: "Orchestrator", Generation: "g1",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotPage, ID: orchPage, Title: "Hub",
				Presentation: pluginapi.PresentationTSX, Entry: "ui/Hub.tsx",
				HandlesOwnedSessionLinks: true,
			},
		},
		{
			PluginID: plainID, Origin: "marketplace", DisplayName: "Plain", Generation: "g1",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotPage, ID: plainPage, Title: "Home",
				Presentation: pluginapi.PresentationTSX, Entry: "ui/Home.tsx",
			},
		},
	}
	h.app.extUI = pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{
		Manager:   h.app.pluginUIMgr,
		Surfaces:  h.app.PluginSurfaces,
		CatalogFn: func() []pluginui.ExternalSlotEntry { return slots },
	})

	orchSess, err := h.app.RT.Data.Store.CreateWithOptions(context.Background(), session.CreateOptions{
		Title: "Orch Standalone",
		Owner: orchID,
	})
	if err != nil {
		t.Fatalf("create orch standalone session: %v", err)
	}
	plainSess, err := h.app.RT.Data.Store.CreateWithOptions(context.Background(), session.CreateOptions{
		Title: "Plain Standalone",
		Owner: plainID,
	})
	if err != nil {
		t.Fatalf("create plain standalone session: %v", err)
	}
	h.app.InsertSessionSummary(orchSess, len(h.app.Sessions))
	h.app.InsertSessionSummary(plainSess, len(h.app.Sessions))

	if !h.app.extUI.HandlesOwnedSessionLinks(orchID) || h.app.extUI.HandlesOwnedSessionLinks(plainID) {
		t.Fatal("HandlesOwnedSessionLinks catalog lookup mismatch")
	}
	if !h.app.openHiddenStandaloneSession(orchSess.ID) {
		t.Fatal("openHiddenStandaloneSession must route non-Bots plugin declaring handlesOwnedSessionLinks")
	}
	wantPageID := "ext:" + orchID + ":" + orchPage
	if gotPage := h.app.actions.ResolveActiveRailPageID(); gotPage != wantPageID {
		t.Fatalf("ResolveActiveRailPageID = %q, want %q", gotPage, wantPageID)
	}
	if h.app.openHiddenStandaloneSession(plainSess.ID) {
		t.Fatal("openHiddenStandaloneSession must refuse standalone session whose owner did not declare handlesOwnedSessionLinks")
	}
	if !strings.HasPrefix(wantPageID, "ext:") {
		t.Fatalf("unexpected page id %q", wantPageID)
	}
}
