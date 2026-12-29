// scrubber.go 渲染 Satin 视频播放器的纯 GPU 进度条、悬停时间提示气泡与左侧展开音量滑条。
package videoplayer

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

func buildScrubber(key string, ctrl *Controller, readReduced func() bool) {
	hasDurMemo := ui.NewMemo(func() bool { return ctrl.durSig.Get() > 0 })
	activeMemo := ui.NewMemo(func() bool {
		return hasDurMemo.Get() && (ctrl.scrubHoverSig.Get() || ctrl.scrubbingSig.Get())
	})
	trackHAnim := theme.AnimateToOrJump(func() float32 {
		if activeMemo.Get() {
			return scrubTrackHoverH
		}
		return scrubTrackH
	}, ui.Animation{Duration: scrubAnimDur, Ease: motion.EaseOut}, readReduced)
	knobScaleAnim := theme.AnimateToOrJump(func() float32 {
		if activeMemo.Get() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: scrubAnimDur, Ease: motion.EaseOutStrong}, readReduced)
	tipAlphaAnim := theme.AnimateToOrJump(func() float32 {
		if activeMemo.Get() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 120 * time.Millisecond, Ease: motion.EaseOut}, readReduced)

	var scrubEl ui.Element
	scrubEl = ui.Box().Key(key).Ref(&scrubEl).Style(
		s.Grow(1), s.MinWidth(40), s.Height(scrubHitH), s.Margin(0, 4),
		s.Cursor(func() s.CursorShape {
			if hasDurMemo.Get() {
				return s.CursorPointer
			}
			return s.CursorDefault
		}),
	).Focusable().Role(ui.RoleSlider).Label(ctrl.textReader(TextSeekSlider)).
		Range(0, 1000, func() float64 {
			dur := ctrl.durSig.Get()
			if dur <= 0 {
				return 0
			}
			return min(1000, max(0, float64(ctrl.displayPosSig.Get())/float64(dur)*1000))
		}).
		Value(func() string { return FormatDuration(ctrl.displayPosSig.Get()) })

	scrubSize := scrubEl.Size()
	bindScrubberInput(scrubEl, scrubSize, ctrl)
	bindScrubberPaint(scrubEl, ctrl, trackHAnim, knobScaleAnim)
	buildScrubberTooltip(key+"-tip", scrubEl, scrubSize, ctrl, tipAlphaAnim)
}

func bindScrubberInput(scrubEl ui.Element, scrubSize ui.Reader[ui.Size], ctrl *Controller) {
	readWidth := func() float32 {
		if w := scrubEl.Bounds().W; w > 0 {
			return w
		}
		return scrubSize.Peek().Width
	}
	updateHover := func(x float32) float64 {
		frac := clampFraction(x, readWidth())
		dur := ctrl.durSig.Peek()
		ctrl.hoverFracSig.Set(frac)
		ctrl.hoverTimeSig.Set(time.Duration(frac * float64(dur)))
		return frac
	}
	scrubEl.OnHover(func(in bool) {
		ctrl.scrubHoverSig.Set(in)
	}).OnPointerMove(func(x, _ float32) {
		if ctrl.durSig.Peek() > 0 && !ctrl.scrubDown {
			if !ctrl.scrubHoverSig.Peek() {
				ctrl.scrubHoverSig.Set(true)
			}
			updateHover(x)
		}
		ctrl.wake()
	}).DragAxis(s.Horizontal).OnPointer(func(ev ui.PointerEvent) {
		handleScrubPointer(ev, ctrl, updateHover)
	})
}

func handleScrubPointer(ev ui.PointerEvent, ctrl *Controller, updateHover func(float32) float64) {
	dur := ctrl.durSig.Peek()
	if dur <= 0 {
		if ev.Kind == ui.PointerCancel || ev.Kind == ui.PointerRelease {
			ctrl.scrubDown = false
			ctrl.scrubbingSig.Set(false)
		}
		return
	}
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 {
			return
		}
		frac := updateHover(ev.X)
		ctrl.scrubDown = true
		ctrl.scrubDownX = ev.X
		ctrl.scrubTarget = time.Duration(frac * float64(dur))
		ctrl.SeekTo(ctrl.scrubTarget, true)
		ctrl.wake()
	case ui.PointerMove:
		if !ctrl.scrubDown {
			return
		}
		frac := updateHover(ev.X)
		if !ctrl.scrubbingSig.Peek() && math.Abs(float64(ev.X-ctrl.scrubDownX)) > dragThreshold {
			ctrl.scrubbingSig.Set(true)
			ctrl.seekAnimActive = false
		}
		if ctrl.scrubbingSig.Peek() {
			target := time.Duration(frac * float64(dur))
			ctrl.scrubTarget = target
			ctrl.displayPosSig.Set(target)
			now := ctrl.now()
			if ctrl.vp != nil && now.Sub(ctrl.lastSeekSentAt) >= seekThrottle {
				ctrl.vp.Seek(target)
				ctrl.lastSeekSentAt = now
			}
		}
		ctrl.wake()
	case ui.PointerRelease, ui.PointerCancel:
		if !ctrl.scrubDown {
			return
		}
		wasDragging := ctrl.scrubbingSig.Peek()
		ctrl.scrubDown = false
		ctrl.scrubbingSig.Set(false)
		if wasDragging && ctrl.vp != nil {
			ctrl.vp.Seek(ctrl.scrubTarget)
			ctrl.lastSeekSentAt = ctrl.now()
			ctrl.resyncPosition()
		} else if ev.Kind == ui.PointerCancel {
			ctrl.resyncPosition()
		}
		ctrl.wake()
	}
}

func bindScrubberPaint(scrubEl ui.Element, ctrl *Controller, trackHAnim, knobScaleAnim *ui.Animated) {
	repaint := func() {
		if scrubEl.Valid() {
			scrubEl.Repaint()
		}
	}
	watchRepaint(ctrl.displayPosSig.Get, repaint)
	watchRepaint(ctrl.durSig.Get, repaint)
	watchRepaint(trackHAnim.Get, repaint)
	watchRepaint(knobScaleAnim.Get, repaint)

	scrubEl.Draw(func(painter *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		th := trackHAnim.Peek()
		rad := th / 2
		ty := r.Y + (r.H-th)/2
		trackAlpha := float32(0.22)
		if ctrl.durSig.Peek() <= 0 {
			trackAlpha = 0.12
		}
		painter.Fill(ui.Rect{X: r.X, Y: ty, W: r.W, H: th}, s.RGBA(255, 255, 255, trackAlpha), rad)
		frac := ctrl.displayFraction()
		if fillW := r.W * frac; frac > 0 && fillW >= 1 {
			painter.Fill(ui.Rect{X: r.X, Y: ty, W: min(r.W, max(th, fillW)), H: th}, s.RGB(255, 255, 255), rad)
		}
		if ks := knobScaleAnim.Peek(); ks > 0.01 {
			d := scrubKnobSize * ks
			kx := r.X + r.W*frac - d/2
			ky := r.Y + (r.H-d)/2
			kr := ui.Rect{X: kx, Y: ky, W: d, H: d}
			painter.Shadow(kr, d/2, 0, 1, 4, 0, s.RGBA(0, 0, 0, 0.30))
			painter.Fill(kr, s.RGB(255, 255, 255), d/2)
		}
	})
}

func buildScrubberTooltip(key string, scrubEl ui.Element, scrubSize ui.Reader[ui.Size], ctrl *Controller, tipAlphaAnim *ui.Animated) {
	scrubEl.Children(func() {
		var tipEl ui.Element
		tipEl = ui.Box().Key(key).Ref(&tipEl).Style(
			s.Position(s.Absolute), s.Bottom(40), s.Left(0),
			s.Padding(4, 6), s.Radius(6),
			s.Background(s.RGBA(0, 0, 0, 0.72)),
			ui.LiveOpacity(tipAlphaAnim),
		).IgnoreInput(true).Children(func() {
			ui.Text(func() string { return FormatDuration(ctrl.hoverTimeSig.Get()) }).Style(
				s.FontSize(11), s.FontWeight(theme.WeightMedium),
				s.FontFeatures("tnum"), s.SingleLine(true),
				s.TextColor(s.RGB(255, 255, 255)),
			)
		})
		tipSize := tipEl.Size()
		tipEl.Style(ui.LivePose(func() s.Transform {
			w := scrubSize.Get().Width
			tw := tipSize.Get().Width
			if tw <= 0 {
				tw = 36
			}
			x := float32(ctrl.hoverFracSig.Get())*w - tw/2
			x = min(max(float32(0), x), max(float32(0), w-tw))
			return s.Transform{X: x, Y: 4 * (1 - tipAlphaAnim.Get())}
		}))
	})
}

func buildVolumeControl(key string, ctrl *Controller, pal ui.Reader[theme.Palette], narrow func() bool, compact bool, readReduced func() bool) {
	openMemo := ui.NewMemo(func() bool {
		return !narrow() && !compact && (ctrl.hoverVolSig.Get() || ctrl.focusVolSig.Get() || ctrl.volDraggingSig.Get())
	})
	sliderWAnim := theme.AnimateToOrJump(func() float32 {
		if openMemo.Get() {
			return volOpenW
		}
		return 0
	}, ui.Animation{Duration: volExpandDur, Ease: motion.EaseOut}, readReduced)

	ui.Row().Key(key).Style(s.Align(s.Center), s.NoShrink(true)).
		OnHover(func(in bool) { ctrl.hoverVolSig.Set(in) }).
		Children(func() {
			if !compact {
				buildVolumeSlider(key+"-slider", ctrl, narrow, openMemo.Get, sliderWAnim)
			}
			buildMuteButton(key+"-mute", ctrl, pal, narrow, compact)
		})
}

func buildVolumeSlider(key string, ctrl *Controller, narrow func() bool, open func() bool, sliderWAnim *ui.Animated) {
	var vsEl ui.Element
	vsEl = ui.Box().Key(key).Ref(&vsEl).Style(
		s.Width(func() s.Length { return s.Px(sliderWAnim.Get()) }),
		s.Height(scrubHitH), s.Overflow(s.Clip), s.NoShrink(true),
		ui.LiveOpacity(func() float32 {
			return min(float32(1), max(float32(0), sliderWAnim.Get()/volOpenW))
		}),
		s.Cursor(s.CursorPointer),
	).Focusable().Role(ui.RoleSlider).Label(ctrl.textReader(TextVolume)).
		Range(0, 100, func() float64 {
			if ctrl.mutedSig.Get() {
				return 0
			}
			return math.Round(ctrl.volumeSig.Get() * 100)
		}).
		IgnoreInput(func() bool { return !open() }).
		Disabled(narrow).
		OnFocus(func(in bool) { ctrl.focusVolSig.Set(in) }).
		OnKey(func(k ui.KeyEvent) bool {
			if k.Mods != 0 {
				return false
			}
			switch k.Key {
			case ui.KeyLeft, ui.KeyDown:
				ctrl.stepVolume(-volumeFineStep)
				return true
			case ui.KeyRight, ui.KeyUp:
				ctrl.stepVolume(volumeFineStep)
				return true
			}
			return false
		}).
		DragAxis(s.Horizontal).
		OnPointer(func(ev ui.PointerEvent) {
			applyAt := func(x float32) {
				ctrl.SetVolume(clampFraction(x-volTrackLeft, volTrackW), false)
				ctrl.wake()
			}
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 {
					return
				}
				ctrl.volDraggingSig.Set(true)
				applyAt(ev.X)
			case ui.PointerMove:
				if ctrl.volDraggingSig.Peek() {
					applyAt(ev.X)
				}
			case ui.PointerRelease, ui.PointerCancel:
				if ctrl.volDraggingSig.Peek() {
					ctrl.volDraggingSig.Set(false)
					ctrl.wake()
				}
			}
		})

	repaint := func() {
		if vsEl.Valid() {
			vsEl.Repaint()
		}
	}
	watchRepaint(ctrl.volumeSig.Get, repaint)
	watchRepaint(ctrl.mutedSig.Get, repaint)
	watchRepaint(sliderWAnim.Get, repaint)

	vsEl.Draw(func(painter *ui.Painter, r ui.Rect) {
		// MyGo 的 Overflow(Clip) 不裁切节点自身 Draw；按实时 r.W 同步收缩轨道并钳位圆点，避免收起时压盖右侧喇叭图标。
		if r.H <= 0 || r.W <= volKnobSize+2 {
			return
		}
		tw := min(volTrackW, r.W-volTrackLeft-volKnobSize/2-1)
		if tw <= 2 {
			return
		}
		tx := r.X + volTrackLeft
		cy := r.Y + r.H/2
		painter.Fill(ui.Rect{X: tx, Y: cy - 1.5, W: tw, H: 3}, s.RGBA(255, 255, 255, 0.25), 1.5)
		v := float32(ctrl.effectiveVolume())
		if v > 0 {
			painter.Fill(ui.Rect{X: tx, Y: cy - 1.5, W: tw * v, H: 3}, s.RGB(255, 255, 255), 1.5)
		}
		kx := min(max(r.X, tx+tw*v-volKnobSize/2), r.X+r.W-volKnobSize)
		kr := ui.Rect{
			X: kx,
			Y: cy - volKnobSize/2,
			W: volKnobSize,
			H: volKnobSize,
		}
		painter.Shadow(kr, volKnobSize/2, 0, 1, 3, 0, s.RGBA(0, 0, 0, 0.30))
		painter.Fill(kr, s.RGB(255, 255, 255), volKnobSize/2)
	})
}

func buildMuteButton(key string, ctrl *Controller, pal ui.Reader[theme.Palette], narrow func() bool, compact bool) {
	muteLabel := func() string {
		if ctrl.mutedSig.Get() {
			return ctrl.text(TextUnmute)
		}
		return ctrl.text(TextMute)
	}
	buildGlassIconButton(key, pal, narrow, compact, muteLabel, func() string {
		return tooltipWithKey(muteLabel(), "M")
	}, nil, func() { ctrl.ToggleMute(false) }, func(hov *ui.Signal[bool]) {
		ui.DynamicOn(func() [2]int {
			n := 0
			if narrow() {
				n = 1
			}
			return [2]int{n, VolumeLevel(ctrl.mutedSig.Get(), ctrl.volumeSig.Get())}
		}, func(st [2]int) {
			sz := glassIconDim(st[0] == 1, compact)
			fg := s.RGBA(255, 255, 255, 0.94)
			if st[1] == 2 {
				action.AnimatedIcon(key+"-v2", icons.Volume2, sz, fg, hov)
				return
			}
			ico := icons.VolumeX
			if st[1] == 1 {
				ico = icons.Volume1
			}
			ui.Icon(ico).Style(s.Width(sz), s.Height(sz), s.NoShrink(true), s.TextColor(fg))
		})
	})
}

func watchRepaint[T comparable](read func() T, repaint func()) {
	watchAfterFirst(read, func(T) { repaint() })
}
