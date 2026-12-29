// visible_cards_cache_test.go 验证可见卡片同步的目录版本缓存命中、零变更短路与插件停用失效回收。
package actions

import (
	"context"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/pluginui/htmlhost"
	pluginruntime "plume/internal/plugin/runtime"
)

func TestVisibleCardsSyncCacheAndCatalogInvalidation(t *testing.T) {
	dataDir := t.TempDir()
	app, rt, _ := newTestAppWithSerialUI(t, dataDir)
	pluginRT := pluginruntime.NewWithOptions(dataDir, rt.Dispatch, func(string) bool { return true })
	t.Cleanup(func() { _ = pluginRT.Close(context.Background()) })

	manifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              "plume.card-cache-probe",
		DisplayName:     "Card Cache Probe",
		Version:         "1.0.0",
		API:             pluginapi.V2_15Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		UISlots: []pluginapi.UISlotDecl{
			{Kind: pluginapi.UISlotToolCard, ID: "tool-card", Title: "Card"},
			{Kind: pluginapi.UISlotCodeBlock, ID: "code-card", Title: "Code"},
		},
	}
	if err := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest:  manifest,
		RunStream: serveSimplePluginStream(manifest.ID, manifest.Version, nil, nil, nil),
	}); err != nil {
		t.Fatalf("RegisterTestInProcessPlugin: %v", err)
	}
	if err := pluginRT.RefreshAndSync(context.Background()); err != nil {
		t.Fatalf("RefreshAndSync: %v", err)
	}

	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{Runtime: pluginRT})
	t.Cleanup(mgr.Close)

	h := New(Deps{
		App:         app,
		RT:          rt,
		PluginRT:    func() *pluginruntime.Runtime { return pluginRT },
		PluginUIMgr: func() *htmlhost.Manager { return mgr },
	})
	defer h.Close()

	// 1. 首次同步写入目录与窗格缓存，后续相同输入直接命中缓存且保持 visibleCards 稳定。
	h.RecordVisiblePluginCodeBlock("primary", "blk-1")
	h.SyncVisiblePluginCards("primary", "sess-1", VisibleCards{
		CallIDs: map[string]struct{}{"call-1": {}},
	})
	firstMap := h.visibleCards["primary"]
	if len(firstMap) != 2 {
		t.Fatalf("首次同步应记录 2 个可见卡片表面，实际=%v", firstMap)
	}
	if len(h.frameCodeBlocks["primary"]) != 0 {
		t.Fatal("同步后必须清空 frameCodeBlocks")
	}

	h.RecordVisiblePluginCodeBlock("primary", "blk-1")
	h.SyncVisiblePluginCards("primary", "sess-1", VisibleCards{
		CallIDs: map[string]struct{}{"call-1": {}},
	})
	if len(h.frameCodeBlocks["primary"]) != 0 {
		t.Fatal("缓存命中短路时仍必须消费并清空 frameCodeBlocks")
	}
	if len(h.visibleCards["primary"]) != 2 {
		t.Fatalf("重复相同输入不应丢失已记录表面，实际=%v", h.visibleCards["primary"])
	}

	// 2. 停用插件后 CatalogVersion 递增，即使窗格仍传入相同 call-1 也必须失效缓存并回收旧表面。
	if err := pluginRT.SetPluginEnabled(context.Background(), manifest.ID, false); err != nil {
		t.Fatalf("SetPluginEnabled(false): %v", err)
	}
	h.SyncVisiblePluginCards("primary", "sess-1", VisibleCards{
		CallIDs: map[string]struct{}{"call-1": {}},
	})
	if _, exists := h.visibleCards["primary"]; exists {
		t.Fatalf("插件停用后应清空失效的可见卡片记录，实际=%v", h.visibleCards["primary"])
	}
}
