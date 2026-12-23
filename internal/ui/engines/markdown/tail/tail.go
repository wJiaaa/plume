// tail.go 负责流式输出尾部块级语法补全、代码围栏与表格表头暂缓判定。
package tail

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

// CompleteStreamTail 对齐 Electron apps/desktop/src/renderer/markdown/stream-tail.ts：
// 仅修整流式输出末尾未收口的 Markdown 语法，保证已露出的所有原始字符保持其源字节偏移不变：
//   - 未闭合代码围栏：隐藏未写完的开头围栏行（如 ```go）、半截反引号/波浪线收口行与尾空行；
//   - 末尾孤立块标记（# / - / 1. / >）暂缓显示；
//   - 表格表头在分隔行未写完前暂缓显示，避免先渲染成带竖线的段落再瞬间炸成带框表格；
//   - 未闭合的行内代码（`...）与链接/图片（[label](url）在上限内暂缓显示，收口后整体淡入；
//   - 未闭合的强调与删除线（** / * / __ / _ / ~~）自动补齐收口（含紧贴中文的 **加粗），避免先露出星号再跳粗。
//
// 返回供解析器渲染的 display，以及 display 中属于原始 source 前缀的有效字节终点 visibleEnd。
func CompleteStreamTail(source string) (display string, visibleEnd int) {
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

	// 1. 单遍原地扫描顶层块，仅维护状态机与末行偏移，避免为整篇长回复分配全量行切片。
	var fenceChar byte
	fenceLen := 0
	fenceLineIdx := -1
	fenceStartByte := 0
	inMath := false
	startByte := 0
	startAfterLast := false
	lineIdx := 0
	lastLineStart := 0
	lastLineEnd := 0

	for pos := 0; ; {
		nl := strings.IndexByte(source[pos:], '\n')
		lineStart := pos
		isLast := nl < 0
		lineEnd := len(source)
		if !isLast {
			lineEnd = pos + nl
		}
		line := source[lineStart:lineEnd]
		lastLineStart, lastLineEnd = lineStart, lineEnd

		switch {
		case fenceLen > 0:
			if isClosingFence(line, fenceChar, fenceLen) {
				fenceLen = 0
				fenceChar = 0
				if isLast {
					startAfterLast = true
				} else {
					startByte = lineEnd + 1
				}
			}
		case inMath:
			if strings.HasSuffix(strings.TrimRight(line, " \t\r"), "$$") {
				inMath = false
				if isLast {
					startAfterLast = true
				} else {
					startByte = lineEnd + 1
				}
			}
		default:
			if len(line) == 0 {
				if !isLast {
					startByte = lineEnd + 1
				}
				break
			}
			// 绝大多数正文/表格/列表行首字节为普通可见 ASCII，直接单指令跳过围栏、公式与空行判定。
			switch line[0] {
			case '`', '~':
				if fc, fl := parseOpeningFence(line); fl > 0 {
					fenceChar, fenceLen, fenceLineIdx, fenceStartByte = fc, fl, lineIdx, lineStart
				}
			case '$':
				if len(line) >= 2 && line[1] == '$' {
					rest := strings.TrimRight(line[2:], " \t\r")
					if strings.HasSuffix(rest, "$$") && len(rest) > 2 {
						if isLast {
							startAfterLast = true
						} else {
							startByte = lineEnd + 1
						}
					} else {
						inMath = true
					}
				}
			case ' ', '\t', '\r', '\v', '\f':
				if fc, fl := parseOpeningFence(line); fl > 0 {
					fenceChar, fenceLen, fenceLineIdx, fenceStartByte = fc, fl, lineIdx, lineStart
				} else if rest, ok := trimDollarBlockPrefix(line); ok {
					rest = strings.TrimRight(rest, " \t\r")
					if strings.HasSuffix(rest, "$$") && len(rest) > 2 {
						if isLast {
							startAfterLast = true
						} else {
							startByte = lineEnd + 1
						}
					} else {
						inMath = true
					}
				} else if !isLast && isBlankLine(line) {
					startByte = lineEnd + 1
				}
			default:
				if line[0] >= utf8.RuneSelf && !isLast && isBlankLine(line) {
					startByte = lineEnd + 1
				}
			}
		}

		if isLast {
			break
		}
		pos = lineEnd + 1
		lineIdx++
	}

	lastLine := source[lastLineStart:lastLineEnd]

	// 2. 停在未闭合的代码围栏内：隐藏未换行的开头围栏行、刚换行尚无代码的空围栏、半截收口围栏行与末尾空行。
	if fenceLen > 0 {
		if fenceLineIdx == lineIdx {
			return source[:lastLineStart], lastLineStart
		}
		if isFenceTailNoise(lastLine) {
			if fenceLineIdx == lineIdx-1 {
				return source[:fenceStartByte], fenceStartByte
			}
			cut := max(0, lastLineStart-1)
			return source[:cut], cut
		}
		return source, len(source)
	}
	if inMath || startAfterLast {
		return source, len(source)
	}

	// 3. 仅敲出了块标记、尚无正文的最后一行（# / - / * / + / 1. / >）暂缓显示。
	if isBareBlockMarker(lastLine) {
		return source[:lastLineStart], lastLineStart
	}

	// 4. 表格表头在完整分隔行写完前先暂缓隐藏。
	if holdAt, held := holdTableHeaderAt(source, startByte); held {
		return source[:holdAt], holdAt
	}

	// 5. 行内补全只看最后一个行内单元（不跨越列表项、标题或相邻表格行）。
	unitStart := startByte
	curStart, curEnd := lastLineStart, lastLineEnd
	for curStart > startByte {
		prevEnd := curStart - 1
		prevStart := startByte
		if nl := strings.LastIndexByte(source[startByte:prevEnd], '\n'); nl >= 0 {
			prevStart = startByte + nl + 1
		}
		cur := source[curStart:curEnd]
		prev := source[prevStart:prevEnd]
		if isInlineUnitStart(cur) || (strings.IndexByte(cur, '|') >= 0 && strings.IndexByte(prev, '|') >= 0) {
			unitStart = curStart
			break
		}
		curStart, curEnd = prevStart, prevEnd
	}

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

func trimDollarBlockPrefix(line string) (string, bool) {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i+2 <= len(line) && line[i] == '$' && line[i+1] == '$' {
		return line[i+2:], true
	}
	return "", false
}

func isBlankLine(line string) bool {
	for i := 0; i < len(line); i++ {
		b := line[i]
		if b >= utf8.RuneSelf {
			return strings.TrimSpace(line[i:]) == ""
		}
		if b != ' ' && b != '\t' && b != '\r' {
			return false
		}
	}
	return true
}

func prevLineInTail(tailSrc string, before int) (start, end int, ok bool) {
	if before <= 0 {
		return 0, 0, false
	}
	end = before - 1
	start = strings.LastIndexByte(tailSrc[:end], '\n') + 1
	return start, end, true
}

func holdTableHeaderAt(source string, startByte int) (int, bool) {
	tailSrc := source[startByte:]
	curEnd := len(tailSrc)
	curStart := strings.LastIndexByte(tailSrc, '\n') + 1
	for isBlankLine(tailSrc[curStart:curEnd]) {
		if curStart == 0 {
			return 0, false
		}
		curEnd = curStart - 1
		curStart = strings.LastIndexByte(tailSrc[:curEnd], '\n') + 1
	}
	hasNewlineAfter := curEnd < len(tailSrc)
	endLine := tailSrc[curStart:curEnd]
	p1Start, p1End, hasP1 := prevLineInTail(tailSrc, curStart)
	var p1Line string
	if hasP1 {
		p1Line = tailSrc[p1Start:p1End]
	}
	isHeader := func(line string, hasPrev bool, prevLine string) bool {
		t := strings.TrimLeft(line, " \t")
		if !strings.HasPrefix(t, "|") {
			return false
		}
		return !hasPrev || strings.IndexByte(prevLine, '|') < 0
	}
	if isHeader(endLine, hasP1, p1Line) {
		return startByte + curStart, true
	}
	if hasP1 {
		p2Start, p2End, hasP2 := prevLineInTail(tailSrc, p1Start)
		var p2Line string
		if hasP2 {
			p2Line = tailSrc[p2Start:p2End]
		}
		if isHeader(p1Line, hasP2, p2Line) && isSeparatorCharsOnly(endLine) {
			if !isCompleteTableSeparator(p1Line, endLine, hasNewlineAfter) {
				return startByte + p1Start, true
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
	partCount := 0
	for pos := 0; ; {
		sep := strings.IndexByte(inner[pos:], '|')
		var part string
		if sep < 0 {
			part = inner[pos:]
		} else {
			part = inner[pos : pos+sep]
		}
		cell := strings.TrimSpace(part)
		if cell == "" || strings.IndexByte(cell, '-') < 0 {
			return false
		}
		partCount++
		if sep < 0 {
			break
		}
		pos += sep + 1
	}
	return partCount >= headerCols
}
