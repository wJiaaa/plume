// context.go 提供当前窗口原生 ui.Theme 语义色映射、统一默认焦点环配置与双缓冲增量同步器。
// 每次双缓冲更新均从当前 *ui.Theme 派生以保留已附着的 ui.ThemeKey 扩展（palette / font / motion / markdownstyle / pointer），
// 并交替传递不同 *ui.Theme 指针驱动 MyGo 1.0 零重建更新全站 s.Palette.* 与字体。
package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	nativeLightTheme = ui.LightTheme()
	nativeDarkTheme  = ui.DarkTheme()
)

// BuildUITheme 将 Plume 语义色板完整映射为 MyGo 原生 ui.Theme（覆盖全部 22 个 s.Palette 令牌与默认焦点环），
// 并由调用方显式指定 dark 标记（窗口级 SetThemes 保持 lt.Dark=false / dt.Dark=true 以保留系统外观检测）。
func BuildUITheme(p Palette, dark bool, uiFont string) ui.Theme {
	return buildUIThemeFrom(nil, p, dark, uiFont)
}

// buildUIThemeFrom 从可选 base 派生 ui.Theme：结构体浅拷贝保留 base 附着的全部 ui.ThemeKey 扩展，
// 再以 Plume 语义色与统一基准指标完整覆写全部导出字段，确保 190ms 过渡与切肤期间不丢失 motion/markdownstyle/pointer 读取器。
func buildUIThemeFrom(base *ui.Theme, p Palette, dark bool, uiFont string) ui.Theme {
	var th ui.Theme
	if base != nil {
		th = *base
	}
	native := nativeLightTheme
	if dark {
		native = nativeDarkTheme
	}
	th.Dark = dark
	th.DisableAutoDimming = native.DisableAutoDimming
	th.DisabledOpacity = native.DisabledOpacity
	th.InactiveAccent = native.InactiveAccent
	th.FocusRingWidth = native.FocusRingWidth
	th.FocusRingOffset = 1.5
	th.ScrollbarWidth = native.ScrollbarWidth
	th.ScrollbarStyle = native.ScrollbarStyle
	th.ScrollbarStyle.TrackWidth = 8
	th.ScrollbarStyle.ThumbWidth = 4
	th.Radius = native.Radius
	th.FontSize = native.FontSize
	th.Font = uiFont
	th.Spacing = native.Spacing
	th.TooltipDelay = native.TooltipDelay
	th.TooltipWarm = native.TooltipWarm

	th.Background = p.Shell
	th.Surface = p.Card
	th.SurfaceHover = p.CardHover
	th.SurfacePressed = p.Elevated
	th.Border = p.Line
	th.BorderStrong = p.LineFloat
	th.Text = p.Ink
	th.TextMuted = p.InkMuted
	th.Accent = p.Accent
	th.AccentHover = p.Accent.MixOklab(p.Ink, 0.12)
	th.AccentPressed = p.Accent.MixOklab(p.Ink, 0.22)
	th.AccentText = p.OnAccent
	th.Danger = p.Danger
	th.Warning = p.Warning
	th.Success = p.Ok
	th.Selection = p.Accent.Alpha(Lerp(0.22, 0.34, p.DarkMix))
	th.Focus = p.Accent.Alpha(Lerp(0.45, 0.58, p.DarkMix))
	th.Scrollbar = p.Ink.Alpha(Lerp(0.24, 0.30, p.DarkMix))
	th.Inverse = p.Ink
	th.InverseText = p.Shell
	// 因为 MyGo 自绘菜单（输入框与可选文字的编辑菜单、混入编辑项的右键菜单）默认用 Accent 高亮，
	// 会显示成蓝底白字，所以这里与自绘弹层菜单行的悬停（primitive.ToneGhost：CardHover 底 + Ink 字）对齐。
	// CardHover 是半透明叠色，而 MyGo 判断危险项红字、次要文字在高亮上是否看得清时按不透明色算对比度，
	// 所以先叠到菜单面板底色（Background = Shell）上再交出去：看起来一样，对比度才算得对。
	th.MenuHighlight = p.CardHover.Over(p.Shell)
	th.MenuHighlightText = p.Ink
	return th
}

func matchesDefaultVisual(cur, def *ui.Theme) bool {
	return cur.Font == def.Font &&
		cur.Background == def.Background &&
		cur.Surface == def.Surface &&
		cur.Text == def.Text &&
		cur.Border == def.Border &&
		cur.ScrollbarStyle == def.ScrollbarStyle
}

func copyThemeVisualKeepingExtensions(def, src *ui.Theme) ui.Theme {
	th := *src
	th.Dark = def.Dark
	th.DisableAutoDimming = def.DisableAutoDimming
	th.DisabledOpacity = def.DisabledOpacity
	th.Background = def.Background
	th.Surface = def.Surface
	th.SurfaceHover = def.SurfaceHover
	th.SurfacePressed = def.SurfacePressed
	th.Border = def.Border
	th.Text = def.Text
	th.TextMuted = def.TextMuted
	th.Accent = def.Accent
	th.AccentHover = def.AccentHover
	th.AccentPressed = def.AccentPressed
	th.AccentText = def.AccentText
	th.InactiveAccent = def.InactiveAccent
	th.Danger = def.Danger
	th.Warning = def.Warning
	th.Success = def.Success
	th.Selection = def.Selection
	th.Focus = def.Focus
	th.FocusRingWidth = def.FocusRingWidth
	th.FocusRingOffset = def.FocusRingOffset
	th.Scrollbar = def.Scrollbar
	th.ScrollbarWidth = def.ScrollbarWidth
	th.ScrollbarStyle = def.ScrollbarStyle
	th.BorderStrong = def.BorderStrong
	th.Inverse = def.Inverse
	th.InverseText = def.InverseText
	th.MenuHighlight = def.MenuHighlight
	th.MenuHighlightText = def.MenuHighlightText
	th.Radius = def.Radius
	th.FontSize = def.FontSize
	th.Font = def.Font
	th.Spacing = def.Spacing
	th.TooltipDelay = def.TooltipDelay
	th.TooltipWarm = def.TooltipWarm
	return th
}

// AttachWindowTheme 在当前窗口现有主题 pair 上附加 ThemeKey 扩展，
// 保持 lt.Dark=false / dt.Dark=true 保护系统外观检测，并保留未接入 Plume 主题窗口的默认明暗配色。
func AttachWindowTheme(decorate func(*ui.Theme) *ui.Theme) {
	attachWindowThemes(safeCurrentContext(), decorate)
}

func attachWindowThemes(c *ui.Context, decorate func(*ui.Theme) *ui.Theme) {
	if c == nil || decorate == nil {
		return
	}
	cur := ui.Untrack(c.Theme)
	if cur == nil {
		cur = nativeLightTheme
	}
	lt := *cur
	dt := *cur
	if cur.Dark {
		if matchesDefaultVisual(cur, nativeDarkTheme) {
			lt = copyThemeVisualKeepingExtensions(nativeLightTheme, cur)
		}
	} else {
		if matchesDefaultVisual(cur, nativeLightTheme) {
			dt = copyThemeVisualKeepingExtensions(nativeDarkTheme, cur)
		}
	}
	lt.Dark = false
	dt.Dark = true
	c.SetThemes(decorate(&lt), decorate(&dt))
}

type themeSyncKey struct {
	uiFont    string
	darkMix   float32
	shell     s.Color
	card      s.Color
	cardHover s.Color
	input     s.Color
	elevated  s.Color
	float     s.Color
	line      s.Color
	lineFloat s.Color
	ink       s.Color
	inkMuted  s.Color
	accent    s.Color
	onAccent  s.Color
	danger    s.Color
	warning   s.Color
	ok        s.Color
}

func makeThemeSyncKey(p Palette, uiFont string) themeSyncKey {
	return themeSyncKey{
		uiFont:    uiFont,
		darkMix:   p.DarkMix,
		shell:     p.Shell,
		card:      p.Card,
		cardHover: p.CardHover,
		input:     p.Input,
		elevated:  p.Elevated,
		float:     p.Float,
		line:      p.Line,
		lineFloat: p.LineFloat,
		ink:       p.Ink,
		inkMuted:  p.InkMuted,
		accent:    p.Accent,
		onAccent:  p.OnAccent,
		danger:    p.Danger,
		warning:   p.Warning,
		ok:        p.Ok,
	}
}

func sameThemeColors(a, b themeSyncKey) bool {
	a.uiFont = ""
	b.uiFont = ""
	return a == b
}

type contextThemeSyncer struct {
	valid    bool
	lastKey  themeSyncKey
	slot     int
	lightBuf [2]ui.Theme
	darkBuf  [2]ui.Theme
}

func (cache *contextThemeSyncer) apply(c *ui.Context, p Palette, uiFont string) {
	cache.applyWith(c, p, uiFont, nil)
}

func (cache *contextThemeSyncer) applyWith(c *ui.Context, p Palette, uiFont string, decorate func(*ui.Theme) *ui.Theme) {
	if c == nil {
		return
	}
	key := makeThemeSyncKey(p, uiFont)
	if cache.valid && key == cache.lastKey {
		return
	}
	cur := ui.Untrack(c.Theme)
	wasValid := cache.valid
	colorsChanged := !wasValid || !sameThemeColors(cache.lastKey, key)
	nextSlot := 1 - cache.slot
	cache.lightBuf[nextSlot] = buildUIThemeFrom(cur, p, false, uiFont)
	cache.darkBuf[nextSlot] = buildUIThemeFrom(cur, p, true, uiFont)
	// 首帧或外部尚未附着 paletteKey 时执行 decorate；后续过渡帧已由 buildUIThemeFrom 继承 cur.extensions，避免重复拷贝 map。
	if decorate != nil {
		if _, hasPal := paletteKey.Lookup(cur); !wasValid || !hasPal {
			if next := decorate(&cache.lightBuf[nextSlot]); next != nil {
				cache.lightBuf[nextSlot] = *next
			}
			if next := decorate(&cache.darkBuf[nextSlot]); next != nil {
				cache.darkBuf[nextSlot] = *next
			}
		}
	}
	cache.slot = nextSlot
	cache.lastKey = key
	cache.valid = true
	// 仅在实际发生色板变更的已挂载帧（含 190ms 渐变帧、落定末帧与瞬切帧）抑制元素级 Colors 过渡，
	// 避免 HoverAttr/ThemedBox 触发 120–180ms 颜色滞后；纯字体切换（colorsChanged==false）严禁调用
	// c.DisableAnimations()，防止窗口全局 e.instant 误杀并发无关动画。
	if colorsChanged && (p.Animating || wasValid) {
		c.DisableAnimations()
	}
	c.SetThemes(&cache.lightBuf[nextSlot], &cache.darkBuf[nextSlot])
	c.SetTooltipStyle(tooltipCardStyle(p))
	c.SetMenuPresentation(ui.PopoverMenus)
}
