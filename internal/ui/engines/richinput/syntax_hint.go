// syntax_hint.go 实现光标所在段的只读 Markdown 原始标记提示与行内未转换语法标记柔和着色，
// 全程不改写文档字节，100% 兼容中文 IME 组合态、附件芯片与 Shift+Enter 续标。
package richinput

import (
	"fmt"
	"strings"
	"unicode/utf8"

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
		lang := CodeBlockLang(ps.ID)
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
func buildActiveSyntaxBadge(c *ui.Context, key, hint string, p theme.Palette, padRight, padBottom float32) {
	if hint == "" {
		return
	}
	ui.Box(c.Key(key+"-md-hint")).Absolute().Right(max(float32(6), padRight-2)).Bottom(max(float32(2), padBottom-8)).
		Padding(1, 6).Radius(p.RXS).Background(p.Card.Alpha(theme.Lerp(0.88, 0.80, p.DarkMix))).
		Border(1, p.LineSoft).PassThrough().Children(func() {
		ui.Text(c, hint).Font("monospace").FontSize(theme.FontMicro).TextColor(p.InkFaint).SingleLine().Unselectable()
	})
}
