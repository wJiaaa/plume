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
// 驱动明暗、强调色、对比度、自定义基底色与换肤工坊的 Oklab 平滑插值，并独立同步全局 UI 字体与原生 ui.Theme。
type Resolver struct {
	palette *ui.Memo[Palette]
	font    *ui.Signal[string]
	epoch   *ui.Signal[uint64]
	syncer  *contextThemeSyncer
}

// Get 返回当前帧的响应式 Palette 并订阅变更。
func (r *Resolver) Get() Palette { return r.palette.Get() }

// Peek 无订阅地读取当前 Palette。
func (r *Resolver) Peek() Palette { return r.palette.Peek() }

// Font 返回当前窗口的响应式 UI 字体栈读取器（与色板插值解耦，纯字体切换不触发色板闭包重算）。
func (r *Resolver) Font() ui.Reader[string] { return r.font }

// NewResolver 在当前窗口上下文中创建响应式主题解析器，跟随 target 信号平滑过渡并同步 ui.Theme。
func NewResolver(target func() Target) *Resolver {
	initT := snapshotTarget(ui.Untrack(target))
	initPal := computeSteadyPalette(initT)
	c := ui.Current()

	darkAnimSpec := ui.Animation{Duration: DarkDuration, Ease: motion.EaseOut, NonMotion: true}
	accentAnimSpec := ui.Animation{Duration: AccentDuration, Ease: motion.EaseOutStrong, NonMotion: true}
	contrastAnimSpec := ui.Animation{Duration: ContrastDuration, Ease: motion.EaseOut, NonMotion: true}

	wantDark := float32(0)
	if initT.dark {
		wantDark = 1
	}
	darkMixAnim := ui.NewAnimated(wantDark, darkAnimSpec)
	contrastAnim := ui.NewAnimated(float32(initT.contrast), contrastAnimSpec)
	progressAnim := ui.NewAnimated(1, darkAnimSpec)

	fromPal := initPal
	toPal := initPal
	shownPal := initPal
	curTarget := initT
	useFullMix := initT.hasSkin
	wasMoving := false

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
		if next.reduced {
			fromPal = nextPal
			toPal = nextPal
			shownPal = nextPal
			useFullMix = next.hasSkin
			wd := float32(0)
			if next.dark {
				wd = 1
			}
			darkMixAnim.Jump(wd)
			contrastAnim.Jump(float32(next.contrast))
			progressAnim.Jump(1)
			wasMoving = false
			epochSig.Set(epochSig.Peek() + 1)
			revSig.Set(revSig.Peek() + 1)
			return
		}

		// 若涉及皮肤、强调色或自定义基底色变化，统一走全色板 Oklab 插值；纯明暗/对比度走精确双轨。
		onlyDarkOrContrast := !prev.hasSkin && !next.hasSkin &&
			prev.accent == next.accent && prev.base == next.base && !useFullMix
		if onlyDarkOrContrast {
			wd := float32(0)
			if next.dark {
				wd = 1
			}
			if prev.dark != next.dark {
				darkMixAnim.Animate(wd, darkAnimSpec)
			}
			if prev.contrastQ != next.contrastQ {
				contrastAnim.Animate(float32(next.contrast), contrastAnimSpec)
			}
			toPal = nextPal
			wasMoving = true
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
		wasMoving = true
		revSig.Set(revSig.Peek() + 1)
	})

	palMemo := ui.NewMemo(func() Palette {
		_ = revSig.Get()
		ep := epochSig.Get()
		t := curTarget

		var p Palette
		moving := false
		if useFullMix {
			k := progressAnim.Get()
			if k >= 1-SnapEpsilon || progressAnim.Settled() {
				p = toPal
			} else {
				p = Mix(fromPal, toPal, max(0, k))
				p.HasCustomColors = fromPal.HasCustomColors || toPal.HasCustomColors
				moving = true
			}
		} else {
			dm := min(float32(1), max(float32(0), darkMixAnim.Get()))
			ct := contrastAnim.Get()
			wd := float32(0)
			if t.dark {
				wd = 1
			}
			darkMoving := !darkMixAnim.Settled() && math.Abs(float64(dm-wd)) > float64(SnapEpsilon)
			contrastMoving := !contrastAnim.Settled() && math.Abs(float64(ct)-t.contrast) > 0.002
			moving = darkMoving || contrastMoving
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
		p.Animating = moving
		p.Reduced = t.reduced
		p.Epoch = ep
		shownPal = p
		return p
	})

	// 监听插值落定：从 moving→settled 时同步底层轨道并递增 Epoch，防止组件层旧色回闪。
	ui.Watch(func() bool {
		return palMemo.Get().Animating
	}, func(nowMoving, _ bool) {
		if wasMoving && !nowMoving {
			wasMoving = false
			if useFullMix && !curTarget.hasSkin {
				useFullMix = false
				wd := float32(0)
				if curTarget.dark {
					wd = 1
				}
				darkMixAnim.Jump(wd)
				contrastAnim.Jump(float32(curTarget.contrast))
			}
			epochSig.Set(epochSig.Peek() + 1)
		} else {
			wasMoving = nowMoving
		}
	})

	syncer := &contextThemeSyncer{}
	type themeSyncSample struct {
		p    Palette
		font string
	}
	// 同时订阅色板与独立字体信号：纯字体切换时也能精准同步原生 ui.Theme.Font，而不会触发色板插值重算。
	ui.Watch(func() themeSyncSample {
		return themeSyncSample{p: palMemo.Get(), font: fontSig.Get()}
	}, func(cur, _ themeSyncSample) {
		syncer.apply(c, cur.p, cur.font)
	})

	return &Resolver{palette: palMemo, font: fontSig, epoch: epochSig, syncer: syncer}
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
