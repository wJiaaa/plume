// lifecycle_inspect_test.go 验证草稿无损过继、元素检视轮询按规范 poolSID 键取消与防迟到误删、
// DevTools 与崩溃恢复、Popout 跨窗 MountSeq 交接、标题防抖通知与起始页资产孤儿自动清理。
package panelctrl

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"

	deskweb "plume/internal/app/desktop/bridge/web"
	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/browserdata"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
)

func TestAdoptDraftMigratesBrowserPoolWithoutStealingFocus(t *testing.T) {
	dataDir := t.TempDir()
	drv := &fakeWebDriver{}
	svc := deskweb.NewService(deskweb.ServiceOptions{DataDir: dataDir, PageDriver: drv})
	defer svc.Close()

	activeSID := "sess-other"
	pctrl := newFakePanelController()
	pctrl.addTab(statewf.PanelTabRef{
		ID:    11,
		Kind:  string(statewf.PanelBrowser),
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: ""},
	}, false)

	bctrl := New(Deps{
		Service:         svc,
		PanelCtrl:       pctrl,
		ActiveSessionID: func() string { return activeSID },
	})
	defer bctrl.Close()

	prep, err := svc.BrowserManager().PrepareOpenTab("", webpage.ResolvedTarget{
		URL: "https://example.com/draft", DisplayLabel: "Draft Spec",
	}, true, false)
	if err != nil {
		t.Fatal(err)
	}
	bctrl.BindPanelTabSession(11, "")
	surf11 := bctrl.BrowserSurfaceID(11)
	bctrl.SetUserPinnedTab(surf11, true)
	bctrl.markUserDismissed("")

	bctrl.AdoptDraft("sess-promoted")

	if activeSID != "sess-other" {
		t.Fatalf("AdoptDraft 不得改变当前活跃会话：%q", activeSID)
	}
	if len(pctrl.adoptedTo) != 1 || pctrl.adoptedTo[0] != "sess-promoted" {
		t.Fatalf("PanelCtrl.AdoptDraft 未收到目标会话：%+v", pctrl.adoptedTo)
	}
	if !bctrl.IsUserPinnedTab(surf11) {
		t.Fatal("userPinnedTab 按 surfID 键应在草稿过继后保留")
	}
	if got := bctrl.ResolvePrimarySurfaceID("sess-promoted"); got != surf11 {
		t.Fatalf("AdoptDraft 后 ResolvePrimarySurfaceID 应指向 %q，got=%q", surf11, got)
	}
	snaps := bctrl.SnapshotBrowserPanelContext("sess-promoted")
	if len(snaps) != 1 || snaps[0].TabID != prep.Info.ID || snaps[0].URL != "https://example.com/draft" {
		t.Fatalf("SnapshotBrowserPanelContext 迁移结果异常：%+v", snaps)
	}
	if len(bctrl.SnapshotBrowserPanelContext("")) != 0 {
		t.Fatal("过继后草稿池应清空")
	}

	bctrl.SetBrowserEnabled(false)
	if disabledSnaps := bctrl.SnapshotBrowserPanelContext("sess-promoted"); disabledSnaps != nil {
		t.Fatalf("浏览器停用时 SnapshotBrowserPanelContext 应返回 nil，got=%+v", disabledSnaps)
	}
}

func TestInspectPollerCanonicalPoolKeyAndLateExitIsolation(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	drv := &fakeWebDriver{}
	svc := deskweb.NewService(deskweb.ServiceOptions{DataDir: dataDir, PageDriver: drv})
	defer svc.Close()

	// 子会话 child-1 归入父会话共享池 parent-pool，检验 poolSID 与 sid 键彻底统一。
	svc.BrowserManager().SetSessionPoolResolver(func(sid string) (string, deskweb.AgentActor) {
		if sid == "child-1" {
			return "parent-pool", deskweb.AgentActor{ID: "child-1"}
		}
		return sid, deskweb.AgentActor{ID: sid}
	})

	enteredOld := make(chan struct{})
	releaseOld := make(chan struct{})
	enteredNew := make(chan struct{})
	var oldOnce, newOnce atomic.Bool
	hook := func(popCtx context.Context) (*deskweb.InspectCapture, bool) {
		if oldOnce.CompareAndSwap(false, true) {
			close(enteredOld)
			<-releaseOld
			return nil, false
		}
		if newOnce.CompareAndSwap(false, true) {
			close(enteredNew)
		}
		<-popCtx.Done()
		return nil, false
	}
	drv.popHook.Store(&hook)

	bctrl := New(Deps{Service: svc})
	defer bctrl.Close()

	const surf = "browser:5"
	seq1 := bctrl.SyncSurfaceMount(surf, 5, 1, state.MainWindowID, false, nil, true)
	tgt, err := webpage.ResolveTarget("https://inspect.example.com", webpage.PolicyOptions{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	tab, _, err := svc.BrowserManager().OpenTabWithLease(ctx, bctrl.BrowserLease(), "parent-pool", surf, tgt, true, false)
	if err != nil {
		t.Fatal(err)
	}

	if !bctrl.StartInspect("child-1", surf, tab.ID, seq1) {
		t.Fatal("StartInspect(child-1) 应成功启动")
	}
	select {
	case <-enteredOld:
	case <-time.After(2 * time.Second):
		t.Fatal("等待旧检视任务进入 PopInspectCapture 超时")
	}
	// 用父会话池 ID 与子会话 ID 均应命中同一活跃检视任务。
	oldMeta, oldDone, ok := bctrl.InspectPollerSnapshot("parent-pool")
	if !ok || oldMeta.MountSeq != seq1 || !bctrl.isInspectActive("parent-pool") || !bctrl.isInspectActive("child-1") {
		t.Fatalf("poolSID 与子会话 ID 应共享同一检视槽位：ok=%v meta=%+v", ok, oldMeta)
	}

	// 弹出独立窗递增 MountSeq 到 seq2 并启动新检视任务替换旧任务。
	seq2 := bctrl.SyncSurfaceMount(surf, 5, seq1+1, "popout-5", true, func(mygo.WebViewOptions) *mygo.WebView { return nil }, true)
	if seq2 <= seq1 {
		t.Fatalf("移窗后 MountSeq 应单调递增：seq1=%d seq2=%d", seq1, seq2)
	}
	if _, _, err := svc.BrowserManager().ResolveHandle(ctx, "parent-pool", tab.ID, false); err != nil {
		t.Fatal(err)
	}
	if !bctrl.StartInspect("parent-pool", surf, tab.ID, seq2) {
		t.Fatal("StartInspect(seq2) 应替换旧检视任务")
	}
	select {
	case <-enteredNew:
	case <-time.After(2 * time.Second):
		t.Fatal("等待新检视任务进入 PopInspectCapture 超时")
	}

	// 放行旧任务使其迟到退出，绝不能误删新任务或清空活跃态。
	close(releaseOld)
	select {
	case <-oldDone:
	case <-time.After(2 * time.Second):
		t.Fatal("等待旧检视任务退出超时")
	}

	curMeta, newDone, present := bctrl.InspectPollerSnapshot("child-1")
	if !present || curMeta.MountSeq != seq2 || !bctrl.isInspectActive("parent-pool") {
		t.Fatalf("旧任务迟到退出破坏了新任务：present=%v meta=%+v active=%v", present, curMeta, bctrl.isInspectActive("parent-pool"))
	}

	// 旧 MountSeq 取消事件不得误杀新任务。
	bctrl.CancelInspectPollerIfMatching("child-1", bctrl.BrowserLease().InstanceGen, seq1)
	if afterStale, _, ok := bctrl.InspectPollerSnapshot("parent-pool"); !ok || afterStale.MountSeq != seq2 {
		t.Fatalf("过期 MountSeq 取消事件误杀了新任务：ok=%v meta=%+v", ok, afterStale)
	}

	// 通过子会话 ID 停止检视必须正确取消父池槽位。
	bctrl.StopInspectForAgent("child-1")
	select {
	case <-newDone:
	case <-time.After(2 * time.Second):
		t.Fatal("StopInspectForAgent(child-1) 必须通过规范 poolSID 取消父池轮询")
	}
	if bctrl.isInspectActive("parent-pool") {
		t.Fatal("停止后父池检视活跃态应清空")
	}
}

func TestInspectPollerMonotonicCASAndTitleDedup(t *testing.T) {
	// 1. compareAndInstallInspectPoller 与 cancelInspectPollerIfMatching 单调代际/序号守卫。
	var casMap sync.Map
	metaFn := func(raw any) (InspectPollerMeta, bool) {
		m, ok := raw.(*InspectPollerMeta)
		if !ok || m == nil {
			return InspectPollerMeta{}, false
		}
		return *m, true
	}
	freshCtx, freshCancel := context.WithCancel(context.Background())
	defer freshCancel()
	const liveGen uint64 = 3
	freshMeta := &InspectPollerMeta{InstanceGen: liveGen, SurfaceID: "browser:1", MountSeq: 10, Cancel: freshCancel}
	if !compareAndInstallInspectPoller(&casMap, "sess-cas-gen", freshMeta, metaFn) {
		t.Fatal("compareAndInstallInspectPoller must accept liveGen poller")
	}
	staleCtx, staleCancel := context.WithCancel(context.Background())
	staleMeta := &InspectPollerMeta{InstanceGen: liveGen, SurfaceID: "browser:1", MountSeq: 9, Cancel: staleCancel}
	if compareAndInstallInspectPoller(&casMap, "sess-cas-gen", staleMeta, metaFn) {
		t.Fatal("compareAndInstallInspectPoller must reject lower mountSeq overwriting newer active poller")
	}
	staleCancel()
	if staleCtx.Err() == nil || freshCtx.Err() != nil {
		t.Fatalf("rejected stale poller must not cancel live poller: staleErr=%v freshErr=%v", staleCtx.Err(), freshCtx.Err())
	}
	cancelInspectPollerIfMatching(&casMap, "sess-cas-gen", liveGen, 9, metaFn)
	if freshCtx.Err() != nil {
		t.Fatal("lower mountSeq cancel must not kill higher mountSeq poller")
	}
	cancelInspectPollerIfMatching(&casMap, "sess-cas-gen", liveGen, 10, metaFn)
	if freshCtx.Err() == nil {
		t.Fatal("matching mountSeq cancel must cancel active poller")
	}

	// 2. shouldNotifyPanelTitleChanged 重复标题与空白标题去重。
	bctrl := New(Deps{})
	defer bctrl.Close()
	if !bctrl.shouldNotifyPanelTitleChanged("browser:1", "Docs Home") {
		t.Fatal("首次新标题应允许通知")
	}
	for _, dup := range []string{"Docs Home", "  Docs Home  "} {
		if bctrl.shouldNotifyPanelTitleChanged("browser:1", dup) {
			t.Fatalf("重复标题 %q 必须被去重拦截", dup)
		}
	}
	_ = bctrl.shouldNotifyPanelTitleChanged("browser:1", "")
	for _, empty := range []string{"", "   "} {
		if bctrl.shouldNotifyPanelTitleChanged("browser:1", empty) {
			t.Fatalf("重复空/空白标题 %q 必须被拦截", empty)
		}
	}
}

func TestOpenVerificationTabUsesAuthoritativeLeaseAndSurface(t *testing.T) {
	drv := &fakeWebDriver{}
	svc := deskweb.NewService(deskweb.ServiceOptions{DataDir: t.TempDir(), PageDriver: drv})
	defer svc.Close()

	pctrl := newFakePanelController()
	pctrl.open = true
	pctrl.addTab(statewf.PanelTabRef{
		ID:    9,
		Kind:  string(statewf.PanelBrowser),
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "demo"},
	}, false)
	pctrl.activeTab = pctrl.tabs[9]
	pctrl.hasActive = true

	done := make(chan struct{}, 1)
	bctrl := New(Deps{
		Service:         svc,
		PanelCtrl:       pctrl,
		ActiveSessionID: func() string { return "demo" },
		Spawn: func(fn func()) {
			go func() {
				fn()
				done <- struct{}{}
			}()
		},
	})
	defer bctrl.Close()

	tgt, err := webpage.ResolveTarget("https://www.google.com/sorry/", webpage.PolicyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	bctrl.OpenVerificationTab("demo", tgt)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("等待 OpenVerificationTab 后台建页超时")
	}

	tabs := svc.BrowserManager().ListTabs("demo")
	if len(tabs) != 1 || tabs[0].SurfaceID != "browser:9" || tabs[0].URL != tgt.URL {
		t.Fatalf("验证页应直达权威表面 browser:9：%+v", tabs)
	}
	page := drv.page(tabs[0].ID)
	if page == nil {
		t.Fatal("预期已创建验证页句柄")
	}
	bctrl.SetBrowserEnabled(false)
	if len(svc.BrowserManager().ListTabs("demo")) != 0 || !page.IsClosed() {
		t.Fatal("撤销浏览器租约后验证页必须同步清理")
	}
}

func TestDevToolsCrashRecoveryMetaDedupAndSettingsStoreOrphanCleanup(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	drv := &fakeWebDriver{}
	svc := deskweb.NewService(deskweb.ServiceOptions{DataDir: dataDir, PageDriver: drv})
	defer svc.Close()

	pctrl := newFakePanelController()
	pctrl.open = true
	pctrl.addTab(statewf.PanelTabRef{
		ID:    7,
		Kind:  string(statewf.PanelBrowser),
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-1"},
	}, false)
	pctrl.activeTab = pctrl.tabs[7]
	pctrl.hasActive = true

	metaNotifies := 0
	bctrl := New(Deps{
		Service:         svc,
		PanelCtrl:       pctrl,
		ActiveSessionID: func() string { return "sess-1" },
		NotifyPanelMeta: func() { metaNotifies++ },
	})
	defer bctrl.Close()

	t1, _ := webpage.ResolveTarget("https://alpha.example.com", webpage.PolicyOptions{DataDir: dataDir})
	t2, _ := webpage.ResolveTarget("https://beta.example.com", webpage.PolicyOptions{DataDir: dataDir})
	tab1, _, err := svc.BrowserManager().OpenTabWithLease(ctx, bctrl.BrowserLease(), "sess-1", "browser:7", t1, true, false)
	if err != nil {
		t.Fatal(err)
	}
	tab2, _, err := svc.BrowserManager().OpenTabWithLease(ctx, bctrl.BrowserLease(), "sess-1", "browser:7", t2, true, false)
	if err != nil {
		t.Fatal(err)
	}

	page2 := drv.page(tab2.ID)
	page2.crashed.Store(true)
	if !bctrl.ToggleDevTools("sess-1", tab2.ID) || page2.devToolsCount.Load() != 1 {
		t.Fatal("ToggleDevTools 应触发底层句柄 ToggleDevTools")
	}
	if !bctrl.RecoverCrash("sess-1", tab2.ID) || page2.IsCrashed() || page2.recoverCount.Load() != 1 {
		t.Fatal("RecoverCrash 应恢复已崩溃页面句柄")
	}

	bctrl.NotifyBrowserPageMeta("sess-1", tab2.ID)
	bctrl.NotifyBrowserPageMeta("sess-1", tab2.ID)
	bctrl.NotifyBrowserPageMeta("sess-1", tab1.ID)
	if metaNotifies != 1 {
		t.Fatalf("重复标题与后台标签不应重复通知 TabMeta，实际通知次数=%d", metaNotifies)
	}

	meta := bctrl.BrowserPanelTabMeta(7, locales.In("zh-Hans"))
	if len(meta.InlineTabs) != 2 {
		t.Fatalf("期望 2 个内联标签，实际 %d", len(meta.InlineTabs))
	}
	meta.InlineTabs[0].OnClose()
	if len(pctrl.closedTabs) != 0 {
		t.Fatalf("关闭非末页不应关闭外层面板：%v", pctrl.closedTabs)
	}
	meta2 := bctrl.BrowserPanelTabMeta(7, locales.In("zh-Hans"))
	meta2.InlineTabs[0].OnClose()
	if len(pctrl.closedTabs) != 1 || pctrl.closedTabs[0] != 7 {
		t.Fatalf("关闭主窗末页应自动移除外层面板标签 7，got=%v", pctrl.closedTabs)
	}

	// 同步验收 BrowserSettingsStore 2bA 单轨写盘与孤儿资产自动清理。
	store := svc.BrowserSettings()
	bg1, err := store.SaveStartPageAsset("bg", "png", []byte("bg-one"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateStartPageBackground(func(b *browserdata.StartPageBackground) {
		b.Mode = browserdata.StartPageBgModeCustom
		b.CustomFile = bg1
	}); err != nil {
		t.Fatal(err)
	}
	bg2, err := store.SaveStartPageAsset("bg", "png", []byte("bg-two"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateStartPageBackground(func(b *browserdata.StartPageBackground) {
		b.Mode = browserdata.StartPageBgModeCustom
		b.CustomFile = bg2
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(store.StartPageAssetDir("bg"), bg1)); !os.IsNotExist(err) {
		t.Fatalf("更换自定义背景图后旧资产 bg1 应自动删除，stat err=%v", err)
	}
	if _, err := store.UpdateStartPageBackground(func(b *browserdata.StartPageBackground) {
		*b = browserdata.DefaultStartPageBackground()
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(store.StartPageAssetDir("bg"), bg2)); !os.IsNotExist(err) {
		t.Fatalf("重置背景图后旧资产 bg2 应自动删除，stat err=%v", err)
	}

	added, item, _, err := store.ToggleBookmark("Docs", "https://docs.example.com/")
	if err != nil || !added || !store.Get().IsBookmarked("https://docs.example.com") {
		t.Fatalf("ToggleBookmark 添加失败：added=%v item=%+v err=%v", added, item, err)
	}
	eng, _, err := store.AddCustomSearchEngine("Kagi", "https://kagi.com/search?q=%s", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.UpdateCustomSearchEngine(eng.ID, "Kagi Search", "https://kagi.com/search?q={query}"); err != nil {
		t.Fatal(err)
	}
	resolved, err := browserdata.ResolveOmniboxInput(store.Get(), "plume browser", nil)
	if err != nil || resolved != "https://kagi.com/search?q=plume+browser" {
		t.Fatalf("ResolveOmniboxInput 应使用最新 2bA 单轨搜索引擎，got=%q err=%v", resolved, err)
	}
}

func TestColdOpenURLAdoptedImmediatelyWhenBrowserPanelOpens(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	drv := &fakeWebDriver{}
	svc := deskweb.NewService(deskweb.ServiceOptions{DataDir: dataDir, PageDriver: drv})
	defer svc.Close()

	const (
		sid       = "sess-cold-open"
		targetURL = "https://api.open-meteo.com/v1/forecast?latitude=24.48&longitude=118.08"
	)

	pctrl := newFakePanelController()
	nextPanelTabID := 0
	bctrl := New(Deps{
		Service:         svc,
		PanelCtrl:       pctrl,
		ActiveSessionID: func() string { return sid },
		OpenBrowserTab: func(scope statewf.PanelOwnerKey, background bool) (statewf.PanelTabRef, bool) {
			nextPanelTabID++
			ref := statewf.PanelTabRef{
				ID:    nextPanelTabID,
				Kind:  string(statewf.PanelBrowser),
				Key:   "browser:panel-1",
				Owner: scope,
			}
			pctrl.addTab(ref, false)
			if !background {
				pctrl.activeTab = ref
				pctrl.hasActive = true
				pctrl.open = true
			}
			return ref, true
		},
		FocusBrowserTab: func(tabID int) bool {
			ref, ok := pctrl.TabByID(tabID)
			if !ok {
				return false
			}
			pctrl.activeTab = ref
			pctrl.hasActive = true
			pctrl.open = true
			return true
		},
	})
	defer bctrl.Close()

	// 1. 复现聊天点击外链冷启动路径：右侧浏览器面板尚未打开时先 OpenURL(surfaceID="")，再 OpenBrowserPanel(sid)。
	opened, err := bctrl.OpenURL(ctx, sid, "", targetURL, "", true)
	if err != nil {
		t.Fatalf("cold OpenURL failed: %v", err)
	}
	bctrl.OpenBrowserPanel(sid)
	if nextPanelTabID != 1 {
		t.Fatalf("OpenBrowserPanel 应打开第 1 个浏览器面板标签，got=%d", nextPanelTabID)
	}
	surf := bctrl.BrowserSurfaceID(1)

	// 2. 面板刚展开时即应可见目标标签（不得停留在 activeTab == nil 的空起始页）。
	snapBeforeSync := bctrl.SampleBrowserSnapshot(sid, surf)
	if snapBeforeSync.ActiveTab == nil || snapBeforeSync.ActiveTab.ID != opened.ID || snapBeforeSync.ActiveTab.URL != targetURL {
		t.Fatalf("面板刚打开后应立即展示冷启动标签，实际 active=%+v tabs=%+v", snapBeforeSync.ActiveTab, snapBeforeSync.Tabs)
	}

	// 3. 随后 BuildBrowserPane 执行 SyncSurfaceMount，不得销毁既有活页句柄，快照仍精确保留单张标签。
	bctrl.BindPanelTabSession(1, sid)
	bctrl.SyncSurfaceMount(surf, 1, 1, state.MainWindowID, false, func(mygo.WebViewOptions) *mygo.WebView { return nil }, true)
	if pg := drv.page(opened.ID); pg == nil || pg.IsClosed() {
		t.Fatalf("主窗首次 SyncSurfaceMount 不得销毁冷启动活页句柄：pg=%v", pg)
	}
	snapAfterSync := bctrl.SampleBrowserSnapshot(sid, surf)
	if len(snapAfterSync.Tabs) != 1 || snapAfterSync.ActiveTab == nil || snapAfterSync.ActiveTab.ID != opened.ID {
		t.Fatalf("SyncSurfaceMount 后应保留单一活页标签：%+v", snapAfterSync)
	}

	// 4. 再次点击相同链接应复用同一标签，不产生重复标签。
	reopened, err := bctrl.OpenURL(ctx, sid, "", targetURL, "", true)
	if err != nil {
		t.Fatalf("second OpenURL failed: %v", err)
	}
	if reopened.ID != opened.ID {
		t.Fatalf("二次点击同一链接应复用首张标签 %s，实际新建了 %s", opened.ID, reopened.ID)
	}
	if all := svc.BrowserManager().ListTabs(sid); len(all) != 1 {
		t.Fatalf("二次点击后会话池应仅有 1 张标签，实际=%d (%+v)", len(all), all)
	}
}

func TestPreviewSurfaceIDAndPrimarySurfacePinCleanup(t *testing.T) {
	drv := &fakeWebDriver{}
	svc := deskweb.NewService(deskweb.ServiceOptions{DataDir: t.TempDir(), PageDriver: drv})
	defer svc.Close()

	pctrl := newFakePanelController()
	mainRef := statewf.PanelTabRef{ID: 3, Kind: string(statewf.PanelBrowser), Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-a"}}
	popRef := statewf.PanelTabRef{ID: 8, Kind: string(statewf.PanelBrowser), Owner: statewf.PanelOwnerKey{WindowID: "popout:8", SessionID: "sess-a"}}
	pctrl.addTab(mainRef, false)
	pctrl.addTab(popRef, true)

	bctrl := New(Deps{Service: svc, PanelCtrl: pctrl, ActiveSessionID: func() string { return "sess-other" }})
	defer bctrl.Close()

	if got := bctrl.PreviewSurfaceID(3); got != "web-preview:3" {
		t.Fatalf("PreviewSurfaceID(3)=%q, want web-preview:3", got)
	}
	if got := bctrl.PreviewSurfaceID(0); got != "web-preview" {
		t.Fatalf("PreviewSurfaceID(0)=%q, want web-preview", got)
	}
	if got := ParseBrowserTabID("browser:8"); got != 8 {
		t.Fatalf("ParseBrowserTabID(browser:8)=%d, want 8", got)
	}
	if got := ParseBrowserTabID("web-preview:8"); got != 0 {
		t.Fatalf("ParseBrowserTabID(web-preview:8)=%d, want 0", got)
	}

	bctrl.BindPanelTabSession(3, "sess-a")
	if got := bctrl.ResolvePrimarySurfaceID("sess-a"); got != "browser:3" {
		t.Fatalf("BindPanelTabSession 后应记录 browser:3，got=%q", got)
	}
	bctrl.SetUserPinnedTab("browser:3", true)
	bctrl.SetUserPinnedTab("browser:8", true)

	bctrl.SyncSurfaceMount("browser:8", 8, 1, "popout:8", true, nil, true)
	if got := bctrl.ResolvePrimarySurfaceID("sess-a"); got != "browser:8" {
		t.Fatalf("副窗 SyncSurfaceMount 后应更新为 browser:8，got=%q", got)
	}
	bctrl.SetSurfaceVisible("sess-a", "browser:8", 8, false)
	if got := bctrl.ResolvePrimarySurfaceID("sess-a"); got != "browser:3" {
		t.Fatalf("隐藏 browser:8 且 browser:3 可见时应切换到 browser:3，got=%q", got)
	}

	// 直接关闭副窗 browser:8（未先触发 SetSurfaceVisible(false)）且 browser:3 仍可见时，不得清空回泛化 "browser"。
	bctrl.BindPanelTabSession(8, "sess-a")
	bctrl.CleanupPanelTab(8, statewf.PanelBrowser)
	if bctrl.IsUserPinnedTab("browser:8") {
		t.Fatal("CleanupPanelTab(8) 必须清理已关页签的 userPinnedTab")
	}
	if got := bctrl.ResolvePrimarySurfaceID("sess-a"); got != "browser:3" {
		t.Fatalf("关闭 browser:8 且 browser:3 可见时应保持为 browser:3，got=%q", got)
	}

	bctrl.CleanupPanelTab(3, statewf.PanelBrowser)
	if bctrl.IsUserPinnedTab("browser:3") {
		t.Fatal("CleanupPanelTab(3) 必须清理已关页签的 userPinnedTab")
	}

	bctrl.BindPanelTabSession(8, "sess-a")
	bctrl.SetUserPinnedTab("browser:8", true)
	bctrl.OnSessionDeleted("sess-a")
	if bctrl.IsUserPinnedTab("browser:8") {
		t.Fatal("OnSessionDeleted 必须清理被删会话关联的 userPinnedTab")
	}
	if got := bctrl.ResolvePrimarySurfaceID("sess-a"); got != string(statewf.PanelBrowser) {
		t.Fatalf("OnSessionDeleted 后 ResolvePrimarySurfaceID 应回退 browser，got=%q", got)
	}
	if got := bctrl.ResolvePrimarySurfaceID(""); got != string(statewf.PanelBrowser) {
		t.Fatalf("空 SID 不得回读主线程 activeSessionID，got=%q", got)
	}
}
