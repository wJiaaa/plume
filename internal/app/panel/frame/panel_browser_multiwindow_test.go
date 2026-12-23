// panel_browser_multiwindow_test.go 验证多浏览器窗口在面板控制器层的交互语义：
// 1) 从开始页点击「浏览器」新建独立面板实例，不再跳回已有浏览器标签；
// 2) ⌘⇧B（togglePanelKindShortcut）优先切回/收起已有浏览器停靠或弹出窗，不重复建窗；
// 3) 多浏览器弹出窗彻底解除全局单例劫持，支持同会话与跨会话并排多弹出窗；
// 4) RevealOrFocusTab 对停靠页执行切页展开、对已弹出页聚焦对应副窗。
package frame

import (
	"testing"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
)

const testBrowserPanelKind = state.PanelTabKind("ext:plume.browser:browser-panel")

func newMultiBrowserPanelTestCtrl() (*Controller, *int) {
	focusedPopoutID := 0
	a := &state.App{
		RT:        &state.Runtime{},
		CurrentID: "sess-1",
	}
	h := &Host{
		PluginSlotsHost: PluginSlotsHost{
			PluginPanelSpecs: func(locales.Messages) []stateplugins.PluginPanelSpec {
				return []stateplugins.PluginPanelSpec{{
					Kind:     string(testBrowserPanelKind),
					Title:    "浏览器",
					Multiple: true,
				}}
			},
			HasPluginPanelKind: func(kind string) bool {
				return kind == string(testBrowserPanelKind)
			},
		},
		FocusPopoutWindowByTabID: func(tabID int) bool {
			focusedPopoutID = tabID
			return true
		},
	}
	return NewController(a, h), &focusedPopoutID
}

func TestBrowserLaunchFromStartCreatesNewInstanceWhileShortcutTogglesExisting(t *testing.T) {
	ctrl, focusedPopout := newMultiBrowserPanelTestCtrl()

	// 1. 打开首个浏览器标签，再点「+」切到开始页并再次点击「浏览器」：必须新建第 2 个独立实例并替换开始页。
	ctrl.launchPanelKind(testBrowserPanelKind)
	first, ok := ctrl.ActiveTab()
	if !ok || first.Kind != string(testBrowserPanelKind) {
		t.Fatalf("首次打开浏览器失败：ok=%v tab=%+v", ok, first)
	}

	ctrl.openNewStartTab()
	if cur, ok := ctrl.ActiveTab(); !ok || cur.Kind != string(state.PanelStart) {
		t.Fatalf("应切入开始页，实际 ok=%v tab=%+v", ok, cur)
	}
	ctrl.launchPanelKind(testBrowserPanelKind)
	second, ok := ctrl.ActiveTab()
	if !ok || second.Kind != string(testBrowserPanelKind) || second.ID == first.ID {
		t.Fatalf("从开始页再次点击「浏览器」必须新建第 2 个独立浏览器标签：first=%+v second=%+v", first, second)
	}
	if ids := ctrl.MainTabIDsByKind(testBrowserPanelKind); len(ids) != 2 {
		t.Fatalf("主窗应并存 2 个独立浏览器标签，实际=%v", ids)
	}

	// 2. 快捷键 ⌘⇧B 在当前已在浏览器面板时收起面板，再次按下时切回已有浏览器标签而非新建第 3 个。
	ctrl.togglePanelKindShortcut(testBrowserPanelKind)
	if ctrl.IsPanelOpen() {
		t.Fatal("当前正处于浏览器面板时按 ⌘⇧B 应收起面板区")
	}
	ctrl.togglePanelKindShortcut(testBrowserPanelKind)
	if !ctrl.IsPanelOpen() {
		t.Fatal("面板关闭时按 ⌘⇧B 应重新展开已有浏览器面板")
	}
	if ids := ctrl.MainTabIDsByKind(testBrowserPanelKind); len(ids) != 2 {
		t.Fatalf("⌘⇧B 应聚焦已有浏览器标签而不是新建第 3 个，实际=%v", ids)
	}

	// 3. 弹出全部浏览器标签后按 ⌘⇧B：聚焦已有浏览器弹出窗，不新建停靠标签。
	pop1, ok := ctrl.Detach(first.ID, "panel-pop-1")
	if !ok {
		t.Fatal("弹出第 1 个浏览器标签失败")
	}
	pop2, ok := ctrl.Detach(second.ID, "panel-pop-2")
	if !ok {
		t.Fatal("弹出第 2 个浏览器标签失败")
	}
	ctrl.closePanel()
	*focusedPopout = 0
	ctrl.togglePanelKindShortcut(testBrowserPanelKind)
	if *focusedPopout != pop1.ID && *focusedPopout != pop2.ID {
		t.Fatalf("无停靠浏览器标签时按 ⌘⇧B 应聚焦已有浏览器弹出窗，got focused=%d", *focusedPopout)
	}
	if ids := ctrl.MainTabIDsByKind(testBrowserPanelKind); len(ids) != 0 {
		t.Fatalf("聚焦已有弹出窗后不应在主窗多建停靠标签，实际=%v", ids)
	}
}

func TestBrowserMultiPopoutAcrossSameAndDifferentSessionsNoGlobalSingletonHijack(t *testing.T) {
	ctrl, focusedPopout := newMultiBrowserPanelTestCtrl()

	// 同会话弹出 2 个独立浏览器窗口。
	t1, ok := ctrl.Open(OpenRequest{Kind: testBrowserPanelKind, Multiple: true, OpenPanel: true})
	if !ok {
		t.Fatal("打开 sess-1 浏览器 1 失败")
	}
	t2, ok := ctrl.Open(OpenRequest{Kind: testBrowserPanelKind, Multiple: true, OpenPanel: true})
	if !ok || t2.ID == t1.ID {
		t.Fatalf("打开 sess-1 浏览器 2 应分配独立 ID：t1=%+v t2=%+v", t1, t2)
	}
	p1, ok := ctrl.Detach(t1.ID, "pop-s1-1")
	if !ok {
		t.Fatal("Detach p1 失败")
	}
	p2, ok := ctrl.Detach(t2.ID, "pop-s1-2")
	if !ok {
		t.Fatal("Detach p2 失败")
	}

	// 切换到会话 2 后再次打开浏览器并弹出：不得被 sess-1 的已弹出窗劫持（解除 globalSingleton）。
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-2"})
	*focusedPopout = 0
	t3, ok := ctrl.Open(OpenRequest{
		Scope:     statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-2"},
		Kind:      testBrowserPanelKind,
		Multiple:  true,
		OpenPanel: true,
	})
	if !ok || t3.ID == p1.ID || t3.ID == p2.ID {
		t.Fatalf("跨会话打开浏览器不得复用旧会话弹出窗：p1=%d p2=%d t3=%+v", p1.ID, p2.ID, t3)
	}
	if *focusedPopout != 0 {
		t.Fatalf("跨会话新建浏览器不得触发旧弹出窗聚焦：focused=%d", *focusedPopout)
	}
	p3, ok := ctrl.Detach(t3.ID, "pop-s2-1")
	if !ok {
		t.Fatal("Detach p3 失败")
	}

	// 验证 3 个独立弹出窗同时存活，且 RevealOrFocusTab 精确聚焦目标副窗。
	if !ctrl.HasPopoutTab(p1.ID) || !ctrl.HasPopoutTab(p2.ID) || !ctrl.HasPopoutTab(p3.ID) {
		t.Fatalf("3 个独立浏览器弹出窗应同时处于 detached 存活态")
	}
	if !ctrl.RevealOrFocusTab(p2.ID) || *focusedPopout != p2.ID {
		t.Fatalf("RevealOrFocusTab(p2) 应聚焦 p2(%d)，实际=%d", p2.ID, *focusedPopout)
	}
}
