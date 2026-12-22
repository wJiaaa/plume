// terminal.go 提供主界面本地终端与插件受管终端共享的无状态终端配色与连续 DarkMix 插值函数。
package theme

import s "github.com/egoist/mygo/style"

// TerminalColors 描述原生终端的背景、前景、光标、选区与 16 色 ANSI 槽配色。
type TerminalColors struct {
	Background s.Color
	Foreground s.Color
	Cursor     s.Color
	CursorText s.Color
	Selection  s.Color
	Palette    [16]s.Color
}

func terminalColorsFromPalette(tp TerminalPalette) TerminalColors {
	return TerminalColors{
		Background: tp.Background,
		Foreground: tp.Foreground,
		Cursor:     tp.Foreground,
		CursorText: tp.Background,
		Selection:  tp.Selection,
		Palette:    tp.ANSI,
	}
}

var (
	terminalLightColors = terminalColorsFromPalette(TerminalLightPalette)
	terminalDarkColors  = terminalColorsFromPalette(TerminalDarkPalette)
)

// MixTerminalColors 按连续 darkMix∈[0,1] 对终端背景、前景、光标与 16 色 ANSI 槽做 Oklab 平滑插值，
// 避免明暗主题过渡期间终端区域提前硬切为纯黑或纯白。
func MixTerminalColors(darkMix float32) TerminalColors {
	if darkMix <= 0.002 {
		return terminalLightColors
	}
	if darkMix >= 0.998 {
		return terminalDarkColors
	}
	l, d := terminalLightColors, terminalDarkColors
	out := TerminalColors{
		Background: l.Background.MixOklab(d.Background, darkMix),
		Foreground: l.Foreground.MixOklab(d.Foreground, darkMix),
		Cursor:     l.Cursor.MixOklab(d.Cursor, darkMix),
		CursorText: l.CursorText.MixOklab(d.CursorText, darkMix),
		Selection:  l.Selection.MixOklab(d.Selection, darkMix),
	}
	for i := range out.Palette {
		out.Palette[i] = l.Palette[i].MixOklab(d.Palette[i], darkMix)
	}
	return out
}

// ResolveTerminalColors 按当前主题色板的量化 DarkMix 插值 16 色 ANSI 槽，
// 并将背景/前景同步为当前主界面 Shell/Ink（兼容自定义 4 色与换肤工坊皮肤）。
func ResolveTerminalColors(p Palette) TerminalColors {
	mix := QuantizedDarkMix(p.DarkMix)
	out := MixTerminalColors(mix)
	if p.Shell.A > 0 {
		out.Background = p.Shell
		out.CursorText = p.Shell
	}
	if p.Ink.A > 0 {
		out.Foreground = p.Ink
		out.Cursor = p.Ink
		out.Selection = p.Ink.Alpha(Lerp(0.12, 0.16, mix))
	}
	return out
}
