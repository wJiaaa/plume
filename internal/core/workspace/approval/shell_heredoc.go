// shell_heredoc.go 识别并安全提取完整闭合、静态字面量分界符的 Shell Here-Doc 正文（供 UnwrapCommandsChecked 递归风控审查）。
package approval

import (
	"regexp"
	"strings"
)

// heredocDelimRe 取出 << 后面的分界符，带不带引号都认。
var heredocDelimRe = regexp.MustCompile(`^<<(-?)[ \t]*\\?['"]?([A-Za-z_][A-Za-z0-9_]*)`)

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
	pos, ok := soleHeredocOffset(line)
	if !ok {
		return heredocHeaderMatch{}, false
	}
	match, ok := parseStaticHeredocDelim(line, pos)
	if !ok || !stageAtOffsetIsShellWrapper(line, pos) {
		return heredocHeaderMatch{}, false
	}
	return match, true
}

// soleHeredocOffset 返回一行里唯一一个引号外 << 的位置；有 <<<、多个 << 或引号没闭合时返回 false。
func soleHeredocOffset(line string) (int, bool) {
	if !strings.Contains(line, "<<") {
		return 0, false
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
				return 0, false
			}
			posList = append(posList, i)
			i++
		}
	}
	if inSingle || inDouble || len(posList) != 1 {
		return 0, false
	}
	return posList[0], true
}

// dropHeredocBodies 去掉闭合 Here-Doc 的正文，避免把写进文件或提交信息里的文字当成命令。
// 正文里的 $(...) 仍会执行，由 ExtractSubstitutions 单独拆出来检查；没闭合或看不准的原样保留。
func dropHeredocBodies(cmd string) string {
	if !strings.Contains(cmd, "<<") || !strings.Contains(cmd, "\n") {
		return cmd
	}
	lines := strings.Split(cmd, "\n")
	var out []string
	inSingle, inDouble := false, false
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		out = append(out, line)
		if !inSingle && !inDouble {
			if pos, ok := soleHeredocOffset(line); ok {
				if m := heredocDelimRe.FindStringSubmatch(line[pos:]); m != nil {
					if closeIdx := findHeredocCloseLine(lines, i+1, m[2], m[1] == "-"); closeIdx >= 0 {
						i = closeIdx
						continue
					}
				}
			}
		}
		inSingle, inDouble = advanceLineQuoteState(line, inSingle, inDouble)
	}
	return strings.Join(out, "\n")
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
