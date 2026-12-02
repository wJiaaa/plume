// tail.go 负责流式输出尾部块级语法补全、代码围栏与表格表头暂缓判定。
package markdown

import (
	"strings"
	"unicode/utf8"
)

const (
	// tailHoldLimit 是未闭合行内代码/方括号链接在流式阶段最多暂缓隐藏的字节数，
	// 防止落单的 ` 或 [（如 "区间 [0, 1)"）把整段后续正文一直藏住（对齐 Electron stream-tail.ts HOLD=120）。
	tailHoldLimit = 120
	// tailURLSpan 是链接地址最长仍视为链接的字节数（对齐 inline.ts URL_SPAN=2048）。
	tailURLSpan = 2048
)

type tailLineSpan struct {
	start int // 行首在 source 中的字节偏移
	end   int // 行尾（不含 \n）在 source 中的字节偏移
}

// completeStreamTail 对齐 Electron apps/desktop/src/renderer/markdown/stream-tail.ts：
// 仅修整流式输出末尾未收口的 Markdown 语法，保证已露出的所有原始字符保持其源字节偏移不变：
//   - 未闭合代码围栏：隐藏未写完的开头围栏行（如 ```go）、半截反引号/波浪线收口行与尾空行；
//   - 末尾孤立块标记（# / - / 1. / >）暂缓显示；
//   - 表格表头在分隔行未写完前暂缓显示，避免先渲染成带竖线的段落再瞬间炸成带框表格；
//   - 未闭合的行内代码（`...）与链接/图片（[label](url）在上限内暂缓显示，收口后整体淡入；
//   - 未闭合的强调与删除线（** / * / __ / _ / ~~）自动补齐收口（含紧贴中文的 **加粗），避免先露出星号再跳粗。
//
// 返回供解析器渲染的 display，以及 display 中属于原始 source 前缀的有效字节终点 visibleEnd。
func completeStreamTail(source string) (display string, visibleEnd int) {
	// 兜底裁掉末尾半个 UTF-8 字符。
	n := len(source)
	for i := 1; i <= 3 && i <= n; i++ {
		if source[n-i] < utf8.RuneSelf {
			break
		}
		if utf8.RuneStart(source[n-i]) {
			if !utf8.FullRuneInString(source[n-i:]) {
				n -= i
			}
			break
		}
	}
	source = source[:n]
	if source == "" {
		return "", 0
	}

	var lines []tailLineSpan
	for pos := 0; ; {
		nl := strings.IndexByte(source[pos:], '\n')
		if nl < 0 {
			lines = append(lines, tailLineSpan{start: pos, end: len(source)})
			break
		}
		lines = append(lines, tailLineSpan{start: pos, end: pos + nl})
		pos += nl + 1
	}
	last := len(lines) - 1
	lineText := func(i int) string { return source[lines[i].start:lines[i].end] }

	// 1. 扫描顶层块，找到最后一段起点，并识别是否停在未闭合的代码围栏或 $$ 公式块内。
	var fenceChar byte
	fenceLen := 0
	fenceAt := -1
	inMath := false
	start := 0

	for i := 0; i <= last; i++ {
		line := lineText(i)
		if fenceLen > 0 {
			if isClosingFence(line, fenceChar, fenceLen) {
				fenceLen = 0
				fenceChar = 0
				start = i + 1
			}
			continue
		}
		if inMath {
			if strings.HasSuffix(strings.TrimRight(line, " \t\r"), "$$") {
				inMath = false
				start = i + 1
			}
			continue
		}
		if fc, fl := parseOpeningFence(line); fl > 0 {
			fenceChar, fenceLen, fenceAt = fc, fl, i
			continue
		}
		if trimmed := strings.TrimLeft(line, " \t"); strings.HasPrefix(trimmed, "$$") {
			rest := strings.TrimRight(trimmed[2:], " \t\r")
			if strings.HasSuffix(rest, "$$") && len(rest) > 2 {
				start = i + 1
			} else {
				inMath = true
			}
			continue
		}
		if strings.TrimSpace(line) == "" && i < last {
			start = i + 1
		}
	}

	// 2. 停在未闭合的代码围栏内：隐藏未换行的开头围栏行、刚换行尚无代码的空围栏、半截收口围栏行与末尾空行。
	if fenceLen > 0 {
		if fenceAt == last {
			cut := lines[last].start
			return source[:cut], cut
		}
		if isFenceTailNoise(lineText(last)) {
			if fenceAt == last-1 {
				cut := lines[fenceAt].start
				return source[:cut], cut
			}
			cut := max(0, lines[last].start-1)
			return source[:cut], cut
		}
		return source, len(source)
	}
	if inMath || start > last {
		return source, len(source)
	}

	// 3. 仅敲出了块标记、尚无正文的最后一行（# / - / * / + / 1. / >）暂缓显示。
	if isBareBlockMarker(lineText(last)) {
		cut := lines[last].start
		return source[:cut], cut
	}

	// 4. 表格表头在完整分隔行写完前先暂缓隐藏。
	if holdAt, held := holdTableHeaderAt(lines[start:], source); held {
		return source[:holdAt], holdAt
	}

	// 5. 行内补全只看最后一个行内单元（不跨越列表项、标题或相邻表格行）。
	unit := last
	for i := last; i > start; i-- {
		cur := lineText(i)
		prev := lineText(i - 1)
		if isInlineUnitStart(cur) || (strings.ContainsRune(cur, '|') && strings.ContainsRune(prev, '|')) {
			unit = i
			break
		}
		unit = i - 1
	}

	unitStart := lines[unit].start
	visLen, closers, trailSpace := closeStreamingInline(source[unitStart:])
	visibleEnd = unitStart + visLen
	if closers == "" {
		display = source[:visibleEnd]
		if trailSpace != "" {
			endWithSpace := visibleEnd + len(trailSpace)
			if endWithSpace <= len(source) {
				return source[:endWithSpace], endWithSpace
			}
		}
		return display, visibleEnd
	}
	return source[:visibleEnd] + closers + trailSpace, visibleEnd
}

func parseOpeningFence(line string) (byte, int) {
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	if i >= len(line) {
		return 0, 0
	}
	ch := line[i]
	if ch != '`' && ch != '~' {
		return 0, 0
	}
	n := 0
	for i+n < len(line) && line[i+n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0
	}
	// 反引号围栏的 info 字符串不能再含反引号（否则只是行内代码）。
	if ch == '`' && strings.IndexByte(line[i+n:], '`') >= 0 {
		return 0, 0
	}
	return ch, n
}

func isClosingFence(line string, ch byte, minLen int) bool {
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	n := 0
	for i+n < len(line) && line[i+n] == ch {
		n++
	}
	if n < minLen {
		return false
	}
	return strings.Trim(line[i+n:], " \t\r") == ""
}

func isFenceTailNoise(line string) bool {
	t := strings.Trim(line, " \t\r")
	if t == "" {
		return true
	}
	first := t[0]
	if first != '`' && first != '~' {
		return false
	}
	for i := 1; i < len(t); i++ {
		if t[i] != first {
			return false
		}
	}
	return true
}

func isBareBlockMarker(line string) bool {
	t := strings.Trim(line, " \t\r")
	if t == "" {
		return false
	}
	switch t[0] {
	case '#':
		if len(t) > 6 {
			return false
		}
		for i := 0; i < len(t); i++ {
			if t[i] != '#' {
				return false
			}
		}
		return true
	case '-', '*', '+', '>':
		return len(t) == 1
	}
	// 有序列表裸标记：1. / 12)
	i := 0
	for i < len(t) && t[i] >= '0' && t[i] <= '9' {
		i++
	}
	return i > 0 && i == len(t)-1 && (t[i] == '.' || t[i] == ')')
}

func isInlineUnitStart(line string) bool {
	t := strings.TrimLeft(line, " \t")
	if t == "" {
		return false
	}
	if (t[0] == '-' || t[0] == '*' || t[0] == '+') && len(t) >= 2 && (t[1] == ' ' || t[1] == '\t') {
		return true
	}
	if t[0] == '#' {
		i := 0
		for i < len(t) && i < 6 && t[i] == '#' {
			i++
		}
		return i < len(t) && (t[i] == ' ' || t[i] == '\t')
	}
	i := 0
	for i < len(t) && t[i] >= '0' && t[i] <= '9' {
		i++
	}
	return i > 0 && i+1 < len(t) && (t[i] == '.' || t[i] == ')') && (t[i+1] == ' ' || t[i+1] == '\t')
}

func holdTableHeaderAt(tail []tailLineSpan, source string) (int, bool) {
	// 找最后一个非空行。
	end := len(tail) - 1
	for end >= 0 && strings.TrimSpace(source[tail[end].start:tail[end].end]) == "" {
		end--
	}
	if end < 0 {
		return 0, false
	}
	textOf := func(i int) string { return source[tail[i].start:tail[i].end] }
	isHeader := func(i int) bool {
		t := strings.TrimLeft(textOf(i), " \t")
		if !strings.HasPrefix(t, "|") {
			return false
		}
		return i == 0 || !strings.ContainsRune(textOf(i-1), '|')
	}
	if isHeader(end) {
		return tail[end].start, true
	}
	if end > 0 && isHeader(end-1) {
		sep := textOf(end)
		if isSeparatorCharsOnly(sep) {
			hasNewlineAfter := end < len(tail)-1
			if !isCompleteTableSeparator(textOf(end-1), sep, hasNewlineAfter) {
				return tail[end-1].start, true
			}
		}
	}
	return 0, false
}

func isSeparatorCharsOnly(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" {
		return false
	}
	for i := 0; i < len(t); i++ {
		switch t[i] {
		case '|', ':', '-', ' ', '\t':
		default:
			return false
		}
	}
	return true
}

func countTableCells(line string) int {
	t := strings.TrimSpace(line)
	t = strings.TrimPrefix(t, "|")
	t = strings.TrimSuffix(t, "|")
	if t == "" {
		return 0
	}
	return strings.Count(t, "|") + 1
}

func isCompleteTableSeparator(headerLine, sepLine string, hasNewlineAfter bool) bool {
	t := strings.TrimSpace(sepLine)
	if !strings.ContainsRune(t, '|') || !strings.ContainsRune(t, '-') {
		return false
	}
	headerCols := countTableCells(headerLine)
	if headerCols <= 0 {
		return false
	}
	// 如果分隔行后面还没换行，要求末尾已经敲出收口竖线 |，避免 | --- | -- 提前放出。
	if !hasNewlineAfter && !strings.HasSuffix(t, "|") {
		return false
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(t, "|"), "|")
	parts := strings.Split(inner, "|")
	if len(parts) < headerCols {
		return false
	}
	for _, part := range parts {
		cell := strings.TrimSpace(part)
		if cell == "" || !strings.ContainsRune(cell, '-') {
			return false
		}
	}
	return true
}
