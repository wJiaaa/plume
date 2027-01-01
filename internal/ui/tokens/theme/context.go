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

func applyThemeDecorators(base *ui.Theme, decorate []func(*ui.Theme) *ui.Theme) *ui.Theme {
	cur := base
	for _, fn := range decorate {
		if fn == nil {
			continue
		}
		if next := fn(cur); next != nil {
			cur = next
		}
	}
	return cur
}

// bindNativeThemes 为不接入 Plume 色板的原生外观窗口一次性挂载 ThemeKey 扩展，
// 直接基于 MyGo 原生浅/深主题副本构建并单次调用 c.SetThemes，保持 lt.Dark=false / dt.Dark=true 跟随系统外观。
func bindNativeThemes(c *ui.Context, decorate []func(*ui.Theme) *ui.Theme) {
	if c == nil {
		return
	}
	lt := *nativeLightTheme
	dt := *nativeDarkTheme
	lt.Dark = false
	dt.Dark = true
	c.SetThemes(applyThemeDecorators(&lt, decorate), applyThemeDecorators(&dt, decorate))
}

type themeSyncKey struct {
	uiFont    string
	darkMix   float32
	shell     s.Color
	card      s.Color
	cardHover s.Color
	elevated  s.Color
	// 因为 apply 在 key 守卫后调用 tooltipCardStyle(p) 实读 cur.Float，
	// 所以保留 float 防止仅变更深色 Float 的皮肤漏刷 Tooltip 底色。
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

func (cache *contextThemeSyncer) apply(c *ui.Context, p Palette, uiFont string, decorate []func(*ui.Theme) *ui.Theme) {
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
	// 首帧或外部尚未附着 paletteKey 时一次性应用全部 ThemeKey 装饰器；
	// 后续过渡帧已由 buildUIThemeFrom 继承 cur.extensions，避免重复拷贝 map。
	if len(decorate) > 0 {
		if _, hasPal := paletteKey.Lookup(cur); !wasValid || !hasPal {
			if next := applyThemeDecorators(&cache.lightBuf[nextSlot], decorate); next != nil {
				cache.lightBuf[nextSlot] = *next
			}
			if next := applyThemeDecorators(&cache.darkBuf[nextSlot], decorate); next != nil {
				cache.darkBuf[nextSlot] = *next
			}
		}
	}
	cache.slot = nextSlot
	cache.lastKey = key
	cache.valid = true
	// 常规明暗渐变期（p.Reduced=false）依赖 Resolver 终值首帧保锁 + AfterFrame 释放，
	// 严禁调用 c.DisableAnimations() 避免全局 e.instant 误杀窗口内并发无关动画；
	// 仅在 ReduceMotion 瞬切色板时调用一次，保证全站 HoverAttr/FieldFocusSpec 控件单帧落定无色滞。
	if colorsChanged && wasValid && p.Reduced {
		c.DisableAnimations()
	}
	c.SetThemes(&cache.lightBuf[nextSlot], &cache.darkBuf[nextSlot])
	c.SetTooltipStyle(tooltipCardStyle(p))
	c.SetMenuPresentation(ui.PopoverMenus)
}
