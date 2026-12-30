// browser_surfaces_test.go 验证多浏览器窗口按 surfaceID 与持久化 windowKey 严格隔离、同址并行打开、
// 单窗关闭、单页跨窗迁移（MoveTabToSurface）、弹出窗可见性防 LRU 淘汰与重启分窗持久化恢复。
package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	webpage "plume/internal/app/desktop/bridge/web/page"
	"testing"

	"github.com/egoist/mygo"
)

func TestBrowserMultiSurfaceSameURLAndIsolation(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	drv := newFakePageDriver()
	svc := NewService(ServiceOptions{DataDir: dataDir, PageDriver: drv})
	defer svc.Close()

	lease := webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: 1}
	svc.RegisterLease(lease)

	const (
		sid   = "sess-multi"
		surf1 = "ext:plume.browser:browser-panel:1"
		surf2 = "ext:plume.browser:browser-panel:2"
	)
	mgr := svc.BrowserManager()
	mgr.BindSurfaceWindowKey(sid, surf1, "browser:win-1", true, false)
	mgr.BindSurfaceWindowKey(sid, surf2, "browser:win-2", false, false)

	// 1. 两个独立窗口同时打开完全相同的 URL：必须各自创建独立标签与独立句柄，互不复用也不覆盖。
	sameTarget, err := webpage.ResolveTarget("https://docs.example.com/shared", webpage.PolicyOptions{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	t1, h1, err := mgr.OpenTabWithLease(ctx, lease, sid, surf1, sameTarget, false, false)
	if err != nil {
		t.Fatalf("win1 open same URL: %v", err)
	}
	t2, h2, err := mgr.OpenTabWithLease(ctx, lease, sid, surf2, sameTarget, false, false)
	if err != nil {
		t.Fatalf("win2 open same URL: %v", err)
	}
	if t1.ID == t2.ID || h1 == h2 {
		t.Fatalf("不同窗口打开同 URL 必须分配独立标签与句柄：t1=%s t2=%s", t1.ID, t2.ID)
	}
	if t1.SurfaceID != surf1 || t1.WindowKey != "browser:win-1" {
		t.Fatalf("win1 标签归属异常：%+v", t1)
	}
	if t2.SurfaceID != surf2 || t2.WindowKey != "browser:win-2" {
		t.Fatalf("win2 标签归属异常：%+v", t2)
	}

	// 2. 窗内再打开第二个标签：同窗按 URL 去重，且 ListTabsForSurface/TryResolveHandleForSurface 严格隔离，
	//    而 Agent 使用的 ListTabs 仍能看见整个会话全部窗口的标签。
	extraTarget, _ := webpage.ResolveTarget("https://news.example.com/feed", webpage.PolicyOptions{DataDir: dataDir})
	t1b, _, err := mgr.OpenTabWithLease(ctx, lease, sid, surf1, extraTarget, true, false)
	if err != nil {
		t.Fatalf("win1 open second tab: %v", err)
	}
	// 同窗再次打开同 URL 复用原标签，不重复建页。
	t1Dup, _, err := mgr.OpenTabWithLease(ctx, lease, sid, surf1, sameTarget, true, false)
	if err != nil {
		t.Fatalf("win1 reopen same URL: %v", err)
	}
	if t1Dup.ID != t1.ID {
		t.Fatalf("同窗重复打开同 URL 应复用原标签 %s，实际 %s", t1.ID, t1Dup.ID)
	}

	w1Tabs := mgr.ListTabsForSurface(sid, surf1)
	w2Tabs := mgr.ListTabsForSurface(sid, surf2)
	allTabs := mgr.ListTabs(sid)
	if len(w1Tabs) != 2 || len(w2Tabs) != 1 || len(allTabs) != 3 {
		t.Fatalf("分窗与全会话列表数量不符：w1=%d w2=%d all=%d", len(w1Tabs), len(w2Tabs), len(allTabs))
	}
	if r1, _, _, ok := mgr.TryResolveHandleForSurface(sid, surf1, ""); !ok || r1.ID != t1.ID || !r1.ActiveForUser {
		t.Fatalf("win1 活跃标签解析异常：ok=%v info=%+v", ok, r1)
	}
	if r2, _, _, ok := mgr.TryResolveHandleForSurface(sid, surf2, ""); !ok || r2.ID != t2.ID || !r2.ActiveForUser {
		t.Fatalf("win2 活跃标签解析异常：ok=%v info=%+v", ok, r2)
	}
	// 切回 t1b 仅影响 win1，不影响 win2。
	if _, err := mgr.SwitchTab(sid, t1b.ID, false); err != nil {
		t.Fatal(err)
	}
	if r1, _, _, ok := mgr.TryResolveHandleForSurface(sid, surf1, ""); !ok || r1.ID != t1b.ID {
		t.Fatalf("win1 切换活跃标签失败：ok=%v info=%+v", ok, r1)
	}
	if r2, _, _, ok := mgr.TryResolveHandleForSurface(sid, surf2, ""); !ok || r2.ID != t2.ID {
		t.Fatalf("win1 切页不得改变 win2 活跃标签：ok=%v info=%+v", ok, r2)
	}

	// 3. 关闭 win2 仅关闭 win2 的标签与句柄，win1 全部标签与句柄保持存活。
	closed := mgr.CloseSurfaceTabs(sid, surf2)
	if closed != 1 {
		t.Fatalf("CloseSurfaceTabs(surf2) 应关闭 1 张标签，实际=%d", closed)
	}
	if !h2.(*fakeBrowserPageHandle).closed.Load() {
		t.Fatal("关闭 win2 后其 WebView 句柄必须立即关闭")
	}
	if h1.(*fakeBrowserPageHandle).closed.Load() {
		t.Fatal("关闭 win2 不得误关 win1 句柄")
	}
	if rem1 := mgr.ListTabsForSurface(sid, surf1); len(rem1) != 2 {
		t.Fatalf("关闭 win2 后 win1 应保留全部 2 张标签，实际=%d", len(rem1))
	}

	// 4. 关闭最后一个窗口（ReleaseSurfaceOwnership + UnloadSessionHandles）后用新 tabID/windowKey 重开，
	//    历史休眠标签必须被新窗口完整认领而非沦为孤儿标签。
	mgr.UnloadSessionHandles(sid)
	mgr.ReleaseSurfaceOwnership(sid, surf1)
	const surf3 = "ext:plume.browser:browser-panel:3"
	mgr.BindSurfaceWindowKey(sid, surf3, "browser:win-3", true, false)
	if adopted := mgr.ListTabsForSurface(sid, surf3); len(adopted) != 2 {
		t.Fatalf("关闭最后窗口后重开应认领全部 2 张休眠标签，实际=%d (%+v)", len(adopted), adopted)
	}
}

func TestBrowserMoveTabToSurfaceDetachesOldHandleAndPreservesSiblings(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	drv := newFakePageDriver()
	svc := NewService(ServiceOptions{DataDir: dataDir, PageDriver: drv})
	defer svc.Close()

	lease := webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: 1}
	svc.RegisterLease(lease)

	const (
		sid   = "sess-move"
		surf1 = "ext:plume.browser:browser-panel:10"
		surf2 = "ext:plume.browser:browser-panel:20"
	)
	mgr := svc.BrowserManager()
	mgr.BindSurfaceWindowKey(sid, surf1, "browser:src", true, false)

	u1, _ := webpage.ResolveTarget("https://alpha.example.com", webpage.PolicyOptions{DataDir: dataDir})
	u2, _ := webpage.ResolveTarget("https://beta.example.com", webpage.PolicyOptions{DataDir: dataDir})
	tabA, hA, err := mgr.OpenTabWithLease(ctx, lease, sid, surf1, u1, true, false)
	if err != nil {
		t.Fatal(err)
	}
	tabB, hB, err := mgr.OpenTabWithLease(ctx, lease, sid, surf1, u2, true, false)
	if err != nil {
		t.Fatal(err)
	}

	// 将 tabB 从 surf1 撕出移至新窗口 surf2：旧窗句柄 hB 必须关闭，原窗保留 tabA 且 hA 不受影响。
	moved, err := mgr.MoveTabToSurface(sid, tabB.ID, lease, surf2, "browser:dst")
	if err != nil {
		t.Fatalf("MoveTabToSurface failed: %v", err)
	}
	if moved.ID != tabB.ID || moved.SurfaceID != surf2 || moved.WindowKey != "browser:dst" || moved.Loaded {
		t.Fatalf("迁移后标签元信息不符：%+v", moved)
	}
	if !hB.(*fakeBrowserPageHandle).closed.Load() {
		t.Fatal("MoveTabToSurface 必须销毁原窗旧句柄以供目标窗按新工厂重建")
	}
	if hA.(*fakeBrowserPageHandle).closed.Load() {
		t.Fatal("MoveTabToSurface 不得影响原窗其余兄弟标签句柄")
	}
	if s1Tabs := mgr.ListTabsForSurface(sid, surf1); len(s1Tabs) != 1 || s1Tabs[0].ID != tabA.ID || !s1Tabs[0].ActiveForUser {
		t.Fatalf("原窗应仅剩 tabA 且自动恢复为活跃页，实际=%+v", s1Tabs)
	}
	if s2Tabs := mgr.ListTabsForSurface(sid, surf2); len(s2Tabs) != 1 || s2Tabs[0].ID != tabB.ID || !s2Tabs[0].ActiveForUser {
		t.Fatalf("目标窗应拥有 tabB 且为活跃页，实际=%+v", s2Tabs)
	}

	// 在目标窗按新表面工厂唤醒 tabB，验证新句柄绑定 surf2。
	_, newH, err := mgr.ResolveHandle(ctx, sid, tabB.ID, false)
	if err != nil || newH == nil || newH == hB {
		t.Fatalf("目标窗重新解析 tabB 句柄失败：err=%v same=%v", err, newH == hB)
	}
	if gotSurf := newH.(*fakeBrowserPageHandle).binding.SurfaceID; gotSurf != surf2 {
		t.Fatalf("重建后新句柄应绑定 %q，实际=%q", surf2, gotSurf)
	}
}

func TestBrowserVisiblePopoutSurfaceProtectedFromLRUEviction(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	drv := newFakePageDriver()
	svc := NewService(ServiceOptions{DataDir: dataDir, PageDriver: drv})
	defer svc.Close()

	lease := webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: 1}
	svc.RegisterLease(lease)
	mgr := svc.BrowserManager()

	const popSurf = "ext:plume.browser:browser-panel:99"
	tPop, _ := webpage.ResolveTarget("https://pinned.example.com", webpage.PolicyOptions{DataDir: dataDir})
	_, hPop, err := mgr.OpenTabWithLease(ctx, lease, "sess-pop", popSurf, tPop, true, false)
	if err != nil {
		t.Fatal(err)
	}
	// 标记弹出窗可见：随后再开 MaxWarmSessions+1 个其他会话，弹出窗所属会话绝不得被 LRU 淘汰。
	mgr.SetSurfaceVisible("sess-pop", popSurf, true)
	for i := range MaxWarmSessions + 1 {
		otherSID := "sess-other-" + string(rune('a'+i))
		tgt, _ := webpage.ResolveTarget("https://other.example.com/"+otherSID, webpage.PolicyOptions{DataDir: dataDir})
		if _, _, err := mgr.OpenTabWithLease(ctx, lease, otherSID, "ext:plume.browser:browser-panel:1", tgt, true, false); err != nil {
			t.Fatal(err)
		}
	}
	if hPop.(*fakeBrowserPageHandle).closed.Load() {
		t.Fatal("可见独立弹出窗所属会话句柄不得被跨会话 LRU 淘汰")
	}

	// 弹出窗关闭后取消可见保护，再开新会话时允许正常按 LRU 淘汰。
	mgr.SetSurfaceVisible("sess-pop", popSurf, false)
	extra, _ := webpage.ResolveTarget("https://other.example.com/evict-trigger", webpage.PolicyOptions{DataDir: dataDir})
	if _, _, err := mgr.OpenTabWithLease(ctx, lease, "sess-trigger", "ext:plume.browser:browser-panel:1", extra, true, false); err != nil {
		t.Fatal(err)
	}
	if !hPop.(*fakeBrowserPageHandle).closed.Load() {
		t.Fatal("取消弹出窗可见保护后应恢复按跨会话 LRU 淘汰最旧会话句柄")
	}
}

func TestBrowserTabsPersistWindowKeyAndRehydrateMultiWindow(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()

	// 1. 两个窗口保存相同 URL 到 tabs.json，重启后必须保留各自 WindowKey 并可分别绑定回不同新 surfaceID。
	svc1 := NewService(ServiceOptions{DataDir: dataDir, PageDriver: newFakePageDriver()})
	lease1 := webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: 1}
	svc1.RegisterLease(lease1)
	mgr1 := svc1.BrowserManager()
	mgr1.BindSurfaceWindowKey("s-persist", "ext:plume.browser:browser-panel:1", "win-key-A", true, false)
	mgr1.BindSurfaceWindowKey("s-persist", "ext:plume.browser:browser-panel:2", "win-key-B", false, false)

	shared, _ := webpage.ResolveTarget("https://same.example.com/dashboard", webpage.PolicyOptions{DataDir: dataDir})
	if _, _, err := mgr1.OpenTabWithLease(ctx, lease1, "s-persist", "ext:plume.browser:browser-panel:1", shared, true, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mgr1.OpenTabWithLease(ctx, lease1, "s-persist", "ext:plume.browser:browser-panel:2", shared, true, false); err != nil {
		t.Fatal(err)
	}
	svc1.Close()

	svc2 := NewService(ServiceOptions{DataDir: dataDir, PageDriver: newFakePageDriver()})
	defer svc2.Close()
	mgr2 := svc2.BrowserManager()
	restored := mgr2.ListTabs("s-persist")
	if len(restored) != 2 {
		t.Fatalf("重启后不同 windowKey 的同 URL 标签应全部保留，实际=%d (%+v)", len(restored), restored)
	}
	// 新进程分配新的 tabID 101/102，按原 windowKey 精准认领各自休眠标签。
	mgr2.BindSurfaceWindowKey("s-persist", "ext:plume.browser:browser-panel:101", "win-key-A", true, false)
	mgr2.BindSurfaceWindowKey("s-persist", "ext:plume.browser:browser-panel:102", "win-key-B", false, false)
	if wA := mgr2.ListTabsForSurface("s-persist", "ext:plume.browser:browser-panel:101"); len(wA) != 1 || wA[0].WindowKey != "win-key-A" {
		t.Fatalf("win-key-A 恢复认领失败：%+v", wA)
	}
	if wB := mgr2.ListTabsForSurface("s-persist", "ext:plume.browser:browser-panel:102"); len(wB) != 1 || wB[0].WindowKey != "win-key-B" {
		t.Fatalf("win-key-B 恢复认领失败：%+v", wB)
	}

	// 2. 向后兼容旧版无 windowKey 字段的 tabs.json：加载后由首个主窗通过 adoptUnassigned 无缝收编。
	legacyDir := t.TempDir()
	tabsPath := filepath.Join(legacyDir, "plugins-data", webpage.BrowserPluginID, "tabs.json")
	if err := os.MkdirAll(filepath.Dir(tabsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	legacyJSON, _ := json.Marshal(map[string]any{
		"version": 1,
		"pools": map[string]any{
			"s-legacy": map[string]any{
				"activeTabId": "legacy-1",
				"tabs": []map[string]any{
					{"id": "legacy-1", "kind": "http", "url": "https://legacy.example.com", "title": "Legacy"},
				},
			},
		},
	})
	if err := os.WriteFile(tabsPath, legacyJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	svcLegacy := NewService(ServiceOptions{DataDir: legacyDir, PageDriver: newFakePageDriver()})
	defer svcLegacy.Close()
	mgrLegacy := svcLegacy.BrowserManager()
	mgrLegacy.BindSurfaceWindowKey("s-legacy", "ext:plume.browser:browser-panel:5", "win-new-1", true, false)
	if got := mgrLegacy.ListTabsForSurface("s-legacy", "ext:plume.browser:browser-panel:5"); len(got) != 1 || got[0].ID != "legacy-1" || got[0].WindowKey != "win-new-1" {
		t.Fatalf("旧版无 windowKey 持久化标签应被主窗无缝收编：%+v", got)
	}
}

func TestBrowserColdOpenSlotSurfaceAdoptedAndSyncedByFirstPanel(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	cwd := t.TempDir()
	if realCWD, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = realCWD
	}
	htmlPath := filepath.Join(cwd, "cold.html")
	if err := os.WriteFile(htmlPath, []byte("<h1>cold</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}

	drv := newFakePageDriver()
	svc := NewService(ServiceOptions{
		DataDir:           dataDir,
		PageDriver:        drv,
		ResolveSessionCWD: func(string) string { return cwd },
	})
	defer svc.Close()
	BindActiveService(svc)
	defer BindActiveService(nil)

	lease := webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: 1}
	svc.RegisterLease(lease)
	mgr := svc.BrowserManager()

	const (
		sid      = "sess-cold-link"
		concrete = "browser:1"
	)

	// 1. 面板尚未打开时以通用槽位表面 "browser" 打开远端 URL 与本地 HTML。
	remoteTarget, err := webpage.ResolveTarget("https://api.open-meteo.com/v1/forecast", webpage.PolicyOptions{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	remoteTab, _, err := mgr.OpenTabWithLease(ctx, lease, sid, webpage.BrowserPanelKind, remoteTarget, true, false)
	if err != nil {
		t.Fatalf("cold open remote tab failed: %v", err)
	}
	localTarget, err := webpage.ResolveTarget(htmlPath, webpage.PolicyOptions{CWD: cwd, DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	mgr.ApproveFile(sid, localTarget.LocalPath)
	localTab, _, err := mgr.OpenTabWithLease(ctx, lease, sid, webpage.BrowserPanelKind, localTarget, true, false)
	if err != nil {
		t.Fatalf("cold open local tab failed: %v", err)
	}
	callerPage := new(mygo.Page)
	_, localURL := svc.RegisterLocalHTML(webpage.PageBinding{
		Lease: lease, SessionID: sid, ResourceID: localTab.ID, SurfaceID: webpage.BrowserPanelKind, MountSeq: 1,
	}, htmlPath, callerPage, webpage.PolicyOptions{CWD: cwd, DataDir: dataDir})
	if localURL == "" {
		t.Fatal("RegisterLocalHTML for unassigned browser slot failed")
	}

	// 2. 首个原生浏览器面板挂载具体表面 "browser:1"，必须完整认领 "browser" 槽位下的标签并迁移本地令牌。
	mainWV := func(mygo.WebViewOptions) *mygo.WebView { return nil }
	seq1, _ := svc.SyncSurfaceMountSeq(lease, concrete, true, 1, "main", false, mainWV)
	if !mgr.BindSurfaceWindowKey(sid, concrete, "browser:win-1", true, false) {
		t.Fatal("BindSurfaceWindowKey 必须认领未绑定具体实例的 \"browser\" 槽位标签")
	}
	adopted := mgr.ListTabsForSurface(sid, concrete)
	if len(adopted) != 2 {
		t.Fatalf("首个浏览器面板应认领全部 2 张冷启动标签，实际=%d (%+v)", len(adopted), adopted)
	}

	callLocal := func() int {
		req := httptest.NewRequest(http.MethodGet, localURL, nil)
		req = req.WithContext(WithCallerPage(req.Context(), callerPage))
		rr := httptest.NewRecorder()
		LocalHTMLHandler().ServeHTTP(rr, req)
		return rr.Code
	}
	if code := callLocal(); code != http.StatusOK {
		t.Fatalf("认领到 %q 后既有本地 HTML 令牌应继续放行，got=%d", concrete, code)
	}
	// 弹出独立窗使 "browser:1" 的 MountSeq 递增后，已同步迁移到该表面的本地令牌必须随之失效。
	popWV := func(mygo.WebViewOptions) *mygo.WebView { return nil }
	if seq2, changed := svc.SyncSurfaceMountSeq(lease, concrete, true, seq1+1, "popout-1", true, popWV); !changed || seq2 <= seq1 {
		t.Fatalf("popout sync expected seq bump, got seq=%d changed=%v", seq2, changed)
	}
	if code := callLocal(); code != http.StatusForbidden {
		t.Fatalf("弹出移窗使 %q 失效后，被认领标签的本地令牌应立即返回 403，实际=%d", concrete, code)
	}

	// 3. 验证未及认领时在具体表面重复打开同 URL 可直接复用并升级归属，不产生重复孤儿标签。
	dupTarget, _ := webpage.ResolveTarget("https://dedup.example.com/page", webpage.PolicyOptions{DataDir: dataDir})
	const sidDedup = "sess-cold-dedup"
	firstTab, _, err := mgr.OpenTabWithLease(ctx, lease, sidDedup, webpage.BrowserPanelKind, dupTarget, true, false)
	if err != nil {
		t.Fatal(err)
	}
	secondTab, _, err := mgr.OpenTabWithLease(ctx, lease, sidDedup, "browser:2", dupTarget, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if secondTab.ID != firstTab.ID || secondTab.SurfaceID != "browser:2" {
		t.Fatalf("具体表面打开同 URL 应直接复用并升级无主标签 %s，实际=%+v", firstTab.ID, secondTab)
	}
	if all := mgr.ListTabs(sidDedup); len(all) != 1 {
		t.Fatalf("去重复用后不应残留孤儿标签，实际=%d (%+v)", len(all), all)
	}

	// 4. 验证 browserPage 认领后的 currentBinding 与 rebindSurface 同步切换表面。
	bp := newBrowserPage(nil, svc, webpage.PageBinding{
		Lease: lease, SessionID: sid, ResourceID: remoteTab.ID, SurfaceID: webpage.BrowserPanelKind, MountSeq: 1,
	}, nil, remoteTarget.URL, "Open-Meteo", webpage.PolicyOptions{}, false)
	bp.rebindSurface(concrete, 3)
	gotBind := bp.currentBinding()
	if gotBind.SurfaceID != concrete || gotBind.MountSeq != 3 {
		t.Fatalf("rebindSurface 后 currentBinding 未同步：got=%+v want surface=%q seq=3", gotBind, concrete)
	}
}
