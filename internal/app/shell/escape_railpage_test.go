// escape_railpage_test.go 验证插件独立页（含浮层、聚焦终端与后退返航）及插件市场页的 Escape/后退导航契约。
package shell

import (
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/pluginui"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/app/state/kit"
)

// TestEscapeProtectedByOverlayOnContractRailPage 验证独立页存在主窗浮层时 Escape 被保护不直接退出独立页，
// 浮层关闭后再按 Escape 正常返回主聊天视图。
func TestEscapeProtectedByOverlayOnContractRailPage(t *testing.T) {
	h := newHarness(t)
	pageKey := "ext:plume.test-rail-overlay:home"
	h.app.extUI = pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{
		Surfaces: h.app.PluginSurfaces,
		CatalogFn: func() []pluginui.ExternalSlotEntry {
			return []pluginui.ExternalSlotEntry{{
				PluginID:    "plume.test-rail-overlay",
				DisplayName: "测试独立页",
				Generation:  "g1",
				Slot: pluginapi.UISlotDecl{
					Kind:  pluginapi.UISlotPage,
					ID:    "home",
					Title: "测试独立页",
				},
			}}
		},
	})
	h.app.actions.OpenRailPage(pageKey)
	h.app.MainWindow().NotifyOpen = true
	h.app.Signals.Notify()
	h.settle()

	if !h.app.hasAnyOverlayOpen() {
		t.Fatal("主窗浮层打开时 hasAnyOverlayOpen 应返回 true")
	}

	// 浮层打开期间按 Escape，必须保留在独立页中。
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.MainWindow().ActivePluginRailPage != pageKey {
		t.Fatalf("浮层打开期间按 Escape 不得退出独立页，got=%q", h.app.MainWindow().ActivePluginRailPage)
	}

	// 浮层关闭后再按 Escape，应正常退出独立页。
	h.app.MainWindow().NotifyOpen = false
	h.app.Signals.Notify()
	h.settle()
	if h.app.hasAnyOverlayOpen() {
		t.Fatal("浮层关闭后 hasAnyOverlayOpen 应返回 false")
	}
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.MainWindow().ActivePluginRailPage != "" {
		t.Fatalf("浮层关闭后按 Escape 应退出独立页，got=%q", h.app.MainWindow().ActivePluginRailPage)
	}
}

// TestEscapeAndBackNavigationAcrossRailPageTerminalAndMarket 验证独立页内聚焦终端保护 Escape/后退键、
// 失焦后可由后退键返航，以及插件市场按 Escape 逐层退出详情页与市场页（搜索聚焦时保护）。
func TestEscapeAndBackNavigationAcrossRailPageTerminalAndMarket(t *testing.T) {
	h := newHarness(t)
	pageKey := "ext:plume.test-ssh:home"
	mgr := pluginui.NewManager(pluginui.ManagerConfig{
		OnInvalidate: func() { h.app.Signals.Notify(kit.DomainPlugins) },
	})
	t.Cleanup(mgr.Close)
	h.app.extUI = pluginui.NewExternalUIAdapter(pluginui.ExternalUIAdapterConfig{
		Manager:  mgr,
		Surfaces: h.app.PluginSurfaces,
		CatalogFn: func() []pluginui.ExternalSlotEntry {
			return []pluginui.ExternalSlotEntry{{
				PluginID:    "plume.test-ssh",
				DisplayName: "SSH",
				Generation:  "g1",
				Slot: pluginapi.UISlotDecl{
					Kind:  pluginapi.UISlotPage,
					ID:    "home",
					Title: "SSH",
				},
			}}
		},
	})
	h.app.actions.OpenRailPage(pageKey)
	mgr.SetTerminalFocus(pageKey, true)
	h.app.Signals.Notify()
	h.settle()

	// 终端聚焦时按 Escape 或后退键均不得把用户踢出独立页。
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.MainWindow().ActivePluginRailPage != pageKey {
		t.Fatalf("终端聚焦期间按 Escape 不得退出独立页，got=%q", h.app.MainWindow().ActivePluginRailPage)
	}
	pressBack := func() {
		if runtime.GOOS == "darwin" {
			h.tester.Key(ui.Cmd, ui.KeyBracketLeft)
		} else {
			h.tester.Key(ui.Alt, ui.KeyLeft)
		}
		h.settle()
	}
	pressBack()
	if h.app.MainWindow().ActivePluginRailPage != pageKey {
		t.Fatalf("终端聚焦期间按后退键不得退出独立页，got=%q", h.app.MainWindow().ActivePluginRailPage)
	}

	// 终端失焦后，按后退键可直接退出独立页返回聊天。
	mgr.SetTerminalFocus(pageKey, false)
	h.app.Signals.Notify()
	h.settle()
	pressBack()
	if h.app.MainWindow().ActivePluginRailPage != "" {
		t.Fatalf("终端失焦后按后退键应退出独立页，got=%q", h.app.MainWindow().ActivePluginRailPage)
	}

	// 切入插件市场并打开条目详情页：搜索聚焦时不退出；失焦后第一次 Escape 关闭详情，第二次退出市场。
	h.app.AgentRuntime.SidebarNav.SwitchTo(stateext.PageExtensions)
	h.app.AgentRuntime.ExtensionsHub.SetTab(stateext.TabPlugins)
	h.app.AgentRuntime.ExtensionsHub.Market.OpenDetail("com.plumeai.demo")
	*h.app.AgentRuntime.ExtensionsHub.FocusFieldPtr(stateext.TabPlugins) = stateext.SearchFocusTag(stateext.TabPlugins)
	h.app.Signals.Notify()
	h.settle()

	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if !h.app.AgentRuntime.SidebarNav.IsExtensions() || h.app.AgentRuntime.ExtensionsHub.Market.FocusedEntryID != "com.plumeai.demo" {
		t.Fatalf("市场搜索框聚焦期间按 Escape 不得退出详情或市场页")
	}

	*h.app.AgentRuntime.ExtensionsHub.FocusFieldPtr(stateext.TabPlugins) = ""
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if !h.app.AgentRuntime.SidebarNav.IsExtensions() || h.app.AgentRuntime.ExtensionsHub.Market.FocusedEntryID != "" {
		t.Fatalf("第一次按 Escape 应退出详情页并留在市场列表：inExt=%v focused=%q",
			h.app.AgentRuntime.SidebarNav.IsExtensions(), h.app.AgentRuntime.ExtensionsHub.Market.FocusedEntryID)
	}

	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if h.app.AgentRuntime.SidebarNav.IsExtensions() {
		t.Fatal("第二次按 Escape 应退出插件市场返回主对话")
	}
}
