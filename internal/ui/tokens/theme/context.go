// context.go 提供当前窗口原生 ui.Theme 语义色、滚动条样式与全局 UI 字体的增量缓存同步。
package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	nativeLightTheme = ui.LightTheme()
	nativeDarkTheme  = ui.DarkTheme()
)

type contextThemeSyncer struct {
	valid      bool
	base       ui.Theme
	uiFont     string
	custom     bool
	qMix       float32
	shell      s.Color
	card       s.Color
	cardHover  s.Color
	elevated   s.Color
	line       s.Color
	ink        s.Color
	inkMuted   s.Color
	accent     s.Color
	onAccent   s.Color
	lightTheme ui.Theme
	darkTheme  ui.Theme
}

func (cache *contextThemeSyncer) apply(c *ui.Context, p Palette, uiFont string) {
	if c == nil {
		return
	}
	cur := *ui.Untrack(c.Theme)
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
	if sameInputs && (cur == cache.lightTheme || cur == cache.darkTheme) {
		return
	}
	if sameInputs && cur == cache.base {
		c.SetThemes(&cache.lightTheme, &cache.darkTheme)
		return
	}
	applyChrome := func(base ui.Theme) ui.Theme {
		base.ScrollbarStyle.TrackWidth = 8
		base.ScrollbarStyle.ThumbWidth = 4
		base.Font = uiFont
		return base
	}
	lt, dt := applyChrome(*nativeLightTheme), applyChrome(*nativeDarkTheme)
	if custom {
		applyCustom := func(th ui.Theme) ui.Theme {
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
			return th
		}
		lt, dt = applyCustom(lt), applyCustom(dt)
	} else if qMix > 0 && qMix < 1 {
		mixTheme := func(th ui.Theme) ui.Theme {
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
			return th
		}
		lt, dt = mixTheme(lt), mixTheme(dt)
	}
	lt.Dark = false
	dt.Dark = true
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
	cache.lightTheme = lt
	cache.darkTheme = dt
	c.SetThemes(&cache.lightTheme, &cache.darkTheme)
}

// ApplyContext 在当前窗口同步原生 ui.Theme 语义色与滚动条宽度（不改动 UI 字体）。
func ApplyContext(p Palette) {
	ApplyContextWithFont(p, "")
}

// ApplyContextWithFont 在当前窗口同步全局 UI 字体栈与自定义皮肤/基底色的原生控件色板。
func ApplyContextWithFont(p Palette, uiFont string) {
	var syncer contextThemeSyncer
	syncer.apply(ui.Current(), p, uiFont)
}
