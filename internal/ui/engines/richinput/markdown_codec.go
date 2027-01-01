// markdown_codec.go 实现输入框专用的无损友好 Markdown 序列化器。
// 核心入口为 SerializeMarkdown；纯文本原样直出不加反斜杠转义，代码块语言元数据读取原生 ParagraphStyle.CodeInfo。
package richinput

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui/richtext"
)

// SerializeMarkdown 将 richtext.Text 序列化为无损友好的输入框 Markdown 文本。
// 连续正文段落以单个 "\n" 连接以保留 Shift+Enter 换行，未加格式的纯文本不做反斜杠转义。
func SerializeMarkdown(t richtext.Text) string {
	var paras []richtext.Paragraph
	for _, p := range t.Paragraphs() {
		paras = append(paras, p)
	}
	if len(paras) == 0 {
		return ""
	}
	if len(paras) == 1 && t.Len() == 0 && isPlainParaStyle(paras[0].Style) {
		return ""
	}

	var b strings.Builder
	var numbers []int
	prevQuote := false
	prevQuoteDepth := 0

	for i := 0; i < len(paras); i++ {
		if i > 0 {
			b.WriteByte('\n')
		}
		p := paras[i]
		st := p.Style
		qDepth := effectiveQuoteDepth(st)
		if st.Quote != prevQuote || qDepth != prevQuoteDepth || st.List == richtext.NoList {
			numbers = numbers[:0]
		}
		prevQuote = st.Quote
		prevQuoteDepth = qDepth

		quote := ""
		if qDepth > 0 {
			quote = strings.Repeat("> ", qDepth)
		}

		switch {
		case st.CodeBlock:
			lang := strings.TrimSpace(st.CodeInfo)
			end := i + 1
			for end < len(paras) &&
				paras[end].Style.CodeBlock &&
				effectiveQuoteDepth(paras[end].Style) == qDepth &&
				strings.TrimSpace(paras[end].Style.CodeInfo) == lang {
				end++
			}
			writeFencedCodeBlock(&b, paras[i:end], quote, lang)
			i = end - 1
		case st.Heading > 0:
			level := min(max(st.Heading, 1), 6)
			b.WriteString(quote)
			b.WriteString(strings.Repeat("#", level))
			b.WriteByte(' ')
			writeInlineRuns(&b, p.Runs)
		case st.List != richtext.NoList:
			level := max(st.Indent, 0)
			for len(numbers) <= level {
				numbers = append(numbers, 0)
			}
			numbers = numbers[:level+1]
			b.WriteString(quote)
			b.WriteString(strings.Repeat("  ", level))
			switch st.List {
			case richtext.Numbers:
				numbers[level]++
				b.WriteString(strconv.Itoa(numbers[level]))
				b.WriteString(". ")
			case richtext.Tasks:
				numbers[level] = 0
				if st.Checked {
					b.WriteString("- [x] ")
				} else {
					b.WriteString("- [ ] ")
				}
			default:
				numbers[level] = 0
				b.WriteString("- ")
			}
			writeInlineRuns(&b, p.Runs)
		default:
			b.WriteString(quote)
			writeInlineRuns(&b, p.Runs)
		}
	}
	return b.String()
}

func isPlainParaStyle(st richtext.ParagraphStyle) bool {
	return st.Heading == 0 && st.List == richtext.NoList && !st.Quote && !st.CodeBlock && st.Indent == 0
}

func effectiveQuoteDepth(st richtext.ParagraphStyle) int {
	if !st.Quote {
		return 0
	}
	if st.QuoteDepth > 1 {
		return st.QuoteDepth
	}
	return 1
}

func writeFencedCodeBlock(b *strings.Builder, block []richtext.Paragraph, quote, lang string) {
	fenceLen := 3
	for _, p := range block {
		if longest := longestBacktickRun(plainParagraphText(p)); longest >= fenceLen {
			fenceLen = longest + 1
		}
	}
	lang = strings.ReplaceAll(lang, "`", "")
	fence := strings.Repeat("`", fenceLen)
	b.WriteString(quote)
	b.WriteString(fence)
	b.WriteString(lang)
	b.WriteByte('\n')
	for _, p := range block {
		b.WriteString(quote)
		b.WriteString(plainParagraphText(p))
		b.WriteByte('\n')
	}
	b.WriteString(quote)
	b.WriteString(fence)
}

func replaceLineSeparator(s string) string {
	const sep = string(richtext.LineSeparator)
	if !strings.Contains(s, sep) {
		return s
	}
	return strings.ReplaceAll(s, sep, "\n")
}

func plainParagraphText(p richtext.Paragraph) string {
	var b strings.Builder
	for _, r := range p.Runs {
		b.WriteString(replaceLineSeparator(r.Text))
	}
	return b.String()
}

type inlineMark struct {
	kind byte // 'a', 'b', 'i', 's'
	url  string
}

func (m inlineMark) open() string {
	switch m.kind {
	case 'a':
		return "["
	case 'b':
		return "**"
	case 'i':
		return "*"
	case 's':
		return "~~"
	default:
		return ""
	}
}

func (m inlineMark) close() string {
	switch m.kind {
	case 'a':
		return "](" + formatMarkdownURL(m.url) + ")"
	case 'b':
		return "**"
	case 'i':
		return "*"
	case 's':
		return "~~"
	default:
		return ""
	}
}

func outerMarksOf(a richtext.Attributes) []inlineMark {
	var marks []inlineMark
	if a.Link != "" {
		marks = append(marks, inlineMark{kind: 'a', url: a.Link})
	}
	if a.Bold() {
		marks = append(marks, inlineMark{kind: 'b'})
	}
	if a.Italic {
		marks = append(marks, inlineMark{kind: 'i'})
	}
	if a.Strikethrough {
		marks = append(marks, inlineMark{kind: 's'})
	}
	return marks
}

func writeInlineRuns(b *strings.Builder, runs []richtext.Run) {
	var open []inlineMark
	pending := ""

	closeTo := func(n int) {
		for len(open) > n {
			b.WriteString(open[len(open)-1].close())
			open = open[:len(open)-1]
		}
	}

	for _, r := range runs {
		if at := r.Attributes.Attachment; at != nil {
			if meta, isChip := chipMetaOf(r.Attributes); isChip {
				chipAttrs := r.Attributes
				chipAttrs.Link = ""
				want := outerMarksOf(chipAttrs)
				k := commonMarkPrefix(open, want)
				closeTo(k)
				b.WriteString(pending)
				pending = ""
				for _, m := range want[k:] {
					open = append(open, m)
					b.WriteString(m.open())
				}
				if meta.RawToken {
					b.WriteString(at.Name)
				} else {
					b.WriteString(PlaceholderFor(at.Name))
				}
				continue
			}
			closeTo(0)
			b.WriteString(pending)
			pending = ""
			if at.URL != "" {
				b.WriteString("![" + at.Name + "](" + formatMarkdownURL(at.URL) + ")")
			} else {
				b.WriteString(at.Name)
			}
			continue
		}
		if r.Text == "" {
			continue
		}
		runText := replaceLineSeparator(r.Text)

		want := outerMarksOf(r.Attributes)

		// 纯文本 run 原样直出，先闭合已打开标记再保留前后空白，绝不注入反斜杠转义。
		if len(want) == 0 && !r.Attributes.Code {
			closeTo(0)
			b.WriteString(pending)
			pending = ""
			b.WriteString(runText)
			continue
		}

		// 行内代码 run 保留内部空格，按最长连续反引号动态选择围栏长度。
		if r.Attributes.Code {
			k := commonMarkPrefix(open, want)
			closeTo(k)
			b.WriteString(pending)
			pending = ""
			for _, m := range want[k:] {
				open = append(open, m)
				b.WriteString(m.open())
			}
			b.WriteString(formatCodeSpan(runText))
			continue
		}

		// 格式化非代码 run：将首尾空白留在标记外侧，避免产出 "**bold **"。
		core := strings.TrimFunc(runText, unicode.IsSpace)
		if core == "" {
			pending += runText
			continue
		}
		coreStart := strings.Index(runText, core)
		lead := runText[:coreStart]
		trail := runText[coreStart+len(core):]

		k := commonMarkPrefix(open, want)
		closeTo(k)
		b.WriteString(pending)
		b.WriteString(lead)
		pending = trail
		for _, m := range want[k:] {
			open = append(open, m)
			b.WriteString(m.open())
		}
		b.WriteString(core)
	}

	closeTo(0)
	b.WriteString(pending)
}

func commonMarkPrefix(open, want []inlineMark) int {
	k := 0
	for k < len(open) && k < len(want) && open[k] == want[k] {
		k++
	}
	return k
}

func formatCodeSpan(s string) string {
	fence := strings.Repeat("`", longestBacktickRun(s)+1)
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") ||
		(len(s) >= 2 && s[0] == ' ' && s[len(s)-1] == ' ' && strings.Trim(s, " ") != "") {
		s = " " + s + " "
	}
	return fence + s + fence
}

func longestBacktickRun(s string) int {
	longest, cur := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == '`' {
			cur++
			if cur > longest {
				longest = cur
			}
		} else {
			cur = 0
		}
	}
	return longest
}

func formatMarkdownURL(u string) string {
	if strings.ContainsAny(u, " \t\n\r<>") || !hasBalancedParens(u) {
		return "<" + strings.NewReplacer("<", "%3C", ">", "%3E").Replace(u) + ">"
	}
	return u
}

func hasBalancedParens(s string) bool {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth < 0 {
				return false
			}
		}
	}
	return depth == 0
}
