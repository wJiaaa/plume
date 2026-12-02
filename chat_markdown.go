// chat_markdown.go 负责代码主题预设、语法高亮配色与正文/气泡/思考区 Markdown 主题缓存。
package main

import (
	"runtime"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/markdown"
)

type codeThemePreset struct {
	id   string
	name string
}

var codeThemePresets = []codeThemePreset{
	{id: "default", name: "Plume Default"},
	{id: "github", name: "GitHub"},
	{id: "one", name: "One"},
	{id: "tokyo", name: "Tokyo Night"},
	{id: "catppuccin", name: "Catppuccin"},
}

type mdThemeKey struct {
	palette      palette
	fontSize     float32
	codeFontSize float32
	codeTheme    string
}

// plumeMarkdownTheme 对齐 Plume markdown.css 的回复正文排版，同时支持用户调整字号与代码主题。
func plumeMarkdownTheme(p palette, bodyFontSize, codeFontSize float32, codeThemeID string) *markdown.Theme {
	if bodyFontSize <= 0 {
		bodyFontSize = 14
	}
	if codeFontSize <= 0 {
		codeFontSize = 13
	}
	strong, strongWeight := p.shell.Mix(p.ink, 0.95), 600
	// macOS 的苹方 / SF Pro 有真 500，配满色不发肥；其他平台用 600。
	if runtime.GOOS == "darwin" {
		strong, strongWeight = p.ink, 500
	}

	d := p.darkMix
	inlineCodeBg := p.inlineCodeBg
	if inlineCodeBg.A == 0 {
		inlineCodeBg = p.ink.Alpha(lerpFloat32(0.075, 0.10, d))
	}
	inlineCodeFg := p.inlineCodeFg
	if inlineCodeFg.A == 0 {
		inlineCodeFg = p.ink
	}
	sunk := p.codeBg
	if sunk.A == 0 {
		sunk = p.shell.Mix(ui.RGB(0, 0, 0), lerpFloat32(0.04, 0.18, d))
	}
	markBg := p.warning.Alpha(lerpFloat32(0.26, 0.32, d))

	const gap = 0.65
	th := &markdown.Theme{
		FontSize:            bodyFontSize,
		LineHeight:          1.6,
		CodeLineHeight:      1.6,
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
		CodeBlockBackground: sunk,
		CodeBlockBorder:     p.ink.Alpha(0.10),
		CodeBlockRadius:     p.rBtn,
		CodeBlockPadding:    12 / bodyFontSize,
		CodeColors:          plumeSyntaxColors(p, sunk, codeThemeID),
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

type syntaxColorSpec struct {
	kw, str, num, cmt, fn, typ, v, op, punc, tag, prop string
}

func syntaxColorsFor(dark bool, themeID string) syntaxColorSpec {
	if dark {
		switch themeID {
		case "github":
			return syntaxColorSpec{"#ff7b72", "#a5d6ff", "#79c0ff", "#8b949e", "#d2a8ff", "#ffa657", "#ffa657", "#ff7b72", "#c9d1d9", "#7ee787", "#79c0ff"}
		case "one":
			return syntaxColorSpec{"#c678dd", "#98c379", "#d19a66", "#5c6370", "#61afef", "#e5c07b", "#e06c75", "#56b6c2", "#abb2bf", "#e06c75", "#d19a66"}
		case "tokyo":
			return syntaxColorSpec{"#bb9af7", "#9ece6a", "#ff9e64", "#565f89", "#7aa2f7", "#2ac3de", "#c0caf5", "#89ddff", "#9aa5ce", "#f7768e", "#73daca"}
		case "catppuccin":
			return syntaxColorSpec{"#cba6f7", "#a6e3a1", "#fab387", "#6c7086", "#89b4fa", "#f9e2af", "#f38ba8", "#89dceb", "#9399b2", "#f38ba8", "#94e2d5"}
		default:
			return syntaxColorSpec{"#ff678d", "#5dcd70", "#68cdf2", "#787c82", "#a77bfa", "#38c6f4", "#ffa35a", "#b388ff", "#7d8288", "#d568ea", "#ffa35a"}
		}
	}
	switch themeID {
	case "github":
		return syntaxColorSpec{"#cf222e", "#0a3069", "#0550ae", "#6e7781", "#8250df", "#953800", "", "#cf222e", "#57606a", "#116329", "#0550ae"}
	case "one":
		return syntaxColorSpec{"#a626a4", "#50a14f", "#986801", "#a0a1a7", "#4078f2", "#c18401", "#e45649", "#0184bc", "#383a42", "#e45649", "#986801"}
	case "tokyo":
		return syntaxColorSpec{"#7847bd", "#587539", "#b15c00", "#848cb5", "#2e7de9", "#007197", "", "#006a83", "#6172b0", "#f52a65", "#118c74"}
	case "catppuccin":
		return syntaxColorSpec{"#8839ef", "#40a02b", "#fe640b", "#9ca0b0", "#1e66f5", "#df8e1d", "#d20f39", "#04a5e5", "#6c6f85", "#d20f39", "#179299"}
	default:
		return syntaxColorSpec{"#d6285a", "#16803c", "#0369a1", "#6b7280", "#6d28d9", "#0e7490", "", "#6d28d9", "#6b7280", "#a21caf", "#b45309"}
	}
}

// plumeSyntaxColors 按深浅模式与用户所选代码主题返回语法着色方案；明暗过渡期间逐 token 做 Oklab 平滑插值。
func plumeSyntaxColors(p palette, background ui.Color, themeID string) *editor.Theme {
	ct := &editor.Theme{Background: background, Text: p.ink}
	set := func(kind editor.TokenKind, color ui.Color) { ct.Tokens[kind].Color = color }
	resolve := func(lightHex, darkHex string) ui.Color {
		lc := p.ink
		if lightHex != "" {
			lc = ui.Hex(lightHex)
		}
		dc := p.ink
		if darkHex != "" {
			dc = ui.Hex(darkHex)
		}
		switch {
		case p.darkMix <= themeTransitionSnapEpsilon:
			return lc
		case p.darkMix >= 1-themeTransitionSnapEpsilon:
			return dc
		default:
			return lc.MixOklab(dc, p.darkMix)
		}
	}
	ls := syntaxColorsFor(false, themeID)
	ds := syntaxColorsFor(true, themeID)
	set(editor.TokenKeyword, resolve(ls.kw, ds.kw))
	strCol := resolve(ls.str, ds.str)
	set(editor.TokenString, strCol)
	set(editor.TokenRegexp, strCol)
	numCol := resolve(ls.num, ds.num)
	set(editor.TokenNumber, numCol)
	set(editor.TokenConstant, numCol)
	set(editor.TokenComment, resolve(ls.cmt, ds.cmt))
	set(editor.TokenFunction, resolve(ls.fn, ds.fn))
	set(editor.TokenType, resolve(ls.typ, ds.typ))
	set(editor.TokenVariable, resolve(ls.v, ds.v))
	set(editor.TokenOperator, resolve(ls.op, ds.op))
	set(editor.TokenPunctuation, resolve(ls.punc, ds.punc))
	set(editor.TokenTag, resolve(ls.tag, ds.tag))
	set(editor.TokenProperty, resolve(ls.prop, ds.prop))
	// 对齐旧版高亮表：补丁 token 复用字符串/数字色，Markdown 元素沿用对应语法色槽。
	set(editor.TokenEscape, resolve(ls.prop, ds.prop))
	set(editor.TokenMeta, resolve(ls.cmt, ds.cmt))
	set(editor.TokenAttribute, resolve(ls.prop, ds.prop))
	set(editor.TokenHeading, resolve(ls.fn, ds.fn))
	set(editor.TokenLink, resolve(ls.fn, ds.fn))
	set(editor.TokenCode, strCol)
	set(editor.TokenInserted, strCol)
	set(editor.TokenDeleted, numCol)
	set(editor.TokenInvalid, resolve(ls.tag, ds.tag))
	return ct
}

// replyMarkdownTheme 返回当前色板与排版偏好对应的回复主题，并按值键缓存避免每帧失效排版缓存。
// 主题过渡期间将 darkMix 量化到 4 阶步进，大幅削减 Markdown 全文重排与语法高亮重建次数。
func (a *app) replyMarkdownTheme(p palette) *markdown.Theme {
	if p.animating {
		q := quantizedDarkMix(p.darkMix)
		p = mixPalette(
			plumePalette(false, p.accent, a.prefs.contrastValue()),
			plumePalette(true, p.accent, a.prefs.contrastValue()),
			q,
		)
	}
	// 正文阅读字号对齐旧 Plume 规范：界面字号 + 1（行高 1.6、字距 0.012em）。
	key := mdThemeKey{
		palette:      p,
		fontSize:     a.prefs.fontSizeValue() + 1,
		codeFontSize: a.prefs.codeFontSizeValue(),
		codeTheme:    a.prefs.codeThemeID(),
	}
	if a.mdTheme == nil || a.mdThemeKey != key {
		a.mdTheme = plumeMarkdownTheme(p, key.fontSize, key.codeFontSize, key.codeTheme)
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
