// syntax_hint.go 实现富文本主题工厂 ComposerTheme、段落 Span 着色管线、光标所在段只读 Markdown 标记提示与浮标组件。
// 全程不改写文档字节，100% 兼容中文 IME 组合态、附件芯片与 Shift+Enter 续标。
package richinput

import (
	"fmt"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/ui/tokens/theme"
)

// ActiveMarkdownSyntaxHint 返回光标当前所在段与行内属性对应的原始 Markdown 标记提示
// （如 "## · **text**"、"`code`"、"[text](https://...)"），普通纯文本段返回空串。
func ActiveMarkdownSyntaxHint(doc *richtext.Document) string {
	if doc == nil {
		return ""
	}
	t := doc.Text()
	if t.Len() == 0 {
		return ""
	}
	_, caret := doc.Selection()
	if caret < 0 {
		caret = 0
	}
	if caret > t.Len() {
		caret = t.Len()
	}
	ps := t.ParagraphStyleAt(caret)
	var parts []string

	switch {
	case ps.CodeBlock:
		lang := strings.TrimSpace(ps.CodeInfo)
		parts = append(parts, "```"+lang)
	case ps.Heading > 0:
		parts = append(parts, strings.Repeat("#", min(ps.Heading, 6)))
	case ps.Quote:
		depth := max(1, ps.QuoteDepth)
		parts = append(parts, strings.Repeat(">", min(depth, 3)))
	case ps.List == richtext.Numbers:
		parts = append(parts, "1.")
	case ps.List == richtext.Tasks:
		if ps.Checked {
			parts = append(parts, "- [x]")
		} else {
			parts = append(parts, "- [ ]")
		}
	case ps.List != richtext.NoList:
		parts = append(parts, "-")
	}

	if !ps.CodeBlock {
		attr := doc.TypingAttributes()
		probe := caret
		if probe > 0 && probe == t.Len() {
			probe--
		}
		if probe < t.Len() {
			atPos := t.AttributesAt(probe)
			if atPos.Attachment == nil {
				if atPos.Code {
					attr.Code = true
				}
				if atPos.Bold() {
					attr.Weight = atPos.Weight
				}
				if atPos.Italic {
					attr.Italic = true
				}
				if atPos.Strikethrough {
					attr.Strikethrough = true
				}
				if atPos.Link != "" && !strings.HasPrefix(atPos.Link, chipLinkPrefix) {
					attr.Link = atPos.Link
				}
			}
		}
		switch {
		case attr.Code:
			parts = append(parts, "`code`")
		case attr.Bold() && attr.Italic:
			parts = append(parts, "***text***")
		case attr.Bold():
			parts = append(parts, "**text**")
		case attr.Italic:
			parts = append(parts, "*text*")
		}
		if attr.Strikethrough {
			parts = append(parts, "~~text~~")
		}
		if attr.Link != "" && !strings.HasPrefix(attr.Link, chipLinkPrefix) {
			short := attr.Link
			if len([]rune(short)) > 36 {
				short = string([]rune(short)[:35]) + "…"
			}
			parts = append(parts, fmt.Sprintf("[link](%s)", short))
		}
	}
	return strings.Join(parts, " · ")
}

// FindMarkdownSyntaxByteRanges 扫描段落内尚未转为富文本的原始 Markdown 标记字符区间
// （行首 # / > / - [ ] 与行内 ** / ~~ / ` / $...$），保持字符 1:1 不增不删。
func FindMarkdownSyntaxByteRanges(text string) []TokenSpan {
	if text == "" {
		return nil
	}
	var out []TokenSpan
	// 1. 行首块级前缀标记（输入过程提示）
	trimmedLeft := len(text) - len(strings.TrimLeft(text, " "))
	rem := text[trimmedLeft:]
	switch {
	case strings.HasPrefix(rem, "#"):
		n := 0
		for n < len(rem) && n < 6 && rem[n] == '#' {
			n++
		}
		if n > 0 && (n == len(rem) || rem[n] == ' ') {
			out = append(out, TokenSpan{StartByte: trimmedLeft, EndByte: trimmedLeft + n, Kind: TokenSyntax})
		}
	case strings.HasPrefix(rem, ">"):
		out = append(out, TokenSpan{StartByte: trimmedLeft, EndByte: trimmedLeft + 1, Kind: TokenSyntax})
	case strings.HasPrefix(rem, "- [ ]") || strings.HasPrefix(rem, "- [x]") || strings.HasPrefix(rem, "- [X]"):
		out = append(out, TokenSpan{StartByte: trimmedLeft, EndByte: trimmedLeft + 5, Kind: TokenSyntax})
	case strings.HasPrefix(rem, "```"):
		out = append(out, TokenSpan{StartByte: trimmedLeft, EndByte: trimmedLeft + 3, Kind: TokenSyntax})
	}

	// 2. 行内定界符（** / ~~ / ` / $）轻着色
	for i := 0; i < len(text); {
		ch := text[i]
		if (ch == '*' && i+1 < len(text) && text[i+1] == '*') || (ch == '~' && i+1 < len(text) && text[i+1] == '~') {
			out = append(out, TokenSpan{StartByte: i, EndByte: i + 2, Kind: TokenSyntax})
			i += 2
			continue
		}
		if ch == '`' {
			out = append(out, TokenSpan{StartByte: i, EndByte: i + 1, Kind: TokenSyntax})
			i++
			continue
		}
		if ch == '$' && i+1 < len(text) && text[i+1] == '$' {
			out = append(out, TokenSpan{StartByte: i, EndByte: i + 2, Kind: TokenSyntax})
			i += 2
			continue
		}
		_, sz := utf8.DecodeRuneInString(text[i:])
		i += sz
	}
	return out
}

// buildActiveSyntaxBadge 在编辑器右下角以非侵入浮标显示光标所在段的 Markdown 原始标记提示。
func buildActiveSyntaxBadge(key string, hintFn func() string, pal ui.Reader[theme.Palette], padRight, padBottom float32) {
	ui.Box().Key(key+"-md-hint").Style(
		s.Position(s.Absolute),
		s.Right(max(float32(6), padRight-2)),
		s.Bottom(max(float32(2), padBottom-8)),
		s.Padding(1, 6),
		s.BorderWidth(1),
		s.Dynamic(func() s.Attr {
			p := pal.Get()
			return s.Of(
				s.Radius(p.RXS),
				s.Background(p.Card.Alpha(theme.Lerp(0.88, 0.80, p.DarkMix))),
				s.BorderColor(p.LineSoft),
			)
		}),
	).PassThrough(true).Children(func() {
		ui.Text(hintFn).Style(
			s.Font("monospace"),
			s.FontSize(theme.FontMicro),
			s.TextColor(func() s.Color { return pal.Get().InkFaint }),
			s.SingleLine(true),
		).Unselectable()
	})
}

// ComposerTheme 根据全站语义色板与字号生成与旧版 composer.css 对齐的 richtext.Theme。
// 明暗代码块底色通过连续 p.DarkMix + theme.Lerp 插值，严禁布尔硬切。
func ComposerTheme(p theme.Palette, fontSize float32, codeFont string, codeFontSize float32) *richtext.Theme {
	if fontSize <= 0 {
		fontSize = defaultFontSize
	}
	if codeFont == "" {
		codeFont = "monospace"
	}
	codeSize := float32(0.90)
	if codeFontSize > 0 {
		codeSize = codeFontSize / fontSize
	}
	h1 := richtext.HeadingStyle{Size: (fontSize + 4) / fontSize, Weight: 600, Color: p.Ink, Top: 0.06, Bottom: 0.04, LineHeight: 1.3}
	h2 := richtext.HeadingStyle{Size: (fontSize + 2) / fontSize, Weight: 600, Color: p.Ink, Top: 0.06, Bottom: 0.04, LineHeight: 1.3}
	h3 := richtext.HeadingStyle{Size: 1.0, Weight: 600, Color: p.Ink, Top: 0.04, Bottom: 0.03, LineHeight: 1.3}
	return &richtext.Theme{
		Text:                p.Ink,
		Muted:               p.InkFaint,
		Link:                p.Accent,
		Caret:               p.Ink,
		Selection:           p.Accent.Alpha(0.22),
		CodeFont:            codeFont,
		CodeSize:            codeSize,
		Code:                p.Ink,
		CodeBackground:      p.CardHover,
		CodeBlockBackground: p.Ink.Alpha(theme.Lerp(0.04, 0.05, p.DarkMix)),
		CodeBlockRadius:     0.43,
		CodeBlockPadding:    [2]float32{0.57, 0.28},
		Headings:            [6]richtext.HeadingStyle{h1, h2, h3, h3, h3, h3},
		Indent:              1.3,
		Marker:              p.InkFaint,
		Checkbox:            p.Accent,
		Checkmark:           p.OnAccent,
		QuoteBar:            p.Line,
		QuoteText:           p.InkMuted,
		QuoteBarWidth:       2,
		QuoteIndent:         1.0,
		ParagraphSpacing:    0,
	}
}

// LiveComposerTheme 返回使用 MyGo 1.0 s.Palette.* 令牌的 richtext.Theme，
// 让光标、选区、代码块底色、引用竖线与标题色在零重建切换主题与 Oklab 渐变期间实时重绘。
func LiveComposerTheme(fontSize float32, codeFont string, codeFontSize float32) *richtext.Theme {
	if fontSize <= 0 {
		fontSize = defaultFontSize
	}
	if codeFont == "" {
		codeFont = "monospace"
	}
	codeSize := float32(0.90)
	if codeFontSize > 0 {
		codeSize = codeFontSize / fontSize
	}
	sp := s.Palette
	h1 := richtext.HeadingStyle{Size: (fontSize + 4) / fontSize, Weight: 600, Color: sp.Text, Top: 0.06, Bottom: 0.04, LineHeight: 1.3}
	h2 := richtext.HeadingStyle{Size: (fontSize + 2) / fontSize, Weight: 600, Color: sp.Text, Top: 0.06, Bottom: 0.04, LineHeight: 1.3}
	h3 := richtext.HeadingStyle{Size: 1.0, Weight: 600, Color: sp.Text, Top: 0.04, Bottom: 0.03, LineHeight: 1.3}
	return &richtext.Theme{
		Text:                sp.Text,
		Muted:               sp.TextMuted,
		Link:                sp.Accent,
		Caret:               sp.Text,
		Selection:           sp.Selection,
		CodeFont:            codeFont,
		CodeSize:            codeSize,
		Code:                sp.Text,
		CodeBackground:      sp.SurfaceHover,
		CodeBlockBackground: sp.Text.Alpha(0.045),
		CodeBlockRadius:     0.43,
		CodeBlockPadding:    [2]float32{0.57, 0.28},
		Headings:            [6]richtext.HeadingStyle{h1, h2, h3, h3, h3, h3},
		Indent:              1.3,
		Marker:              sp.TextMuted,
		Checkbox:            sp.Accent,
		Checkmark:           sp.AccentText,
		QuoteBar:            sp.Border,
		QuoteText:           sp.TextMuted,
		QuoteBarWidth:       2,
		QuoteIndent:         1.0,
		ParagraphSpacing:    0,
	}
}

func styleEditorSpans(
	c *ui.Context,
	doc *richtext.Document,
	st *State,
	initPal, p theme.Palette,
	boundTheme bool,
	codeFont string,
	matcher TokenMatcher,
	paraIndex int,
	pStyle richtext.ParagraphStyle,
	spans []ui.Span,
) []ui.Span {
	if len(spans) == 0 {
		syncIMEComposingFromParagraph(c, st, paraIndex, doc, "")
		return spans
	}
	spans = normalizeChipObjectSpans(spans)
	objText := string(richtext.ObjectReplacement)
	for i := range spans {
		rs := s.Resolve(spans[i].Style)
		col := rs.TextColor()
		bg := rs.Background()
		var extras []s.Attr
		switch {
		case pStyle.CodeBlock && spans[i].Text != objText:
			if !boundTheme && (!col.IsSet() || col == initPal.Ink) {
				extras = append(extras, s.TextColor(p.Ink))
			}
		case rs.Strikethrough() && (!col.IsSet() || col == initPal.Ink):
			if boundTheme {
				extras = append(extras, s.TextColor(s.Palette.TextMuted))
			} else {
				extras = append(extras, s.TextColor(p.InkMuted))
			}
		case !col.IsSet() && spans[i].Text != objText:
			// theme.IsBound() 下 LiveComposerTheme 已将 Text/QuoteText 绑定至 s.Palette.* 令牌，
			// 普通正文留 unset 由 richtext 原生按实时主题绘制，避免写死静态 RGB 快照。
			if !boundTheme {
				if pStyle.Quote {
					extras = append(extras, s.TextColor(p.InkMuted))
				} else {
					extras = append(extras, s.TextColor(p.Ink))
				}
			}
		case !boundTheme && col == initPal.Accent && p.Accent != initPal.Accent:
			extras = append(extras, s.TextColor(p.Accent))
		case !boundTheme && col == initPal.Ink && p.Ink != initPal.Ink && spans[i].Text != objText:
			extras = append(extras, s.TextColor(p.Ink))
		case !boundTheme && col == initPal.InkMuted && p.InkMuted != initPal.InkMuted:
			extras = append(extras, s.TextColor(p.InkMuted))
		}
		if !boundTheme && bg == initPal.CardHover && p.CardHover != initPal.CardHover {
			extras = append(extras, s.Background(p.CardHover))
		}
		if len(extras) > 0 {
			spans[i].Style = s.Of(append([]s.Attr{spans[i].Style}, extras...)...)
		}
	}
	var sb strings.Builder
	for _, sp := range spans {
		sb.WriteString(sp.Text)
	}
	text := sb.String()
	compStart, compEnd, hasCompose := syncIMEComposingFromParagraph(c, st, paraIndex, doc, text)
	if pStyle.CodeBlock || text == "" {
		return spans
	}
	var tokens []TokenSpan
	if matcher != nil {
		tokens = append(tokens, matcher(paraIndex, pStyle, text)...)
	}
	tokens = append(tokens, FindMentionByteRanges(text)...)
	tokens = append(tokens, FindURLByteRanges(text)...)
	tokens = append(tokens, FindMarkdownSyntaxByteRanges(text)...)
	if hasCompose && len(tokens) > 0 {
		// IME 组合期间不对与预编辑区间相交或紧邻的命令/引用词元施加胶囊拆分与 Padding，
		// 彻底避免 `/ plan` 等假空格裂隙；待用户上屏定稿后再自动着色完整胶囊。
		filtered := tokens[:0]
		for _, tok := range tokens {
			if (tok.Kind == TokenCommand || tok.Kind == TokenMention) && tok.EndByte >= compStart && tok.StartByte <= compEnd {
				continue
			}
			filtered = append(filtered, tok)
		}
		tokens = filtered
	}
	if len(tokens) == 0 {
		return spans
	}
	return ApplyTokenSpans(spans, tokens, codeFont, p)
}
