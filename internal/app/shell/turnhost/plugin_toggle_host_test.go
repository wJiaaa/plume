// plugin_toggle_host_test.go 验证 turnhost 仅在显式提供 SetPluginEnabled 契约时暴露插件市场启停能力，并正确转发与失效快照缓存。
package turnhost

import (
	"errors"
	"testing"

	"plume/internal/app/shell/turnhost/marketops"
	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/infra/locales"
)

func TestBuildPluginHubOpsToggleContract(t *testing.T) {
	t.Run("unset host omits toggle callback instead of faking steward error", func(t *testing.T) {
		app := &state.App{}
		ops := buildPluginHubOps(app, &Host{}, marketops.Deps{}, func() {})
		if ops.OnTogglePlugin != nil {
			t.Fatal("未提供 Host.SetPluginEnabled 时，OnTogglePlugin 必须保持 nil 以隐藏不可用开关")
		}
	})

	t.Run("wired host forwards toggle, invalidates cache, and propagates real errors", func(t *testing.T) {
		app := &state.App{}
		var gotID string
		var gotEnabled bool
		var nextErr error
		notifyCount := 0

		ops := buildPluginHubOps(app, &Host{
			ExtensionOps: ExtensionOps{
				SetPluginEnabled: func(pluginID string, enabled bool) error {
					gotID, gotEnabled = pluginID, enabled
					return nextErr
				},
			},
		}, marketops.Deps{}, func() { notifyCount++ })
		if ops.OnTogglePlugin == nil {
			t.Fatal("提供 Host.SetPluginEnabled 时应挂载 OnTogglePlugin")
		}

		genBefore := app.AgentRuntime.ExtHubCacheGen
		if err := ops.OnTogglePlugin("com.plumeai.acp", false); err != nil {
			t.Fatalf("期望启停成功，got=%v", err)
		}
		if gotID != "com.plumeai.acp" || gotEnabled {
			t.Fatalf("期望透传 (com.plumeai.acp, false)，got=(%q, %v)", gotID, gotEnabled)
		}
		if app.AgentRuntime.ExtHubCacheGen <= genBefore {
			t.Fatalf("切换成功后应递增 ExtHubCacheGen 失效缓存，before=%d after=%d", genBefore, app.AgentRuntime.ExtHubCacheGen)
		}
		if notifyCount != 1 {
			t.Fatalf("切换成功后应触发 1 次通知，got=%d", notifyCount)
		}

		wantErr := errors.New("plugin runtime unavailable")
		nextErr = wantErr
		genBeforeErr := app.AgentRuntime.ExtHubCacheGen
		err := ops.OnTogglePlugin("com.plumeai.acp", true)
		if !errors.Is(err, wantErr) {
			t.Fatalf("底层报错必须原样透传，want=%v got=%v", wantErr, err)
		}
		if app.AgentRuntime.ExtHubCacheGen != genBeforeErr || notifyCount != 1 {
			t.Fatalf("底层失败时不应错误刷新缓存或通知，gen=%d->%d notify=%d", genBeforeErr, app.AgentRuntime.ExtHubCacheGen, notifyCount)
		}
	})
}

func TestBuildPluginHubOpsToolsPinnedContract(t *testing.T) {
	t.Run("unset host omits pin callback", func(t *testing.T) {
		ops := buildPluginHubOps(&state.App{}, &Host{}, marketops.Deps{}, func() {})
		if ops.OnSetPluginToolsPinned != nil {
			t.Fatal("未提供 Host.SetPluginToolsPinned 时，OnSetPluginToolsPinned 必须保持 nil")
		}
	})

	t.Run("wired host forwards pin toggle, invalidates cache, and propagates errors", func(t *testing.T) {
		app := &state.App{}
		var gotID string
		var gotPinned bool
		var nextErr error
		notifyCount := 0

		ops := buildPluginHubOps(app, &Host{
			ExtensionOps: ExtensionOps{
				SetPluginToolsPinned: func(pluginID string, pinned bool) error {
					gotID, gotPinned = pluginID, pinned
					return nextErr
				},
			},
		}, marketops.Deps{}, func() { notifyCount++ })
		if ops.OnSetPluginToolsPinned == nil {
			t.Fatal("提供 Host.SetPluginToolsPinned 时应挂载 OnSetPluginToolsPinned")
		}

		genBefore := app.AgentRuntime.ExtHubCacheGen
		if err := ops.OnSetPluginToolsPinned("com.acme.draw", true); err != nil {
			t.Fatalf("期望常驻切换成功，got=%v", err)
		}
		if gotID != "com.acme.draw" || !gotPinned {
			t.Fatalf("期望透传 (com.acme.draw, true)，got=(%q, %v)", gotID, gotPinned)
		}
		if app.AgentRuntime.ExtHubCacheGen <= genBefore || notifyCount != 1 {
			t.Fatalf("常驻切换成功后应刷新缓存与通知：gen=%d->%d notify=%d", genBefore, app.AgentRuntime.ExtHubCacheGen, notifyCount)
		}

		wantErr := errors.New("plugin runtime unavailable")
		nextErr = wantErr
		genBeforeErr := app.AgentRuntime.ExtHubCacheGen
		if err := ops.OnSetPluginToolsPinned("com.acme.draw", false); !errors.Is(err, wantErr) {
			t.Fatalf("底层报错必须原样透传，want=%v got=%v", wantErr, err)
		}
		if app.AgentRuntime.ExtHubCacheGen != genBeforeErr || notifyCount != 1 {
			t.Fatalf("底层失败时不应错误刷新缓存或通知：gen=%d->%d notify=%d", genBeforeErr, app.AgentRuntime.ExtHubCacheGen, notifyCount)
		}
	})
}

func TestUninstalledMarketCmdKEntriesFiltersAndOpensDetail(t *testing.T) {
	app := &state.App{}
	app.AgentRuntime.ExtensionsHub.EnsureInit()
	app.AgentRuntime.ExtensionsHub.Market.Catalog = coremarket.CatalogSnapshot{
		Loaded: true,
		Entries: []coremarket.Entry{
			{
				ID:          "com.plumeai.gallery",
				Kind:        coremarket.KindPlugin,
				Name:        "画廊",
				Description: "媒体作品画廊",
				BuildURL:    "https://example.invalid/gallery.tar.gz",
				BuildSHA256: "abc",
			},
			{
				ID:          "com.plumeai.ssh",
				Kind:        coremarket.KindPlugin,
				Name:        "SSH",
				BuildURL:    "https://example.invalid/ssh.tar.gz",
				BuildSHA256: "def",
			},
			{
				ID:          "com.plumeai.local-only",
				Kind:        coremarket.KindPlugin,
				Name:        "Local",
				BuildURL:    "https://example.invalid/local.tar.gz",
				BuildSHA256: "ghi",
			},
			{
				ID:          "com.third.party",
				Kind:        coremarket.KindPlugin,
				Name:        "Third Party",
				SourceID:    "custom-src",
				BuildURL:    "https://example.invalid/third.tar.gz",
				BuildSHA256: "jkl",
			},
			{
				ID:   "com.plumeai.skill-pack",
				Kind: coremarket.KindSkill,
				Name: "Skill Pack",
			},
		},
		Installed: map[string]coremarket.InstalledItem{
			"com.plumeai.ssh": {ID: "com.plumeai.ssh", Kind: coremarket.KindPlugin},
		},
	}
	th := &Host{
		ExtensionOps: ExtensionOps{
			InstalledPluginMeta: func() map[string]stateext.InstalledPluginMeta {
				return map[string]stateext.InstalledPluginMeta{
					"com.plumeai.local-only": {ID: "com.plumeai.local-only"},
				}
			},
		},
	}

	entries := UninstalledMarketCmdKEntries(app, th, locales.In("zh-Hans"))
	if len(entries) != 1 || entries[0].ID != "market-com.plumeai.gallery" {
		t.Fatalf("应仅返回未安装的官方市场插件，got=%+v", entries)
	}
	entries[0].Run()
	if !app.AgentRuntime.SidebarNav.IsExtensions() ||
		app.AgentRuntime.ExtensionsHub.ActiveTab != stateext.TabPlugins ||
		app.AgentRuntime.ExtensionsHub.Market.FocusedEntryID != "com.plumeai.gallery" {
		t.Fatalf("执行跳转后应进入插件市场详情页：ext=%v tab=%q focused=%q",
			app.AgentRuntime.SidebarNav.IsExtensions(),
			app.AgentRuntime.ExtensionsHub.ActiveTab,
			app.AgentRuntime.ExtensionsHub.Market.FocusedEntryID)
	}
}
