// view_cache_test.go 验证外部声明式侧栏底槽按钮随插件目录变更即时响应式增删。
package pluginui

import (
	"sync"
	"sync/atomic"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/pluginui/htmlhost"
	"plume/internal/app/state"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func TestExternalUIAdapterFooterButtonsReactToCatalogChanges(t *testing.T) {
	const (
		pluginID = "com.plumeai.skin-studio"
		slotID   = "footer"
		title    = "换肤工坊"
	)

	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{})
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
	adapter.CleanupPlugin(pluginID, htmlhost.UnmountAllMountSeq)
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

func TestExternalUIAdapterConcurrentTSXHostStopLifecycle(t *testing.T) {
	mgr := htmlhost.NewManager(htmlhost.ManagerConfig{})
	defer mgr.Close()

	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:  mgr,
		Surfaces: pluginsurface.NewState(nil),
	})
	defer adapter.CloseTSXHost()

	stopCh := make(chan struct{})
	var bg sync.WaitGroup
	for worker := range 4 {
		bg.Go(func() {
			var gen uint64 = uint64(worker + 1)
			for {
				select {
				case <-stopCh:
					return
				default:
					adapter.OnPluginInstanceStopped("com.acme.demo", gen)
					_ = adapter.IsAnyPluginSurfaceAlive("com.acme.demo", "g1", "ext:com.acme.demo:page")
					gen++
				}
			}
		})
	}

	for range 25 {
		if ctrl := adapter.ensureTSXHost(); ctrl == nil {
			t.Fatal("ensureTSXHost 应返回非空控制器")
		}
		adapter.CloseTSXHost()
	}
	close(stopCh)
	bg.Wait()
}
