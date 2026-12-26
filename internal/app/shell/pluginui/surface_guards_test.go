// surface_guards_test.go 验证切标签保留动态标题/未读、关闭确认「不再询问」与 panel_closed 闭环、
// 子窗格划选/排队守卫、工具卡 startedAt、设置页活跃 sessionID、原生视图子弹层守卫与内置面板快捷键元数据。
package pluginui

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	stateplugins "plume/internal/app/state/extensions/plugins"
	stateprefs "plume/internal/app/state/prefs"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func TestReleaseNativeViewPreservesSlotMetaUntilClose(t *testing.T) {
	mgr, _, _ := newTestHarness(t)
	panelKind := stateprefs.CanonicalPanelKindSideChat
	tabSID := panelSurfaceID(panelKind, 7, true)
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager: mgr,
		CatalogFn: func() []ExternalSlotEntry {
			return []ExternalSlotEntry{{
				PluginID: "plume.side-chat", Origin: "builtin", DisplayName: "Side Chat", Generation: "g1",
				Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "side-chat", Title: "侧边聊天", MultiInstance: true},
			}}
		},
	})

	seq, ok := mgr.EnsureNativeViewMounted(NativeViewContext{
		PluginID: "plume.side-chat", Generation: "g1", SlotID: "side-chat", SurfaceID: tabSID, Slot: pluginapi.UISlotPanel,
	})
	if !ok || seq == 0 {
		t.Fatalf("mount native view failed: seq=%d ok=%v", seq, ok)
	}
	mgr.SetSlotTitle("plume.side-chat", tabSID, "后台侧聊标题")
	mgr.SetSlotUnread("plume.side-chat", tabSID, true)

	// 普通切标签释放视图挂载时必须保留动态标题与未读点。
	if !mgr.ReleaseNativeViewMount(tabSID, seq, "view_unmounted") {
		t.Fatal("ReleaseNativeViewMount must succeed")
	}
	if meta, has := adapter.PanelTabMeta(7, panelKind); !has || meta.Title != "后台侧聊标题" || !meta.Unread {
		t.Fatalf("tab switch must preserve PanelTabMeta, got has=%v meta=%+v", has, meta)
	}

	// 真正关闭标签（CleanupPanelTab）时必须清理 SlotMeta。
	adapter.CleanupPanelTab(7, panelKind)
	if meta, has := adapter.PanelTabMeta(7, panelKind); has {
		t.Fatalf("CleanupPanelTab must clear PanelTabMeta, got %+v", meta)
	}
}

func TestPanelCloseOverlayDontAskAgainAndConfirmRPC(t *testing.T) {
	mgr, rt, _ := newTestHarness(t)
	var mu sync.Mutex
	var calls []map[string]any
	rt.rpcFn = func(_ string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		if req.Method == "panel.beforeClose" {
			var payload map[string]any
			_ = json.Unmarshal(req.Args, &payload)
			mu.Lock()
			calls = append(calls, payload)
			mu.Unlock()
			if payload["phase"] == "check" {
				return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"preventClose":true,"message":"关闭将删除此侧聊","confirmLabel":"关闭并删除","dontAskLabel":"不再询问"}`)}, nil
			}
		}
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
	}

	panelKind := stateprefs.CanonicalPanelKindSideChat
	tabSID := panelSurfaceID(panelKind, 3, true)
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager: mgr,
		CatalogFn: func() []ExternalSlotEntry {
			return []ExternalSlotEntry{{
				PluginID: "plume.side-chat", Origin: "builtin", DisplayName: "Side Chat", Generation: "g1",
				Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "side-chat", Title: "侧边聊天", MultiInstance: true},
			}}
		},
	})
	if _, ok := mgr.EnsureNativeViewMounted(NativeViewContext{
		PluginID: "plume.side-chat", Generation: "g1", SlotID: "side-chat", SurfaceID: tabSID, Slot: pluginapi.UISlotPanel,
	}); !ok {
		t.Fatal("mount native side-chat failed")
	}

	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: false, Accent: s.Hex("#339cff"), Contrast: 0.5, Reduced: true}
		})
		theme.Bind(res)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			adapter.BuildPanelTabOverlay()
		})
	}, 640, 480)
	tt.Frame()

	confirmed := false
	if !adapter.InterceptClosePanelTab(3, panelKind, func() { confirmed = true }) {
		t.Fatal("expected InterceptClosePanelTab to block close")
	}
	tt.Frame()
	if !tt.HasText("关闭将删除此侧聊") || !tt.HasText("不再询问") || !tt.HasText("关闭并删除") {
		t.Fatalf("expected localized close modal with dont-ask switch, got %v", tt.Texts())
	}
	if err := tt.Click("不再询问"); err != nil {
		t.Fatalf("toggle dontAskAgain failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("关闭并删除"); err != nil {
		t.Fatalf("click confirm failed: %v", err)
	}
	tt.Frame()

	if !confirmed {
		t.Fatal("expected confirmClose callback to run")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 2 {
		t.Fatalf("expected check + confirm RPC calls, got %d: %+v", len(calls), calls)
	}
	if calls[1]["phase"] != "confirm" || calls[1]["confirmed"] != true || calls[1]["delete"] != true || calls[1]["dontAskAgain"] != true {
		t.Fatalf("unexpected confirm RPC payload: %+v", calls[1])
	}
}

func TestSelectionQueueChildGuardAndToolCardStartedAtAndSettingsSession(t *testing.T) {
	activeSID := "sess-main-42"
	mgr := NewManager(ManagerConfig{
		SessionIDFn: func() string { return activeSID },
	})
	t.Cleanup(mgr.Close)

	var gotSettingsSID string
	mgr.RegisterNativeView(NativeViewKey{
		PluginID: "plume.subagents", Slot: pluginapi.UISlotNativeSettings, SlotID: "subagents-settings",
	}, func(v pluginsurface.View) {
		gotSettingsSID = v.SessionID
		ui.Text("subagents-settings-body")
	})

	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager: mgr,
		CatalogFn: func() []ExternalSlotEntry {
			return []ExternalSlotEntry{
				{PluginID: "plume.side-chat", Origin: "builtin", DisplayName: "Side Chat", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotQuoteAction, ID: "quote", Title: "追问"}},
				{PluginID: "plume.side-chat", Origin: "builtin", DisplayName: "Side Chat", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotQueueAction, ID: "queue", Title: "转侧聊"}},
				{PluginID: "plume.subagents", Origin: "builtin", DisplayName: "Subagents", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotNativeSettings, ID: "subagents-settings", Title: "子智能体"}},
			}
		},
	})

	if got := adapter.SelectionActions(stateplugins.SelectionActionReq{SessionID: "child-1", IsChild: true, SelectedText: "hi"}); len(got) != 0 {
		t.Fatalf("child pane must block SelectionActions, got %d", len(got))
	}
	if got := adapter.SelectionActions(stateplugins.SelectionActionReq{SessionID: activeSID, IsChild: false, SelectedText: "hi", FromLabel: "assistant"}); len(got) != 1 {
		t.Fatalf("main pane should expose SelectionActions, got %d", len(got))
	}
	if got := adapter.QueueActions(stateplugins.QueueActionReq{SessionID: "child-1", IsChild: true, ItemID: "q1", ItemText: "hi"}); len(got) != 0 {
		t.Fatalf("child pane must block QueueActions, got %d", len(got))
	}

	started := time.UnixMilli(1730000123456)
	raw := buildToolCardContext(stateplugins.ToolCardReq{ToolName: "generate_image", StartedAt: started})
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if got, ok := parsed["startedAt"].(float64); !ok || int64(got) != started.UnixMilli() {
		t.Fatalf("expected startedAt=%d in tool card context, got %v", started.UnixMilli(), parsed["startedAt"])
	}

	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: false, Accent: s.Hex("#339cff"), Contrast: 0.5, Reduced: true}
		})
		theme.Bind(res)
		adapter.BuildPluginSettingsBody("plume.subagents")
	}, 480, 320)
	tt.Frame()
	if gotSettingsSID != activeSID {
		t.Fatalf("UISlotNativeSettings must receive active sessionID %q, got %q", activeSID, gotSettingsSID)
	}
}

func TestNativeOverlayGuardsAndBuiltinPanelSpecMetadata(t *testing.T) {
	mgr := NewManager(ManagerConfig{})
	t.Cleanup(mgr.Close)

	var settingsCall func(string, json.RawMessage, func(json.RawMessage, error))
	mgr.RegisterNativeView(NativeViewKey{
		PluginID: "plume.worktree", Slot: pluginapi.UISlotNativeSettings, SlotID: "worktree-settings",
	}, func(v pluginsurface.View) {
		settingsCall = v.Call
		ui.Text("worktree-settings")
	})
	var pageCall func(string, json.RawMessage, func(json.RawMessage, error))
	mgr.RegisterNativeView(NativeViewKey{
		PluginID: "plume.bots", Slot: pluginapi.UISlotPage, SlotID: "bots",
	}, func(v pluginsurface.View) {
		pageCall = v.Call
		ui.Text("bots-page")
	})

	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager: mgr,
		CatalogFn: func() []ExternalSlotEntry {
			return []ExternalSlotEntry{
				{PluginID: "plume.worktree", Origin: "builtin", DisplayName: "Worktree", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotNativeSettings, ID: "worktree-settings"}},
				{PluginID: "plume.bots", Origin: "builtin", DisplayName: "Bots", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPage, ID: "bots"}},
				{PluginID: "plume.side-chat", Origin: "builtin", DisplayName: "Side Chat", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "side-chat", Title: "侧边聊天", MultiInstance: true}},
				{PluginID: "plume.subagents", Origin: "builtin", DisplayName: "Subagents", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "subagents", Title: "子智能体"}},
				{PluginID: "plume.browser", Origin: "builtin", DisplayName: "Browser", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "browser-panel", Title: "浏览器"}},
				{PluginID: "plume.preview", Origin: "builtin", DisplayName: "Preview", Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "preview-panel", Title: "预览"}},
			}
		},
	})

	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: false, Accent: s.Hex("#339cff"), Contrast: 0.5, Reduced: true}
		})
		theme.Bind(res)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			adapter.BuildPluginSettingsBody("plume.worktree")
			adapter.BuildRailPage("ext:plume.bots:bots", 640, 480)
		})
	}, 640, 480)
	tt.Frame()

	if settingsCall == nil || pageCall == nil {
		t.Fatal("expected native views to mount and expose Call")
	}
	settingsCall("host.overlay_state", json.RawMessage(`{"open":true}`), nil)
	if !adapter.HasSettingsChildOverlay("plume.worktree") || !adapter.HasSettingsChildOverlay("") {
		t.Fatal("expected HasSettingsChildOverlay true after host.overlay_state open=true")
	}
	settingsCall("host.overlay_state", json.RawMessage(`{"open":false}`), nil)
	if adapter.HasSettingsChildOverlay("plume.worktree") {
		t.Fatal("expected HasSettingsChildOverlay false after close")
	}

	pageCall("host.overlay_state", json.RawMessage(`{"consumesEscape":true}`), nil)
	if !adapter.HasRailPageOverlay("ext:plume.bots:bots") {
		t.Fatal("expected HasRailPageOverlay true after consumesEscape=true")
	}
	pageCall("host.overlay_state", json.RawMessage(`{"consumesEscape":false}`), nil)
	if adapter.HasRailPageOverlay("ext:plume.bots:bots") {
		t.Fatal("expected HasRailPageOverlay false after close")
	}

	// 面板内置快捷键与无会话禁用元数据校验。
	specs := adapter.PanelSpecs(locales.In("zh-Hans"))
	byKind := map[string]stateplugins.PluginPanelSpec{}
	for _, sp := range specs {
		byKind[sp.Kind] = sp
	}
	sideSpec := byKind[stateprefs.CanonicalPanelKindSideChat]
	if !strings.Contains(sideSpec.ShortcutHint, "S") || sideSpec.TailKey != ui.KeyS || sideSpec.IsAvailable(stateplugins.PanelAvailabilityContext{Session: false}) || !sideSpec.IsAvailable(stateplugins.PanelAvailabilityContext{Session: true}) {
		t.Fatalf("unexpected side-chat PanelSpec: %+v", sideSpec)
	}
	subSpec := byKind[stateprefs.CanonicalPanelKindSubagents]
	if !strings.Contains(subSpec.ShortcutHint, "U") || subSpec.TailKey != ui.KeyU || subSpec.IsAvailable(stateplugins.PanelAvailabilityContext{Session: false}) {
		t.Fatalf("unexpected subagents PanelSpec: %+v", subSpec)
	}
	browserSpec := byKind[canonicalPanelKindBrowser]
	if !strings.Contains(browserSpec.ShortcutHint, "B") || browserSpec.TailKey != ui.KeyB || !browserSpec.IsAvailable(stateplugins.PanelAvailabilityContext{Session: false}) {
		t.Fatalf("unexpected browser PanelSpec: %+v", browserSpec)
	}
	previewSpec := byKind[canonicalPanelKindPreview]
	if previewSpec.IsAvailable(stateplugins.PanelAvailabilityContext{Session: false}) || !previewSpec.IsAvailable(stateplugins.PanelAvailabilityContext{Session: true}) {
		t.Fatalf("unexpected preview PanelSpec: %+v", previewSpec)
	}
}

func TestMatchToolCardLowercaseFallbackForExternalAgentAlias(t *testing.T) {
	mgr := NewManager(ManagerConfig{})
	t.Cleanup(mgr.Close)
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager: mgr,
		CatalogFn: func() []ExternalSlotEntry {
			return []ExternalSlotEntry{{
				PluginID: "plume.subagents", Origin: "builtin", DisplayName: "Subagents",
				Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotToolCard, ID: "task-card", Tools: []string{"task", "agent"}},
			}}
		},
	})
	if !adapter.HasToolCard("Agent") || !adapter.HasToolCard("plume.subagents/Agent") {
		t.Fatal("matchToolCard must match uppercase Agent alias against lowercase manifest declaration")
	}
}

func TestRequestCardPreciseMatchDoesNotHijackAskUser(t *testing.T) {
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		CatalogFn: func() []ExternalSlotEntry {
			return []ExternalSlotEntry{
				{
					PluginID:   "com.example.ops",
					Origin:     "market",
					Generation: "gen-1",
					Slot: pluginapi.UISlotDecl{
						Kind:         pluginapi.UISlotRequestCard,
						ID:           "remote-run-card",
						Presentation: pluginapi.PresentationTSX,
						Entry:        "ui/ApprovalCard.tsx",
						Tools:        []string{"remote_run"},
					},
				},
			}
		},
	})

	if !adapter.MatchRequestCard(stateplugins.RequestCardReq{Kind: "ask_user", ToolName: "com.example.ops/remote_run"}) {
		t.Fatal("expected request_card to match com.example.ops/remote_run")
	}
	if adapter.MatchRequestCard(stateplugins.RequestCardReq{Kind: "ask_user", ToolName: "question"}) {
		t.Fatal("request_card for com.example.ops/remote_run must NOT hijack generic ask_user")
	}
	if adapter.MatchRequestCard(stateplugins.RequestCardReq{Kind: "ask_user", ToolName: "com.other.plug/ask"}) {
		t.Fatal("request_card for com.example.ops/remote_run must NOT hijack other plugin human.request")
	}
	if adapter.MatchRequestCard(stateplugins.RequestCardReq{Kind: "plan_approval", ToolName: "plan"}) {
		t.Fatal("request_card for com.example.ops/remote_run must NOT hijack plan_approval")
	}
}

func TestNewActivePluginGestureVerifierAllSurfaces(t *testing.T) {
	now := time.Now()
	mgr := NewManager(ManagerConfig{})
	mgr.nowFn = func() time.Time { return now }
	t.Cleanup(mgr.Close)

	activeGen := map[string]string{
		"com.demo.trace": "inst:com.demo.trace:1",
		"com.other.plug": "inst:com.other.plug:1",
	}
	verify := mgr.NewActivePluginGestureVerifier(func(pluginID string) (string, bool) {
		g, ok := activeGen[pluginID]
		return g, ok
	})

	// 1. 声明式手势：同插件匹配活跃代际一次性通过，重放与跨插件均拒绝。
	declTok, err := mgr.IssueDeclarativeGesture("com.demo.trace", "inst:com.demo.trace:1", "", "save_as", "")
	if err != nil {
		t.Fatalf("IssueDeclarativeGesture: %v", err)
	}
	if verify("com.other.plug", declTok) {
		t.Fatal("cross-plugin gesture verification must fail")
	}
	if !verify("com.demo.trace", declTok) {
		t.Fatal("active-generation declarative gesture must pass")
	}
	if verify("com.demo.trace", declTok) {
		t.Fatal("replayed gesture token must fail")
	}

	// 2. TSX 表面手势：需活跃挂载且 mountSeq 匹配，卸载或切代际后立即拒绝。
	tsxMounted := true
	tsxSeq := uint64(9)
	mgr.tsxHooks.Store(&tsxManagerHooks{
		identity: func(surfaceID string) (string, string, uint64, pluginapi.UISlotKind, bool) {
			if surfaceID != "ext:com.demo.trace:trace" || !tsxMounted {
				return "", "", 0, "", false
			}
			return "com.demo.trace", "inst:com.demo.trace:1", tsxSeq, pluginapi.UISlotPanel, true
		},
	})
	tsxTok, err := mgr.IssueTSXGesture("com.demo.trace", "inst:com.demo.trace:1", "ext:com.demo.trace:trace", 9, "export", "")
	if err != nil {
		t.Fatalf("IssueTSXGesture: %v", err)
	}
	tsxMounted = false
	if verify("com.demo.trace", tsxTok) {
		t.Fatal("unmounted TSX surface gesture must fail")
	}
	tsxMounted = true
	if !verify("com.demo.trace", tsxTok) {
		t.Fatal("mounted TSX surface gesture must pass")
	}
	if verify("com.demo.trace", tsxTok) {
		t.Fatal("replayed TSX gesture must fail")
	}

	// 3. 实例重启代际切换后，旧代际令牌被拒绝。
	staleTok, err := mgr.IssueDeclarativeGesture("com.demo.trace", "inst:com.demo.trace:1", "", "save_as", "")
	if err != nil {
		t.Fatalf("IssueDeclarativeGesture stale: %v", err)
	}
	activeGen["com.demo.trace"] = "inst:com.demo.trace:2"
	if verify("com.demo.trace", staleTok) {
		t.Fatal("stale instance generation gesture must fail")
	}

	// 4. 过期令牌被拒绝。
	expTok, err := mgr.IssueDeclarativeGesture("com.demo.trace", "inst:com.demo.trace:2", "", "save_as", "")
	if err != nil {
		t.Fatalf("IssueDeclarativeGesture expire: %v", err)
	}
	now = now.Add(gestureTokenTTL + time.Second)
	if verify("com.demo.trace", expTok) {
		t.Fatal("expired gesture token must fail")
	}
}

func TestBuildPanelTabOverlayHotSwitchesLocaleAndHTMLPanelFillsContainer(t *testing.T) {
	mgr, rt, _ := newTestHarness(t)
	var mu sync.Mutex
	var lastConfirm map[string]any
	rt.rpcFn = func(_ string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		var args map[string]any
		_ = json.Unmarshal(req.Args, &args)
		if args["phase"] == "check" {
			// 刻意留空 message/confirmLabel/dontAskLabel，验证默认本地化兜底随语言热切且保留开关态。
			return pluginapi.UIRPCResponse{
				Result: json.RawMessage(`{"preventClose":true}`),
			}, nil
		}
		mu.Lock()
		lastConfirm = args
		mu.Unlock()
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
	}

	panelKind := "ext:vendor.html:viewer"
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager: mgr,
		CatalogFn: func() []ExternalSlotEntry {
			return []ExternalSlotEntry{{
				PluginID:    "vendor.html",
				DisplayName: "HTML Viewer",
				Origin:      "market",
				Generation:  "g1",
				Slot: pluginapi.UISlotDecl{
					Kind:         pluginapi.UISlotPanel,
					ID:           "viewer",
					Presentation: pluginapi.PresentationHTML,
					Entry:        "index.html",
					Title:        "HTML Panel",
				},
			}}
		},
	})

	// 1. HTML 面板使用 Grow(1) + MinHeight(0) 随容器缩放，不被初始 PanelH=160 锁死。
	containerH := ui.NewSignal[float32](300)
	var stageBox ui.Element
	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: false, Accent: s.Hex("#339cff"), Contrast: 0.5, Reduced: true}
		})
		theme.Bind(res)
		ui.Column().Style(
			s.Width(s.Fill),
			s.Height(func() s.Length { return s.Px(containerH.Get()) }),
		).Ref(&stageBox).Children(func() {
			adapter.BuildPanelBody(stateplugins.PanelBodyReq{
				TabID:  5,
				Kind:   panelKind,
				PanelW: 320,
				PanelH: 160,
				Shown:  true,
			})
		})
		adapter.BuildPanelTabOverlay()
	}, 640, 640)
	defer tt.Close()

	tt.SetLocale("zh-Hans")
	tt.Frame()
	smallCenter, ok := findTextCenterY(tt, "HTML Panel")
	if !ok {
		t.Fatalf("未找到 HTML 面板占位标题，texts=%q", tt.Texts())
	}
	containerH.Set(560)
	tt.Frame()
	largeCenter, ok := findTextCenterY(tt, "HTML Panel")
	if !ok {
		t.Fatalf("放大容器后未找到 HTML 面板占位标题，texts=%q", tt.Texts())
	}
	if largeCenter-smallCenter < 100 {
		t.Fatalf("HTML 面板应随容器高度铺满（Grow(1)+MinHeight(0)），实际中心 Y 变化过小：small=%.1f large=%.1f containerH=%.1f",
			smallCenter, largeCenter, stageBox.Bounds().H)
	}

	// 2. 关闭确认弹层打开并勾选「不再询问」后热切英文：兜底文案切换为英文且开关态不丢失。
	if _, ok := mgr.EnsureNativeViewMounted(NativeViewContext{
		PluginID: "vendor.html", Generation: "g1", SlotID: "viewer", SurfaceID: panelKind, Slot: pluginapi.UISlotPanel,
	}); !ok {
		t.Fatal("mount active surface failed")
	}
	if !adapter.InterceptClosePanelTab(5, panelKind, func() {}) {
		t.Fatal("expected InterceptClosePanelTab to block close")
	}
	tt.Frame()
	zhDontAsk := locales.In("zh-Hans").ApprovalAllowAlwaysTooltip()
	if err := tt.Click(zhDontAsk); err != nil {
		t.Fatalf("勾选中文不再询问失败: %v", err)
	}
	tt.Frame()

	tt.SetLocale("en")
	tt.Frame()
	enConfirm := locales.In("en").BrowserCloseTab()
	if !tt.HasText(enConfirm) {
		t.Fatalf("热切英文后关闭确认弹窗应切换为英文兜底文案 %q，实际=%q", enConfirm, tt.Texts())
	}
	if err := tt.Click(enConfirm); err != nil {
		t.Fatalf("点击英文确认按钮失败: %v", err)
	}
	tt.Frame()
	mu.Lock()
	defer mu.Unlock()
	if lastConfirm["dontAskAgain"] != true {
		t.Fatalf("热切语言不应重建弹层丢失 dontAskAgain 开关态，got=%+v", lastConfirm)
	}
}

func findTextCenterY(tt *ui.Tester, text string) (float32, bool) {
	for _, info := range tt.AccessAll() {
		if info.Name == text && info.Bounds.H > 0 {
			return info.Bounds.Y + info.Bounds.H/2, true
		}
	}
	return 0, false
}

func TestPanelClosePromptWindowOwnershipAndReactiveModalState(t *testing.T) {
	mgr, rt, _ := newTestHarness(t)
	rt.rpcFn = func(_ string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		var args map[string]any
		_ = json.Unmarshal(req.Args, &args)
		if args["phase"] == "check" {
			return pluginapi.UIRPCResponse{
				Result: json.RawMessage(`{"preventClose":true,"title":"ConfirmCloseTitle","message":"Unsaved changes","confirmLabel":"CloseNow"}`),
			}, nil
		}
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"ok":true}`)}, nil
	}

	panelKind := stateprefs.CanonicalPanelKindSideChat
	mainTabSID := panelSurfaceID(panelKind, 11, true)
	popTabSID := panelSurfaceID(panelKind, 22, true)
	const popWinID = "popout:panel:22"

	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager: mgr,
		CatalogFn: func() []ExternalSlotEntry {
			return []ExternalSlotEntry{{
				PluginID: "plume.side-chat", Origin: "builtin", DisplayName: "Side Chat", Generation: "g1",
				Slot: pluginapi.UISlotDecl{Kind: pluginapi.UISlotPanel, ID: "side-chat", Title: "侧边聊天", MultiInstance: true},
			}}
		},
	})

	if _, ok := mgr.EnsureNativeViewMounted(NativeViewContext{
		PluginID: "plume.side-chat", Generation: "g1", SlotID: "side-chat", SurfaceID: mainTabSID, Slot: pluginapi.UISlotPanel, WindowID: "main",
	}); !ok {
		t.Fatal("mount main-window native panel failed")
	}
	if _, ok := mgr.EnsureNativeViewMounted(NativeViewContext{
		PluginID: "plume.side-chat", Generation: "g1", SlotID: "side-chat", SurfaceID: popTabSID, Slot: pluginapi.UISlotPanel, WindowID: popWinID,
	}); !ok {
		t.Fatal("mount popout-window native panel failed")
	}

	var modalMemo *ui.Memo[bool]
	mainTT := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: false, Accent: s.Hex("#339cff"), Contrast: 0.5, Reduced: true}
		})
		theme.Bind(res)
		modalMemo = ui.NewMemo(adapter.HasNativeModalOpen)
		ui.Text(func() string {
			if modalMemo.Get() {
				return "main-modal:open"
			}
			return "main-modal:closed"
		})
		adapter.BuildPanelTabOverlayForWindow("main")
	}, 640, 480)
	defer mainTT.Close()

	popTT := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: false, Accent: s.Hex("#339cff"), Contrast: 0.5, Reduced: true}
		})
		theme.Bind(res)
		adapter.BuildPanelTabOverlayForWindow(popWinID)
	}, 640, 480)
	defer popTT.Close()

	mainTT.Frame()
	popTT.Frame()
	if !mainTT.HasText("main-modal:closed") || mainTT.HasText("ConfirmCloseTitle") || popTT.HasText("ConfirmCloseTitle") {
		t.Fatalf("初始无关闭确认框时双窗均不应显示弹层：main=%q pop=%q", mainTT.Texts(), popTT.Texts())
	}

	// 1. 主窗面板触发关闭确认：仅主窗挂载确认框，且主窗 HasNativeModalOpen 响应式变为 true。
	if !adapter.InterceptClosePanelTab(11, panelKind, func() {}) {
		t.Fatal("main-window InterceptClosePanelTab should block close")
	}
	mainTT.Frame()
	popTT.Frame()
	if !mainTT.HasText("ConfirmCloseTitle") || !mainTT.HasText("main-modal:open") {
		t.Fatalf("主窗面板关闭确认应仅渲染在主窗并响应式置位 HasNativeModalOpen：main=%q", mainTT.Texts())
	}
	if popTT.HasText("ConfirmCloseTitle") {
		t.Fatalf("主窗面板关闭确认绝不能串渲染到弹出窗：pop=%q", popTT.Texts())
	}

	// 取消关闭确认后，主窗 HasNativeModalOpen 响应式归零。
	if err := mainTT.Click(locales.In("").CommonCancel()); err != nil {
		t.Fatalf("cancel main close modal: %v", err)
	}
	mainTT.Frame()
	if mainTT.HasText("ConfirmCloseTitle") || !mainTT.HasText("main-modal:closed") {
		t.Fatalf("取消主窗关闭确认后 HasNativeModalOpen 应响应式复位为 false：main=%q", mainTT.Texts())
	}

	// 2. 弹出窗面板触发关闭确认：仅弹出窗挂载确认框，主窗不渲染且主窗 HasNativeModalOpen 保持 false。
	if !adapter.InterceptClosePanelTab(22, panelKind, func() {}) {
		t.Fatal("popout-window InterceptClosePanelTab should block close")
	}
	mainTT.Frame()
	popTT.Frame()
	if !popTT.HasText("ConfirmCloseTitle") {
		t.Fatalf("弹出窗面板关闭确认应渲染在归属弹出窗：pop=%q", popTT.Texts())
	}
	if mainTT.HasText("ConfirmCloseTitle") || !mainTT.HasText("main-modal:closed") {
		t.Fatalf("弹出窗面板关闭确认不得渲染到主窗或置位主窗 HasNativeModalOpen：main=%q", mainTT.Texts())
	}

	// 关闭弹出窗标签后应清理关闭确认框。
	adapter.CleanupPanelTab(22, panelKind)
	popTT.Frame()
	if popTT.HasText("ConfirmCloseTitle") {
		t.Fatalf("CleanupPanelTab 后弹出窗确认框应被清理：pop=%q", popTT.Texts())
	}
	if u := mainTT.Untracked(); len(u) > 0 {
		t.Fatalf("main window untracked reads: %v", u)
	}
	if ow := mainTT.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("main window owned writes: %v", ow)
	}
}

func TestPanelCloseGuardFailClosedConcurrentWindowsAndDockCancellation(t *testing.T) {
	oldTimeout := panelCloseGuardTimeout
	panelCloseGuardTimeout = 40 * time.Millisecond
	t.Cleanup(func() { panelCloseGuardTimeout = oldTimeout })

	var toastMu sync.Mutex
	var toasts []string
	mgr, rt, _ := newTestHarness(t, func(cfg *ManagerConfig) {
		cfg.OnErrorToast = func(msg string) {
			toastMu.Lock()
			toasts = append(toasts, msg)
			toastMu.Unlock()
		}
	})
	const pluginID = "com.demo.closeguard"
	const slotID = "side"
	panelKind := externalSlotKey(pluginID, slotID)
	entry := ExternalSlotEntry{
		PluginID: pluginID, DisplayName: "SideChat", Origin: "builtin",
		Slot: pluginapi.UISlotDecl{ID: slotID, Kind: pluginapi.UISlotPanel, Title: "侧聊", MultiInstance: true},
	}

	var uiQueueMu sync.Mutex
	var uiQueue []func()
	runAsync := func(bg func() func()) bool {
		done := make(chan func(), 1)
		go func() { done <- bg() }()
		fn := <-done
		uiQueueMu.Lock()
		uiQueue = append(uiQueue, fn)
		uiQueueMu.Unlock()
		return true
	}
	drainUI := func() {
		uiQueueMu.Lock()
		pending := uiQueue
		uiQueue = nil
		uiQueueMu.Unlock()
		for _, fn := range pending {
			if fn != nil {
				fn()
			}
		}
	}

	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager: mgr,
		CatalogFn: func() []ExternalSlotEntry {
			return []ExternalSlotEntry{entry}
		},
		CatalogVersionFn: func() uint64 { return 1 },
		RunAsyncUI:       runAsync,
	})

	mountTab := func(tabID int, winID string, popout bool) uint64 {
		sid := panelSurfaceID(panelKind, tabID, true)
		seq, ok := mgr.EnsureNativeViewMounted(NativeViewContext{
			PluginID: pluginID, Generation: "inst-1", SlotID: slotID, SurfaceID: sid,
			Slot: pluginapi.UISlotPanel, WindowID: winID, Popout: popout,
		})
		if !ok || seq == 0 {
			t.Fatalf("mount tab %d failed", tabID)
		}
		return seq
	}

	const popWinID = "panel-win-9"
	mountTab(11, "main", false)
	mountTab(22, popWinID, true)
	mountTab(33, popWinID, true)

	// 1. 校验失败（超时、内部错误、空响应、表面失效 CodeNotFound）全部 Fail-Closed：不得调用 confirmClose 且须提示错误。
	failCases := []struct {
		name string
		fn   func(string, pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error)
	}{
		{
			name: "timeout",
			fn: func(_ string, _ pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
				return pluginapi.UIRPCResponse{}, context.DeadlineExceeded
			},
		},
		{
			name: "handler_err",
			fn: func(_ string, _ pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
				return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeHandlerError, "db busy")
			},
		},
		{
			name: "empty_result",
			fn: func(_ string, _ pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
				return pluginapi.UIRPCResponse{}, nil
			},
		},
		{
			name: "surface_not_active",
			fn: func(_ string, _ pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
				return pluginapi.UIRPCResponse{}, pluginapi.NewError(pluginapi.CodeNotFound, "target ui surface mount is not active")
			},
		},
	}
	for _, tc := range failCases {
		toastMu.Lock()
		toasts = nil
		toastMu.Unlock()
		rt.rpcFn = tc.fn
		confirmed := 0
		if !adapter.InterceptClosePanelTabInWindow(11, panelKind, "main", func() { confirmed++ }) {
			t.Fatalf("%s: expected InterceptClosePanelTabInWindow true", tc.name)
		}
		drainUI()
		if confirmed != 0 {
			t.Fatalf("%s: 关闭校验失败绝不能放行 confirmClose，got=%d", tc.name, confirmed)
		}
		if adapter.closePromptForWindow("") != nil {
			t.Fatalf("%s: 失败路径不应留下伪确认弹窗", tc.name)
		}
		toastMu.Lock()
		gotToasts := len(toasts)
		toastMu.Unlock()
		if gotToasts == 0 {
			t.Fatalf("%s: 关闭校验失败应通过 OnErrorToast 提示重试", tc.name)
		}
	}

	// 2. 普通插件未实现 panel.beforeClose（CodeUnsupported 或未知方法 CodeNotFound）：保持正常放行。
	for _, allowErr := range []error{
		pluginapi.NewError(pluginapi.CodeUnsupported, "ui.rpc handler not registered"),
		pluginapi.NewError(pluginapi.CodeNotFound, `unknown ui rpc method "panel.beforeClose"`),
	} {
		rt.rpcFn = func(_ string, _ pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
			return pluginapi.UIRPCResponse{}, allowErr
		}
		confirmed := 0
		if !adapter.InterceptClosePanelTabInWindow(11, panelKind, "main", func() { confirmed++ }) {
			t.Fatal("async close check should return true while running")
		}
		drainUI()
		if confirmed != 1 {
			t.Fatalf("未实现关闭守卫的普通插件应正常放行，err=%v confirmed=%d", allowErr, confirmed)
		}
	}

	// 3. P2-1 双窗口并发待确认弹窗独立隔离、互不覆盖。
	rt.rpcFn = func(_ string, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		return pluginapi.UIRPCResponse{
			Result: json.RawMessage(`{"preventClose":true,"title":"` + req.SurfaceID + `","message":"has messages"}`),
		}, nil
	}
	if !adapter.InterceptClosePanelTabInWindow(11, panelKind, "main", func() {}) {
		t.Fatal("main close check should block")
	}
	if !adapter.InterceptClosePanelTabInWindow(22, panelKind, popWinID, func() {}) {
		t.Fatal("popout close check should block")
	}
	drainUI()
	mainP := adapter.closePromptForWindow("")
	popP := adapter.closePromptForWindow(popWinID)
	if mainP == nil || mainP.tabID != 11 || popP == nil || popP.tabID != 22 {
		t.Fatalf("双窗口待确认弹窗不得互相覆盖：main=%+v pop=%+v", mainP, popP)
	}
	if !adapter.HasNativeModalOpen() {
		t.Fatal("主窗存在待确认弹窗时 HasNativeModalOpen 应为 true")
	}
	adapter.CleanupPanelTab(22, panelKind)
	if adapter.closePromptForWindow(popWinID) != nil || adapter.closePromptForWindow("") == nil || !adapter.HasNativeModalOpen() {
		t.Fatalf("清理副窗确认框不得误清主窗确认框：main=%+v pop=%+v modal=%v",
			adapter.closePromptForWindow(""), adapter.closePromptForWindow(popWinID), adapter.HasNativeModalOpen())
	}
	adapter.CleanupPanelTab(11, panelKind)
	if adapter.HasNativeModalOpen() {
		t.Fatal("清理主窗确认框后 HasNativeModalOpen 应归 false")
	}

	// 4. 异步关闭检查在途期间标签回停靠（SyncPanelMountSeq 切回主窗）：迟到放行响应必须丢弃。
	rt.rpcFn = func(_ string, _ pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
		return pluginapi.UIRPCResponse{Result: json.RawMessage(`{"preventClose":false,"allow":true}`)}, nil
	}
	confirmedAfterDock := 0
	if !adapter.InterceptClosePanelTabInWindow(33, panelKind, popWinID, func() { confirmedAfterDock++ }) {
		t.Fatal("popout tab 33 close check should start async")
	}
	// 异步回调尚在 uiQueue 中未投递时，用户点击回停靠触发 SyncPanelMountSeq(main)。
	adapter.SyncPanelMountSeq(33, panelKind, "main", 99)
	drainUI()
	if confirmedAfterDock != 0 {
		t.Fatalf("已回停靠后的迟到关闭检查响应绝不能触发 confirmClose，got=%d", confirmedAfterDock)
	}
}
