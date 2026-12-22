// theme_tokens.go 将 Plume Satin 语义色板与圆角投影为可比较结构 ThemeTokens，
// 供外部 TSX 视图通过 useSignal("theme") 零重建消费实时主题色与圆角。
package tsxhost

import (
	"fmt"

	s "github.com/egoist/mygo/style"

	"plume/internal/ui/tokens/theme"
)

// ThemeTokens 封装暴露给外部 TSX 视图的 Satin 语义色板与圆角（全字段可比较，支持零重建信号增量同步）。
type ThemeTokens struct {
	Dark         bool    `json:"dark"`
	Bg           string  `json:"bg"`
	Shell        string  `json:"shell"`
	Sidebar      string  `json:"sidebar"`
	Card         string  `json:"card"`
	CardHover    string  `json:"cardHover"`
	Elevated     string  `json:"elevated"`
	SettingsCard string  `json:"settingsCard"`
	Input        string  `json:"input"`
	Ink          string  `json:"ink"`
	InkMuted     string  `json:"inkMuted"`
	InkFaint     string  `json:"inkFaint"`
	Accent       string  `json:"accent"`
	AccentDim    string  `json:"accentDim"`
	Line         string  `json:"line"`
	LineSoft     string  `json:"lineSoft"`
	Danger       string  `json:"danger"`
	Warning      string  `json:"warning"`
	Ok           string  `json:"ok"`
	RadiusCard   float32 `json:"radiusCard"`
	RadiusBtn    float32 `json:"radiusBtn"`
}

func themeTokensFromPalette(p theme.Palette) ThemeTokens {
	return ThemeTokens{
		Dark:         p.DarkMix >= 0.5,
		Bg:           formatCSSColor(p.WindowBg),
		Shell:        formatCSSColor(p.Shell),
		Sidebar:      formatCSSColor(p.Sidebar),
		Card:         formatCSSColor(p.Card),
		CardHover:    formatCSSColor(p.CardHover),
		Elevated:     formatCSSColor(p.Elevated),
		SettingsCard: formatCSSColor(p.SettingsCard),
		Input:        formatCSSColor(p.Input),
		Ink:          formatCSSColor(p.Ink),
		InkMuted:     formatCSSColor(p.InkMuted),
		InkFaint:     formatCSSColor(p.InkFaint),
		Accent:       formatCSSColor(p.Accent),
		AccentDim:    formatCSSColor(p.AccentDim),
		Line:         formatCSSColor(p.Line),
		LineSoft:     formatCSSColor(p.LineSoft),
		Danger:       formatCSSColor(p.Danger),
		Warning:      formatCSSColor(p.Warning),
		Ok:           formatCSSColor(p.Ok),
		RadiusCard:   p.RCard,
		RadiusBtn:    p.RBtn,
	}
}

func formatCSSColor(c s.Color) string {
	if !c.IsSet() || c.A == 0 {
		return "transparent"
	}
	if c.A == 255 {
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	return fmt.Sprintf("rgba(%d,%d,%d,%.3f)", c.R, c.G, c.B, float64(c.A)/255.0)
}
