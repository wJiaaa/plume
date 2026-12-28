// welcome_fox.go 负责将像素狐狸无布局侵入地挂载到首页输入框上沿右端，处理响应式避让、裁剪防穿透、灵性交互与静止零重绘调度。
package composer

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/ui/atoms/mascot/pixelfox"
	"plume/internal/ui/tokens/theme"
)

// welcomeFoxAnchors 是狐狸要贴合或避让的输入框周边元素。
type welcomeFoxAnchors struct {
	card      *ui.Element
	above     *ui.Element
	aboveSize ui.Reader[ui.Size]
	auxSize   ui.Reader[ui.Size]
	input     *ui.Signal[string]
	focused   *ui.Signal[bool]
}

// homeFox 是首页一个窗格里的狐狸：控制器决定它做什么，这里负责何时推进、画在哪、什么时候让位。
type homeFox struct {
	a       *view
	c       *ui.Context
	pc      paneComposer
	pal     ui.Reader[theme.Palette]
	win     *state.WindowScope
	ps      *state.PaneScope
	rt      *welcomeFoxRuntime
	ctrl    *pixelfox.Controller
	anchors welcomeFoxAnchors
	readRed func() bool
	el      ui.Element

	active       *ui.Memo[bool]
	aboveBlocked *ui.Memo[bool]
	introHidden  *ui.Memo[bool]
	enabled      *ui.Memo[bool]
	reduced      *ui.Memo[bool]
	hoverCard    *ui.Memo[bool]
	narrow       *ui.Signal[bool]

	alpha      float64
	alphaSig   *ui.Signal[float32]
	card       ui.Rect
	scale      float64
	scaleSrc   ui.Reader[float32]
	paintedSig uint64
	paintedA   float32
	lastTick   time.Time
	mounted    bool

	frameLoop     *ui.FrameLoop
	cancelWake    func()
	cancelBackup  func()
	cancelRestore func()
}

func (a *view) buildWelcomePixelFox(pc paneComposer, pal ui.Reader[theme.Palette], anchors welcomeFoxAnchors) {
	c := ui.Current()
	ps := a.app.PaneScopeFor(pc.cp)
	rt := ensureWelcomeFoxRuntime(ps)
	f := &homeFox{
		a: a, c: c, pc: pc, pal: pal, anchors: anchors,
		win: a.app.WindowForPane(pc.cp), ps: ps, rt: rt, ctrl: rt.ctrl,
		readRed: a.reducedReader(pal), scaleSrc: c.Scale(), scale: 1,
		narrow: ui.NewSignal(false), paintedA: -1, lastTick: c.Now(),
	}
	if sc := f.readScale(); sc > 0 {
		f.scale = sc
	}
	f.bindVisibility()
	f.ctrl.SetReducedMotion(ui.Untrack(f.reduced.Get))
	f.alpha = 1
	if !ui.Untrack(f.active.Get) || ui.Untrack(f.aboveBlocked.Get) || ui.Untrack(f.introHidden.Get) || !ui.Untrack(f.enabled.Get) {
		f.alpha = 0
	}
	rt.alpha = f.alpha
	f.alphaSig = ui.NewSignal(float32(f.alpha))
	rt.wakeLoop = f.startLoop
	f.frameLoop = ui.OnFrame(func(fr ui.Frame) bool { return f.advance(fr.Now) })
	f.frameLoop.Stop()
	f.mountLayer()
	f.watchVisibility()
	f.watchIntroHandoff()
	f.watchAppearance()
	f.watchHat()
	f.watchTyping()
	stopPointer := f.watchPointer()
	ui.AfterFrame(f.afterFrame)
	ui.OnCleanup(func() {
		f.stopAll()
		stopPointer()
	})
}

func (f *homeFox) bindVisibility() {
	a, pc, anchors := f.a, f.pc, f.anchors
	f.active = ui.NewMemo(func() bool {
		_ = a.app.WatchStageNav()
		return a.app.IsActivePane(pc.cp)
	})
	compSig := pc.cp.EnsureComposer().ComposerSignals()
	f.aboveBlocked = ui.NewMemo(func() bool {
		_ = compSig.WatchAutocompleteRev()
		if pc.ac != nil && pc.ac.Open {
			return true
		}
		return anchors.aboveSize.Get().Height > 0.5 || anchors.auxSize.Get().Height > 0.5
	})
	f.introHidden = ui.NewMemo(func() bool { return f.win != nil && f.win.Intro.WatchFoxSuppressed() })
	f.enabled = ui.NewMemo(func() bool { return a.app.Prefs.HomePixelFoxEnabled() })
	f.reduced = ui.NewMemo(func() bool {
		pRed := f.pal.Get().Reduced
		return a.app.ReduceMotion() || pRed
	})
	// 浮层打开期间暂停首页狐狸后台定时唤醒，避免多余帧开销。
	f.hoverCard = ui.NewMemo(func() bool { return a.app.SidebarSignals().WatchHoverKind() != state.HoverCardNone })
}

func (f *homeFox) suppressed() bool {
	return !f.active.Peek() || f.aboveBlocked.Peek() || f.narrow.Peek() || f.introHidden.Peek() || !f.enabled.Peek()
}

func (f *homeFox) targetAlpha() float64 {
	if f.suppressed() {
		return 0
	}
	return 1
}

// needsFrames 判断是否还要逐帧推进：动作没演完，或显隐还在过渡。
func (f *homeFox) needsFrames() bool {
	return f.ctrl.NeedsContinuousFrame() || math.Abs(f.alpha-f.targetAlpha()) > 0.005
}

func (f *homeFox) paused() bool { return f.reduced.Peek() || f.hoverCard.Peek() }

func (f *homeFox) setAlpha(v float64) {
	f.alpha, f.rt.alpha = v, v
	f.alphaSig.Set(float32(v))
}

// ---- 位置 ----

func (f *homeFox) readScale() float64 {
	if f.scaleSrc == nil {
		return 0
	}
	return float64(f.scaleSrc.Peek())
}

func (f *homeFox) resolveCard(bounds ui.Rect) ui.Rect {
	if f.anchors.card.Valid() {
		if r := f.anchors.card.Bounds(); r.W > 0 {
			return r
		}
	}
	if bounds.W > 0 {
		return ui.Rect{X: bounds.X, Y: bounds.Y + welcomeFoxLayerHeight, W: bounds.W, H: 86}
	}
	return f.card
}

// syncLayout 按输入框、问候语与屏幕缩放的实时位置重算狐狸布局，blocked 表示窗口太窄必须让位。
// 绘制回调内不能写信号，此时 inDraw 为 true，让位状态挪到帧外同步，仍能唤醒或停钟。
func (f *homeFox) syncLayout(bounds ui.Rect, scale float64, inDraw bool) (layout pixelfox.Layout, blocked bool) {
	card := f.resolveCard(bounds)
	if card.W > 0 {
		f.card = card
	}
	if scale <= 0 {
		scale = f.readScale()
	}
	if scale > 0 {
		f.scale = scale
	}
	var greet, sub ui.Rect
	if f.ps != nil && f.ps.WelcomeGreetingEl.Valid() {
		greet = f.ps.WelcomeGreetingEl.Bounds()
	}
	if f.ps != nil && f.ps.WelcomeSublineEl.Valid() {
		sub = f.ps.WelcomeSublineEl.Bounds()
	}
	layout, blocked = computeWelcomeFoxLayout(card, greet, sub, f.scale)
	if card.W > 0 {
		f.ctrl.SetLayout(layout)
		if f.ps != nil {
			f.ps.WelcomeFoxSeatX = layout.SeatX()
			f.ps.WelcomeFoxSeatY = layout.CompY
			f.ps.WelcomeFoxCellSize = pixelfox.EffectiveCellSize(layout.CellSize, f.scale)
			f.ps.WelcomeFoxSeatValid = true
		}
	}
	if f.narrow.Peek() != blocked {
		if inDraw {
			f.c.Post(func() { f.narrow.Set(blocked) })
		} else {
			f.narrow.Set(blocked)
		}
	}
	return layout, blocked
}

// ---- 推进与唤醒 ----

func cancelFoxTimer(fn *func()) {
	if *fn != nil {
		(*fn)()
		*fn = nil
	}
}

func (f *homeFox) stopLoop() {
	f.frameLoop.Stop()
	cancelFoxTimer(&f.cancelWake)
	cancelFoxTimer(&f.cancelBackup)
}

func (f *homeFox) stopAll() {
	f.stopLoop()
	cancelFoxTimer(&f.cancelRestore)
}

func (f *homeFox) repaint() {
	if f.el.Valid() {
		f.el.Repaint()
	}
}

func (f *homeFox) repaintIfChanged() {
	if !f.el.Valid() {
		return
	}
	sig, alpha := f.ctrl.VisualSignature(), float32(f.alpha)
	if sig != f.paintedSig || math.Abs(float64(alpha-f.paintedA)) > 0.002 {
		f.paintedSig, f.paintedA = sig, alpha
		f.el.Repaint()
	}
}

// showNow 立即重绘并记录轨迹，用于不需要逐帧推进的静态换姿。
func (f *homeFox) showNow() {
	f.repaintIfChanged()
	recordWelcomeFoxTrace(f.ctrl, f.alpha)
}

// endFarewell 在首页真正出现在屏幕上时才收掉没演完的发送反应。
// 草稿转正式会话的瞬间首页会被重建又立刻拆掉，构建时就清会误伤演出。
func (f *homeFox) endFarewell() {
	if f.rt.farewellArmed || !f.rt.farewellUntil.IsZero() {
		clearWelcomeFoxFarewellInBuild(f.c, f.rt)
		f.ctrl.ResetToRestSeat()
	}
}

// stepFox 按不超过 50ms 的小步推进，抓帧或后台耗时较长时也不丢真实流逝的时间。
func stepFox(ctrl *pixelfox.Controller, dt float64) {
	for dt > 0 {
		chunk := math.Min(dt, welcomeFoxMaxStepSec)
		ctrl.Step(chunk)
		dt -= chunk
	}
}

// advance 推进一帧并返回是否还要继续逐帧。
func (f *homeFox) advance(now time.Time) bool {
	f.endFarewell()
	dt := math.Min(math.Max(0, now.Sub(f.lastTick).Seconds()), welcomeFoxMaxCatchupSec)
	f.lastTick = now
	if f.anchors.card.Valid() {
		f.syncLayout(f.el.Bounds(), 0, false)
	}
	target := f.targetAlpha()
	f.fadeToward(target, dt)
	// 完全隐藏且保持抑制态时彻底停钟，零后台步进。
	if f.alpha <= 0.001 && target == 0 {
		cancelFoxTimer(&f.cancelBackup)
		f.showNow()
		return false
	}
	stepFox(f.ctrl, dt)
	f.showNow()
	if f.needsFrames() {
		return true
	}
	cancelFoxTimer(&f.cancelBackup)
	f.scheduleWake()
	return false
}

func (f *homeFox) fadeToward(target, dt float64) {
	if ui.Untrack(f.readRed) {
		f.alpha = target
	} else if step := dt / welcomeFoxYieldFadeDur; target > f.alpha {
		f.alpha = math.Min(target, f.alpha+step)
	} else {
		f.alpha = math.Max(target, f.alpha-step)
	}
	f.rt.alpha = f.alpha
	if math.Abs(float64(f.alphaSig.Peek())-f.alpha) > 0.002 {
		f.alphaSig.Set(float32(f.alpha))
	}
}

// armBackup 在窗口被遮住、没有逐帧回调时改用定时推进；正常可见时只在 33ms 后复查，不抢帧。
func (f *homeFox) armBackup(delay time.Duration) {
	cancelFoxTimer(&f.cancelBackup)
	f.cancelBackup = f.c.After(delay, func() {
		f.cancelBackup = nil
		if !f.frameLoop.Running() || (f.suppressed() && f.alpha <= 0.001) {
			return
		}
		now := f.c.Now()
		if now.Sub(f.lastTick) < 28*time.Millisecond || f.advance(now) {
			f.armBackup(33 * time.Millisecond)
			return
		}
		f.frameLoop.Stop()
	})
}

func (f *homeFox) startLoop() {
	cancelFoxTimer(&f.cancelWake)
	if f.paused() {
		f.frameLoop.Stop()
		cancelFoxTimer(&f.cancelBackup)
		return
	}
	f.lastTick = f.c.Now()
	f.frameLoop.Start()
	f.armBackup(36 * time.Millisecond)
}

// scheduleWake 静坐时只在下一次小动作到点时醒来，中间不重绘。
func (f *homeFox) scheduleWake() {
	cancelFoxTimer(&f.cancelWake)
	cancelFoxTimer(&f.cancelBackup)
	if f.paused() || (f.suppressed() && f.alpha <= 0.001) {
		return
	}
	d := max(time.Duration(f.ctrl.NextWakeDelay()*float64(time.Second)), 16*time.Millisecond)
	f.cancelWake = f.c.After(d, func() {
		f.cancelWake = nil
		if f.suppressed() && f.alpha <= 0.001 {
			return
		}
		now := f.c.Now()
		dt := now.Sub(f.lastTick).Seconds()
		f.lastTick = now
		stepFox(f.ctrl, dt)
		f.showNow()
		f.resume()
	})
}

// resume 按当前状态继续：还有动作就逐帧推进，否则等下一次唤醒。
func (f *homeFox) resume() {
	if f.needsFrames() {
		f.startLoop()
	} else {
		f.scheduleWake()
	}
}

// restoreReducedLater 在减弱动态效果下，静态表情停留一会儿后换回静坐。
func (f *homeFox) restoreReducedLater(delay time.Duration) {
	cancelFoxTimer(&f.cancelRestore)
	f.cancelRestore = f.c.After(delay, func() {
		f.cancelRestore = nil
		if !f.reduced.Peek() || f.suppressed() {
			return
		}
		f.ctrl.RestoreReducedPose()
		f.showNow()
	})
}

// ---- 绘制与点击 ----

func (f *homeFox) mountLayer() {
	f.el = ui.Box().Key(f.pc.scoped("welcome-pixel-fox")).Style(
		s.Position(s.Absolute),
		s.Left(0),
		s.Right(0),
		s.Top(s.Offset(-welcomeFoxLayerHeight)),
		s.Height(welcomeFoxLayerHeight+welcomeFoxLayerPadBottom),
		s.ZIndex(2),
		ui.LiveOpacity(f.alphaSig),
	).HitTest(func(x, y float32, _ ui.Rect) bool {
		return !f.suppressed() && f.alpha >= 0.25 && f.ctrl.HitTest(float64(x), float64(y))
	}).OnPointer(f.click).Draw(f.draw)
}

func (f *homeFox) click(ev ui.PointerEvent) {
	if ev.Kind != ui.PointerPress || ev.Button != 0 || f.suppressed() || f.alpha < 0.25 {
		return
	}
	if !f.ctrl.ClickAt(float64(ev.Window.X), float64(ev.Window.Y)) {
		return
	}
	f.showNow()
	if f.reduced.Peek() {
		f.restoreReducedLater(welcomeFoxReducedSwapRestoreDur)
		return
	}
	f.startLoop()
}

func (f *homeFox) draw(p *ui.Painter, bounds ui.Rect) {
	f.endFarewell()
	if !f.active.Peek() || !f.enabled.Peek() || f.alpha <= 0.001 {
		return
	}
	layout, blocked := f.syncLayout(bounds, float64(p.Scale()), true)
	if blocked {
		return
	}
	paint := func() {
		dark := f.pal.Peek().DarkMix > 0.5
		pixelfox.Draw(p, f.ctrl, float32(layout.SeatX()), float32(layout.CompY), float32(layout.CellSize), p.Scale(), dark)
	}
	acOpen := f.pc.ac != nil && f.pc.ac.Open
	if clipTop := resolveWelcomeFoxOverlayClipTop(f.anchors.above, acOpen, f.card); clipTop > bounds.Y {
		bottom := bounds.Y + bounds.H
		if clipTop >= bottom {
			return
		}
		p.Clip(ui.Rect{X: bounds.X, Y: clipTop, W: bounds.W, H: bottom - clipTop}, 0, paint)
	} else {
		paint()
	}
	f.notifyPainted()
}

// notifyPainted 仅当首页像素狐狸已满不透明度真实绘出至少一帧后，才通知开场透明层开始淡出，防止重影或瞬隐。
func (f *homeFox) notifyPainted() {
	if f.win == nil || f.win.Intro.OnHomeFoxPainted == nil || f.alpha < 0.99 || f.alphaSig.Peek() < 0.99 {
		return
	}
	cb := f.win.Intro.OnHomeFoxPainted
	f.win.Intro.OnHomeFoxPainted = nil
	cb()
}

// afterFrame 每帧排版完成后同步真实卡片与问候语位置（窗口缩放、侧栏开合、分屏或语言切换自动更新窄屏阻挡）；
// 仅首次挂载初始化透明度与唤醒调度，静置时无帧渲染零开销。
func (f *homeFox) afterFrame() {
	if !f.el.Valid() {
		return
	}
	prevCard := f.card
	_, blocked := f.syncLayout(f.el.Bounds(), 0, false)
	if f.mounted {
		if !blocked && f.card != prevCard && f.alpha > 0.001 {
			f.el.Repaint()
		}
		return
	}
	f.mounted = true
	f.lastTick = f.c.Now()
	if f.suppressed() {
		f.setAlpha(0)
		recordWelcomeFoxTrace(f.ctrl, 0)
		return
	}
	recordWelcomeFoxTrace(f.ctrl, f.alpha)
	f.resume()
}

// ---- 监听 ----

// watchChange 监听 read 的变化，忽略建立监听时的第一次回调。
func watchChange[T comparable](read func() T, on func(cur, prev T)) {
	first := true
	ui.Watch(read, func(cur, prev T) {
		if first {
			first = false
			return
		}
		on(cur, prev)
	})
}

// watchVisibility 监听活动窗格、上方内容让位、窄屏宽距阻挡、3D 开场抑制与设置开关变化，任意解除都能从停钟态自动唤醒。
func (f *homeFox) watchVisibility() {
	watchChange(func() [5]bool {
		return [5]bool{f.active.Get(), f.aboveBlocked.Get(), f.narrow.Get(), f.introHidden.Get(), f.enabled.Get()}
	}, func(cur, prev [5]bool) {
		introToggled, prefToggled := cur[3] != prev[3], cur[4] != prev[4]
		if prefToggled {
			clearWelcomeFoxFarewell(f.rt)
			if cur[4] {
				// 设置重新开启时直接稳坐原位，不重放 3D 开场。
				f.ctrl.ResetToRestSeat()
			}
		}
		if !ui.Untrack(f.readRed) && !introToggled && !prefToggled {
			f.startLoop()
			return
		}
		f.setAlpha(f.targetAlpha())
		f.repaint()
		recordWelcomeFoxTrace(f.ctrl, f.alpha)
		if f.alpha == 0 {
			f.stopAll()
		} else if !f.paused() {
			f.lastTick = f.c.Now()
			f.resume()
		}
	})
}

// watchAppearance 监听明暗主题、屏幕缩放、减弱动态效果与侧栏悬停卡的热切换。
func (f *homeFox) watchAppearance() {
	theme.RepaintOn(f.el, f.pal)
	if f.scaleSrc != nil {
		watchChange(f.scaleSrc.Get, func(cur, _ float32) {
			if cur > 0 {
				f.scale = float64(cur)
			}
			if f.el.Valid() {
				f.syncLayout(f.el.Bounds(), float64(cur), false)
				f.el.Repaint()
			}
		})
	}
	watchChange(func() [2]bool { return [2]bool{f.reduced.Get(), f.hoverCard.Get()} }, func(cur, _ [2]bool) {
		reduced, covered := cur[0], cur[1]
		f.ctrl.SetReducedMotion(reduced)
		if !reduced {
			cancelFoxTimer(&f.cancelRestore)
		}
		if reduced || covered {
			f.stopLoop()
			if reduced {
				f.setAlpha(f.targetAlpha())
				f.repaint()
				recordWelcomeFoxTrace(f.ctrl, f.alpha)
			}
			return
		}
		if !f.suppressed() && f.alpha > 0.001 {
			f.lastTick = f.c.Now()
			f.resume()
		}
	})
}

// watchHat 给狐狸换上或摘下插件指定的小帽；首次启动开场期间不戴，等它在首页坐稳再从头顶落下来。
func (f *homeFox) watchHat() {
	if f.a.host.MascotHat == nil {
		return
	}
	hat := ui.NewMemo(func() *pixelfox.Hat {
		ps := f.a.app.PluginsSignals()
		_, _ = ps.WatchLightSlots(), ps.WatchCatalog()
		if f.a.app.PluginSurfaces != nil {
			_ = f.a.app.PluginSurfaces.Rev()
		}
		if f.introHidden.Get() {
			return nil
		}
		return f.a.host.MascotHat()
	})
	f.ctrl.WearHat(ui.Untrack(hat.Get))
	watchChange(hat.Get, func(cur, _ *pixelfox.Hat) {
		f.ctrl.WearHat(cur)
		f.repaint()
		if !f.suppressed() && !f.paused() {
			f.lastTick = f.c.Now()
			f.resume()
		}
	})
}

// watchPointer 监听本窗口指针移动以驱动眼睛先动、头慢半拍跟随（减弱动态效果下仅静态换姿，零连续帧），返回注销函数。
func (f *homeFox) watchPointer() func() {
	if f.win == nil {
		return func() {}
	}
	return f.win.RegisterPointerMoveObserver(func(x, y float32) {
		if f.suppressed() {
			return
		}
		f.ctrl.SetMouse(float64(x), float64(y))
		if f.reduced.Peek() {
			f.showNow()
			return
		}
		recordWelcomeFoxTrace(f.ctrl, f.alpha)
		f.startLoop()
	})
}

// watchTyping 监听首页输入框打字与输入法预编辑变化，低头看向光标附近（减弱动态效果下静态换姿并在停打后归位）。
func (f *homeFox) watchTyping() {
	pc, anchors := f.pc, f.anchors
	if pc.cp.Child.ComposerDisabled {
		return
	}
	watchChange(func() [2]string {
		return [2]string{anchors.input.Get(), pc.draft.ComposerField.WatchPreedit()}
	}, func(cur, prev [2]string) {
		if cur == prev || f.suppressed() {
			return
		}
		if cur[0] == "" && cur[1] == "" {
			f.ctrl.SetTyping(false, 0)
			if f.reduced.Peek() {
				cancelFoxTimer(&f.cancelRestore)
				f.showNow()
			}
			return
		}
		if !anchors.focused.Peek() && (pc.inputEl == nil || !pc.inputEl.Valid() || !pc.inputEl.Focused()) {
			return
		}
		f.ctrl.SetTyping(true, resolveTypingCaretWidth(pc, f.card))
		if f.reduced.Peek() {
			f.showNow()
			f.restoreReducedLater(welcomeFoxReducedTypingIdleDur)
			return
		}
		recordWelcomeFoxTrace(f.ctrl, f.alpha)
		f.startLoop()
	})
}
