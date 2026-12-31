// format.go 实现 <resource> 来源边界安全包装、XML 属性转义与通用按行切分辅助。
package resources

import (
	"fmt"
	"strings"
)

// WrapOriginResource 将带外部来源标记的资源正文安全包入 <resource url="..." origin="..."> 容器，
// 属性执行 XML 转义，正文经 EscapeBoundaryText 中和伪造闭合标签与保留协议标签。
func WrapOriginResource(url, origin, body string) string {
	return fmt.Sprintf(
		"<resource url=\"%s\" origin=\"%s\">\n%s\n</resource>",
		escapeXMLAttr(url),
		escapeXMLAttr(origin),
		EscapeBoundaryText(body),
	)
}

func escapeXMLAttr(s string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"\r", "&#13;",
		"\n", "&#10;",
	)
	return replacer.Replace(s)
}

func splitLines(content string) []string {
	if content == "" {
		return nil
	}
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	normalized = strings.TrimSuffix(normalized, "\n")
	if normalized == "" {
		return []string{""}
	}
	return strings.Split(normalized, "\n")
}
