// animate.go 提供 MyGo 1.0 响应式主题解析器（Resolver），统一驱动明暗、强调色、对比度、自定义基底色与皮肤的 Oklab 平滑插值。
package theme

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
)

const (
	// DarkDuration 控制明暗主题切换的总时长：快起柔收，首帧即有明显响应，190ms 干脆落定。
	DarkDuration = 190 * time.Millisecond
	// AccentDuration 控制强调色切换时长。
	AccentDuration = 140 * time.Millisecond
	// ContrastDuration 控制对比度调整平滑时长。
	ContrastDuration = 90 * time.Millisecond
	// SnapEpsilon 判定主题通道是否已收敛至稳态的极小阈值。
	SnapEpsilon = float32(0.001)
)

// Target 描述窗口期望的目标主题配置（由偏好信号、系统外观与皮肤覆写汇总生成）。
type Target struct {
	Dark     bool
	Accent   s.Color
	Contrast float64
	Base     BaseColors
	Skin     *SkinOverride
	Reduced  bool
	UIFont   string
}

type targetSnapshot struct {
	dark      bool
	accent    s.Color
	contrast  float64
	contrastQ int32
	base      BaseColors
	hasSkin   bool
	skin      SkinOverride
	reduced   bool
	uiFont    string
}

func snapshotTarget(t Target) targetSnapshot {
	if t.Accent.A == 0 {
		t.Accent = AccentBlue
	}
	snap := targetSnapshot{
		dark:      t.Dark,
		accent:    t.Accent,
		contrast:  t.Contrast,
		contrastQ: int32(math.Round(t.Contrast * 1000)),
		base:      t.Base,
		reduced:   t.Reduced,
		uiFont:    t.UIFont,
	}
	if t.Skin != nil {
		snap.hasSkin = true
		snap.skin = *t.Skin
		if snap.skin.Accent.A == 0 {
			snap.skin.Accent = t.Accent
		}
	}
	return snap
}

func sameTargetVisual(a, b targetSnapshot) bool {
	return a.dark == b.dark &&
		a.accent == b.accent &&
		a.contrastQ == b.contrastQ &&
		a.base == b.base &&
		a.hasSkin == b.hasSkin &&
		a.skin == b.skin
}

func computeSteadyPalette(t targetSnapshot) Palette {
	var p Palette
	if t.hasSkin {
		p = ApplySkin(Compute(t.skin.Dark, t.skin.Accent, t.contrast), t.skin)
	} else {
		p = ComputeWithColors(t.dark, t.accent, t.contrast, t.base)
	}
	p.Reduced = t.reduced
	return p
}

// Resolver 是窗口级响应式主题解析器：在视图挂载期创建一次，通过 MyGo 1.0 Animated 数值与信号
// 驱动明暗、强调色、对比度、自定义基底色与换肤工坊的 Oklab 平滑插值，并提供独立的全局 UI 字体读取器。
// 原生 ui.Theme 同步由窗口挂载期唯一的 theme.Bind(res, ...) 统一接管，避免重复 SetThemes。
type Resolver struct {
	palette *ui.Memo[Palette]
	font    *ui.Signal[string]
	epoch   *ui.Signal[uint64]
}

// Get 返回当前帧的响应式 Palette 并订阅变更。
func (r *Resolver) Get() Palette { return r.palette.Get() }

// Peek 无订阅地读取当前 Palette。
func (r *Resolver) Peek() Palette { return r.palette.Peek() }

// Font 返回当前窗口的响应式 UI 字体栈读取器（与色板插值解耦，纯字体切换不触发色板闭包重算）。
func (r *Resolver) Font() ui.Reader[string] { return r.font }

func darkFloat(dark bool) float32 {
	if dark {
		return 1
	}
	return 0
}

// NewResolver 在当前窗口上下文中创建响应式主题解析器，跟随 target 信号平滑过渡色板与 UI 字体。
func NewResolver(target func() Target) *Resolver {
	c := ui.Current()
	initT := snapshotTarget(ui.Untrack(target))
	initPal := computeSteadyPalette(initT)

	darkAnimSpec := ui.Animation{Duration: DarkDuration, Ease: motion.EaseOut, NonMotion: true}
	accentAnimSpec := ui.Animation{Duration: AccentDuration, Ease: motion.EaseOutStrong, NonMotion: true}
	contrastAnimSpec := ui.Animation{Duration: ContrastDuration, Ease: motion.EaseOut, NonMotion: true}

	darkMixAnim := ui.NewAnimated(darkFloat(initT.dark), darkAnimSpec)
	contrastAnim := ui.NewAnimated(float32(initT.contrast), contrastAnimSpec)
	progressAnim := ui.NewAnimated(1, darkAnimSpec)

	fromPal := initPal
	toPal := initPal
	shownPal := initPal
	curTarget := initT
	useFullMix := initT.hasSkin
	holdAnimating := false
	settleGen := uint64(0)
	disposed := false
	ui.OnCleanup(func() { disposed = true })

	epochSig := ui.NewSignal(uint64(0))
	revSig := ui.NewSignal(uint64(0))
	fontSig := ui.NewSignal(initT.uiFont)
	var epCache paletteEndpointCache

	ui.Watch(func() targetSnapshot {
		return snapshotTarget(target())
	}, func(next, _ targetSnapshot) {
		visualChanged := !sameTargetVisual(curTarget, next)
		fontChanged := curTarget.uiFont != next.uiFont
		reducedChanged := curTarget.reduced != next.reduced
		if !visualChanged && !fontChanged && !reducedChanged {
			return
		}
		prev := curTarget
		curTarget = next
		if fontChanged {
			fontSig.Set(next.uiFont)
		}
		if !visualChanged {
			if reducedChanged {
				shownPal.Reduced = next.reduced
				revSig.Set(revSig.Peek() + 1)
			}
			return
		}

		nextPal := computeSteadyPalette(next)
		settleGen++
		if next.reduced {
			fromPal = nextPal
			toPal = nextPal
			shownPal = nextPal
			useFullMix = next.hasSkin
			darkMixAnim.Jump(darkFloat(next.dark))
			contrastAnim.Jump(float32(next.contrast))
			progressAnim.Jump(1)
			holdAnimating = false
			epochSig.Set(epochSig.Peek() + 1)
			revSig.Set(revSig.Peek() + 1)
			return
		}

		// 若涉及皮肤、强调色或自定义基底色变化，统一走全色板 Oklab 插值；纯明暗/对比度走精确双轨。
		onlyDarkOrContrast := !prev.hasSkin && !next.hasSkin &&
			prev.accent == next.accent && prev.base == next.base && !useFullMix
		if onlyDarkOrContrast {
			if prev.dark != next.dark {
				darkMixAnim.Animate(darkFloat(next.dark), darkAnimSpec)
			}
			if prev.contrastQ != next.contrastQ {
				contrastAnim.Animate(float32(next.contrast), contrastAnimSpec)
			}
			toPal = nextPal
			holdAnimating = true
			revSig.Set(revSig.Peek() + 1)
			return
		}

		fromPal = shownPal
		toPal = nextPal
		useFullMix = true
		durSpec := darkAnimSpec
		if !prev.hasSkin && !next.hasSkin && prev.dark == next.dark {
			durSpec = accentAnimSpec
		}
		progressAnim.Jump(0)
		progressAnim.Animate(1, durSpec)
		holdAnimating = true
		revSig.Set(revSig.Peek() + 1)
	})

	type palEval struct {
		p           Palette
		trackMoving bool
	}
	evalMemo := ui.NewMemo(func() palEval {
		_ = revSig.Get()
		ep := epochSig.Get()
		t := curTarget

		var p Palette
		trackMoving := false
		if useFullMix {
			k := progressAnim.Get()
			if k >= 1-SnapEpsilon || progressAnim.Settled() {
				p = toPal
			} else {
				p = Mix(fromPal, toPal, max(0, k))
				p.HasCustomColors = fromPal.HasCustomColors || toPal.HasCustomColors
				trackMoving = true
			}
		} else {
			dm := min(float32(1), max(float32(0), darkMixAnim.Get()))
			ct := contrastAnim.Get()
			wd := darkFloat(t.dark)
			darkMoving := !darkMixAnim.Settled() && math.Abs(float64(dm-wd)) > float64(SnapEpsilon)
			contrastMoving := !contrastAnim.Settled() && math.Abs(float64(ct)-t.contrast) > 0.002
			trackMoving = darkMoving || contrastMoving
			switch {
			case dm <= SnapEpsilon:
				p = epCache.get(false, t.accent, ct, t.base)
			case dm >= 1-SnapEpsilon:
				p = epCache.get(true, t.accent, ct, t.base)
			default:
				light := epCache.get(false, t.accent, ct, t.base)
				dark := epCache.get(true, t.accent, ct, t.base)
				p = Mix(light, dark, dm)
				p.HasCustomColors = t.base.HasCustom()
			}
		}
		// 终值首帧因 holdAnimating 仍保持 Animating=true，待下一拍 Post 释放后再恢复控件颜色过渡，
		// 避免终值变色当帧重开 Hover/FieldFocus 过渡触发 120–180ms 幽灵滞后。
		p.Animating = trackMoving || holdAnimating
		p.Reduced = t.reduced
		p.Epoch = ep
		shownPal = p
		return palEval{p: p, trackMoving: trackMoving}
	})
	palMemo := ui.NewMemo(func() Palette { return evalMemo.Get().p })

	type settleSample struct {
		moving bool
		rev    uint64
	}
	// 监听插值轨道归零：经 c.Post 在终值首帧之后释放 holdAnimating、同步底层轨道并递增 Epoch，
	// 既不受 !e.dirty() 早退跳过 AfterFrame 影响，也不调用 DisableAnimations 误杀并发无关动画。
	ui.Watch(func() settleSample {
		return settleSample{moving: evalMemo.Get().trackMoving, rev: revSig.Get()}
	}, func(cur, _ settleSample) {
		if cur.moving || !holdAnimating {
			return
		}
		gen := settleGen
		c.Post(func() {
			if disposed || !holdAnimating || settleGen != gen {
				return
			}
			holdAnimating = false
			if useFullMix && !curTarget.hasSkin {
				useFullMix = false
				darkMixAnim.Jump(darkFloat(curTarget.dark))
				contrastAnim.Jump(float32(curTarget.contrast))
			}
			epochSig.Set(epochSig.Peek() + 1)
		})
	})

	return &Resolver{palette: palMemo, font: fontSig, epoch: epochSig}
}

type paletteEndpointCache struct {
	accent   s.Color
	contrast float32
	base     BaseColors
	hasLight bool
	hasDark  bool
	light    Palette
	dark     Palette
}

func (c *paletteEndpointCache) get(dark bool, accent s.Color, contrast float32, base BaseColors) Palette {
	if c.accent != accent || c.contrast != contrast || c.base != base {
		c.accent = accent
		c.contrast = contrast
		c.base = base
		c.hasLight = false
		c.hasDark = false
	}
	if dark {
		if !c.hasDark {
			c.dark = ComputeWithColors(true, accent, float64(contrast), base)
			c.hasDark = true
		}
		return c.dark
	}
	if !c.hasLight {
		c.light = ComputeWithColors(false, accent, float64(contrast), base)
		c.hasLight = true
	}
	return c.light
}
