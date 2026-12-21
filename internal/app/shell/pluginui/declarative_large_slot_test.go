// declarative_large_slot_test.go 验证外置零 HTML 插件与内置插件使用 PresentationDeclarative 挂载 page/panel/settings 等大表面槽位时，
// 全程零 WebView 创建、异步 MountUI/UnmountUI 闭环完整，且 ui.publish 落地后经 MyGo ui.NewTester 原生渲染并回传动作。
package pluginui

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func TestExternalDeclarativeLargeSlotsZeroWebViewEndToEnd(t *testing.T) {
	mgr, rt, wvs := newTestHarness(t)
	unmountCh := make(chan pluginapi.UIUnmountBody, 4)
	rt.unmountFn = func(_, _ string, body pluginapi.UIUnmountBody) error {
		unmountCh <- body
		return nil
	}
	var dispatched []uischema.ActionEvent
	surfaces := pluginsurface.NewState(func(_, _, _, _ string, ev uischema.ActionEvent) error {
		dispatched = append(dispatched, ev)
		return nil
	})

	const pluginID = "com.acme.decl-demo"
	pageKey := externalSlotKey(pluginID, "main")
	panelKey := externalSlotKey(pluginID, "side")
	catalog := []ExternalSlotEntry{
		{
			PluginID: pluginID, DisplayName: "零 HTML 演示", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotPage, ID: "main", Title: "原生工作台",
				Presentation: pluginapi.PresentationDeclarative,
			},
		},
		{
			PluginID: pluginID, DisplayName: "零 HTML 演示", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotPanel, ID: "side", Title: "原生侧栏",
				Presentation: pluginapi.PresentationDeclarative,
			},
		},
		{
			PluginID: pluginID, DisplayName: "零 HTML 演示", Generation: "gen-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotSettings, ID: "cfg", Title: "原生设置",
				Presentation: pluginapi.PresentationDeclarative,
			},
		},
	}

	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		Surfaces:  surfaces,
		CatalogFn: func() []ExternalSlotEntry { return catalog },
	})

	// 1. 外置 declarative page 必须被识别为原生页（零 WebView OpHole 遮挡问题）。
	if !adapter.HasRailPage(pageKey) {
		t.Fatalf("expected HasRailPage(%q) == true", pageKey)
	}
	if !adapter.IsNativeRailPage(pageKey) {
		t.Fatalf("expected IsNativeRailPage(%q) == true for declarative page", pageKey)
	}
	if !adapter.HasPanelKind(panelKey) {
		t.Fatalf("expected HasPanelKind(%q) == true", panelKey)
	}
	if !adapter.HasPluginSettings(pluginID) {
		t.Fatalf("expected HasPluginSettings(%q) == true", pluginID)
	}

	// 2. 在真实 MyGo 渲染树挂载 page、panel 与 settings 三个大表面槽位。
	tt := ui.NewTester(func() {
		pal := theme.Compute(false, s.Color{}, 1)
		theme.With(pal, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(pal.Shell)).Children(func() {
				adapter.BuildRailPage(locales.Messages{}, pageKey, 800, 320)
				adapter.BuildPanelBody(locales.Messages{}, stateplugins.PanelBodyReq{
					Kind: panelKey, TabID: 7, SessionID: "sess-1", CWD: "/repo", PanelW: 400, PanelH: 240, Shown: true,
				})
				adapter.BuildPluginSettingsBody(pluginID)
			})
		})
	}, 960, 820)
	defer tt.Close()
	tt.Frame()

	// 3. 核验三个槽位均异步收到 MountUI，且全程 0 个 WebView 被创建。
	mountedKinds := map[pluginapi.UISlotKind]pluginapi.UIMountRequest{}
	deadline := time.After(2 * time.Second)
	for len(mountedKinds) < 3 {
		select {
		case req := <-rt.mountCh:
			mountedKinds[req.Kind] = req
		case <-deadline:
			t.Fatalf("timed out waiting for 3 MountUI calls, got %d: %+v", len(mountedKinds), mountedKinds)
		}
	}
	if got := mountedKinds[pluginapi.UISlotPanel].SessionID; got != "sess-1" {
		t.Fatalf("expected panel MountUI SessionID=sess-1, got %q", got)
	}
	if len(*wvs) != 0 {
		t.Fatalf("expected 0 WebViews created for declarative large slots, got %d", len(*wvs))
	}

	// 4. 模拟插件通过 ui.publish 推送三份声明式大表面文档，验证零重建原地呈现且可交互回传动作。
	surfaces.SetSurfaces([]pluginsurface.Surface{
		{
			Owner: pluginID, OwnerName: "零 HTML 演示", Generation: "inst-gen-1",
			SurfaceID: pageKey, SlotID: "main", Revision: 1,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				Slot:          uischema.SlotPage,
				ID:            "main",
				Title:         "声明式主舞台",
				Nodes: []uischema.Node{
					{Kind: uischema.NodeHeading, Text: "状态概览", Level: 2},
					{Kind: uischema.NodeButton, ID: "run_now", Label: "立即执行", Style: uischema.StylePrimary},
				},
			},
		},
		{
			Owner: pluginID, OwnerName: "零 HTML 演示", Generation: "inst-gen-1",
			SurfaceID: panelKey, SlotID: "side", SessionID: "sess-1", Revision: 1,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				Slot:          uischema.SlotPanel,
				ID:            "side",
				Title:         "声明式右侧栏",
				Nodes:         []uischema.Node{{Kind: uischema.NodeText, Text: "面板正文已加载"}},
			},
		},
		{
			Owner: pluginID, OwnerName: "零 HTML 演示", Generation: "inst-gen-1",
			SurfaceID: externalSlotKey(pluginID, "cfg"), SlotID: "cfg", Revision: 1,
			Document: uischema.Document{
				SchemaVersion: uischema.SchemaVersion,
				Slot:          uischema.SlotSettings,
				ID:            "cfg",
				Title:         "声明式设置项",
				Nodes:         []uischema.Node{{Kind: uischema.NodeText, Text: "无需 HTML 即可渲染设置"}},
			},
		},
	})
	tt.Frame()
	tt.Frame()

	for _, want := range []string{"声明式主舞台", "状态概览", "立即执行", "面板正文已加载", "无需 HTML 即可渲染设置"} {
		if !tt.HasText(want) {
			t.Fatalf("expected declarative text %q, got texts=%v", want, tt.Texts())
		}
	}
	if err := tt.Click("立即执行"); err != nil {
		t.Fatalf("click declarative page button failed: %v", err)
	}
	if len(dispatched) != 1 || dispatched[0].ActionID != "run_now" || dispatched[0].Slot != uischema.SlotPage {
		t.Fatalf("unexpected dispatched page action: %+v", dispatched)
	}
	if len(*wvs) != 0 {
		t.Fatalf("expected 0 WebViews after full declarative interaction, got %d", len(*wvs))
	}

	// 5. 关闭声明式 panel 标签页必须异步派发 UnmountUI，以便 onDemand 插件正常空闲回收。
	adapter.CleanupPanelTab(7, panelKey)
	select {
	case body := <-unmountCh:
		if body.SurfaceID != panelKey || body.Reason != "panel_closed" {
			t.Fatalf("unexpected UnmountUI body: %+v", body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected CleanupPanelTab on declarative panel to send UnmountUI")
	}
}

func TestValidateBuiltinViewBindingsAllowsDeclarativeLargeSlot(t *testing.T) {
	mgr, _, _ := newTestHarness(t)
	cat := []ExternalSlotEntry{
		{
			PluginID: "plume.decl-builtin",
			Origin:   "builtin",
			Slot: pluginapi.UISlotDecl{
				Kind:         pluginapi.UISlotPage,
				ID:           "board",
				Title:        "看板",
				Presentation: pluginapi.PresentationDeclarative,
			},
		},
	}
	if err := mgr.ValidateBuiltinViewBindings(cat); err != nil {
		t.Fatalf("ValidateBuiltinViewBindings should accept builtin declarative page without hardcoded native view: %v", err)
	}
}
