// controls.go 渲染 Satin 视频播放器悬浮毛玻璃控制条外壳及播放、循环、倍速与全屏按钮。
package videoplayer

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	ctrlHeightFull   float32 = 44
	ctrlHeightInline float32 = 36
	ctrlRadiusFull   float32 = 12
	ctrlRadiusInline float32 = 10
	ctrlInsetFull    float32 = 12
	ctrlInsetInline  float32 = 8
	ctrlInsetFS      float32 = 24
	btnSizeFull      float32 = 32
	btnSizeNarrow    float32 = 28
	btnSizeInline    float32 = 26
	btnIconFull      float32 = 18
	btnIconNarrow    float32 = 16
	btnIconInline    float32 = 15
	scrubHitH        float32 = 24
	scrubTrackH      float32 = 4
	scrubTrackHoverH float32 = 6
	scrubKnobSize    float32 = 12
	volTrackLeft     float32 = 6
	volTrackW        float32 = 52
	volOpenW         float32 = 68 // 64px 滑条热区 + 右侧 4px 视觉间距
	volKnobSize      float32 = 10
	scrubAnimDur             = 150 * time.Millisecond
	volExpandDur             = 200 * time.Millisecond
	swapDur                  = 180 * time.Millisecond
)

func buildControlBar(
	key string,
	ctrl *Controller,
	pal ui.Reader[theme.Palette],
	readReduced func() bool,
	narrow func() bool,
	veryNarrow func() bool,
	fullscreen bool,
) {
	compact := ctrl.mode == ModeInline && !fullscreen
	height, radius := ctrlHeightFull, ctrlRadiusFull
	if compact {
		height, radius = ctrlHeightInline, ctrlRadiusInline
	}
	insetLen := func() s.Length {
		if fullscreen {
			if ctrl.lightboxMode && !ctrl.expandedSig.Get() {
				return s.Px(ctrlInsetFull)
			}
			return s.Px(ctrlInsetFS)
		}
		if compact {
			return s.Px(ctrlInsetInline)
		}
		return s.Px(ctrlInsetFull)
	}

	ctrlAlpha := theme.AnimateToOrJump(func() float32 {
		if ctrl.idleSig.Get() {
			return 0
		}
		return 1
	}, ui.Animation{Duration: ctrlFadeDur, Ease: motion.EaseOut}, readReduced)

	var barEl ui.Element
	barEl = ui.Row().Key(key).Ref(&barEl).Style(
		s.Position(s.Absolute), s.Left(insetLen), s.Right(insetLen), s.Bottom(insetLen),
		s.Height(height), s.Padding(0, 6), s.Gap(4), s.Align(s.Center),
		s.Radius(radius),
		s.Shadow(s.BoxShadow{Y: 6, Blur: 24, Color: s.RGBA(0, 0, 0, 0.30)}),
		ui.LiveOpacity(ctrlAlpha),
		ui.LivePose(func() s.Transform {
			return s.Transform{Y: 6 * (1 - ctrlAlpha.Get())}
		}),
	).IgnoreInput(ctrl.idleSig.Get).
		OnHover(func(in bool) {
			ctrl.hoverCtrlSig.Set(in)
			if in {
				ctrl.wake()
			} else if !ctrl.scrubbingSig.Peek() {
				ctrl.scrubHoverSig.Set(false)
			}
		}).
		// 拦截控制条空白区域指针事件，避免点中按钮缝隙时穿透到底层热区误切播放。
		OnPointer(func(ui.PointerEvent) { ctrl.wake() })

	wasShown := ctrlAlpha.Peek() > hideAlphaEps
	watchAfterFirst(ctrlAlpha.Get, func(a float32) {
		shown := a > hideAlphaEps
		if shown != wasShown {
			wasShown = shown
			if barEl.Valid() {
				barEl.Repaint()
			}
		}
	})
	barEl.Draw(func(painter *ui.Painter, r ui.Rect) {
		if ctrlAlpha.Peek() <= hideAlphaEps {
			return
		}
		theme.DrawGlassSurface(painter, r, glassSpec(radius))
	})

	barEl.Children(func() {
		buildPlayButton(key+"-play", ctrl, pal, narrow, compact, readReduced)
		timeFont := theme.FontCaption
		if compact {
			timeFont = theme.FontLabel
		}
		ui.Text(ctrl.timeTextMemo.Get).Style(
			s.Padding(0, 5), s.FontSize(timeFont), s.FontWeight(theme.WeightMedium),
			s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
			s.TextColor(s.RGBA(255, 255, 255, 0.94)),
		)
		buildScrubber(key+"-scrub", ctrl, readReduced)
		buildVolumeControl(key+"-vol", ctrl, pal, narrow, compact, readReduced)
		ui.Show(func() bool { return !veryNarrow() }, func() {
			buildRateButton(key+"-rate", ctrl, pal, narrow, compact, readReduced)
		})
		if !compact {
			ui.Show(func() bool { return !narrow() }, func() {
				buildLoopButton(key+"-loop", ctrl, pal, narrow, compact, readReduced)
			})
		}
		buildFullscreenButton(key+"-fs", ctrl, pal, narrow, compact, fullscreen, readReduced)
	})
}

func buildPlayButton(key string, ctrl *Controller, pal ui.Reader[theme.Palette], narrow func() bool, compact bool, readReduced func() bool) {
	playLabel := func() string {
		if ctrl.isPlayingMemo.Get() {
			return ctrl.text(TextPause)
		}
		return ctrl.text(TextPlay)
	}
	buildGlassIconButton(key, pal, narrow, compact, playLabel, func() string {
		return tooltipWithKey(playLabel(), ctrl.text(TextKeySpace))
	}, nil, ctrl.TogglePlay, func(*ui.Signal[bool]) {
		buildSwapIcon(key+"-sw", icons.Play, icons.Pause, ctrl.isPlayingMemo.Get, narrow, compact, readReduced)
	})
}

func buildLoopButton(key string, ctrl *Controller, pal ui.Reader[theme.Palette], narrow func() bool, compact bool, readReduced func() bool) {
	loopActive := ctrl.loopSig.Get
	loopDeg := float32(0)
	loopSpin := ui.NewAnimated(float32(0), ui.Animation{Duration: 260 * time.Millisecond, Ease: motion.EaseOutStrong})
	watchAfterFirst(loopActive, func(bool) {
		loopDeg += 180
		theme.JumpOrAnimate(loopSpin, loopDeg, ui.Animation{Duration: 260 * time.Millisecond, Ease: motion.EaseOutStrong}, ui.Untrack(readReduced))
	})
	loopLabel := ctrl.textReader(TextLoop)
	buildGlassIconButton(key, pal, narrow, compact, loopLabel, loopLabel, loopActive, ctrl.ToggleLoop, func(*ui.Signal[bool]) {
		ui.Icon(icons.Repeat).Style(
			s.Width(func() s.Length { return s.Px(glassIconDim(narrow(), compact)) }),
			s.Height(func() s.Length { return s.Px(glassIconDim(narrow(), compact)) }),
			s.NoShrink(true),
			ui.LivePose(func() s.Transform { return s.Transform{Rotate: loopSpin.Get()} }),
			s.TextColor(func() s.Color {
				if loopActive() {
					return s.RGB(255, 255, 255)
				}
				return s.RGBA(255, 255, 255, 0.72)
			}),
		)
	})
}

func buildFullscreenButton(key string, ctrl *Controller, pal ui.Reader[theme.Palette], narrow func() bool, compact bool, fullscreen bool, readReduced func() bool) {
	if fullscreen && ctrl.lightboxMode {
		showExit := ctrl.expandedSig.Get
		fsLabel := func() string {
			if showExit() {
				return ctrl.text(TextExitFullscreen)
			}
			return ctrl.text(TextFullscreen)
		}
		buildGlassIconButton(key, pal, narrow, compact, fsLabel, func() string {
			return tooltipWithKey(fsLabel(), "F")
		}, nil, ctrl.ToggleExpanded, func(*ui.Signal[bool]) {
			buildSwapIcon(key+"-sw", icons.Maximize2, icons.Minimize2, showExit, narrow, compact, readReduced)
		})
		return
	}
	fsLabel := ctrl.textReader(TextFullscreen)
	fsIcon := icons.Maximize2
	if fullscreen {
		fsLabel = ctrl.textReader(TextExitFullscreen)
		fsIcon = icons.Minimize2
	}
	buildGlassIconButton(key, pal, narrow, compact, fsLabel, func() string {
		return tooltipWithKey(fsLabel(), "F")
	}, nil, ctrl.ToggleFullscreen, func(hov *ui.Signal[bool]) {
		ui.DynamicOn(narrow, func(isNarrow bool) {
			action.AnimatedIcon(key+"-ico", fsIcon, glassIconDim(isNarrow, compact), s.RGBA(255, 255, 255, 0.94), hov)
		})
	})
}

func glassBtnDim(isNarrow, compact bool) float32 {
	if compact {
		return btnSizeInline
	}
	if isNarrow {
		return btnSizeNarrow
	}
	return btnSizeFull
}

func glassIconDim(isNarrow, compact bool) float32 {
	if compact {
		return btnIconInline
	}
	if isNarrow {
		return btnIconNarrow
	}
	return btnIconFull
}

func buildGlassIconButton(
	key string,
	_ ui.Reader[theme.Palette],
	narrow func() bool,
	compact bool,
	label func() string,
	tooltip func() string,
	active func() bool,
	onClick func(),
	content func(*ui.Signal[bool]),
) {
	hoveredSig := ui.NewSignal(false)
	extra := []s.Attr{
		s.Width(func() s.Length { return s.Px(glassBtnDim(narrow(), compact)) }),
		s.Height(func() s.Length { return s.Px(glassBtnDim(narrow(), compact)) }),
	}
	if active != nil {
		extra = append(extra, s.Dynamic(func() s.Attr {
			if active() {
				return s.Background(s.RGBA(255, 255, 255, 0.20))
			}
			return s.Background(s.Transparent)
		}))
	}
	extra = append(extra,
		s.Hover(s.Background(s.RGBA(255, 255, 255, 0.16))),
		s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.26))),
	)
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        key,
		Label:      label,
		Tooltip:    tooltip,
		Tone:       primitive.ToneBare,
		Radius:     primitive.RadiusSM,
		ShrinkZero: true,
		Align:      s.Center,
		Justify:    s.Center,
		PressScale: 0.88,
		Active:     active,
		OnHover:    hoveredSig.Set,
		ExtraStyle: extra,
		OnClick:    onClick,
		Children: func(primitive.InteractiveState) {
			content(hoveredSig)
		},
	})
}

func buildRateButton(key string, ctrl *Controller, _ ui.Reader[theme.Palette], narrow func() bool, compact bool, readReduced func() bool) {
	ratePop := ui.NewAnimated(float32(1), ui.Animation{Duration: 200 * time.Millisecond, Ease: motion.EaseOvershoot})
	watchAfterFirst(ctrl.rateSig.Get, func(float64) {
		if ui.Untrack(readReduced) {
			ratePop.Jump(1)
			return
		}
		ratePop.Jump(0.78)
		ratePop.Animate(1, ui.Animation{Duration: 200 * time.Millisecond, Ease: motion.EaseOvershoot})
	})
	speedLabel := ctrl.textReader(TextSpeed)
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        key,
		Label:      speedLabel,
		Tooltip:    speedLabel,
		Tone:       primitive.ToneBare,
		Radius:     primitive.RadiusSM,
		ShrinkZero: true,
		Padding:    s.Padding(0, 6),
		Align:      s.Center,
		Justify:    s.Center,
		PressScale: 0.88,
		ExtraStyle: []s.Attr{
			s.Height(func() s.Length { return s.Px(glassBtnDim(narrow(), compact)) }),
			s.Hover(s.Background(s.RGBA(255, 255, 255, 0.16))),
			s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.26))),
		},
		OnClick: ctrl.CycleRate,
		Children: func(primitive.InteractiveState) {
			// 脉冲缩放挂在内层文本而非外层 ClickableBox，避免与外层 PressScale 的按压姿态互相覆盖。
			ui.Text(func() string { return FormatRate(ctrl.rateSig.Get()) }).Style(
				s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
				s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true),
				ui.LivePose(func() s.Transform {
					return s.Transform{Scale: max(float32(minScale), ratePop.Get())}
				}),
				s.TextColor(func() s.Color {
					if math.Abs(ctrl.rateSig.Get()-1) > 0.01 {
						return s.RGB(255, 255, 255)
					}
					return s.RGBA(255, 255, 255, 0.88)
				}),
			)
		},
	})
}
