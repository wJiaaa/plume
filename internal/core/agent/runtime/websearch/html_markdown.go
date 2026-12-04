// html_markdown.go 提供轻量纯 Go、零外部 DOM 依赖的 HTML 到 Markdown 转换器：
// 清洗 script/style/nav 等噪声，保留标题、嵌套列表、表格、代码块与正文中的裸 '<'。
package websearch

import (
	"fmt"
	"regexp"
	"strings"
)

const maxHTMLDepth = 64

// htmlDropTags 列出整段内容均属非正文噪声且有闭合标签的元素（不含 void 元素如 embed）。
var htmlDropTags = map[string]bool{
	"script":   true,
	"style":    true,
	"noscript": true,
	"svg":      true,
	"canvas":   true,
	"template": true,
	"iframe":   true,
	"object":   true,
	"nav":      true,
}

var htmlLineBreakTags = map[string]bool{
	"br": true,
	"tr": true,
	"li": true,
	"dt": true,
	"dd": true,
}

var htmlBlockTags = map[string]bool{
	"p": true, "div": true, "section": true, "article": true,
	"header": true, "footer": true, "main": true, "aside": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"blockquote": true, "pre": true, "table": true, "ul": true, "ol": true,
	"dl": true, "form": true, "figure": true, "hr": true,
}

var (
	htmlSpaceRe         = regexp.MustCompile(`\s+`)
	htmlTrailSpaceNLRe  = regexp.MustCompile(`[ \t]+\n`)
	htmlMultiBlankNLRe  = regexp.MustCompile(`\n{3,}`)
	htmlInnerMultiSpcRe = regexp.MustCompile(`(\S)[ \t]{2,}`)
	htmlTagNameRe       = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
)

type htmlTokenKind int

const (
	tokenText htmlTokenKind = iota
	tokenOpen
	tokenClose
)

type htmlToken struct {
	kind htmlTokenKind
	name string
	text string
}

type listFrame struct {
	ordered bool
	count   int
}

// HTMLToMarkdown 将不可信网页 HTML 转换为简洁易读的 Markdown 文本。
// 对病态嵌套或未闭合标签采用宽容策略并施加最大嵌套深度限制，绝不 panic。
func HTMLToMarkdown(html string) string {
	tokens := tokenizeHTML(html)
	var out strings.Builder
	preDepth := 0
	inTable := false
	headerPending := false
	var row []string
	var cell *strings.Builder
	var lists []listFrame
	dropping := ""
	dropDepth := 0

	write := func(s string) {
		if cell != nil {
			cell.WriteString(s)
		} else {
			out.WriteString(s)
		}
	}
	newline := func() {
		if cell != nil {
			return
		}
		cur := out.String()
		if !strings.HasSuffix(cur, "\n") {
			out.WriteByte('\n')
		}
	}
	blankLine := func() {
		if cell != nil {
			return
		}
		cur := strings.TrimRight(out.String(), " \t")
		out.Reset()
		out.WriteString(cur)
		if cur != "" && !strings.HasSuffix(cur, "\n\n") {
			if strings.HasSuffix(cur, "\n") {
				out.WriteByte('\n')
			} else {
				out.WriteString("\n\n")
			}
		}
	}

	for _, tok := range tokens {
		if dropping != "" {
			if tok.kind == tokenOpen && tok.name == dropping {
				dropDepth++
			} else if tok.kind == tokenClose && tok.name == dropping {
				dropDepth--
				if dropDepth <= 0 {
					dropping = ""
					dropDepth = 0
				}
			}
			continue
		}

		if tok.kind == tokenText {
			decoded := DecodeEntities(tok.text)
			if preDepth > 0 {
				write(decoded)
			} else if strings.TrimSpace(decoded) != "" {
				write(htmlSpaceRe.ReplaceAllString(decoded, " "))
			} else if decoded != "" && cell == nil && !strings.HasSuffix(out.String(), " ") {
				write(" ")
			}
			continue
		}

		name := tok.name
		if tok.kind == tokenOpen {
			if htmlDropTags[name] {
				dropping = name
				dropDepth = 1
				continue
			}
			switch name {
			case "pre":
				blankLine()
				write("```\n")
				preDepth++
			case "code":
				if preDepth == 0 {
					write("`")
				}
			case "ul", "ol":
				if len(lists) < maxHTMLDepth {
					lists = append(lists, listFrame{ordered: name == "ol"})
				}
				blankLine()
			case "li":
				newline()
				if len(lists) > 0 {
					frame := &lists[len(lists)-1]
					frame.count++
					indent := strings.Repeat("  ", len(lists)-1)
					if frame.ordered {
						write(fmt.Sprintf("%s%d. ", indent, frame.count))
					} else {
						write(indent + "- ")
					}
				} else {
					write("- ")
				}
			case "table":
				blankLine()
				inTable = true
				headerPending = true
			case "tr":
				row = row[:0]
			case "th", "td":
				cell = &strings.Builder{}
			case "blockquote":
				blankLine()
				write("> ")
			case "hr":
				blankLine()
				write("---")
				blankLine()
			case "br":
				newline()
			case "h1", "h2", "h3", "h4", "h5", "h6":
				blankLine()
				level := int(name[1] - '0')
				write(strings.Repeat("#", level) + " ")
			default:
				if htmlBlockTags[name] {
					blankLine()
				} else if htmlLineBreakTags[name] {
					newline()
				}
			}
			continue
		}

		// 闭合标签处理。
		switch name {
		case "pre":
			if preDepth > 0 {
				preDepth--
			}
			if !strings.HasSuffix(out.String(), "\n") {
				out.WriteByte('\n')
			}
			write("```")
			blankLine()
		case "code":
			if preDepth == 0 {
				write("`")
			}
		case "ul", "ol":
			if len(lists) > 0 {
				lists = lists[:len(lists)-1]
			}
			blankLine()
		case "th", "td":
			if cell != nil {
				row = append(row, strings.TrimSpace(cell.String()))
				cell = nil
			} else {
				row = append(row, "")
			}
		case "tr":
			if inTable && len(row) > 0 {
				newline()
				out.WriteString("| " + strings.Join(row, " | ") + " |")
				newline()
				if headerPending {
					seps := make([]string, len(row))
					for i := range seps {
						seps[i] = " --- "
					}
					out.WriteString("|" + strings.Join(seps, "|") + "|")
					newline()
					headerPending = false
				}
			}
			row = row[:0]
		case "table":
			inTable = false
			headerPending = false
			blankLine()
		default:
			if htmlBlockTags[name] {
				blankLine()
			} else if htmlLineBreakTags[name] {
				newline()
			}
		}
	}

	result := out.String()
	result = htmlTrailSpaceNLRe.ReplaceAllString(result, "\n")
	result = htmlMultiBlankNLRe.ReplaceAllString(result, "\n\n")
	// 锚在非空白字符后以保留嵌套列表行首缩进。
	result = htmlInnerMultiSpcRe.ReplaceAllString(result, "$1 ")
	return strings.TrimSpace(result)
}

func tokenizeHTML(html string) []htmlToken {
	tokens := make([]htmlToken, 0, 64)
	idx := 0
	n := len(html)
	for idx < n {
		next := strings.IndexByte(html[idx:], '<')
		if next < 0 {
			tokens = append(tokens, htmlToken{kind: tokenText, text: html[idx:]})
			break
		}
		next += idx
		if next > idx {
			tokens = append(tokens, htmlToken{kind: tokenText, text: html[idx:next]})
		}
		if next+1 >= n || !isTagStartByte(html[next+1]) {
			tokens = append(tokens, htmlToken{kind: tokenText, text: "<"})
			idx = next + 1
			continue
		}
		// 注释与 DOCTYPE 跳过。
		if strings.HasPrefix(html[next:], "<!--") {
			end := strings.Index(html[next+4:], "-->")
			if end < 0 {
				break
			}
			idx = next + 4 + end + 3
			continue
		}
		if strings.HasPrefix(html[next:], "<!") {
			end := strings.IndexByte(html[next+2:], '>')
			if end < 0 {
				break
			}
			idx = next + 2 + end + 1
			continue
		}

		// 查找标签闭合 '>'，跳过引号属性内的 '>'。
		cursor := next + 1
		var quote byte
		for cursor < n {
			ch := html[cursor]
			if quote != 0 {
				if ch == quote {
					quote = 0
				}
			} else if ch == '"' || ch == '\'' {
				quote = ch
			} else if ch == '>' {
				break
			}
			cursor++
		}
		if cursor >= n {
			tokens = append(tokens, htmlToken{kind: tokenText, text: html[next:]})
			break
		}

		raw := strings.TrimSpace(html[next+1 : cursor])
		idx = cursor + 1
		if raw == "" {
			continue
		}

		closing := strings.HasPrefix(raw, "/")
		body := raw
		if closing {
			body = raw[1:]
		}
		nameEnd := strings.IndexAny(body, " \t\r\n/")
		name := body
		if nameEnd >= 0 {
			name = body[:nameEnd]
		}
		name = strings.ToLower(name)
		if !htmlTagNameRe.MatchString(name) {
			continue
		}
		if closing {
			tokens = append(tokens, htmlToken{kind: tokenClose, name: name})
			continue
		}
		tokens = append(tokens, htmlToken{kind: tokenOpen, name: name})

		// script/style 内部原文直接跳到对应闭合标签，防止代码中的 '<' 或引号吞掉后续正文。
		if name == "script" || name == "style" {
			idx = findRawTagClose(html, idx, name)
		}
	}
	return tokens
}

func isTagStartByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '/' || b == '!'
}

func findRawTagClose(html string, start int, tag string) int {
	lower := strings.ToLower(html[start:])
	needle := "</" + tag
	offset := 0
	for {
		pos := strings.Index(lower[offset:], needle)
		if pos < 0 {
			return len(html)
		}
		after := offset + pos + len(needle)
		if after >= len(lower) {
			return start + offset + pos
		}
		ch := lower[after]
		if ch == '>' || ch == '/' || ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			return start + offset + pos
		}
		offset = after
	}
}
