// view.go 渲染极致纯粹的液态玻璃开始页：
// 丝绸晨雾 GPU 氛围微光 + Plume 羽灵呼吸玻璃徽章 + 一句寓意主字 + 1:1 复刻 LiquidGlass 液态玻璃滑动开启与全屏波面转场。
package onboarding

import (
	"math"
	"runtime"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/assets"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/backdrop/liquidglass"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var (
	springLogoPop = liquidglass.SpringParams{Omega: 14.0, Zeta: 0.62}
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
	opBadge   *ui.Signal[float32]
	offBadge  *ui.Signal[float32]
	opTitle   *ui.Signal[float32]
	offTitle  *ui.Signal[float32]
	opSlide   *ui.Signal[float32]
	offSlide  *ui.Signal[float32]
	logoScale *ui.Signal[float32]
}

func (v *view) newOnboardingAnim(now time.Time, reduced bool) *onboardingAnim {
	if reduced {
		v.st.LogoPop = liquidglass.Spring{X: 1}
		v.st.LastTick = now
	}
	opB, offB, _ := liquidglass.RiseIn(now, v.st.EnteredAt, 30*time.Millisecond, 660*time.Millisecond, 10, reduced)
	opT, offT, _ := liquidglass.RiseIn(now, v.st.EnteredAt, 130*time.Millisecond, 780*time.Millisecond, 12, reduced)
	opS, offS, _ := liquidglass.RiseIn(now, v.st.EnteredAt, 250*time.Millisecond, 840*time.Millisecond, 10, reduced)
	return &onboardingAnim{
		opBadge:   ui.NewSignal(opB),
		offBadge:  ui.NewSignal(offB),
		opTitle:   ui.NewSignal(opT),
		offTitle:  ui.NewSignal(offT),
		opSlide:   ui.NewSignal(opS),
		offSlide:  ui.NewSignal(offS),
		logoScale: ui.NewSignal(liquidglass.Clamp32(float32(v.st.LogoPop.X), 0.90, 1.10)),
	}
}

func setFloat32IfChanged(sig *ui.Signal[float32], val float32) {
	if sig.Peek() != val {
		sig.Set(val)
	}
}

func (v *view) buildRoot() {
	c := ui.Current()
	palReader := theme.Reader()
	lpMemo := ui.NewMemo(func() liquidglass.Palette {
		return liquidglass.ResolvePalette(palReader.Get())
	})
	reducedMemo := ui.NewMemo(func() bool {
		return v.WatchReduceMotion() || theme.ReducedOf(palReader)()
	})
	initReduced := ui.Untrack(reducedMemo.Get)
	now := c.Now()
	if v.st.EnteredAt.IsZero() {
		v.st.Reset(now)
	}

	anim := v.newOnboardingAnim(now, initReduced)
	if !initReduced {
		ui.OnFrame(func(f ui.Frame) bool {
			if reducedMemo.Peek() {
				v.st.LogoPop = liquidglass.Spring{X: 1}
				setFloat32IfChanged(anim.logoScale, 1)
				setFloat32IfChanged(anim.opBadge, 1)
				setFloat32IfChanged(anim.offBadge, 0)
				setFloat32IfChanged(anim.opTitle, 1)
				setFloat32IfChanged(anim.offTitle, 0)
				setFloat32IfChanged(anim.opSlide, 1)
				setFloat32IfChanged(anim.offSlide, 0)
				return false
			}
			logoActive := v.stepLogoSpring(f.Now)
			setFloat32IfChanged(anim.logoScale, liquidglass.Clamp32(float32(v.st.LogoPop.X), 0.90, 1.10))
			opB, offB, a0 := liquidglass.RiseIn(f.Now, v.st.EnteredAt, 30*time.Millisecond, 660*time.Millisecond, 10, false)
			opT, offT, a1 := liquidglass.RiseIn(f.Now, v.st.EnteredAt, 130*time.Millisecond, 780*time.Millisecond, 12, false)
			opS, offS, a2 := liquidglass.RiseIn(f.Now, v.st.EnteredAt, 250*time.Millisecond, 840*time.Millisecond, 10, false)
			setFloat32IfChanged(anim.opBadge, opB)
			setFloat32IfChanged(anim.offBadge, offB)
			setFloat32IfChanged(anim.opTitle, opT)
			setFloat32IfChanged(anim.offTitle, offT)
			setFloat32IfChanged(anim.opSlide, opS)
			setFloat32IfChanged(anim.offSlide, offS)
			return logoActive || a0 || a1 || a2
		})
	}

	triggerSlide := func() {
		if v.st.Phase == PhaseLaunch && v.st.Slide.Phase == liquidglass.SlideIdle {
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
		return liquidglass.Clamp32(w*0.044, 34, 54)
	})
	maxSlideW := ui.NewMemo(func() float32 {
		w := winSize.Get().Width
		if w <= 0 {
			return 384
		}
		return min(float32(384), max(float32(280), w-96))
	})

	liquidglass.BuildEffectHost(liquidglass.EffectHostSpec{
		Key:           "plume-onboarding",
		PaletteReader: lpMemo,
		Wave:          &v.st.Wave,
		Slide:         &v.st.Slide,
		ReducedReader: reducedMemo,
		GatherFunc: func(now time.Time, win ui.Size) liquidglass.GatherParams {
			if v.st.Phase != PhaseLaunch {
				return liquidglass.GatherParams{}
			}
			trackW := min(float32(384), max(float32(280), win.Width-96))
			travel := float64(trackW - trackW*0.25)
			g, hz, rf, ra := v.st.Slide.GatherStrength(now, travel)
			return liquidglass.GatherParams{
				Origin:    v.st.Slide.ThumbCenter,
				Gather:    g,
				Haze:      hz,
				RingFront: rf,
				RingAmp:   ra,
			}
		},
	}, func() {
		v.buildCanvas(c, palReader, lpMemo, reducedMemo, heroSize, maxSlideW, anim)
	})
}

func (v *view) stepLogoSpring(now time.Time) bool {
	dt := now.Sub(v.st.LastTick).Seconds()
	if dt < 0 {
		dt = 0
	}
	if dt > 0.05 {
		dt = 0.05
	}
	v.st.LastTick = now
	return liquidglass.StepSpring(&v.st.LogoPop, 1.0, springLogoPop, dt)
}

func (v *view) buildCanvas(
	c *ui.Context, palReader ui.Reader[theme.Palette], lpMemo ui.Reader[liquidglass.Palette],
	reducedMemo ui.Reader[bool], heroSize, maxSlideW ui.Reader[float32], anim *onboardingAnim,
) {
	bar := c.TitleBar()
	auraVals := liquidglass.AuraShader.NewValues()

	root := ui.Column().Key("ob-root").Style(
		s.Width(s.Fill), s.Height(s.Fill),
		s.Background(theme.ColorOf(palReader, func(cur theme.Palette) s.Color { return cur.Shell })),
	)
	root.Draw(func(painter *ui.Painter, r ui.Rect) {
		v.st.Wave.NoteAccelerated(painter.Accelerated())
		curP := palReader.Peek()
		liquidglass.DrawAmbientAura(painter, r, 0.50, 0.36, lpMemo.Peek(), curP.Accent, reducedMemo.Peek(), auraVals)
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
	c *ui.Context, palReader ui.Reader[theme.Palette], lpMemo ui.Reader[liquidglass.Palette],
	reducedMemo ui.Reader[bool], heroSize, maxSlideW ui.Reader[float32], anim *onboardingAnim,
) {
	slideLabelMemo := ui.NewMemo(func() string { return locales.In(c.Locale()).OnboardingSlideLabel() })
	slidePendingMemo := ui.NewMemo(func() string { return locales.In(c.Locale()).OnboardingSlidePending() })
	ui.Column().Key("ob-launch-hero").
		Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Padding(0, 32, 24, 32)).
		Children(func() {
			// 上 10 / 下 12 光学居中，让视觉重心略微上提更优雅
			ui.Spacer().Style(s.Grow(10))

			ui.Column().Style(s.Align(s.Center)).Children(func() {
				ui.Box().Key("ob-launch-badge-wrap").
					Style(
						ui.LiveOpacity(anim.opBadge),
						ui.LivePose(func() s.Transform { return s.Transform{Y: anim.offBadge.Get()} }),
					).
					Children(func() {
						v.buildBrandBadge(palReader, 62, reducedMemo, anim.logoScale)
					})

				ui.Box().Key("ob-launch-title-wrap").
					Style(
						s.Margin(28, 0, 0, 0),
						ui.LiveOpacity(anim.opTitle),
						ui.LivePose(func() s.Transform { return s.Transform{Y: anim.offTitle.Get()} }),
					).
					Children(func() {
						ui.Text(func() string { return locales.In(c.Locale()).OnboardingLaunchTitle() }).Style(
							s.FontSize(heroSize.Get),
							s.FontWeight(theme.WeightSemibold),
							s.LineHeight(1.14),
							s.LetterSpacing(-1.3),
							s.TextColor(theme.ColorOf(palReader, func(cur theme.Palette) s.Color { return cur.Ink })),
							s.TextAlign(s.Center),
						)
					})

				ui.Box().Key("ob-launch-slide-wrap").
					Style(
						s.Margin(40, 0, 0, 0),
						ui.LiveOpacity(anim.opSlide),
						ui.LivePose(func() s.Transform { return s.Transform{Y: anim.offSlide.Get()} }),
					).
					Children(func() {
						liquidglass.BuildSlideToConfirm(lpMemo.Peek(), &v.st.Slide, liquidglass.SlideSpec{
							Key:                "ob-liquid-slide",
							Palette:            lpMemo,
							LabelReader:        slideLabelMemo,
							PendingLabelReader: slidePendingMemo,
							MaxWidthReader:     maxSlideW,
							ReducedReader:      reducedMemo,
							OnSweepStart: func(origin ui.Point) {
								v.startWaveAndComplete(c, origin)
							},
						})
					})
			})

			ui.Spacer().Style(s.Grow(12))
		})
}

// buildBrandBadge 渲染居中悬浮的 Plume 羽灵玻璃徽章：真高斯蓝紫缓慢呼吸光晕 + 顶部 1px 内高光 + 透明双瓣羽毛 Logo。
func (v *view) buildBrandBadge(palReader ui.Reader[theme.Palette], size float32, reducedMemo ui.Reader[bool], logoScale ui.Reader[float32]) {
	logoSz := size * 0.62
	rad := size * 0.29

	tile := ui.Box().Key("ob-brand-tile").Style(
		s.Width(size), s.Height(size), s.Radius(rad),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.BorderWidth(1),
		theme.StyleOf(palReader, func(cur theme.Palette) s.Attr {
			d := cur.DarkMix
			tileBg := liquidglass.MixColor(s.RGB(255, 255, 255), s.RGB(30, 32, 38), d)
			tileBorder := liquidglass.MixColor(s.RGBA(15, 23, 42, 20.0/255.0), s.RGBA(255, 255, 255, 30.0/255.0), d)
			return s.Of(
				s.Background(tileBg),
				s.BorderColor(tileBorder),
				s.Shadow(
					s.BoxShadow{Y: 10, Blur: theme.Lerp(24, 28, d), Spread: -6, Color: s.RGBA(12, 18, 34, theme.Lerp(0.10, 0.44, d))},
					s.BoxShadow{Y: 2, Blur: 6, Spread: -1, Color: s.RGBA(12, 18, 34, theme.Lerp(0.05, 0.24, d))},
				),
			)
		}),
		ui.LivePose(func() s.Transform {
			sc := logoScale.Get()
			return s.Transform{ScaleX: sc, ScaleY: sc}
		}),
	)

	tile.Draw(func(painter *ui.Painter, r ui.Rect) {
		d := palReader.Peek().DarkMix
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
		g1 := liquidglass.MixColor(s.RGB(74, 146, 255), s.RGB(62, 138, 255), d).Alpha(theme.Lerp(0.22, 0.34, d) * (0.78 + 0.22*breathe))
		g2 := liquidglass.MixColor(s.RGB(146, 110, 252), s.RGB(128, 94, 245), d).Alpha(theme.Lerp(0.18, 0.28, d) * (0.78 + 0.22*(1-breathe)))
		painter.Shadow(r, rad, -3, 2, blur1, 0, g1)
		painter.Shadow(r, rad, 4, 3, blur2, 0, g2)
	})
	tile.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		d := palReader.Peek().DarkMix
		hi := liquidglass.MixColor(s.RGBA(255, 255, 255, 215.0/255.0), s.RGBA(255, 255, 255, 42.0/255.0), d)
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
	if !v.Prefs.OnboardingCompleted {
		v.Prefs.OnboardingCompleted = true
		v.SavePreferences()
	}
	sz := c.Size().Peek()
	if origin.X <= 0 && origin.Y <= 0 {
		origin = ui.Point{X: sz.Width * 0.5, Y: sz.Height * 0.56}
	}
	v.st.Phase = PhaseWave
	v.st.Wave.Start(origin, c.Now(), func() {
		v.Overlays.OnboardingOpen = false
		v.st.Phase = PhaseLaunch
		v.Signals.Notify(kit.DomainOverlays)
		if v.host.SetGlobalShortcutsSuspended != nil {
			v.host.SetGlobalShortcutsSuspended(false)
		}
	})
}
