// controller.go 承载原生交互网页预览面板的挂载级零锁控制器：管理快照同步、140ms 拖宽防抖、
// 失焦与隐藏暂停恢复、手势输入观察及直连宿主动作派发（零 RPC、零互斥锁）。
package webpreview

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/tweakbar"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/ui/tokens/theme"
)

const resizeDebounce = 140 * time.Millisecond

type widthRenderState struct {
	effectiveW float32
	debouncing bool
}

type panelController struct {
	app      *state.App
	host     *Host
	ref      statewf.PanelTabRef
	tab      *TabState
	ctx      *ui.Context
	r        ui.Reader[theme.Palette]
	panelKey string

	disposed          bool
	viewportGen       uint64
	pausedByBlur      bool
	busyAction        string
	lastErr           string
	lastErrNoMsg      bool
	autoActivateTried string

	snapshots []Snapshot
	tweaks    *tweakbar.Store

	committedW       float32
	pendingW         float32
	widthDebouncing  bool
	widthTimerCancel func()

	revSig          *ui.Signal[uint64]
	widthSig        *ui.Signal[widthRenderState]
	snapMenuOpenSig *ui.Signal[bool]
}

func newPanelController(a *state.App, h *Host, ref statewf.PanelTabRef, panelKey string) *panelController {
	c := ui.Current()
	host := h.orEmpty()
	tab := host.ensureTab(ref)
	initW := peekContextWidth(c)

	pc := &panelController{
		app:             a,
		host:            host,
		ref:             ref,
		tab:             tab,
		ctx:             c,
		r:               theme.Reader(),
		panelKey:        panelKey,
		committedW:      initW,
		pendingW:        initW,
		revSig:          ui.NewSignal[uint64](0),
		widthSig:        ui.NewSignal(widthRenderState{effectiveW: initW}),
		snapMenuOpenSig: ui.NewSignal(false),
	}
	pc.tweaks = tweakbar.NewStore(tweakbar.Config{
		Ctx:         c,
		SessionID:   pc.sessionID,
		ApplyTweaks: host.ApplyTweaks,
		ResetTweaks: host.ResetTweaks,
		SendTweaks:  host.SendTweaks,
		OnError: func(msg string) {
			pc.setError(msg)
			pc.bump()
		},
		OnClearError:  pc.clearErrorIfSet,
		OnNotifyToast: host.notifyToast,
	})
	pc.refreshFromHost(false)
	return pc
}

func (pc *panelController) clearErrorIfSet() {
	if pc.lastErr != "" || pc.lastErrNoMsg {
		pc.clearError()
		pc.bump()
	}
}

func (pc *panelController) bindLifecycle(shownReader ui.Reader[bool], widthReader ui.Reader[float32]) {
	var unsubLocal func()
	if pc.host.WatchLocal != nil && pc.ctx != nil {
		unsubLocal = pc.host.WatchLocal(pc.ctx, func() {
			if pc.disposed {
				return
			}
			pc.refreshFromHost(true)
		})
	}

	ui.OnCleanup(func() {
		pc.tweaks.FlushPending()
		pc.disposed = true
		pc.cancelWidthTimer()
		pc.tweaks.Dispose()
		if unsubLocal != nil {
			unsubLocal()
		}
	})

	readW := func() float32 {
		if widthReader != nil {
			return widthReader.Get()
		}
		if pc.ctx != nil {
			return pc.ctx.Size().Get().Width
		}
		return 0
	}
	firstWidth := true
	ui.Watch(readW, func(nextW, _ float32) {
		// 因为 ui.Watch 挂载期会同步触发首帧初值，所以跳过首帧避免冗余防抖计时。
		if firstWidth {
			firstWidth = false
			return
		}
		if pc.disposed {
			return
		}
		pc.onWidthChanged(nextW)
	})

	firstVis := true
	ui.Watch(func() [2]bool {
		return [2]bool{pc.readVisible(shownReader), pc.readFocused()}
	}, func(cur, prev [2]bool) {
		if firstVis {
			firstVis = false
			return
		}
		if pc.disposed || cur == prev {
			return
		}
		pc.onVisibilityFocusChanged(cur[0], cur[1], readW)
	})

	// 因为构建期内直接写 Signal 会触发 OwnedWrites，所以首屏同步通过 c.Post 延后执行。
	if pc.ctx != nil {
		pc.ctx.Post(func() {
			if pc.disposed {
				return
			}
			vis := ui.Untrack(func() bool { return pc.readVisible(shownReader) })
			foc := ui.Untrack(pc.readFocused)
			pc.syncMount(vis, vis && foc, ui.Untrack(readW))
			pc.refreshFromHost(true)
			pc.maybeAutoActivate(vis, foc)
		})
	}
}

func (pc *panelController) sessionID() string {
	if sid := strings.TrimSpace(pc.tab.Owner.SessionID); sid != "" {
		return sid
	}
	if sid := strings.TrimSpace(pc.ref.Owner.SessionID); sid != "" {
		return sid
	}
	if pc.app != nil {
		return strings.TrimSpace(pc.app.PanelSessionID())
	}
	return ""
}

func (pc *panelController) bump() {
	if !pc.disposed {
		pc.revSig.Set(pc.revSig.Peek() + 1)
	}
}

func (pc *panelController) readVisible(shownReader ui.Reader[bool]) bool {
	vis := pc.tab.Visible
	if shownReader != nil {
		vis = shownReader.Get()
	}
	if pc.ctx != nil && pc.ctx.WindowHidden().Get() {
		vis = false
	}
	return vis
}

func (pc *panelController) readFocused() bool {
	winActive := true
	if pc.ctx != nil {
		winActive = pc.ctx.WindowActive().Get()
	}
	if pc.host.Focused != nil {
		return pc.host.Focused()
	}
	return winActive
}

func (pc *panelController) hasViewport() bool {
	if pc.host.BuildViewport == nil {
		return false
	}
	if pc.host.WebViewAvailable != nil && !pc.host.WebViewAvailable() {
		return false
	}
	return true
}

func (pc *panelController) refreshFromHost(emit bool) {
	sid := pc.sessionID()
	if pc.host.ListSnapshots != nil {
		pc.snapshots = pc.host.ListSnapshots(sid)
	}
	hostActive := ""
	if pc.host.ActiveSnapshotID != nil {
		hostActive = strings.TrimSpace(pc.host.ActiveSnapshotID(sid))
	}
	if hostActive != "" && hostActive != pc.tab.ReturnedSnapshotID {
		pc.tab.ActiveSnapshotID = hostActive
		pc.tab.ReturnedToChat = false
		pc.tab.ReturnedSnapshotID = ""
	}
	if active := pc.activeSnapshot(); active != nil {
		if active.ID != pc.tab.ActiveSnapshotID {
			pc.tab.ActiveSnapshotID = active.ID
		}
		if t := strings.TrimSpace(active.Title); t != "" {
			pc.tab.Title = t
		}
		if active.InPanel && active.ID == pc.tab.ReturnedSnapshotID {
			pc.tab.ReturnedToChat = false
			pc.tab.ReturnedSnapshotID = ""
		}
		pc.tweaks.Sync(tweakbar.Snapshot{
			ID:     active.ID,
			Schema: active.Tweak,
			Values: active.TweakValues,
			Dirty:  active.TweakDirty,
		})
	}
	if emit {
		pc.bump()
		if pc.app != nil {
			pc.app.PanelSignals().BumpTabMeta()
		}
	}
}

func (pc *panelController) activeSnapshot() *Snapshot {
	if pc.tab.ReturnedToChat || len(pc.snapshots) == 0 {
		return nil
	}
	if want := strings.TrimSpace(pc.tab.ActiveSnapshotID); want != "" {
		if idx := slices.IndexFunc(pc.snapshots, func(s Snapshot) bool { return s.ID == want }); idx >= 0 {
			return &pc.snapshots[idx]
		}
	}
	for i := len(pc.snapshots) - 1; i >= 0; i-- {
		if pc.snapshots[i].InPanel {
			return &pc.snapshots[i]
		}
	}
	for i := len(pc.snapshots) - 1; i >= 0; i-- {
		if pc.snapshots[i].Published {
			return &pc.snapshots[i]
		}
	}
	return &pc.snapshots[len(pc.snapshots)-1]
}

func (pc *panelController) currentSnapID() string {
	if snap := pc.activeSnapshot(); snap != nil {
		return snap.ID
	}
	return ""
}

func (pc *panelController) syncMount(vis, foc bool, width float32) {
	if pc.disposed || pc.host.SyncMount == nil {
		return
	}
	h := 0
	if pc.ctx != nil {
		h = max(0, int(ui.Untrack(func() float32 { return pc.ctx.Size().Get().Height })))
	}
	reloadNeeded, err := pc.host.SyncMount(MountInfo{
		TabID:      pc.tab.ID,
		SessionID:  pc.sessionID(),
		SnapshotID: pc.currentSnapID(),
		WindowID:   pc.tab.Owner.WindowID,
		Popout:     isPopoutWindow(pc.tab.Owner.WindowID),
		Visible:    vis,
		Focused:    foc,
		Width:      max(0, int(width)),
		Height:     h,
	})
	if err != nil {
		pc.setError(err.Error())
		pc.bump()
		return
	}
	if reloadNeeded {
		pc.viewportGen++
		pc.refreshFromHost(true)
	}
}

func (pc *panelController) maybeAutoActivate(vis, foc bool) {
	if pc.disposed || !vis || !foc || !pc.hasViewport() || pc.host.HasLiveHandle == nil || pc.host.ActivateInPanel == nil {
		return
	}
	snap := pc.activeSnapshot()
	if snap == nil || strings.TrimSpace(snap.ID) == "" {
		return
	}
	if pc.host.HasLiveHandle(snap.ID) {
		pc.autoActivateTried = ""
		return
	}
	if pc.autoActivateTried == snap.ID {
		return
	}
	pc.autoActivateTried = snap.ID
	if err := pc.host.ActivateInPanel(pc.sessionID(), snap.ID); err != nil {
		pc.setError(err.Error())
		pc.bump()
		return
	}
	pc.clearError()
	pc.viewportGen++
	pc.refreshFromHost(true)
}

func (pc *panelController) cancelWidthTimer() {
	if pc.widthTimerCancel != nil {
		pc.widthTimerCancel()
		pc.widthTimerCancel = nil
	}
}

func (pc *panelController) commitWidthImmediate(w float32) {
	pc.cancelWidthTimer()
	if w > 0 {
		pc.committedW = w
		pc.pendingW = w
	}
	pc.widthDebouncing = false
	pc.widthSig.Set(widthRenderState{effectiveW: pc.committedW, debouncing: false})
}

func (pc *panelController) isLiveNow() bool {
	return pc.activeSnapshot() != nil && pc.hasViewport() && pc.tab.Visible && !pc.pausedByBlur
}

func (pc *panelController) onWidthChanged(nextW float32) {
	if nextW <= 0 {
		return
	}
	if !pc.isLiveNow() || pc.committedW <= 0 || math.Abs(float64(nextW-pc.committedW)) < 1.0 {
		pc.commitWidthImmediate(nextW)
		return
	}
	pc.pendingW = nextW
	pc.widthDebouncing = true
	pc.widthSig.Set(widthRenderState{effectiveW: pc.committedW, debouncing: true})
	pc.cancelWidthTimer()
	if pc.ctx == nil {
		pc.commitWidthImmediate(nextW)
		return
	}
	pc.widthTimerCancel = pc.ctx.After(resizeDebounce, func() {
		if pc.disposed {
			return
		}
		pc.widthTimerCancel = nil
		pc.committedW = pc.pendingW
		pc.widthDebouncing = false
		pc.widthSig.Set(widthRenderState{effectiveW: pc.committedW, debouncing: false})
		pc.syncMount(pc.tab.Visible, pc.tab.Visible && !pc.pausedByBlur, pc.committedW)
	})
}

func (pc *panelController) onVisibilityFocusChanged(vis, foc bool, readW func() float32) {
	pc.tab.Visible = vis
	w := ui.Untrack(readW)
	pc.syncMount(vis, vis && foc, w)
	if !vis || !foc {
		pc.commitWidthImmediate(w)
		if pc.activeSnapshot() != nil {
			pc.pausedByBlur = true
		}
		pc.bump()
		return
	}
	wasPaused := pc.pausedByBlur
	pc.pausedByBlur = false
	pc.autoActivateTried = ""
	if wasPaused {
		pc.viewportGen++
		pc.refreshFromHost(true)
	}
	pc.maybeAutoActivate(vis, foc)
	pc.bump()
}

func (pc *panelController) selectSnapshot(snapID string) {
	id := strings.TrimSpace(snapID)
	pc.snapMenuOpenSig.Set(false)
	if id == "" || id == pc.tab.ActiveSnapshotID {
		return
	}
	pc.tweaks.FlushPending()
	if pc.host.SelectSnapshot != nil {
		if err := pc.host.SelectSnapshot(pc.sessionID(), id); err != nil {
			pc.setError(err.Error())
			pc.bump()
			return
		}
	}
	pc.tab.ActiveSnapshotID = id
	pc.tab.ReturnedToChat = false
	pc.tab.ReturnedSnapshotID = ""
	pc.autoActivateTried = ""
	pc.viewportGen++
	pc.clearError()
	pc.host.notifyPersist(pc.tab.ID)
	pc.refreshFromHost(true)
}

func (pc *panelController) reloadActive() {
	snapID := pc.currentSnapID()
	if snapID == "" || pc.busyAction == "reload" {
		return
	}
	pc.busyAction = "reload"
	pc.bump()
	var err error
	if pc.host.Reload != nil {
		err = pc.host.Reload(pc.sessionID(), snapID)
	}
	pc.busyAction = ""
	if err != nil {
		pc.setError(err.Error())
		pc.bump()
		return
	}
	pc.clearError()
	pc.viewportGen++
	pc.refreshFromHost(true)
}

func (pc *panelController) copyFullPage() {
	snapID := pc.currentSnapID()
	if snapID == "" || pc.busyAction == "copy" || pc.host.CopyFullPage == nil {
		return
	}
	pc.busyAction = "copy"
	pc.bump()
	err := pc.host.CopyFullPage(pc.sessionID(), snapID)
	pc.busyAction = ""
	if err != nil {
		pc.setError(err.Error())
		pc.bump()
		return
	}
	pc.clearError()
	pc.bump()
}

func (pc *panelController) returnToChat() {
	snapID := pc.currentSnapID()
	if snapID == "" || pc.busyAction == "return" {
		return
	}
	pc.tweaks.FlushPending()
	pc.busyAction = "return"
	pc.bump()
	if pc.host.ReturnToChat != nil {
		if err := pc.host.ReturnToChat(pc.sessionID(), snapID); err != nil {
			pc.busyAction = ""
			pc.setError(err.Error())
			pc.bump()
			return
		}
	}
	pc.busyAction = ""
	pc.clearError()
	pc.tab.ReturnedToChat = true
	pc.tab.ReturnedSnapshotID = snapID
	pc.commitWidthImmediate(peekContextWidth(pc.ctx))
	pc.host.notifyPersist(pc.tab.ID)
	pc.refreshFromHost(true)
}

func (pc *panelController) closeActive() {
	snapID := pc.currentSnapID()
	if snapID == "" || pc.busyAction == "close" {
		return
	}
	pc.busyAction = "close"
	pc.bump()
	if pc.host.CloseSnapshot != nil {
		if err := pc.host.CloseSnapshot(pc.sessionID(), snapID); err != nil {
			pc.busyAction = ""
			pc.setError(err.Error())
			pc.bump()
			return
		}
	}
	pc.busyAction = ""
	pc.clearError()
	pc.tab.ReturnedToChat = true
	pc.tab.ReturnedSnapshotID = snapID
	pc.host.notifyPersist(pc.tab.ID)
	pc.refreshFromHost(true)
}

func (pc *panelController) toggleTweaks() {
	if pc.currentSnapID() == "" {
		return
	}
	pc.tab.TweakOpen = !pc.tab.TweakOpen
	pc.host.notifyPersist(pc.tab.ID)
	pc.bump()
}

func (pc *panelController) recoverFromError() {
	pc.clearError()
	pc.bump()
	pc.refreshFromHost(true)
	if pc.currentSnapID() != "" && pc.isLiveNow() {
		pc.reloadActive()
	}
}

func (pc *panelController) clearError() {
	pc.lastErr = ""
	pc.lastErrNoMsg = false
}

func (pc *panelController) setError(msg string) {
	trimmed := strings.TrimSpace(msg)
	if trimmed != "" {
		pc.lastErr = trimmed
		pc.lastErrNoMsg = false
		return
	}
	pc.lastErr = ""
	pc.lastErrNoMsg = true
}

func (pc *panelController) observeLiveGesture(snapID string) func(ui.InputEvent) {
	return func(ev ui.InputEvent) {
		if pc.host.MarkGesture != nil && isRealGestureEvent(ev) {
			pc.host.MarkGesture(snapID)
		}
	}
}

func isRealGestureEvent(ev ui.InputEvent) bool {
	switch ev.Kind {
	case ui.InputPointerDown, ui.InputKeyDown:
		return true
	case ui.InputPointerUp:
		return !ev.Canceled
	default:
		return false
	}
}

func peekContextWidth(c *ui.Context) float32 {
	if c == nil {
		return 0
	}
	return ui.Untrack(func() float32 { return c.Size().Get().Width })
}
