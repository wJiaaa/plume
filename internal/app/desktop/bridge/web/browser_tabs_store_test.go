// browser_tabs_store_test.go 验证内置浏览器多会话休眠标签持久化（tabs.json）、重启零建页注回、
// 页内跳转同步、唤醒租约重绑、协议与本地 HTML 安全复核、草稿隔离、删会话/孤儿清理与损坏文件隔离。
package web

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	webpage "plume/internal/app/desktop/bridge/web/page"
	webstorage "plume/internal/app/desktop/bridge/web/storage"
	"strings"
	"sync"
	"testing"
)

func TestBrowserTabsPersistRestoreDormantAndRebindLease(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	workDir := t.TempDir()
	localFile := filepath.Join(workDir, "report.html")
	if err := os.WriteFile(localFile, []byte("<h1>hello</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}

	drv1 := newFakePageDriver()
	svc1 := NewService(ServiceOptions{
		DataDir:    dataDir,
		PageDriver: drv1,
		ResolveSessionCWD: func(string) string {
			return workDir
		},
	})
	lease1 := webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: 1}
	svc1.RegisterLease(lease1)

	// 1. 正式会话打开两个 HTTP 标签 + 一个本地 HTML 标签；草稿池打开一个临时标签（不应落盘）。
	t1, err := webpage.ResolveTarget("https://docs.example.com/start", webpage.PolicyOptions{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	info1, h1, err := svc1.BrowserManager().OpenTabWithLease(ctx, lease1, "sess-1", "panel-1", t1, true, false)
	if err != nil {
		t.Fatal(err)
	}
	// 模拟页内导航跳转与标题变更，syncTabMeta 须同步更新 tab.target.URL。
	fh1 := h1.(*fakeBrowserPageHandle)
	nextURL := "https://docs.example.com/guide/advanced"
	nextTitle := "Advanced Guide"
	fh1.url.Store(&nextURL)
	fh1.title.Store(&nextTitle)
	svc1.BrowserManager().syncTabMeta("sess-1", info1.ID, h1)

	t2, err := webpage.ResolveTarget("https://news.example.com", webpage.PolicyOptions{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	info2, _, err := svc1.BrowserManager().OpenTabWithLease(ctx, lease1, "sess-1", "panel-1", t2, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc1.BrowserManager().UpdateViewport(ctx, "sess-1", info2.ID, ViewportSpec{Preset: ViewportDesktop, Width: 1280, Height: 800, Zoom: 1.25}, false); err != nil {
		t.Fatal(err)
	}

	tLocal, err := webpage.ResolveTarget(localFile, webpage.PolicyOptions{CWD: workDir, DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	infoLocal, _, err := svc1.BrowserManager().OpenTabWithLease(ctx, lease1, "sess-1", "panel-1", tLocal, true, false)
	if err != nil {
		t.Fatal(err)
	}
	// 用户将活跃页切回第一个标签，并给会话临时放行一个来源（重启后不得恢复临时授权）。
	if _, err := svc1.BrowserManager().SwitchTab("sess-1", info1.ID, false); err != nil {
		t.Fatal(err)
	}
	svc1.BrowserManager().ApproveOrigin("sess-1", "https://docs.example.com")

	// 草稿池标签在转正前不得落盘；另一个孤儿会话用于后续 PruneSessions 测试。
	draftTarget, _ := webpage.ResolveTarget("https://draft.example.com", webpage.PolicyOptions{DataDir: dataDir})
	if _, _, err := svc1.BrowserManager().OpenTabWithLease(ctx, lease1, "", "panel-draft", draftTarget, true, false); err != nil {
		t.Fatal(err)
	}
	orphanTarget, _ := webpage.ResolveTarget("https://orphan.example.com", webpage.PolicyOptions{DataDir: dataDir})
	if _, _, err := svc1.BrowserManager().OpenTabWithLease(ctx, lease1, "sess-orphan", "panel-orphan", orphanTarget, true, false); err != nil {
		t.Fatal(err)
	}

	// 2. 关停服务：必须先刷盘再 CloseAll，绝不能把 tabs.json 覆写成空。
	svc1.Close()

	// 3. 模拟进程重启：所有历史标签以休眠态注回，启动期间零 NewBrowserPage 调用。
	drv2 := newFakePageDriver()
	svc2 := NewService(ServiceOptions{
		DataDir:    dataDir,
		PageDriver: drv2,
		ResolveSessionCWD: func(string) string {
			return workDir
		},
	})
	defer svc2.Close()

	drv2.mu.Lock()
	startupCreates := len(drv2.browserReqs)
	drv2.mu.Unlock()
	if startupCreates != 0 {
		t.Fatalf("重启加载休眠标签期间不得创建任何 WebView，got=%d", startupCreates)
	}
	if len(svc2.BrowserManager().ListTabs("")) != 0 {
		t.Fatalf("草稿池临时标签不应跨重启恢复，got=%+v", svc2.BrowserManager().ListTabs(""))
	}
	if svc2.BrowserManager().IsOriginApproved("sess-1", "https://docs.example.com") {
		t.Fatal("临时站点授权白名单不得跨重启持久化")
	}

	restored := svc2.BrowserManager().ListTabs("sess-1")
	if len(restored) != 3 {
		t.Fatalf("expected 3 restored tabs for sess-1, got %d: %+v", len(restored), restored)
	}
	if restored[0].ID != info1.ID || !restored[0].ActiveForUser || restored[0].Loaded ||
		restored[0].URL != "https://docs.example.com/guide/advanced" || restored[0].Title != "Advanced Guide" {
		t.Fatalf("first restored tab mismatch: %+v", restored[0])
	}
	if restored[1].ID != info2.ID || restored[1].Loaded || restored[1].Viewport.Preset != ViewportDesktop || restored[1].Viewport.Zoom != 1.25 {
		t.Fatalf("second restored tab viewport mismatch: %+v", restored[1])
	}
	if restored[2].ID != infoLocal.ID || restored[2].Loaded || restored[2].LocalPath != tLocal.LocalPath ||
		!strings.HasPrefix(restored[2].URL, "file://") || webpage.CanonicalURLKey(restored[2].URL) != webpage.CanonicalURLKey(tLocal.URL) {
		t.Fatalf("local html restored tab mismatch (must preserve canonical file:// URL): %+v wantURL=%q", restored[2], tLocal.URL)
	}
	// 3b. 恢复的本地 HTML 获批后须通过 CheckPageApproved，且再次 OpenTabWithLease 应命中去重而非新建重复标签。
	svc2.BrowserManager().ApproveFile("sess-1", tLocal.LocalPath)
	if siteKey, ok := svc2.BrowserManager().CheckPageApproved("sess-1", restored[2].URL, restored[2].LocalPath); !ok {
		t.Fatalf("restored local html should pass CheckPageApproved after approval: url=%q key=%q", restored[2].URL, siteKey)
	}

	// 4. 新插件实例重绑租约并唤醒活跃休眠标签，打开的是最新页内跳转地址。
	lease2 := webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: 2}
	svc2.RegisterLease(lease2)
	if err := svc2.BrowserManager().BindDormantTabLease("sess-1", info1.ID, lease2, "panel-new"); err != nil {
		t.Fatalf("BindDormantTabLease failed: %v", err)
	}
	wokenInfo, wokenHandle, err := svc2.BrowserManager().UserNavigate(ctx, "sess-1", info1.ID, "reload")
	if err != nil {
		t.Fatalf("UserNavigate wake failed: %v", err)
	}
	if !wokenInfo.Loaded || wokenHandle.URL() != "https://docs.example.com/guide/advanced" {
		t.Fatalf("woken tab should load latest navigated URL: info=%+v handleURL=%q", wokenInfo, wokenHandle.URL())
	}
	// 同文件重新打开应命中原有休眠标签去重，标签数仍保持 3。
	dedupLocal, _, err := svc2.BrowserManager().OpenTabWithLease(ctx, lease2, "sess-1", "panel-new", tLocal, true, false)
	if err != nil || dedupLocal.ID != infoLocal.ID || len(svc2.BrowserManager().ListTabs("sess-1")) != 3 {
		t.Fatalf("reopening same local html must deduplicate existing dormant tab: err=%v got=%+v count=%d",
			err, dedupLocal, len(svc2.BrowserManager().ListTabs("sess-1")))
	}

	// 5. 本地 HTML 文件若在重启后被删除，唤醒时必须被安全拦截（先关闭前面已唤醒的句柄再模拟新重启删除）。
	svc2.Close()
	if err := os.Remove(localFile); err != nil {
		t.Fatal(err)
	}
	svc2b := NewService(ServiceOptions{DataDir: dataDir, PageDriver: newFakePageDriver()})
	lease2b := webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: 3}
	svc2b.RegisterLease(lease2b)
	if err := svc2b.BrowserManager().BindDormantTabLease("sess-1", infoLocal.ID, lease2b, "panel-new"); err != nil {
		t.Fatalf("BindDormantTabLease local failed: %v", err)
	}
	if _, _, err := svc2b.BrowserManager().UserNavigate(ctx, "sess-1", infoLocal.ID, "reload"); !errors.Is(err, webpage.ErrInvalidLocalHTML) {
		t.Fatalf("deleted local html must fail with ErrInvalidLocalHTML on wake, got %v", err)
	}

	// 6. PruneSessions 仅清除启动恢复的孤儿会话，绝不误删启动后新建的正式会话；重启后孤儿不再复活。
	tPostStart, err := webpage.ResolveTarget("https://post-start.example.com/new", webpage.PolicyOptions{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc2b.BrowserManager().OpenTabWithLease(ctx, lease2b, "sess-post-start", "panel-new", tPostStart, true, false); err != nil {
		t.Fatalf("open post-start session tab: %v", err)
	}
	if pruned := svc2b.BrowserManager().PruneSessions(map[string]bool{"sess-1": true}); pruned != 1 {
		t.Fatalf("expected 1 startup orphan session pruned, got %d", pruned)
	}
	if len(svc2b.BrowserManager().ListTabs("sess-post-start")) != 1 {
		t.Fatal("PruneSessions must not delete sessions created after startup")
	}
	svc2b.Close()

	svc3 := NewService(ServiceOptions{DataDir: dataDir, PageDriver: newFakePageDriver()})
	defer svc3.Close()
	if len(svc3.BrowserManager().ListTabs("sess-orphan")) != 0 {
		t.Fatal("pruned orphan session tabs should not reappear after restart")
	}
	if len(svc3.BrowserManager().ListTabs("sess-1")) != 3 || len(svc3.BrowserManager().ListTabs("sess-post-start")) != 1 {
		t.Fatalf("surviving sessions should remain after prune+restart: sess-1=%d post=%d",
			len(svc3.BrowserManager().ListTabs("sess-1")), len(svc3.BrowserManager().ListTabs("sess-post-start")))
	}
}

func TestBrowserTabsFreezeBeforeRevokeLeaseAndEmptyClose(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	workDir := t.TempDir()
	localFile := filepath.Join(workDir, "report.html")
	if err := os.WriteFile(localFile, []byte("<html><body>report</body></html>"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. 复现真实正常退出顺序：开页（HTTP + 本地 HTML）-> 冻结持久化 -> 插件关闭撤租约清空内存 -> Service.Close -> 重启恢复。
	svc1 := NewService(ServiceOptions{DataDir: dataDir, PageDriver: newFakePageDriver()})
	lease1 := webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: 1}
	svc1.RegisterLease(lease1)

	tHTTP, err := webpage.ResolveTarget("https://keep.example.com/a", webpage.PolicyOptions{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	tLocal, err := webpage.ResolveTarget(localFile, webpage.PolicyOptions{CWD: workDir, DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	infoHTTP, _, err := svc1.BrowserManager().OpenTabWithLease(ctx, lease1, "sess-exit", "panel-1", tHTTP, true, false)
	if err != nil {
		t.Fatal(err)
	}
	infoLocal, _, err := svc1.BrowserManager().OpenTabWithLease(ctx, lease1, "sess-exit", "panel-1", tLocal, true, false)
	if err != nil {
		t.Fatal(err)
	}

	// 先冻结并排空，再模拟 pluginRT.Close() 撤销全部租约（此时内存池已被撤空），最后 Service.Close()。
	svc1.BrowserManager().FlushAndStopTabsPersistence()
	svc1.RevokeLease(lease1)
	if len(svc1.BrowserManager().ListTabs("sess-exit")) != 0 {
		t.Fatal("RevokeLease should clear bound in-memory tabs before Service.Close")
	}
	svc1.Close()

	// 2. 重启后 2 张标签均应保留；仅唤醒 1 张、另 1 张保持休眠，再按相同退出顺序退出仍须保留 2 张。
	svc2 := NewService(ServiceOptions{DataDir: dataDir, PageDriver: newFakePageDriver()})
	tabs2 := svc2.BrowserManager().ListTabs("sess-exit")
	if len(tabs2) != 2 || tabs2[0].ID != infoHTTP.ID || tabs2[1].ID != infoLocal.ID {
		t.Fatalf("all tabs must survive freeze -> RevokeLease -> Close: %+v", tabs2)
	}
	lease2 := webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: 2}
	svc2.RegisterLease(lease2)
	if err := svc2.BrowserManager().BindDormantTabLease("sess-exit", infoHTTP.ID, lease2, "panel-2"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc2.BrowserManager().UserNavigate(ctx, "sess-exit", infoHTTP.ID, "reload"); err != nil {
		t.Fatal(err)
	}
	svc2.BrowserManager().FlushAndStopTabsPersistence()
	svc2.RevokeLease(lease2)
	svc2.Close()

	// 3. 第三次启动 2 张均在；用户主动关闭全部标签后按真实退出顺序退出，重启应为空。
	svc3 := NewService(ServiceOptions{DataDir: dataDir, PageDriver: newFakePageDriver()})
	if got := svc3.BrowserManager().ListTabs("sess-exit"); len(got) != 2 {
		t.Fatalf("mixed awake+dormant tabs must survive freeze -> RevokeLease -> Close: %+v", got)
	}
	if err := svc3.BrowserManager().CloseTab("sess-exit", infoHTTP.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc3.BrowserManager().CloseTab("sess-exit", infoLocal.ID); err != nil {
		t.Fatal(err)
	}
	svc3.BrowserManager().FlushAndStopTabsPersistence()
	svc3.Close()

	svc4 := NewService(ServiceOptions{DataDir: dataDir, PageDriver: newFakePageDriver()})
	defer svc4.Close()
	if got := svc4.BrowserManager().ListTabs("sess-exit"); len(got) != 0 {
		t.Fatalf("closing last tab must persist empty pool across restart: %+v", got)
	}
}

func TestBrowserTabCloneLeaseMapConcurrentCOW(t *testing.T) {
	ctx := context.Background()
	svc := NewService(ServiceOptions{DataDir: t.TempDir(), PageDriver: newFakePageDriver()})
	defer svc.Close()
	lease := webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: 1}
	svc.RegisterLease(lease)
	target, err := webpage.ResolveTarget("https://cow.example.com", webpage.PolicyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	info, _, err := svc.BrowserManager().OpenTabWithLease(ctx, lease, "sess-cow", "panel-cow", target, true, false)
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		actor := AgentActor{ID: "ag-1", Label: "Agent 1"}
		for range 80 {
			svc.BrowserManager().SetTabAgentLock("sess-cow", info.ID, actor, "act", 1, 1)
			svc.BrowserManager().ReleaseTabAgentLock("sess-cow", info.ID, actor.ID, "done")
		}
	}()
	go func() {
		defer wg.Done()
		for range 80 {
			_ = svc.BrowserManager().ListTabs("sess-cow")
		}
	}()
	wg.Wait()
}

func TestBrowserTabsRestoreRejectsUnsafeEntriesAndQuarantinesCorruptFile(t *testing.T) {
	dataDir := t.TempDir()
	tabsPath := webstorage.BrowserTabsFilePath(dataDir)
	if err := os.MkdirAll(filepath.Dir(tabsPath), 0o700); err != nil {
		t.Fatal(err)
	}

	// 1. 注入非法协议、过期 plume-local://、敏感目录与合法 URL 混排快照，启动时仅放行合法项。
	crafted := webstorage.PersistedBrowserTabs{
		Version: 1,
		Pools: map[string]webstorage.PersistedBrowserSession{
			"sess-sec": {
				ActiveTabID: "tab-bad-1",
				Tabs: []webstorage.PersistedBrowserTab{
					{ID: "tab-bad-1", Kind: webpage.TargetHTTP, URL: "javascript:alert(1)", Title: "XSS"},
					{ID: "tab-bad-2", Kind: webpage.TargetHTTP, URL: "plume-local://stale-tok/a.html", Title: "Stale"},
					{ID: "tab-bad-3", Kind: webpage.TargetHTTP, URL: "about:blank", Title: "Blank"},
					{ID: "tab-bad-4", Kind: webpage.TargetLocalHTML, LocalPath: filepath.Join(dataDir, "secret.html"), Title: "DataDir"},
					{ID: "tab-ok", Kind: webpage.TargetHTTP, URL: "https://safe.example.com/page", Title: "Safe"},
				},
			},
			"_default": {
				ActiveTabID: "tab-draft",
				Tabs:        []webstorage.PersistedBrowserTab{{ID: "tab-draft", Kind: webpage.TargetHTTP, URL: "https://draft.example.com"}},
			},
		},
	}
	raw, err := json.Marshal(crafted)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tabsPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	svc := NewService(ServiceOptions{DataDir: dataDir, PageDriver: newFakePageDriver()})
	tabs := svc.BrowserManager().ListTabs("sess-sec")
	if len(tabs) != 1 || tabs[0].ID != "tab-ok" || tabs[0].URL != "https://safe.example.com/page" || !tabs[0].ActiveForUser {
		t.Fatalf("only safe tab should survive startup validation: %+v", tabs)
	}
	if len(svc.BrowserManager().ListTabs("")) != 0 {
		t.Fatal("_default draft pool must be ignored on startup load")
	}
	svc.Close()

	// 2. 损坏的 tabs.json 须安全隔离而不阻断 Service 启动。
	badDir := t.TempDir()
	badPath := webstorage.BrowserTabsFilePath(badDir)
	if err := os.MkdirAll(filepath.Dir(badPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badPath, []byte("{corrupt json"), 0o600); err != nil {
		t.Fatal(err)
	}
	svcBad := NewService(ServiceOptions{DataDir: badDir, PageDriver: newFakePageDriver()})
	defer svcBad.Close()
	if len(svcBad.BrowserManager().ListTabs("sess-sec")) != 0 {
		t.Fatal("corrupt tabs.json should degrade to empty pool")
	}
	matches, _ := filepath.Glob(badPath + ".corrupt-*.bak")
	if len(matches) == 0 {
		t.Fatal("expected corrupt tabs.json to be quarantined as .corrupt-*.bak")
	}
}
