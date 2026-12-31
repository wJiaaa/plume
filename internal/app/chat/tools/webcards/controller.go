// controller.go 管理一张网页卡：出现即打开、被让位后退回静态画面、移到侧栏与放回、140ms 拖宽防抖及真手势上报。
package webcards

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/browserdata"
	"plume/internal/app/state/kit/webpage"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

const (
	resizeDebounce = 140 * time.Millisecond
	defaultHeight  = 320
	// fitMargin 是网页上下留给操作按钮和渐隐边的高度；一屏太矮时不再压缩，免得图小到看不清。
	fitMargin     = 56
	minFitHeight  = 320
	revealMinSpan = 300 * time.Millisecond
	revealMaxSpan = 440 * time.Millisecond

	actionActivate = "activate"
	actionMove     = "move_to_panel"
	actionReturn   = "return"
	actionReload   = "reload"
	actionCopy     = "copy"
)

type cardController struct {
	spec    CardSpec
	host    Host
	ctx     *ui.Context
	cardKey string
	snapID  string
	snap    Snapshot

	disposed    bool
	viewportGen uint64
	activated   bool // 本次挂载是否打开过网页；宿主收回后退回静态画面，不自动抢回，避免多块网页互相挤占
	busyAction  string
	failure     func() string // 最近一次动作没做成时给用户看的话

	width          *browserdata.WidthDebouncer
	fitTimerCancel func()
	revSig         *ui.Signal[uint64]
	heightSig      *ui.Signal[float32]
	hoverSig       *ui.Signal[bool]

	palReduced    func() bool
	revealProg    *ui.Signal[float32]
	revealStarted bool
	revealDone    bool
	revealLoop    *ui.FrameLoop
}

func newCardController(spec CardSpec, host Host, cardKey string, seed Snapshot) *cardController {
	c := ui.Current()
	initW := readWidthUntracked(spec, c)
	palReduced := theme.ReducedOf(theme.Reader())
	immediate := !spec.Arriving || ui.Untrack(palReduced)
	initProg := float32(0)
	if immediate {
		initProg = 1
	}
	cc := &cardController{
		spec: spec, host: host, ctx: c, cardKey: cardKey, snapID: seed.ID, snap: seed,
		width:      browserdata.NewWidthDebouncer(c, initW),
		revSig:     ui.NewSignal[uint64](0),
		heightSig:  ui.NewSignal(cardHeight(seed.Height)),
		hoverSig:   ui.NewSignal(false),
		palReduced: palReduced,
		revealProg: ui.NewSignal(initProg),
		revealDone: immediate,
	}
	if !immediate && cc.hasRevealVisual() {
		cc.revealStarted = true
	}
	return cc
}

// cardHeight 取网页内容的高度；还不知道时先留出默认高度。
func cardHeight(h int) float32 {
	if h <= 0 {
		return defaultHeight
	}
	return float32(h)
}

func (cc *cardController) bindLifecycle() {
	var unsubLocal func()
	if cc.host.WatchLocal != nil {
		unsubLocal = cc.host.WatchLocal(cc.ctx, func() {
			if !cc.disposed {
				cc.refreshFromHost()
			}
		})
	}
	if cc.host.WatchTheme != nil {
		cc.host.WatchTheme()
	}
	ui.OnCleanup(func() {
		cc.disposed = true
		cc.width.Dispose()
		cc.cancelFitTimer()
		if cc.revealLoop != nil {
			cc.revealLoop.Stop()
		}
		if unsubLocal != nil {
			unsubLocal()
		}
	})
	cc.bindRevealLoop()

	if cc.spec.WidthReader != nil || cc.spec.Width <= 0 {
		firstWidth := true
		ui.Watch(cc.readWidth, func(nextW, _ float32) {
			if firstWidth {
				firstWidth = false
				return
			}
			if !cc.disposed {
				cc.width.Update(nextW, cc.isLive() && ui.Untrack(cc.readVisible))
			}
		})
	}

	if cc.spec.VisibleHeight != nil {
		firstFit := true
		ui.Watch(cc.spec.fitHeight, func(h, _ int) {
			if firstFit {
				firstFit = false
				return
			}
			// 拖窗口边时高度一直在变，停手后再让网页收放一次。
			cc.cancelFitTimer()
			cc.fitTimerCancel = cc.ctx.After(resizeDebounce, func() { cc.pushFit(h) })
		})
	}

	// 只看卡片是否可见；切走窗口不收起网页，回来时操作进度还在。
	firstVis := true
	ui.Watch(cc.readVisible, func(vis, _ bool) {
		if firstVis {
			firstVis = false
			return
		}
		if cc.disposed {
			return
		}
		cc.width.Commit(cc.peekWidth())
		if vis {
			cc.activateInPlace()
		}
		cc.bump()
	})

	// 构建期内直接写 Signal 会触发 OwnedWrites，首屏同步经 Post 延后执行。
	cc.ctx.Post(func() {
		if cc.disposed {
			return
		}
		cc.syncMount()
		cc.pushFit(ui.Untrack(cc.spec.fitHeight))
		cc.refreshFromHost()
		cc.activateInPlace()
		cc.maybeStartReveal()
	})
}

func (cc *cardController) bindRevealLoop() {
	if cc.revealDone {
		return
	}
	var elapsed time.Duration
	cc.revealLoop = ui.OnFrame(func(f ui.Frame) bool {
		if cc.disposed || cc.revealDone {
			return false
		}
		if ui.Untrack(cc.palReduced) || cc.snap.InPanel {
			cc.finishReveal()
			return false
		}
		if f.Delta > 0 {
			elapsed += f.Delta
		}
		span := revealDurationFor(cc.heightSig.Peek())
		u := float32(elapsed.Seconds() / span.Seconds())
		if u >= 1 {
			cc.finishReveal()
			return false
		}
		cc.revealProg.Set(u)
		return true
	})
	if !cc.revealStarted {
		cc.revealLoop.Stop()
	}
}

func (cc *cardController) hasRevealVisual() bool {
	if cc.host.Poster != nil && cc.host.Poster(cc.snapID) != nil {
		return true
	}
	return cc.isLive() || cc.failure != nil || !cc.hasViewport()
}

func (cc *cardController) maybeStartReveal() {
	if cc.disposed || cc.revealDone || cc.revealStarted {
		return
	}
	if ui.Untrack(cc.palReduced) || cc.snap.InPanel || cc.failure != nil || !cc.hasViewport() {
		cc.finishReveal()
		return
	}
	if !cc.hasRevealVisual() {
		return
	}
	cc.revealStarted = true
	cc.bump()
	if cc.revealLoop != nil {
		cc.revealLoop.Start()
	}
}

func (cc *cardController) finishReveal() {
	if cc.revealDone {
		return
	}
	cc.revealDone = true
	cc.revealStarted = true
	cc.revealProg.Set(1)
	if cc.revealLoop != nil {
		cc.revealLoop.Stop()
	}
	cc.bump()
}

func revealDurationFor(height float32) time.Duration {
	extra := time.Duration(max(float32(0), height)*0.22) * time.Millisecond
	return min(revealMaxSpan, revealMinSpan+extra)
}

func revealSmoothstep(u float32) float32 {
	t := min(float32(1), max(float32(0), u))
	return t * t * (3 - 2*t)
}

// fitHeight 返回网页最好不要超过的高度：对话一屏减去上下留白；还不知道一屏多高时为 0。
func (spec CardSpec) fitHeight() int {
	if spec.VisibleHeight == nil {
		return 0
	}
	h := int(spec.VisibleHeight())
	if h <= 0 {
		return 0
	}
	return max(minFitHeight, h-fitMargin)
}

func (cc *cardController) pushFit(h int) {
	if !cc.disposed && cc.host.SetFitHeight != nil {
		cc.host.SetFitHeight(cc.snapID, h)
	}
}

func (cc *cardController) cancelFitTimer() {
	if cc.fitTimerCancel != nil {
		cc.fitTimerCancel()
		cc.fitTimerCancel = nil
	}
}

func (cc *cardController) bump() {
	if !cc.disposed {
		cc.revSig.Set(cc.revSig.Peek() + 1)
	}
}

func (cc *cardController) readWidth() float32 {
	if cc.spec.WidthReader != nil {
		return cc.spec.WidthReader.Get()
	}
	if cc.spec.Width > 0 {
		return cc.spec.Width
	}
	return cc.ctx.Size().Get().Width
}

func readWidthUntracked(spec CardSpec, c *ui.Context) float32 {
	return ui.Untrack(func() float32 {
		if spec.WidthReader != nil {
			return spec.WidthReader.Get()
		}
		if spec.Width > 0 {
			return spec.Width
		}
		return c.Size().Get().Width
	})
}

func (cc *cardController) peekWidth() float32 { return readWidthUntracked(cc.spec, cc.ctx) }

func (cc *cardController) readVisible() bool {
	return (cc.spec.Shown == nil || cc.spec.Shown.Get()) && !cc.ctx.WindowHidden().Get()
}

func (cc *cardController) hasViewport() bool {
	return cc.host.BuildViewport != nil && (cc.host.WebViewAvailable == nil || cc.host.WebViewAvailable())
}

// isLive 报告网页当前是否真的开着；同时打开的网页有上限，最久没看的会让位并退回静态画面。
func (cc *cardController) isLive() bool {
	return cc.activated && !cc.snap.InPanel && cc.hasViewport() && (cc.host.IsLive == nil || cc.host.IsLive(cc.snapID))
}

func (cc *cardController) refreshFromHost() {
	wasInPanel := cc.snap.InPanel
	if cc.host.GetSnapshot != nil {
		if latest, ok := cc.host.GetSnapshot(cc.spec.SessionID, cc.snapID); ok {
			if latest.Height <= 0 {
				latest.Height = cc.snap.Height
			}
			cc.snap = latest
		}
	}
	cc.heightSig.Set(cardHeight(cc.snap.Height))
	if cc.host.IsHovered != nil {
		cc.hoverSig.Set(cc.host.IsHovered(cc.snapID))
	}
	if wasInPanel != cc.snap.InPanel {
		cc.onPlaceChanged()
	}
	cc.maybeStartReveal()
	cc.bump()
}

// onPlaceChanged 在网页进出侧栏时贴合当前列宽；放回对话后接着可用，不需要用户再点一下。
func (cc *cardController) onPlaceChanged() {
	cc.activated = false
	cc.width.Commit(cc.peekWidth())
	cc.activateInPlace()
}

func (cc *cardController) syncMount() {
	if cc.host.SyncMount != nil {
		cc.host.SyncMount(MountInfo{SurfaceKey: cc.cardKey, WindowID: strings.TrimSpace(cc.spec.WindowID), Popout: cc.spec.Popout})
	}
}

// run 执行一个动作；同名动作没做完不重复发，卡片已经卸下时不再理会结果。
func (cc *cardController) run(name string, act PageAction, finished func(ok bool)) {
	if cc.disposed || act == nil || cc.busyAction == name {
		finished(false)
		return
	}
	cc.busyAction = name
	cc.bump()
	act(cc.spec.SessionID, cc.snapID, func(err error) {
		if cc.disposed {
			return
		}
		if cc.busyAction == name {
			cc.busyAction = ""
		}
		cc.failure = nil
		if err != nil {
			cc.failure = failureText(name)
		}
		finished(err == nil)
		cc.bump()
	})
}

// activateInPlace 让正文中的网页直接可用，不需要用户先点一下；它不授予页面任何手势权限。
func (cc *cardController) activateInPlace() {
	if cc.snap.InPanel || !cc.hasViewport() || !ui.Untrack(cc.readVisible) || cc.isLive() {
		return
	}
	cc.run(actionActivate, cc.host.Activate, func(ok bool) {
		if ok {
			cc.activated = true
			cc.viewportGen++
		}
		cc.maybeStartReveal()
	})
}

func (cc *cardController) moveToPanel() {
	cc.run(actionMove, cc.host.MoveToPanel, func(ok bool) {
		if ok && !cc.snap.InPanel {
			cc.snap.InPanel = true
			cc.onPlaceChanged()
		}
	})
}

func (cc *cardController) returnToChat() {
	cc.run(actionReturn, cc.host.ReturnToChat, func(ok bool) {
		if ok && cc.snap.InPanel {
			cc.snap.InPanel = false
			cc.onPlaceChanged()
		}
	})
}

func (cc *cardController) reload() {
	// 开着的网页原地重新加载，不换视口，画面不会闪；已经关掉的重新打开后视口自然出现。
	cc.run(actionReload, cc.host.Reload, func(ok bool) { cc.activated = cc.activated || ok })
}

func failureText(name string) func() string {
	if name == actionCopy {
		return locales.PreviewWebCopyFailed
	}
	return locales.PreviewWebUnavailable
}

func (cc *cardController) copyPicture(done func(ok bool)) {
	cc.run(actionCopy, cc.host.CopyPicture, done)
}

func (cc *cardController) recover() {
	cc.failure = nil
	cc.refreshFromHost()
	if cc.isLive() {
		cc.reload()
		return
	}
	cc.activateInPlace()
}

// forgetHover 在网页收起后清掉它上报的悬停，否则操作按钮会一直停在那里。
func (cc *cardController) forgetHover() {
	cc.ctx.Post(func() {
		if !cc.disposed {
			cc.hoverSig.Set(false)
		}
	})
}

func (cc *cardController) observeLiveGesture(ev ui.InputEvent) {
	if cc.host.MarkGesture != nil && webpage.IsRealGestureEvent(ev) {
		cc.host.MarkGesture(cc.snapID)
	}
}
