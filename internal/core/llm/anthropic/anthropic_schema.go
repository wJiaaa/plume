// anthropic_schema.go 负责 Anthropic 工具 Schema 白名单规整（未知约束降级进 description）与跨轮唯一合规 tool_use.id 清洗。
package anthropic

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"plume/internal/core/llm"
)

var (
	reAnthropicSafeToolID   = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	reAnthropicUnsafeIDChar = regexp.MustCompile(`[^a-zA-Z0-9_-]`)
)

type safeToolIDMap struct {
	byTurn map[int]map[string]string
	latest map[string]string
}

// buildSafeAnthropicToolIDs 按消息出现顺序先到先得为每轮 tool_use.id 分配满足 ^[a-zA-Z0-9_-]+$ 且全局唯一的替身，
// 防止跨协议切换历史（含冒号或每轮复用 call_0）触发 Anthropic 永久 400，且往后追加绝不改写历史前缀 ID。
func buildSafeAnthropicToolIDs(messages []llm.Message) safeToolIDMap {
	res := safeToolIDMap{
		byTurn: map[int]map[string]string{},
		latest: map[string]string{},
	}
	taken := map[string]bool{}
	for idx, msg := range messages {
		if msg.Role != llm.RoleAssistant {
			continue
		}
		turn := map[string]string{}
		seen := map[string]bool{}
		for _, part := range msg.Content {
			if part.Type != "tool_use" || part.ID == "" || seen[part.ID] {
				continue
			}
			seen[part.ID] = true
			base := part.ID
			if !reAnthropicSafeToolID.MatchString(base) {
				base = reAnthropicUnsafeIDChar.ReplaceAllString(base, "_")
				if base == "" {
					base = "tool"
				}
			}
			safe := base
			for n := 2; taken[safe]; n++ {
				safe = fmt.Sprintf("%s_%d", base, n)
			}
			taken[safe] = true
			res.latest[part.ID] = safe
			turn[part.ID] = safe
		}
		if len(turn) > 0 {
			res.byTurn[idx] = turn
		}
	}
	return res
}

func (m safeToolIDMap) resolve(turn map[string]string, origID string) string {
	if turn != nil {
		if mapped, ok := turn[origID]; ok {
			return mapped
		}
	}
	if mapped, ok := m.latest[origID]; ok {
		return mapped
	}
	if reAnthropicSafeToolID.MatchString(origID) {
		return origID
	}
	cleaned := reAnthropicUnsafeIDChar.ReplaceAllString(origID, "_")
	if cleaned == "" {
		return "tool"
	}
	return cleaned
}

var (
	schemaKeepCommon = map[string]bool{
		"$ref": true, "$defs": true, "$schema": true, "definitions": true,
		"type": true, "anyOf": true, "allOf": true, "enum": true,
		"const": true, "description": true, "title": true, "default": true, "nullable": true,
	}
	schemaKeepObject = map[string]bool{
		"properties": true, "required": true, "additionalProperties": true,
	}
	schemaKeepArray = map[string]bool{
		"items": true, "prefixItems": true, "minItems": true,
	}
	schemaKeepString = map[string]bool{
		"format": true,
	}
	schemaSupportedFormats = map[string]bool{
		"date-time": true, "time": true, "date": true, "duration": true,
		"email": true, "hostname": true, "uri": true, "ipv4": true, "ipv6": true, "uuid": true,
	}
)

// normalizeAnthropicToolSchema 先提升本地 $ref 至 $defs，再按 Anthropic 支持的关键字白名单规整 Schema，
// 并将不被原生校验支持的关键字（如 oneOf、pattern、minItems>1、非常规 format）以结构化说明降级写入 description。
func normalizeAnthropicToolSchema(schema map[string]any) map[string]any {
	if schema == nil {
		return nil
	}
	canon := llm.HoistLocalRefs(llm.CanonicalizeSchema(schema))
	out, _ := normalizeAnthropicSchemaNode(canon).(map[string]any)
	return out
}

func effectiveSchemaType(node map[string]any) string {
	switch declared := node["type"].(type) {
	case string:
		return declared
	case []string:
		return classifyUnionSchemaTypes(declared)
	case []any:
		types := make([]string, 0, len(declared))
		for _, item := range declared {
			if s, ok := item.(string); ok {
				types = append(types, s)
			}
		}
		return classifyUnionSchemaTypes(types)
	}
	if _, ok := node["properties"].(map[string]any); ok {
		return "object"
	}
	if _, hasItems := node["items"]; hasItems {
		return "array"
	}
	if _, hasPrefix := node["prefixItems"].([]any); hasPrefix {
		return "array"
	}
	return ""
}

func classifyUnionSchemaTypes(types []string) string {
	hasArr, hasObj, hasStr := false, false, false
	for _, s := range types {
		switch s {
		case "array":
			hasArr = true
		case "object":
			hasObj = true
		case "string":
			hasStr = true
		}
	}
	if hasArr && !hasObj {
		return "array"
	}
	if hasObj && !hasArr {
		return "object"
	}
	if hasStr {
		return "string"
	}
	return ""
}

func isAllowedMinItems(v any) bool {
	switch n := v.(type) {
	case int:
		return n == 0 || n == 1
	case int64:
		return n == 0 || n == 1
	case float64:
		return n == 0 || n == 1
	default:
		return false
	}
}

type spilledSchemaProp struct {
	key string
	val any
}

func spillSchemaToDescription(node map[string]any, spill []spilledSchemaProp) {
	if len(spill) == 0 {
		return
	}
	sort.Slice(spill, func(i, j int) bool { return spill[i].key < spill[j].key })
	parts := make([]string, 0, len(spill))
	for _, item := range spill {
		if item.val == nil {
			continue
		}
		raw, err := json.Marshal(item.val)
		if err != nil {
			continue
		}
		parts = append(parts, item.key+": "+string(raw))
	}
	if len(parts) == 0 {
		return
	}
	formatted := "{" + strings.Join(parts, ", ") + "}"
	existing, _ := node["description"].(string)
	if existing != "" {
		node["description"] = existing + "\n\n" + formatted
	} else {
		node["description"] = formatted
	}
}

func normalizeAnthropicSchemaNode(v any) any {
	node, ok := v.(map[string]any)
	if !ok {
		return v
	}
	typ := effectiveSchemaType(node)
	var perType map[string]bool
	switch typ {
	case "object":
		perType = schemaKeepObject
	case "array":
		perType = schemaKeepArray
	case "string":
		perType = schemaKeepString
	}

	result := make(map[string]any, len(node))
	var spill []spilledSchemaProp
	for k, val := range node {
		if schemaKeepCommon[k] || (perType != nil && perType[k]) {
			result[k] = val
		} else {
			spill = append(spill, spilledSchemaProp{key: k, val: val})
		}
	}

	if typ == "string" {
		if format, ok := result["format"].(string); ok && !schemaSupportedFormats[format] {
			spill = append(spill, spilledSchemaProp{key: "format", val: format})
			delete(result, "format")
		}
	}
	if typ == "array" {
		if minItems, exists := result["minItems"]; exists && !isAllowedMinItems(minItems) {
			spill = append(spill, spilledSchemaProp{key: "minItems", val: minItems})
			delete(result, "minItems")
		}
	}

	if props, ok := result["properties"].(map[string]any); ok {
		next := make(map[string]any, len(props))
		for name, child := range props {
			next[name] = normalizeAnthropicSchemaNode(child)
		}
		result["properties"] = next
	}
	if addProps, ok := result["additionalProperties"].(map[string]any); ok {
		result["additionalProperties"] = normalizeAnthropicSchemaNode(addProps)
	}
	switch items := result["items"].(type) {
	case []any:
		next := make([]any, len(items))
		for i, it := range items {
			next[i] = normalizeAnthropicSchemaNode(it)
		}
		result["items"] = next
	case map[string]any:
		result["items"] = normalizeAnthropicSchemaNode(items)
	}
	if prefix, ok := result["prefixItems"].([]any); ok {
		next := make([]any, len(prefix))
		for i, it := range prefix {
			next[i] = normalizeAnthropicSchemaNode(it)
		}
		result["prefixItems"] = next
	}
	for _, comb := range []string{"anyOf", "allOf"} {
		if variants, ok := result[comb].([]any); ok {
			next := make([]any, len(variants))
			for i, variant := range variants {
				next[i] = normalizeAnthropicSchemaNode(variant)
			}
			result[comb] = next
		}
	}
	for _, defKey := range []string{"$defs", "definitions"} {
		if defs, ok := result[defKey].(map[string]any); ok {
			next := make(map[string]any, len(defs))
			for name, child := range defs {
				next[name] = normalizeAnthropicSchemaNode(child)
			}
			result[defKey] = next
		}
	}

	spillSchemaToDescription(result, spill)
	return result
}
