// preferences_appearance.go 封装外观、自定义配色、代码主题与字体的偏好归一化读取方法。
package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/ui/codetheme"
	"plume/internal/ui/form"
	"plume/internal/ui/theme"
)

const (
	defaultLightBgHex = "#FFFFFF"
	defaultLightFgHex = "#262626"
	defaultDarkBgHex  = "#191919"
	defaultDarkFgHex  = "#EEEEEE"
	maxFontStackLen   = 500
)

func (p preferences) fontSizeValue() float32 {
	if p.FontSize < 11 || p.FontSize > 20 {
		return 14
	}
	return float32(p.FontSize)
}

func (p preferences) codeFontSizeValue() float32 {
	if p.CodeFontSize < 10 || p.CodeFontSize > 20 {
		return 13
	}
	return float32(p.CodeFontSize)
}

func (p preferences) codeLineHeightValue() float32 {
	if p.CodeLineHeight < 1.0 || p.CodeLineHeight > 3.0 {
		return 1.6
	}
	return p.CodeLineHeight
}

func (p preferences) diffMarkersMode() string {
	if p.DiffMarkers == "symbols" {
		return "symbols"
	}
	return "color"
}

func (p preferences) diffIndicators() editor.DiffIndicators {
	if p.diffMarkersMode() == "symbols" {
		return editor.DiffClassic
	}
	return editor.DiffBars
}

func (p preferences) codeLightThemeID() string {
	if p.CodeLightTheme != "" {
		return codetheme.FindLight(p.CodeLightTheme).ID
	}
	if p.CodeTheme != "" {
		return codetheme.MapLegacy(p.CodeTheme, false)
	}
	return codetheme.DefaultLightID
}

func (p preferences) codeDarkThemeID() string {
	if p.CodeDarkTheme != "" {
		return codetheme.FindDark(p.CodeDarkTheme).ID
	}
	if p.CodeTheme != "" {
		return codetheme.MapLegacy(p.CodeTheme, true)
	}
	return codetheme.DefaultDarkID
}

func (p preferences) inlineCodeMode() string {
	switch p.InlineCodeMode {
	case codetheme.InlineModeSyntax, codetheme.InlineModeCustom:
		return p.InlineCodeMode
	default:
		return codetheme.InlineModeApp
	}
}

func (p preferences) inlineCodeLightBg() string {
	if norm, ok := form.CanonicalHex(p.InlineCodeLightBg); ok {
		return norm
	}
	return codetheme.DefaultInlineLightBg
}

func (p preferences) inlineCodeLightFg() string {
	if norm, ok := form.CanonicalHex(p.InlineCodeLightFg); ok {
		return norm
	}
	return codetheme.DefaultInlineLightFg
}

func (p preferences) inlineCodeDarkBg() string {
	if norm, ok := form.CanonicalHex(p.InlineCodeDarkBg); ok {
		return norm
	}
	return codetheme.DefaultInlineDarkBg
}

func (p preferences) inlineCodeDarkFg() string {
	if norm, ok := form.CanonicalHex(p.InlineCodeDarkFg); ok {
		return norm
	}
	return codetheme.DefaultInlineDarkFg
}

func (p preferences) inlineCodeSpec() codetheme.InlineSpec {
	return codetheme.InlineSpec{
		Mode:    p.inlineCodeMode(),
		LightBg: p.inlineCodeLightBg(),
		LightFg: p.inlineCodeLightFg(),
		DarkBg:  p.inlineCodeDarkBg(),
		DarkFg:  p.inlineCodeDarkFg(),
	}
}

// accentColor 返回最终生效强调色：优先合法自定义 AccentColor，否则回退历史 Accent 预设下标。
func (p preferences) accentColor() ui.Color {
	if norm, ok := form.CanonicalHex(p.AccentColor); ok {
		return ui.Hex(norm)
	}
	idx := p.Accent
	if idx < 0 || idx >= len(accentPresets) {
		idx = 0
	}
	return accentPresets[idx].color
}

func (p preferences) accentHex() string {
	if norm, ok := form.CanonicalHex(p.AccentColor); ok {
		return norm
	}
	return form.ColorToHex(p.accentColor())
}

func (p preferences) lightBgHex() string {
	if norm, ok := form.CanonicalHex(p.LightBackground); ok {
		return norm
	}
	return defaultLightBgHex
}

func (p preferences) lightFgHex() string {
	if norm, ok := form.CanonicalHex(p.LightForeground); ok {
		return norm
	}
	return defaultLightFgHex
}

func (p preferences) darkBgHex() string {
	if norm, ok := form.CanonicalHex(p.DarkBackground); ok {
		return norm
	}
	return defaultDarkBgHex
}

func (p preferences) darkFgHex() string {
	if norm, ok := form.CanonicalHex(p.DarkForeground); ok {
		return norm
	}
	return defaultDarkFgHex
}

func (p preferences) customBaseColors() theme.BaseColors {
	var base theme.BaseColors
	if norm, ok := form.CanonicalHex(p.LightBackground); ok {
		base.LightBg = ui.Hex(norm)
	}
	if norm, ok := form.CanonicalHex(p.LightForeground); ok {
		base.LightFg = ui.Hex(norm)
	}
	if norm, ok := form.CanonicalHex(p.DarkBackground); ok {
		base.DarkBg = ui.Hex(norm)
	}
	if norm, ok := form.CanonicalHex(p.DarkForeground); ok {
		base.DarkFg = ui.Hex(norm)
	}
	return base
}

func sanitizeFontStack(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxFontStackLen {
		return ""
	}
	return s
}

func (p preferences) uiFontStack() string {
	return sanitizeFontStack(p.UIFont)
}

func (p preferences) codeFontRaw() string {
	return sanitizeFontStack(p.CodeFont)
}
