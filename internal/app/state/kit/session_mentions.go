// session_mentions.go 提供 @session:<id> 单遍安全扫描、宿主尾部注入块剥离与历史会话标题提取纯函数。
package kit

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SessionMentionSpan 描述原始输入中单个合法 @session:<id> 引用的 UTF-8 字节区间 [Start, End) 与目标会话 ID。
type SessionMentionSpan struct {
	Start     int
	End       int
	SessionID string
}

// FindSessionMentionSpans 单遍扫描原始输入并返回全部合法 @session:<id> 的字节区间，
// 严格跳过围栏代码块（``` / ~~~）、行内代码（`...`）、反斜杠转义（\@session:）与邮箱类粘连词元。
func FindSessionMentionSpans(raw string) []SessionMentionSpan {
	if !strings.Contains(raw, "@session:") {
		return nil
	}
	const prefix = "@session:"
	var (
		out         []SessionMentionSpan
		inFence     bool
		fenceChar   byte
		fenceLen    int
		atLineStart = true
		n           = len(raw)
	)
	for i := 0; i < n; {
		if atLineStart {
			lineEnd := strings.IndexByte(raw[i:], '\n')
			if lineEnd < 0 {
				lineEnd = n
			} else {
				lineEnd += i
			}
			line := strings.TrimSuffix(raw[i:lineEnd], "\r")
			if fc, fl, rest, ok := parseMarkdownFenceLine(line); ok {
				if !inFence {
					// CommonMark 约定反引号围栏信息串中不得包含反引号。
					if fc != '`' || !strings.ContainsRune(rest, '`') {
						inFence, fenceChar, fenceLen = true, fc, fl
						i = lineEnd
						if i < n && raw[i] == '\n' {
							i++
						}
						continue
					}
				} else if fc == fenceChar && fl >= fenceLen && strings.TrimSpace(rest) == "" {
					inFence, fenceChar, fenceLen = false, 0, 0
					i = lineEnd
					if i < n && raw[i] == '\n' {
						i++
					}
					continue
				}
			}
			if inFence {
				i = lineEnd
				if i < n && raw[i] == '\n' {
					i++
				}
				continue
			}
			atLineStart = false
		}
		ch := raw[i]
		if ch == '\n' {
			atLineStart = true
			i++
			continue
		}
		if ch == '`' && !hasOddPrecedingBackslashes(raw, i) {
			ticks := 1
			for i+ticks < n && raw[i+ticks] == '`' {
				ticks++
			}
			if closeIdx := findInlineCodeClose(raw, i+ticks, ticks); closeIdx >= 0 {
				i = closeIdx + ticks
				continue
			}
			i += ticks
			continue
		}
		if ch == '@' && strings.HasPrefix(raw[i:], prefix) {
			if !hasOddPrecedingBackslashes(raw, i) && validSessionMentionBoundary(raw, i) {
				start := i + len(prefix)
				end := start
				for end < n {
					r, size := utf8.DecodeRuneInString(raw[end:])
					if !isSessionMentionIDRune(r) {
						break
					}
					end += size
				}
				sid := strings.TrimRight(raw[start:end], ".")
				if sid != "" {
					out = append(out, SessionMentionSpan{
						Start:     i,
						End:       start + len(sid),
						SessionID: sid,
					})
				}
				i = end
				continue
			}
		}
		_, size := utf8.DecodeRuneInString(raw[i:])
		i += size
	}
	return out
}

// ExtractSessionMentionIDs 单遍扫描原始输入并提取去重后的 @session:<id> 目标会话 ID，
// 严格跳过围栏代码块（``` / ~~~）、行内代码（`...`）与反斜杠转义（\@session:）。
func ExtractSessionMentionIDs(raw string) []string {
	spans := FindSessionMentionSpans(raw)
	if len(spans) == 0 {
		return nil
	}
	out := make([]string, 0, len(spans))
	seen := make(map[string]bool, len(spans))
	for _, sp := range spans {
		if !seen[sp.SessionID] {
			seen[sp.SessionID] = true
			out = append(out, sp.SessionID)
		}
	}
	return out
}

// StripTrailingInjectedBlocks 从消息正文末尾循环剥离宿主附加的结构化上下文块：
// <interface-values>、<referenced_sessions> 与 <referenced_skills>。
// 仅在块严格位于末尾且内容匹配宿主格式时剥离，避免误伤用户正文内手写的同名标签。
func StripTrailingInjectedBlocks(text string) string {
	cur := text
	for {
		next, stripped := stripOneTrailingInjectedBlock(cur)
		if !stripped {
			return cur
		}
		cur = next
	}
}

func stripOneTrailingInjectedBlock(text string) (string, bool) {
	trimmedEnd := strings.TrimRight(text, " \t\r\n")
	if trimmedEnd == "" {
		return text, false
	}
	switch {
	case strings.HasSuffix(trimmedEnd, "</interface-values>"):
		if next, ok := stripTrailingTagBlock(trimmedEnd, "<interface-values>", "</interface-values>", nil); ok {
			return next, true
		}
	case strings.HasSuffix(trimmedEnd, "</referenced_sessions>"):
		if next, ok := stripTrailingTagBlock(trimmedEnd, "<referenced_sessions>", "</referenced_sessions>", isHostReferencedSessionsBody); ok {
			return next, true
		}
	case strings.HasSuffix(trimmedEnd, "</referenced_skills>"):
		if next, ok := stripTrailingTagBlock(trimmedEnd, "<referenced_skills>", "</referenced_skills>", isHostReferencedSkillsBody); ok {
			return next, true
		}
	}
	return text, false
}

func stripTrailingTagBlock(trimmedEnd, openTag, closeTag string, validate func(inner string) bool) (string, bool) {
	if !strings.HasSuffix(trimmedEnd, closeTag) {
		return trimmedEnd, false
	}
	bodyEnd := len(trimmedEnd) - len(closeTag)
	openIdx := strings.LastIndex(trimmedEnd[:bodyEnd], openTag)
	if openIdx < 0 {
		return trimmedEnd, false
	}
	inner := trimmedEnd[openIdx+len(openTag) : bodyEnd]
	if validate != nil && !validate(inner) {
		return trimmedEnd, false
	}
	return strings.TrimRight(trimmedEnd[:openIdx], " \t\r\n"), true
}

func isHostReferencedSessionsBody(inner string) bool {
	trimmed := strings.TrimSpace(inner)
	if trimmed == "" {
		return false
	}
	return strings.Contains(trimmed, "<session id=") ||
		strings.HasPrefix(trimmed, "以下为本次消息显式引用的历史会话") ||
		strings.Contains(trimmed, "session://")
}

func isHostReferencedSkillsBody(inner string) bool {
	trimmed := strings.TrimSpace(inner)
	if trimmed == "" {
		return false
	}
	return strings.HasPrefix(trimmed, "以下为本次点名使用的本地技能文件") ||
		strings.Contains(trimmed, "- 技能 `")
}

// ExtractReferencedSessionTitles 从已发送消息的尾部 <referenced_sessions> 块中提取历史会话 ID -> 标题映射，
// 用于被引用的历史会话已删除或尚未加载时在气泡中保留可读标题。
func ExtractReferencedSessionTitles(rawText string) map[string]string {
	if !strings.Contains(rawText, "<referenced_sessions>") {
		return nil
	}
	const openTag, closeTag = "<referenced_sessions>", "</referenced_sessions>"
	openIdx := strings.LastIndex(rawText, openTag)
	if openIdx < 0 {
		return nil
	}
	closeRel := strings.Index(rawText[openIdx+len(openTag):], closeTag)
	if closeRel < 0 {
		return nil
	}
	inner := rawText[openIdx+len(openTag) : openIdx+len(openTag)+closeRel]
	if !isHostReferencedSessionsBody(inner) {
		return nil
	}
	var out map[string]string
	for _, line := range strings.Split(inner, "\n") {
		trimmed := strings.TrimSpace(line)
		if id, title, ok := parseReferencedSessionHeaderLine(trimmed); ok && id != "" && title != "" {
			if out == nil {
				out = make(map[string]string, 2)
			}
			out[id] = title
		}
	}
	return out
}

func parseReferencedSessionHeaderLine(line string) (id, title string, ok bool) {
	// 新格式：<session id="..." title="..." workspace="...">
	if strings.HasPrefix(line, "<session ") {
		id, ok1 := extractQuotedAttr(line, "id=")
		title, ok2 := extractQuotedAttr(line, "title=")
		return id, title, ok1 && ok2
	}
	// 旧格式：session://<id>（标题：<title>）
	if rest, found := strings.CutPrefix(line, "session://"); found {
		if sid, after, hasTitle := strings.Cut(rest, "（标题："); hasTitle {
			if t, trimmed := strings.CutSuffix(after, "）"); trimmed {
				return strings.TrimSpace(sid), strings.TrimSpace(t), true
			}
		}
	}
	return "", "", false
}

func extractQuotedAttr(line, key string) (string, bool) {
	idx := strings.Index(line, key+`"`)
	if idx < 0 {
		return "", false
	}
	start := idx + len(key)
	escaped := false
	for i := start + 1; i < len(line); i++ {
		if escaped {
			escaped = false
			continue
		}
		if line[i] == '\\' {
			escaped = true
			continue
		}
		if line[i] == '"' {
			val, err := strconv.Unquote(line[start : i+1])
			if err != nil {
				return line[start+1 : i], true
			}
			return val, true
		}
	}
	return "", false
}

func parseMarkdownFenceLine(line string) (fenceChar byte, fenceLen int, rest string, ok bool) {
	spaces := 0
	for spaces < len(line) && spaces < 3 && line[spaces] == ' ' {
		spaces++
	}
	s := line[spaces:]
	if len(s) < 3 || (s[0] != '`' && s[0] != '~') {
		return 0, 0, "", false
	}
	fc := s[0]
	fl := 0
	for fl < len(s) && s[fl] == fc {
		fl++
	}
	if fl < 3 {
		return 0, 0, "", false
	}
	return fc, fl, s[fl:], true
}

func findInlineCodeClose(raw string, start, ticks int) int {
	for i := start; i < len(raw); {
		if raw[i] != '`' {
			i++
			continue
		}
		runLen := 1
		for i+runLen < len(raw) && raw[i+runLen] == '`' {
			runLen++
		}
		if runLen == ticks {
			return i
		}
		i += runLen
	}
	return -1
}

func hasOddPrecedingBackslashes(raw string, pos int) bool {
	count := 0
	for j := pos - 1; j >= 0 && raw[j] == '\\'; j-- {
		count++
	}
	return count%2 == 1
}

func validSessionMentionBoundary(raw string, pos int) bool {
	if pos == 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(raw[:pos])
	return unicode.IsSpace(r) || strings.ContainsRune("([{<\"'（【「《,;:，；：\\", r)
}

func isSessionMentionIDRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.'
}
