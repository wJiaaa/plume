// shell_heredoc.go 识别并安全提取完整闭合、静态字面量分界符的 Shell Here-Doc 正文（供 UnwrapCommandsChecked 递归风控审查）。
package approval

import "strings"

type heredocHeaderMatch struct {
	spanStart int
	spanEnd   int
	delim     string
	stripTabs bool
}

// unwrapStaticShellHeredocs 识别并提取完整闭合、静态字面量分界符的 Shell Here-Doc（如 bash/sh <<'EOF' ... EOF）。
// 未闭合、未加引号的动态分界符（<<EOF）、Here-String（<<<）、进程替换（<(...)）或同段多个 << 一律原样保留，交由风控 fail-closed 拦截。
func unwrapStaticShellHeredocs(cmd string) (string, []string, bool) {
	if !strings.Contains(cmd, "<<") || !strings.Contains(cmd, "\n") {
		return cmd, nil, false
	}
	lines := strings.Split(cmd, "\n")
	var outLines []string
	var bodies []string
	changed := false
	inSingle, inDouble := false, false

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if !inSingle && !inDouble {
			if match, ok := findStaticShellHeredocOnLine(line); ok {
				if closeIdx := findHeredocCloseLine(lines, i+1, match.delim, match.stripTabs); closeIdx >= 0 {
					bodies = append(bodies, extractHeredocBody(lines[i+1:closeIdx], match.stripTabs))
					outLines = append(outLines, strings.TrimSpace(line[:match.spanStart]+" "+line[match.spanEnd:]))
					changed = true
					i = closeIdx
					continue
				}
			}
		}
		outLines = append(outLines, line)
		inSingle, inDouble = advanceLineQuoteState(line, inSingle, inDouble)
	}
	if !changed {
		return cmd, nil, false
	}
	return strings.Join(outLines, "\n"), bodies, true
}

func findStaticShellHeredocOnLine(line string) (heredocHeaderMatch, bool) {
	if !strings.Contains(line, "<<") {
		return heredocHeaderMatch{}, false
	}
	inSingle, inDouble := false, false
	var posList []int
	for i := 0; i < len(line); i++ {
		next, quoted := stepPOSIXQuoteState(line, i, &inSingle, &inDouble)
		if quoted {
			i = next
			continue
		}
		if line[i] == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t' || line[i-1] == ';') {
			break
		}
		if line[i] == '<' && i+1 < len(line) && line[i+1] == '<' {
			if i+2 < len(line) && line[i+2] == '<' {
				return heredocHeaderMatch{}, false
			}
			posList = append(posList, i)
			i++
		}
	}
	if inSingle || inDouble || len(posList) != 1 {
		return heredocHeaderMatch{}, false
	}
	match, ok := parseStaticHeredocDelim(line, posList[0])
	if !ok || !stageAtOffsetIsShellWrapper(line, posList[0]) {
		return heredocHeaderMatch{}, false
	}
	return match, true
}

func parseStaticHeredocDelim(line string, pos int) (heredocHeaderMatch, bool) {
	i := pos + 2
	stripTabs := false
	if i < len(line) && line[i] == '-' {
		stripTabs = true
		i++
	}
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	if i >= len(line) {
		return heredocHeaderMatch{}, false
	}
	var delim string
	var end int
	switch line[i] {
	case '\'', '"':
		closeRel := strings.IndexByte(line[i+1:], line[i])
		if closeRel <= 0 {
			return heredocHeaderMatch{}, false
		}
		delim = line[i+1 : i+1+closeRel]
		end = i + 1 + closeRel + 1
	case '\\':
		j := i + 1
		for j < len(line) && isStaticHeredocIdentByte(line[j]) {
			j++
		}
		if j == i+1 {
			return heredocHeaderMatch{}, false
		}
		delim = line[i+1 : j]
		end = j
	default:
		// 未加引号的分界符（如 <<EOF）会触发外层变量与命令替换，必须保持 fail-closed。
		return heredocHeaderMatch{}, false
	}
	if !isStaticHeredocIdent(delim) || (end < len(line) && !isHeredocAfterBoundary(line[end])) {
		return heredocHeaderMatch{}, false
	}
	return heredocHeaderMatch{spanStart: pos, spanEnd: end, delim: delim, stripTabs: stripTabs}, true
}

func stageAtOffsetIsShellWrapper(line string, pos int) bool {
	stage := extractStageSegmentContaining(line, pos)
	if strings.Contains(stage, "<<<") || strings.Contains(stage, "<(") {
		return false
	}
	prog, rest := extractStageCommand(SplitWords(stage, DialectPOSIX))
	if prog == "command" || prog == "env" {
		restWords := make([]ShellWord, len(rest))
		for idx, tok := range rest {
			restWords[idx] = ShellWord{Text: tok}
		}
		if j := skipWrapperOptions(prog, restWords); j < len(restWords) {
			prog = normalizeProgName(restWords[j].Text)
		}
	}
	return shellWrappers[prog]
}

func findHeredocCloseLine(lines []string, startIdx int, delim string, stripTabs bool) int {
	for idx := startIdx; idx < len(lines); idx++ {
		cand := strings.TrimSuffix(lines[idx], "\r")
		if stripTabs {
			cand = strings.TrimLeft(cand, "\t")
		}
		if cand == delim {
			return idx
		}
	}
	return -1
}

// extractHeredocBody 提取闭合 Here-Doc 正文，跳过引号外的纯注释行以防注释中的撇号破坏后续命令引号状态。
func extractHeredocBody(bodyLines []string, stripTabs bool) string {
	kept := make([]string, 0, len(bodyLines))
	inSingle, inDouble := false, false
	for _, raw := range bodyLines {
		line := strings.TrimSuffix(raw, "\r")
		if stripTabs {
			line = strings.TrimLeft(line, "\t")
		}
		if !inSingle && !inDouble && strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		kept = append(kept, line)
		inSingle, inDouble = advanceLineQuoteState(line, inSingle, inDouble)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

func isStaticHeredocIdent(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	first := s[0]
	if !((first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z') || first == '_') {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !isStaticHeredocIdentByte(s[i]) {
			return false
		}
	}
	return true
}

func isStaticHeredocIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
}

func isHeredocAfterBoundary(b byte) bool {
	switch b {
	case ' ', '\t', '\r', ';', '&', '|', '>', '<', '#', ')':
		return true
	default:
		return false
	}
}
