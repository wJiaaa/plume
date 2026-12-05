// chat_markdown.go 负责代码主题预设、语法高亮配色与正文/气泡/思考区 Markdown 主题缓存。
package markdown

import (
	"fmt"
	"math"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/theme"
)

// plumeMarkdownTheme 对齐 Plume markdown.css 的回复正文排版，同时消费 Preferences.CodeStyle（含行内代码描边与代码字距）。
func plumeMarkdownTheme(p theme.Palette, uiFont, codeFont string, bodyFontSize, codeFontSize, codeLineHeight float32, lightThemeID, darkThemeID string, inline codetheme.InlineSpec, inlineCodeBorder bool) *markdown.Theme {
	if bodyFontSize <= 0 {
		bodyFontSize = 14
	}
	if codeFontSize <= 0 {
		codeFontSize = 13
	}
	if codeLineHeight < 1.0 || codeLineHeight > 3.0 {
		codeLineHeight = 1.6
	}
	strong, strongWeight := p.Shell.Mix(p.Ink, 0.95), 600
	// macOS 的苹方 / SF Pro 有真 500，配满色不发肥；其他平台用 600。
	if runtime.GOOS == "darwin" {
		strong, strongWeight = p.Ink, 500
	}

	d := p.DarkMix
	fallbackCodeBg := p.CodeBg
	if fallbackCodeBg.A == 0 {
		fallbackCodeBg = p.Shell.Mix(ui.RGB(0, 0, 0), kit.LerpFloat32(0.04, 0.18, d))
	}
	lightSpec := codetheme.FindLight(lightThemeID)
	darkSpec := codetheme.FindDark(darkThemeID)
	codeColors := codetheme.SyntaxColors(p, fallbackCodeBg, lightThemeID, darkThemeID)
	inlineCodeBg, inlineCodeFg := codetheme.ResolveInlineColors(p, fallbackCodeBg, lightSpec, darkSpec, inline)
	codeBlockBorder := p.Ink.Alpha(0.10)
	if inlineCodeBorder {
		// 行内代码描边开启时，同步提升行内代码底色对比与代码框边界清晰度。
		inlineCodeBg = inlineCodeBg.Mix(p.Ink, kit.LerpFloat32(0.06, 0.10, d))
		codeBlockBorder = p.Ink.Alpha(0.16)
	}
	markBg := p.Warning.Alpha(kit.LerpFloat32(0.26, 0.32, d))

	const gap = 0.65
	th := &markdown.Theme{
		Font:                uiFont,
		CodeFont:            codeFont,
		FontSize:            bodyFontSize,
		LineHeight:          1.6,
		CodeLineHeight:      codeLineHeight,
		LetterSpacing:       0.012,
		Text:                p.Shell.Mix(p.Ink, 0.88),
		Muted:               p.InkMuted,
		Link:                p.Accent,
		Strong:              strong,
		StrongWeight:        strongWeight,
		Code:                inlineCodeFg,
		CodeBackground:      inlineCodeBg,
		CodeSize:            (codeFontSize * 0.92) / bodyFontSize,
		BlockSpacing:        gap,
		ItemSpacing:         0.3333,
		ListIndent:          1.3333,
		QuoteBar:            p.LineSoft,
		QuoteText:           p.InkMuted,
		QuoteBarWidth:       2,
		Rule:                p.Ink.Alpha(0.20),
		CodeBlockBackground: codeColors.Background,
		CodeBlockBorder:     codeBlockBorder,
		CodeBlockRadius:     p.RBtn,
		CodeBlockPadding:    12 / bodyFontSize,
		CodeColors:          codeColors,
		TableBorder:         p.Line,
		TableHeader:         p.Card,
		TableCellPadding:    [2]float32{0.75, 0.4375},
		Mark:                markBg,
		Checkbox:            p.Ok,
		CheckboxBorder:      p.Line,
		TaskDone:            p.InkMuted,
		Kbd:                 p.Card,
		KbdRadius:           p.RSM,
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
			Color:         p.Ink,
			Top:           gap + margins[i]*sizes[i],
			Bottom:        gap + bottoms[i]*sizes[i],
		}
	}
	return th
}

// replyMarkdownTheme 返回当前色板与排版偏好对应的回复主题，并按值键缓存避免每帧失效排版缓存。
// 主题过渡期间将 darkMix 量化到 4 阶步进，大幅削减 Markdown 全文重排与语法高亮重建次数。
func (a *view) replyMarkdownTheme(p theme.Palette) *markdown.Theme {
	if p.Animating && !p.HasSkin {
		q := kit.QuantizedDarkMix(p.DarkMix)
		contrast := a.Prefs.ContrastValue()
		base := a.Prefs.CustomBaseColors()
		animKey := state.MdAnimPaletteKey{Q: q, Accent: p.Accent, Contrast: contrast, Base: base}
		if !a.Composer.MdAnimPalValid || a.Composer.MdAnimPalKey != animKey {
			a.Composer.MdAnimPal = kit.MixPalette(
				kit.PlumePaletteWithColors(false, p.Accent, contrast, base),
				kit.PlumePaletteWithColors(true, p.Accent, contrast, base),
				q,
			)
			a.Composer.MdAnimPalKey = animKey
			a.Composer.MdAnimPalValid = true
		}
		p = a.Composer.MdAnimPal
	}
	// 正文阅读字号对齐旧 Plume 规范：界面字号 + 1（行高 1.6、字距 0.012em）。
	cs := a.Prefs.CodeStyle()
	cs.Font = a.ResolvedCodeFont()
	key := state.MdThemeKey{
		Palette:         p,
		UiFont:          a.Prefs.UiFontStack(),
		CodeFont:        cs.Font,
		FontSize:        a.Prefs.FontSizeValue() + 1,
		CodeFontSize:    cs.FontSize,
		CodeLineHeight:  cs.LineHeight,
		CodeLightTheme:  cs.LightThemeID,
		CodeDarkTheme:   cs.DarkThemeID,
		InlineCode:      cs.InlineCode,
		InlineBorder:    cs.InlineCodeBorder,
		LetterSpacingEm: cs.LetterSpacingEm,
	}
	if a.Composer.MdTheme == nil || a.Composer.MdThemeKey != key {
		a.Composer.MdTheme = plumeMarkdownTheme(p, key.UiFont, key.CodeFont, key.FontSize, key.CodeFontSize, key.CodeLineHeight, key.CodeLightTheme, key.CodeDarkTheme, key.InlineCode, cs.InlineCodeBorder)
		a.Composer.MdThemeKey = key
		a.Composer.BubbleMDTheme = nil
		a.Composer.ThinkingMDTheme = nil
	}
	return a.Composer.MdTheme
}

// bubbleMarkdownTheme 对齐旧 Plume .plume-user-bubble .markdown：继承气泡字号、紧行高（24/14）和满墨色。
func (a *view) bubbleMarkdownTheme(p theme.Palette) *markdown.Theme {
	base := a.replyMarkdownTheme(p)
	if a.Composer.BubbleMDTheme != nil {
		return a.Composer.BubbleMDTheme
	}
	th := *base
	th.FontSize = a.Prefs.FontSizeValue()
	th.LineHeight = 24.0 / 14.0
	th.LetterSpacing = 0
	th.Text = p.Ink
	th.Strong = p.Ink
	a.Composer.BubbleMDTheme = &th
	return a.Composer.BubbleMDTheme
}

// thinkingMarkdownTheme 对齐旧 Plume ThinkingBlock 展开后的 Markdown（text-label + text-ink-faint）。
func (a *view) thinkingMarkdownTheme(p theme.Palette) *markdown.Theme {
	base := a.replyMarkdownTheme(p)
	if a.Composer.ThinkingMDTheme != nil {
		return a.Composer.ThinkingMDTheme
	}
	th := *base
	th.FontSize = max(float32(12), a.Prefs.FontSizeValue()-1)
	th.LineHeight = 1.5
	th.Text = p.InkFaint
	th.Muted = p.InkFaint
	th.Strong = p.InkMuted
	th.QuoteText = p.InkFaint
	for i := range th.Headings {
		th.Headings[i].Color = p.InkMuted
	}
	a.Composer.ThinkingMDTheme = &th
	return a.Composer.ThinkingMDTheme
}

// buildDocumentMarkdown 以静态文档模式（无流式逐字揭示）渲染完整 Markdown 内容，供窄屏计划审批卡正文等处复用。
func (a *view) buildDocumentMarkdown(c *ui.Context, key, text, docDir string, p theme.Palette) {
	wrap := ui.Box(c.Key(key)).FillWidth().Selectable()
	opts := ui.Local(wrap, "doc-md-opts", func() markdown.Options { return markdown.Options{} })
	opts.Theme = a.replyMarkdownTheme(p)
	opts.WrapCode = true
	opts.ShareSelection = true
	opts.Reveal = nil
	a.configureDocumentMarkdownOptions(c, opts, p, docDir)
	wrap.Children(func() {
		markdown.View(c.Key(key+"-md"), text, opts)
	})
}

func quantizeChannel(v uint8) uint8 {
	if v == 255 {
		return 255
	}
	q := ((int(v) + 4) / 8) * 8
	if q > 255 {
		return 255
	}
	return uint8(q)
}

func inlineMathTargetColor(p theme.Palette, kind OptionKind) ui.Color {
	col := p.Ink
	if kind == KindThinking {
		col = p.InkFaint
	}
	// 明暗过渡中间帧量化色阶，避免 60fps 逐帧插值撑爆 SVG 缓存；稳态保留精确色值。
	if p.DarkMix > 0.01 && p.DarkMix < 0.99 {
		col = ui.RGBA(quantizeChannel(col.R), quantizeChannel(col.G), quantizeChannel(col.B), float32(quantizeChannel(col.A))/255.0)
	}
	return col
}

func cssRGBA(col ui.Color) string {
	if col.A == 255 {
		return fmt.Sprintf("rgb(%d,%d,%d)", col.R, col.G, col.B)
	}
	a := math.Round(float64(col.A)/255.0*100) / 100
	s := strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", a), "0"), ".")
	if s == "" {
		s = "0"
	}
	return fmt.Sprintf("rgba(%d,%d,%d,%s)", col.R, col.G, col.B, s)
}
