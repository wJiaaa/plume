// preferences_appearance.go 定义外观、字号、代码主题与行内代码配色相关的偏好派生方法。
package prefs

import (
	"math"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

const (
	DefaultLightBgHex      = theme.DefaultLightBgHex
	DefaultLightFgHex      = theme.DefaultLightFgHex
	DefaultDarkBgHex       = theme.DefaultDarkBgHex
	DefaultDarkFgHex       = theme.DefaultDarkFgHex
	MaxFontStackLen        = 500
	MinCodeLetterSpacingEm = -0.05
	MaxCodeLetterSpacingEm = 0.20
)

// AccentPreset 描述系统内置的强调色预设项。
type AccentPreset struct {
	Name  func(locales.Messages) string
	Color style.Color
}

// AccentPresets 列出系统内置的 5 组默认强调色预设。
var AccentPresets = []AccentPreset{
	{Name: func(m locales.Messages) string { return m.SettingsAccentBlue() }, Color: theme.AccentBlue},
	{Name: func(m locales.Messages) string { return m.SettingsAccentViolet() }, Color: theme.AccentViolet},
	{Name: func(m locales.Messages) string { return m.SettingsAccentEmerald() }, Color: theme.AccentEmerald},
	{Name: func(m locales.Messages) string { return m.SettingsAccentAmber() }, Color: theme.AccentAmber},
	{Name: func(m locales.Messages) string { return m.SettingsAccentRose() }, Color: theme.AccentRose},
}

func (p Preferences) FontSizeValue() float32 {
	if p.FontSize < 11 || p.FontSize > 20 {
		return 14
	}
	return float32(p.FontSize)
}

func (p Preferences) CodeFontSizeValue() float32 {
	if p.CodeFontSize < 10 || p.CodeFontSize > 20 {
		return 13
	}
	return float32(p.CodeFontSize)
}

func (p Preferences) CodeLineHeightValue() float32 {
	if p.CodeLineHeight < 1.0 || p.CodeLineHeight > 3.0 {
		return 1.6
	}
	return p.CodeLineHeight
}

// CodeLetterSpacingValue 返回归一化后的代码字距（单位 em，范围 [-0.05, 0.20]，默认 0）。
func (p Preferences) CodeLetterSpacingValue() float32 {
	v := float64(p.CodeLetterSpacing)
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < MinCodeLetterSpacingEm {
		return MinCodeLetterSpacingEm
	}
	if v > MaxCodeLetterSpacingEm {
		return MaxCodeLetterSpacingEm
	}
	return float32(math.Round(v*100) / 100)
}

func (p Preferences) DiffMarkersMode() string {
	if p.DiffMarkers == "symbols" {
		return "symbols"
	}
	return "color"
}

func (p Preferences) DiffIndicators() editor.DiffIndicators {
	if p.DiffMarkersMode() == "symbols" {
		return editor.DiffClassic
	}
	return editor.DiffBars
}

func (p Preferences) CodeLightThemeID() string {
	if p.CodeLightTheme != "" {
		return codetheme.FindLight(p.CodeLightTheme).ID
	}
	return codetheme.DefaultLightID
}

func (p Preferences) CodeDarkThemeID() string {
	if p.CodeDarkTheme != "" {
		return codetheme.FindDark(p.CodeDarkTheme).ID
	}
	return codetheme.DefaultDarkID
}

func (p Preferences) resolvedMarkdownInlineParams() (mode string, border bool) {
	ms := p.ResolvedMarkdownStyle()
	params := markdownstyle.Preset(ms.Preset)
	if ms.Custom != nil && (ms.Source == MarkdownCustom || (ms.Source != MarkdownBuiltin && ms.LocalSource == MarkdownCustom)) {
		params = ms.Custom.Normalized()
	}
	switch string(params.InlineColorMode) {
	case codetheme.InlineModeSyntax, codetheme.InlineModeCustom:
		mode = string(params.InlineColorMode)
	default:
		mode = codetheme.InlineModeApp
	}
	return mode, params.InlineStyle == markdownstyle.InlineOutline
}

func (p Preferences) ResolvedInlineCodeLightBg() string {
	if norm, ok := theme.CanonicalHex(p.InlineCodeLightBg); ok {
		return norm
	}
	return codetheme.DefaultInlineLightBg
}

func (p Preferences) ResolvedInlineCodeLightFg() string {
	if norm, ok := theme.CanonicalHex(p.InlineCodeLightFg); ok {
		return norm
	}
	return codetheme.DefaultInlineLightFg
}

func (p Preferences) ResolvedInlineCodeDarkBg() string {
	if norm, ok := theme.CanonicalHex(p.InlineCodeDarkBg); ok {
		return norm
	}
	return codetheme.DefaultInlineDarkBg
}

func (p Preferences) ResolvedInlineCodeDarkFg() string {
	if norm, ok := theme.CanonicalHex(p.InlineCodeDarkFg); ok {
		return norm
	}
	return codetheme.DefaultInlineDarkFg
}

// CodeStyle 汇总代码高亮、字体、字号、行高、字距与行内代码样式，供 Markdown 与编辑器渲染侧消费。
type CodeStyle struct {
	Font             string
	FontSize         float32
	LineHeight       float32
	LetterSpacingEm  float32
	LightThemeID     string
	DarkThemeID      string
	InlineCode       codetheme.InlineSpec
	InlineCodeBorder bool
}

func (p Preferences) InlineCodeSpec() codetheme.InlineSpec {
	mode, _ := p.resolvedMarkdownInlineParams()
	return codetheme.InlineSpec{
		Mode:    mode,
		LightBg: p.ResolvedInlineCodeLightBg(),
		LightFg: p.ResolvedInlineCodeLightFg(),
		DarkBg:  p.ResolvedInlineCodeDarkBg(),
		DarkFg:  p.ResolvedInlineCodeDarkFg(),
	}
}

// CodeStyle 派生完整代码外观配置（含 CodeLetterSpacing 与由 MarkdownStyle 派生的 InlineCode / InlineCodeBorder），供渲染侧统一消费。
func (p Preferences) CodeStyle() CodeStyle {
	_, border := p.resolvedMarkdownInlineParams()
	return CodeStyle{
		Font:             WithHanFallback(p.CodeFontRaw()),
		FontSize:         p.CodeFontSizeValue(),
		LineHeight:       p.CodeLineHeightValue(),
		LetterSpacingEm:  p.CodeLetterSpacingValue(),
		LightThemeID:     p.CodeLightThemeID(),
		DarkThemeID:      p.CodeDarkThemeID(),
		InlineCode:       p.InlineCodeSpec(),
		InlineCodeBorder: border,
	}
}

// ResolvedAccentColorFor 返回指定明暗模式下的强调色，未设置时回落默认主题蓝。
func (p Preferences) ResolvedAccentColorFor(dark bool) style.Color {
	if dark {
		if col, ok := theme.ParseHex(p.DarkAccentColor); ok {
			return col
		}
	} else {
		if col, ok := theme.ParseHex(p.LightAccentColor); ok {
			return col
		}
	}
	return AccentPresets[0].Color
}

// AccentHexFor 返回指定明暗模式下规范化后的 #RRGGBB 强调色。
func (p Preferences) AccentHexFor(dark bool) string {
	if dark {
		if norm, ok := theme.CanonicalHex(p.DarkAccentColor); ok {
			return norm
		}
	} else {
		if norm, ok := theme.CanonicalHex(p.LightAccentColor); ok {
			return norm
		}
	}
	return theme.ColorToHex(AccentPresets[0].Color)
}

func (p Preferences) LightBgHex() string {
	if norm, ok := theme.CanonicalHex(p.LightBackground); ok {
		return norm
	}
	return DefaultLightBgHex
}

func (p Preferences) LightFgHex() string {
	if norm, ok := theme.CanonicalHex(p.LightForeground); ok {
		return norm
	}
	return DefaultLightFgHex
}

func (p Preferences) DarkBgHex() string {
	if norm, ok := theme.CanonicalHex(p.DarkBackground); ok {
		return norm
	}
	return DefaultDarkBgHex
}

func (p Preferences) DarkFgHex() string {
	if norm, ok := theme.CanonicalHex(p.DarkForeground); ok {
		return norm
	}
	return DefaultDarkFgHex
}

func (p Preferences) CustomBaseColors() theme.BaseColors {
	var base theme.BaseColors
	if col, ok := theme.ParseHex(p.LightBackground); ok {
		base.LightBg = col
	}
	if col, ok := theme.ParseHex(p.LightForeground); ok {
		base.LightFg = col
	}
	if col, ok := theme.ParseHex(p.DarkBackground); ok {
		base.DarkBg = col
	}
	if col, ok := theme.ParseHex(p.DarkForeground); ok {
		base.DarkFg = col
	}
	return base
}

func SanitizeFontStack(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > MaxFontStackLen {
		return ""
	}
	return s
}

// UiFontStackFor 返回指定明暗模式下的 UI 字体栈，空字符串表示跟随系统默认。
func (p Preferences) UiFontStackFor(dark bool) string {
	if dark {
		return SanitizeFontStack(p.DarkUIFont)
	}
	return SanitizeFontStack(p.LightUIFont)
}

func (p Preferences) CodeFontRaw() string {
	return SanitizeFontStack(p.CodeFont)
}

var hanFallbackFamilies = []string{
	`"Microsoft YaHei UI"`,
	`"Microsoft YaHei"`,
	`"PingFang SC"`,
	`"Noto Sans CJK SC"`,
}

// WithHanFallback 在等宽字体栈的通用 monospace 之前补入跨平台中文无衬线回退。
func WithHanFallback(stack string) string {
	trimmed := strings.TrimSpace(stack)
	if trimmed == "" {
		return "monospace"
	}
	parts := SplitFontStack(trimmed)
	present := make(map[string]bool, len(parts))
	for _, p := range parts {
		present[strings.ToLower(UnquoteFontName(p))] = true
	}
	var missing []string
	for _, han := range hanFallbackFamilies {
		if !present[strings.ToLower(UnquoteFontName(han))] {
			missing = append(missing, han)
		}
	}
	if len(missing) == 0 {
		return trimmed
	}
	monoIdx := -1
	for i, p := range parts {
		if strings.EqualFold(UnquoteFontName(p), "monospace") {
			monoIdx = i
			break
		}
	}
	out := make([]string, 0, len(parts)+len(missing))
	if monoIdx >= 0 {
		out = append(out, parts[:monoIdx]...)
		out = append(out, missing...)
		out = append(out, parts[monoIdx:]...)
	} else {
		out = append(out, parts...)
		out = append(out, missing...)
	}
	return strings.Join(out, ", ")
}

// SplitFontStack 按逗号拆分字体栈并去除两端空白。
func SplitFontStack(stack string) []string {
	raw := strings.Split(stack, ",")
	out := make([]string, 0, len(raw))
	for _, part := range raw {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// UnquoteFontName 去除字体名外层引号与空白。
func UnquoteFontName(name string) string {
	return strings.Trim(strings.TrimSpace(name), `"'`)
}

// AppearanceColorsSnap 是外观页浅/深三色偏好的不可变可比较快照，避免单色改动牵动其他外观控件。
type AppearanceColorsSnap struct {
	LightAccent, DarkAccent string
	LightBg, DarkBg         string
	LightFg, DarkFg         string
}

// AppearanceModeSnap 聚合浅/深对比度与 UI 字体偏好，支持原子差量比对。
type AppearanceModeSnap struct {
	LightContrast, DarkContrast float64
	LightUIFont, DarkUIFont     string
}

// CodeAppearanceSnap 聚合代码外观与行内代码样式偏好，与通用/布局/动效开关完全物理隔离。
type CodeAppearanceSnap struct {
	LightTheme, DarkTheme         string
	InlineMode                    string
	InlineBorder                  bool
	InlineLightBg, InlineLightFg  string
	InlineDarkBg, InlineDarkFg    string
	CodeFont                      string
	CodeCustomOpen                bool
	FontSize, LineHeight, Spacing float32
}

// AppearanceColorsSnap 返回浅/深主题三色配置快照。
func (p Preferences) AppearanceColorsSnap() AppearanceColorsSnap {
	return AppearanceColorsSnap{
		LightAccent: p.AccentHexFor(false),
		DarkAccent:  p.AccentHexFor(true),
		LightBg:     p.LightBgHex(),
		DarkBg:      p.DarkBgHex(),
		LightFg:     p.LightFgHex(),
		DarkFg:      p.DarkFgHex(),
	}
}

// AppearanceModeSnap 返回浅/深主题对比度与 UI 字体配置快照。
func (p Preferences) AppearanceModeSnap() AppearanceModeSnap {
	return AppearanceModeSnap{
		LightContrast: p.ContrastValueFor(false),
		DarkContrast:  p.ContrastValueFor(true),
		LightUIFont:   p.UiFontStackFor(false),
		DarkUIFont:    p.UiFontStackFor(true),
	}
}

// CodeAppearanceSnap 返回代码外观与行内代码配置快照。
func (p Preferences) CodeAppearanceSnap(customOpen bool) CodeAppearanceSnap {
	inlineMode, inlineBorder := p.resolvedMarkdownInlineParams()
	return CodeAppearanceSnap{
		LightTheme:     p.CodeLightThemeID(),
		DarkTheme:      p.CodeDarkThemeID(),
		InlineMode:     inlineMode,
		InlineBorder:   inlineBorder,
		InlineLightBg:  p.ResolvedInlineCodeLightBg(),
		InlineLightFg:  p.ResolvedInlineCodeLightFg(),
		InlineDarkBg:   p.ResolvedInlineCodeDarkBg(),
		InlineDarkFg:   p.ResolvedInlineCodeDarkFg(),
		CodeFont:       p.CodeFontRaw(),
		CodeCustomOpen: customOpen,
		FontSize:       p.CodeFontSizeValue(),
		LineHeight:     p.CodeLineHeightValue(),
		Spacing:        p.CodeLetterSpacingValue(),
	}
}
