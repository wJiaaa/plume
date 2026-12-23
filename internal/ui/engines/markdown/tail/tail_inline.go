// tail_inline.go 负责流式行内未闭合强调/代码/公式/链接分隔符的安全闭合补全。
package tail

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type openInlineDelim struct {
	fence string
	at    int
}

func closeStreamingInline(text string) (visibleLen int, closers string, trailSpace string) {
	var openBuf [8]openInlineDelim
	open := openBuf[:0]
	end := len(text)
	i := 0

scan:
	for i < len(text) {
		ch := text[i]

		if ch == '\\' {
			if i+2 <= len(text) {
				i += 2
			} else {
				// 末尾孤立反斜杠先藏掉。
				end = i
				break scan
			}
			continue
		}

		if ch == '`' {
			width := runLen(text, i, '`')
			closeAt := findExactRun(text, i+width, '`', width)
			if closeAt >= 0 {
				i = closeAt + width
				continue
			}
			rest := text[i+width:]
			if len(rest) <= tailHoldLimit && strings.IndexByte(rest, '\n') < 0 {
				end = i
				break scan
			}
			i += width
			continue
		}

		if ch == '$' {
			if next, ok := closedMathEnd(text, i); ok {
				i = next
			} else {
				i++
			}
			continue
		}

		if ch == '[' || (ch == '!' && i+1 < len(text) && text[i+1] == '[') {
			from := i
			if ch == '!' {
				from = i + 1
			}
			state, nextPos, labelEnd := scanMarkdownLink(text, from)
			switch state {
			case linkClosed:
				i = nextPos
				continue
			case linkHref:
				href := text[labelEnd+2:] // 跳过 "]("
				if ch == '!' || (len(href) <= tailURLSpan && strings.IndexByte(href, '\n') < 0) {
					end = i
					break scan
				}
				i = from + 1
				continue
			case linkOpen:
				rest := text[from:]
				if len(rest) <= tailHoldLimit && strings.IndexByte(rest, '\n') < 0 {
					end = i
					break scan
				}
				i = from + 1
				continue
			default:
				i = from + 1
				continue
			}
		}

		if ch == '*' || ch == '_' || ch == '~' {
			width := runLen(text, i, ch)
			fence := text[i : i+1]
			if width >= 2 {
				fence = text[i : i+2]
			}

			var prevRune rune
			hasPrev := false
			if i > 0 {
				prevRune, _ = utf8.DecodeLastRuneInString(text[:i])
				hasPrev = true
			}

			// 若能闭合栈中已开的同种标记，则弹栈。
			top := -1
			for k := len(open) - 1; k >= 0; k-- {
				if open[k].fence == fence {
					top = k
					break
				}
			}
			if top >= 0 && hasPrev && !unicode.IsSpace(prevRune) {
				open = open[:top]
				i += len(fence)
				continue
			}

			// 刚敲出标记、后面还没有内容的一串标记：暂缓显示。
			if strings.TrimSpace(text[i+width:]) == "" {
				end = i
				break scan
			}

			afterRune, _ := utf8.DecodeRuneInString(text[i+len(fence):])
			// 单个 * / _ 前面紧贴 ASCII 字母或数字时不当开头（如 a*b、snake_case），汉字不受限。
			glued := len(fence) == 1 && hasPrev && isASCIIAlnum(prevRune)
			if ch != '~' || len(fence) == 2 {
				if !unicode.IsSpace(afterRune) && !glued {
					open = append(open, openInlineDelim{fence: fence, at: i})
					i += len(fence)
					continue
				}
			}
			i += width
			continue
		}

		_, size := utf8.DecodeRuneInString(text[i:])
		i += size
	}

	body := text[:end]
	bodyTrim := strings.TrimRightFunc(body, unicode.IsSpace)
	trailSpace = body[len(bodyTrim):]

	var b strings.Builder
	singleCloser := ""
	closerCount := 0
	for k := len(open) - 1; k >= 0; k-- {
		o := open[k]
		if o.at >= len(bodyTrim) {
			continue
		}
		if len(bodyTrim) == o.at+len(o.fence) {
			bodyTrim = bodyTrim[:o.at]
			trailSpace = ""
		} else {
			if closerCount == 0 {
				singleCloser = o.fence
			} else {
				if closerCount == 1 {
					b.WriteString(singleCloser)
				}
				b.WriteString(o.fence)
			}
			closerCount++
		}
	}
	if closerCount == 1 {
		return len(bodyTrim), singleCloser, trailSpace
	}
	return len(bodyTrim), b.String(), trailSpace
}

func runLen(s string, at int, ch byte) int {
	n := 0
	for at+n < len(s) && s[at+n] == ch {
		n++
	}
	return n
}

func findExactRun(s string, from int, ch byte, width int) int {
	for at := from; at < len(s); at++ {
		if s[at] != ch {
			continue
		}
		n := runLen(s, at, ch)
		if n == width {
			return at
		}
		at += n - 1
	}
	return -1
}

func closedMathEnd(s string, start int) (int, bool) {
	display := start+1 < len(s) && s[start+1] == '$'
	fenceLen := 1
	if display {
		fenceLen = 2
	}
	from := start + fenceLen
	if from >= len(s) {
		return 0, false
	}
	firstR, _ := utf8.DecodeRuneInString(s[from:])
	if unicode.IsSpace(firstR) {
		return 0, false
	}
	for i := from; i < len(s); {
		if s[i] == '\\' {
			i += 2
			continue
		}
		if !display && s[i] == '\n' {
			return 0, false
		}
		if (display && i+1 < len(s) && s[i] == '$' && s[i+1] == '$') || (!display && s[i] == '$') {
			prevR, _ := utf8.DecodeLastRuneInString(s[:i])
			if !unicode.IsSpace(prevR) {
				after := i + fenceLen
				if !display && after < len(s) && s[after] >= '0' && s[after] <= '9' {
					return 0, false
				}
				return after, true
			}
		}
		_, sz := utf8.DecodeRuneInString(s[i:])
		i += sz
	}
	return 0, false
}

type linkScanState uint8

const (
	linkNone linkScanState = iota
	linkOpen
	linkHref
	linkClosed
)

func scanMarkdownLink(s string, start int) (state linkScanState, nextPos int, labelEnd int) {
	depth := 0
	i := start
	for i < len(s) {
		if s[i] == '\\' {
			i += 2
			continue
		}
		if s[i] == '[' {
			depth++
		} else if s[i] == ']' {
			depth--
			if depth == 0 {
				break
			}
		}
		i++
	}
	if depth != 0 || i+1 >= len(s) {
		return linkOpen, 0, 0
	}
	if s[i+1] != '(' {
		return linkNone, 0, 0
	}
	paren := 0
	for j := i + 1; j < len(s); j++ {
		if s[j] == '\\' {
			j++
			continue
		}
		if s[j] == '(' {
			paren++
		} else if s[j] == ')' {
			paren--
			if paren == 0 {
				return linkClosed, j + 1, i
			}
		}
	}
	return linkHref, 0, i
}

func isASCIIAlnum(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}
