// naming.go 实现 MCP 工具名称确定性清洗截短防碰撞算法（mcp__<srv>__<tool>）与 JSON Schema 规范化。
package content

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
)

const maxToolNameLen = 64

var unsafeNameCharsRe = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// Sanitize 将服务名或工具名中不满足 ^[a-zA-Z0-9_-]$ 的字符统一替换为下划线。
// 同时用于 mcp://<server>/ 资源路径段，确保与工具名前缀严格一致。
func Sanitize(value string) string {
	return unsafeNameCharsRe.ReplaceAllString(value, "_")
}

// QualifiedToolName 生成满足各主流模型函数名约束 ^[a-zA-Z0-9_-]{1,64}$ 的 MCP 工具名：
// 若 server 与 tool 均未被清洗改字、总长 ≤ 64 且不与 taken 碰撞，返回 mcp__<server>__<tool>；
// 否则按原名计算 sha256(server + "\x00" + tool) 前 8 位十六进制，截短至 55 字符后拼接 _<hash8>。
func QualifiedToolName(server, tool string, taken map[string]bool) string {
	cleanServer := Sanitize(server)
	cleanTool := Sanitize(tool)
	plain := "mcp__" + cleanServer + "__" + cleanTool
	if cleanServer == server && cleanTool == tool && len(plain) <= maxToolNameLen && !taken[plain] {
		return plain
	}
	sum := sha256.Sum256([]byte(server + "\x00" + tool))
	hash := hex.EncodeToString(sum[:])[:8]
	maxPrefix := maxToolNameLen - len(hash) - 1
	prefix := plain
	if len(prefix) > maxPrefix {
		prefix = prefix[:maxPrefix]
	}
	return prefix + "_" + hash
}

var (
	subschemaKeys    = []string{"items", "prefixItems", "additionalProperties", "anyOf", "oneOf", "allOf", "not"}
	subschemaMapKeys = []string{"properties", "patternProperties", "$defs", "definitions"}
)

// NormalizeInputSchema 规范化服务端声明的工具入参 JSON Schema：
// 1. 非 object 根结构回落为接受任意属性的对象 Schema；
// 2. 递归为所有缺失 items 的 array 节点补齐 items: {}，防止部分模型网关拒收整次请求。
func NormalizeInputSchema(schema any) map[string]any {
	m, ok := schema.(map[string]any)
	if !ok || m == nil {
		return defaultObjectSchema()
	}
	if typ, _ := m["type"].(string); typ != "object" {
		return defaultObjectSchema()
	}
	normalized := fillArrayItems(m, 0)
	if out, ok := normalized.(map[string]any); ok {
		return out
	}
	return defaultObjectSchema()
}

func defaultObjectSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"properties":           map[string]any{},
		"additionalProperties": true,
	}
}

func fillArrayItems(node any, depth int) any {
	if depth > 32 {
		return node
	}
	switch cur := node.(type) {
	case []any:
		out := make([]any, len(cur))
		for i, child := range cur {
			out[i] = fillArrayItems(child, depth+1)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(cur)+1)
		for k, v := range cur {
			out[k] = v
		}
		for _, key := range subschemaKeys {
			if child, exists := out[key]; exists {
				out[key] = fillArrayItems(child, depth+1)
			}
		}
		for _, key := range subschemaMapKeys {
			if childMap, ok := out[key].(map[string]any); ok {
				nextMap := make(map[string]any, len(childMap))
				for ck, cv := range childMap {
					nextMap[ck] = fillArrayItems(cv, depth+1)
				}
				out[key] = nextMap
			}
		}
		if isArraySchemaType(out["type"]) {
			if _, hasItems := out["items"]; !hasItems {
				out["items"] = map[string]any{}
			}
		}
		return out
	default:
		return node
	}
}

func isArraySchemaType(raw any) bool {
	if s, ok := raw.(string); ok {
		return s == "array"
	}
	if arr, ok := raw.([]any); ok {
		for _, item := range arr {
			if s, ok := item.(string); ok && s == "array" {
				return true
			}
		}
	}
	return false
}
