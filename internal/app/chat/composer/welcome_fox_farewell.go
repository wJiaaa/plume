// welcome_fox_farewell.go 负责首页发出第一条消息后的狐狸演出图层：贴着输入框一起移到对话页底部，
// 把反应完整演完再钻到输入框后面离开；不推迟发送、不占布局、不拦鼠标，正文快碰到它时提前收尾。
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

func (a *view) buildSendFarewellPixelFox(
	pc paneComposer,
	pal ui.Reader[theme.Palette],
	cardRef *ui.Element,
	aboveSize ui.Reader[ui.Size],
	auxSize ui.Reader[ui.Size],
	inputSig *ui.Signal[string],
) {
	ps := a.app.PaneScopeFor(pc.cp)
	if ps == nil {
		return
	}
	rt := ensureWelcomeFoxRuntime(ps)
	ui.Box().Key(pc.scoped("send-farewell-pixel-fox-host")).Style(
		s.Position(s.Absolute),
		s.Left(0),
		s.Right(0),
		s.Top(s.Offset(-welcomeFoxLayerHeight)),
		s.Height(welcomeFoxLayerHeight+welcomeFoxLayerPadBottom),
		s.ZIndex(2),
	).IgnoreInput(true).Children(func() {
		ui.Show(rt.farewellActiveSig.Get, func() {
			a.mountSendFarewellFoxLayer(pc, pal, cardRef, rt, sendFarewellBlockers{
				above: aboveSize, aux: auxSize, input: inputSig,
			})
		})
	})
}

// sendFarewellBlockers 汇总会让狐狸提前收尾的输入框周边状态。
type sendFarewellBlockers struct {
	above ui.Reader[ui.Size]
	aux   ui.Reader[ui.Size]
	input *ui.Signal[string]
}

// sendFarewellCrowded 判断输入框上方是否已经没有狐狸的位置：弹出了卡片或补全浮层，或正文底边快碰到它。
func (a *view) sendFarewellCrowded(pc paneComposer, b sendFarewellBlockers, cardRect ui.Rect) bool {
	if pc.ac != nil && pc.ac.Open {
		return true
	}
	if b.above.Peek().Height > 0.5 || b.aux.Peek().Height > 0.5 {
		return true
	}
	// 输入框还在往下飞时位置没定，等落定再量。
	if pc.draft.ComposerFlightActive || cardRect.W <= 0 {
		return false
	}
	vp := a.app.TranscriptViewportFor(pc.cp, a.app.ViewForPane(pc.cp))
	return vp != nil && vp.ContentBottomY > cardRect.Y-welcomeFoxSendMessageGap
}

// farewellFox 是一次正在演出的发送反应：狐狸贴着输入框演完再离开。
type farewellFox struct {
	a        *view
	pc       paneComposer
	pal      ui.Reader[theme.Palette]
	cardRef  *ui.Element
	rt       *welcomeFoxRuntime
	ctrl     *pixelfox.Controller
	blockers sendFarewellBlockers
	reduced  bool

	el         ui.Element
	alphaSig   *ui.Signal[float32]
	paintedSig uint64
	lastTick   time.Time
	frameLoop  *ui.FrameLoop
	cancelEnd  func()
}

func (a *view) mountSendFarewellFoxLayer(
	pc paneComposer,
	pal ui.Reader[theme.Palette],
	cardRef *ui.Element,
	rt *welcomeFoxRuntime,
	blockers sendFarewellBlockers,
) {
	c := ui.Current()
	now := c.Now()
	if rt == nil || rt.ctrl == nil || !rt.farewellArmed || !ui.Untrack(a.app.Prefs.HomePixelFoxEnabled) {
		clearWelcomeFoxFarewellInBuild(c, rt)
		return
	}
	f := &farewellFox{a: a, pc: pc, pal: pal, cardRef: cardRef, rt: rt, ctrl: rt.ctrl, blockers: blockers, lastTick: now}
	if !f.beginOrResume(now) {
		f.ctrl.ResetToRestSeat()
		clearWelcomeFoxFarewellInBuild(c, rt)
		return
	}
	f.alphaSig = ui.NewSignal(float32(1))
	f.el = ui.Box().Key(pc.scoped("send-farewell-pixel-fox")).Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		ui.LiveOpacity(f.alphaSig),
	).IgnoreInput(true).Draw(f.draw)
	f.watch()
	recordWelcomeFoxTrace(f.ctrl, 1)
	if !f.reduced {
		f.frameLoop = ui.OnFrame(func(fr ui.Frame) bool { return f.advance(fr.Now) })
	}
	// 窗口被完全遮住时没有逐帧回调，由定时兜底收场，不留残影。
	f.cancelEnd = c.After(max(rt.farewellUntil.Sub(now), 16*time.Millisecond), func() {
		f.cancelEnd = nil
		f.finish()
	})
	ui.OnCleanup(f.stop)
}

// currentView 返回窗格当前的会话。新对话先挂在没有编号的草稿上、稍后才拿到正式编号，所以按会话对象认人，不比编号。
func (f *farewellFox) currentView() *state.SessionView { return f.a.app.ViewForPane(f.pc.cp) }

// beginOrResume 首次挂载时定下演出时长；图层中途重建时接着演，已过时或换了会话则返回 false。
func (f *farewellFox) beginOrResume(now time.Time) bool {
	rt, view := f.rt, f.currentView()
	if rt.farewellStart.IsZero() {
		rt.farewellReduced = rt.farewellReduced || ui.Untrack(f.a.app.ReduceMotion) || f.pal.Peek().Reduced
		dur := time.Duration(pixelfox.SendShowMaxSec * float64(time.Second))
		if rt.farewellReduced {
			dur = welcomeFoxSendReducedDur
		}
		rt.farewellStart = now
		rt.farewellUntil = now.Add(dur)
		rt.farewellView = view
	} else if !now.Before(rt.farewellUntil) || rt.farewellView != view {
		return false
	}
	f.reduced = rt.farewellReduced
	f.ctrl.SetReducedMotion(f.reduced)
	return true
}

func (f *farewellFox) crowded() bool {
	var card ui.Rect
	if f.cardRef.Valid() {
		card = f.cardRef.Bounds()
	}
	return f.a.sendFarewellCrowded(f.pc, f.blockers, card)
}

func (f *farewellFox) stop() {
	if f.frameLoop != nil {
		f.frameLoop.Stop()
	}
	cancelFoxTimer(&f.cancelEnd)
}

func (f *farewellFox) finish() {
	f.stop()
	if !f.rt.farewellArmed {
		return
	}
	f.rt.alpha = 0
	f.alphaSig.Set(0)
	f.ctrl.ResetToRestSeat()
	clearWelcomeFoxFarewell(f.rt)
}

func (f *farewellFox) draw(p *ui.Painter, bounds ui.Rect) {
	// 切会话的通知可能晚于这一帧到达，这里再核对一次，保证别的会话里一帧都不出现。
	if !f.rt.farewellArmed || f.rt.farewellView != f.currentView() || !ui.Untrack(f.a.app.Prefs.HomePixelFoxEnabled) {
		return
	}
	if f.reduced && f.crowded() {
		return
	}
	// 输入框飞行时整棵子树一起平移，cardRef.Bounds() 已含这段位移；这里只能用图层自己的坐标，否则位移会算两遍。
	card := ui.Rect{X: bounds.X, Y: bounds.Y + welcomeFoxLayerHeight, W: bounds.W, H: 86}
	layout, _ := computeWelcomeFoxLayout(card, ui.Rect{}, ui.Rect{}, float64(p.Scale()))
	f.ctrl.SetLayout(layout)
	dark := f.pal.Peek().DarkMix > 0.5
	pixelfox.Draw(p, f.ctrl, float32(layout.SeatX()), float32(layout.CompY), float32(layout.CellSize), p.Scale(), dark)
}

func (f *farewellFox) advance(now time.Time) bool {
	dt := math.Min(math.Max(0, now.Sub(f.lastTick).Seconds()), welcomeFoxMaxCatchupSec)
	f.lastTick = now
	if f.crowded() {
		f.ctrl.LeaveSendShow()
	}
	stepFox(f.ctrl, dt)
	recordWelcomeFoxTrace(f.ctrl, 1)
	if f.ctrl.SendShowDone() {
		f.finish()
		return false
	}
	if sig := f.ctrl.VisualSignature(); sig != f.paintedSig && f.el.Valid() {
		f.paintedSig = sig
		f.el.Repaint()
	}
	return true
}

func (f *farewellFox) watch() {
	// 关掉设置开关或切到别的会话时立即消失，不演收尾。
	type presence struct {
		enabled bool
		view    *state.SessionView
	}
	watchChange(func() presence {
		_, _ = f.a.app.WatchStageNav(), f.a.app.WatchViewsRev()
		return presence{enabled: f.a.app.Prefs.HomePixelFoxEnabled(), view: f.currentView()}
	}, func(cur, _ presence) {
		if !cur.enabled || cur.view != f.rt.farewellView {
			f.finish()
		}
	})
	// 用户接着打字时提前收尾；减弱动态效果下没有收尾动作，直接撤掉。
	watchChange(func() [2]string {
		return [2]string{f.blockers.input.Get(), f.pc.draft.ComposerField.WatchPreedit()}
	}, func(cur, _ [2]string) {
		if cur[0] == "" && cur[1] == "" {
			return
		}
		if f.reduced {
			f.finish()
			return
		}
		f.ctrl.LeaveSendShow()
	})
}
