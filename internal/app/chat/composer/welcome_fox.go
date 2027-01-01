// welcome_fox.go 负责将像素狐狸无布局侵入地挂载到首页与对话页的输入框上沿右端，处理响应式避让、裁剪防穿透、灵性交互与静止零重绘调度。
package composer

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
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
	centered  func() bool // 输入框是否居中，即是否在首页
}

// homeFox 是一个窗格里坐在输入框上的狐狸，从首页一直陪到对话页：控制器决定它做什么，这里负责何时推进、画在哪、什么时候让位。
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
	inView       ui.Reader[bool] // 狐狸是否露在窗口里；面板全屏盖住对话时为假
	hidden       ui.Reader[bool] // 宿主窗口是否被隐藏或完全遮挡
	focused      ui.Reader[bool] // 宿主窗口是否处于前台活跃态
	narrow       *ui.Signal[bool]

	alpha      float64
	alphaSig   *ui.Signal[float32]
	hitboxSig  *ui.Signal[foxHitboxState]
	duck       float64 // 往输入框后面缩了多少，0 是坐好，1 是只露耳朵和眼睛，2 是整只看不见
	card       ui.Rect
	scale      float64
	scaleSrc   ui.Reader[float32]
	paintedSig uint64
	paintedA   float32
	paintedD   float64
	lastTick   time.Time
	mounted    bool
	resting    bool // 窗口失焦超过 welcomeFoxInactivePause 后进入休眠态，停止后台调度

	frameLoop      *ui.FrameLoop
	cancelWake     func()
	cancelBackup   func()
	cancelRestore  func()
	cancelInactive func()
}

func (a *view) buildWelcomePixelFox(pc paneComposer, pal ui.Reader[theme.Palette], anchors welcomeFoxAnchors) {
	c := ui.Current()
	ps := a.app.PaneScopeFor(pc.cp)
	rt := ensureWelcomeFoxRuntime(ps)
	f := &homeFox{
		a: a, c: c, pc: pc, pal: pal, anchors: anchors,
		win: a.app.WindowForPane(pc.cp), ps: ps, rt: rt, ctrl: rt.ctrl,
		readRed: a.reducedReader(pal), scaleSrc: c.Scale(), scale: 1,
		hidden: c.WindowHidden(), focused: c.WindowActive(),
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
	f.duck = f.duckTarget()
	f.alphaSig = ui.NewSignal(float32(f.alpha))
	f.hitboxSig = ui.NewSignal(f.computeHitbox())
	rt.onSent = f.onSent
	f.frameLoop = ui.OnFrame(func(fr ui.Frame) bool { return f.advance(fr.Now) })
	f.frameLoop.Stop()
	f.mountLayer()
	f.watchVisibility()
	f.watchIntroHandoff()
	f.watchAppearance()
	f.watchWindowState()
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
	f.introHidden = ui.NewMemo(func() bool { return f.win != nil && f.win.Intro.WatchFoxHidden() })
	f.enabled = ui.NewMemo(func() bool { return a.app.Prefs.HomePixelFoxEnabled() })
	f.reduced = ui.NewMemo(func() bool {
		pRed := f.pal.Get().Reduced
		return a.app.ReduceMotion() || pRed
	})
	// 浮层打开期间暂停首页狐狸后台定时唤醒，避免多余帧开销。
	f.hoverCard = ui.NewMemo(func() bool { return a.app.SidebarSignals().WatchHoverKind() != statenav.HoverCardNone })
}

func (f *homeFox) atHome() bool { return ui.Untrack(f.anchors.centered) }

// flying 为真时输入框正从首页落向对话页底部。
func (f *homeFox) flying() bool { return f.pc.draft.ComposerFlightActive }

func (f *homeFox) suppressed() bool {
	return !f.active.Peek() || f.aboveBlocked.Peek() || f.narrow.Peek() || f.introHidden.Peek() || !f.enabled.Peek()
}

func (f *homeFox) targetAlpha() float64 {
	if f.suppressed() {
		return 0
	}
	return 1
}

// needsFrames 判断是否还要逐帧推进：动作没演完，显隐还在过渡，或正往下缩、往上探。
func (f *homeFox) needsFrames() bool {
	return f.ctrl.NeedsContinuousFrame() || math.Abs(f.alpha-f.targetAlpha()) > 0.005 || f.duck != f.duckTarget()
}

func (f *homeFox) paused() bool {
	return f.reduced.Peek() || f.hoverCard.Peek() || !f.inView.Peek() || f.hidden.Peek() || f.resting
}

func (f *homeFox) setAlpha(v float64) {
	f.alpha, f.rt.alpha = v, v
	f.alphaSig.Set(float32(v))
	f.syncHitbox(false)
}

// ---- 位置 ----

func (f *homeFox) readScale() float64 {
	if f.scaleSrc == nil {
		return 0
	}
	return float64(f.scaleSrc.Peek())
}

func (f *homeFox) resolveCard(bounds ui.Rect) ui.Rect {
	// 输入框飞行时整棵子树一起平移，card.Bounds() 已含这段位移；这时只能用图层自己的坐标，否则位移会算两遍。
	if !f.flying() && f.anchors.card.Valid() {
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
	home := f.atHome()
	if home && f.ps != nil && f.ps.WelcomeGreetingEl.Valid() {
		greet = f.ps.WelcomeGreetingEl.Bounds()
	}
	if home && f.ps != nil && f.ps.WelcomeSublineEl.Valid() {
		sub = f.ps.WelcomeSublineEl.Bounds()
	}
	layout, blocked = computeWelcomeFoxLayout(card, greet, sub, f.scale)
	if !home {
		f.limitToTranscript(&layout)
	}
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
			f.c.Post(func() {
				f.narrow.Set(blocked)
				f.syncHitbox(false)
			})
		} else {
			f.narrow.Set(blocked)
		}
	}
	f.syncHitbox(inDraw)
	return layout, blocked
}

// limitToTranscript 让狐狸在对话页里安分些：平时只做原地小动作；发送反应可以放开演，正文挨近了就提前坐回去。
func (f *homeFox) limitToTranscript(layout *pixelfox.Layout) {
	if !f.flying() && transcriptNearsFox(f.a.app, f.pc.cp, layout.CompY) {
		f.ctrl.EndSendShow()
	}
	if !f.ctrl.SendShowActive() {
		layout.LeftClearance = pixelfox.SeatClearance(layout.EffectiveCellSize())
	}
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
	cancelFoxTimer(&f.cancelInactive)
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
	if sig != f.paintedSig || math.Abs(float64(alpha-f.paintedA)) > 0.002 || f.duck != f.paintedD {
		f.paintedSig, f.paintedA, f.paintedD = sig, alpha, f.duck
		f.el.Repaint()
	}
}

// showNow 立即重绘并记录轨迹，用于不需要逐帧推进的静态换姿。
func (f *homeFox) showNow() {
	f.repaintIfChanged()
	recordWelcomeFoxTrace(f.ctrl, f.alpha)
}

// onSent 在发送反应选好后立即开演；减弱动态效果时换成静态表情，停一会儿再坐好。
func (f *homeFox) onSent() {
	f.wakeFromInteraction()
	f.showNow()
	if f.reduced.Peek() {
		f.restoreReducedLater(welcomeFoxSendReducedDur)
		return
	}
	f.startLoop()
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
	if f.paused() {
		cancelFoxTimer(&f.cancelBackup)
		return false
	}
	dt := math.Min(math.Max(0, now.Sub(f.lastTick).Seconds()), welcomeFoxMaxCatchupSec)
	f.lastTick = now
	if f.anchors.card.Valid() && !f.flying() {
		f.syncLayout(f.el.Bounds(), 0, false)
	}
	target := f.targetAlpha()
	f.fadeToward(target, dt)
	f.duckToward(f.duckTarget(), dt)
	f.syncHitbox(false)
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

// armBackup 在窗口被遮住、没有逐帧回调时改用定时推进；窗口隐藏或休眠时严禁继续挂起兜底定时器。
func (f *homeFox) armBackup(delay time.Duration) {
	cancelFoxTimer(&f.cancelBackup)
	if f.paused() {
		return
	}
	f.cancelBackup = f.c.After(delay, func() {
		f.cancelBackup = nil
		if !f.frameLoop.Running() || f.paused() || (f.suppressed() && f.alpha <= 0.001) {
			f.frameLoop.Stop()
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

// scheduleWake 静坐时只在下一次小动作到点时醒来，中间不重绘；睡着后不再定时，等下一次互动叫醒。
func (f *homeFox) scheduleWake() {
	cancelFoxTimer(&f.cancelWake)
	cancelFoxTimer(&f.cancelBackup)
	if f.paused() || f.ctrl.Napping() || (f.suppressed() && f.alpha <= 0.001) {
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
	// 因为 MyGo 的 WebViewPlacement.Covers 只看节点指针标志且忽略 HitTest/IgnoreInput/LiveOpacity(0)，
	// 所以全宽 132pt 绘制层必须保持零指针处理器，仅由下方按需挂载的紧凑热区承接狐狸点击。
	f.el = ui.Box().Key(f.pc.scoped("welcome-pixel-fox")).Style(
		s.Position(s.Absolute),
		s.Left(0),
		s.Right(0),
		s.Top(s.Offset(-welcomeFoxLayerHeight)),
		s.Height(welcomeFoxLayerHeight+welcomeFoxLayerPadBottom),
		s.ZIndex(2),
		ui.LiveOpacity(f.alphaSig),
	).IgnoreInput(true).AccessHidden(true).Draw(f.draw)
	f.inView = f.el.InView(ui.InViewOptions{})
	// 用常驻节点 + Hidden(!active) 而非 ui.Show：MyGo 中 ui.Show 卸载绝对定位节点不会递增 e.moved，
	// 可能导致 WebViewPlacement.Covers 滞留；Hidden 会同步置位 flagHidden 并触发 e.moved++ 立即刷新 Covers。
	ui.Box().Key(f.pc.scoped("welcome-pixel-fox-hit")).Style(
		s.Position(s.Absolute),
		s.ZIndex(2),
		s.Dynamic(func() s.Attr {
			hb := f.hitboxSig.Get()
			if !hb.active {
				return s.Attr{}
			}
			if hb.fullWidth {
				return s.Of(s.Left(0), s.Right(0), s.Top(s.Offset(-hb.h)), s.Height(s.Px(hb.h)))
			}
			return s.Of(s.Right(s.Px(hb.right)), s.Width(s.Px(hb.w)), s.Top(s.Offset(-hb.h)), s.Height(s.Px(hb.h)))
		}),
	).Hidden(func() bool { return !f.hitboxSig.Get().active }).HitTest(func(x, y float32, _ ui.Rect) bool {
		return !f.suppressed() && f.alpha >= 0.25 && f.hit(float64(x), float64(y))
	}).OnPointer(f.click).AccessHidden(true)
}

func (f *homeFox) click(ev ui.PointerEvent) {
	if ev.Kind != ui.PointerPress || ev.Button != 0 || f.suppressed() || f.alpha < 0.25 {
		return
	}
	if !f.ctrl.ClickAt(float64(ev.Window.X), float64(ev.Window.Y)-f.duckOffset()) {
		return
	}
	f.wakeFromInteraction()
	f.showNow()
	if f.reduced.Peek() {
		f.restoreReducedLater(welcomeFoxReducedSwapRestoreDur)
		return
	}
	f.startLoop()
}

func (f *homeFox) draw(p *ui.Painter, bounds ui.Rect) {
	if !f.active.Peek() || !f.enabled.Peek() || f.alpha <= 0.001 {
		return
	}
	layout, blocked := f.syncLayout(bounds, float64(p.Scale()), true)
	if blocked {
		return
	}
	paint := func() {
		dark, off := f.pal.Peek().DarkMix > 0.5, float32(f.duckOffset())
		fox := func() {
			pixelfox.Draw(p, f.ctrl, float32(layout.SeatX()), float32(layout.CompY)+off, float32(layout.CellSize), p.Scale(), dark)
		}
		if off == 0 {
			fox()
			return
		}
		p.Clip(ui.Rect{X: bounds.X, Y: bounds.Y, W: bounds.W, H: float32(layout.CompY) - bounds.Y}, 0, fox)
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
	if !f.el.Valid() || f.flying() && f.mounted {
		return
	}
	prevCard := f.card
	_, blocked := f.syncLayout(f.el.Bounds(), 0, false)
	if f.mounted {
		if !blocked && f.card != prevCard && f.alpha > 0.001 {
			f.el.Repaint()
		}
		f.followScroll()
		if f.cancelWake == nil && !f.frameLoop.Running() && !f.paused() && !f.ctrl.Napping() {
			// 睡着时窗口变窄会放不下趴着的姿势，这时没有定时器在走，要接着推进才能换回坐姿。
			f.lastTick = f.c.Now()
			f.resume()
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
	f.syncHitbox(false)
	recordWelcomeFoxTrace(f.ctrl, f.alpha)
	if f.reduced.Peek() {
		// 反应表情还没换回来时输入框可能随会话重建，由新图层接着归位。
		f.restoreReducedLater(welcomeFoxSendReducedDur)
	}
	f.resume()
}
