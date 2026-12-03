// chat_markdown.go 负责代码主题预设、语法高亮配色与正文/气泡/思考区 Markdown 主题缓存。
package app

import (
	"runtime"

	"github.com/egoist/mygo/ui"

	"plume/internal/markdown"
	"plume/internal/ui/codetheme"
	"plume/internal/ui/theme"
)

type mdAnimPaletteKey struct {
	q        float32
	accent   ui.Color
	contrast float64
	base     theme.BaseColors
}

type mdThemeKey struct {
	palette        palette
	uiFont         string
	codeFont       string
	fontSize       float32
	codeFontSize   float32
	codeLineHeight float32
	codeLightTheme string
	codeDarkTheme  string
	inlineCode     codetheme.InlineSpec
}

// plumeMarkdownTheme 对齐 Plume markdown.css 的回复正文排版，同时支持用户调整字体、字号、代码行高、浅深代码主题与行内代码配色。
func plumeMarkdownTheme(p palette, uiFont, codeFont string, bodyFontSize, codeFontSize, codeLineHeight float32, lightThemeID, darkThemeID string, inline codetheme.InlineSpec) *markdown.Theme {
	if bodyFontSize <= 0 {
		bodyFontSize = 14
	}
	if codeFontSize <= 0 {
		codeFontSize = 13
	}
	if codeLineHeight < 1.0 || codeLineHeight > 3.0 {
		codeLineHeight = 1.6
	}
	strong, strongWeight := p.shell.Mix(p.ink, 0.95), 600
	// macOS 的苹方 / SF Pro 有真 500，配满色不发肥；其他平台用 600。
	if runtime.GOOS == "darwin" {
		strong, strongWeight = p.ink, 500
	}

	d := p.darkMix
	fallbackCodeBg := p.codeBg
	if fallbackCodeBg.A == 0 {
		fallbackCodeBg = p.shell.Mix(ui.RGB(0, 0, 0), lerpFloat32(0.04, 0.18, d))
	}
	lightSpec := codetheme.FindLight(lightThemeID)
	darkSpec := codetheme.FindDark(darkThemeID)
	codeColors := codetheme.SyntaxColors(p.core, fallbackCodeBg, lightThemeID, darkThemeID)
	inlineCodeBg, inlineCodeFg := codetheme.ResolveInlineColors(p.core, fallbackCodeBg, lightSpec, darkSpec, inline)
	markBg := p.warning.Alpha(lerpFloat32(0.26, 0.32, d))

	const gap = 0.65
	th := &markdown.Theme{
		Font:                uiFont,
		CodeFont:            codeFont,
		FontSize:            bodyFontSize,
		LineHeight:          1.6,
		CodeLineHeight:      codeLineHeight,
		LetterSpacing:       0.012,
		Text:                p.shell.Mix(p.ink, 0.88),
		Muted:               p.inkMuted,
		Link:                p.accent,
		Strong:              strong,
		StrongWeight:        strongWeight,
		Code:                inlineCodeFg,
		CodeBackground:      inlineCodeBg,
		CodeSize:            (codeFontSize * 0.92) / bodyFontSize,
		BlockSpacing:        gap,
		ItemSpacing:         0.3333,
		ListIndent:          1.3333,
		QuoteBar:            p.lineSoft,
		QuoteText:           p.inkMuted,
		QuoteBarWidth:       2,
		Rule:                p.ink.Alpha(0.20),
		CodeBlockBackground: codeColors.Background,
		CodeBlockBorder:     p.ink.Alpha(0.10),
		CodeBlockRadius:     p.rBtn,
		CodeBlockPadding:    12 / bodyFontSize,
		CodeColors:          codeColors,
		TableBorder:         p.line,
		TableHeader:         p.card,
		TableCellPadding:    [2]float32{0.75, 0.4375},
		Mark:                markBg,
		Checkbox:            p.ok,
		CheckboxBorder:      p.line,
		TaskDone:            p.inkMuted,
		Kbd:                 p.card,
		KbdRadius:           p.rSM,
	}

	sizes := [6]float32{1.33333, 1.2, 1.06667, 1, 1, 1}
	margins := [6]float32{0.65, 0.6, 0.55, 0.35, 0.35, 0.35}
	bottoms := [6]float32{0.05, 0.05, 0.05, 0, 0, 0}
	letterSpacings := [6]float32{-0.015, -0.012, -0.01, -0.005, -0.005, -0.005}
	for i := range th.Headings {
		th.Headings[i] = markdown.HeadingStyle{
			Size:          sizes[i],
			Weight:        600,
			LetterSpacing: letterSpacings[i],
			Color:         p.ink,
			Top:           gap + margins[i]*sizes[i],
			Bottom:        gap + bottoms[i]*sizes[i],
		}
	}
	return th
}

// replyMarkdownTheme 返回当前色板与排版偏好对应的回复主题，并按值键缓存避免每帧失效排版缓存。
// 主题过渡期间将 darkMix 量化到 4 阶步进，大幅削减 Markdown 全文重排与语法高亮重建次数。
func (a *app) replyMarkdownTheme(p palette) *markdown.Theme {
	if p.animating && !p.hasSkin {
		q := quantizedDarkMix(p.darkMix)
		contrast := a.prefs.contrastValue()
		base := a.prefs.customBaseColors()
		animKey := mdAnimPaletteKey{q: q, accent: p.accent, contrast: contrast, base: base}
		if !a.mdAnimPalValid || a.mdAnimPalKey != animKey {
			a.mdAnimPal = mixPalette(
				plumePaletteWithColors(false, p.accent, contrast, base),
				plumePaletteWithColors(true, p.accent, contrast, base),
				q,
			)
			a.mdAnimPalKey = animKey
			a.mdAnimPalValid = true
		}
		p = a.mdAnimPal
	}
	// 正文阅读字号对齐旧 Plume 规范：界面字号 + 1（行高 1.6、字距 0.012em）。
	key := mdThemeKey{
		palette:        p,
		uiFont:         a.prefs.uiFontStack(),
		codeFont:       a.resolvedCodeFont(),
		fontSize:       a.prefs.fontSizeValue() + 1,
		codeFontSize:   a.prefs.codeFontSizeValue(),
		codeLineHeight: a.prefs.codeLineHeightValue(),
		codeLightTheme: a.prefs.codeLightThemeID(),
		codeDarkTheme:  a.prefs.codeDarkThemeID(),
		inlineCode:     a.prefs.inlineCodeSpec(),
	}
	if a.mdTheme == nil || a.mdThemeKey != key {
		a.mdTheme = plumeMarkdownTheme(p, key.uiFont, key.codeFont, key.fontSize, key.codeFontSize, key.codeLineHeight, key.codeLightTheme, key.codeDarkTheme, key.inlineCode)
		a.mdThemeKey = key
		a.bubbleMDTheme = nil
		a.thinkingMDTheme = nil
	}
	return a.mdTheme
}

// bubbleMarkdownTheme 对齐旧 Plume .plume-user-bubble .markdown：继承气泡字号、紧行高（24/14）和满墨色。
func (a *app) bubbleMarkdownTheme(p palette) *markdown.Theme {
	base := a.replyMarkdownTheme(p)
	if a.bubbleMDTheme != nil {
		return a.bubbleMDTheme
	}
	th := *base
	th.FontSize = a.prefs.fontSizeValue()
	th.LineHeight = 24.0 / 14.0
	th.LetterSpacing = 0
	th.Text = p.ink
	th.Strong = p.ink
	a.bubbleMDTheme = &th
	return a.bubbleMDTheme
}

// thinkingMarkdownTheme 对齐旧 Plume ThinkingBlock 展开后的 Markdown（text-label + text-ink-faint）。
func (a *app) thinkingMarkdownTheme(p palette) *markdown.Theme {
	base := a.replyMarkdownTheme(p)
	if a.thinkingMDTheme != nil {
		return a.thinkingMDTheme
	}
	th := *base
	th.FontSize = max(float32(12), a.prefs.fontSizeValue()-1)
	th.LineHeight = 1.5
	th.Text = p.inkFaint
	th.Muted = p.inkFaint
	th.Strong = p.inkMuted
	th.QuoteText = p.inkFaint
	for i := range th.Headings {
		th.Headings[i].Color = p.inkMuted
	}
	a.thinkingMDTheme = &th
	return a.thinkingMDTheme
}
