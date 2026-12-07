// view.go 渲染极致纯粹的液态玻璃开始页：
// 丝绸晨雾 GPU 氛围微光 + Plume 羽灵呼吸玻璃徽章 + 一句寓意主字 + 1:1 复刻 LiquidGlass 液态玻璃滑动开启与全屏波面转场。
package onboarding

import (
	"math"
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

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

func (v *view) buildRoot(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	lp := liquidglass.ResolvePalette(p)
	reduced := v.ReduceMotion(c)
	now := c.Now()
	if v.st.EnteredAt.IsZero() {
		v.st.Reset(now)
	}
	v.stepLogoSpring(c, now, reduced)

	if v.st.Phase == PhaseLaunch && v.st.Slide.Phase == liquidglass.SlideIdle {
		if c.Shortcut(0, ui.KeyEnter) || c.Shortcut(0, ui.KeySpace) {
			v.st.Slide.TriggerAutoSlide(now)
		}
	}

	var gather liquidglass.GatherParams
	if v.st.Phase == PhaseLaunch {
		winW, _ := c.Size()
		trackW := min(float32(384), max(float32(280), winW-96))
		travel := float64(trackW - trackW*0.25)
		g, hz, rf, ra := v.st.Slide.GatherStrength(now, travel)
		gather = liquidglass.GatherParams{
			Origin:    v.st.Slide.ThumbCenter,
			Gather:    g,
			Haze:      hz,
			RingFront: rf,
			RingAmp:   ra,
		}
	}

	liquidglass.BuildEffectHost(c, "plume-onboarding", lp, &v.st.Wave, gather, reduced, func() {
		v.buildCanvas(c, p, lp, m, reduced)
	})
}

func (v *view) stepLogoSpring(c *ui.Context, now time.Time, reduced bool) {
	if reduced {
		v.st.LogoPop = liquidglass.Spring{X: 1}
		v.st.LastTick = now
		return
	}
	dt := now.Sub(v.st.LastTick).Seconds()
	if dt < 0 {
		dt = 0
	}
	if dt > 0.05 {
		dt = 0.05
	}
	v.st.LastTick = now
	if liquidglass.StepSpring(&v.st.LogoPop, 1.0, springLogoPop, dt) {
		c.AnimationFrame()
	}
}

func (v *view) buildCanvas(c *ui.Context, p theme.Palette, lp liquidglass.Palette, m locales.Messages, reduced bool) {
	bar := c.TitleBar()
	winW, _ := c.Size()
	dragH := max(float32(38), bar.Height)

	root := ui.Column(c.Key("ob-root")).Fill().Background(p.Shell)
	auraVals := *ui.Local(root, "ob-aura-vals", liquidglass.AuraShader.NewValues)

	root.Draw(func(painter *ui.Painter, r ui.Rect) {
		v.st.Wave.NoteAccelerated(painter.Accelerated())
		liquidglass.DrawAmbientAura(painter, r, 0.50, 0.36, lp, p.Accent, reduced, auraVals)
	}).Children(func() {
		// 隐形窗口拖拽区（仅承接窗口拖动与 Windows 控制钮）
		ui.Row(c.Key("ob-drag-bar")).Height(dragH).Shrink(0).FillWidth().
			Padding(0, bar.Right, 0, bar.Left).AlignItems(ui.Center).DragWindow().Children(func() {
			ui.Spacer(c)
			if runtime.GOOS == "windows" && v.host.BuildWindowsCaptionButtons != nil {
				v.host.BuildWindowsCaptionButtons(c, p, dragH)
			}
		})

		v.buildLaunchHero(c, p, lp, m, reduced, winW)
	})
}

func (v *view) buildLaunchHero(c *ui.Context, p theme.Palette, lp liquidglass.Palette, m locales.Messages, reduced bool, winW float32) {
	now := c.Now()
	opBadge, offBadge, a0 := liquidglass.RiseIn(now, v.st.EnteredAt, 30*time.Millisecond, 660*time.Millisecond, 10, reduced)
	opTitle, offTitle, a1 := liquidglass.RiseIn(now, v.st.EnteredAt, 130*time.Millisecond, 780*time.Millisecond, 12, reduced)
	opSlide, offSlide, a2 := liquidglass.RiseIn(now, v.st.EnteredAt, 250*time.Millisecond, 840*time.Millisecond, 10, reduced)
	if a0 || a1 || a2 {
		c.AnimationFrame()
	}

	heroSize := float32(50)
	if winW > 0 {
		heroSize = liquidglass.Clamp32(winW*0.044, 34, 54)
	}
	maxSlideW := float32(384)
	if winW > 0 {
		maxSlideW = min(float32(384), max(float32(280), winW-96))
	}

	ui.Column(c.Key("ob-launch-hero")).Grow(1).MinHeight(0).FillWidth().
		AlignItems(ui.Center).Padding(0, 32, 24, 32).Children(func() {
		// 上 10 / 下 12 光学居中，让视觉重心略微上提更优雅
		ui.Spacer(c).Grow(10)

		ui.Column(c).AlignItems(ui.Center).Children(func() {
			ui.Box(c.Key("ob-launch-badge-wrap")).Opacity(opBadge).Translate(0, offBadge).Children(func() {
				v.buildBrandBadge(c, p, 62, reduced)
			})

			ui.Box(c.Key("ob-launch-title-wrap")).Margin(28, 0, 0, 0).Opacity(opTitle).Translate(0, offTitle).Children(func() {
				ui.Text(c, m.OnboardingLaunchTitle()).
					FontSize(heroSize).FontWeight(600).LineHeight(1.14).LetterSpacing(-1.3).
					TextColor(p.Ink).TextAlign(ui.Center)
			})

			ui.Box(c.Key("ob-launch-slide-wrap")).Margin(40, 0, 0, 0).Opacity(opSlide).Translate(0, offSlide).Children(func() {
				liquidglass.BuildSlideToConfirm(c, lp, &v.st.Slide, liquidglass.SlideSpec{
					Key:          "ob-liquid-slide",
					Label:        m.OnboardingSlideLabel(),
					PendingLabel: m.OnboardingSlidePending(),
					MaxWidth:     maxSlideW,
					Reduced:      reduced,
					OnSweepStart: func(origin ui.Point) {
						v.startWaveAndComplete(c, origin)
					},
				})
			})
		})

		ui.Spacer(c).Grow(12)
	})
}

// buildBrandBadge 渲染居中悬浮的 Plume 羽灵玻璃徽章：真高斯蓝紫缓慢呼吸光晕 + 顶部 1px 内高光 + 透明双瓣羽毛 Logo。
func (v *view) buildBrandBadge(c *ui.Context, p theme.Palette, size float32, reduced bool) {
	d := p.DarkMix
	scale := liquidglass.Clamp32(float32(v.st.LogoPop.X), 0.90, 1.10)
	logoSz := size * 0.62
	rad := size * 0.29

	tileBg := liquidglass.MixColor(ui.RGB(255, 255, 255), ui.RGB(30, 32, 38), d)
	tileBorder := liquidglass.MixColor(ui.Color{R: 15, G: 23, B: 42, A: 20}, ui.Color{R: 255, G: 255, B: 255, A: 30}, d)
	tile := ui.Box(c.Key("ob-brand-tile")).Size(size, size).Radius(rad).Center().Shrink(0).
		Background(tileBg).Border(1, tileBorder).
		Shadow(0, 10, theme.Lerp(24, 28, d), -6, ui.RGBA(12, 18, 34, theme.Lerp(0.10, 0.44, d))).
		Shadow(0, 2, 6, -1, ui.RGBA(12, 18, 34, theme.Lerp(0.05, 0.24, d))).
		Scale(scale, scale)

	tile.Draw(func(painter *ui.Painter, r ui.Rect) {
		breathe := float32(0.5)
		if !reduced {
			painter.AnimationFrameRate(30)
			ms := math.Mod(float64(painter.Now().UnixMilli()), 5200.0)
			if ms < 0 {
				ms += 5200.0
			}
			breathe = float32(0.5 + 0.5*math.Sin(ms/5200.0*2*math.Pi))
		}
		blur1 := size * (0.58 + 0.10*breathe)
		blur2 := size * (0.44 + 0.08*(1-breathe))
		g1 := liquidglass.MixColor(ui.RGB(74, 146, 255), ui.RGB(62, 138, 255), d).Alpha(theme.Lerp(0.22, 0.34, d) * (0.78 + 0.22*breathe))
		g2 := liquidglass.MixColor(ui.RGB(146, 110, 252), ui.RGB(128, 94, 245), d).Alpha(theme.Lerp(0.18, 0.28, d) * (0.78 + 0.22*(1-breathe)))
		painter.Shadow(r, rad, -3, 2, blur1, 0, g1)
		painter.Shadow(r, rad, 4, 3, blur2, 0, g2)
	})
	tile.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		hi := liquidglass.MixColor(ui.Color{R: 255, G: 255, B: 255, A: 215}, ui.Color{R: 255, G: 255, B: 255, A: 42}, d)
		painter.Line(r.X+rad*0.7, r.Y+0.8, r.X+r.W-rad*0.7, r.Y+0.8, 1, hi)
	})
	tile.Children(func() {
		if bmp := brandLogoBitmap(); bmp != nil {
			ui.Image(c.Key("ob-brand-logo"), bmp).Size(logoSz, logoSz).Fit(ui.Contain)
		} else {
			ui.Icon(c, icons.Sparkles).Size(logoSz*0.75, logoSz*0.75).TextColor(p.Accent)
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
	winW, winH := c.Size()
	if origin.X <= 0 && origin.Y <= 0 {
		origin = ui.Point{X: winW * 0.5, Y: winH * 0.56}
	}
	v.st.Phase = PhaseWave
	v.st.Wave.Start(origin, c.Now(), func() {
		v.Overlays.OnboardingOpen = false
		v.st.Phase = PhaseLaunch
		if v.host.SetGlobalShortcutsSuspended != nil {
			v.host.SetGlobalShortcutsSuspended(false)
		}
	})
	c.AnimationFrame()
}
