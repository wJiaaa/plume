// markdown_parse.go 实现输入框专用的块级无损友好 Markdown 解码器。
// 核心入口为 ParseMarkdown，逐行保留单换行并识别围栏代码块、标题、引用与多级列表。
package richinput

import (
	"strings"

	"github.com/egoist/mygo/ui/richtext"
)

// ParseMarkdown 将输入框 Markdown 文本解析为 richtext.Text。
// 与标准 CommonMark 不同，本解析器逐行保留单换行，且不将下划线 `_` 误判为斜体。
func ParseMarkdown(md string) richtext.Text {
	return ParseMarkdownWithChips(md, nil, nil)
}

// ParseMarkdownWithChips 将输入框 Markdown 解析为 richtext.Text，并将非代码块、非行内代码中的【label】转为原子芯片 run。
func ParseMarkdownWithChips(md string, chips []InlineChip, makeAtt func(InlineChip) *richtext.Attachment) richtext.Text {
	if md == "" {
		return richtext.Text{}
	}
	var chipCtx *chipParseCtx
	if len(chips) > 0 && makeAtt != nil {
		chipCtx = &chipParseCtx{
			chips:   chips,
			taken:   make([]bool, len(chips)),
			makeAtt: makeAtt,
		}
	}
	norm := strings.ReplaceAll(md, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	lines := strings.Split(norm, "\n")

	paras := make([]richtext.Paragraph, 0, len(lines))
	for i := 0; i < len(lines); i++ {
		qDepth, rest := stripQuotePrefix(lines[i])

		if fenceChar, fenceLen, lang, ok := parseFenceOpen(rest); ok {
			if closeIdx := findFenceClose(lines, i+1, qDepth, fenceChar, fenceLen); closeIdx > i {
				paras = appendFencedCodeParagraphs(paras, lines[i+1:closeIdx], qDepth, lang)
				i = closeIdx
				continue
			}
		}

		baseStyle := makeQuoteStyle(qDepth)
		if level, content, ok := parseHeadingLine(rest); ok {
			st := baseStyle
			st.Heading = level
			paras = append(paras, richtext.Paragraph{Style: st, Runs: parseInlineMarkdownWithChips(content, chipCtx)})
			continue
		}
		if listStyle, content, ok := parseListLine(rest, baseStyle); ok {
			paras = append(paras, richtext.Paragraph{Style: listStyle, Runs: parseInlineMarkdownWithChips(content, chipCtx)})
			continue
		}
		paras = append(paras, richtext.Paragraph{Style: baseStyle, Runs: parseInlineMarkdownWithChips(rest, chipCtx)})
	}
	return richtext.TextOf(paras...)
}

func makeQuoteStyle(depth int) richtext.ParagraphStyle {
	if depth <= 0 {
		return richtext.ParagraphStyle{}
	}
	st := richtext.ParagraphStyle{Quote: true}
	if depth > 1 {
		st.QuoteDepth = depth
	}
	return st
}

func stripQuotePrefix(line string) (depth int, rest string) {
	rest = line
	for {
		trimmed := stripUpToSpaces(rest, 3)
		if !strings.HasPrefix(trimmed, ">") {
			break
		}
		depth++
		after := trimmed[1:]
		if strings.HasPrefix(after, " ") {
			after = after[1:]
		}
		rest = after
	}
	return depth, rest
}

func stripExactQuotes(line string, depth int) (string, bool) {
	rest := line
	for range depth {
		trimmed := stripUpToSpaces(rest, 3)
		if !strings.HasPrefix(trimmed, ">") {
			return "", false
		}
		after := trimmed[1:]
		if strings.HasPrefix(after, " ") {
			after = after[1:]
		}
		rest = after
	}
	return rest, true
}

func stripUpToSpaces(s string, maxSpaces int) string {
	i := 0
	for i < len(s) && i < maxSpaces && s[i] == ' ' {
		i++
	}
	return s[i:]
}

func parseFenceOpen(line string) (ch byte, fenceLen int, lang string, ok bool) {
	trimmed := stripUpToSpaces(line, 3)
	if len(trimmed) < 3 || (trimmed[0] != '`' && trimmed[0] != '~') {
		return 0, 0, "", false
	}
	ch = trimmed[0]
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, "", false
	}
	info := strings.TrimSpace(trimmed[n:])
	if ch == '`' && strings.Contains(info, "`") {
		return 0, 0, "", false
	}
	if fields := strings.Fields(info); len(fields) > 0 {
		lang = fields[0]
	}
	return ch, n, lang, true
}

func findFenceClose(lines []string, from, qDepth int, fenceChar byte, fenceLen int) int {
	for j := from; j < len(lines); j++ {
		rest := lines[j]
		if qDepth > 0 {
			var ok bool
			rest, ok = stripExactQuotes(rest, qDepth)
			if !ok {
				return -1
			}
		}
		if isFenceClose(rest, fenceChar, fenceLen) {
			return j
		}
	}
	return -1
}

func isFenceClose(line string, fenceChar byte, minLen int) bool {
	trimmed := stripUpToSpaces(line, 3)
	n := 0
	for n < len(trimmed) && trimmed[n] == fenceChar {
		n++
	}
	if n < minLen {
		return false
	}
	return strings.Trim(trimmed[n:], " \t") == ""
}

func appendFencedCodeParagraphs(paras []richtext.Paragraph, body []string, qDepth int, lang string) []richtext.Paragraph {
	base := makeQuoteStyle(qDepth)
	base.CodeBlock = true
	firstStyle := base
	firstStyle.ID = CodeBlockLangID(lang)
	if len(body) == 0 {
		return append(paras, richtext.Paragraph{Style: firstStyle})
	}
	for idx, raw := range body {
		line := raw
		if qDepth > 0 {
			if stripped, ok := stripExactQuotes(raw, qDepth); ok {
				line = stripped
			}
		}
		st := base
		if idx == 0 {
			st = firstStyle
		}
		p := richtext.Paragraph{Style: st}
		if line != "" {
			p.Runs = []richtext.Run{{Text: line}}
		}
		paras = append(paras, p)
	}
	return paras
}

func parseHeadingLine(line string) (level int, content string, ok bool) {
	trimmed := stripUpToSpaces(line, 3)
	n := 0
	for n < len(trimmed) && n < 6 && trimmed[n] == '#' {
		n++
	}
	if n == 0 || n >= len(trimmed) || (trimmed[n] != ' ' && trimmed[n] != '\t') {
		return 0, "", false
	}
	return n, trimmed[n+1:], true
}

func parseListLine(line string, base richtext.ParagraphStyle) (richtext.ParagraphStyle, string, bool) {
	spaces := 0
	i := 0
	for i < len(line) {
		if line[i] == ' ' {
			spaces++
			i++
		} else if line[i] == '\t' {
			spaces += 2
			i++
		} else {
			break
		}
	}
	rest := line[i:]
	if len(rest) < 2 {
		return richtext.ParagraphStyle{}, "", false
	}
	indent := min(spaces/2, 8)
	st := base
	st.Indent = indent

	// 无序或任务列表：- / * / + 后接空格。
	if (rest[0] == '-' || rest[0] == '*' || rest[0] == '+') && rest[1] == ' ' {
		after := rest[2:]
		if len(after) >= 3 && after[0] == '[' && after[2] == ']' &&
			(after[1] == ' ' || after[1] == 'x' || after[1] == 'X') &&
			(len(after) == 3 || after[3] == ' ') {
			st.List = richtext.Tasks
			st.Checked = after[1] == 'x' || after[1] == 'X'
			content := ""
			if len(after) > 4 {
				content = after[4:]
			}
			return st, content, true
		}
		st.List = richtext.Bullets
		return st, after, true
	}

	// 有序列表：1..9 位数字后接 ". " 或 ") "。
	d := 0
	for d < len(rest) && d < 9 && rest[d] >= '0' && rest[d] <= '9' {
		d++
	}
	if d > 0 && d+1 < len(rest) && (rest[d] == '.' || rest[d] == ')') && rest[d+1] == ' ' {
		st.List = richtext.Numbers
		return st, rest[d+2:], true
	}
	return richtext.ParagraphStyle{}, "", false
}
