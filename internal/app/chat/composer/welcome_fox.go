// welcome_fox.go 负责将像素狐狸无布局侵入地挂载到首页输入框上沿右端，处理响应式避让、裁剪防穿透、灵性交互与静止零重绘调度。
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

func (a *view) buildWelcomePixelFox(
	pc paneComposer,
	pal ui.Reader[theme.Palette],
	cardRef *ui.Element,
	aboveRef *ui.Element,
	aboveSize ui.Reader[ui.Size],
	auxSize ui.Reader[ui.Size],
	inputSig *ui.Signal[string],
	inputFocusedSig *ui.Signal[bool],
) {
	c := ui.Current()
	win := a.app.WindowForPane(pc.cp)
	ps := a.app.PaneScopeFor(pc.cp)
	rt := ensureWelcomeFoxRuntime(ps)
	if rt.farewellArmed || !rt.farewellUntil.IsZero() {
		clearWelcomeFoxFarewellInBuild(c, rt)
		rt.ctrl.ResetToRestSeat()
	}
	ctrl := rt.ctrl
	readRed := a.reducedReader(pal)
	scaleReader := c.Scale()
	lastScale := float64(1)
	if scaleReader != nil {
		if sc := float64(scaleReader.Peek()); sc > 0 {
			lastScale = sc
		}
	}

	isActiveMemo := ui.NewMemo(func() bool {
		a.watchDomains(kit.DomainLayout, kit.DomainChat, kit.DomainComposer, kit.DomainOverlays)
		return a.app.IsActivePane(pc.cp)
	})
	aboveBlockedMemo := ui.NewMemo(func() bool {
		a.watchDomains(kit.DomainOverlays, kit.DomainComposer, kit.DomainChat, kit.DomainLayout)
		if pc.ac != nil && pc.ac.Open {
			return true
		}
		if aboveSize != nil && aboveSize.Get().Height > 0.5 {
			return true
		}
		if auxSize != nil && auxSize.Get().Height > 0.5 {
			return true
		}
		return false
	})

	introSuppressMemo := ui.NewMemo(func() bool {
		a.watchDomains(kit.DomainOverlays)
		return win != nil && win.IntroSuppressWelcomeFox
	})
	introLandingMemo := ui.NewMemo(func() uint64 {
		a.watchDomains(kit.DomainOverlays)
		if win == nil {
			return 0
		}
		return win.IntroLandingGen
	})
	introFadeDoneMemo := ui.NewMemo(func() uint64 {
		a.watchDomains(kit.DomainOverlays)
		if win == nil {
			return 0
		}
		return win.IntroFadeDoneGen
	})

	// 监听侧栏悬停详情卡或应用级浮层展示状态：浮层打开期间暂停首页狐狸后台定时唤醒，避免多余帧开销。
	hoverCardOpenMemo := ui.NewMemo(func() bool {
		if win == nil {
			return false
		}
		return win.OverlaySignals().HoverCardKind.Get() != state.HoverCardNone
	})
	homeFoxEnabledMemo := ui.NewMemo(func() bool {
		a.watchDomains(kit.DomainSettings)
		if a.app == nil {
			return true
		}
		_ = a.app.SettingsSignals().HomePixelFox.Get()
		return a.app.Prefs.HomePixelFoxEnabled()
	})
	reducedMemo := ui.NewMemo(func() bool {
		a.watchDomains(kit.DomainTheme, kit.DomainSettings)
		pRed := pal.Get().Reduced
		return (a.app != nil && a.app.ReduceMotion()) || pRed
	})
	ctrl.SetReducedMotion(ui.Untrack(reducedMemo.Get))
	isPaused := func() bool {
		return reducedMemo.Peek() || hoverCardOpenMemo.Peek()
	}

	narrowBlockedSig := ui.NewSignal(false)

	yieldAlpha := float64(1)
	if !ui.Untrack(isActiveMemo.Get) || ui.Untrack(aboveBlockedMemo.Get) || ui.Untrack(introSuppressMemo.Get) || !ui.Untrack(homeFoxEnabledMemo.Get) {
		yieldAlpha = 0
	}
	rt.alpha = yieldAlpha
	yieldAlphaSig := ui.NewSignal(float32(yieldAlpha))

	var foxEl ui.Element
	lastCardRect := ui.Rect{}
	lastVisualSig := uint64(0)
	lastVisualAlpha := float32(-1)
	lastTick := c.Now()
	mounted := false
	var wakeCancel func()
	var activeFallbackCancel func()
	var reducedRestoreCancel func()
	var frameLoop *ui.FrameLoop

	resolveCardRect := func(bounds ui.Rect) ui.Rect {
		if cardRef != nil && cardRef.Valid() {
			if r := cardRef.Bounds(); r.W > 0 {
				return r
			}
		}
		if bounds.W > 0 {
			return ui.Rect{X: bounds.X, Y: bounds.Y + welcomeFoxLayerHeight, W: bounds.W, H: 86}
		}
		return lastCardRect
	}

	readAvoidRects := func() (greet, sub ui.Rect) {
		if ps == nil {
			return
		}
		if ps.WelcomeGreetingEl.Valid() {
			greet = ps.WelcomeGreetingEl.Bounds()
		}
		if ps.WelcomeSublineEl.Valid() {
			sub = ps.WelcomeSublineEl.Bounds()
		}
		return greet, sub
	}

	syncLayoutFromCard := func(bounds ui.Rect, scaleOverride float64, writeSig bool) (pixelfox.Layout, bool) {
		cardRect := resolveCardRect(bounds)
		if cardRect.W > 0 {
			lastCardRect = cardRect
		}
		sc := lastScale
		if scaleOverride > 0 {
			sc = scaleOverride
			lastScale = sc
		} else if scaleReader != nil {
			if cur := float64(scaleReader.Peek()); cur > 0 {
				sc = cur
				lastScale = sc
			}
		}
		greet, sub := readAvoidRects()
		layout, blocked := computeWelcomeFoxLayout(cardRect, greet, sub, sc)
		if cardRect.W > 0 {
			ctrl.SetLayout(layout)
			if ps != nil {
				ps.WelcomeFoxSeatX = layout.SeatX()
				ps.WelcomeFoxSeatY = layout.CompY
				ps.WelcomeFoxCellSize = pixelfox.EffectiveCellSize(layout.CellSize, sc)
				ps.WelcomeFoxSeatValid = true
			}
		}
		if writeSig {
			if narrowBlockedSig.Peek() != blocked {
				narrowBlockedSig.Set(blocked)
			}
		} else if narrowBlockedSig.Peek() != blocked {
			// Draw 回调内严禁同步写信号，交由 c.Post 在帧外同步以唤醒或停钟。
			nextBlocked := blocked
			c.Post(func() {
				if narrowBlockedSig.Peek() != nextBlocked {
					narrowBlockedSig.Set(nextBlocked)
				}
			})
		}
		return layout, blocked
	}

	isSuppressed := func() bool {
		return !isActiveMemo.Peek() || aboveBlockedMemo.Peek() || narrowBlockedSig.Peek() || introSuppressMemo.Peek() || !homeFoxEnabledMemo.Peek()
	}

	targetAlpha := func() float64 {
		if isSuppressed() {
			return 0
		}
		return 1
	}

	fadePending := func() bool {
		return math.Abs(yieldAlpha-targetAlpha()) > 0.005
	}

	cancelTimer := func(fn *func()) {
		if *fn != nil {
			(*fn)()
			*fn = nil
		}
	}
	stepChunks := func(dt float64) {
		for dt > 0 {
			chunk := math.Min(dt, welcomeFoxMaxStepSec)
			ctrl.Step(chunk)
			dt -= chunk
		}
	}

	repaintIfChanged := func() {
		if !foxEl.Valid() {
			return
		}
		curSig := ctrl.VisualSignature()
		curAlpha := float32(yieldAlpha)
		if curSig != lastVisualSig || math.Abs(float64(curAlpha-lastVisualAlpha)) > 0.002 {
			lastVisualSig = curSig
			lastVisualAlpha = curAlpha
			foxEl.Repaint()
		}
	}

	var scheduleWake func()
	var armActiveFallback func(delay time.Duration)

	advanceBy := func(now time.Time) bool {
		totalDT := now.Sub(lastTick).Seconds()
		lastTick = now
		if totalDT < 0 {
			totalDT = 0
		}
		if totalDT > welcomeFoxMaxCatchupSec {
			totalDT = welcomeFoxMaxCatchupSec
		}
		if cardRef != nil && cardRef.Valid() {
			syncLayoutFromCard(foxEl.Bounds(), 0, true)
		}

		reduced := ui.Untrack(readRed)
		tgt := targetAlpha()
		if reduced {
			yieldAlpha = tgt
		} else if totalDT > 0 && math.Abs(yieldAlpha-tgt) > 0.001 {
			step := totalDT / welcomeFoxYieldFadeDur
			if tgt > yieldAlpha {
				yieldAlpha = math.Min(tgt, yieldAlpha+step)
			} else {
				yieldAlpha = math.Max(tgt, yieldAlpha-step)
			}
		}
		rt.alpha = yieldAlpha
		if math.Abs(float64(yieldAlphaSig.Peek())-yieldAlpha) > 0.002 {
			yieldAlphaSig.Set(float32(yieldAlpha))
		}

		// 完全隐藏且保持抑制态时彻底停钟，零后台步进。
		if yieldAlpha <= 0.001 && tgt == 0 {
			cancelTimer(&activeFallbackCancel)
			repaintIfChanged()
			recordWelcomeFoxTrace(ctrl, yieldAlpha)
			return false
		}

		// 隐藏窗口无持续 VSync 或抓帧耗时较长时按 <=50ms 分块补齐，避免丢失真实流逝时间导致时钟滞后。
		stepChunks(totalDT)
		repaintIfChanged()
		recordWelcomeFoxTrace(ctrl, yieldAlpha)
		if ctrl.NeedsContinuousFrame() || fadePending() {
			return true
		}
		cancelTimer(&activeFallbackCancel)
		scheduleWake()
		return false
	}

	armActiveFallback = func(delay time.Duration) {
		cancelTimer(&activeFallbackCancel)
		activeFallbackCancel = c.After(delay, func() {
			activeFallbackCancel = nil
			if !frameLoop.Running() || (isSuppressed() && yieldAlpha <= 0.001) {
				return
			}
			now := c.Now()
			// 若正常可见窗口的 VSync 正在驱动 OnFrame，则不抢帧，仅在 33ms 后复查。
			if now.Sub(lastTick) < 28*time.Millisecond {
				armActiveFallback(33 * time.Millisecond)
				return
			}
			if advanceBy(now) {
				armActiveFallback(33 * time.Millisecond)
				return
			}
			frameLoop.Stop()
		})
	}

	startActiveLoop := func() {
		cancelTimer(&wakeCancel)
		if isPaused() {
			frameLoop.Stop()
			cancelTimer(&activeFallbackCancel)
			return
		}
		lastTick = c.Now()
		frameLoop.Start()
		armActiveFallback(36 * time.Millisecond)
	}
	rt.wakeLoop = startActiveLoop

	scheduleWake = func() {
		cancelTimer(&wakeCancel)
		cancelTimer(&activeFallbackCancel)
		if isPaused() || (isSuppressed() && yieldAlpha <= 0.001) {
			return
		}
		d := max(time.Duration(ctrl.NextWakeDelay()*float64(time.Second)), 16*time.Millisecond)
		wakeCancel = c.After(d, func() {
			wakeCancel = nil
			if isSuppressed() && yieldAlpha <= 0.001 {
				return
			}
			now := c.Now()
			dt := math.Max(0, now.Sub(lastTick).Seconds())
			lastTick = now
			// 定时唤醒跨越静坐间歇期时按真实流逝时间推进一步（避免加速时钟丢时间）。
			stepChunks(dt)
			repaintIfChanged()
			recordWelcomeFoxTrace(ctrl, yieldAlpha)
			if ctrl.NeedsContinuousFrame() || fadePending() {
				startActiveLoop()
				return
			}
			scheduleWake()
		})
	}

	scheduleReducedRestore := func(delay time.Duration) {
		cancelTimer(&reducedRestoreCancel)
		reducedRestoreCancel = c.After(delay, func() {
			reducedRestoreCancel = nil
			if !reducedMemo.Peek() || isSuppressed() {
				return
			}
			ctrl.RestoreReducedPose()
			repaintIfChanged()
			recordWelcomeFoxTrace(ctrl, yieldAlpha)
		})
	}

	frameLoop = ui.OnFrame(func(f ui.Frame) bool {
		return advanceBy(f.Now)
	})
	frameLoop.Stop()

	foxEl = ui.Box().Key(pc.scoped("welcome-pixel-fox")).Style(
		s.Position(s.Absolute),
		s.Left(0),
		s.Right(0),
		s.Top(s.Offset(-welcomeFoxLayerHeight)),
		s.Height(welcomeFoxLayerHeight+welcomeFoxLayerPadBottom),
		s.ZIndex(2),
		ui.LiveOpacity(yieldAlphaSig),
	).HitTest(func(x, y float32, _ ui.Rect) bool {
		if isSuppressed() || yieldAlpha < 0.25 {
			return false
		}
		return ctrl.HitTest(float64(x), float64(y))
	}).OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind != ui.PointerPress || ev.Button != 0 {
			return
		}
		if isSuppressed() || yieldAlpha < 0.25 {
			return
		}
		if ctrl.ClickAt(float64(ev.Window.X), float64(ev.Window.Y)) {
			repaintIfChanged()
			recordWelcomeFoxTrace(ctrl, yieldAlpha)
			if reducedMemo.Peek() {
				scheduleReducedRestore(welcomeFoxReducedSwapRestoreDur)
				return
			}
			startActiveLoop()
		}
	}).Draw(func(p *ui.Painter, bounds ui.Rect) {
		if !isActiveMemo.Peek() || !homeFoxEnabledMemo.Peek() || yieldAlpha <= 0.001 {
			return
		}
		layout, blocked := syncLayoutFromCard(bounds, float64(p.Scale()), false)
		if blocked || (aboveBlockedMemo.Peek() && yieldAlpha <= 0.001) {
			return
		}
		dark := pal.Peek().DarkMix > 0.5
		drawFox := func() {
			pixelfox.Draw(p, ctrl, float32(layout.SeatX()), float32(layout.CompY), float32(layout.CellSize), p.Scale(), dark)
		}
		notifyPainted := func() {
			// 仅当首页像素狐狸已满不透明度真实绘出至少一帧后，才通知开场透明层开始淡出，防止重影或瞬隐。
			if win != nil && win.OnIntroHomeFoxPainted != nil && yieldAlpha >= 0.99 && yieldAlphaSig.Peek() >= 0.99 {
				cb := win.OnIntroHomeFoxPainted
				win.OnIntroHomeFoxPainted = nil
				cb()
			}
		}
		if clipTop := resolveWelcomeFoxOverlayClipTop(aboveRef, pc.ac != nil && pc.ac.Open, lastCardRect); clipTop > bounds.Y {
			bottom := bounds.Y + bounds.H
			if clipTop >= bottom {
				return
			}
			p.Clip(ui.Rect{X: bounds.X, Y: clipTop, W: bounds.W, H: bottom - clipTop}, 0, drawFox)
			notifyPainted()
			return
		}
		drawFox()
		notifyPainted()
	})

	// 监听活动窗格、上方内容让位、窄屏宽距阻挡、3D 开场抑制与设置开关变化，任意解除都能从停钟态自动唤醒。
	firstSuppressWatch := true
	ui.Watch(func() [5]bool {
		return [5]bool{isActiveMemo.Get(), aboveBlockedMemo.Get(), narrowBlockedSig.Get(), introSuppressMemo.Get(), homeFoxEnabledMemo.Get()}
	}, func(cur, prev [5]bool) {
		if firstSuppressWatch {
			firstSuppressWatch = false
			return
		}
		introToggled := cur[3] != prev[3]
		prefToggled := cur[4] != prev[4]
		if prefToggled {
			clearWelcomeFoxFarewell(rt)
			if cur[4] {
				// 设置重新开启时直接稳坐原位，不重放 3D 开场。
				ctrl.ResetToRestSeat()
			}
		}
		if ui.Untrack(readRed) || introToggled || prefToggled {
			tgt := targetAlpha()
			yieldAlpha = tgt
			rt.alpha = tgt
			yieldAlphaSig.Set(float32(tgt))
			if foxEl.Valid() {
				foxEl.Repaint()
			}
			recordWelcomeFoxTrace(ctrl, yieldAlpha)
			if tgt == 0 {
				frameLoop.Stop()
				cancelTimer(&wakeCancel)
				cancelTimer(&activeFallbackCancel)
				cancelTimer(&reducedRestoreCancel)
			} else if !isPaused() {
				if ctrl.NeedsContinuousFrame() {
					startActiveLoop()
				} else {
					lastTick = c.Now()
					scheduleWake()
				}
			}
			return
		}
		startActiveLoop()
	})

	// 监听 3D 开场落地与淡出完成世代递增：落地前锁 RestPose 100% 不透明，淡出完释放坐姿接日常灵性。
	bindWelcomeFoxIntroSync(
		c, ctrl, rt, &foxEl, &yieldAlpha, yieldAlphaSig, &lastTick,
		introSuppressMemo, introLandingMemo, introFadeDoneMemo,
		isSuppressed, targetAlpha, fadePending, startActiveLoop, scheduleWake,
	)

	// 监听主题切换时立即重绘以切换尘粒明暗配色。
	firstDarkWatch := true
	ui.Watch(func() bool { return pal.Get().DarkMix > 0.5 }, func(_, _ bool) {
		if firstDarkWatch {
			firstDarkWatch = false
			return
		}
		if foxEl.Valid() {
			foxEl.Repaint()
		}
	})

	// 监听减弱动态效果与侧栏悬停卡热切换：开启减弱动态效果时切入静态换姿模式并停掉连续帧循环。
	firstPauseWatch := true
	ui.Watch(func() [2]bool {
		return [2]bool{reducedMemo.Get(), hoverCardOpenMemo.Get()}
	}, func(cur, _ [2]bool) {
		if firstPauseWatch {
			firstPauseWatch = false
			return
		}
		ctrl.SetReducedMotion(cur[0])
		if cur[0] || cur[1] {
			frameLoop.Stop()
			cancelTimer(&wakeCancel)
			cancelTimer(&activeFallbackCancel)
			if !cur[0] {
				cancelTimer(&reducedRestoreCancel)
			}
			if cur[0] {
				tgt := targetAlpha()
				yieldAlpha = tgt
				rt.alpha = tgt
				yieldAlphaSig.Set(float32(tgt))
				if foxEl.Valid() {
					foxEl.Repaint()
				}
				recordWelcomeFoxTrace(ctrl, yieldAlpha)
			}
			return
		}
		cancelTimer(&reducedRestoreCancel)
		if !isSuppressed() && yieldAlpha > 0.001 {
			lastTick = c.Now()
			if ctrl.NeedsContinuousFrame() || fadePending() {
				startActiveLoop()
			} else {
				scheduleWake()
			}
		}
	})

	// 监听屏幕缩放变化（如在 1x 与 Retina 2x 屏幕间拖动窗口）时立即同步实际格宽与空隙。
	if scaleReader != nil {
		firstScaleWatch := true
		ui.Watch(func() float32 { return scaleReader.Get() }, func(cur, _ float32) {
			if firstScaleWatch {
				firstScaleWatch = false
				return
			}
			if cur > 0 {
				lastScale = float64(cur)
			}
			if foxEl.Valid() {
				syncLayoutFromCard(foxEl.Bounds(), float64(cur), true)
				foxEl.Repaint()
			}
		})
	}

	// 监听本窗口指针移动以驱动眼睛先动、头慢半拍跟随（减弱动态效果下仅静态换姿，零连续帧）。
	unregPtr := func() {}
	if win != nil {
		unregPtr = win.RegisterPointerMoveObserver(func(wx, wy float32) {
			if isSuppressed() {
				return
			}
			ctrl.SetMouse(float64(wx), float64(wy))
			if reducedMemo.Peek() {
				repaintIfChanged()
				recordWelcomeFoxTrace(ctrl, yieldAlpha)
				return
			}
			recordWelcomeFoxTrace(ctrl, yieldAlpha)
			startActiveLoop()
		})
	}

	// 监听首页输入框打字与输入法预编辑变化，低头看向光标附近（减弱动态效果下静态换姿并在停打后归位）。
	if !pc.cp.Child.ComposerDisabled && inputSig != nil {
		firstTypingWatch := true
		ui.Watch(func() [2]string {
			return [2]string{inputSig.Get(), pc.draft.ComposerField.WatchPreedit()}
		}, func(cur, prev [2]string) {
			if firstTypingWatch {
				firstTypingWatch = false
				return
			}
			if cur == prev || isSuppressed() {
				return
			}
			if cur[0] == "" && cur[1] == "" {
				ctrl.SetTyping(false, 0)
				if reducedMemo.Peek() {
					cancelTimer(&reducedRestoreCancel)
					repaintIfChanged()
					recordWelcomeFoxTrace(ctrl, yieldAlpha)
				}
				return
			}
			if !inputFocusedSig.Peek() && (pc.inputEl == nil || !pc.inputEl.Valid() || !pc.inputEl.Focused()) {
				return
			}
			caretW := resolveTypingCaretWidth(pc, lastCardRect)
			ctrl.SetTyping(true, caretW)
			if reducedMemo.Peek() {
				repaintIfChanged()
				recordWelcomeFoxTrace(ctrl, yieldAlpha)
				scheduleReducedRestore(welcomeFoxReducedTypingIdleDur)
				return
			}
			recordWelcomeFoxTrace(ctrl, yieldAlpha)
			startActiveLoop()
		})
	}

	// 每帧排版完成后同步真实卡片与问候语 Bounds（窗口缩放、侧栏开合、分屏或语言切换自动更新窄屏阻挡）；
	// 仅首次挂载初始化透明度与唤醒调度，静置时无帧渲染零开销。
	ui.AfterFrame(func() {
		if !foxEl.Valid() {
			return
		}
		prevCard := lastCardRect
		_, blocked := syncLayoutFromCard(foxEl.Bounds(), 0, true)
		if !mounted {
			mounted = true
			lastTick = c.Now()
			if isSuppressed() {
				yieldAlpha = 0
				rt.alpha = 0
				yieldAlphaSig.Set(0)
				recordWelcomeFoxTrace(ctrl, yieldAlpha)
				return
			}
			recordWelcomeFoxTrace(ctrl, yieldAlpha)
			if ctrl.NeedsContinuousFrame() || fadePending() {
				startActiveLoop()
			} else {
				scheduleWake()
			}
			return
		}
		if !blocked && lastCardRect != prevCard && yieldAlpha > 0.001 {
			foxEl.Repaint()
		}
	})

	ui.OnCleanup(func() {
		frameLoop.Stop()
		cancelTimer(&wakeCancel)
		cancelTimer(&activeFallbackCancel)
		cancelTimer(&reducedRestoreCancel)
		unregPtr()
	})
}
