// controller.go 管理一个网页内容侧栏标签：跟随宿主的网页列表、可见时自动打开、看不见时让出视口、140ms 拖宽防抖。
package webpreview

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/webpage"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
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
	panelKey string
	shown    ui.Reader[bool]
	width    ui.Reader[float32]

	disposed        bool
	viewportGen     uint64
	seenActivateSeq uint64
	busy            bool
	opening         bool   // 正在打开网页（区别于原地重新加载）
	tried           string // 已经自动打开过的网页；打不开时等用户重试，不反复尝试
	failure         func() string
	snapshots       []Snapshot

	committedW       float32
	pendingW         float32
	widthTimerCancel func()

	revSig   *ui.Signal[uint64]
	widthSig *ui.Signal[widthRenderState]
}

func newPanelController(a *state.App, h *Host, ref statewf.PanelTabRef, panelKey string, opt PaneOptions) *panelController {
	host := h.orEmpty()
	tab := host.ensureTab(ref)
	pc := &panelController{
		app: a, host: host, ref: ref, tab: tab, seenActivateSeq: tab.ActivateSeq, ctx: ui.Current(), panelKey: panelKey, shown: opt.Shown, width: opt.Width,
		revSig: ui.NewSignal[uint64](0),
	}
	pc.committedW = ui.Untrack(pc.readWidth)
	pc.pendingW = pc.committedW
	pc.widthSig = ui.NewSignal(widthRenderState{effectiveW: pc.committedW})
	pc.pullSnapshots()
	return pc
}

func (pc *panelController) bindLifecycle() {
	var unsubLocal func()
	if pc.host.WatchLocal != nil {
		unsubLocal = pc.host.WatchLocal(pc.ctx, func() {
			if !pc.disposed {
				pc.refresh()
			}
		})
	}
	if pc.host.WatchTheme != nil {
		pc.host.WatchTheme()
	}
	ui.OnCleanup(func() {
		pc.disposed = true
		pc.cancelWidthTimer()
		if unsubLocal != nil {
			unsubLocal()
		}
	})

	firstWidth := true
	ui.Watch(pc.readWidth, func(nextW, _ float32) {
		if firstWidth {
			firstWidth = false
			return
		}
		if !pc.disposed {
			pc.onWidthChanged(nextW)
		}
	})

	// 只看标签是否可见；切走窗口不收起网页，回来时操作进度还在。
	firstVis := true
	ui.Watch(pc.readVisible, func(vis, _ bool) {
		if firstVis {
			firstVis = false
			return
		}
		if pc.disposed {
			return
		}
		pc.commitWidth(ui.Untrack(pc.readWidth))
		if vis {
			pc.tried = ""
			pc.openInPlace()
		}
		pc.bump()
	})

	// 构建期内直接写 Signal 会触发 OwnedWrites，首屏同步经 Post 延后执行。
	pc.ctx.Post(func() {
		if pc.disposed {
			return
		}
		if pc.host.SyncMount != nil {
			win := pc.tab.Owner.WindowID
			pc.host.SyncMount(MountInfo{TabID: pc.tab.ID, WindowID: win, Popout: statewf.IsPopoutWindow(win)})
		}
		pc.refresh()
	})
}

func (pc *panelController) sessionID() string {
	fallback := strings.TrimSpace(pc.ref.Owner.SessionID)
	if fallback == "" && pc.app != nil {
		fallback = pc.app.PanelSessionID()
	}
	return pc.tab.Owner.ResolveSessionID(fallback)
}

func (pc *panelController) bump() {
	if !pc.disposed {
		pc.revSig.Set(pc.revSig.Peek() + 1)
	}
}

func (pc *panelController) readVisible() bool {
	vis := pc.tab.Visible
	if pc.shown != nil {
		vis = pc.shown.Get()
	}
	return vis && !pc.ctx.WindowHidden().Get()
}

func (pc *panelController) readWidth() float32 {
	if pc.width != nil {
		return pc.width.Get()
	}
	return pc.ctx.Size().Get().Width
}

func (pc *panelController) hasViewport() bool {
	return pc.host.BuildViewport != nil && (pc.host.WebViewAvailable == nil || pc.host.WebViewAvailable())
}

// isOpen 报告网页是否已在侧栏里开好；正在打开时先留着上次的画面，开好后一次换上，不来回闪。
func (pc *panelController) isOpen(snap *Snapshot) bool {
	return snap.InPanel && !pc.opening && pc.hasViewport() && (pc.host.HasLiveHandle == nil || pc.host.HasLiveHandle(snap.ID))
}

func (pc *panelController) pullSnapshots() {
	if pc.host.ListSnapshots != nil {
		pc.snapshots = pc.host.ListSnapshots(pc.sessionID())
	}
	if active := pc.activeSnapshot(); active != nil {
		pc.tab.ActiveSnapshotID = active.ID
		if t := strings.TrimSpace(active.Title); t != "" {
			pc.tab.Title = t
		}
	}
}

func (pc *panelController) refresh() {
	prevID, prevTitle := pc.tab.ActiveSnapshotID, pc.tab.Title
	// 显式 OpenSnapshot 即使指向同一 snapshotID 也递增 ActivateSeq，重置 tried 以便重新拉起。
	if pc.tab.ActivateSeq != pc.seenActivateSeq {
		pc.seenActivateSeq = pc.tab.ActivateSeq
		pc.tried = ""
		pc.failure = nil
	}
	pc.pullSnapshots()
	pc.bump()
	if pc.app != nil && (pc.tab.ActiveSnapshotID != prevID || pc.tab.Title != prevTitle) {
		pc.app.PanelSignals().BumpTabMeta()
	}
	pc.openInPlace()
}

// activeSnapshot 返回标签要显示的网页：先看标签自己记住的，再看已经在侧栏里的，最后取最近展示的一个。
func (pc *panelController) activeSnapshot() *Snapshot {
	want := pc.tab.ActiveSnapshotID
	for _, match := range []func(Snapshot) bool{
		func(s Snapshot) bool { return want != "" && s.ID == want },
		func(s Snapshot) bool { return s.InPanel },
		func(s Snapshot) bool { return s.Published },
	} {
		for i := len(pc.snapshots) - 1; i >= 0; i-- {
			if match(pc.snapshots[i]) {
				return &pc.snapshots[i]
			}
		}
	}
	return nil
}

// openInPlace 让侧栏里的网页直接可用，不需要用户先点一下；它不授予页面任何手势权限。
func (pc *panelController) openInPlace() {
	snap := pc.activeSnapshot()
	if snap == nil || pc.busy || pc.tried == snap.ID || pc.host.Activate == nil || !pc.hasViewport() || !ui.Untrack(pc.readVisible) {
		return
	}
	if pc.isOpen(snap) {
		return
	}
	pc.tried, pc.opening = snap.ID, true
	pc.run(pc.host.Activate, snap.ID)
}

func (pc *panelController) run(act PageAction, snapID string) {
	pc.busy = true
	pc.bump()
	act(pc.sessionID(), snapID, func(err error) {
		if pc.disposed {
			return
		}
		if pc.opening && err == nil {
			pc.viewportGen++
		}
		pc.busy, pc.opening, pc.failure = false, false, nil
		if err != nil {
			pc.failure = locales.PreviewWebUnavailable
		}
		pc.pullSnapshots()
		pc.bump()
	})
}

func (pc *panelController) retry() {
	pc.failure, pc.tried = nil, ""
	pc.bump()
	if snap := pc.activeSnapshot(); snap != nil && !pc.busy && pc.host.Reload != nil && pc.host.HasLiveHandle != nil && pc.host.HasLiveHandle(snap.ID) {
		pc.run(pc.host.Reload, snap.ID)
		return
	}
	pc.openInPlace()
}

func (pc *panelController) cancelWidthTimer() {
	if pc.widthTimerCancel != nil {
		pc.widthTimerCancel()
		pc.widthTimerCancel = nil
	}
}

func (pc *panelController) commitWidth(w float32) {
	pc.cancelWidthTimer()
	if w > 0 {
		pc.committedW, pc.pendingW = w, w
	}
	pc.widthSig.Set(widthRenderState{effectiveW: pc.committedW})
}

// onWidthChanged 拖宽时先停在旧宽度，停手后再让网页重排一次；没有打开的网页时直接贴合。
func (pc *panelController) onWidthChanged(nextW float32) {
	if nextW <= 0 {
		return
	}
	if pc.activeSnapshot() == nil || !pc.hasViewport() || !ui.Untrack(pc.readVisible) || pc.committedW <= 0 || math.Abs(float64(nextW-pc.committedW)) < 1 {
		pc.commitWidth(nextW)
		return
	}
	pc.pendingW = nextW
	pc.widthSig.Set(widthRenderState{effectiveW: pc.committedW, debouncing: true})
	pc.cancelWidthTimer()
	pc.widthTimerCancel = pc.ctx.After(resizeDebounce, func() {
		if !pc.disposed {
			pc.commitWidth(pc.pendingW)
		}
	})
}

func (pc *panelController) observeLiveGesture(snapID string) func(ui.InputEvent) {
	return func(ev ui.InputEvent) {
		if pc.host.MarkGesture != nil && webpage.IsRealGestureEvent(ev) {
			pc.host.MarkGesture(snapID)
		}
	}
}
