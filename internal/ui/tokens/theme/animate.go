package theme

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"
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

type accentTrack struct {
	initialized bool
	from        ui.Color
	to          ui.Color
	shown       ui.Color
}

type epochTrack struct {
	initialized  bool
	wasAnimating bool
	lastDark     bool
	lastAccent   ui.Color
	lastContrast float64
	lastBase     BaseColors
	epoch        uint64
}

type baseColorsTrack struct {
	initialized bool
	from        BaseColors
	to          BaseColors
	shown       BaseColors
}

// paletteEndpointCache 在根节点缓存当前 (accent, contrast, base) 对应的浅/深端点调色板，
// 稳态与明暗过渡期间无需每帧重算 50+ 路 Oklab 衍生色。
type paletteEndpointCache struct {
	accent   ui.Color
	contrast float32
	base     BaseColors
	hasLight bool
	hasDark  bool
	light    Palette
	dark     Palette
}

func (c *paletteEndpointCache) get(dark bool, accent ui.Color, contrast float32, base BaseColors) Palette {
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

func mixOptionalColor(a, b ui.Color, t float32, dark bool, isFg bool) ui.Color {
	fallback := func(c ui.Color) ui.Color {
		if c.A > 0 {
			return c
		}
		bg, fg := (BaseColors{}).ResolvePair(dark)
		if isFg {
			return fg
		}
		return bg
	}
	return fallback(a).MixOklab(fallback(b), t)
}

func mixBaseColors(a, b BaseColors, t float32) BaseColors {
	if !a.HasCustom() && !b.HasCustom() {
		return BaseColors{}
	}
	return BaseColors{
		LightBg: mixOptionalColor(a.LightBg, b.LightBg, t, false, false),
		LightFg: mixOptionalColor(a.LightFg, b.LightFg, t, false, true),
		DarkBg:  mixOptionalColor(a.DarkBg, b.DarkBg, t, true, false),
		DarkFg:  mixOptionalColor(a.DarkFg, b.DarkFg, t, true, true),
	}
}

// Resolve 在窗口根节点驱动明暗、强调色与界面对比度的平滑 Oklab 插值。
func Resolve(c *ui.Context, targetDark bool, targetAccent ui.Color, targetContrast float64, reduced bool) Palette {
	return ResolveWithColors(c, targetDark, targetAccent, targetContrast, BaseColors{}, reduced)
}

// ResolveWithColors 在 Resolve 基础上增加自定义浅/深背景与前景色的平滑 Oklab 插值与 Epoch 世代同步。
func ResolveWithColors(c *ui.Context, targetDark bool, targetAccent ui.Color, targetContrast float64, targetBase BaseColors, reduced bool) Palette {
	if targetAccent.A == 0 {
		targetAccent = ui.Hex("#339cff")
	}
	root := c.Root()
	wantDark := float32(0)
	if targetDark {
		wantDark = 1
	}

	var darkMix float32
	if reduced {
		darkMix = root.Jump("plume-theme-dark", wantDark)
	} else {
		darkMix = root.AnimateTo("plume-theme-dark", wantDark, ui.Animation{
			Duration:  DarkDuration,
			Ease:      motion.EaseOutStrong,
			NonMotion: true,
		})
	}
	darkMix = min(float32(1), max(float32(0), darkMix))

	var contrast float32
	if reduced {
		contrast = root.Jump("plume-theme-contrast", float32(targetContrast))
	} else {
		contrast = root.AnimateTo("plume-theme-contrast", float32(targetContrast), ui.Animation{
			Duration:  ContrastDuration,
			Ease:      motion.EaseOut,
			NonMotion: true,
		})
	}

	accTrack := ui.Local(root, "plume-theme-accent-track", func() accentTrack { return accentTrack{} })
	accent := targetAccent
	accentMoving := false
	if !accTrack.initialized || reduced {
		accTrack.initialized = true
		accTrack.from = targetAccent
		accTrack.to = targetAccent
		accTrack.shown = targetAccent
		root.Jump("plume-theme-accent-k", 1)
	} else {
		if targetAccent != accTrack.to {
			accTrack.from = accTrack.shown
			accTrack.to = targetAccent
			root.Jump("plume-theme-accent-k", 0)
		}
		k := root.AnimateTo("plume-theme-accent-k", 1, ui.Animation{
			Duration:  AccentDuration,
			Ease:      motion.EaseOutStrong,
			NonMotion: true,
		})
		if k >= 1-SnapEpsilon {
			accTrack.from = accTrack.to
			accTrack.shown = accTrack.to
		} else {
			accTrack.shown = accTrack.from.MixOklab(accTrack.to, max(0, k))
			accentMoving = true
		}
		accent = accTrack.shown
	}

	baseTrack := ui.Local(root, "plume-theme-base-track", func() baseColorsTrack { return baseColorsTrack{} })
	shownBase := targetBase
	baseMoving := false
	if !baseTrack.initialized || reduced {
		baseTrack.initialized = true
		baseTrack.from = targetBase
		baseTrack.to = targetBase
		baseTrack.shown = targetBase
		root.Jump("plume-theme-base-k", 1)
	} else {
		if targetBase != baseTrack.to {
			baseTrack.from = baseTrack.shown
			baseTrack.to = targetBase
			root.Jump("plume-theme-base-k", 0)
		}
		k := root.AnimateTo("plume-theme-base-k", 1, ui.Animation{
			Duration:  AccentDuration,
			Ease:      motion.EaseOutStrong,
			NonMotion: true,
		})
		if k >= 1-SnapEpsilon {
			baseTrack.from = baseTrack.to
			baseTrack.shown = baseTrack.to
		} else {
			baseTrack.shown = mixBaseColors(baseTrack.from, baseTrack.to, max(0, k))
			baseMoving = true
		}
		shownBase = baseTrack.shown
	}

	darkMoving := math.Abs(float64(darkMix-wantDark)) > float64(SnapEpsilon)
	contrastMoving := math.Abs(float64(contrast)-targetContrast) > 0.002
	animating := darkMoving || accentMoving || contrastMoving || baseMoving

	ep := ui.Local(root, "plume-theme-epoch-track", func() epochTrack { return epochTrack{} })
	if !ep.initialized {
		ep.initialized = true
		ep.lastDark = targetDark
		ep.lastAccent = targetAccent
		ep.lastContrast = targetContrast
		ep.lastBase = targetBase
	} else if ep.wasAnimating && !animating {
		ep.epoch++
		ep.lastDark = targetDark
		ep.lastAccent = targetAccent
		ep.lastContrast = targetContrast
		ep.lastBase = targetBase
	} else if !animating && (targetDark != ep.lastDark || targetAccent != ep.lastAccent || targetBase != ep.lastBase || math.Abs(targetContrast-ep.lastContrast) > 0.002) {
		ep.epoch++
		ep.lastDark = targetDark
		ep.lastAccent = targetAccent
		ep.lastContrast = targetContrast
		ep.lastBase = targetBase
	}
	ep.wasAnimating = animating

	palCache := ui.Local(root, "plume-theme-palette-cache", func() paletteEndpointCache { return paletteEndpointCache{} })
	var p Palette
	switch {
	case darkMix <= SnapEpsilon:
		p = palCache.get(false, accent, contrast, shownBase)
	case darkMix >= 1-SnapEpsilon:
		p = palCache.get(true, accent, contrast, shownBase)
	default:
		light := palCache.get(false, accent, contrast, shownBase)
		dark := palCache.get(true, accent, contrast, shownBase)
		p = Mix(light, dark, darkMix)
		p.HasCustomColors = shownBase.HasCustom()
	}
	p.Animating = animating
	p.Reduced = reduced
	p.Epoch = ep.epoch
	return p
}

var (
	nativeLightTheme = ui.LightTheme()
	nativeDarkTheme  = ui.DarkTheme()
)

type appliedThemeCache struct {
	valid     bool
	base      ui.Theme
	uiFont    string
	custom    bool
	qMix      float32
	shell     ui.Color
	card      ui.Color
	cardHover ui.Color
	elevated  ui.Color
	line      ui.Color
	ink       ui.Color
	inkMuted  ui.Color
	accent    ui.Color
	onAccent  ui.Color
	theme     ui.Theme
}

// ApplyContext 同步原生 ui.Theme 语义色与滚动条宽度（不改动 UI 字体）。
func ApplyContext(c *ui.Context, p Palette) {
	ApplyContextWithFont(c, p, "")
}

// ApplyContextWithFont 在 ApplyContext 基础上同步全局 UI 字体栈，并在皮肤激活或自定义基底色下同步原生控件色板。
func ApplyContextWithFont(c *ui.Context, p Palette, uiFont string) {
	cache := ui.Local(c.Root(), "plume-applied-theme", func() appliedThemeCache { return appliedThemeCache{} })
	cur := *c.Theme()
	custom := p.HasSkin || p.HasCustomColors
	qMix := QuantizedDarkMix(p.DarkMix)
	sameInputs := cache.valid &&
		cache.uiFont == uiFont &&
		cache.custom == custom &&
		cache.qMix == qMix &&
		(!custom || (cache.shell == p.Shell &&
			cache.card == p.Card &&
			cache.cardHover == p.CardHover &&
			cache.elevated == p.Elevated &&
			cache.line == p.Line &&
			cache.ink == p.Ink &&
			cache.inkMuted == p.InkMuted &&
			cache.accent == p.Accent &&
			cache.onAccent == p.OnAccent))
	if sameInputs && cur == cache.theme {
		return
	}
	if sameInputs && cur == cache.base {
		c.SetTheme(&cache.theme)
		return
	}
	th := cur
	th.ScrollbarStyle.TrackWidth = 8
	th.ScrollbarStyle.ThumbWidth = 4
	th.Font = uiFont
	if custom {
		th.Background = p.Shell
		th.Surface = p.Card
		th.SurfaceHover = p.CardHover
		th.SurfacePressed = p.Elevated
		th.Border = p.Line
		th.Text = p.Ink
		th.TextMuted = p.InkMuted
		th.Accent = p.Accent
		th.AccentText = p.OnAccent
		th.Inverse = p.Ink
		th.InverseText = p.Shell
		th.Scrollbar = p.Ink.Alpha(Lerp(0.24, 0.30, p.DarkMix))
	} else if qMix > 0 && qMix < 1 {
		lt, dt := nativeLightTheme, nativeDarkTheme
		th.Background = lt.Background.MixOklab(dt.Background, qMix)
		th.Surface = lt.Surface.MixOklab(dt.Surface, qMix)
		th.SurfaceHover = lt.SurfaceHover.MixOklab(dt.SurfaceHover, qMix)
		th.SurfacePressed = lt.SurfacePressed.MixOklab(dt.SurfacePressed, qMix)
		th.Border = lt.Border.MixOklab(dt.Border, qMix)
		th.Text = lt.Text.MixOklab(dt.Text, qMix)
		th.TextMuted = lt.TextMuted.MixOklab(dt.TextMuted, qMix)
		th.Inverse = lt.Inverse.MixOklab(dt.Inverse, qMix)
		th.InverseText = lt.InverseText.MixOklab(dt.InverseText, qMix)
		th.Scrollbar = lt.Scrollbar.MixOklab(dt.Scrollbar, qMix)
	}
	cache.valid = true
	cache.base = cur
	cache.uiFont = uiFont
	cache.custom = custom
	cache.qMix = qMix
	cache.shell = p.Shell
	cache.card = p.Card
	cache.cardHover = p.CardHover
	cache.elevated = p.Elevated
	cache.line = p.Line
	cache.ink = p.Ink
	cache.inkMuted = p.InkMuted
	cache.accent = p.Accent
	cache.onAccent = p.OnAccent
	cache.theme = th
	c.SetTheme(&cache.theme)
}
