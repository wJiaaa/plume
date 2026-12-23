// panel_terminal_links.go 实现终端视口内自定义可点击文件链接识别器（Options.LinkAt），
// 补充识别 MyGo 内置规则未覆盖的 Python 堆栈（File "...", line N）与括号行列格式（path(line[,col])），支持软换行拼接。
package terminal

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/plugins/terminal"
)

const (
	maxLinkWrapRows   = 8
	maxLinkLineRunes  = 2048
	maxLinkPathDigits = 7
)

type linkRunePos struct {
	row  int
	col0 int
	col1 int
}

type logicalLinkLine struct {
	text  string
	cells []linkRunePos
	// byteToRune 记录每个 UTF-8 字节起点对应的 rune 索引（仅用于正则/子串字节区间映射回单元格）。
	byteToRune []int
}

// detectTerminalLinkAt 在持终端锁的主线程上零磁盘 I/O 快速扫描光标所在软换行逻辑行，
// 仅命中扩展编译报错格式时返回带单元格跨度的路径链接，其余情况返回 false 交由 MyGo 内置 URL/路径识别器兜底。
func detectTerminalLinkAt(screen terminal.LinkScreen, col, row int) (terminal.Link, bool) {
	cols, rows := screen.Size()
	if cols <= 0 || rows <= 0 || row < 0 || row >= rows || col < 0 || col >= cols {
		return terminal.Link{}, false
	}
	line, ok := readLogicalLinkLine(screen, cols, rows, row)
	if !ok || line.text == "" {
		return terminal.Link{}, false
	}
	cursorRune := line.runeAtCell(row, col)
	if cursorRune < 0 {
		return terminal.Link{}, false
	}
	if link, matched := matchPythonTracebackLink(line, cursorRune); matched {
		return link, true
	}
	if link, matched := matchParenFileLineLink(line, cursorRune); matched {
		return link, true
	}
	return terminal.Link{}, false
}

func readLogicalLinkLine(screen terminal.LinkScreen, cols, rows, row int) (logicalLinkLine, bool) {
	startRow := row
	for steps := 0; steps < maxLinkWrapRows && startRow > 0 && screen.Wraps(startRow-1); steps++ {
		startRow--
	}
	endRow := row
	for steps := 0; steps < maxLinkWrapRows && endRow+1 < rows && screen.Wraps(endRow); steps++ {
		endRow++
	}

	var b strings.Builder
	cells := make([]linkRunePos, 0, (endRow-startRow+1)*cols)
	byteToRune := make([]int, 0, (endRow-startRow+1)*cols)
	for r := startRow; r <= endRow; r++ {
		rowText, rowCols := screen.RowText(r)
		if rowText == "" || len(rowCols) == 0 {
			continue
		}
		// 仅保留非尾随空白，但中间软换行行需保留完整单元格确保跨行路径不断裂。
		runes := []rune(rowText)
		limit := min(len(runes), len(rowCols))
		if r == endRow {
			for limit > 0 && runes[limit-1] == ' ' {
				limit--
			}
		}
		for i := 0; i < limit; i++ {
			if len(cells) >= maxLinkLineRunes {
				break
			}
			c0 := rowCols[i]
			c1 := c0 + 1
			if i+1 < len(rowCols) && rowCols[i+1] > c0 {
				c1 = rowCols[i+1]
			} else if r == endRow && c1 > cols {
				c1 = cols
			}
			if c1 <= c0 {
				c1 = c0 + 1
			}
			runeIdx := len(cells)
			cells = append(cells, linkRunePos{row: r, col0: c0, col1: min(c1, cols)})
			var tmp [utf8.UTFMax]byte
			n := utf8.EncodeRune(tmp[:], runes[i])
			b.Write(tmp[:n])
			for range n {
				byteToRune = append(byteToRune, runeIdx)
			}
		}
	}
	return logicalLinkLine{text: b.String(), cells: cells, byteToRune: byteToRune}, len(cells) > 0
}

func (l logicalLinkLine) runeAtCell(row, col int) int {
	for i, cell := range l.cells {
		if cell.row == row && col >= cell.col0 && col < cell.col1 {
			return i
		}
	}
	return -1
}

func (l logicalLinkLine) spansForByteRange(bStart, bEnd int) []terminal.LinkSpan {
	if bStart < 0 || bEnd <= bStart || bEnd > len(l.byteToRune) {
		return nil
	}
	rStart := l.byteToRune[bStart]
	rEnd := l.byteToRune[bEnd-1] + 1
	if rStart < 0 || rEnd > len(l.cells) || rEnd <= rStart {
		return nil
	}
	spans := make([]terminal.LinkSpan, 0, 2)
	for i := rStart; i < rEnd; i++ {
		c := l.cells[i]
		if n := len(spans); n > 0 && spans[n-1].Row == c.row && spans[n-1].Col1 == c.col0 {
			spans[n-1].Col1 = c.col1
			continue
		}
		spans = append(spans, terminal.LinkSpan{Row: c.row, Col0: c.col0, Col1: c.col1})
	}
	return spans
}

func (l logicalLinkLine) containsRune(bStart, bEnd, targetRune int) bool {
	if bStart < 0 || bEnd <= bStart || bEnd > len(l.byteToRune) {
		return false
	}
	rStart := l.byteToRune[bStart]
	rEnd := l.byteToRune[bEnd-1] + 1
	return targetRune >= rStart && targetRune < rEnd
}

// matchPythonTracebackLink 识别 Python 堆栈帧 `File "path/to/mod.py", line 42`。
func matchPythonTracebackLink(l logicalLinkLine, cursorRune int) (terminal.Link, bool) {
	const prefix = `File "`
	searchFrom := 0
	for searchFrom < len(l.text) {
		rel := strings.Index(l.text[searchFrom:], prefix)
		if rel < 0 {
			return terminal.Link{}, false
		}
		pathStart := searchFrom + rel + len(prefix)
		quoteRel := strings.IndexByte(l.text[pathStart:], '"')
		if quoteRel <= 0 {
			searchFrom = pathStart
			continue
		}
		pathEnd := pathStart + quoteRel
		rawPath := strings.TrimSpace(l.text[pathStart:pathEnd])
		afterQuote := pathEnd + 1
		if !isPlausibleLinkPath(rawPath) {
			searchFrom = afterQuote
			continue
		}
		lineStart := afterQuote
		if strings.HasPrefix(l.text[lineStart:], ", line ") {
			numStart := lineStart + len(", line ")
			numEnd := numStart
			for numEnd < len(l.text) && numEnd-numStart < maxLinkPathDigits && isASCIIDigit(l.text[numEnd]) {
				numEnd++
			}
			if numEnd > numStart {
				lineNum, err := strconv.Atoi(l.text[numStart:numEnd])
				if err == nil && lineNum > 0 && l.containsRune(pathStart, numEnd, cursorRune) {
					return terminal.Link{
						Text:  rawPath + ":" + strconv.Itoa(lineNum),
						Path:  true,
						Spans: l.spansForByteRange(pathStart, numEnd),
					}, true
				}
				searchFrom = numEnd
				continue
			}
		}
		searchFrom = afterQuote
	}
	return terminal.Link{}, false
}

// matchParenFileLineLink 识别 TypeScript/Vite/MSVC/C# 括号行列格式 `src/app.ts(42,10)` 或 `src/app.ts(42)`。
func matchParenFileLineLink(l logicalLinkLine, cursorRune int) (terminal.Link, bool) {
	s := l.text
	for i := 0; i < len(s); i++ {
		if s[i] != '(' {
			continue
		}
		lineNum, closeIdx, ok := parseParenLineCol(s, i)
		if !ok {
			continue
		}
		pathStart := scanPathStartBackward(s, i)
		if pathStart >= i {
			continue
		}
		rawPath := s[pathStart:i]
		if !isPlausibleLinkPath(rawPath) {
			continue
		}
		spanEnd := closeIdx + 1
		if !l.containsRune(pathStart, spanEnd, cursorRune) {
			continue
		}
		return terminal.Link{
			Text:  rawPath + ":" + strconv.Itoa(lineNum),
			Path:  true,
			Spans: l.spansForByteRange(pathStart, spanEnd),
		}, true
	}
	return terminal.Link{}, false
}

func parseParenLineCol(s string, openIdx int) (lineNum int, closeIdx int, ok bool) {
	i := openIdx + 1
	numStart := i
	for i < len(s) && i-numStart < maxLinkPathDigits && isASCIIDigit(s[i]) {
		i++
	}
	if i == numStart {
		return 0, 0, false
	}
	n, err := strconv.Atoi(s[numStart:i])
	if err != nil || n <= 0 {
		return 0, 0, false
	}
	if i < len(s) && s[i] == ')' {
		return n, i, true
	}
	if i < len(s) && s[i] == ',' {
		i++
		colStart := i
		for i < len(s) && i-colStart < maxLinkPathDigits && isASCIIDigit(s[i]) {
			i++
		}
		if i > colStart && i < len(s) && s[i] == ')' {
			return n, i, true
		}
	}
	return 0, 0, false
}

func scanPathStartBackward(s string, end int) int {
	i := end
	for i > 0 {
		r, sz := utf8.DecodeLastRuneInString(s[:i])
		if isTerminalLinkDelimiter(r) {
			break
		}
		i -= sz
	}
	return i
}

func isTerminalLinkDelimiter(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case '"', '\'', '`', '(', ')', '[', ']', '<', '>', '{', '}', ',', ';', '|':
		return true
	}
	return false
}

func isPlausibleLinkPath(p string) bool {
	if p == "" || strings.Contains(p, "://") || pathHasDotDotSegment(p) {
		return false
	}
	// 至少包含路径分隔符或文件扩展名，避免把普通函数调用 foo(12) 误判为文件链接。
	hasSep := strings.ContainsAny(p, `/\`)
	dot := strings.LastIndexByte(p, '.')
	hasExt := dot > 0 && dot < len(p)-1 && !strings.ContainsAny(p[dot+1:], `/\`)
	if !hasExt {
		return false
	}
	ext := p[dot+1:]
	if len(ext) > 12 {
		return false
	}
	for _, r := range ext {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	if !hasSep && strings.HasPrefix(p, ".") {
		return false
	}
	return true
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}
