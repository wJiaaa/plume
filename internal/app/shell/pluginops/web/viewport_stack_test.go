// viewport_stack_test.go 验证停靠多浏览器面板的持久 WebView 栈保活与独立弹出窗严格隔离：
// 1) 主窗停靠浏览器面板切页或展示 0 标签起始页时，同主窗兄弟停靠面板的活标签保留在后台保活栈中（防 macOS 切页黑屏）；
// 2) 主窗停靠栈严格排除独立弹出窗的标签，独立弹出窗栈亦严格仅含自身 surfaceID，绝不跨窗混挂。
package web

import (
	"context"
	"slices"
	"testing"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
)

func TestSelectPersistentBrowserWebViewsKeepsSiblingDockedWarmAndIsolatesPopout(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	drv := newFakeWebDriver(t)
	svc := deskweb.NewService(deskweb.ServiceOptions{DataDir: dataDir, PageDriver: drv})
	defer svc.Close()

	lease := deskweb.Lease{PluginID: "plume.browser", InstanceGen: 1}
	svc.RegisterLease(lease)
	mgr := svc.BrowserManager()

	const (
		sid      = "sess-stack"
		surfDoc1 = "ext:plume.browser:browser-panel:1"
		surfDoc2 = "ext:plume.browser:browser-panel:2"
		surfPop3 = "ext:plume.browser:browser-panel:3"
	)
	u1, _ := deskweb.ResolveTarget("https://mdn.example.com/1", deskweb.PolicyOptions{DataDir: dataDir})
	u2, _ := deskweb.ResolveTarget("https://elastic.example.com/2", deskweb.PolicyOptions{DataDir: dataDir})
	u3, _ := deskweb.ResolveTarget("https://github.example.com/3", deskweb.PolicyOptions{DataDir: dataDir})

	tab1, _, err := mgr.OpenTabWithLease(ctx, lease, sid, surfDoc1, u1, true, false)
	if err != nil {
		t.Fatal(err)
	}
	tab2, _, err := mgr.OpenTabWithLease(ctx, lease, sid, surfDoc2, u2, true, false)
	if err != nil {
		t.Fatal(err)
	}
	tab3, _, err := mgr.OpenTabWithLease(ctx, lease, sid, surfPop3, u3, true, false)
	if err != nil {
		t.Fatal(err)
	}

	ctrl := newFakePanelController()
	ctrl.addTab(statewf.PanelTabRef{ID: 1, Kind: "ext:plume.browser:browser-panel", Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid}}, false)
	ctrl.addTab(statewf.PanelTabRef{ID: 2, Kind: "ext:plume.browser:browser-panel", Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: sid}}, false)
	ctrl.addTab(statewf.PanelTabRef{ID: 3, Kind: "ext:plume.browser:browser-panel", Owner: statewf.PanelOwnerKey{WindowID: "panel-pop-3", SessionID: sid}}, true)

	allReady := func(string) bool { return true }

	// 1. 主窗停靠面板 2（Elastic）渲染时：除自身 tab2 外，必须保活同主窗停靠面板 1（MDN），且严格排除弹出窗 3（GitHub）。
	docked2 := selectPersistentBrowserTabIDs(mgr, ctrl, sid, surfDoc2, false, tab2.ID, allReady)
	if !slices.Equal(docked2, []string{tab2.ID, tab1.ID}) {
		t.Fatalf("主窗停靠面板 2 应保活 [tab2, tab1] 并排除弹出窗 tab3，实际=%v", docked2)
	}

	// 2. 主窗 0 标签空白起始页（activeID=""）渲染时：仍应保活同主窗已加载停靠标签 [tab1, tab2] 在 ZIndex(0) 后台槽位。
	emptyDocked := selectPersistentBrowserTabIDs(mgr, ctrl, sid, "ext:plume.browser:browser-panel:4", false, "", allReady)
	if !slices.Equal(emptyDocked, []string{tab1.ID, tab2.ID}) {
		t.Fatalf("主窗 0 标签停靠浏览器面板应继续保活同主窗 2 个停靠标签，实际=%v", emptyDocked)
	}

	// 3. 独立弹出窗 3（popout=true）严格仅挂载自身 tab3，绝不混入主窗停靠标签。
	popout3 := selectPersistentBrowserTabIDs(mgr, ctrl, sid, surfPop3, true, tab3.ID, allReady)
	if !slices.Equal(popout3, []string{tab3.ID}) {
		t.Fatalf("独立弹出窗 3 必须严格只挂载自身 tab3，实际=%v", popout3)
	}
}
