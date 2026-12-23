// browser_multiwindow_test.go 端到端验证多独立浏览器窗口并排能力：
// 1) 同会话并排弹出多个独立浏览器副窗，各自绑定独立 surfaceID 与弹出窗专属 WebView 工厂；
// 2) 两窗同时打开相同 URL 互不串扰，且各自 PanelTabMeta 内联标签条严格隔离；
// 3) MoveBrowserTabToNewWindow 将单张网页撕出至新独立副窗，原窗剩余标签保持存活；
// 4) OpenNewBrowserPopoutWindow 直接打开新的空起始页独立浏览器副窗；
// 5) Agent browser_tabs/browser_read 跨全部独立窗口统一可见与读取，关闭单个副窗绝不误伤其余窗口。
package shell

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/state"
	"plume/internal/infra/locales"
	webbrowser "plume/internal/plugin/builtin/web/browser"
)

type trackedBrowserPopoutWin struct {
	fakePopoutWindow
	wvHits atomic.Int32
}

func (w *trackedBrowserPopoutWin) NewWebView(mygo.WebViewOptions) (*mygo.WebView, error) {
	w.wvHits.Add(1)
	return nil, nil
}

func TestBrowserMultiWindowSideBySidePopoutTearOutAndAgentVisibility(t *testing.T) {
	h := newSplitE2EHarness(t)
	var popWins []*trackedBrowserPopoutWin
	h.app.Host.NewPopoutWindow = func(opts mygo.WindowOptions) state.PopoutWindow {
		w := &trackedBrowserPopoutWin{fakePopoutWindow: fakePopoutWindow{opts: opts}}
		popWins = append(popWins, w)
		return w
	}

	drv := newE2EFakeWebDriver(t)
	const (
		sharedURL = "https://shared.example.com/dashboard"
		extraURL  = "https://extra.example.com/report"
	)
	drv.setPage(sharedURL, "Shared Dashboard", "SHARED_DASHBOARD_BODY")
	drv.setPage(extraURL, "Extra Report", "EXTRA_REPORT_BODY")

	_, svc := attachWebSurfacesRuntime(t, h, drv)
	mgr := svc.BrowserManager()
	sid := seedNamedSession(t, h, "多浏览器并行会话").ID
	h.app.sessions.OpenSession(sid)
	waitSessionLoaded(t, h, sid)

	// 1. 新建 2 个独立浏览器面板实例并全部弹出为并排独立副窗。
	ref1, ok := h.app.web.OpenNewBrowserPanel(sid)
	if !ok || !ref1.Valid() {
		t.Fatal("新建第 1 个浏览器面板实例失败")
	}
	ref2, ok := h.app.web.OpenNewBrowserPanel(sid)
	if !ok || !ref2.Valid() || ref2.ID == ref1.ID {
		t.Fatalf("新建第 2 个浏览器面板实例应分配独立 ID：ref1=%+v ref2=%+v", ref1, ref2)
	}
	surf1 := h.app.web.BrowserPanelSurfaceID(ref1.ID)
	surf2 := h.app.web.BrowserPanelSurfaceID(ref2.ID)
	if surf1 == surf2 {
		t.Fatalf("两个浏览器窗口必须拥有独立 surfaceID：%q", surf1)
	}

	deskwin.PopoutPanelTab(&h.app.App, &h.app.desktop.windows, ref1.ID)
	deskwin.PopoutPanelTab(&h.app.App, &h.app.desktop.windows, ref2.ID)
	h.settle()
	if len(popWins) != 2 {
		t.Fatalf("应弹出 2 个并排独立浏览器副窗，实际=%d", len(popWins))
	}
	if !h.app.panelCtrl.HasPopoutTab(ref1.ID) || !h.app.panelCtrl.HasPopoutTab(ref2.ID) {
		t.Fatal("两个浏览器标签应同时处于独立副窗 detached 态")
	}

	// 2. 窗口 1 打开 sharedURL + extraURL，窗口 2 同时打开完全相同的 sharedURL：
	//    各自严格走各自副窗 WebView 工厂，标签与 PanelTabMeta 互不污染。
	openOmnibox := func(surf, target string) {
		t.Helper()
		args := mustMarshalJSON(t, pluginapi.WebSurfaceActionRequest{
			ActionID: "omnibox",
			Text:     target,
			Params:   map[string]string{"newTab": "true"},
		})
		if _, err := invokeWebSurfaceTestRPC(t, h, webbrowser.PluginID, surf, sid, pluginapi.WebSurfaceRPCAction, args); err != nil {
			t.Fatalf("omnibox(%s, %s) 失败: %v", surf, target, err)
		}
	}
	openOmnibox(surf1, sharedURL)
	openOmnibox(surf1, extraURL)
	openOmnibox(surf2, sharedURL)

	w1Tabs := mgr.ListTabsForSurface(sid, surf1)
	w2Tabs := mgr.ListTabsForSurface(sid, surf2)
	if len(w1Tabs) != 2 || len(w2Tabs) != 1 {
		t.Fatalf("两窗标签列表应严格隔离：w1=%d w2=%d", len(w1Tabs), len(w2Tabs))
	}
	if popWins[0].wvHits.Load() < 2 || popWins[1].wvHits.Load() < 1 {
		t.Fatalf("每个独立副窗必须走自身专属 WebView 工厂：win1=%d win2=%d",
			popWins[0].wvHits.Load(), popWins[1].wvHits.Load())
	}

	m := locales.In("zh-Hans")
	meta1 := h.app.web.BrowserPanelTabMeta(ref1.ID, m)
	meta2 := h.app.web.BrowserPanelTabMeta(ref2.ID, m)
	if len(meta1.InlineTabs) != 2 || len(meta2.InlineTabs) != 1 {
		t.Fatalf("PanelTabMeta 必须按窗隔离内联标签：w1=%d w2=%d",
			len(meta1.InlineTabs), len(meta2.InlineTabs))
	}
	if meta1.OnNewWindow == nil || meta2.OnNewWindow == nil {
		t.Fatal("浏览器面板元信息必须提供 OnNewWindow 回调")
	}

	// 找到窗口 1 的 extraURL 与 sharedURL 标签句柄，验证撕出与关窗隔离。
	var extraTabID, w1SharedTabID string
	for _, tb := range w1Tabs {
		if tb.URL == extraURL {
			extraTabID = tb.ID
		} else if tb.URL == sharedURL {
			w1SharedTabID = tb.ID
		}
	}
	if extraTabID == "" || w1SharedTabID == "" {
		t.Fatalf("窗口 1 应包含 sharedURL 与 extraURL：%+v", w1Tabs)
	}
	_, w1SharedHandleRaw, _, ok := mgr.TryResolveHandleForSurface(sid, surf1, w1SharedTabID)
	if !ok || w1SharedHandleRaw == nil {
		t.Fatal("窗口 1 sharedURL 句柄缺失")
	}
	w1SharedFake := w1SharedHandleRaw.(*e2eFakeBrowserPage)
	_, w2SharedHandleRaw, _, ok := mgr.TryResolveHandleForSurface(sid, surf2, w2Tabs[0].ID)
	if !ok || w2SharedHandleRaw == nil {
		t.Fatal("窗口 2 sharedURL 句柄缺失")
	}
	w2SharedFake := w2SharedHandleRaw.(*e2eFakeBrowserPage)

	// 3. 将窗口 1 的 extraURL 单页「移至新窗口」：弹出第 3 个独立副窗，窗口 1 保留 sharedURL 且句柄存活。
	h.app.web.MoveBrowserTabToNewWindow(ref1.ID, sid, extraTabID)
	h.settle()
	if len(popWins) != 3 {
		t.Fatalf("MoveBrowserTabToNewWindow 应弹出第 3 个独立副窗，实际=%d", len(popWins))
	}
	if rem1 := mgr.ListTabsForSurface(sid, surf1); len(rem1) != 1 || rem1[0].ID != w1SharedTabID {
		t.Fatalf("撕出单页后窗口 1 应仅保留 sharedURL，实际=%+v", rem1)
	}
	if w1SharedFake.IsClosed() {
		t.Fatal("撕出窗口 1 的 extraURL 不得影响窗口 1 保留的 sharedURL 句柄")
	}
	movedInfo, movedRaw, err := mgr.ResolveHandle(context.Background(), sid, extraTabID, false)
	if err != nil || movedRaw == nil {
		t.Fatalf("新副窗重建被撕出标签句柄失败：err=%v", err)
	}
	if movedInfo.SurfaceID == surf1 || movedInfo.SurfaceID == surf2 {
		t.Fatalf("被撕出标签应归属全新副窗 surfaceID，实际=%q", movedInfo.SurfaceID)
	}
	if popWins[2].wvHits.Load() < 1 {
		t.Fatalf("第 3 个独立副窗唤醒被撕出标签必须使用第 3 窗自身 WebView 工厂，hits=%d", popWins[2].wvHits.Load())
	}

	// 4. Agent browser_tabs 与 browser_read 必须跨全部 3 个独立窗口统一可见与可读。
	tabsRes := execContractTool(t, h, sid, "plume.browser/browser_tabs", map[string]any{"action": "list"}, nil)
	if tabsRes.IsError {
		t.Fatalf("Agent browser_tabs 失败: %s", tabsRes.Content)
	}
	var listed struct {
		Tabs []pluginapi.BrowserTabView `json:"tabs"`
	}
	if err := json.Unmarshal([]byte(tabsRes.Content), &listed); err != nil {
		t.Fatalf("解析 browser_tabs 返回失败: %v (%s)", err, tabsRes.Content)
	}
	if len(listed.Tabs) != 3 {
		t.Fatalf("Agent browser_tabs 应看见全会话 3 个窗口共 3 张标签，实际=%d (%+v)", len(listed.Tabs), listed.Tabs)
	}
	readRes := execContractTool(t, h, sid, "plume.browser/browser_read", map[string]any{"tabId": extraTabID}, nil)
	if readRes.IsError || !strings.Contains(readRes.Content, "EXTRA_REPORT_BODY") {
		t.Fatalf("Agent 应可跨独立副窗读取被撕出标签正文：isErr=%v content=%q", readRes.IsError, readRes.Content)
	}

	// 5. 直接「新建浏览器窗口」（OpenNewBrowserPopoutWindow）：弹出第 4 个空起始页副窗。
	h.app.web.OpenNewBrowserPopoutWindow(sid)
	h.settle()
	if len(popWins) != 4 {
		t.Fatalf("OpenNewBrowserPopoutWindow 应弹出第 4 个独立浏览器副窗，实际=%d", len(popWins))
	}

	// 6. 关闭窗口 2：仅销毁窗口 2 的标签与句柄，窗口 1 与窗口 3 保持完整存活。
	deskwin.ClosePanelWindowByTabID(&h.app.App, &h.app.desktop.windows, ref2.ID, true)
	h.settle()
	if !w2SharedFake.IsClosed() {
		t.Fatal("关闭窗口 2 后其句柄必须销毁")
	}
	if len(mgr.ListTabsForSurface(sid, surf2)) != 0 {
		t.Fatalf("关闭窗口 2 后其表面标签应清空，实际=%+v", mgr.ListTabsForSurface(sid, surf2))
	}
	if w1SharedFake.IsClosed() || len(mgr.ListTabsForSurface(sid, surf1)) != 1 {
		t.Fatal("关闭窗口 2 不得误伤窗口 1 的标签或句柄")
	}
	if len(mgr.ListTabs(sid)) != 2 {
		t.Fatalf("关闭窗口 2 后全会话应剩余窗口 1 与窗口 3 共 2 张标签，实际=%d", len(mgr.ListTabs(sid)))
	}
}

func TestBrowserSecondDockedTabOmniboxStaysActiveAndDoesNotJumpBackToFirst(t *testing.T) {
	h := newSplitE2EHarness(t)
	drv := newE2EFakeWebDriver(t)
	const (
		firstURL  = "https://first.example.com/celebrating"
		secondURL = "http://118.145.211.211:30601/"
	)
	drv.setPage(firstURL, "Celebrating 20 Years", "FIRST_BODY")
	drv.setPage(secondURL, "Elastic", "ELASTIC_BODY")

	_, svc := attachWebSurfacesRuntime(t, h, drv)
	mgr := svc.BrowserManager()
	sid := seedNamedSession(t, h, "双停靠浏览器不回跳验证").ID
	h.app.sessions.OpenSession(sid)
	waitSessionLoaded(t, h, sid)

	// 1. 主窗停靠打开第 1 个浏览器标签页并加载首页面。
	ref1, ok := h.app.web.OpenNewBrowserPanel(sid)
	if !ok || !ref1.Valid() {
		t.Fatal("打开第 1 个浏览器标签失败")
	}
	h.settle()
	surf1 := h.app.web.BrowserPanelSurfaceID(ref1.ID)
	args1 := mustMarshalJSON(t, pluginapi.WebSurfaceActionRequest{
		ActionID: "omnibox",
		Text:     firstURL,
	})
	if _, err := invokeWebSurfaceTestRPC(t, h, webbrowser.PluginID, surf1, sid, pluginapi.WebSurfaceRPCAction, args1); err != nil {
		t.Fatalf("第 1 个浏览器标签导航失败: %v", err)
	}
	h.settle()

	// 2. 主窗停靠新建第 2 个浏览器标签页并保持激活，在第 2 个标签页执行 omnibox 打开新页面。
	ref2, ok := h.app.web.OpenNewBrowserPanel(sid)
	if !ok || !ref2.Valid() || ref2.ID == ref1.ID {
		t.Fatalf("打开第 2 个浏览器标签应分配独立 ID：ref1=%+v ref2=%+v", ref1, ref2)
	}
	h.settle()
	if act, ok := h.app.panelCtrl.ActiveTab(); !ok || act.ID != ref2.ID {
		t.Fatalf("前置条件异常：当前激活应为第 2 个浏览器标签 %d，实际=%+v", ref2.ID, act)
	}
	surf2 := h.app.web.BrowserPanelSurfaceID(ref2.ID)
	args2 := mustMarshalJSON(t, pluginapi.WebSurfaceActionRequest{
		ActionID: "omnibox",
		Text:     secondURL,
	})
	if _, err := invokeWebSurfaceTestRPC(t, h, webbrowser.PluginID, surf2, sid, pluginapi.WebSurfaceRPCAction, args2); err != nil {
		t.Fatalf("第 2 个浏览器标签导航失败: %v", err)
	}
	// 完整排空插件异步广播的 web_surface.updated(revealPanel=true) -> RT.Dispatch 回调。
	h.drainUpdates()
	h.settle()

	if act, ok := h.app.panelCtrl.ActiveTab(); !ok || act.ID != ref2.ID {
		t.Fatalf("第 2 个浏览器标签打开页面后不得跳回第 1 个标签 %d，实际激活=%+v", ref1.ID, act)
	}
	if w1 := mgr.ListTabsForSurface(sid, surf1); len(w1) != 1 || w1[0].URL != firstURL {
		t.Fatalf("第 1 个浏览器标签状态不得被第 2 个标签污染：%+v", w1)
	}
	if w2 := mgr.ListTabsForSurface(sid, surf2); len(w2) != 1 || w2[0].URL != secondURL {
		t.Fatalf("第 2 个浏览器标签应独占目标页面：%+v", w2)
	}

	// 3. 无显式 surfaceID 的 OpenBrowserPanel(sid) 亦应保留当前激活的第 2 个浏览器标签，而非跳回第 1 个。
	h.app.web.OpenBrowserPanel(sid)
	h.settle()
	if act, ok := h.app.panelCtrl.ActiveTab(); !ok || act.ID != ref2.ID {
		t.Fatalf("无 surfaceID 的 OpenBrowserPanel 应保留当前活跃第 2 个标签 %d，实际=%+v", ref2.ID, act)
	}
}

func TestBrowserMultiWindowEmptyTitleStartPaneLiveLinksAndFocusRouting(t *testing.T) {
	h := newSplitE2EHarness(t)
	drv := newE2EFakeWebDriver(t)
	const (
		mdnURL     = "https://developer.mozilla.org/en-US/blog/mdn-turns-20/"
		elasticURL = "http://118.145.211.211:30601/login?next=%2F"
	)
	drv.setPage(mdnURL, "Celebrating 20 years of MDN", "MDN_BODY")
	drv.setPage(elasticURL, "Elastic", "ELASTIC_BODY")

	_, svc := attachWebSurfacesRuntime(t, h, drv)
	sid := seedNamedSession(t, h, "多窗标题与开始页链接回归").ID
	h.app.sessions.OpenSession(sid)
	waitSessionLoaded(t, h, sid)

	browserKind := h.app.web.PanelSurfaceID(webbrowser.PluginID, webbrowser.PanelSlotID)
	mZH := locales.In("zh-Hans")

	// 1. 打开两个独立停靠浏览器面板并各自加载页面，同时模拟历史全局槽位标题被旧 URL 污染。
	ref1, ok := h.app.web.OpenNewBrowserPanel(sid)
	if !ok || !ref1.Valid() {
		t.Fatal("打开第 1 个浏览器面板失败")
	}
	h.settle()
	surf1 := h.app.web.BrowserPanelSurfaceID(ref1.ID)
	if _, err := invokeWebSurfaceTestRPC(t, h, webbrowser.PluginID, surf1, sid, pluginapi.WebSurfaceRPCAction, mustMarshalJSON(t, pluginapi.WebSurfaceActionRequest{
		ActionID: "omnibox", Text: mdnURL,
	})); err != nil {
		t.Fatalf("面板 1 打开 MDN 失败: %v", err)
	}

	ref2, ok := h.app.web.OpenNewBrowserPanel(sid)
	if !ok || !ref2.Valid() {
		t.Fatal("打开第 2 个浏览器面板失败")
	}
	h.settle()
	surf2 := h.app.web.BrowserPanelSurfaceID(ref2.ID)
	if _, err := invokeWebSurfaceTestRPC(t, h, webbrowser.PluginID, surf2, sid, pluginapi.WebSurfaceRPCAction, mustMarshalJSON(t, pluginapi.WebSurfaceActionRequest{
		ActionID: "omnibox", Text: elasticURL,
	})); err != nil {
		t.Fatalf("面板 2 打开 Elastic 失败: %v", err)
	}
	h.drainUpdates()
	h.settle()

	// Bug 1 回归：即便槽位全局键存有旧 URL 标题，新建 0 标签空白浏览器面板顶栏也必须显示「浏览器」而非旧 URL。
	h.app.pluginUIMgr.SetSlotTitle(webbrowser.PluginID, browserKind, "https://developer.mozilla.org")
	refEmpty, ok := h.app.web.OpenNewBrowserPanel(sid)
	if !ok || !refEmpty.Valid() {
		t.Fatal("打开第 3 个空浏览器面板失败")
	}
	h.settle()
	emptyMeta, ok := h.app.panelTabMeta(refEmpty.ID, browserKind, mZH)
	if !ok || emptyMeta.Title != mZH.BrowserPanelTitle() {
		t.Fatalf("新建 0 标签浏览器面板标题必须为 %q，绝不得串用历史旧 URL，实际=%q (ok=%v)",
			mZH.BrowserPanelTitle(), emptyMeta.Title, ok)
	}
	// 同时校验 ExternalUIAdapter.PanelTabMeta 对多实例槽位严格不回落全局 kind 键。
	if extMeta, hasExt := h.app.extUI.PanelTabMeta(refEmpty.ID, browserKind, mZH); hasExt && extMeta.Title != "" {
		t.Fatalf("多实例槽位 PanelTabMeta 不得回落全局 kind 键标题，实际=%+v", extMeta)
	}
	h.app.panelCtrl.Close(refEmpty.ID, true)
	h.settle()

	// Bug 2 & 3 回归：开始页实时浏览器链接来自 BrowserManager，点击精准聚焦目标窗口而不新建空白窗，关闭后立即消失。
	snap := h.app.actions.CollectStartPanePlugins(sid, "", mZH)
	if !snap.HasLiveBrowserLinks || len(snap.BrowserLinks) != 2 {
		t.Fatalf("开始页应实时采集 2 条存活浏览器链接：hasLive=%v links=%+v", snap.HasLiveBrowserLinks, snap.BrowserLinks)
	}
	var elasticLinkTabID, elasticLinkSurf string
	for _, lk := range snap.BrowserLinks {
		if lk.URL == elasticURL {
			elasticLinkTabID = lk.TabID
			elasticLinkSurf = lk.SurfaceID
		}
	}
	if elasticLinkTabID == "" || elasticLinkSurf != surf2 {
		t.Fatalf("实时浏览器链接应准确携带 Elastic tabId 与 surfaceId(%q)：%+v", surf2, snap.BrowserLinks)
	}

	// 切到第 1 个面板后，点击开始页的 Elastic 链接应精准跳回 ref2，且不新增第 3 个空白浏览器面板。
	h.app.panelCtrl.RevealOrFocusTab(ref1.ID)
	h.settle()
	if !h.app.web.FocusBrowserTabByID(sid, elasticLinkSurf, elasticLinkTabID) {
		t.Fatal("FocusBrowserTabByID 聚焦 Elastic 失败")
	}
	h.settle()
	if act, ok := h.app.panelCtrl.ActiveTab(); !ok || act.ID != ref2.ID {
		t.Fatalf("点击开始页 Elastic 链接应聚焦面板 %d，实际=%+v", ref2.ID, act)
	}
	if ids := h.app.panelCtrl.MainTabIDsByKind(state.PanelTabKind(browserKind)); len(ids) != 2 {
		t.Fatalf("聚焦已有浏览器链接不得新建第 3 个空白面板，实际=%v", ids)
	}

	// OpenPluginSlot("plume.browser", "browser-panel") 同样应聚焦现有窗口而非新建空白起始页。
	h.app.actions.OpenPluginSlot(webbrowser.PluginID, webbrowser.PanelSlotID)
	h.settle()
	if ids := h.app.panelCtrl.MainTabIDsByKind(state.PanelTabKind(browserKind)); len(ids) != 2 {
		t.Fatalf("OpenPluginSlot(plume.browser, browser-panel) 应聚焦已有窗口而非新建空白面板，实际=%v", ids)
	}

	// 关闭 Elastic 面板后，开始页链接列表必须立刻移除 Elastic（零「2 个标签」幽灵残留）。
	h.app.panelCtrl.Close(ref2.ID, true)
	h.settle()
	afterClose := h.app.actions.CollectStartPanePlugins(sid, "", mZH)
	if !afterClose.HasLiveBrowserLinks || len(afterClose.BrowserLinks) != 1 || afterClose.BrowserLinks[0].URL != mdnURL {
		t.Fatalf("关闭 Elastic 后开始页链接应立刻仅剩 MDN：%+v", afterClose.BrowserLinks)
	}
	if len(svc.BrowserManager().ListTabs(sid)) != 1 {
		t.Fatalf("关闭 Elastic 面板后会话池应仅剩 1 张 MDN 标签")
	}
}
