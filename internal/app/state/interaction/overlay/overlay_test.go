// overlay_test.go 验证 ConfirmDialogsUIState、CmdKUIState 与 LightboxUIState 的信号订阅、代际隔离与 Reset 保活契约。
package overlay

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func assertCleanReactiveRun(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("%s 存在未追踪信号读取：%v", label, got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("%s 存在无信号依赖的死监听：%v", label, got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("%s 存在构建期信号写入：%v", label, got)
	}
}

func TestConfirmDialogsCrossWindowGenerationAndResetStability(t *testing.T) {
	var mainWin ConfirmDialogsUIState
	var popWin ConfirmDialogsUIState

	var mainBypassHits, popBypassHits int
	var storageOpenHits, storagePurgeHits, archiveCountHits int
	var filesOpenHits, termCloseHits, termRenameHits int
	var modelSwitchHits, revertHits, retryHits int

	var lastMainBypass, lastPopBypass *BypassConfirmState
	var lastStorageOpen, lastFilesOpen bool
	var lastArchiveCount int
	var lastPurgeRootCount int

	tt := ui.NewTester(func() {
		ui.Watch(mainWin.WatchBypass, func(cur, _ *BypassConfirmState) {
			mainBypassHits++
			lastMainBypass = cur
		})
		ui.Watch(popWin.WatchBypass, func(cur, _ *BypassConfirmState) {
			popBypassHits++
			lastPopBypass = cur
		})
		ui.Watch(mainWin.WatchStorageConfirmOpen, func(open, _ bool) {
			storageOpenHits++
			lastStorageOpen = open
		})
		ui.Dynamic(func() {
			storagePurgeHits++
			if cur := mainWin.WatchStoragePurge(); cur != nil {
				lastPurgeRootCount = cur.RootCount
			} else {
				lastPurgeRootCount = -1
			}
		})
		ui.Watch(mainWin.WatchArchivedBatchDeleteCount, func(n, _ int) {
			archiveCountHits++
			lastArchiveCount = n
		})
		ui.Watch(mainWin.WatchFilesConfirmOpen, func(open, _ bool) {
			filesOpenHits++
			lastFilesOpen = open
		})
		ui.Watch(mainWin.WatchTerminalClose, func(_, _ *TerminalCloseConfirmState) {
			termCloseHits++
		})
		ui.Watch(mainWin.WatchTerminalRename, func(_, _ *TerminalRenameState) {
			termRenameHits++
		})
		ui.Watch(mainWin.WatchModelSwitch, func(_, _ *ModelSwitchConfirmState) {
			modelSwitchHits++
		})
		ui.Watch(mainWin.WatchRevert, func(_, _ *RevertConfirmState) {
			revertHits++
		})
		ui.Watch(mainWin.WatchRetry, func(_, _ *RetryConfirmState) {
			retryHits++
		})
	}, 240, 160)
	defer tt.Close()
	tt.Frame()

	if mainBypassHits != 1 || popBypassHits != 1 || termCloseHits != 1 || termRenameHits != 1 ||
		modelSwitchHits != 1 || revertHits != 1 || retryHits != 1 {
		t.Fatalf("首次挂载各 Watch 应精确触发 1 次：mb=%d pb=%d tc=%d tr=%d ms=%d rv=%d rt=%d",
			mainBypassHits, popBypassHits, termCloseHits, termRenameHits, modelSwitchHits, revertHits, retryHits)
	}

	// 1. 跨窗 Bypass 代际与信号必须严格隔离。
	g1 := mainWin.NextBypassConfirmGen()
	g2 := mainWin.NextBypassConfirmGen()
	pg1 := popWin.NextBypassConfirmGen()
	if g1 != 1 || g2 != 2 || mainWin.BypassConfirmGen() != 2 {
		t.Fatalf("主窗代际号递增异常：g1=%d g2=%d cur=%d", g1, g2, mainWin.BypassConfirmGen())
	}
	if pg1 != 1 || popWin.BypassConfirmGen() != 1 {
		t.Fatalf("副窗代际号应独立于主窗：pg1=%d cur=%d", pg1, popWin.BypassConfirmGen())
	}

	mainReq := &BypassConfirmState{WindowID: "main", PaneID: "primary", TargetSessionID: "s-main", Generation: g2}
	popReq := &BypassConfirmState{IsGlobal: true, WindowID: "pop-1", Generation: pg1}
	beforeMainBypass := mainBypassHits
	beforePopBypass := popBypassHits
	mainWin.SetBypass(mainReq)
	tt.Frame()
	if mainBypassHits != beforeMainBypass+1 || lastMainBypass != mainReq || popBypassHits != beforePopBypass || popWin.PeekBypass() != nil {
		t.Fatalf("主窗写入 Bypass 不得影响副窗：mainHits=%d->%d popHits=%d->%d main=%v pop=%v",
			beforeMainBypass, mainBypassHits, beforePopBypass, popBypassHits, lastMainBypass, popWin.PeekBypass())
	}

	beforeMainBypass = mainBypassHits
	beforePopBypass = popBypassHits
	popWin.SetBypass(popReq)
	tt.Frame()
	if popBypassHits != beforePopBypass+1 || lastPopBypass != popReq || mainBypassHits != beforeMainBypass {
		t.Fatalf("副窗写入 Bypass 不得串扰主窗：mainHits=%d->%d popHits=%d->%d pop=%v",
			beforeMainBypass, mainBypassHits, beforePopBypass, popBypassHits, lastPopBypass)
	}

	// 2. 存储清理预览增量更新、批量归档删除、文件/终端/模型/撤回/重试弹窗订阅验证。
	purgeReq := &StoragePurgeConfirmState{Days: 7, Loading: true}
	beforePurgeHits := storagePurgeHits
	mainWin.SetStoragePurge(purgeReq)
	tt.Frame()
	if !lastStorageOpen || !mainWin.HasStorageConfirmOpen() || storagePurgeHits <= beforePurgeHits {
		t.Fatalf("SetStoragePurge 应唤醒存储确认与预览订阅：open=%v has=%v hits=%d->%d",
			lastStorageOpen, mainWin.HasStorageConfirmOpen(), beforePurgeHits, storagePurgeHits)
	}

	purgeReq.Loading = false
	purgeReq.PreviewReady = true
	purgeReq.RootCount = 12
	beforePurgeHits = storagePurgeHits
	mainWin.NotifyStoragePurgeUpdated()
	tt.Frame()
	if storagePurgeHits <= beforePurgeHits || lastPurgeRootCount != 12 {
		t.Fatalf("NotifyStoragePurgeUpdated 应刷新存储预览订阅：hits=%d->%d rootCount=%d",
			beforePurgeHits, storagePurgeHits, lastPurgeRootCount)
	}

	beforeTermClose := termCloseHits
	beforeTermRename := termRenameHits
	beforeModelSwitch := modelSwitchHits
	beforeRevert := revertHits
	beforeRetry := retryHits
	mainWin.SetArchivedBatchDeleteIDs([]string{"s-1", "s-2"})
	mainWin.SetFileDelete(&FileDeleteConfirmState{Paths: []string{"/workspace/a.txt"}})
	mainWin.SetTerminalClose(&TerminalCloseConfirmState{TabID: 3, Title: "zsh"})
	mainWin.SetTerminalRename(&TerminalRenameState{TabID: 3, Draft: "build"})
	mainWin.SetModelSwitch(&ModelSwitchConfirmState{SessionID: "s-1", ModelIdx: 1, ModelID: "m-2", ModelName: "M2"})
	mainWin.SetRevert(&RevertConfirmState{SessionID: "s-1", Seq: 4, Preview: "hi", Restore: "hi"})
	mainWin.SetRetry(&RetryConfirmState{PaneID: "primary", SessionID: "s-1"})
	mainWin.TargetPaneID = "primary"
	mainWin.TargetSessionID = "s-1"
	mainWin.ForkingSession = true
	tt.Frame()

	if lastArchiveCount != 2 || !lastFilesOpen ||
		termCloseHits != beforeTermClose+1 || termRenameHits != beforeTermRename+1 ||
		modelSwitchHits != beforeModelSwitch+1 || revertHits != beforeRevert+1 || retryHits != beforeRetry+1 {
		t.Fatalf("弹窗打开订阅增量异常：arch=%d files=%v tc=%d->%d tr=%d->%d ms=%d->%d rv=%d->%d rt=%d->%d",
			lastArchiveCount, lastFilesOpen,
			beforeTermClose, termCloseHits, beforeTermRename, termRenameHits,
			beforeModelSwitch, modelSwitchHits, beforeRevert, revertHits, beforeRetry, retryHits)
	}

	// 3. Reset 原地清空主窗状态且不得影响副窗，并保持底层信号指针连通。
	mainWin.Reset()
	tt.Frame()

	if mainWin.BypassConfirmGen() != 0 || mainWin.PeekBypass() != nil || mainWin.HasStorageConfirmOpen() ||
		mainWin.PeekFileDelete() != nil || mainWin.PeekFileConflict() != nil ||
		mainWin.PeekTerminalClose() != nil || mainWin.PeekTerminalRename() != nil ||
		mainWin.PeekModelSwitch() != nil || mainWin.PeekRevert() != nil || mainWin.PeekRetry() != nil ||
		mainWin.TargetPaneID != "" || mainWin.TargetSessionID != "" || mainWin.ForkingSession {
		t.Fatal("Reset 必须清空全部确认弹窗指针、代际号与目标窗格归属字段")
	}
	if popWin.BypassConfirmGen() != 1 || popWin.PeekBypass() != popReq {
		t.Fatalf("主窗 Reset 不得影响副窗状态：gen=%d bypass=%v", popWin.BypassConfirmGen(), popWin.PeekBypass())
	}
	if lastMainBypass != nil || lastStorageOpen || lastFilesOpen || lastArchiveCount != 0 || lastPurgeRootCount != -1 {
		t.Fatalf("Reset 必须通过原信号推送关闭态：bypass=%v storage=%v files=%v arch=%d root=%d",
			lastMainBypass, lastStorageOpen, lastFilesOpen, lastArchiveCount, lastPurgeRootCount)
	}

	// 4. Reset 后再次写入必须继续唤醒原有订阅者，验证信号指针未被切断。
	beforeMainBypass = mainBypassHits
	beforeStorageOpen := storageOpenHits
	beforeFilesOpen := filesOpenHits
	beforeArchive := archiveCountHits
	beforeTermClose = termCloseHits

	nextGen := mainWin.NextBypassConfirmGen()
	reopenBypass := &BypassConfirmState{WindowID: "main", Generation: nextGen}
	mainWin.SetBypass(reopenBypass)
	mainWin.SetArchivedBatchDeleteIDs([]string{"s-9"})
	mainWin.SetFileConflict(&FileConflictConfirmState{Srcs: []string{"a.txt"}, DstDir: "dst", Cut: true, Name: "a.txt"})
	mainWin.SetTerminalClose(&TerminalCloseConfirmState{TabID: 9, Title: "bash"})
	tt.Frame()

	if nextGen != 1 || mainBypassHits <= beforeMainBypass || lastMainBypass != reopenBypass {
		t.Fatalf("Reset 后 Bypass 订阅被切断或代际异常：gen=%d hits=%d->%d cur=%v",
			nextGen, beforeMainBypass, mainBypassHits, lastMainBypass)
	}
	if storageOpenHits <= beforeStorageOpen || !lastStorageOpen || archiveCountHits <= beforeArchive || lastArchiveCount != 1 {
		t.Fatalf("Reset 后存储/批量删除订阅被切断：openHits=%d->%d open=%v archHits=%d->%d count=%d",
			beforeStorageOpen, storageOpenHits, lastStorageOpen, beforeArchive, archiveCountHits, lastArchiveCount)
	}
	if filesOpenHits <= beforeFilesOpen || !lastFilesOpen || termCloseHits <= beforeTermClose {
		t.Fatalf("Reset 后文件/终端确认订阅被切断：filesHits=%d->%d open=%v tcHits=%d->%d",
			beforeFilesOpen, filesOpenHits, lastFilesOpen, beforeTermClose, termCloseHits)
	}

	// 5. nil 接收者防御检查（零 panic、零未追踪信号读）。
	var nilConfirms *ConfirmDialogsUIState
	if nilConfirms.NextBypassConfirmGen() != 0 || nilConfirms.BypassConfirmGen() != 0 ||
		nilConfirms.HasStorageConfirmOpen() || nilConfirms.PeekStoragePurge() != nil ||
		nilConfirms.PeekTerminalClose() != nil || nilConfirms.PeekTerminalRename() != nil ||
		nilConfirms.PeekFileDelete() != nil || nilConfirms.PeekFileConflict() != nil ||
		nilConfirms.PeekModelSwitch() != nil || nilConfirms.PeekBypass() != nil ||
		nilConfirms.PeekRevert() != nil || nilConfirms.PeekRetry() != nil {
		t.Fatal("nil ConfirmDialogsUIState 读方法应安全返回零值")
	}
	nilConfirms.NotifyStoragePurgeUpdated()
	nilConfirms.Reset()

	assertCleanReactiveRun(t, tt, "ConfirmDialogsUIState")
}

func TestCmdKOpenCloseQueryActiveAndResetStability(t *testing.T) {
	var ck CmdKUIState

	var openHits, queryHits, activeHits int
	var lastOpen bool
	var lastQuery string
	var lastActive int
	var boundQuerySig *ui.Signal[string]
	var boundActiveSig *ui.Signal[int]

	tt := ui.NewTester(func() {
		boundQuerySig = ck.QuerySignal()
		boundActiveSig = ck.ActiveSignal()
		ui.Watch(ck.WatchOpen, func(open, _ bool) {
			openHits++
			lastOpen = open
		})
		ui.Watch(ck.WatchQuery, func(q, _ string) {
			queryHits++
			lastQuery = q
		})
		ui.Watch(ck.WatchActive, func(idx, _ int) {
			activeHits++
			lastActive = idx
		})
	}, 240, 160)
	defer tt.Close()
	tt.Frame()

	if ck.IsOpen() || lastOpen || openHits != 1 || queryHits != 1 || activeHits != 1 {
		t.Fatalf("初始 CmdK 状态异常：open=%v/%v hits=%d/%d/%d", ck.IsOpen(), lastOpen, openHits, queryHits, activeHits)
	}

	// OpenFresh 应清空历史搜索词、高亮与滚动位置并打开面板。
	ck.PrevQuery = "stale"
	ck.SetQuery("old")
	ck.SetActive(3)
	ck.Scroll = ui.NewScrollState()
	ck.Scroll.ScrollTo(0, 120)
	tt.Frame()

	ck.OpenFresh()
	tt.Frame()
	if !ck.IsOpen() || !lastOpen || ck.PrevQuery != "" || ck.Query != "" || lastQuery != "" || ck.Active != 0 || lastActive != 0 {
		t.Fatalf("OpenFresh 应清空旧查询与高亮并打开：open=%v/%v prev=%q q=%q/%q act=%d/%d",
			ck.IsOpen(), lastOpen, ck.PrevQuery, ck.Query, lastQuery, ck.Active, lastActive)
	}
	if tx, ty, ok := ck.Scroll.Target(); !ok || tx != 0 || ty != 0 {
		t.Fatalf("OpenFresh 应将 CmdK.Scroll 复位至 (0,0)：target=(%.1f,%.1f) ok=%v", tx, ty, ok)
	}

	// 单独修改 Query 与 Active 仅触发对应订阅者。
	beforeOpen := openHits
	ck.SetQuery("theme")
	ck.PrevQuery = "theme"
	ck.SetActive(2)
	tt.Frame()
	if openHits != beforeOpen || lastQuery != "theme" || lastActive != 2 {
		t.Fatalf("更新 Query/Active 不应重复触发 openSig：openHits=%d->%d q=%q act=%d",
			beforeOpen, openHits, lastQuery, lastActive)
	}

	// Close 仅关闭面板并推送 openSig。
	ck.Close()
	tt.Frame()
	if ck.IsOpen() || lastOpen {
		t.Fatalf("Close 应关闭 CmdK：isOpen=%v lastOpen=%v", ck.IsOpen(), lastOpen)
	}

	// Reset 原地清空字段并保持信号指针稳定，重开后原订阅仍有效。
	ck.Scroll = &ui.ScrollState{}
	ck.SetOpen(true)
	tt.Frame()
	ck.Reset()
	tt.Frame()

	if ck.IsOpen() || lastOpen || ck.Query != "" || ck.PrevQuery != "" || ck.Active != 0 || ck.Scroll != nil {
		t.Fatalf("Reset 应清空全部 CmdK 状态：open=%v/%v q=%q prev=%q act=%d scroll=%v",
			ck.IsOpen(), lastOpen, ck.Query, ck.PrevQuery, ck.Active, ck.Scroll)
	}
	if ck.QuerySignal() != boundQuerySig || ck.ActiveSignal() != boundActiveSig {
		t.Fatal("Reset 后 QuerySignal 与 ActiveSignal 指针必须保持稳定")
	}

	beforeOpen = openHits
	beforeQuery := queryHits
	beforeActive := activeHits
	ck.OpenFresh()
	ck.SetQuery("split")
	ck.SetActive(1)
	tt.Frame()
	if openHits <= beforeOpen || !lastOpen || queryHits <= beforeQuery || lastQuery != "split" ||
		activeHits <= beforeActive || lastActive != 1 {
		t.Fatalf("Reset 后再次操作 CmdK 必须仍唤醒原订阅者：hits=%d->%d %d->%d %d->%d",
			beforeOpen, openHits, beforeQuery, queryHits, beforeActive, activeHits)
	}

	var nilCmdK *CmdKUIState
	if nilCmdK.IsOpen() || nilCmdK.QuerySignal() != nil || nilCmdK.ActiveSignal() != nil {
		t.Fatal("nil CmdKUIState 读方法应安全返回零值")
	}
	nilCmdK.OpenFresh()
	nilCmdK.Close()
	nilCmdK.Reset()

	assertCleanReactiveRun(t, tt, "CmdKUIState")
}

func TestLightboxImageVideoMutualExclusionAndResetStability(t *testing.T) {
	var mainLB LightboxUIState
	var popLB LightboxUIState

	var openHits, imgHits, vidHits, popOpenHits int
	var lastOpen, lastPopOpen bool
	var lastImg *ImageLightboxState
	var lastVid *VideoLightboxState
	var bothOpenSeen bool

	tt := ui.NewTester(func() {
		ui.Watch(mainLB.WatchOpen, func(open, _ bool) {
			openHits++
			lastOpen = open
		})
		ui.Watch(mainLB.WatchActive, func(img, _ *ImageLightboxState) {
			imgHits++
			lastImg = img
			if img != nil && mainLB.PeekVideo() != nil {
				bothOpenSeen = true
			}
		})
		ui.Watch(mainLB.WatchVideo, func(vid, _ *VideoLightboxState) {
			vidHits++
			lastVid = vid
			if vid != nil && mainLB.PeekActive() != nil {
				bothOpenSeen = true
			}
		})
		ui.Watch(popLB.WatchOpen, func(open, _ bool) {
			popOpenHits++
			lastPopOpen = open
		})
	}, 240, 160)
	defer tt.Close()
	tt.Frame()

	if mainLB.IsOpen() || mainLB.PeekActive() != nil || mainLB.PeekVideo() != nil ||
		openHits != 1 || imgHits != 1 || vidHits != 1 || popOpenHits != 1 {
		t.Fatalf("初始灯箱状态异常：open=%v hits=%d/%d/%d/%d", mainLB.IsOpen(), openHits, imgHits, vidHits, popOpenHits)
	}

	// 1. 打开图片灯箱，仅主窗收到通知。
	img1 := &ImageLightboxState{
		PaneID: "primary",
		Images: []LightboxImage{{Title: "shot.png", Path: "shot.png", FromBubble: true}},
		Index:  0,
		Scale:  1,
	}
	beforePopOpen := popOpenHits
	mainLB.SetActive(img1)
	tt.Frame()
	if !mainLB.IsOpen() || !lastOpen || lastImg != img1 || lastVid != nil || popOpenHits != beforePopOpen || popLB.IsOpen() {
		t.Fatalf("打开图片灯箱状态异常：open=%v/%v img=%v vid=%v popHits=%d->%d",
			mainLB.IsOpen(), lastOpen, lastImg, lastVid, beforePopOpen, popOpenHits)
	}

	// 2. 打开视频灯箱时必须自动关闭互斥的图片灯箱，同时保持整体 WatchOpen 为 true。
	vid1 := &VideoLightboxState{
		PaneID:   "primary",
		Path:     "demo.mp4",
		Title:    "demo.mp4",
		StartPos: 3 * time.Second,
	}
	beforeImg := imgHits
	beforeVid := vidHits
	mainLB.SetVideo(vid1)
	tt.Frame()
	if !mainLB.IsOpen() || !lastOpen || mainLB.PeekActive() != nil || lastImg != nil || mainLB.PeekVideo() != vid1 || lastVid != vid1 ||
		imgHits != beforeImg+1 || vidHits != beforeVid+1 || bothOpenSeen {
		t.Fatalf("打开视频灯箱必须自动关闭图片灯箱且绝不同时非空：open=%v img=%v/%v vid=%v/%v hits=%d->%d %d->%d both=%v",
			mainLB.IsOpen(), mainLB.PeekActive(), lastImg, mainLB.PeekVideo(), lastVid,
			beforeImg, imgHits, beforeVid, vidHits, bothOpenSeen)
	}

	// 3. 切回图片灯箱时必须自动关闭视频灯箱，并与副窗完全隔离。
	img2 := &ImageLightboxState{
		PaneID: "primary",
		Images: []LightboxImage{{Title: "next.png", Path: "next.png"}},
		Scale:  1.5,
	}
	popVid := &VideoLightboxState{PaneID: "popout:s1", Path: "pop.mp4", Title: "pop.mp4"}
	mainLB.SetActive(img2)
	popLB.SetVideo(popVid)
	tt.Frame()
	if mainLB.PeekActive() != img2 || mainLB.PeekVideo() != nil || lastImg != img2 || lastVid != nil || bothOpenSeen {
		t.Fatalf("切回图片灯箱必须自动关闭视频灯箱：img=%v/%v vid=%v/%v both=%v",
			mainLB.PeekActive(), lastImg, mainLB.PeekVideo(), lastVid, bothOpenSeen)
	}
	if !popLB.IsOpen() || !lastPopOpen || popLB.PeekVideo() != popVid {
		t.Fatalf("副窗视频灯箱应独立打开：open=%v/%v vid=%v", popLB.IsOpen(), lastPopOpen, popLB.PeekVideo())
	}

	// 4. Reset 原地清空并保持信号指针稳定，后续再次打开仍可靠唤醒订阅者。
	beforeOpen := openHits
	mainLB.Reset()
	tt.Frame()
	if mainLB.IsOpen() || lastOpen || lastImg != nil || lastVid != nil || openHits <= beforeOpen {
		t.Fatalf("Reset 应关闭灯箱并唤醒原订阅者：open=%v/%v hits=%d->%d",
			mainLB.IsOpen(), lastOpen, beforeOpen, openHits)
	}
	if !popLB.IsOpen() || popLB.PeekVideo() != popVid {
		t.Fatal("主窗 Lightbox Reset 不得影响副窗灯箱")
	}

	beforeOpen = openHits
	beforeVid = vidHits
	mainLB.SetVideo(vid1)
	tt.Frame()
	if openHits <= beforeOpen || vidHits <= beforeVid || !lastOpen || lastVid != vid1 {
		t.Fatalf("Reset 后再次打开视频灯箱必须仍唤醒原订阅者：openHits=%d->%d vidHits=%d->%d",
			beforeOpen, openHits, beforeVid, vidHits)
	}

	var nilLB *LightboxUIState
	if nilLB.IsOpen() || nilLB.PeekActive() != nil || nilLB.PeekVideo() != nil {
		t.Fatal("nil LightboxUIState 读方法应安全返回零值")
	}
	nilLB.SetActive(img1)
	nilLB.SetVideo(vid1)
	nilLB.Reset()

	assertCleanReactiveRun(t, tt, "LightboxUIState")
}
