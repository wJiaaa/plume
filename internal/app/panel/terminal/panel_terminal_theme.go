// panel_terminal_theme.go 维护本地终端主题适配与 SetTheme/SetFont 外观增量同步（配色计算统一由 tokens/theme 提供）。
package terminal

import (
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func terminalThemeFromColors(c theme.TerminalColors) *terminal.Theme {
	return &terminal.Theme{
		Background: c.Background,
		Foreground: c.Foreground,
		Cursor:     c.Cursor,
		CursorText: c.CursorText,
		Selection:  c.Selection,
		Palette:    c.Palette,
	}
}

var (
	plumeTerminalLightTheme = terminalThemeFromColors(theme.MixTerminalColors(0))
	plumeTerminalDarkTheme  = terminalThemeFromColors(theme.MixTerminalColors(1))
)

// MixTerminalTheme 按连续 darkMix∈[0,1] 对终端背景、前景、光标与 16 色 ANSI 槽做 Oklab 平滑插值，
// 避免主题明暗过渡期间终端区域提前硬切为深黑/纯白。
func MixTerminalTheme(darkMix float32) *terminal.Theme {
	if darkMix <= 0.002 {
		return plumeTerminalLightTheme
	}
	if darkMix >= 0.998 {
		return plumeTerminalDarkTheme
	}
	return terminalThemeFromColors(theme.MixTerminalColors(darkMix))
}

func (a *view) syncTerminalAppearance(st *TabState, pal ui.Reader[theme.Palette]) {
	if st == nil || st.Term == nil {
		return
	}
	var cur theme.Palette
	if pal != nil {
		cur = pal.Peek()
	} else {
		cur = theme.Peek()
	}
	// 终端配色必须调用 SetTheme(th, th)（UseTheme 仅对无 View 服务端终端生效），
	// 并按 (darkMix, shell, ink) 缓存同步：兼顾明暗过渡、自定义基底色与换肤工坊皮肤。
	targetMix := theme.QuantizedDarkMix(cur.DarkMix)
	if !st.TermDarkMixSet || st.TermDarkMix != targetMix || st.TermThemeBg != cur.Shell || st.TermThemeFg != cur.Ink {
		st.TermDarkMix = targetMix
		st.TermThemeBg = cur.Shell
		st.TermThemeFg = cur.Ink
		st.TermDarkMixSet = true
		th := terminalThemeFromColors(theme.ResolveTerminalColors(cur))
		st.Term.SetTheme(th, th)
	}
	wantFontFamily := a.app.ResolvedCodeFont()
	wantFontSize := a.app.Prefs.CodeFontSizeValue()
	if st.TermFontFamily != wantFontFamily || st.TermFontSize != wantFontSize {
		st.TermFontFamily = wantFontFamily
		st.TermFontSize = wantFontSize
		st.Term.SetFont(terminal.Font{Family: wantFontFamily, Size: wantFontSize, LineHeight: 1.2})
	}
}
