// view.go 渲染极致纯粹的液态玻璃开始页：
// 丝绸晨雾 GPU 氛围微光 + Plume 羽灵呼吸玻璃徽章 + 一句寓意主字 + 液态玻璃滑动开启与全屏波面转场。
package onboarding

import (
	"math"
	"runtime"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/assets"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var (
	brandLogoOnce sync.Once
	brandLogoBmp  *ui.Bitmap
)

func brandLogoBitmap() *ui.Bitmap {
	brandLogoOnce.Do(func() {
		if bmp, err := ui.DecodeBitmap(assets.BrandLogoPNG()); err == nil {
			brandLogoBmp = bmp
		}
	})
	return brandLogoBmp
}

type onboardingAnim struct {
	opBadge   *ui.Animated
	offBadge  *ui.Animated
	opTitle   *ui.Animated
	offTitle  *ui.Animated
	opSlide   *ui.Animated
	offSlide  *ui.Animated
	logoScale *ui.Animated
}

func newOnboardingAnim(initReduced bool, reducedMemo ui.Reader[bool]) *onboardingAnim {
	risePair := func(delay, dur time.Duration, risePx float32) (*ui.Animated, *ui.Animated) {
		opAnim := ui.Animation{Duration: dur, Delay: delay, Ease: easeWaveFront, NonMotion: true}
		offAnim := ui.Animation{Duration: dur, Delay: delay, Ease: easeWaveFront}
		if initReduced {
			return ui.NewAnimated(1, opAnim), ui.NewAnimated(0, offAnim)
		}
		op := ui.NewAnimated(0, opAnim)
		op.Animate(1, opAnim)
		off := ui.NewAnimated(risePx, offAnim)
		off.Animate(0, offAnim)
		return op, off
	}
	logoAnim := ui.Animation{
		Spring: ui.SpringOptions{Stiffness: 196, Damping: 17.36, Velocity: 2.4},
	}
	opBadge, offBadge := risePair(30*time.Millisecond, 660*time.Millisecond, 10)
	opTitle, offTitle := risePair(130*time.Millisecond, 780*time.Millisecond, 12)
	opSlide, offSlide := risePair(250*time.Millisecond, 840*time.Millisecond, 10)
	var logoScale *ui.Animated
	if initReduced {
		logoScale = ui.NewAnimated(1, logoAnim)
	} else {
		logoScale = ui.NewAnimated(0.92, logoAnim)
		logoScale.Animate(1, logoAnim)
	}
	anim := &onboardingAnim{
		opBadge:   opBadge,
		offBadge:  offBadge,
		opTitle:   opTitle,
		offTitle:  offTitle,
		opSlide:   opSlide,
		offSlide:  offSlide,
		logoScale: logoScale,
	}
	if !initReduced {
		first := true
		ui.Watch(reducedMemo.Get, func(reduced, _ bool) {
			if first {
				first = false
				return
			}
			if !reduced {
				return
			}
			anim.opBadge.Jump(1)
			anim.offBadge.Jump(0)
			anim.opTitle.Jump(1)
			anim.offTitle.Jump(0)
			anim.opSlide.Jump(1)
			anim.offSlide.Jump(0)
			anim.logoScale.Jump(1)
		})
	}
	return anim
}

func (v *view) buildRoot() {
	c := ui.Current()
	palReader := theme.Reader()
	lpMemo := ui.NewMemo(func() glassPalette {
		return resolveGlassPalette(palReader.Get())
	})
	reducedMemo := ui.NewMemo(func() bool {
		return v.reduceMotion() || theme.ReducedOf(palReader)()
	})
	initReduced := ui.Untrack(reducedMemo.Get)
	anim := newOnboardingAnim(initReduced, reducedMemo)

	triggerSlide := func() {
		if v.st.Phase == PhaseLaunch && v.st.Slide.Phase == SlideIdle {
			v.st.Slide.TriggerAutoSlide(c.Now())
		}
	}
	ui.Shortcut(0, ui.KeyEnter, triggerSlide)
	ui.Shortcut(0, ui.KeySpace, triggerSlide)

	winSize := c.Size()
	heroSize := ui.NewMemo(func() float32 {
		w := winSize.Get().Width
		if w <= 0 {
			return 50
		}
		return clamp32(w*0.044, 34, 54)
	})
	maxSlideW := ui.NewMemo(func() float32 {
		w := winSize.Get().Width
		if w <= 0 {
			return 384
		}
		return min(float32(384), max(float32(280), w-96))
	})

	buildEffectHost(effectHostSpec{
		key:     "plume-onboarding",
		palette: lpMemo.Get,
		wave:    &v.st.Wave,
		slide:   &v.st.Slide,
		reduced: reducedMemo.Get,
		gather: func(now time.Time, win ui.Size) gatherParams {
			if v.st.Phase != PhaseLaunch {
				return gatherParams{}
			}
			trackW := min(float32(384), max(float32(280), win.Width-96))
			travel := float64(trackW - trackW*0.25)
			g, hz, rf, ra := v.st.Slide.gatherStrength(now, travel)
			return gatherParams{
				origin:    v.st.Slide.ThumbCenter,
				gather:    g,
				haze:      hz,
				ringFront: rf,
				ringAmp:   ra,
			}
		},
	}, func() {
		v.buildCanvas(c, palReader, lpMemo, reducedMemo, heroSize, maxSlideW, anim)
	})
}

func (v *view) buildCanvas(
	c *ui.Context, palReader ui.Reader[theme.Palette], lpMemo ui.Reader[glassPalette],
	reducedMemo ui.Reader[bool], heroSize, maxSlideW ui.Reader[float32], anim *onboardingAnim,
) {
	bar := c.TitleBar()
	auraVals := auraShader.NewValues()

	root := ui.Column().Key("ob-root").Style(
		s.Width(s.Fill), s.Height(s.Fill),
		s.Background(s.Palette.Background),
	)
	root.Draw(func(painter *ui.Painter, r ui.Rect) {
		v.st.Wave.noteAccelerated(painter.Accelerated())
		curP := palReader.Peek()
		drawAmbientAura(painter, r, 0.50, 0.36, lpMemo.Peek(), curP.Accent, reducedMemo.Peek(), auraVals)
	})
	theme.RepaintOn(root, palReader)
	root.Children(func() {
		// 隐形窗口拖拽区（仅承接窗口拖动与 Windows 控制钮）
		ui.Row().Key("ob-drag-bar").
			Style(
				s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center),
				s.Dynamic(func() s.Attr {
					b := bar.Get()
					dragH := max(float32(38), b.Height)
					return s.Of(s.Height(dragH), s.Padding(0, b.Right, 0, b.Left))
				}),
			).
			DragWindow().
			Children(func() {
				ui.Spacer()
				if runtime.GOOS == "windows" && v.host.BuildWindowsCaptionButtons != nil {
					v.host.BuildWindowsCaptionButtons(0)
				}
			})

		v.buildLaunchHero(c, palReader, lpMemo, reducedMemo, heroSize, maxSlideW, anim)
	})
}

func (v *view) buildLaunchHero(
	c *ui.Context, palReader ui.Reader[theme.Palette], lpMemo ui.Reader[glassPalette],
	reducedMemo ui.Reader[bool], heroSize, maxSlideW ui.Reader[float32], anim *onboardingAnim,
) {
	slideLabelMemo := ui.NewMemo(locales.OnboardingSlideLabel)
	slidePendingMemo := ui.NewMemo(locales.OnboardingSlidePending)
	ui.Column().Key("ob-launch-hero").
		Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Padding(0, 32, 24, 32)).
		Children(func() {
			// 上 10 / 下 12 光学居中，让视觉重心略微上提更优雅
			ui.Spacer().Style(s.Grow(10))

			ui.Column().Style(s.Align(s.Center)).Children(func() {
				ui.Box().Key("ob-launch-badge-wrap").
					Style(
						ui.LiveOpacity(anim.opBadge),
						ui.LivePose(ui.AnimatedPose{Y: anim.offBadge}),
					).
					Children(func() {
						v.buildBrandBadge(palReader, 62, reducedMemo, anim.logoScale)
					})

				ui.Box().Key("ob-launch-title-wrap").
					Style(
						s.Margin(28, 0, 0, 0),
						ui.LiveOpacity(anim.opTitle),
						ui.LivePose(ui.AnimatedPose{Y: anim.offTitle}),
					).
					Children(func() {
						ui.Text(locales.OnboardingLaunchTitle).Style(
							s.FontSize(heroSize.Get),
							s.FontWeight(theme.WeightSemibold),
							s.LineHeight(1.14),
							s.LetterSpacing(-1.3),
							s.TextColor(s.Palette.Text),
							s.TextAlign(s.Center),
						)
					})

				ui.Box().Key("ob-launch-slide-wrap").
					Style(
						s.Margin(40, 0, 0, 0),
						ui.LiveOpacity(anim.opSlide),
						ui.LivePose(ui.AnimatedPose{Y: anim.offSlide}),
					).
					Children(func() {
						buildSlideToConfirm(&v.st.Slide, slideSpec{
							key:          "ob-liquid-slide",
							palette:      lpMemo.Get,
							label:        slideLabelMemo.Get,
							pendingLabel: slidePendingMemo.Get,
							maxWidth:     maxSlideW.Get,
							reduced:      reducedMemo.Get,
							onSweepStart: func(origin ui.Point) {
								v.startWaveAndComplete(c, origin)
							},
						})
					})
			})

			ui.Spacer().Style(s.Grow(12))
		})
}

// buildBrandBadge 渲染居中悬浮的 Plume 羽灵玻璃徽章：真高斯蓝紫缓慢呼吸光晕 + 顶部 1px 内高光 + 透明双瓣羽毛 Logo。
func (v *view) buildBrandBadge(palReader ui.Reader[theme.Palette], size float32, reducedMemo ui.Reader[bool], logoScale *ui.Animated) {
	logoSz := size * 0.62
	rad := size * 0.29

	tile := ui.Box().Key("ob-brand-tile").Style(
		s.Width(size), s.Height(size), s.Radius(rad),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.BorderWidth(1),
		theme.StyleOf(palReader, func(cur theme.Palette) s.Attr {
			d := clamp32(cur.DarkMix, 0, 1)
			tileBg := s.RGB(255, 255, 255).Mix(s.RGB(30, 32, 38), d)
			tileBorder := s.RGBA(15, 23, 42, 20.0/255.0).Mix(s.RGBA(255, 255, 255, 30.0/255.0), d)
			return s.Of(
				s.Background(tileBg),
				s.BorderColor(tileBorder),
				s.Shadow(
					s.BoxShadow{Y: 10, Blur: theme.Lerp(24, 28, d), Spread: -6, Color: s.RGBA(12, 18, 34, theme.Lerp(0.10, 0.44, d))},
					s.BoxShadow{Y: 2, Blur: 6, Spread: -1, Color: s.RGBA(12, 18, 34, theme.Lerp(0.05, 0.24, d))},
				),
			)
		}),
		ui.LivePose(ui.AnimatedPose{Scale: logoScale}),
	)

	tile.Draw(func(painter *ui.Painter, r ui.Rect) {
		d := clamp32(palReader.Peek().DarkMix, 0, 1)
		breathe := float32(0.5)
		if !reducedMemo.Peek() {
			painter.AnimationFrameRate(30)
			ms := math.Mod(float64(painter.Now().UnixMilli()), 5200.0)
			if ms < 0 {
				ms += 5200.0
			}
			breathe = float32(0.5 + 0.5*math.Sin(ms/5200.0*2*math.Pi))
		}
		blur1 := size * (0.58 + 0.10*breathe)
		blur2 := size * (0.44 + 0.08*(1-breathe))
		g1 := s.RGB(74, 146, 255).Mix(s.RGB(62, 138, 255), d).Alpha(theme.Lerp(0.22, 0.34, d) * (0.78 + 0.22*breathe))
		g2 := s.RGB(146, 110, 252).Mix(s.RGB(128, 94, 245), d).Alpha(theme.Lerp(0.18, 0.28, d) * (0.78 + 0.22*(1-breathe)))
		painter.Shadow(r, rad, -3, 2, blur1, 0, g1)
		painter.Shadow(r, rad, 4, 3, blur2, 0, g2)
	})
	tile.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		d := clamp32(palReader.Peek().DarkMix, 0, 1)
		hi := s.RGBA(255, 255, 255, 215.0/255.0).Mix(s.RGBA(255, 255, 255, 42.0/255.0), d)
		painter.Line(r.X+rad*0.7, r.Y+0.8, r.X+r.W-rad*0.7, r.Y+0.8, 1, hi)
	})
	theme.RepaintOn(tile, palReader)
	tile.Children(func() {
		if bmp := brandLogoBitmap(); bmp != nil {
			ui.Image(bmp).Fit(ui.Contain).Key("ob-brand-logo").Style(s.Width(logoSz), s.Height(logoSz))
		} else {
			ui.Icon(icons.Sparkles).Style(
				s.Width(logoSz*0.75), s.Height(logoSz*0.75),
				s.TextColor(theme.ColorOf(palReader, func(cur theme.Palette) s.Color { return cur.Accent })),
			)
		}
	})
}

// startWaveAndComplete 持久化首次完成标记并从 origin 启动全屏液态玻璃波面横扫，揭开底层主界面并恢复全局快捷键。
func (v *view) startWaveAndComplete(c *ui.Context, origin ui.Point) {
	if v.st.Wave.Active {
		return
	}
	v.complete()
	sz := c.Size().Peek()
	if origin.X <= 0 && origin.Y <= 0 {
		origin = ui.Point{X: sz.Width * 0.5, Y: sz.Height * 0.56}
	}
	v.st.Phase = PhaseWave
	v.st.Wave.Start(origin, c.Now(), func() {
		v.st.Phase = PhaseLaunch
		v.close()
		if v.host.SetGlobalShortcutsSuspended != nil {
			v.host.SetGlobalShortcutsSuspended(false)
		}
	})
}
