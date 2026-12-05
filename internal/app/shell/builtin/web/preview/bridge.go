// bridge.go 嵌入交互网页沙箱垫片 bridge.js，并把初始 plume.state 安全注入快照 HTML 头部。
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
	stateLiteral := "{}"
	if trimmed := strings.TrimSpace(string(initialState)); trimmed != "" && json.Valid([]byte(trimmed)) {
		// 转义 </script> 序列，防止初始状态 JSON 破坏脚本标签闭合。
		stateLiteral = strings.ReplaceAll(trimmed, "</", `<\/`)
	}
	inject := "<script>window.__PLUME_INITIAL_STATE__=" + stateLiteral + ";\n" + previewBridgeJS + "\n</script>"
	lower := strings.ToLower(rawHTML)
	if idx := strings.Index(lower, "<head>"); idx >= 0 {
		pos := idx + len("<head>")
		return rawHTML[:pos] + inject + rawHTML[pos:]
	}
	if idx := strings.Index(lower, "<html"); idx >= 0 {
		if closeIdx := strings.IndexByte(rawHTML[idx:], '>'); closeIdx >= 0 {
			pos := idx + closeIdx + 1
			return rawHTML[:pos] + "<head>" + inject + "</head>" + rawHTML[pos:]
		}
	}
	return "<!doctype html><html><head>" + inject + "</head><body>" + rawHTML + "</body></html>"
}
