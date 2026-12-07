// term_theme.go 基于 theme.Palette 与连续 p.DarkMix + theme.Lerp 派生 16 色终端配色，零硬编码 #hex。
package ssh

import (
	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"

	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

// buildSSHTerminalTheme 按当前 Palette 与连续 DarkMix 构建明暗无缝过渡的终端主题，
// 配合 terminal.Options.Theme/DarkTheme 与 term.SetTheme(th, th) 使用（严禁调用 term.UseTheme）。
func buildSSHTerminalTheme(pal theme.Palette) *terminal.Theme {
	bg := pal.Shell
	fg := pal.Ink
	mix := kit.QuantizedDarkMix(pal.DarkMix)
	sel := fg.Alpha(theme.Lerp(0.12, 0.16, mix))

	red := pal.Danger
	green := pal.Ok
	yellow := pal.Warning
	blue := theme.AccentBlue
	magenta := theme.AccentViolet
	cyan := theme.AccentBlue.MixOklab(theme.AccentEmerald, 0.50)

	bright := func(base s.Color) s.Color {
		return base.MixOklab(fg, theme.Lerp(0.14, 0.22, mix))
	}

	return &terminal.Theme{
		Background: bg,
		Foreground: fg,
		Cursor:     fg,
		CursorText: bg,
		Selection:  sel,
		Palette: [16]s.Color{
			bg.MixOklab(fg, 0.22), red, green, yellow,
			blue, magenta, cyan, pal.InkMuted,
			pal.InkFaint, bright(red), bright(green), bright(yellow),
			bright(blue), bright(magenta), bright(cyan), fg,
		},
	}
}
