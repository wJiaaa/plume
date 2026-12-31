// boundary.go 提供全仓单一事实源的保留容器标签渲染边界安全编码器（EscapeBoundaryText / ContainsUnescapedReservedTag）。
// 原始存储数据绝不做全局零宽字符剥离；仅在最终面向模型渲染的文本边界通过只读规范化影子视图检测
// plume:* 与全部宿主保留容器标签（抗大小写与零宽/双向控制字符混淆），并仅最小转义命中标签的 '<'。
package resources

import (
	"strings"
	"unicode/utf8"
)

// reservedContainerTags 收录全仓所有宿主保留的容器/协议标签名（小写规范形式）。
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
	"resource":                  {},
	"skill":                     {},
	"available_skills":          {},
	"native-ui-diagnostics":     {},
	"system-reminder":           {},
	"steering":                  {},
}

// IsShadowIgnorableRune 识别在规范化影子视图中需要折叠的零宽与双向格式混淆字符。
// 该函数仅用于只读检测视图与跨会话来信剥离，原始存储文本绝不做全局删除。
func IsShadowIgnorableRune(r rune) bool {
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

type boundaryShadowView struct {
	norm    []byte
	origPos []int
}

func buildBoundaryShadowView(raw string) boundaryShadowView {
	sv := boundaryShadowView{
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
		if IsShadowIgnorableRune(r) {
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

func isBoundaryTagNameChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
}

func isBoundaryTagDelimiter(b byte) bool {
	switch b {
	case '>', '/', ' ', '\t', '\n', '\r':
		return true
	default:
		return false
	}
}

// reservedTagMatchAt 检查影子视图 pos 处的 '<' 是否引出闭合或伪造的保留容器标签。
func (sv boundaryShadowView) reservedTagMatchAt(pos int) bool {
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
		for nameEnd < n && isBoundaryTagNameChar(sv.norm[nameEnd]) {
			nameEnd++
		}
		if nameEnd > nameStart && (nameEnd == n || isBoundaryTagDelimiter(sv.norm[nameEnd])) {
			return true
		}
		return false
	}

	// 2. 既有保留容器与协议标签精确匹配。
	nameStart := i
	nameEnd := nameStart
	for nameEnd < n && isBoundaryTagNameChar(sv.norm[nameEnd]) {
		nameEnd++
	}
	if nameEnd == nameStart {
		return false
	}
	if nameEnd < n && !isBoundaryTagDelimiter(sv.norm[nameEnd]) {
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
	sv := buildBoundaryShadowView(raw)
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
	sv := buildBoundaryShadowView(text)
	for pos := 0; pos < len(sv.norm); pos++ {
		if sv.norm[pos] == '<' && sv.reservedTagMatchAt(pos) {
			return true
		}
	}
	return false
}
