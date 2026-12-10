// bridge.go 嵌入交互网页沙箱垫片 bridge.js，并以 ASCII 大小写无关扫描将初始 plume.state 安全注入 HTML 头部，
// 完整转义 </、<!--、U+2028 与 U+2029，杜绝脚本闭合逃逸与 Unicode 大小写字节偏移漂移。
package preview

import (
	_ "embed"
	"encoding/json"
	"strings"

	"plume/internal/app/state/kit"
)

//go:embed bridge.js
var previewBridgeJS string

// InjectBridgeScript 将初始 plume.state 与 window.plume 沙箱垫片注入 HTML 文档开头。
func InjectBridgeScript(rawHTML string, initialState json.RawMessage) string {
	stateLiteral := encodeSafeInlineJSON(initialState)
	inject := "<script>window.__PLUME_INITIAL_STATE__=" + stateLiteral + ";\n" + previewBridgeJS + "\n</script>"

	if pos, ok := kit.FindTagEndFoldASCII(rawHTML, "<head"); ok {
		return rawHTML[:pos] + inject + rawHTML[pos:]
	}
	if pos, ok := kit.FindTagEndFoldASCII(rawHTML, "<html"); ok {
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

func extractPartialStringField(raw, field string) string {
	return kit.ExtractPartialJSONString(raw, field)
}
