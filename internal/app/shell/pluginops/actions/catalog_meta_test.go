// catalog_meta_test.go 验证 mapPluginOverview 按清单声明取分类与图标，外部插件未声明图标时复用官方品牌 SVG。
package actions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/turnhost"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/ui/tokens/icons"
)

func TestMapPluginOverviewResolvesExternalBrandIcons(t *testing.T) {
	cases := []struct {
		id, name, origin string
		want             kit.ModelBrand
	}{
		{"antigravity-acp", "Antigravity (ACP)", "market", kit.BrandAntigravity},
		{"codex-cli", "Codex CLI", "market", kit.BrandOpenAI},
		{"gemini-cli-acp", "Gemini CLI (ACP)", "local", kit.BrandGemini},
		{"kiro-cli-acp", "Kiro CLI (ACP)", "market", kit.BrandKiro},
		{"opencode-acp", "OpenCode (ACP)", "env", kit.BrandOpenCode},
		{"pi-coding-agent", "Pi Coding Agent", "market", kit.BrandPi},
		{"qwen-code-acp", "Qwen Code (ACP)", "market", kit.BrandQwen},
		{"chatgpt-subscription", "ChatGPT 订阅", "market", kit.BrandOpenAI},
	}
	for _, tc := range cases {
		ov := mapPluginOverview(pluginruntime.PluginEntry{
			ID:     tc.id,
			Name:   tc.name,
			Origin: tc.origin,
		}, nil, false)
		wantSVG := kit.BrandMarks[tc.want].SVG
		if ov.Icon != wantSVG {
			t.Fatalf("外部插件 (%q, %q) 应命中品牌 %q 的 SVG，got=%v want=%v", tc.id, tc.name, tc.want, ov.Icon, wantSVG)
		}
	}

	unknown := mapPluginOverview(pluginruntime.PluginEntry{
		ID:     "acme.custom-tool",
		Name:   "Custom Utility",
		Origin: "local",
	}, nil, false)
	if unknown.Icon != nil {
		t.Fatalf("未知外部插件不应错误命中品牌 SVG，got=%v", unknown.Icon)
	}

	declared := mapPluginOverview(pluginruntime.PluginEntry{
		ID:     "codex-cli",
		Name:   "Codex CLI",
		Origin: "market",
		Icon:   "terminal",
	}, nil, false)
	if declared.Icon != icons.Terminal {
		t.Fatalf("外部插件清单声明了图标时应优先用声明的图标，got=%v", declared.Icon)
	}
}

func TestMapPluginOverviewReadsManifestCategoryAndIcon(t *testing.T) {
	builtin := mapPluginOverview(pluginruntime.PluginEntry{
		ID:       "plume.browser",
		Name:     "Browser",
		Origin:   "builtin",
		Category: pluginapi.CategoryWorkspace,
		Icon:     "globe",
	}, nil, false)
	if builtin.Icon != icons.Globe || builtin.Category != stateplugins.CategoryWorkspace {
		t.Fatalf("内置插件应使用清单声明的分类与图标，got category=%q icon=%v", builtin.Category, builtin.Icon)
	}

	bare := mapPluginOverview(pluginruntime.PluginEntry{
		ID:       "plume.bare",
		Name:     "Bare",
		Origin:   "builtin",
		Category: "tools",
		Icon:     "no-such-icon",
	}, nil, false)
	if bare.Icon != nil || bare.Category != stateplugins.CategoryExtension {
		t.Fatalf("未知分类与未登记图标应回落到 extension 与空图标，got category=%q icon=%v", bare.Category, bare.Icon)
	}
}

func TestSetPluginToolsPinnedSyncsRuntimeExtHubAndUntrackedReads(t *testing.T) {
	dataDir := t.TempDir()
	platform := runtime.GOOS + "-" + runtime.GOARCH
	localDir := filepath.Join(dataDir, "local-plugins", "com.acme.draw")
	if err := os.MkdirAll(filepath.Join(localDir, "bin", platform), 0o700); err != nil {
		t.Fatalf("mkdir local plugin: %v", err)
	}
	stubBytes := []byte("stub\n")
	stubSum := sha256.Sum256(stubBytes)
	if err := os.WriteFile(filepath.Join(localDir, "bin", platform, "plugin"), stubBytes, 0o700); err != nil {
		t.Fatalf("write stub binary: %v", err)
	}
	manifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "com.acme.draw",
		DisplayName:     "Acme Draw",
		Version:         "0.1.0",
		API:             pluginapi.V2_15Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Artifacts: map[string]pluginapi.Artifact{
			platform: {
				Path:   "bin/" + platform + "/plugin",
				SHA256: hex.EncodeToString(stubSum[:]),
				Size:   int64(len(stubBytes)),
			},
		},
		Activation: pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		Tools: []pluginapi.ToolDef{{
			Name:        "draw",
			Description: "draw image",
			InputSchema: json.RawMessage(`{"type":"object"}`),
		}},
	}
	manifestJSON, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(localDir, "manifest.json"), manifestJSON, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	app, rt, _ := newTestAppWithSerialUI(t, dataDir)
	pluginRT := pluginruntime.NewWithOptions(dataDir, rt.Dispatch, func(string) bool { return true })
	t.Cleanup(func() { _ = pluginRT.Close(context.Background()) })
	if err := pluginRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}

	h := New(Deps{
		App:      app,
		RT:       rt,
		PluginRT: func() *pluginruntime.Runtime { return pluginRT },
	})
	defer h.Close()

	catBefore := ui.Untrack(func() uint64 { return app.PluginsSignals().WatchCatalog() })
	hubBefore := ui.Untrack(func() uint64 { return app.PluginsSignals().WatchExtHub() })
	genBefore := turnhost.ExtensionsHubCacheGen()

	if err := h.SetPluginToolsPinned("com.acme.draw", true); err != nil {
		t.Fatalf("SetPluginToolsPinned(true) failed: %v", err)
	}
	if !rt.Config().IsPluginToolsPinned("com.acme.draw") {
		t.Fatal("SetPluginToolsPinned(true) 后 RuntimeConfig.IsPluginToolsPinned 应立即为 true")
	}
	if got := ui.Untrack(func() uint64 { return app.PluginsSignals().WatchCatalog() }); got <= catBefore {
		t.Fatalf("SetPluginToolsPinned 应推进 CatalogRev：before=%d after=%d", catBefore, got)
	}
	if got := turnhost.ExtensionsHubCacheGen(); got <= genBefore {
		t.Fatalf("SetPluginToolsPinned 应失效扩展中心缓存：before=%d after=%d", genBefore, got)
	}
	if got := ui.Untrack(func() uint64 { return app.PluginsSignals().WatchExtHub() }); got <= hubBefore {
		t.Fatalf("SetPluginToolsPinned 应同步推进 ExtHubRev：before=%d after=%d", hubBefore, got)
	}

	// 在 MyGo 非追踪渲染上下文中读取 PluginCatalog 与 InstalledPluginMetaMap，必须保持零 Untracked 违例。
	var gotCatPinned, gotMetaPinned bool
	var gotCatToolCount, gotMetaToolCount int
	tester := ui.NewTester(func() {
		for _, item := range h.PluginCatalog(locales.In("zh-Hans")) {
			if item.ID == "com.acme.draw" {
				gotCatPinned = item.ToolsPinned
				gotCatToolCount = item.ToolCount
			}
		}
		if meta, ok := h.InstalledPluginMetaMap()["com.acme.draw"]; ok {
			gotMetaPinned = meta.ToolsPinned
			gotMetaToolCount = meta.ToolCount
		}
		ui.Text("probe")
	}, 240, 120)
	tester.Frame()
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("PluginCatalog / InstalledPluginMetaMap 不得触发 Untracked 信号读取: %v", u)
	}
	if !gotCatPinned || gotCatToolCount != 1 {
		t.Fatalf("PluginCatalog 应返回 ToolsPinned=true, ToolCount=1：got pinned=%v tools=%d", gotCatPinned, gotCatToolCount)
	}
	if !gotMetaPinned || gotMetaToolCount != 1 {
		t.Fatalf("InstalledPluginMetaMap 应返回 ToolsPinned=true, ToolCount=1：got pinned=%v tools=%d", gotMetaPinned, gotMetaToolCount)
	}

	// 取消常驻后同步清零运行时快照并再次刷新扩展中心缓存与信号。
	hubBeforeOff := ui.Untrack(func() uint64 { return app.PluginsSignals().WatchExtHub() })
	genBeforeOff := turnhost.ExtensionsHubCacheGen()
	if err := h.SetPluginToolsPinned("com.acme.draw", false); err != nil {
		t.Fatalf("SetPluginToolsPinned(false) failed: %v", err)
	}
	if rt.Config().IsPluginToolsPinned("com.acme.draw") {
		t.Fatal("SetPluginToolsPinned(false) 后 RuntimeConfig.IsPluginToolsPinned 应恢复为 false")
	}
	if got := turnhost.ExtensionsHubCacheGen(); got <= genBeforeOff {
		t.Fatalf("取消常驻后应再次递增 ExtensionsHubCacheGen：before=%d after=%d", genBeforeOff, got)
	}
	if got := ui.Untrack(func() uint64 { return app.PluginsSignals().WatchExtHub() }); got <= hubBeforeOff {
		t.Fatalf("取消常驻后应再次推进 ExtHubRev：before=%d after=%d", hubBeforeOff, got)
	}
}
