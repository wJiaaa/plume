// plugin_lifecycle_boundary_test.go 验证关闭单页、旧实例迟到停止、停用整插件/快速重启用及应用退出四条职责边界，
// 核对浏览器标签页、页面挂载与目录/设置页/对话可用工具的一致性。
package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	deskweb "plume/internal/app/desktop/bridge/web"
	webops "plume/internal/app/shell/pluginops/web"
	"plume/internal/app/state"
	opsusage "plume/internal/plugin/builtin/ops/usage"
	webbrowser "plume/internal/plugin/builtin/web/browser"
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

	hasDialogToolPrefix := func(pluginID string) bool {
		reg := h.app.RT.Agent.Registry()
		filter := h.app.RT.Agent.SessionToolFilter()
		prefix := pluginID + "/"
		for _, def := range reg.DefinitionsForSession(sid, true, filter) {
			if strings.HasPrefix(def.Name, prefix) {
				return true
			}
		}
		return false
	}
	catalogStatus := func(pluginID string) string {
		for _, e := range pluginRT.CatalogSnapshot() {
			if e.ID == pluginID {
				return e.Status
			}
		}
		return ""
	}

	// 1. 浏览器初始启用，且目录快照、IsPluginEnabled 与对话可用工具三者一致。
	if catalogStatus(webbrowser.PluginID) != "enabled" || !h.app.actions.IsPluginEnabled(webbrowser.PluginID) || !hasDialogToolPrefix(webbrowser.PluginID) {
		t.Fatalf("browser initial state mismatch: catalog=%q enabled=%v tool=%v",
			catalogStatus(webbrowser.PluginID), h.app.actions.IsPluginEnabled(webbrowser.PluginID), hasDialogToolPrefix(webbrowser.PluginID))
	}

	// 2. 关闭单页仅清理单页挂载与该页检视，不影响插件启用态、对话工具与已有连接。
	browserPanelKind := "ext:" + webbrowser.PluginID + ":" + webbrowser.PanelSlotID
	var browserPanelSurfID string
	if err := h.app.actions.OpenURL("https://boundary.test/p1", sid, false); err != nil {
		t.Fatalf("routeOpenURL p1: %v", err)
	}
	var seq1 uint64
	h.applyUntil("等待浏览器面板提交挂载", func() bool {
		surfID := mountedBrowserPanelSurfID(h)
		_, _, seq, _, ok := h.app.pluginUIMgr.ActiveSurfaceIdentity(surfID)
		if ok && seq > 0 && len(webSvc.BrowserManager().ListTabs(sid)) > 0 {
			browserPanelSurfID = surfID
			seq1 = seq
			return true
		}
		return false
	})
	tabs := webSvc.BrowserManager().ListTabs(sid)
	toggleArgs, _ := json.Marshal(pluginapi.WebSurfaceActionRequest{
		ActionID: "toggle_inspect", ResourceID: tabs[0].ID, Params: map[string]string{"active": "true"},
	})
	if _, err := invokeWebSurfaceTestRPC(t, h, webbrowser.PluginID, browserPanelSurfID, sid, pluginapi.WebSurfaceRPCAction, toggleArgs); err != nil {
		t.Fatalf("toggle_inspect(p1): %v", err)
	}
	var inspectDone <-chan struct{}
	h.applyUntil("等待检视轮询就绪", func() bool {
		_, done, ok := h.app.web.InspectPollerSnapshot(sid)
		if !ok || done == nil {
			return false
		}
		inspectDone = done
		return true
	})

	// 关闭单页（经 panelCtrl.Close 触发真实 cleanupPanelTab -> 取消单页检视 + UnmountNativeView）：不关闭插件、不移除对话工具。
	panelTabIDs := h.app.panelCtrl.MainTabIDsByKind(state.PanelTabKind(browserPanelKind))
	if len(panelTabIDs) == 0 {
		t.Fatal("expected mounted browser panel tab in panelCtrl")
	}
	for _, tid := range panelTabIDs {
		h.app.panelCtrl.Close(tid, true)
	}
	h.applyUntil("等待单页关闭完成原生视图卸载", func() bool {
		h.tester.Frame()
		return h.app.pluginUIMgr.NativeViewMountSeq(browserPanelSurfID) != seq1
	})
	select {
	case <-inspectDone:
	case <-time.After(2 * time.Second):
		t.Fatal("关闭单页后归属该页的检视轮询必须退出")
	}
	if !h.app.actions.IsPluginEnabled(webbrowser.PluginID) || !hasDialogToolPrefix(webbrowser.PluginID) {
		t.Fatal("关闭单页不得停用插件或移除对话工具")
	}

	ctx := context.Background()

	// 3. 重新打开浏览器面板后停用整插件（含重复停用幂等）：目录、设置页偏好、对话工具、页面与设备资源全部清空，
	// 且停用窗口内 ClearNativeMounts -> watchUI 必须命中实时 CatalogVersion 绝不误重挂（MountSeq 不得前进）。
	if err := h.app.actions.OpenURL("https://boundary.test/p1", sid, false); err != nil {
		t.Fatalf("re-open browser panel before disable: %v", err)
	}
	h.applyUntil("等待停用前浏览器原生面板提交挂载", func() bool {
		h.tester.Frame()
		surfID := mountedBrowserPanelSurfID(h)
		_, genTag, _, isNative, mounted := h.app.pluginUIMgr.ActiveSurfaceIdentity(surfID)
		if mounted && isNative && genTag != "" {
			browserPanelSurfID = surfID
			return true
		}
		return false
	})
	seqBeforeDisable := h.app.pluginUIMgr.CurrentMountSeq()
	if err := pluginRT.SetPluginEnabled(ctx, webbrowser.PluginID, false); err != nil {
		t.Fatalf("disable browser: %v", err)
	}
	if err := pluginRT.SetPluginEnabled(ctx, webbrowser.PluginID, false); err != nil {
		t.Fatalf("duplicate disable browser: %v", err)
	}
	h.applyUntil("整插件停用后状态与偏好同步收敛", func() bool {
		h.tester.Frame()
		_, _, _, _, browserMounted := h.app.pluginUIMgr.ActiveSurfaceIdentity(browserPanelSurfID)
		return catalogStatus(webbrowser.PluginID) == "disabled" &&
			!h.app.actions.IsPluginEnabled(webbrowser.PluginID) &&
			!hasDialogToolPrefix(webbrowser.PluginID) &&
			!h.app.Prefs.PluginEnabled(webbrowser.PluginID, true) &&
			!browserMounted &&
			len(webSvc.BrowserManager().ListTabs(sid)) == 0
	})
	if afterDisableSeq := h.app.pluginUIMgr.CurrentMountSeq(); afterDisableSeq != seqBeforeDisable {
		t.Fatalf("停用插件期间 ClearNativeMounts -> watchUI 不得误重挂已停用面板: before=%d after=%d", seqBeforeDisable, afterDisableSeq)
	}

	// 4. 重新启用（含不毒化冷态同步与恢复工具与页面）。
	if err := pluginRT.SetPluginEnabled(ctx, webbrowser.PluginID, true); err != nil {
		t.Fatalf("re-enable browser: %v", err)
	}
	h.applyUntil("重新启用后目录、偏好与对话工具恢复一致", func() bool {
		return catalogStatus(webbrowser.PluginID) == "enabled" &&
			h.app.actions.IsPluginEnabled(webbrowser.PluginID) &&
			hasDialogToolPrefix(webbrowser.PluginID) &&
			h.app.Prefs.PluginEnabled(webbrowser.PluginID, false)
	})
	if err := h.app.actions.OpenURL("https://boundary.test/p2", sid, false); err != nil {
		t.Fatalf("重新启用后打开浏览器页失败: %v", err)
	}
	var liveGen uint64
	h.applyUntil("重新启用后新页面与新标签可用", func() bool {
		liveGen = pluginRT.InstanceGen(webbrowser.PluginID)
		surfID := mountedBrowserPanelSurfID(h)
		_, _, _, _, mounted := h.app.pluginUIMgr.ActiveSurfaceIdentity(surfID)
		if liveGen > 0 && mounted && len(webSvc.BrowserManager().ListTabs(sid)) > 0 {
			browserPanelSurfID = surfID
			return true
		}
		return false
	})
	if !webSvc.IsLeaseActive(deskweb.Lease{PluginID: webbrowser.PluginID, InstanceGen: liveGen}) {
		t.Fatal("重新启用后的浏览器活跃租约应为有效态")
	}

	// 4b. 只读 capext.IsLeaseRevoked 不得向 deskweb.activeLeases 泄露无 PluginLease 兜底的新租约；
	// 且插件处于启用但无活跃实例（InstanceGen == 0）间隙时，旧代际控制事件与零代际检视轮询必须被拦截。
	readOnlyProbe := webhost.WebLease{PluginID: webbrowser.PluginID, InstanceGen: liveGen + 99}
	if h.app.web.IsLeaseRevoked(readOnlyProbe) {
		t.Fatal("fresh read-only probe lease should not be revoked")
	}
	if webSvc.IsLeaseActive(deskweb.Lease{PluginID: readOnlyProbe.PluginID, InstanceGen: readOnlyProbe.InstanceGen}) {
		t.Fatal("read-only IsLeaseRevoked must not mutate deskweb activeLeases")
	}
	if err := pluginRT.Host().RestartPlugin(ctx, webbrowser.PluginID); err != nil {
		t.Fatalf("RestartPlugin browser for stale control test: %v", err)
	}
	h.applyUntil("等待重载后浏览器切换至新代际", func() bool {
		h.tester.Frame()
		cur := pluginRT.InstanceGen(webbrowser.PluginID)
		return cur > liveGen
	})
	h.app.Settings.SettingsOpen = false
	h.app.actions.Publish(webbrowser.PluginID, fmt.Sprintf("inst:%s:%d", webbrowser.PluginID, liveGen), pluginapi.UIPublishBody{
		SurfaceID: browserPanelSurfID, Event: "web_surface.open_settings",
	})
	h.tester.Frame()
	if h.app.Settings.SettingsOpen && h.app.Settings.SettingsSection == state.SecBrowser {
		t.Fatal("stopped gen unmounted control event must be rejected after instance rotation")
	}
	if gotZeroGen := pluginRT.InstanceGen(opsusage.PluginID); gotZeroGen != 0 {
		t.Fatalf("expected cold enabled plugin %s instanceGen == 0, got %d", opsusage.PluginID, gotZeroGen)
	}
	h.app.web.StartInspectPoller(opsusage.PluginID, 0, "ext:"+opsusage.PluginID+":usage", 0, "sess-zero-gen", "tab-zero")
	if _, _, leaked := h.app.web.InspectPollerSnapshot("sess-zero-gen"); leaked {
		t.Fatal("rejected zero-gen inspect poller must not remain in web inspectCancels")
	}
	liveGen = pluginRT.InstanceGen(webbrowser.PluginID)

	// 4c. Codex #10: CompareAndInstallWebInspectPoller 单调 CAS 必须拒绝旧代际/旧序号覆写高代际活跃检视轮询。
	var casMap sync.Map
	metaFn := func(raw any) (webops.WebInspectPollerMeta, bool) {
		m, ok := raw.(*webops.WebInspectPollerMeta)
		if !ok || m == nil {
			return webops.WebInspectPollerMeta{}, false
		}
		return *m, true
	}
	freshCtx, freshCancel := context.WithCancel(context.Background())
	defer freshCancel()
	freshMeta := &webops.WebInspectPollerMeta{
		PluginID: webbrowser.PluginID, InstanceGen: liveGen, SurfaceID: browserPanelSurfID, MountSeq: 10, Cancel: freshCancel,
	}
	if !webops.CompareAndInstallWebInspectPoller(&casMap, "sess-cas-gen", freshMeta, metaFn) {
		t.Fatal("CompareAndInstallWebInspectPoller must accept liveGen poller")
	}
	staleCtx, staleCancel := context.WithCancel(context.Background())
	staleMeta := &webops.WebInspectPollerMeta{
		PluginID: webbrowser.PluginID, InstanceGen: liveGen, SurfaceID: browserPanelSurfID, MountSeq: 9, Cancel: staleCancel,
	}
	if webops.CompareAndInstallWebInspectPoller(&casMap, "sess-cas-gen", staleMeta, metaFn) {
		t.Fatal("CompareAndInstallWebInspectPoller must reject lower mountSeq overwriting newer active poller")
	}
	staleCancel()
	if staleCtx.Err() == nil || freshCtx.Err() != nil {
		t.Fatalf("rejected stale poller must not cancel live poller: staleErr=%v freshErr=%v", staleCtx.Err(), freshCtx.Err())
	}
	webops.CancelWebInspectPollerIfMatching(&casMap, "sess-cas-gen", webbrowser.PluginID, liveGen, 9, metaFn)
	if freshCtx.Err() != nil {
		t.Fatal("lower mountSeq cancel must not kill higher mountSeq poller")
	}
	webops.CancelWebInspectPollerIfMatching(&casMap, "sess-cas-gen", webbrowser.PluginID, liveGen, 10, metaFn)
	if freshCtx.Err() == nil {
		t.Fatal("matching mountSeq cancel must cancel active poller")
	}

	// 5. 生产真实退出入口 h.app.close() 必须先撤销 PluginLease 再关闭设备宿主，且关闭后 web 宿主绝不重建 Service。
	var webAliveDuringLeaseRevoke atomic.Bool
	if !pluginRT.RegisterInstanceCleanup(webbrowser.PluginID, liveGen, "exit.order.probe", func() {
		webAliveDuringLeaseRevoke.Store(h.app.web.Service() != nil)
	}) {
		t.Fatal("expected exit order probe lease registration")
	}
	h.app.close()
	h.app.close()
	if !webAliveDuringLeaseRevoke.Load() {
		t.Fatalf("真实 app.close() 退出时必须先撤销 PluginLease 再关闭设备宿主: webAlive=%v", webAliveDuringLeaseRevoke.Load())
	}
	if h.app.web.Service() != nil {
		t.Fatal("退出完成后 web 服务句柄必须已回收置空")
	}
	// 关闭后调用 RevokeLease / IsLeaseRevoked 严禁重建新的 deskweb.Service。
	wh := h.app.web
	wh.RevokeLease(webhost.WebLease{PluginID: webbrowser.PluginID, InstanceGen: liveGen})
	if !wh.IsLeaseRevoked(webhost.WebLease{PluginID: webbrowser.PluginID, InstanceGen: liveGen + 1}) {
		t.Fatal("closing app must report IsLeaseRevoked=true without recreating web service")
	}
	if h.app.web.Service() != nil {
		t.Fatal("web host calls after close must never recreate deskweb.Service")
	}
}
