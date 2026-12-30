// plugin_lifecycle_boundary_test.go 验证关闭单页、原生浏览器热停用/快速重启用、检视轮询 CAS 单调性、
// 外部只读租约探测不泄露以及应用退出四条职责边界，核对浏览器标签页、页面挂载与目录/设置页/对话可用工具的一致性。
package shell

import (
	"context"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"

	webpage "plume/internal/app/desktop/bridge/web/page"
	webtools "plume/internal/app/desktop/bridge/web/tools"
	panelbrowser "plume/internal/app/panel/browser"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/capext/webhost"
)

func TestPluginLifecycleBoundaryReloadDisableReEnableAndExit(t *testing.T) {
	h := newSplitE2EHarness(t)
	drv := newE2EFakeWebDriver(t)
	drv.setPage("https://boundary.test/p1", "Boundary P1", "BODY_P1")
	drv.setPage("https://boundary.test/p2", "Boundary P2", "BODY_P2")
	pluginRT, webSvc := attachWebSurfacesRuntime(t, h, drv)

	sess := seedTestSession(t, h, "插件职责边界联动验证", nil)
	h.app.sessions.OpenSession(sess.ID)
	waitSessionLoaded(t, h, sess.ID)
	sid := sess.ID

	hasNativeBrowserTool := func() bool {
		reg := h.app.RT.Agent.Registry()
		filter := h.app.RT.Agent.SessionToolFilter()
		for _, def := range reg.DefinitionsForSession(sid, true, filter) {
			if def.Name == webtools.ToolBrowserOpen {
				return true
			}
		}
		return false
	}
	nativeCatalogEnabled := func(pluginID string) bool {
		for _, item := range h.app.actions.PluginCatalog(locales.In("zh-Hans")) {
			if item.ID == pluginID {
				return item.Status == "enabled"
			}
		}
		return false
	}

	// 1. 原生浏览器初始启用，且目录快照、IsPluginEnabled 与对话可用工具三者一致。
	if !nativeCatalogEnabled(panelbrowser.PluginID) || !h.app.actions.IsPluginEnabled(panelbrowser.PluginID) || !hasNativeBrowserTool() {
		t.Fatalf("browser initial state mismatch: catalog=%v enabled=%v tool=%v",
			nativeCatalogEnabled(panelbrowser.PluginID), h.app.actions.IsPluginEnabled(panelbrowser.PluginID), hasNativeBrowserTool())
	}

	// 2. 关闭单页仅清理单页挂载与该页检视，不影响模块启用态与对话工具。
	if err := h.app.actions.OpenURL("https://boundary.test/p1", sid, false); err != nil {
		t.Fatalf("routeOpenURL p1: %v", err)
	}
	var panelTabID int
	h.applyUntil("等待原生浏览器面板打开并创建标签", func() bool {
		h.tester.Frame()
		ids := h.app.panelCtrl.MainTabIDsByKind(statewf.PanelBrowser)
		if len(ids) > 0 && len(webSvc.BrowserManager().ListTabs(sid)) > 0 {
			panelTabID = ids[len(ids)-1]
			return true
		}
		return false
	})
	tabs := webSvc.BrowserManager().ListTabs(sid)
	surfID := h.app.nativeWeb.PanelCtrl().BrowserSurfaceID(panelTabID)
	if !h.app.nativeWeb.PanelCtrl().StartInspect(sid, surfID, tabs[0].ID, 0) {
		t.Fatal("StartInspect(p1) 应成功启动检视轮询")
	}
	_, inspectDone, ok := h.app.nativeWeb.PanelCtrl().InspectPollerSnapshot(sid)
	if !ok || inspectDone == nil {
		t.Fatal("期望检视轮询快照就绪")
	}

	// 关闭单页（经 panelCtrl.Close 触发真实 cleanupPanelTab -> 取消单页检视）：不关闭模块、不移除对话工具。
	h.app.panelCtrl.Close(panelTabID, true)
	h.settle()
	select {
	case <-inspectDone:
	case <-time.After(2 * time.Second):
		t.Fatal("关闭单页后归属该页的检视轮询必须退出")
	}
	if !h.app.actions.IsPluginEnabled(panelbrowser.PluginID) || !hasNativeBrowserTool() {
		t.Fatal("关闭单页不得停用原生浏览器模块或移除对话工具")
	}

	// 3. 重新打开浏览器面板后热停用整模块（含重复停用幂等）：目录、偏好、对话工具、面板与活跃租约全部同步清空。
	if err := h.app.actions.OpenURL("https://boundary.test/p1", sid, false); err != nil {
		t.Fatalf("re-open browser panel before disable: %v", err)
	}
	h.applyUntil("等待停用前浏览器面板恢复挂载", func() bool {
		h.tester.Frame()
		return len(h.app.panelCtrl.MainTabIDsByKind(statewf.PanelBrowser)) > 0 && len(webSvc.BrowserManager().ListTabs(sid)) > 0
	})
	if err := h.app.actions.SetPluginEnabled(panelbrowser.PluginID, false); err != nil {
		t.Fatalf("disable browser: %v", err)
	}
	if err := h.app.actions.SetPluginEnabled(panelbrowser.PluginID, false); err != nil {
		t.Fatalf("duplicate disable browser: %v", err)
	}
	h.applyUntil("热停用后状态、面板、标签与偏好同步收敛", func() bool {
		h.tester.Frame()
		return !nativeCatalogEnabled(panelbrowser.PluginID) &&
			!h.app.actions.IsPluginEnabled(panelbrowser.PluginID) &&
			!hasNativeBrowserTool() &&
			!h.app.Prefs.PluginEnabled(panelbrowser.PluginID, true) &&
			len(h.app.panelCtrl.MainTabIDsByKind(statewf.PanelBrowser)) == 0 &&
			len(webSvc.BrowserManager().ListTabs(sid)) == 0
	})

	// 4. 重新启用后恢复目录、偏好、对话工具与新标签能力。
	if err := h.app.actions.SetPluginEnabled(panelbrowser.PluginID, true); err != nil {
		t.Fatalf("re-enable browser: %v", err)
	}
	h.applyUntil("重新启用后目录、偏好与对话工具恢复一致", func() bool {
		return nativeCatalogEnabled(panelbrowser.PluginID) &&
			h.app.actions.IsPluginEnabled(panelbrowser.PluginID) &&
			hasNativeBrowserTool() &&
			h.app.Prefs.PluginEnabled(panelbrowser.PluginID, false)
	})
	if err := h.app.actions.OpenURL("https://boundary.test/p2", sid, false); err != nil {
		t.Fatalf("重新启用后打开浏览器页失败: %v", err)
	}
	h.applyUntil("重新启用后新页面与新标签可用", func() bool {
		h.tester.Frame()
		return len(h.app.panelCtrl.MainTabIDsByKind(statewf.PanelBrowser)) > 0 && len(webSvc.BrowserManager().ListTabs(sid)) > 0
	})
	if !webSvc.IsLeaseActive(h.app.nativeWeb.PanelCtrl().BrowserLease()) {
		t.Fatal("重新启用后的原生浏览器活跃租约应为有效态")
	}

	// 4b. 外部只读 IsLeaseRevoked 不得向 deskweb.activeLeases 泄露无注册兜底的新租约。
	readOnlyProbe := webhost.WebLease{PluginID: "com.example.probe", InstanceGen: 99}
	if h.app.nativeWeb.ExternalOps().IsLeaseRevoked(readOnlyProbe) {
		t.Fatal("fresh read-only probe lease should not be revoked")
	}
	if webSvc.IsLeaseActive(webpage.Lease{PluginID: readOnlyProbe.PluginID, InstanceGen: readOnlyProbe.InstanceGen}) {
		t.Fatal("read-only IsLeaseRevoked must not mutate deskweb activeLeases")
	}

	// 5. 生产真实退出入口 h.app.close() 必须先撤销 PluginLease 再关闭设备宿主，且关闭后绝不重建 Service。
	const probePID = "com.test.exit-order-probe"
	if err := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              probePID,
			Version:         "1.0.0",
			DisplayName:     "Exit Order Probe",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnDemand},
		},
		RunStream: func(ctx context.Context, r io.Reader, w io.Writer) error {
			return pluginsdk.New(pluginapi.Identity{ID: probePID, Version: "1.0.0", API: pluginapi.V2_15Range}).RunStream(ctx, r, w)
		},
	}); err != nil {
		t.Fatalf("RegisterTestInProcessPlugin(%s) failed: %v", probePID, err)
	}
	if _, err := pluginRT.EnsurePluginReady(context.Background(), probePID); err != nil {
		t.Fatalf("EnsurePluginReady(%s) failed: %v", probePID, err)
	}
	var probeGen uint64
	h.applyUntil("等待测试插件就绪以登记退出顺序探针", func() bool {
		probeGen = pluginRT.InstanceGen(probePID)
		return probeGen > 0
	})
	var webAliveDuringLeaseRevoke atomic.Bool
	if !pluginRT.RegisterInstanceCleanup(probePID, probeGen, "exit.order.probe", func() {
		webAliveDuringLeaseRevoke.Store(h.app.nativeWeb.Service() != nil)
	}) {
		t.Fatal("expected exit order probe lease registration")
	}
	h.app.close()
	h.app.close()
	if !webAliveDuringLeaseRevoke.Load() {
		t.Fatalf("真实 app.close() 退出时必须先撤销 PluginLease 再关闭设备宿主: webAlive=%v", webAliveDuringLeaseRevoke.Load())
	}
	if h.app.nativeWeb.Service() != nil {
		t.Fatal("退出完成后 web 服务句柄必须已回收置空")
	}
	// 关闭后调用 RevokeLease / IsLeaseRevoked 严禁重建新的 deskweb.Service。
	h.app.nativeWeb.ExternalOps().RevokeLease(webhost.WebLease{PluginID: probePID, InstanceGen: probeGen})
	if !h.app.nativeWeb.ExternalOps().IsLeaseRevoked(webhost.WebLease{PluginID: "com.test.other", InstanceGen: probeGen + 1}) {
		t.Fatal("closing app must report IsLeaseRevoked=true without recreating web service")
	}
	if h.app.nativeWeb.Service() != nil {
		t.Fatal("web external backend calls after close must never recreate deskweb.Service")
	}
}
