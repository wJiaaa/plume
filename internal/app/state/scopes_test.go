// scopes_test.go 覆盖主窗双分屏窗格级隔离（模型菜单/补全/思考/权限互不抢锚点）以及三类窗口（主窗/独立会话窗/独立面板窗）独立浮层与关窗零残留。
package state

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	envview "plume/internal/app/state/environment"
	statenav "plume/internal/app/state/interaction/navigation"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	"plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
)

func TestSplitPanesIndependentModelMenuAndAutocompleteIsolation(t *testing.T) {
	a := &App{
		models: []pane.ComposerModel{
			{Id: "openai/gpt-5", Provider: "OpenAI", Name: "GPT-5"},
			{Id: "anthropic/claude-opus-4", Provider: "Anthropic", Name: "Claude Opus 4"},
		},
		Views: map[string]*SessionView{
			"s-left":  {Id: "s-left"},
			"s-right": {Id: "s-right"},
		},
	}
	a.CommitActiveSession("s-left")
	mgr := a.EnsurePanes()
	leftPane := mgr.Primary
	rightPane, ok := mgr.OpenSecondary("s-right")
	if !ok || leftPane == nil || rightPane == nil {
		t.Fatalf("开启双分屏失败: left=%v right=%v ok=%v", leftPane, rightPane, ok)
	}

	mainWin := a.MainWindow()
	leftScope := mainWin.EnsurePane(leftPane)
	rightScope := mainWin.EnsurePane(rightPane)
	if leftScope == rightScope {
		t.Fatal("左右分屏必须绑定不同的持久 PaneScope 实例")
	}
	// 再次 EnsurePane 必须返回同一持久实例，绝不重建丢失状态。
	if mainWin.EnsurePane(leftPane) != leftScope || mainWin.EnsurePane(rightPane) != rightScope {
		t.Fatal("EnsurePane 必须复用持久 PaneScope 实例")
	}

	// 左屏打开模型菜单并输入过滤词，右屏打开自动补全与模型/权限弹层。
	leftScope.ModelMenu.SetOpen(true)
	leftScope.ModelMenu.SetQuery("opus")

	rightPane.EnsureComposer().Ac.Open = true
	rightScope.SetPermOpen(true)
	rightScope.ModelMenu.SetOpen(true)
	rightScope.ModelMenu.SetQuery("gpt")
	rightScope.SyncTransientComposerPopovers()

	if !leftScope.ModelMenu.IsOpen() || leftScope.ModelMenu.Query() != "opus" {
		t.Fatalf("左屏模型菜单信号异常: open=%v query=%q", leftScope.ModelMenu.IsOpen(), leftScope.ModelMenu.Query())
	}
	if !rightScope.ModelMenu.IsOpen() || rightScope.ModelMenu.Query() != "gpt" || !ui.Untrack(rightScope.WatchPermOpen) {
		t.Fatalf("右屏弹层信号异常: modelOpen=%v query=%q perm=%v", rightScope.ModelMenu.IsOpen(), rightScope.ModelMenu.Query(), ui.Untrack(rightScope.WatchPermOpen))
	}
	if leftPane.EnsureComposer().Ac.Open || !rightPane.EnsureComposer().Ac.Open {
		t.Fatalf("左右屏自动补全应互不串扰: left=%v right=%v", leftPane.EnsureComposer().Ac.Open, rightPane.EnsureComposer().Ac.Open)
	}

	// 仅关闭左屏临时弹层时，右屏的模型菜单、补全与权限弹层必须完整保留。
	leftScope.CloseTransientPopovers()
	if leftScope.ModelMenu.IsOpen() {
		t.Fatal("关闭左屏弹层后左屏 ModelMenu 应为关闭")
	}
	if !rightScope.ModelMenu.IsOpen() || !rightScope.PermOpen || !rightPane.EnsureComposer().Ac.Open {
		t.Fatalf("关闭左屏弹层不得影响右屏: modelOpen=%v perm=%v ac=%v", rightScope.ModelMenu.IsOpen(), rightScope.PermOpen, rightPane.EnsureComposer().Ac.Open)
	}

	// 检查 Overlay Key 隔离：primary 保持基准 key，secondary 自动加窗格前缀。
	if got := leftScope.ScopedOverlayKey("model-menu"); got != "model-menu" {
		t.Fatalf("primary key 应保持 model-menu，got=%q", got)
	}
	if got := rightScope.ScopedOverlayKey("model-menu"); got != "pane:"+pane.SecondaryID+":model-menu" {
		t.Fatalf("secondary key 应隔离，got=%q", got)
	}
}

func TestThreeWindowScopesIndependentOverlaysAndZeroLeakDispose(t *testing.T) {
	a := &App{
		Views: map[string]*SessionView{
			"s-main":   {Id: "s-main"},
			"s-popout": {Id: "s-popout"},
		},
	}
	a.CommitActiveSession("s-main")

	mainWin := a.MainWindow()
	mainPane := mainWin.EnsurePane(a.PrimaryPane())

	// 1. 独立会话副窗与独立面板副窗对称调用 EnsureWindow。
	sw := &SessionPopoutWindow{SessionID: "s-popout"}
	swPane := sw.EnsurePane()
	sessWinID := SessionWindowID("s-popout")
	sessWin := sw.EnsureScope(a)
	sessPane := sessWin.EnsurePane(swPane)

	panelWinID := PanelWindowID(7)
	panelWin := a.EnsureWindow(panelWinID, true)

	if mainWin.WindowID != MainWindowID || mainWin.Popout {
		t.Fatalf("主窗作用域异常: %+v", mainWin)
	}
	if sessWin.WindowID != sessWinID || !sessWin.Popout || a.Window(sessWinID) != sessWin {
		t.Fatalf("独立会话窗作用域未对称登记: %+v", sessWin)
	}
	if panelWin.WindowID != panelWinID || !panelWin.Popout || a.Window(panelWinID) != panelWin {
		t.Fatalf("独立面板窗作用域未对称登记: %+v", panelWin)
	}

	// 三窗各自打开独立浮层、确认框、Cmd+K 与灯箱，通过原生细粒度信号独立隔离。
	mainWin.CmdK.SetOpen(true)
	mainWin.SetNotifyOpen(true)
	mainPane.ModelMenu.SetOpen(true)
	mainWin.OpenSessionBypassConfirm("primary", "s-main")
	mainWin.OpenImageLightbox("", []stateoverlay.LightboxImage{{Title: "main.png", Path: "main.png"}}, 0)
	// 重新打开主窗临时弹层（OpenImageLightbox 内部会先清理本窗临时弹层）
	mainWin.SetNotifyOpen(true)
	mainPane.ModelMenu.SetOpen(true)
	mainWin.RefreshPanePopoverState()

	sessWin.CmdK.SetOpen(true)
	sessWin.OpenSessionBypassConfirm(swPane.ID, "s-pop")
	sessPane.ModelMenu.SetOpen(true)
	sessPane.SetPermOpen(true)
	swPane.EnsureComposer().Ac.Open = true
	sessWin.EnvCard.OverlayOpen = true
	sessWin.OpenImageLightbox(swPane.ID, []stateoverlay.LightboxImage{{Title: "popout.png", Path: "popout.png"}}, 0)
	sessPane.ModelMenu.SetOpen(true)
	sessPane.SetPermOpen(true)
	swPane.EnsureComposer().Ac.Open = true
	sessWin.EnvCard.OverlayOpen = true
	sessWin.RefreshPanePopoverState()

	panelWin.OpenImageLightbox(panelWinID, []stateoverlay.LightboxImage{{Title: "panel.png", Path: "panel.png"}}, 0)
	panelWin.Confirms.SetTerminalClose(&stateoverlay.TerminalCloseConfirmState{TabID: 7, Title: "term-1"})
	_ = ui.Untrack(panelWin.Confirms.WatchTerminalClose)
	panelWin.ShiftHeld = true
	panelWin.RefreshPanePopoverState()

	// 主窗按下 Escape / 关闭主窗临时弹层，绝不得关闭独立会话窗或独立面板窗的浮层与灯箱。
	mainWin.CloseTransientPopovers()
	if mainWin.IsNotifyOpen() || ui.Untrack(mainWin.WatchNotifyOpen) || mainPane.ModelMenu.IsOpen() {
		t.Fatalf("主窗 CloseTransientPopovers 应关闭主窗临时弹层: notify=%v model=%v", mainWin.IsNotifyOpen(), mainPane.ModelMenu.IsOpen())
	}
	if !sessPane.ModelMenu.IsOpen() || !sessPane.PermOpen || !swPane.EnsureComposer().Ac.Open || !sessWin.EnvCard.OverlayOpen {
		t.Fatalf("主窗 CloseTransientPopovers 不得跨窗误关独立会话窗弹层: model=%v perm=%v ac=%v env=%v",
			sessPane.ModelMenu.IsOpen(), sessPane.PermOpen, swPane.EnsureComposer().Ac.Open, sessWin.EnvCard.OverlayOpen)
	}
	if !sessWin.Lightbox.IsOpen() || !panelWin.Lightbox.IsOpen() {
		t.Fatal("主窗 CloseTransientPopovers 不得关闭副窗灯箱")
	}

	// 独立会话窗关闭本窗灯箱与临时弹层，不得影响主窗与独立面板窗。
	sessWin.CloseImageLightbox()
	sessWin.CloseTransientPopovers()
	if sessWin.Lightbox.IsOpen() || sessPane.ModelMenu.IsOpen() || swPane.EnsureComposer().Ac.Open {
		t.Fatal("会话副窗关闭灯箱与临时弹层后本窗状态应清空")
	}
	if !mainWin.Lightbox.IsOpen() || !mainWin.CmdK.IsOpen() || !ui.Untrack(mainWin.CmdK.WatchOpen) {
		t.Fatal("会话副窗关闭动作不得影响主窗灯箱或 Cmd+K")
	}
	if !panelWin.Lightbox.IsOpen() || panelWin.Confirms.PeekTerminalClose() == nil || !panelWin.ShiftHeld {
		t.Fatal("会话副窗关闭动作不得影响独立面板窗状态")
	}

	// 独立面板窗与独立会话窗依次 DisposeWindow，验证零残留且不影响主窗。
	a.DisposeWindow(panelWinID)
	if a.Window(panelWinID) != nil {
		t.Fatal("DisposeWindow 后独立面板窗不应残留在窗口表中")
	}
	if panelWin.Lightbox.IsOpen() || panelWin.Confirms.PeekTerminalClose() != nil || ui.Untrack(panelWin.Confirms.WatchTerminalClose) != nil {
		t.Fatal("DisposeWindow 后独立面板窗确认框/灯箱与信号应彻底清空")
	}

	a.DisposeWindow(sessWinID)
	if a.Window(sessWinID) != nil {
		t.Fatal("DisposeWindow 后独立会话窗不应残留在窗口表中")
	}
	if sessWin.CmdK.IsOpen() || ui.Untrack(sessWin.CmdK.WatchOpen) || len(sessWin.panes) != 0 {
		t.Fatal("DisposeWindow 后独立会话窗 Cmd+K/窗格表与信号应彻底清空")
	}

	// DisposeWindow(MainWindowID) 必须保护主窗不被误删。
	a.DisposeWindow(MainWindowID)
	if a.Window(MainWindowID) != mainWin || !mainWin.Lightbox.IsOpen() {
		t.Fatal("主窗作用域不可被 DisposeWindow 销毁")
	}
}

func TestWindowScopeBindContextCleanup(t *testing.T) {
	a := &App{}
	mainWin := a.MainWindow()
	popWin := a.EnsureWindow(SessionWindowID("s-bridge"), true)

	var mainCtx, popCtx *ui.Context
	ttMain := ui.NewTester(func() {
		mainCtx = ui.Current()
		mainWin.BindContext(mainCtx)
	}, 400, 300)
	ttPop := ui.NewTester(func() {
		popCtx = ui.Current()
		popWin.BindContext(popCtx)
	}, 400, 300)
	ttMain.Frame()
	ttPop.Frame()

	if a.WindowForContext(mainCtx) != mainWin {
		t.Fatal("主窗 ui.Context 应映射到 MainWindow")
	}
	if a.WindowForContext(popCtx) != popWin {
		t.Fatal("副窗 ui.Context 应映射到独立 WindowScope")
	}

	ttPop.Close()
	if popWin.UICtx != nil {
		t.Fatal("副窗卸载后应自动清理 UICtx")
	}
	if a.WindowForContext(mainCtx) != mainWin {
		t.Fatal("副窗卸载不得影响主窗上下文绑定")
	}
	ttMain.Close()
}

func TestSharedConfirmWindowOwnershipAndMainWindowRecovery(t *testing.T) {
	a := &App{}
	mainWin := a.MainWindow()
	popID := SessionWindowID("s-pop")
	popWin := a.EnsureWindow(popID, true)
	ownsRevert := func(w *WindowScope) bool {
		rm := a.AgentRuntime.Workflow.RevertModal
		return rm != nil && w.OwnsSharedConfirm(rm.WindowID)
	}
	ownsUndo := func(w *WindowScope) bool {
		uc := a.AgentRuntime.Workflow.UndoConfirm
		return uc != nil && w.OwnsSharedConfirm(uc.WindowID)
	}

	// 副窗打开 Rename 与 RevertModal：主窗不得认领，且主窗自身 Bypass 确认仍独立可用。
	popWin.SetConfirmTarget(popID, "s-pop")
	a.SessionList.OpenRename(&statenav.SessionRenameState{SessionID: "s-pop", WindowID: popID, Draft: "x"})
	a.AgentRuntime.Workflow.RevertModal = &statewf.RevertWithFilesState{SessionID: "s-pop", WindowID: popID}
	a.AgentRuntime.Workflow.BumpRevertModal()
	gotConfirm := mainWin.OpenSessionBypassConfirm("primary", "s-main")

	if mainWin.HasSessionDialog() || !popWin.HasSessionDialog() {
		t.Fatalf("Rename 应仅归属副窗：main=%v pop=%v", mainWin.HasSessionDialog(), popWin.HasSessionDialog())
	}
	if ownsRevert(mainWin) || !ownsRevert(popWin) {
		t.Fatalf("RevertModal 归属应仅在副窗为 true：main=%v pop=%v", ownsRevert(mainWin), ownsRevert(popWin))
	}
	if got := ui.Untrack(mainWin.Confirms.WatchBypass); got == nil || got != gotConfirm || got.IsGlobal || got.TargetSessionID != "s-main" || got.PaneID != "primary" || got.Generation == 0 {
		t.Fatalf("副窗打开共享确认弹窗时不得压制主窗自身 Bypass 确认，got=%+v", got)
	}
	// 验证单调代际与一次性认领（过期代际拒绝、匹配代际一次性消费、全局默认确认区分 IsGlobal）。
	if _, ok := mainWin.TakeBypassConfirm(gotConfirm.Generation + 99); ok {
		t.Fatal("不匹配的代际不得认领 Bypass 确认框")
	}
	claimed, ok := mainWin.TakeBypassConfirm(gotConfirm.Generation)
	if !ok || claimed != gotConfirm || mainWin.Confirms.PeekBypass() != nil || ui.Untrack(mainWin.Confirms.WatchBypass) != nil {
		t.Fatalf("匹配代际应一次性消费并清空 Bypass 确认框：ok=%v claimed=%+v cur=%+v", ok, claimed, mainWin.Confirms.PeekBypass())
	}
	if _, ok := mainWin.TakeBypassConfirm(gotConfirm.Generation); ok {
		t.Fatal("已消费的 Bypass 确认框不得被重复认领")
	}
	globalConfirm := mainWin.OpenGlobalBypassConfirm()
	if globalConfirm == nil || !globalConfirm.IsGlobal || globalConfirm.TargetSessionID != "" || globalConfirm.Generation <= gotConfirm.Generation {
		t.Fatalf("全局 Bypass 确认框应标记 IsGlobal=true 且代际单调递增：%+v", globalConfirm)
	}
	mainWin.CloseBypassConfirm()
	if mainWin.Confirms.PeekBypass() != nil || ui.Untrack(mainWin.Confirms.WatchBypass) != nil {
		t.Fatal("CloseBypassConfirm 应清空确认状态与信号")
	}

	// 副窗直接关闭并销毁后，主窗 TargetPaneID 未受污染，后续打开主窗 Rename/RevertModal 一切正常。
	a.SessionList.CloseRename()
	a.AgentRuntime.Workflow.RevertModal = nil
	a.AgentRuntime.Workflow.BumpRevertModal()
	a.DisposeWindow(popID)
	if mainWin.Confirms.TargetPaneID != "" {
		t.Fatalf("副窗打开/关闭确认弹窗不应污染主窗 TargetPaneID，got=%q", mainWin.Confirms.TargetPaneID)
	}
	a.SessionList.OpenRename(&statenav.SessionRenameState{SessionID: "s-main", WindowID: MainWindowID, Draft: "ok"})
	a.AgentRuntime.Workflow.RevertModal = &statewf.RevertWithFilesState{SessionID: "s-main", WindowID: MainWindowID}
	a.AgentRuntime.Workflow.BumpRevertModal()
	if !mainWin.HasSessionDialog() || !ownsRevert(mainWin) {
		t.Fatalf("副窗关闭后主窗共享确认弹窗必须正常可用：sessDlg=%v revert=%v", mainWin.HasSessionDialog(), ownsRevert(mainWin))
	}
	// 空 WindowID 不再兼容旧夹具按 TargetPaneID 回退认领，任何窗口均返回 false。
	popWin = a.EnsureWindow(popID, true)
	popWin.SetConfirmTarget(popID, "s-pop")
	if mainWin.OwnsSharedConfirm("") || popWin.OwnsSharedConfirm("") {
		t.Fatal("OwnsSharedConfirm 空 WindowID 必须返回 false")
	}
	_ = ownsUndo
}

func TestOverlaySignalsLazyInitAndResolveConfirmWindowIDIsolation(t *testing.T) {
	a := &App{}
	mainWin := a.MainWindow()
	pop1ID := SessionWindowID("s-1")
	pop2ID := SessionWindowID("s-2")
	panelID := PanelWindowID(7)

	pop1 := a.EnsureWindow(pop1ID, true)
	panelWin := a.EnsureWindow(panelID, true)
	pop1.SetConfirmTarget(pop1ID, "s-1")
	a.AgentRuntime.Workflow.RevertModal = &statewf.RevertWithFilesState{SessionID: "s-1", WindowID: pop1ID}
	a.AgentRuntime.Workflow.UndoConfirm = &statewf.DeliveryUndoConfirm{SessionID: "s-1", WindowID: pop1ID}
	a.AgentRuntime.Workflow.BumpRevertModal()
	a.AgentRuntime.Workflow.BumpUndoConfirm()

	// 在 pop1 打开撤回/撤销弹窗期间新建 pop2，pop2 不得认领 pop1 的共享确认弹窗，且窗口原生确认信号均为 nil。
	pop2 := a.EnsureWindow(pop2ID, true)
	if pop2.OwnsSharedConfirm(a.AgentRuntime.Workflow.RevertModal.WindowID) || pop2.OwnsSharedConfirm(a.AgentRuntime.Workflow.UndoConfirm.WindowID) || ui.Untrack(pop2.Confirms.WatchBypass) != nil {
		t.Fatalf("新建副窗不得继承他窗确认弹窗：revert=%v undo=%v bypass=%v",
			pop2.OwnsSharedConfirm(a.AgentRuntime.Workflow.RevertModal.WindowID),
			pop2.OwnsSharedConfirm(a.AgentRuntime.Workflow.UndoConfirm.WindowID),
			ui.Untrack(pop2.Confirms.WatchBypass))
	}

	// 有活跃主窗 UI 上下文时，即便同会话副窗残留 TargetPaneID，主窗触发的确认弹窗也必须归属 MainWindowID。
	var gotMain, gotPanel, gotPop1 string
	ttMain := ui.NewTester(func() {
		mainWin.BindContext(ui.Current())
		gotMain = a.ResolveConfirmWindowID("s-1")
	}, 200, 120)
	ttMain.Frame()
	ttMain.Close()

	// 面板弹出窗本身不承载撤销弹窗，在面板弹出窗内点击撤销必须落回 MainWindowID 而非隐身。
	ttPanel := ui.NewTester(func() {
		panelWin.BindContext(ui.Current())
		gotPanel = a.ResolveConfirmWindowID("s-1")
	}, 200, 120)
	ttPanel.Frame()
	ttPanel.Close()

	// 独立会话副窗上下文下则精确归属该会话副窗。
	ttPop1 := ui.NewTester(func() {
		pop1.BindContext(ui.Current())
		gotPop1 = a.ResolveConfirmWindowID("s-1")
	}, 200, 120)
	ttPop1.Frame()
	ttPop1.Close()

	if gotMain != MainWindowID || gotPanel != MainWindowID || gotPop1 != pop1ID {
		t.Fatalf("ResolveConfirmWindowID 窗口归属异常：main=%q panel=%q pop1=%q", gotMain, gotPanel, gotPop1)
	}
}

func TestWindowScopeSelectionQuoteObserversIsolationAndCleanup(t *testing.T) {
	a := &App{}
	mainWin := a.MainWindow()
	panelID := PanelWindowID(12)
	panelWin := a.EnsureWindow(panelID, true)

	mainQ := &transcript.SelectionQuoteState{ListRect: ui.Rect{X: 0, Y: 0, W: 400, H: 400}}
	panelQ := &transcript.SelectionQuoteState{ListRect: ui.Rect{X: 0, Y: 0, W: 400, H: 400}}
	mainTick := mainQ.EnsureTick()
	panelTick := panelQ.EnsureTick()

	unregMain := mainWin.RegisterSelectionQuoteObserver(mainQ, func() float32 { return 0 })
	_ = panelWin.RegisterSelectionQuoteObserver(panelQ, func() float32 { return 20 })

	now := time.Now()
	// 在面板弹出窗内完成一次拖拽划选：只更新 panelQ，绝不影响 mainQ。
	panelQ.ObserveListInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, Clicks: 1, X: 20, Y: 40}, 20)
	panelWin.ObserveRootInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: 140, Y: 40}, now)
	if !panelQ.HasAnchor || panelTick.Peek() == 0 {
		t.Fatalf("panelWin.ObserveRootInput 应更新本窗格划词锚点并递增局部 tick：panelQ=%+v tick=%d", panelQ, panelTick.Peek())
	}
	if mainQ.HasAnchor || mainTick.Peek() != 0 {
		t.Fatalf("panelWin 输入不得串扰 mainWin 划词状态：mainQ=%+v tick=%d", mainQ, mainTick.Peek())
	}

	// 在主窗完成划选后调用 mainWin.CloseTransientPopovers：仅收起并刷新 mainQ，不碰 panelQ。
	mainQ.ObserveListInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, Clicks: 1, X: 10, Y: 30}, 0)
	mainWin.ObserveRootInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: 120, Y: 30}, now)
	if !mainQ.HasAnchor {
		t.Fatalf("mainWin 划选应建立锚点：%+v", mainQ)
	}
	beforeMainTick := mainTick.Peek()
	mainWin.CloseTransientPopovers()
	if mainQ.HasAnchor || !mainQ.Dismissed || mainTick.Peek() == beforeMainTick {
		t.Fatalf("mainWin.CloseTransientPopovers 应同步收起并唤醒 mainQ：mainQ=%+v before=%d after=%d", mainQ, beforeMainTick, mainTick.Peek())
	}
	if !panelQ.HasAnchor || panelQ.Dismissed {
		t.Fatalf("mainWin.CloseTransientPopovers 不得误关 panelWin 划词浮条：panelQ=%+v", panelQ)
	}

	// 注销与窗口销毁后均不再接收根指针事件。
	unregMain()
	mainQ.ObserveListInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, Clicks: 1, X: 10, Y: 30}, 0)
	mainWin.ObserveRootInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: 120, Y: 30}, now)
	if mainQ.HasAnchor {
		t.Fatal("注销后的划词观测项不应再接收窗口根指针事件")
	}

	a.DisposeWindow(panelID)
	if panelQ.HasAnchor || !panelQ.Dismissed {
		t.Fatalf("DisposeWindow 应关闭该窗口残留的划词浮条：panelQ=%+v", panelQ)
	}
}

func TestOverlayReadWriteSeparationAndInPlaceReset(t *testing.T) {
	a := &App{}
	mainWin := a.MainWindow()
	popID := SessionWindowID("s-rw")
	popWin := a.EnsureWindow(popID, true)

	var lightboxHits, updHits, storageHits, popModalHits, popLightboxHits int
	var lastPopModal bool
	tt := ui.NewTester(func() {
		ui.Watch(mainWin.Lightbox.WatchOpen, func(_, _ bool) { lightboxHits++ })
		ui.Watch(a.WatchUpdateModalOpen, func(_, _ bool) { updHits++ })
		ui.Watch(mainWin.Confirms.WatchStorageConfirmOpen, func(_, _ bool) { storageHits++ })
		ui.Watch(func() bool { return a.WatchPopoutModalOpen(popID) }, func(open, _ bool) {
			popModalHits++
			lastPopModal = open
		})
		ui.Watch(popWin.Lightbox.WatchOpen, func(_, _ bool) { popLightboxHits++ })
	}, 320, 200)
	defer tt.Close()
	tt.Frame()

	// 非追踪读函数必须在无追踪上下文调用且产生 0 UntrackedReads。
	if a.HasPopoutModalOpen(popID) || mainWin.Lightbox.IsOpen() {
		t.Fatal("初始态全部非追踪遮罩判定应为 false")
	}

	// 验证 Lightbox、UpdateModal 均通过原生细粒度单源信号精准唤醒订阅者。
	before := lightboxHits
	a.OpenImageLightbox([]stateoverlay.LightboxImage{{Title: "a.png", Path: "a.png"}}, 0)
	tt.Frame()
	if lightboxHits == before || !mainWin.Lightbox.IsOpen() {
		t.Fatal("OpenImageLightbox 必须唤醒 Lightbox.WatchOpen")
	}
	a.CloseImageLightbox()
	tt.Frame()

	before = updHits
	a.HostRuntime.Upd.DialogOpen = true
	a.BumpUpd()
	tt.Frame()
	if updHits == before {
		t.Fatal("BumpUpd 必须唤醒 WatchUpdateModalOpen")
	}

	// 验证存储确认框通过原生细粒度信号唤醒订阅者，
	// 且 Confirms.Reset 原地清空后不切断存储确认信号指针。
	before = storageHits
	mainWin.Confirms.SetStoragePurge(&stateoverlay.StoragePurgeConfirmState{Days: 7})
	tt.Frame()
	if storageHits == before || !mainWin.Confirms.HasStorageConfirmOpen() {
		t.Fatal("SetStoragePurge 必须唤醒 WatchStorageConfirmOpen")
	}
	mainWin.Confirms.Reset()
	tt.Frame()
	if mainWin.Confirms.HasStorageConfirmOpen() {
		t.Fatal("Confirms.Reset 后 HasStorageConfirmOpen 应回落为 false")
	}
	before = storageHits
	mainWin.Confirms.SetArchivedBatchDeleteIDs([]string{"s-arch-1"})
	tt.Frame()
	if storageHits == before || !mainWin.Confirms.HasStorageConfirmOpen() {
		t.Fatal("Confirms.Reset 后再次 SetArchivedBatchDeleteIDs 必须仍唤醒原信号订阅者")
	}
	mainWin.Confirms.SetArchivedBatchDeleteIDs(nil)
	tt.Frame()

	// 验证副窗内新增的 TerminalClose/FileDelete/FileCandidates 等弹窗也会唤醒 WatchPopoutModalOpen 并与 HasPopoutModalOpen 完全一致。
	popWin.Confirms.SetTerminalClose(&stateoverlay.TerminalCloseConfirmState{TabID: 1, Title: "zsh"})
	tt.Frame()
	if !lastPopModal || !a.HasPopoutModalOpen(popID) {
		t.Fatalf("副窗打开 TerminalClose 后 WatchPopoutModalOpen/HasPopoutModalOpen 应为 true: watch=%v has=%v", lastPopModal, a.HasPopoutModalOpen(popID))
	}
	popWin.Confirms.SetTerminalClose(nil)
	tt.Frame()
	if lastPopModal || a.HasPopoutModalOpen(popID) {
		t.Fatalf("副窗关闭 TerminalClose 后应回落为 false: watch=%v has=%v", lastPopModal, a.HasPopoutModalOpen(popID))
	}

	// 验证 Popout 窗 Lightbox 原地 Reset 不切断底层信号指针，重开后仍可靠唤醒 WatchPopoutModalOpen 与 Lightbox.WatchOpen。
	popWin.OpenImageLightbox(popID, []stateoverlay.LightboxImage{{Title: "pop.png", Path: "pop.png"}}, 0)
	tt.Frame()
	if !lastPopModal || !a.HasPopoutModalOpen(popID) {
		t.Fatalf("副窗打开灯箱后 WatchPopoutModalOpen/HasPopoutModalOpen 应为 true: watch=%v has=%v", lastPopModal, a.HasPopoutModalOpen(popID))
	}
	popWin.Lightbox.Reset()
	tt.Frame()
	if lastPopModal || a.HasPopoutModalOpen(popID) {
		t.Fatalf("Lightbox.Reset 后应保持信号连通并回落为 false: watch=%v has=%v", lastPopModal, a.HasPopoutModalOpen(popID))
	}
	beforePopLB := popLightboxHits
	popWin.OpenImageLightbox(popID, []stateoverlay.LightboxImage{{Title: "pop2.png", Path: "pop2.png"}}, 0)
	tt.Frame()
	if popLightboxHits == beforePopLB || !lastPopModal {
		t.Fatalf("Lightbox.Reset 后再次打开必须仍唤醒原信号订阅者: lbHits=%d->%d lastPopModal=%v",
			beforePopLB, popLightboxHits, lastPopModal)
	}

	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("读写分离测试存在未追踪信号读取：%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("读写分离测试存在构建期信号写入：%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("读写分离测试存在死监听：%v", got)
	}
}

func TestWatchPopoutModalOpenTracksEnvCardDefaultConfirm(t *testing.T) {
	var nilWin *WindowScope
	if nilWin.WatchEnvCardGitConfirm() {
		t.Fatal("nil WindowScope 的 WatchEnvCardGitConfirm 应返回 false")
	}

	a := &App{}
	popID := SessionWindowID("s-env-confirm")
	popWin := a.EnsureWindow(popID, true)

	var gotOpen bool
	var hits int
	tt := ui.NewTester(func() {
		ui.Watch(func() bool { return a.WatchPopoutModalOpen(popID) }, func(open, _ bool) {
			hits++
			gotOpen = open
		})
	}, 320, 200)
	defer tt.Close()
	tt.Frame()

	if gotOpen || a.HasPopoutModalOpen(popID) {
		t.Fatalf("初始副窗模态态应为 false: watch=%v has=%v", gotOpen, a.HasPopoutModalOpen(popID))
	}

	before := hits
	popWin.EnvCard.GitWork.ConfirmAction = &envview.PendingGitActionConfirm{
		Action:          envview.GitActionPush,
		Branch:          "main",
		IsDefaultBranch: true,
	}
	popWin.EnvCard.Touch()
	tt.Frame()
	if hits != before+1 || !gotOpen || !a.HasPopoutModalOpen(popID) {
		t.Fatalf("打开环境卡片 Git 操作确认框后应唤醒 WatchPopoutModalOpen: hits=%d->%d watch=%v has=%v",
			before, hits, gotOpen, a.HasPopoutModalOpen(popID))
	}

	before = hits
	popWin.EnvCard.GitWork.ConfirmAction = nil
	popWin.EnvCard.Touch()
	tt.Frame()
	if hits != before+1 || gotOpen || a.HasPopoutModalOpen(popID) {
		t.Fatalf("关闭环境卡片 Git 操作确认框后应回落为 false: hits=%d->%d watch=%v has=%v",
			before, hits, gotOpen, a.HasPopoutModalOpen(popID))
	}

	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("未追踪信号读取：%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("构建期信号写入：%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("死监听：%v", got)
	}
}

func TestResolveSessionWebViewTargetMatchesSessionWindowID(t *testing.T) {
	const sid = "sess-offer-popout"
	wantWinID := SessionWindowID(sid)

	a := &App{}
	sw := &SessionPopoutWindow{SessionID: sid}
	popPane := sw.EnsurePane()
	a.SessionWindows = map[string]*SessionPopoutWindow{sid: sw}

	// 1. 通过 cp 参数解析：与 WindowForPane(popPane).WindowID 单一事实源一致。
	if pop, winID, _ := ResolveSessionWebViewTarget(a, popPane); !pop || winID != wantWinID || winID != a.WindowForPane(popPane).WindowID {
		t.Fatalf("cp 路径 WindowID 必须与 SessionWindowID/WindowForPane 一致：pop=%v got=%q want=%q", pop, winID, wantWinID)
	}

	// 2. 通过 RenderPane 解析：同样返回 SessionWindowID。
	a.MainWindow().RenderPane = popPane
	if pop, winID, _ := ResolveSessionWebViewTarget(a, nil); !pop || winID != wantWinID {
		t.Fatalf("RenderPane 路径 WindowID 必须返回 SessionWindowID：pop=%v got=%q want=%q", pop, winID, wantWinID)
	}
	a.MainWindow().RenderPane = nil

	// 3. 通过当前渲染窗口 BindWindowPopout 解析：同样返回 SessionWindowID。
	var gotPop bool
	var gotWinID string
	tt := ui.NewTester(func() {
		a.BindWindowPopout(sw)
		gotPop, gotWinID, _ = ResolveSessionWebViewTarget(a, nil)
	}, 200, 120)
	defer tt.Close()
	tt.Frame()
	if !gotPop || gotWinID != wantWinID {
		t.Fatalf("WindowPopout 路径 WindowID 必须返回 SessionWindowID：pop=%v got=%q want=%q", gotPop, gotWinID, wantWinID)
	}

	// 4. 主窗回退：返回 MainWindowID。
	if pop, winID, _ := ResolveSessionWebViewTarget(a, a.PrimaryPane()); pop || winID != MainWindowID {
		t.Fatalf("主窗路径必须返回 MainWindowID：pop=%v got=%q want=%q", pop, winID, MainWindowID)
	}
}

func TestWatchPopoutModalOpenTracksKnowledgeDialogPerWindow(t *testing.T) {
	pop1ID := SessionWindowID("s-know-1")
	pop2ID := SessionWindowID("s-know-2")
	openByWin := map[string]*ui.Signal[bool]{
		pop1ID: ui.NewSignal(false),
		pop2ID: ui.NewSignal(false),
	}

	a := &App{
		Host: HostBridgeState{
			WatchKnowledgeDialog: func(windowID string) bool {
				if sig := openByWin[windowID]; sig != nil {
					return sig.Get()
				}
				return false
			},
		},
	}
	a.EnsureWindow(pop1ID, true)
	a.EnsureWindow(pop2ID, true)

	var pop1Open, pop2Open bool
	var pop1Hits, pop2Hits int
	tt := ui.NewTester(func() {
		ui.Watch(func() bool { return a.WatchPopoutModalOpen(pop1ID) }, func(open, _ bool) {
			pop1Hits++
			pop1Open = open
		})
		ui.Watch(func() bool { return a.WatchPopoutModalOpen(pop2ID) }, func(open, _ bool) {
			pop2Hits++
			pop2Open = open
		})
	}, 320, 200)
	defer tt.Close()
	tt.Frame()

	if pop1Open || pop2Open || a.HasPopoutModalOpen(pop1ID) || a.HasPopoutModalOpen(pop2ID) {
		t.Fatalf("初始副窗模态态应均为 false：pop1=%v pop2=%v", pop1Open, pop2Open)
	}

	before1, before2 := pop1Hits, pop2Hits
	openByWin[pop1ID].Set(true)
	tt.Frame()
	if pop1Hits != before1+1 || !pop1Open || !a.HasPopoutModalOpen(pop1ID) {
		t.Fatalf("pop1 打开知识弹窗应唤醒 WatchPopoutModalOpen：hits=%d->%d open=%v has=%v",
			before1, pop1Hits, pop1Open, a.HasPopoutModalOpen(pop1ID))
	}
	if pop2Hits != before2 || pop2Open || a.HasPopoutModalOpen(pop2ID) {
		t.Fatalf("pop1 打开知识弹窗不得波及 pop2：hits=%d->%d open=%v has=%v",
			before2, pop2Hits, pop2Open, a.HasPopoutModalOpen(pop2ID))
	}

	openByWin[pop1ID].Set(false)
	tt.Frame()
	if pop1Open || a.HasPopoutModalOpen(pop1ID) {
		t.Fatalf("pop1 关闭知识弹窗后应回落为 false：open=%v has=%v", pop1Open, a.HasPopoutModalOpen(pop1ID))
	}
	if u, w, se := tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects(); len(u)+len(w)+len(se) > 0 {
		t.Fatalf("知识弹窗副窗模态订阅存在响应式异常：untracked=%v writes=%v static=%v", u, w, se)
	}
}

func TestObserveRootInputBumpsOnClickingCardClear(t *testing.T) {
	a := &App{}
	win := a.MainWindow()
	q := &transcript.SelectionQuoteState{ClickingCard: true}
	tick := q.EnsureTick()
	unreg := win.RegisterSelectionQuoteObserver(q, nil)
	defer unreg()

	before := tick.Peek()
	win.ObserveRootInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0}, time.Now())
	if q.ClickingCard {
		t.Fatal("InputPointerUp 应清除 ClickingCard")
	}
	if tick.Peek() != before+1 {
		t.Fatalf("ClickingCard 清除必须触发 SelectionQuoteState.Bump：tick=%d->%d", before, tick.Peek())
	}
}

func TestDisposePaneClearsCardExpansionState(t *testing.T) {
	a := &App{}
	win := a.MainWindow()
	child := pane.NewChatPane("child-pane-1", pane.ModeChild)
	_ = win.EnsurePane(child)
	_ = a.PlanCardStateFor(child)
	if a.Composer.panePlans["child-pane-1"] == nil {
		t.Fatal("PlanCardStateFor 应登记窗格卡片状态")
	}
	win.DisposePane("child-pane-1")
	if a.Composer.panePlans["child-pane-1"] != nil {
		t.Fatal("DisposePane 必须回收已销毁窗格在 App 上的卡片状态条目")
	}
}
