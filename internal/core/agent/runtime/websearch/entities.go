// entities.go 实现一遍完成的 HTML/XML 字符实体与数字字符引用解码（防二次解码漏洞）。
package websearch

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var entityPattern = regexp.MustCompile(`(?i)&(#x?[0-9a-f]+|[a-z]+);`)

var namedEntities = map[string]string{
	"amp":    "&",
	"lt":     "<",
	"gt":     ">",
	"quot":   `"`,
	"apos":   "'",
	"nbsp":   " ",
	"ndash":  "–",
	"mdash":  "—",
	"hellip": "…",
	"laquo":  "«",
	"raquo":  "»",
	"ldquo":  "“",
	"rdquo":  "”",
	"lsquo":  "‘",
	"rsquo":  "’",
	"middot": "·",
}

// DecodeEntities 单遍解码常见 HTML/XML 具名实体及十进制/十六进制数字字符引用。
// 单遍扫描可保证字面量的 "&amp;lt;" 解码为 "&lt;" 而非 "<"。
func DecodeEntities(text string) string {
	if !strings.ContainsRune(text, '&') {
		return text
	}
	return entityPattern.ReplaceAllStringFunc(text, func(whole string) string {
		code := whole[1 : len(whole)-1]
		if len(code) == 0 {
			return whole
		}
		if code[0] == '#' {
			var (
				val uint64
				err error
			)
			if len(code) >= 2 && (code[1] == 'x' || code[1] == 'X') {
				val, err = strconv.ParseUint(code[2:], 16, 32)
			} else {
				val, err = strconv.ParseUint(code[1:], 10, 32)
			}
			if err != nil || val == 0 || val > utf8.MaxRune {
				return whole
			}
			r := rune(val)
			if !utf8.ValidRune(r) {
				return whole
			}
			return string(r)
		}
		if decoded, ok := namedEntities[strings.ToLower(code)]; ok {
			return decoded
		}
		return whole
	})
}
