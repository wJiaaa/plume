// bridge.go 嵌入交互网页沙箱垫片 bridge.js，并以 ASCII 大小写无关扫描将初始 plume.state 安全注入 HTML 头部，
// 完整转义 </、<!--、U+2028 与 U+2029，杜绝脚本闭合逃逸与 Unicode 大小写字节偏移漂移。
package preview

import (
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed bridge.js
var previewBridgeJS string

// InjectBridgeScript 将初始 plume.state 与 window.plume 沙箱垫片注入 HTML 文档开头。
func InjectBridgeScript(rawHTML string, initialState json.RawMessage) string {
	stateLiteral := encodeSafeInlineJSON(initialState)
	inject := "<script>window.__PLUME_INITIAL_STATE__=" + stateLiteral + ";\n" + previewBridgeJS + "\n</script>"

	if pos, ok := findTagEndFoldASCII(rawHTML, "<head"); ok {
		return rawHTML[:pos] + inject + rawHTML[pos:]
	}
	if pos, ok := findTagEndFoldASCII(rawHTML, "<html"); ok {
		return rawHTML[:pos] + "<head>" + inject + "</head>" + rawHTML[pos:]
	}
	return "<!doctype html><html><head>" + inject + "</head><body>" + rawHTML + "</body></html>"
}

func encodeSafeInlineJSON(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || !json.Valid([]byte(trimmed)) {
		return "{}"
	}
	replacer := strings.NewReplacer(
		"</", `<\/`,
		"<!--", `<\!--`,
		"\u2028", `\u2028`,
		"\u2029", `\u2029`,
	)
	return replacer.Replace(trimmed)
}

// findTagEndFoldASCII 按纯 ASCII 大小写无关扫描查找指定标签（如 "<head" 或 "<html"）的闭合 '>' 之后字节位置，
// 避免 strings.ToLower 对 Unicode 字符（如 'İ'）改变字节长度导致的切片错位。
func findTagEndFoldASCII(s, lowerTag string) (int, bool) {
	n := len(s)
	m := len(lowerTag)
	if m == 0 || n < m {
		return 0, false
	}
	for i := 0; i <= n-m; i++ {
		if !matchPrefixFoldASCII(s[i:], lowerTag) {
			continue
		}
		after := i + m
		if after < n {
			next := s[after]
			if next != '>' && next != ' ' && next != '\t' && next != '\r' && next != '\n' && next != '/' {
				continue
			}
		}
		if closeIdx := strings.IndexByte(s[after:], '>'); closeIdx >= 0 {
			return after + closeIdx + 1, true
		}
		return 0, false
	}
	return 0, false
}

func matchPrefixFoldASCII(s, lowerPrefix string) bool {
	if len(s) < len(lowerPrefix) {
		return false
	}
	for i := 0; i < len(lowerPrefix); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lowerPrefix[i] {
			return false
		}
	}
	return true
}

func extractPartialStringField(raw, field string) string {
	needle := `"` + field + `"`
	idx := strings.Index(raw, needle)
	if idx < 0 {
		return ""
	}
	rest := raw[idx+len(needle):]
	colon := strings.IndexByte(rest, ':')
	if colon < 0 {
		return ""
	}
	rest = strings.TrimSpace(rest[colon+1:])
	if len(rest) == 0 || rest[0] != '"' {
		return ""
	}
	rest = rest[1:]
	var b strings.Builder
	escaped := false
	for i := 0; i < len(rest); i++ {
		ch := rest[i]
		if escaped {
			switch ch {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(ch)
			}
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' {
			break
		}
		b.WriteByte(ch)
	}
	return b.String()
}
