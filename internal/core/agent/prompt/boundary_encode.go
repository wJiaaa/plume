// boundary_encode.go 提供面向模型最终渲染边界的保留容器标签安全编码器与跨会话来信反注入清洗器。
// 常规文本在最终投影时通过只读规范化影子视图最小转义 plume:* 与保留容器标签（保留普通文本里的零宽字符）；
// 跨会话来信经 SanitizePeerText/SanitizePeerLabel 剥除零宽与双向控制符、中和保留标签与合成边界头并隔离前导斜杠命令。
package prompt

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxPeerLabelRunes 限制跨会话来信发送方标签清洗后的最大 Unicode 字符数。
const MaxPeerLabelRunes = 64

// reservedContainerTags 收录所有宿主保留的容器/协议标签名（小写规范形式）。
var reservedContainerTags = map[string]struct{}{
	"project_context":           {},
	"project_instructions":      {},
	"global_user_instructions":  {},
	"user_persona":              {},
	"memory":                    {},
	"workspace_panel_state":     {},
	"workspace_reverted_notice": {},
	"approved-plan":             {},
	"background_job":            {},
	"background_monitor":        {},
	"scheduled_wakeup":          {},
	"system-update":             {},
	"section-update":            {},
	"env":                       {},
	"subagent_result":           {},
	"main-chat-delta":           {},
	"task-context":              {},
	"todo-list":                 {},
	"standing-request":          {},
	"user-requests":             {},
	"files-already-seen":        {},
	"session-report":            {},
	"referenced_sessions":       {},
	"system-reminder":           {},
}

var syntheticBracketHeadersLower = []string{
	"[peer letter",
	"[background delivery",
}

// isShadowIgnorableRune 识别在规范化影子视图中需要折叠的零宽与双向格式混淆字符。
func isShadowIgnorableRune(r rune) bool {
	switch r {
	case '\u00AD', // soft hyphen
		'\u034F', // combining grapheme joiner
		'\u180E', // mongolian vowel separator
		'\u200B', // zero-width space
		'\u200C', // zero-width non-joiner
		'\u200D', // zero-width joiner
		'\u200E', // left-to-right mark
		'\u200F', // right-to-left mark
		'\u2060', // word joiner
		'\uFEFF': // zero-width no-break space / BOM
		return true
	}
	// 双向嵌入/覆盖（U+202A..U+202E）与双向隔离控制符（U+2066..U+2069）。
	return (r >= '\u202A' && r <= '\u202E') || (r >= '\u2066' && r <= '\u2069')
}

type shadowView struct {
	norm    []byte
	origPos []int
}

func buildShadowView(raw string) shadowView {
	sv := shadowView{
		norm:    make([]byte, 0, len(raw)),
		origPos: make([]int, 0, len(raw)),
	}
	for i := 0; i < len(raw); {
		b := raw[i]
		if b < utf8.RuneSelf {
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			sv.norm = append(sv.norm, b)
			sv.origPos = append(sv.origPos, i)
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(raw[i:])
		if isShadowIgnorableRune(r) {
			i += size
			continue
		}
		// 非 ASCII 字符不可能构成 ASCII 保留标签名，记录为占位符 0xFF 以保持字符边界不断裂。
		sv.norm = append(sv.norm, 0xFF)
		sv.origPos = append(sv.origPos, i)
		i += size
	}
	return sv
}

func isTagNameChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
}

func isTagDelimiter(b byte) bool {
	switch b {
	case '>', '/', ' ', '\t', '\n', '\r':
		return true
	default:
		return false
	}
}

// reservedTagMatchAt 检查影子视图 pos 处的 '<' 是否引出闭合或伪造的保留容器标签。
func (sv shadowView) reservedTagMatchAt(pos int) bool {
	n := len(sv.norm)
	if pos >= n || sv.norm[pos] != '<' {
		return false
	}
	i := pos + 1
	if i < n && sv.norm[i] == '/' {
		i++
	}
	if i >= n {
		return false
	}

	// 1. 宿主保留命名空间 plume:<tag>（支持任意有效后缀名）。
	const plumePrefix = "plume:"
	if i+len(plumePrefix) < n && string(sv.norm[i:i+len(plumePrefix)]) == plumePrefix {
		nameStart := i + len(plumePrefix)
		nameEnd := nameStart
		for nameEnd < n && isTagNameChar(sv.norm[nameEnd]) {
			nameEnd++
		}
		if nameEnd > nameStart && (nameEnd == n || isTagDelimiter(sv.norm[nameEnd])) {
			return true
		}
		return false
	}

	// 2. 既有保留容器与协议标签精确匹配。
	nameStart := i
	nameEnd := nameStart
	for nameEnd < n && isTagNameChar(sv.norm[nameEnd]) {
		nameEnd++
	}
	if nameEnd == nameStart {
		return false
	}
	if nameEnd < n && !isTagDelimiter(sv.norm[nameEnd]) {
		return false
	}
	_, reserved := reservedContainerTags[string(sv.norm[nameStart:nameEnd])]
	return reserved
}

// EscapeBoundaryText 在最终发往模型的文本渲染边界最小转义非内核正文中的保留标签（含大小写与零宽混淆变体），
// 普通代码、正常 XML/HTML 与非标签处的零宽字符均原样保真返回。
func EscapeBoundaryText(raw string) string {
	if strings.IndexByte(raw, '<') < 0 {
		return raw
	}
	sv := buildShadowView(raw)
	var escapeOffsets []int
	for pos := 0; pos < len(sv.norm); pos++ {
		if sv.norm[pos] == '<' && sv.reservedTagMatchAt(pos) {
			escapeOffsets = append(escapeOffsets, sv.origPos[pos])
		}
	}
	if len(escapeOffsets) == 0 {
		return raw
	}
	var b strings.Builder
	b.Grow(len(raw) + len(escapeOffsets)*3)
	prev := 0
	for _, off := range escapeOffsets {
		b.WriteString(raw[prev:off])
		b.WriteString("&lt;")
		prev = off + 1
	}
	b.WriteString(raw[prev:])
	return b.String()
}

// ContainsUnescapedReservedTag 经同一只读规范化影子视图检查文本中是否仍残留未转义的保留容器标签。
func ContainsUnescapedReservedTag(text string) bool {
	if strings.IndexByte(text, '<') < 0 {
		return false
	}
	sv := buildShadowView(text)
	for pos := 0; pos < len(sv.norm); pos++ {
		if sv.norm[pos] == '<' && sv.reservedTagMatchAt(pos) {
			return true
		}
	}
	return false
}

// SanitizePeerText 对跨会话来信与引用摘录执行幂等反注入清洗：
// 1) 剥除全部零宽与双向格式控制字符并归一化回车；
// 2) 复用 EscapeBoundaryText 转义 plume:* 及全部保留协议容器标签；
// 3) 大小写不敏感地全角化中和伪造合成边界头（[Peer letter / [Background delivery）；
// 4) 对首 token 为 /cmd 的前导斜杠命令包裹反引号，防止误触斜杠命令解析。
func SanitizePeerText(raw string) string {
	if raw == "" {
		return ""
	}
	cleaned := stripIgnorableAndCR(raw)
	cleaned = EscapeBoundaryText(cleaned)
	cleaned = neutralizeSyntheticBracketHeaders(cleaned)
	cleaned = wrapLeadingSlashCommand(cleaned)
	return cleaned
}

// SanitizePeerLabel 对跨会话发送方名称与会话标题执行单行反注入清洗：
// 剥除零宽/双向/控制符与换行、移除引号与尖括号、中和伪造边界头、折叠空白并截断至 MaxPeerLabelRunes（64）字符。
func SanitizePeerLabel(raw string) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if isShadowIgnorableRune(r) {
			continue
		}
		if unicode.IsControl(r) {
			b.WriteByte(' ')
			continue
		}
		switch r {
		case '<', '>', '"', '\'':
			continue
		default:
			b.WriteRune(r)
		}
	}
	cleaned := neutralizeSyntheticBracketHeaders(b.String())
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	runes := []rune(cleaned)
	if len(runes) > MaxPeerLabelRunes {
		return string(runes[:MaxPeerLabelRunes])
	}
	return cleaned
}

func stripIgnorableAndCR(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); {
		if raw[i] == '\r' {
			if i+1 < len(raw) && raw[i+1] == '\n' {
				i++
				continue
			}
			b.WriteByte('\n')
			i++
			continue
		}
		if raw[i] < utf8.RuneSelf {
			b.WriteByte(raw[i])
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(raw[i:])
		if !isShadowIgnorableRune(r) {
			b.WriteString(raw[i : i+size])
		}
		i += size
	}
	return b.String()
}

func neutralizeSyntheticBracketHeaders(s string) string {
	if strings.IndexByte(s, '[') < 0 {
		return s
	}
	lower := strings.ToLower(s)
	var b strings.Builder
	prev := 0
	for i := 0; i < len(s); i++ {
		if s[i] != '[' {
			continue
		}
		matched := false
		for _, hdr := range syntheticBracketHeadersLower {
			if strings.HasPrefix(lower[i:], hdr) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		if b.Len() == 0 {
			b.Grow(len(s) + 8)
		}
		b.WriteString(s[prev:i])
		b.WriteRune('［')
		prev = i + 1
	}
	if prev == 0 {
		return s
	}
	b.WriteString(s[prev:])
	return b.String()
}

func wrapLeadingSlashCommand(s string) string {
	start := 0
	for start < len(s) {
		r, size := utf8.DecodeRuneInString(s[start:])
		if !unicode.IsSpace(r) {
			break
		}
		start += size
	}
	if start >= len(s) || s[start] != '/' {
		return s
	}
	end := start + 1
	for end < len(s) {
		r, size := utf8.DecodeRuneInString(s[end:])
		if unicode.IsSpace(r) {
			break
		}
		end += size
	}
	if end <= start+1 {
		return s
	}
	second := s[start+1]
	isCmdStart := (second >= 'a' && second <= 'z') ||
		(second >= 'A' && second <= 'Z') ||
		(second >= '0' && second <= '9') ||
		second == '_' || second == '-'
	if !isCmdStart {
		return s
	}
	return s[:start] + "`" + s[start:end] + "`" + s[end:]
}
