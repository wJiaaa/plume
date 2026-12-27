// view_cache_test.go 验证宿主托管的原生视图快照缓存跨切页卸载重挂复用、窗口/代际隔离以及停用与关闭清空契约。
package pluginui

import (
	"sync/atomic"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func TestManagerViewCacheReusesAcrossRemountAndClearsOnLifecycle(t *testing.T) {
	mgr := NewManager(ManagerConfig{})
	defer mgr.Close()

	nvCtx := NativeViewContext{
		PluginID:   "plume.ops",
		Generation: "g1",
		SlotID:     "ops",
		SurfaceID:  "ext:plume.ops:ops",
		Slot:       pluginapi.UISlotPage,
		WindowID:   "win-main",
		Shown:      true,
	}
	seq1, ok := mgr.EnsureNativeViewMounted(nvCtx)
	if !ok {
		t.Fatal("首次挂载原生视图应成功")
	}
	view1 := mgr.buildNativeView(nvCtx, seq1, nil, nil)
	if view1.Cache == nil {
		t.Fatal("Manager 构造的原生视图必须绑定宿主 ViewCache")
	}
	view1.Cache.Save("ops-ws", "cached-snap-v1")

	// 模拟切页卸载后再重挂：相同 (PluginID, Generation, WindowID) 必须命中快照。
	if !mgr.ReleaseNativeViewMount(nvCtx.SurfaceID, seq1, "tab_switch") {
		t.Fatal("卸载首次挂载实例应成功")
	}
	seq2, ok := mgr.EnsureNativeViewMounted(nvCtx)
	if !ok {
		t.Fatal("重挂原生视图应成功")
	}
	view2 := mgr.buildNativeView(nvCtx, seq2, nil, nil)
	got, found := view2.Cache.Load("ops-ws")
	if !found || got != "cached-snap-v1" {
		t.Fatalf("切页重挂后应命中宿主快照缓存，got=%v found=%v", got, found)
	}

	// 不同窗口与不同代际必须严格隔离，绝不串用。
	otherWin := mgr.bindViewCache("plume.ops", "g1", "win-secondary")
	if _, hit := otherWin.Load("ops-ws"); hit {
		t.Fatal("不同 WindowID 不得共享同一快照缓存")
	}
	otherGen := mgr.bindViewCache("plume.ops", "g2", "win-main")
	if _, hit := otherGen.Load("ops-ws"); hit {
		t.Fatal("不同插件 Generation 不得命中旧代际快照")
	}

	// 其他插件的快照不受 ClearNativeMounts / UnmountPlugin 误伤。
	otherPlugin := mgr.bindViewCache("plume.bots", "g1", "win-main")
	otherPlugin.Save("bots-ws", "bots-snap")

	mgr.ClearNativeMounts("plume.ops", 0, 0)
	if _, hit := view2.Cache.Load("ops-ws"); hit {
		t.Fatal("ClearNativeMounts 后必须清空该插件的视图快照缓存")
	}
	if val, hit := otherPlugin.Load("bots-ws"); !hit || val != "bots-snap" {
		t.Fatalf("清理 plume.ops 不得误伤其他插件快照，got=%v hit=%v", val, hit)
	}

	mgr.UnmountPlugin("plume.bots", UnmountAllMountSeq)
	if _, hit := otherPlugin.Load("bots-ws"); hit {
		t.Fatal("UnmountPlugin 后必须清空该插件的视图快照缓存")
	}

	// Close 后缓存清空且拒绝写入。
	otherPlugin.Save("bots-ws", "before-close")
	mgr.Close()
	if _, hit := otherPlugin.Load("bots-ws"); hit {
		t.Fatal("Manager.Close 后必须清空全部快照缓存")
	}
	otherPlugin.Save("bots-ws", "after-close")
	if _, hit := otherPlugin.Load("bots-ws"); hit {
		t.Fatal("Manager.Close 后不得再写入快照缓存")
	}

	// 核验独立的内存测试缓存也能正常读写删。
	mem := pluginsurface.NewMemoryViewCache()
	mem.Save("k", 42)
	if v, ok := mem.Load("k"); !ok || v != 42 {
		t.Fatalf("NewMemoryViewCache 读回失败: v=%v ok=%v", v, ok)
	}
	mem.Save("k", nil)
	if _, ok := mem.Load("k"); ok {
		t.Fatal("写入 nil 应删除对应缓存键")
	}
}

func TestExternalUIAdapterFooterButtonsReactToCatalogChanges(t *testing.T) {
	const (
		pluginID = "com.plumeai.skin-studio"
		slotID   = "footer"
		title    = "换肤工坊"
	)

	mgr := NewManager(ManagerConfig{})
	defer mgr.Close()

	var catalogVer atomic.Uint64
	var entries []ExternalSlotEntry

	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:          mgr,
		Surfaces:         pluginsurface.NewState(nil),
		CatalogVersionFn: catalogVer.Load,
		CatalogFn: func() []ExternalSlotEntry {
			return append([]ExternalSlotEntry(nil), entries...)
		},
	})
	appState := &state.App{}
	adapter.BindNativeSlotsForApp(appState, nil, nil)

	pal := theme.Compute(false, s.Color{}, 50)
	tt := ui.NewTesterWith(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Row().Key("footer-react-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.End)).Children(func() {
			adapter.BuildFooterPluginButtons("main-")
		})
	}, 400, 120, ui.TesterOptions{
		Preferences:  ui.Preferences{ReduceMotion: true},
		ReduceMotion: true,
	})
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 1. 冷启动首帧外部插件尚未扫描就绪，底栏不应存在换肤工坊按钮。
	if _, ok := tt.Find(title); ok {
		t.Fatalf("首帧空目录不应渲染底槽按钮 %q", title)
	}

	// 2. 模拟 StartAsync 完成外部插件发现并发布目录变更（无活跃弹窗/浮层）。
	entries = []ExternalSlotEntry{{
		PluginID:    pluginID,
		Origin:      "local",
		DisplayName: title,
		Generation:  "g1",
		Slot: pluginapi.UISlotDecl{
			Kind:        pluginapi.UISlotSidebarFooter,
			ID:          slotID,
			Title:       title,
			Icon:        "palette",
			ModalSlotID: "studio",
			Order:       10,
		},
	}}
	catalogVer.Add(1)
	adapter.InvalidateCatalogCache()
	adapter.ReconcileNativeSlots()
	appState.PluginsSignals().BumpCatalog()
	tt.Frame()

	if _, ok := tt.Find(title); !ok {
		t.Fatalf("外部插件异步加载并触发 BumpCatalog 后，侧栏底槽应立即渲染按钮 %q", title)
	}

	// 3. 模拟在未打开悬停浮层或模态窗的情况下停用插件，按钮应即时消失。
	entries = nil
	catalogVer.Add(1)
	adapter.CleanupPlugin(pluginID, UnmountAllMountSeq)
	adapter.ReconcileNativeSlots()
	appState.PluginsSignals().BumpCatalog()
	tt.Frame()

	if _, ok := tt.Find(title); ok {
		t.Fatalf("插件停用并触发 BumpCatalog 后，侧栏底槽按钮 %q 应立即移除", title)
	}
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 || len(tt.OwnedWrites()) != 0 {
		t.Fatalf("侧栏底槽响应式检查异常：untracked=%v static=%v writes=%v", tt.Untracked(), tt.StaticEffects(), tt.OwnedWrites())
	}
}
