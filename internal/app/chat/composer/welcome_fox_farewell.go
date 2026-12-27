// welcome_fox_farewell.go 负责首页发出第一条消息后的狐狸演出图层：贴着输入框一起移到对话页底部，
// 把反应完整演完再钻到输入框后面离开；不推迟发送、不占布局、不拦鼠标，正文快碰到它时提前收尾。
package composer

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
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

func (a *view) mountSendFarewellFoxLayer(
	pc paneComposer,
	pal ui.Reader[theme.Palette],
	cardRef *ui.Element,
	rt *welcomeFoxRuntime,
	blockers sendFarewellBlockers,
) {
	c := ui.Current()
	now := c.Now()
	if rt == nil || rt.ctrl == nil || !rt.farewellArmed || !a.app.Prefs.HomePixelFoxEnabled() {
		clearWelcomeFoxFarewellInBuild(c, rt)
		return
	}
	ctrl := rt.ctrl
	// 新对话先挂在没有编号的草稿上、稍后才拿到正式编号，所以按会话对象认人，不比编号。
	currentView := func() *state.SessionView { return a.app.ViewForPane(pc.cp) }
	view := currentView()
	if rt.farewellStart.IsZero() {
		rt.farewellReduced = rt.farewellReduced || a.app.ReduceMotion() || pal.Peek().Reduced
		dur := time.Duration(pixelfox.SendShowMaxSec * float64(time.Second))
		if rt.farewellReduced {
			dur = welcomeFoxSendReducedDur
		}
		rt.farewellStart = now
		rt.farewellUntil = now.Add(dur)
		rt.farewellView = view
	} else if !now.Before(rt.farewellUntil) || rt.farewellView != view {
		ctrl.ResetToRestSeat()
		clearWelcomeFoxFarewellInBuild(c, rt)
		return
	}
	reduced := rt.farewellReduced
	ctrl.SetReducedMotion(reduced)

	alphaSig := ui.NewSignal(float32(1))
	lastTick := now
	lastVisualSig := uint64(0)
	var foxEl ui.Element
	var frameLoop *ui.FrameLoop
	var endCancel func()

	finishFarewell := func() {
		if frameLoop != nil {
			frameLoop.Stop()
		}
		if endCancel != nil {
			endCancel()
			endCancel = nil
		}
		if !rt.farewellArmed {
			return
		}
		rt.alpha = 0
		alphaSig.Set(0)
		ctrl.ResetToRestSeat()
		clearWelcomeFoxFarewell(rt)
	}

	readCard := func() ui.Rect {
		if cardRef != nil && cardRef.Valid() {
			return cardRef.Bounds()
		}
		return ui.Rect{}
	}

	foxEl = ui.Box().Key(pc.scoped("send-farewell-pixel-fox")).Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		ui.LiveOpacity(alphaSig),
	).IgnoreInput(true).Draw(func(p *ui.Painter, bounds ui.Rect) {
		// 切会话的通知可能晚于这一帧到达，这里再核对一次，保证别的会话里一帧都不出现。
		if !rt.farewellArmed || rt.farewellView != currentView() || !a.app.Prefs.HomePixelFoxEnabled() {
			return
		}
		if reduced && a.sendFarewellCrowded(pc, blockers, readCard()) {
			return
		}
		// 输入框飞行时整棵子树一起平移，cardRef.Bounds() 已含这段位移；这里只能用图层自己的坐标，否则位移会算两遍。
		card := ui.Rect{X: bounds.X, Y: bounds.Y + welcomeFoxLayerHeight, W: bounds.W, H: 86}
		layout, _ := computeWelcomeFoxLayout(card, ui.Rect{}, ui.Rect{}, float64(p.Scale()))
		ctrl.SetLayout(layout)
		dark := pal.Peek().DarkMix > 0.5
		pixelfox.Draw(p, ctrl, float32(layout.SeatX()), float32(layout.CompY), float32(layout.CellSize), p.Scale(), dark)
	})

	// 关掉设置开关或切到别的会话时立即消失，不演收尾。
	type presence struct {
		enabled bool
		view    *state.SessionView
	}
	firstPresenceWatch := true
	ui.Watch(func() presence {
		a.watchDomains(kit.DomainSettings, kit.DomainChat, kit.DomainLayout)
		_ = a.app.SettingsSignals().HomePixelFox.Get()
		return presence{enabled: a.app.Prefs.HomePixelFoxEnabled(), view: currentView()}
	}, func(cur, _ presence) {
		if firstPresenceWatch {
			firstPresenceWatch = false
			return
		}
		if !cur.enabled || cur.view != rt.farewellView {
			finishFarewell()
		}
	})

	// 用户接着打字时提前收尾；减弱动态效果下没有收尾动作，直接撤掉。
	firstTypingWatch := true
	ui.Watch(func() [2]string {
		return [2]string{blockers.input.Get(), pc.draft.ComposerField.WatchPreedit()}
	}, func(cur, _ [2]string) {
		if firstTypingWatch {
			firstTypingWatch = false
			return
		}
		if cur[0] == "" && cur[1] == "" {
			return
		}
		if reduced {
			finishFarewell()
			return
		}
		ctrl.LeaveSendShow()
	})

	recordWelcomeFoxTrace(ctrl, 1)
	if !reduced {
		frameLoop = ui.OnFrame(func(f ui.Frame) bool {
			dt := math.Min(math.Max(0, f.Now.Sub(lastTick).Seconds()), welcomeFoxMaxCatchupSec)
			lastTick = f.Now
			if a.sendFarewellCrowded(pc, blockers, readCard()) {
				ctrl.LeaveSendShow()
			}
			for dt > 0 {
				chunk := math.Min(dt, welcomeFoxMaxStepSec)
				ctrl.Step(chunk)
				dt -= chunk
			}
			recordWelcomeFoxTrace(ctrl, 1)
			if ctrl.SendShowDone() {
				finishFarewell()
				return false
			}
			if sig := ctrl.VisualSignature(); sig != lastVisualSig && foxEl.Valid() {
				lastVisualSig = sig
				foxEl.Repaint()
			}
			return true
		})
	}
	// 窗口被完全遮住时没有逐帧回调，由定时兜底收场，不留残影。
	endCancel = c.After(max(rt.farewellUntil.Sub(now), 16*time.Millisecond), func() {
		endCancel = nil
		finishFarewell()
	})

	ui.OnCleanup(func() {
		if frameLoop != nil {
			frameLoop.Stop()
		}
		if endCancel != nil {
			endCancel()
		}
	})
}
