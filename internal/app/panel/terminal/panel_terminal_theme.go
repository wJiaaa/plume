// panel_terminal_theme.go 维护终端浅/深色板、Oklab 连续插值主题与 SetTheme/SetFont 外观同步。
package terminal

import (
	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

// plumeTerminalTheme 返回对齐 Plume 浅/深色板的终端主题，底色直接取 shell 与对话卡片一致，
// 16 色 ANSI 槽沿用旧 Plume look.ts，不随强调色偏移。
func plumeTerminalTheme(dark bool) *terminal.Theme {
	if dark {
		bg := s.Hex("#191919")
		fg := s.Hex("#eeeeee")
		return &terminal.Theme{
			Background: bg,
			Foreground: fg,
			Cursor:     fg,
			CursorText: bg,
			Selection:  s.RGBA(255, 255, 255, 0.16),
			Palette: [16]s.Color{
				s.Hex("#3b3b3b"), s.Hex("#f07171"), s.Hex("#7fc98a"), s.Hex("#e3c07b"),
				s.Hex("#79b8ff"), s.Hex("#c39ac9"), s.Hex("#6fd2c8"), s.Hex("#d6d6d6"),
				s.Hex("#6b6b6b"), s.Hex("#ff8f8f"), s.Hex("#98e3a3"), s.Hex("#f2d69a"),
				s.Hex("#9ecbff"), s.Hex("#d6b3db"), s.Hex("#8fe4db"), s.Hex("#ffffff"),
			},
		}
	}
	bg := s.Hex("#ffffff")
	fg := s.Hex("#262626")
	return &terminal.Theme{
		Background: bg,
		Foreground: fg,
		Cursor:     fg,
		CursorText: bg,
		Selection:  s.RGBA(0, 0, 0, 0.12),
		Palette: [16]s.Color{
			s.Hex("#2c2c2c"), s.Hex("#c8402f"), s.Hex("#33803f"), s.Hex("#9a6a00"),
			s.Hex("#2b62c6"), s.Hex("#8a45a5"), s.Hex("#0f7d78"), s.Hex("#5f5f5f"),
			s.Hex("#8a8a8a"), s.Hex("#d94f3d"), s.Hex("#3d9950"), s.Hex("#b07d0d"),
			s.Hex("#3a76dd"), s.Hex("#9d59b8"), s.Hex("#12938d"), s.Hex("#2c2c2c"),
		},
	}
}

var (
	plumeTerminalLightTheme = plumeTerminalTheme(false)
	plumeTerminalDarkTheme  = plumeTerminalTheme(true)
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
	l, d := plumeTerminalLightTheme, plumeTerminalDarkTheme
	out := &terminal.Theme{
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

// mixTerminalThemeFor 按 darkMix 插值 16 色 ANSI 槽，并将背景/前景同步为当前主界面 shell/ink（兼容自定义 4 色与皮肤）。
func mixTerminalThemeFor(bg, fg s.Color, darkMix float32) *terminal.Theme {
	base := MixTerminalTheme(darkMix)
	out := *base
	if bg.A > 0 {
		out.Background = bg
		out.CursorText = bg
	}
	if fg.A > 0 {
		out.Foreground = fg
		out.Cursor = fg
		out.Selection = fg.Alpha(kit.LerpFloat32(0.12, 0.16, darkMix))
	}
	return &out
}

func (a *view) syncTerminalAppearance(tab *state.PanelTab, pal ui.Reader[theme.Palette]) {
	if tab == nil || tab.Term == nil {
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
	targetMix := kit.QuantizedDarkMix(cur.DarkMix)
	if !tab.TermDarkMixSet || tab.TermDarkMix != targetMix || tab.TermThemeBg != cur.Shell || tab.TermThemeFg != cur.Ink {
		tab.TermDarkMix = targetMix
		tab.TermThemeBg = cur.Shell
		tab.TermThemeFg = cur.Ink
		tab.TermDarkMixSet = true
		th := mixTerminalThemeFor(cur.Shell, cur.Ink, targetMix)
		tab.Term.SetTheme(th, th)
	}
	wantFontFamily := a.ResolvedCodeFont()
	wantFontSize := a.Prefs.CodeFontSizeValue()
	if tab.TermFontFamily != wantFontFamily || tab.TermFontSize != wantFontSize {
		tab.TermFontFamily = wantFontFamily
		tab.TermFontSize = wantFontSize
		tab.Term.SetFont(terminal.Font{Family: wantFontFamily, Size: wantFontSize, LineHeight: 1.2})
	}
}
