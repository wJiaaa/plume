// controller.go 管理单张已发布交互网页工具卡的主线程零锁控制器：处理激活/停用、
// 移入/聚焦面板与回到对话流、140ms 拖宽防抖、失焦与隐藏自动暂停恢复及真手势上报。
package webcards

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/tweakbar"
	"plume/internal/ui/tokens/theme"
)

const resizeDebounce = 140 * time.Millisecond

type widthRenderState struct {
	effectiveW float32
	debouncing bool
}

type cardController struct {
	spec    CardSpec
	host    Host
	ctx     *ui.Context
	r       ui.Reader[theme.Palette]
	cardKey string
	snapID  string

	disposed     bool
	viewportGen  uint64
	activeInChat bool
	pausedByBlur bool
	tweakOpen    bool
	busyAction   string
	lastErr      string
	lastErrNoMsg bool

	snap   Snapshot
	tweaks *tweakbar.Store

	committedW       float32
	pendingW         float32
	widthDebouncing  bool
	widthTimerCancel func()

	revSig   *ui.Signal[uint64]
	widthSig *ui.Signal[widthRenderState]
}

func newCardController(spec CardSpec, host Host, cardKey string, seed Snapshot) *cardController {
	c := ui.Current()
	initW := readWidthUntracked(spec.Width, c)
	cc := &cardController{
		spec:       spec,
		host:       host,
		ctx:        c,
		r:          theme.Reader(),
		cardKey:    cardKey,
		snapID:     seed.ID,
		snap:       seed,
		committedW: initW,
		pendingW:   initW,
		revSig:     ui.NewSignal[uint64](0),
		widthSig:   ui.NewSignal(widthRenderState{effectiveW: initW}),
	}
	cc.tweaks = tweakbar.NewStore(tweakbar.Config{
		Ctx:         c,
		SessionID:   func() string { return spec.SessionID },
		ApplyTweaks: host.ApplyTweaks,
		ResetTweaks: host.ResetTweaks,
		SendTweaks:  host.SendTweaks,
		OnError: func(msg string) {
			cc.setError(msg)
			cc.bump()
		},
		OnClearError:  cc.clearErrorIfSet,
		OnNotifyToast: cc.notifyToast,
	})
	cc.refreshFromHost(false)
	return cc
}

func (cc *cardController) clearErrorIfSet() {
	if cc.lastErr != "" || cc.lastErrNoMsg {
		cc.clearError()
		cc.bump()
	}
}

func (cc *cardController) bindLifecycle() {
	var unsubLocal func()
	if cc.host.WatchLocal != nil && cc.ctx != nil {
		unsubLocal = cc.host.WatchLocal(cc.ctx, func() {
			if !cc.disposed {
				cc.refreshFromHost(true)
			}
		})
	}

	ui.OnCleanup(func() {
		cc.tweaks.FlushPending()
		cc.disposed = true
		cc.cancelWidthTimer()
		cc.tweaks.Dispose()
		if unsubLocal != nil {
			unsubLocal()
		}
	})

	firstWidth := true
	ui.Watch(cc.readWidth, func(nextW, _ float32) {
		if firstWidth {
			firstWidth = false
			return
		}
		if !cc.disposed {
			cc.onWidthChanged(nextW)
		}
	})

	firstVis := true
	ui.Watch(func() [2]bool {
		return [2]bool{cc.readVisible(), cc.readFocused()}
	}, func(cur, prev [2]bool) {
		if firstVis {
			firstVis = false
			return
		}
		if !cc.disposed && cur != prev {
			cc.onVisibilityFocusChanged(cur[0], cur[1])
		}
	})

	if cc.ctx != nil {
		cc.ctx.Post(func() {
			if cc.disposed {
				return
			}
			vis := ui.Untrack(cc.readVisible)
			foc := ui.Untrack(cc.readFocused)
			cc.syncMount(vis, vis && foc)
			cc.refreshFromHost(true)
		})
	}
}

func (cc *cardController) bump() {
	if !cc.disposed {
		cc.revSig.Set(cc.revSig.Peek() + 1)
	}
}

func (cc *cardController) readWidth() float32 {
	if cc.spec.Width != nil {
		return cc.spec.Width.Get()
	}
	if cc.ctx != nil {
		return cc.ctx.Size().Get().Width
	}
	return 0
}

func readWidthUntracked(r ui.Reader[float32], c *ui.Context) float32 {
	if r != nil {
		return ui.Untrack(r.Get)
	}
	if c != nil {
		return ui.Untrack(func() float32 { return c.Size().Get().Width })
	}
	return 0
}

func (cc *cardController) peekWidth() float32 {
	return readWidthUntracked(cc.spec.Width, cc.ctx)
}

func (cc *cardController) peekHeight() float32 {
	if cc.spec.Height != nil {
		return ui.Untrack(cc.spec.Height.Get)
	}
	if cc.ctx != nil {
		return ui.Untrack(func() float32 { return cc.ctx.Size().Get().Height })
	}
	return 0
}

func (cc *cardController) readVisible() bool {
	vis := true
	if cc.spec.Shown != nil {
		vis = cc.spec.Shown.Get()
	}
	if cc.ctx != nil && cc.ctx.WindowHidden().Get() {
		vis = false
	}
	return vis
}

func (cc *cardController) readFocused() bool {
	winActive := true
	if cc.ctx != nil {
		winActive = cc.ctx.WindowActive().Get()
	}
	if cc.host.Focused != nil {
		return cc.host.Focused()
	}
	return winActive
}

func (cc *cardController) hasViewport() bool {
	if cc.host.BuildViewport == nil {
		return false
	}
	if cc.host.WebViewAvailable != nil && !cc.host.WebViewAvailable() {
		return false
	}
	return true
}

func (cc *cardController) isViewportActiveNow() bool {
	if !cc.activeInChat || cc.snap.InPanel || !cc.hasViewport() {
		return false
	}
	return ui.Untrack(cc.readVisible) && ui.Untrack(cc.readFocused)
}

func (cc *cardController) refreshFromHost(emit bool) {
	prevMoved := cc.snap.InPanel
	if cc.host.GetSnapshot != nil {
		if latest, ok := cc.host.GetSnapshot(cc.spec.SessionID, cc.snapID); ok {
			if strings.TrimSpace(latest.Title) == "" {
				latest.Title = cc.snap.Title
			}
			if latest.Height <= 0 {
				latest.Height = cc.snap.Height
			}
			cc.snap = latest
		}
	}
	if cc.snap.InPanel || prevMoved != cc.snap.InPanel {
		// 移入面板或从面板返回对话流时立即贴合当前容器列宽，避免残留防抖旧宽。
		cc.activeInChat = false
		cc.pausedByBlur = false
		cc.commitWidthImmediate(cc.peekWidth())
	}
	cc.tweaks.Sync(tweakbar.Snapshot{
		ID:     cc.snap.ID,
		Schema: cc.snap.Tweak,
		Values: cc.snap.TweakValues,
		Dirty:  cc.snap.TweakDirty,
	})
	if emit {
		cc.bump()
	}
}

func (cc *cardController) syncMount(vis, foc bool) {
	if cc.disposed || cc.host.SyncMount == nil {
		return
	}
	reloadNeeded, err := cc.host.SyncMount(MountInfo{
		SurfaceKey: cc.cardKey,
		SessionID:  cc.spec.SessionID,
		SnapshotID: cc.snapID,
		WindowID:   strings.TrimSpace(cc.spec.WindowID),
		Popout:     cc.spec.Popout,
		Visible:    vis,
		Focused:    foc,
		Width:      max(0, int(cc.peekWidth())),
		Height:     max(0, int(cc.peekHeight())),
	})
	if err != nil {
		cc.setError(err.Error())
		cc.bump()
		return
	}
	if reloadNeeded {
		cc.viewportGen++
		cc.refreshFromHost(true)
	}
}

func (cc *cardController) cancelWidthTimer() {
	if cc.widthTimerCancel != nil {
		cc.widthTimerCancel()
		cc.widthTimerCancel = nil
	}
}

func (cc *cardController) commitWidthImmediate(w float32) {
	cc.cancelWidthTimer()
	if w > 0 {
		cc.committedW = w
		cc.pendingW = w
	}
	cc.widthDebouncing = false
	next := widthRenderState{effectiveW: cc.committedW, debouncing: false}
	if cc.widthSig.Peek() != next {
		cc.widthSig.Set(next)
	}
}

func (cc *cardController) onWidthChanged(nextW float32) {
	if nextW <= 0 {
		return
	}
	if !cc.isViewportActiveNow() || cc.committedW <= 0 || math.Abs(float64(nextW-cc.committedW)) < 1.0 {
		cc.commitWidthImmediate(nextW)
		return
	}
	cc.pendingW = nextW
	cc.widthDebouncing = true
	cc.widthSig.Set(widthRenderState{effectiveW: cc.committedW, debouncing: true})
	cc.cancelWidthTimer()
	if cc.ctx == nil {
		cc.commitWidthImmediate(nextW)
		return
	}
	cc.widthTimerCancel = cc.ctx.After(resizeDebounce, func() {
		if cc.disposed {
			return
		}
		cc.widthTimerCancel = nil
		cc.committedW = cc.pendingW
		cc.widthDebouncing = false
		cc.widthSig.Set(widthRenderState{effectiveW: cc.committedW, debouncing: false})
		vis := ui.Untrack(cc.readVisible)
		foc := ui.Untrack(cc.readFocused)
		cc.syncMount(vis, vis && foc)
	})
}

func (cc *cardController) onVisibilityFocusChanged(vis, foc bool) {
	cc.syncMount(vis, vis && foc)
	if !vis || !foc {
		cc.commitWidthImmediate(cc.peekWidth())
		if cc.activeInChat && !cc.snap.InPanel {
			cc.pausedByBlur = true
			if cc.host.DeactivateInChat != nil {
				if err := cc.host.DeactivateInChat(cc.spec.SessionID, cc.snapID); err != nil {
					cc.setError(err.Error())
				}
			}
		}
		cc.bump()
		return
	}
	if cc.pausedByBlur && cc.activeInChat && !cc.snap.InPanel {
		cc.pausedByBlur = false
		if cc.host.ActivateInChat != nil {
			if err := cc.host.ActivateInChat(cc.spec.SessionID, cc.snapID); err != nil {
				cc.activeInChat = false
				cc.setError(err.Error())
				cc.bump()
				return
			}
		}
		cc.viewportGen++
		cc.clearError()
	}
	cc.bump()
}

func (cc *cardController) activateInChat() {
	if cc.disposed || cc.busyAction == "activate" || !cc.hasViewport() {
		return
	}
	cc.busyAction = "activate"
	cc.bump()
	if cc.host.ActivateInChat != nil {
		if err := cc.host.ActivateInChat(cc.spec.SessionID, cc.snapID); err != nil {
			cc.busyAction = ""
			cc.setError(err.Error())
			cc.bump()
			return
		}
	}
	cc.busyAction = ""
	cc.clearError()
	cc.activeInChat = true
	cc.pausedByBlur = false
	cc.snap.InPanel = false
	cc.bump()
}

func (cc *cardController) moveToPanel() {
	if cc.disposed || cc.busyAction == "move_to_panel" {
		return
	}
	cc.tweaks.FlushPending()
	cc.busyAction = "move_to_panel"
	cc.bump()
	if cc.host.MoveToPanel != nil {
		if err := cc.host.MoveToPanel(cc.spec.SessionID, cc.snapID); err != nil {
			cc.busyAction = ""
			cc.setError(err.Error())
			cc.bump()
			return
		}
	}
	cc.busyAction = ""
	cc.clearError()
	cc.activeInChat = false
	cc.pausedByBlur = false
	cc.snap.InPanel = true
	cc.commitWidthImmediate(cc.peekWidth())
	cc.bump()
}

func (cc *cardController) focusPanel() {
	if cc.disposed || cc.busyAction == "focus_panel" {
		return
	}
	if cc.host.FocusPanel == nil {
		cc.moveToPanel()
		return
	}
	cc.busyAction = "focus_panel"
	cc.bump()
	err := cc.host.FocusPanel(cc.spec.SessionID, cc.snapID)
	cc.busyAction = ""
	if err != nil {
		cc.setError(err.Error())
		cc.bump()
		return
	}
	cc.clearError()
	cc.bump()
}

func (cc *cardController) returnToChat() {
	if cc.disposed || cc.busyAction == "return" {
		return
	}
	cc.busyAction = "return"
	cc.bump()
	if cc.host.ReturnToChat != nil {
		if err := cc.host.ReturnToChat(cc.spec.SessionID, cc.snapID); err != nil {
			cc.busyAction = ""
			cc.setError(err.Error())
			cc.bump()
			return
		}
	}
	cc.busyAction = ""
	cc.clearError()
	cc.snap.InPanel = false
	cc.activeInChat = false
	cc.pausedByBlur = false
	cc.commitWidthImmediate(cc.peekWidth())
	cc.bump()
}

func (cc *cardController) copyFullPage() {
	if cc.disposed || cc.busyAction == "copy" || cc.host.CopyFullPage == nil {
		return
	}
	cc.busyAction = "copy"
	cc.bump()
	err := cc.host.CopyFullPage(cc.spec.SessionID, cc.snapID)
	cc.busyAction = ""
	if err != nil {
		cc.setError(err.Error())
		cc.bump()
		return
	}
	cc.clearError()
	cc.bump()
}

func (cc *cardController) toggleTweaks() {
	cc.tweakOpen = !cc.tweakOpen
	cc.bump()
}

func (cc *cardController) recoverFromError() {
	cc.clearError()
	cc.bump()
	cc.refreshFromHost(true)
}

func (cc *cardController) clearError() {
	cc.lastErr = ""
	cc.lastErrNoMsg = false
}

func (cc *cardController) setError(msg string) {
	trimmed := strings.TrimSpace(msg)
	if trimmed != "" {
		cc.lastErr = trimmed
		cc.lastErrNoMsg = false
		return
	}
	cc.lastErr = ""
	cc.lastErrNoMsg = true
}

func (cc *cardController) notifyToast(level, title, body string) {
	if cc.host.NotifyToast != nil && strings.TrimSpace(title) != "" {
		cc.host.NotifyToast(level, title, body)
	}
}

func (cc *cardController) observeLiveGesture() func(ui.InputEvent) {
	snapID := cc.snapID
	return func(ev ui.InputEvent) {
		if cc.host.MarkGesture != nil && isRealGestureEvent(ev) {
			cc.host.MarkGesture(snapID)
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
