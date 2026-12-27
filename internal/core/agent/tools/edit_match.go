// edit_match.go 实现 edit 工具的 8 级模糊容错匹配引擎、replacementFor 缩进/引号/转义适配与修改后上下文回显。
package tools

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type matchStrategy string

const (
	stratExact             matchStrategy = "exact"
	stratQuoteNormalized   matchStrategy = "quote_normalized"
	stratLineNumStripped   matchStrategy = "line_number_prefix_stripped"
	stratEscapeNormalized  matchStrategy = "escape_normalized"
	stratUnicodeNormalized matchStrategy = "unicode_escape_normalized"
	stratLineTrimmed       matchStrategy = "line_trimmed"
	stratIndentFlexible    matchStrategy = "indentation_flexible"
	stratBlockAnchor       matchStrategy = "block_anchor"
)

type editMatchSpan struct {
	start    int
	end      int
	strategy matchStrategy
}

var (
	readLinePrefixRe = regexp.MustCompile(`^\s*\d+(?:→|: )`)
	unicodeEscRe     = regexp.MustCompile(`\\u([0-9a-fA-F]{4})`)
)

// applyFuzzyEdit 在规范为 LF 的文本上执行 8 级容错匹配并生成替换后全文、匹配次数、策略与行号变化区间。
func applyFuzzyEdit(text, oldStr, newStr string, replaceAll bool) (updated string, count int, strat matchStrategy, errMsg string) {
	if oldStr == "" {
		return "", 0, "", "old_string 不能为空；如需整文件创建或覆写请使用 write 工具。"
	}
	if oldStr == newStr {
		return "", 0, "", "old_string 与 new_string 完全相同，未产生任何改动。"
	}

	// 1. 精确匹配。
	if spans := findAllExactSpans(text, oldStr); len(spans) > 0 {
		return commitSpans(text, spans, oldStr, newStr, stratExact, replaceAll)
	}

	// 2. 弯直引号规范化匹配。
	if spans := findNormalizedSpans(text, oldStr, normalizeQuotes); len(spans) > 0 {
		return commitSpans(text, spans, oldStr, adaptQuotesToOriginal(text, spans[0], newStr), stratQuoteNormalized, replaceAll)
	}

	// 3. 剥离 read 工具行号前缀（"12→" 或 "12: "）；若剥离后仍有缩进差异，交给后续 6–8 级继续匹配。
	effOld, effNew := oldStr, newStr
	if strippedOld, ok := stripLineNumberPrefixes(oldStr); ok && strippedOld != "" && strippedOld != oldStr {
		strippedNew, _ := stripLineNumberPrefixes(newStr)
		if strippedNew == "" && newStr != "" {
			strippedNew = newStr
		}
		if spans := findAllExactSpans(text, strippedOld); len(spans) > 0 {
			return commitSpans(text, spans, oldStr, strippedNew, stratLineNumStripped, replaceAll)
		}
		effOld, effNew = strippedOld, strippedNew
	}

	// 4. 字面转义序列还原（old_string 经转义还原才命中时，同步还原 new_string 中的结构性转义，同时保护引号内源码字面量）。
	if unescOld := unescapeBasicLiterals(effOld); unescOld != effOld {
		if spans := findAllExactSpans(text, unescOld); len(spans) > 0 {
			return commitSpans(text, spans, oldStr, unescapeReplacementBasic(effOld, effNew), stratEscapeNormalized, replaceAll)
		}
	}

	// 5. \uXXXX Unicode 转义还原（old_string 命中时对 new_string 同步执行同规则还原）。
	if uniOld := unescapeUnicodeLiterals(effOld); uniOld != effOld {
		if spans := findAllExactSpans(text, uniOld); len(spans) > 0 {
			return commitSpans(text, spans, oldStr, unescapeUnicodeLiterals(effNew), stratUnicodeNormalized, replaceAll)
		}
	}

	if spans := findUnicodeEscapedInFile(text, effOld); len(spans) > 0 {
		return commitSpans(text, spans, oldStr, effNew, stratUnicodeNormalized, replaceAll)
	}

	// 以下 3 项仅在非 replace_all 模式下启用，避免全局误替换。
	if !replaceAll {
		// 6. 逐行 trim 匹配。
		if spans := findLineTrimmedSpans(text, effOld); len(spans) > 0 {
			if len(spans) > 1 {
				return "", 0, "", fmt.Sprintf("模糊匹配到 %d 处相似片段，存在歧义，请提供更多上下文使其唯一。", len(spans))
			}
			reind := reindentReplacement(text[spans[0].start:spans[0].end], effOld, effNew)
			return commitSpans(text, spans, oldStr, reind, stratLineTrimmed, false)
		}
		// 7. 公共缩进无关匹配（≥2 行）。
		if spans := findIndentFlexibleSpans(text, effOld); len(spans) > 0 {
			if len(spans) > 1 {
				return "", 0, "", fmt.Sprintf("按缩进无关规则匹配到 %d 处，存在歧义，请提供更多上下文。", len(spans))
			}
			reind := reindentReplacement(text[spans[0].start:spans[0].end], effOld, effNew)
			return commitSpans(text, spans, oldStr, reind, stratIndentFlexible, false)
		}
		// 8. 首尾锚定 + 中间行 Levenshtein 均值相似度 ≥ 0.8（≥3 行）。
		if spans := findBlockAnchorSpans(text, effOld); len(spans) > 0 {
			if len(spans) > 1 {
				return "", 0, "", fmt.Sprintf("块首尾锚定匹配到 %d 处，存在歧义，请提供更多精确上下文。", len(spans))
			}
			reind := reindentReplacement(text[spans[0].start:spans[0].end], effOld, effNew)
			return commitSpans(text, spans, oldStr, reind, stratBlockAnchor, false)
		}
	}

	return "", 0, "", "在文件中未找到匹配的 old_string（已尝试精确、引号、行号前缀、转义与缩进容错匹配）。"
}

func commitSpans(text string, spans []editMatchSpan, oldStr, repl string, strat matchStrategy, replaceAll bool) (string, int, matchStrategy, string) {
	if len(spans) > 1 && !replaceAll {
		return "", 0, "", fmt.Sprintf("old_string 在文件中出现了 %d 次，请提供更多上下文使其唯一，或设置 replace_all=true。", len(spans))
	}
	var b strings.Builder
	cursor := 0
	for _, sp := range spans {
		b.WriteString(text[cursor:sp.start])
		// 仅吞掉整行之后的一个换行，行内删除必须保留下一行的边界。
		if repl == "" && !strings.HasSuffix(oldStr, "\n") && (sp.start == 0 || text[sp.start-1] == '\n') && sp.end < len(text) && text[sp.end] == '\n' {
			sp.end++
		}
		if sp.strategy == stratUnicodeNormalized {
			b.WriteString(escapeUnicodeLike(text[sp.start:sp.end], repl))
		} else {
			b.WriteString(repl)
		}
		cursor = sp.end
	}
	b.WriteString(text[cursor:])
	return b.String(), len(spans), strat, ""
}

func findAllExactSpans(text, needle string) []editMatchSpan {
	if needle == "" {
		return nil
	}
	var spans []editMatchSpan
	offset := 0
	for {
		idx := strings.Index(text[offset:], needle)
		if idx < 0 {
			break
		}
		start := offset + idx
		spans = append(spans, editMatchSpan{start: start, end: start + len(needle), strategy: stratExact})
		offset = start + len(needle)
	}
	return spans
}

func normalizeQuotes(s string) string {
	r := strings.NewReplacer(
		"\u2018", "'", "\u2019", "'", "\u201A", "'",
		"\u201C", `"`, "\u201D", `"`, "\u201E", `"`,
	)
	return r.Replace(s)
}

func findNormalizedSpans(text, oldStr string, normFn func(string) string) []editMatchSpan {
	normOld := normFn(oldStr)
	if normOld == "" {
		return nil
	}
	// 逐 rune 建立规范串到原字节下标的映射。
	origRunes := []rune(text)
	bytePos := make([]int, len(origRunes)+1)
	var nb strings.Builder
	pos := 0
	for i, r := range origRunes {
		bytePos[i] = pos
		pos += len(string(r))
		nb.WriteString(normFn(string(r)))
	}
	bytePos[len(origRunes)] = len(text)
	normText := nb.String()
	// 引号替换均 1 rune -> 1 rune（ASCII 1 字节），通过 rune 索引准确映回原字节跨度。
	normRunes := []rune(normText)
	oldRunes := []rune(normOld)
	if len(normRunes) != len(origRunes) || len(oldRunes) == 0 {
		return nil
	}
	var spans []editMatchSpan
	for i := 0; i <= len(normRunes)-len(oldRunes); {
		matched := true
		for j := 0; j < len(oldRunes); j++ {
			if normRunes[i+j] != oldRunes[j] {
				matched = false
				break
			}
		}
		if matched {
			spans = append(spans, editMatchSpan{start: bytePos[i], end: bytePos[i+len(oldRunes)], strategy: stratQuoteNormalized})
			i += len(oldRunes)
		} else {
			i++
		}
	}
	return spans
}

func adaptQuotesToOriginal(text string, sp editMatchSpan, repl string) string {
	orig := text[sp.start:sp.end]
	if strings.ContainsAny(orig, "\u201C\u201D") && !strings.ContainsAny(repl, "\u201C\u201D") {
		// 若原片段含弯双引号，简单按成对还原。
		open := true
		var b strings.Builder
		for _, r := range repl {
			if r == '"' {
				if open {
					b.WriteRune('\u201C')
				} else {
					b.WriteRune('\u201D')
				}
				open = !open
				continue
			}
			b.WriteRune(r)
		}
		return b.String()
	}
	return repl
}

func stripLineNumberPrefixes(s string) (string, bool) {
	lines := strings.Split(s, "\n")
	strippedCount := 0
	out := make([]string, len(lines))
	for i, line := range lines {
		if loc := readLinePrefixRe.FindStringIndex(line); loc != nil {
			out[i] = line[loc[1]:]
			strippedCount++
		} else {
			out[i] = line
		}
	}
	if strippedCount == 0 {
		return s, false
	}
	return strings.Join(out, "\n"), true
}

func unescapeBasicLiterals(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	r := strings.NewReplacer(`\n`, "\n", `\t`, "\t", `\r`, "\r", `\"`, `"`, `\'`, `'`, `\\`, `\`)
	return r.Replace(s)
}

func unescapeUnicodeLiterals(s string) string {
	if !strings.Contains(s, `\u`) {
		return s
	}
	return unicodeEscRe.ReplaceAllStringFunc(s, func(m string) string {
		if code, err := strconv.ParseUint(m[2:], 16, 32); err == nil {
			return string(rune(code))
		}
		return m
	})
}

// 仅对码点的十六进制数字忽略大小写，保留相邻源码的大小写语义。
func findUnicodeEscapedInFile(text, oldStr string) []editMatchSpan {
	if !strings.Contains(text, `\u`) {
		return nil
	}
	var pattern strings.Builder
	var offsets []int
	width := 0
	for _, r := range oldStr {
		if r >= 0x80 && r <= 0xffff {
			offsets = append(offsets, width)
			fmt.Fprintf(&pattern, `\\u(?i:%04x)`, r)
			width += 6
		} else {
			pattern.WriteString(regexp.QuoteMeta(string(r)))
			width += len(string(r))
		}
	}
	if len(offsets) == 0 {
		return nil
	}
	re, err := regexp.Compile(pattern.String())
	if err != nil {
		return nil
	}
	var spans []editMatchSpan
	for _, loc := range re.FindAllStringIndex(text, -1) {
		if validUnicodeEscapes(text, loc[0], offsets) {
			spans = append(spans, editMatchSpan{start: loc[0], end: loc[1], strategy: stratUnicodeNormalized})
		}
	}
	return spans
}

func validUnicodeEscapes(text string, start int, offsets []int) bool {
	for _, offset := range offsets {
		pos := start + offset
		i := pos
		for i > 0 && text[i-1] == '\\' {
			i--
		}
		if (pos-i)%2 != 0 {
			return false
		}
	}
	return true
}

func escapeUnicodeLike(matched, repl string) string {
	literals := map[rune]string{}
	upper, lower := 0, 0
	for _, literal := range unicodeEscRe.FindAllString(matched, -1) {
		code, _ := strconv.ParseUint(literal[2:], 16, 16)
		literals[rune(code)] = literal
		for _, digit := range literal[2:] {
			switch {
			case digit >= 'A' && digit <= 'F':
				upper++
			case digit >= 'a' && digit <= 'f':
				lower++
			}
		}
	}
	var out strings.Builder
	for _, r := range repl {
		switch {
		case r < 0x80 || r > 0xffff:
			out.WriteRune(r)
		case literals[r] != "":
			out.WriteString(literals[r])
		case upper > lower:
			fmt.Fprintf(&out, `\u%04X`, r)
		default:
			fmt.Fprintf(&out, `\u%04x`, r)
		}
	}
	return out.String()
}

func lineByteRanges(text string) (lines []string, starts []int, ends []int) {
	lines = strings.Split(text, "\n")
	starts = make([]int, len(lines))
	ends = make([]int, len(lines))
	pos := 0
	for i, l := range lines {
		starts[i] = pos
		ends[i] = pos + len(l)
		pos = ends[i] + 1
	}
	return lines, starts, ends
}

func findLineTrimmedSpans(text, oldStr string) []editMatchSpan {
	tLines, starts, ends := lineByteRanges(text)
	oLines := strings.Split(oldStr, "\n")
	if len(oLines) == 0 || len(oLines) > len(tLines) {
		return nil
	}
	var spans []editMatchSpan
	for i := 0; i <= len(tLines)-len(oLines); i++ {
		ok := true
		for j := range oLines {
			if strings.TrimSpace(tLines[i+j]) != strings.TrimSpace(oLines[j]) {
				ok = false
				break
			}
		}
		if ok {
			spans = append(spans, editMatchSpan{start: starts[i], end: ends[i+len(oLines)-1], strategy: stratLineTrimmed})
		}
	}
	return spans
}

func findIndentFlexibleSpans(text, oldStr string) []editMatchSpan {
	oLines := strings.Split(oldStr, "\n")
	if len(oLines) < 2 {
		return nil
	}
	tLines, starts, ends := lineByteRanges(text)
	if len(oLines) > len(tLines) {
		return nil
	}
	normOld := stripCommonIndent(oLines)
	var spans []editMatchSpan
	for i := 0; i <= len(tLines)-len(oLines); i++ {
		cand := stripCommonIndent(tLines[i : i+len(oLines)])
		if strings.Join(cand, "\n") == strings.Join(normOld, "\n") {
			spans = append(spans, editMatchSpan{start: starts[i], end: ends[i+len(oLines)-1], strategy: stratIndentFlexible})
		}
	}
	return spans
}

const (
	blockAnchorMinLineSim = 0.65
	blockAnchorMinMeanSim = 0.85
)

func findBlockAnchorSpans(text, oldStr string) []editMatchSpan {
	oLines := strings.Split(oldStr, "\n")
	if len(oLines) < 3 {
		return nil
	}
	tLines, starts, ends := lineByteRanges(text)
	if len(oLines) > len(tLines) {
		return nil
	}
	firstO := strings.TrimSpace(oLines[0])
	lastO := strings.TrimSpace(oLines[len(oLines)-1])
	// 拒绝纯空行作为首尾锚点，避免宽松匹配命中任意无关空行区间。
	if firstO == "" || lastO == "" {
		return nil
	}
	var spans []editMatchSpan
	for i := 0; i <= len(tLines)-len(oLines); i++ {
		if strings.TrimSpace(tLines[i]) != firstO || strings.TrimSpace(tLines[i+len(oLines)-1]) != lastO {
			continue
		}
		if blockAnchorMiddleMatch(tLines, oLines, i) {
			spans = append(spans, editMatchSpan{start: starts[i], end: ends[i+len(oLines)-1], strategy: stratBlockAnchor})
		}
	}
	return spans
}

func blockAnchorMiddleMatch(tLines, oLines []string, startIdx int) bool {
	midCount := len(oLines) - 2
	if midCount == 0 {
		return true
	}
	simSum := 0.0
	for j := 1; j < len(oLines)-1; j++ {
		sim := lineSimilarity(strings.TrimSpace(tLines[startIdx+j]), strings.TrimSpace(oLines[j]))
		// 因为长代码块均值容易被大量相同行稀释，所以单行低于下限时直接淘汰以防误替换。
		if sim < blockAnchorMinLineSim {
			return false
		}
		simSum += sim
	}
	return simSum/float64(midCount) >= blockAnchorMinMeanSim
}

func lineSimilarity(a, b string) float64 {
	if a == b {
		return 1.0
	}
	ra, rb := []rune(a), []rune(b)
	maxLen := max(len(ra), len(rb))
	if maxLen == 0 {
		return 1.0
	}
	prev, curr := make([]int, len(rb)+1), make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		curr[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			curr[j] = min(prev[j]+1, min(curr[j-1]+1, prev[j-1]+cost))
		}
		prev, curr = curr, prev
	}
	return 1.0 - float64(prev[len(rb)])/float64(maxLen)
}
