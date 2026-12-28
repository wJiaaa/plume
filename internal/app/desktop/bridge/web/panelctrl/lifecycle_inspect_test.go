// lifecycle_inspect_test.go 验证草稿无损过继、元素检视轮询按规范 poolSID 键取消与防迟到误删、
// DevTools 与崩溃恢复、Popout 跨窗 MountSeq 交接、标题防抖通知与起始页资产孤儿自动清理。
package panelctrl

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/state"
	"plume/internal/app/state/extensions/browserdata"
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
		Kind:  string(DefaultBrowserPanelKind),
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: ""},
	}, false)

	bctrl := New(Deps{
		Service:         svc,
		PanelCtrl:       pctrl,
		ActiveSessionID: func() string { return activeSID },
	})
	defer bctrl.Close()

	prep, err := svc.BrowserManager().PrepareOpenTab("", deskweb.ResolvedTarget{
		URL: "https://example.com/draft", DisplayLabel: "Draft Spec",
	}, true, false)
	if err != nil {
		t.Fatal(err)
	}
	bctrl.BindPanelTabSession(11, "")
	bctrl.SetUserPinnedTab("", true)
	bctrl.MarkUserDismissed("")

	bctrl.AdoptDraft("sess-promoted")

	if activeSID != "sess-other" {
		t.Fatalf("AdoptDraft 不得改变当前活跃会话：%q", activeSID)
	}
	if len(pctrl.adoptedTo) != 1 || pctrl.adoptedTo[0] != "sess-promoted" {
		t.Fatalf("PanelCtrl.AdoptDraft 未收到目标会话：%+v", pctrl.adoptedTo)
	}
	if !bctrl.IsUserPinnedTab("sess-promoted") {
		t.Fatal("userPinnedTab 状态应随草稿过继到正式会话")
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
	tgt, err := deskweb.ResolveTarget("https://inspect.example.com", deskweb.PolicyOptions{DataDir: dataDir})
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
	if !ok || oldMeta.MountSeq != seq1 || !bctrl.IsInspectActive("parent-pool") || !bctrl.IsInspectActive("child-1") {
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
	if !present || curMeta.MountSeq != seq2 || !bctrl.IsInspectActive("parent-pool") {
		t.Fatalf("旧任务迟到退出破坏了新任务：present=%v meta=%+v active=%v", present, curMeta, bctrl.IsInspectActive("parent-pool"))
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
	if bctrl.IsInspectActive("parent-pool") {
		t.Fatal("停止后父池检视活跃态应清空")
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
		Kind:  string(DefaultBrowserPanelKind),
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

	t1, _ := deskweb.ResolveTarget("https://alpha.example.com", deskweb.PolicyOptions{DataDir: dataDir})
	t2, _ := deskweb.ResolveTarget("https://beta.example.com", deskweb.PolicyOptions{DataDir: dataDir})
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
	resolved, err := ResolveOmniboxInput(store.Get(), "plume browser")
	if err != nil || resolved != "https://kagi.com/search?q=plume+browser" {
		t.Fatalf("ResolveOmniboxInput 应使用最新 2bA 单轨搜索引擎，got=%q err=%v", resolved, err)
	}
}
