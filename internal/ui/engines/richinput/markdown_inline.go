// markdown_inline.go 实现输入框专用的安全行内 Markdown 解析器。
// 核心入口为 parseInlineMarkdown 与 isAllowedLinkURL，支持行内代码、加粗、斜体、删除线与安全协议链接，不误判下划线。
package richinput

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/richtext"
)

type chipParseCtx struct {
	chips   []InlineChip
	taken   []bool
	makeAtt func(InlineChip) *richtext.Attachment
}

func parseInlineMarkdown(s string) []richtext.Run {
	return parseInlineMarkdownWithChips(s, nil)
}

func parseInlineMarkdownWithChips(s string, chipCtx *chipParseCtx) []richtext.Run {
	if s == "" {
		return nil
	}
	var out []richtext.Run
	parseInlineInto(&out, s, richtext.Attributes{}, chipCtx)
	return out
}

type inlineScanState struct {
	noBacktick       uint64
	noStrike         bool
	noStar1          bool
	noStar2          bool
	noStar3          bool
	noLink           bool
	checkedLinkBytes bool
}

func (st *inlineScanState) resetAfterLink() {
	// 链接 URL 内部可能消费了单个反引号，成功后重置其他定界符枯竭标记以保持扫描严格等价。
	st.noBacktick = 0
	st.noStrike = false
	st.noStar1 = false
	st.noStar2 = false
	st.noStar3 = false
}

func parseInlineInto(out *[]richtext.Run, s string, attr richtext.Attributes, chipCtx *chipParseCtx) {
	var scan inlineScanState
	plainStart := 0
	flush := func(end int) {
		if end <= plainStart {
			return
		}
		seg := s[plainStart:end]
		if chipCtx != nil && !attr.Code && attr.Link == "" {
			if hits := scanChipPlaceholdersWithTaken(seg, chipCtx.chips, chipCtx.taken); len(hits) > 0 {
				cursor := 0
				obj := string(richtext.ObjectReplacement)
				for _, hit := range hits {
					if hit.Start > cursor {
						*out = appendMergedRun(*out, richtext.Run{Text: seg[cursor:hit.Start], Attributes: attr})
					}
					at := chipCtx.makeAtt(hit.Chip)
					chipAttr := richtext.Attributes{
						Weight:        attr.Weight,
						Italic:        attr.Italic,
						Strikethrough: attr.Strikethrough,
						Attachment:    at,
						Link:          chipLinkPrefix + hit.Chip.ID,
					}
					*out = appendMergedRun(*out, richtext.Run{
						Text:       obj,
						Attributes: chipAttr,
					})
					cursor = hit.End
				}
				if cursor < len(seg) {
					*out = appendMergedRun(*out, richtext.Run{Text: seg[cursor:], Attributes: attr})
				}
				return
			}
		}
		*out = appendMergedRun(*out, richtext.Run{Text: seg, Attributes: attr})
	}

	for i := 0; i < len(s); {
		switch s[i] {
		case '`':
			ticks := countByteRun(s, i, '`')
			if closePos := findMatchingBackticksCached(s, i+ticks, ticks, &scan); closePos >= 0 {
				flush(i)
				raw := s[i+ticks : closePos]
				if len(raw) >= 2 && raw[0] == ' ' && raw[len(raw)-1] == ' ' && strings.Trim(raw, " ") != "" {
					raw = raw[1 : len(raw)-1]
				}
				codeAttr := attr
				codeAttr.Code = true
				*out = appendMergedRun(*out, richtext.Run{Text: raw, Attributes: codeAttr})
				i = closePos + ticks
				plainStart = i
				continue
			}
			i += ticks

		case '[':
			if attr.Link == "" && !scan.noLink {
				if !scan.checkedLinkBytes {
					scan.checkedLinkBytes = true
					if strings.IndexByte(s[i+1:], ']') < 0 || strings.IndexByte(s[i+1:], ')') < 0 {
						scan.noLink = true
					}
				}
				if !scan.noLink {
					if label, url, next, ok := parseInlineLinkAt(s, i, &scan); ok {
						flush(i)
						linkAttr := attr
						linkAttr.Link = url
						parseInlineInto(out, label, linkAttr, chipCtx)
						scan.resetAfterLink()
						i = next
						plainStart = i
						continue
					}
				}
			}
			i++

		case '~':
			if !attr.Strikethrough && !scan.noStrike && i+1 < len(s) && s[i+1] == '~' {
				closePos, ok, exhausted := findInlineClose(s, i+2, '~', 2, &scan)
				if ok {
					flush(i)
					strikeAttr := attr
					strikeAttr.Strikethrough = true
					parseInlineInto(out, s[i+2:closePos], strikeAttr, chipCtx)
					i = closePos + 2
					plainStart = i
					continue
				}
				if exhausted {
					scan.noStrike = true
				}
			}
			i++

		case '*':
			// 优先尝试 ***bold italic***；未闭合则回退到 **bold** 与 *italic*。
			if !attr.Bold() && !attr.Italic && !scan.noStar3 && strings.HasPrefix(s[i:], "***") {
				closePos, ok, exhausted := findInlineClose(s, i+3, '*', 3, &scan)
				if ok {
					flush(i)
					bothAttr := attr
					bothAttr.Weight = 700
					bothAttr.Italic = true
					parseInlineInto(out, s[i+3:closePos], bothAttr, chipCtx)
					i = closePos + 3
					plainStart = i
					continue
				}
				if exhausted {
					scan.noStar3 = true
				}
			}
			if !attr.Bold() && !scan.noStar2 && i+1 < len(s) && s[i+1] == '*' {
				closePos, ok, exhausted := findInlineClose(s, i+2, '*', 2, &scan)
				if ok {
					flush(i)
					boldAttr := attr
					boldAttr.Weight = 700
					parseInlineInto(out, s[i+2:closePos], boldAttr, chipCtx)
					i = closePos + 2
					plainStart = i
					continue
				}
				if exhausted {
					scan.noStar2 = true
				}
			}
			if !attr.Italic && !scan.noStar1 {
				closePos, ok, exhausted := findInlineClose(s, i+1, '*', 1, &scan)
				if ok {
					flush(i)
					italicAttr := attr
					italicAttr.Italic = true
					parseInlineInto(out, s[i+1:closePos], italicAttr, chipCtx)
					i = closePos + 1
					plainStart = i
					continue
				}
				if exhausted {
					scan.noStar1 = true
				}
			}
			i++

		default:
			if s[i] < utf8.RuneSelf {
				i++
			} else {
				_, size := utf8.DecodeRuneInString(s[i:])
				i += size
			}
		}
	}
	flush(len(s))
}

func appendMergedRun(runs []richtext.Run, r richtext.Run) []richtext.Run {
	if r.Text == "" {
		return runs
	}
	if n := len(runs); n > 0 && runs[n-1].Attributes == r.Attributes && r.Attributes.Attachment == nil {
		runs[n-1].Text += r.Text
		return runs
	}
	return append(runs, r)
}

func countByteRun(s string, at int, ch byte) int {
	n := 0
	for at+n < len(s) && s[at+n] == ch {
		n++
	}
	return n
}

func findMatchingBackticksCached(s string, from, ticks int, scan *inlineScanState) int {
	if scan != nil && ticks > 0 && ticks < 64 && scan.noBacktick&(uint64(1)<<ticks) != 0 {
		return -1
	}
	for i := from; i < len(s); {
		off := strings.IndexByte(s[i:], '`')
		if off < 0 {
			break
		}
		i += off
		n := countByteRun(s, i, '`')
		if n == ticks {
			return i
		}
		i += n
	}
	if scan != nil && ticks > 0 && ticks < 64 {
		scan.noBacktick |= uint64(1) << ticks
	}
	return -1
}

// findInlineClose 查找与开定界符对应的闭合定界符起点，跳过行内代码并拒绝空白贴边。
// exhausted 仅在扫描直达文末仍无合法闭合符时为 true，供外层记录单调枯竭以避免 O(N^2) 退化。
func findInlineClose(s string, contentStart int, ch byte, delimLen int, scan *inlineScanState) (pos int, ok, exhausted bool) {
	if contentStart >= len(s) {
		return -1, false, true
	}
	if b := s[contentStart]; b < utf8.RuneSelf {
		if b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f' {
			return -1, false, false
		}
	} else {
		firstRune, _ := utf8.DecodeRuneInString(s[contentStart:])
		if unicode.IsSpace(firstRune) {
			return -1, false, false
		}
	}
	if delimLen == 1 && s[contentStart] == ch {
		return -1, false, false
	}

	for i := contentStart; i < len(s); {
		if s[i] == '`' {
			ticks := countByteRun(s, i, '`')
			if closeTick := findMatchingBackticksCached(s, i+ticks, ticks, scan); closeTick >= 0 {
				i = closeTick + ticks
				continue
			}
			i += ticks
			continue
		}
		if s[i] == ch {
			runLen := countByteRun(s, i, ch)
			// 针对 **bold *both***：当遇到长度大于 delimLen 的星号串时取最末尾的 delimLen 个闭合外层。
			if runLen >= delimLen {
				cand := i
				if delimLen == 2 && runLen > 2 {
					cand = i + runLen - delimLen
				} else if delimLen == 1 && runLen > 1 {
					i += runLen
					continue
				}
				if cand > contentStart {
					prevRune, _ := utf8.DecodeLastRuneInString(s[:cand])
					if !unicode.IsSpace(prevRune) {
						return cand, true, false
					}
				}
			}
			i += runLen
			continue
		}
		if s[i] < utf8.RuneSelf {
			i++
		} else {
			_, size := utf8.DecodeRuneInString(s[i:])
			i += size
		}
	}
	return -1, false, true
}

func hasAllowedLinkScheme(s string) bool {
	switch {
	case len(s) > len("http://") && strings.EqualFold(s[:len("http://")], "http://"):
		return true
	case len(s) > len("https://") && strings.EqualFold(s[:len("https://")], "https://"):
		return true
	case len(s) > len("file://") && strings.EqualFold(s[:len("file://")], "file://"):
		return true
	case len(s) > len("mailto:") && strings.EqualFold(s[:len("mailto:")], "mailto:"):
		return true
	default:
		return false
	}
}

func parseInlineLinkAt(s string, start int, scan *inlineScanState) (label, url string, next int, ok bool) {
	closeBracket := -1
	for i := start + 1; i < len(s); {
		if s[i] == '`' {
			ticks := countByteRun(s, i, '`')
			if closeTick := findMatchingBackticksCached(s, i+ticks, ticks, scan); closeTick >= 0 {
				i = closeTick + ticks
				continue
			}
			i += ticks
			continue
		}
		if s[i] == '[' {
			return "", "", 0, false
		}
		if s[i] == ']' {
			closeBracket = i
			break
		}
		i++
	}
	if closeBracket < 0 {
		if scan != nil {
			scan.noLink = true
		}
		return "", "", 0, false
	}
	if closeBracket <= start+1 || closeBracket+2 >= len(s) || s[closeBracket+1] != '(' {
		return "", "", 0, false
	}
	urlStart := closeBracket + 2
	if s[urlStart] == '<' {
		if !hasAllowedLinkScheme(s[urlStart+1:]) {
			return "", "", 0, false
		}
		endAngle := strings.IndexByte(s[urlStart+1:], '>')
		if endAngle <= 0 {
			return "", "", 0, false
		}
		closeParen := urlStart + 1 + endAngle + 1
		if closeParen >= len(s) || s[closeParen] != ')' {
			return "", "", 0, false
		}
		url = s[urlStart+1 : urlStart+1+endAngle]
		if !isAllowedLinkURL(url) {
			return "", "", 0, false
		}
		return s[start+1 : closeBracket], url, closeParen + 1, true
	}
	if !hasAllowedLinkScheme(s[urlStart:]) {
		return "", "", 0, false
	}

	depth := 1
	closeParen := -1
	for i := urlStart; i < len(s); i++ {
		c := s[i]
		if c <= ' ' || c == 0x7f || c == '\\' {
			return "", "", 0, false
		}
		switch c {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				closeParen = i
			}
		}
		if closeParen >= 0 {
			break
		}
	}
	if closeParen <= urlStart {
		return "", "", 0, false
	}
	url = s[urlStart:closeParen]
	if !isAllowedLinkURL(url) {
		return "", "", 0, false
	}
	return s[start+1 : closeBracket], url, closeParen + 1, true
}

// isAllowedLinkURL 仅放行安全协议（http/https/mailto/file）且不含空白或控制字符的链接。
func isAllowedLinkURL(u string) bool {
	if u == "" {
		return false
	}
	for i := 0; i < len(u); i++ {
		if c := u[i]; c <= ' ' || c == 0x7f || c == '\\' {
			return false
		}
	}
	lower := strings.ToLower(u)
	switch {
	case strings.HasPrefix(lower, "http://"):
		return len(u) > len("http://")
	case strings.HasPrefix(lower, "https://"):
		return len(u) > len("https://")
	case strings.HasPrefix(lower, "file://"):
		return len(u) > len("file://")
	case strings.HasPrefix(lower, "mailto:"):
		return len(u) > len("mailto:")
	default:
		return false
	}
}
