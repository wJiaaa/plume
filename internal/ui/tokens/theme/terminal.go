// terminal.go 提供主界面本地终端与插件受管终端共享的无状态终端配色、连续 DarkMix 插值与可选 JSON 配色叠加函数。
package theme

import (
	"encoding/json"
	"strings"

	s "github.com/egoist/mygo/style"
)

const maxTerminalThemeJSONBytes = 4096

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

// TerminalThemePayload 描述外部插件或自定义终端配色可选传入的 JSON 载荷。
type TerminalThemePayload struct {
	Background string   `json:"background,omitempty"`
	Foreground string   `json:"foreground,omitempty"`
	Cursor     string   `json:"cursor,omitempty"`
	CursorText string   `json:"cursorText,omitempty"`
	Selection  string   `json:"selection,omitempty"`
	Palette    []string `json:"palette,omitempty"`
}

// ApplyTerminalThemeJSON 将可选 JSON 终端配色叠加到宿主默认终端色板；空串、超长或非法 JSON 时原样返回基线色板。
func ApplyTerminalThemeJSON(base TerminalColors, raw string) TerminalColors {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > maxTerminalThemeJSONBytes {
		return base
	}
	var in TerminalThemePayload
	if err := json.Unmarshal([]byte(trimmed), &in); err != nil {
		return base
	}
	out := base
	bgChanged := false
	fgChanged := false
	if c, ok := ParseHex(in.Background); ok {
		out.Background = c
		bgChanged = true
	}
	if c, ok := ParseHex(in.Foreground); ok {
		out.Foreground = c
		fgChanged = true
	}
	if c, ok := ParseHex(in.Cursor); ok {
		out.Cursor = c
	} else if fgChanged {
		out.Cursor = out.Foreground
	}
	if c, ok := ParseHex(in.CursorText); ok {
		out.CursorText = c
	} else if bgChanged {
		out.CursorText = out.Background
	}
	if c, ok := ParseHex(in.Selection); ok {
		out.Selection = c
	} else if fgChanged {
		out.Selection = out.Foreground.Alpha(0.22)
	}
	for i := 0; i < len(in.Palette) && i < len(out.Palette); i++ {
		if c, ok := ParseHex(in.Palette[i]); ok {
			out.Palette[i] = c
		}
	}
	return out
}
