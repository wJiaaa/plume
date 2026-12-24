// boundary_encode.go 复用 resources 层的全仓单一事实源边界编码器，
// 在最终面向模型的提示词渲染边界对非内核文本执行保留容器标签最小转义与检测。
package prompt

import "plume/internal/core/workspace/resources"

// EscapeBoundaryText 在最终发往模型的文本渲染边界最小转义非内核正文中的保留标签（含大小写与零宽混淆变体），
// 普通代码、正常 XML/HTML 与非标签处的零宽字符均原样保真返回。
func EscapeBoundaryText(raw string) string {
	return resources.EscapeBoundaryText(raw)
}

// ContainsUnescapedReservedTag 经同一只读规范化影子视图检查文本中是否仍残留未转义的保留容器标签。
func ContainsUnescapedReservedTag(text string) bool {
	return resources.ContainsUnescapedReservedTag(text)
}
