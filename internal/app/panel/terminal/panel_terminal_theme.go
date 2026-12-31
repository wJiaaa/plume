// panel_terminal_theme.go 维护本地终端主题适配、偏好映射与 SetTheme/SetFont/SetCopyOnSelect 外观增量同步。
package terminal

import (
	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateprefs "plume/internal/app/state/prefs"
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

func terminalCursorStyleFromPref(raw string) terminal.CursorStyle {
	switch raw {
	case stateprefs.TerminalCursorBar:
		return terminal.CursorBar
	case stateprefs.TerminalCursorUnderline:
		return terminal.CursorUnderline
	default:
		return terminal.CursorBlock
	}
}

func terminalCopyOnSelectFromPref(enabled bool) terminal.CopyOnSelect {
	if enabled {
		return terminal.CopyOnSelectClipboard
	}
	return terminal.CopyOnSelectNone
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
	// 终端配色必须调用 SetTheme(th, th)（UseTheme 仅对无 View 服务端终端生效）：
	// 过渡动画期间仅按量化 darkMix 步进同步，动画结束后再按精确 Shell/Ink 同步一次，兼顾流畅度与换肤工坊皮肤。
	targetMix := theme.QuantizedDarkMix(cur.DarkMix)
	needTheme := !st.TermDarkMixSet || st.TermDarkMix != targetMix
	if !cur.Animating {
		needTheme = needTheme || st.TermThemeBg != cur.Shell || st.TermThemeFg != cur.Ink
	}
	if needTheme {
		st.TermDarkMix = targetMix
		if cur.Animating {
			// 清空静止态精确色记录，保证过渡结束（!Animating）时一定回补最终精确配色。
			st.TermThemeBg = s.Color{}
			st.TermThemeFg = s.Color{}
		} else {
			st.TermThemeBg = cur.Shell
			st.TermThemeFg = cur.Ink
		}
		st.TermDarkMixSet = true
		th := terminalThemeFromColors(theme.ResolveTerminalColors(cur))
		st.Term.SetTheme(th, th)
	}
	wantFontFamily := ui.Untrack(a.app.ResolvedCodeFont)
	wantFontSize := ui.Untrack(a.app.Prefs.CodeFontSizeValue)
	if st.TermFontFamily != wantFontFamily || st.TermFontSize != wantFontSize {
		st.TermFontFamily = wantFontFamily
		st.TermFontSize = wantFontSize
		st.Term.SetFont(terminal.Font{Family: wantFontFamily, Size: wantFontSize, LineHeight: 1.2})
	}
	wantCopy := terminalCopyOnSelectFromPref(ui.Untrack(a.app.Prefs.TerminalCopyOnSelect))
	if !st.TermCopyOnSelectSet || st.TermCopyOnSelect != wantCopy {
		st.TermCopyOnSelect = wantCopy
		st.TermCopyOnSelectSet = true
		st.Term.SetCopyOnSelect(wantCopy)
	}
}
