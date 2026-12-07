// schema.go 提供零外部依赖的 yield JSON Schema 子集校验、HANDOFF_SCHEMA、agent:// 点路径查询与结构化发现提取。
package subagents

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// HandoffSchemaJSON 是检查点进入讨交接（ActionSalvage）阶段时内置的阶段性交接结构化 Schema。
var HandoffSchemaJSON = json.RawMessage(`{
  "type": "object",
  "required": ["summary", "status"],
  "properties": {
    "summary": {"type": "string", "minLength": 1},
    "status": {"type": "string", "enum": ["completed", "partial", "blocked"]},
    "completed": {"type": "array", "items": {"type": "string"}},
    "remaining": {"type": "array", "items": {"type": "string"}},
    "blockers": {"type": "array", "items": {"type": "string"}},
    "findings": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["severity", "title"],
        "properties": {
          "severity": {"type": "string", "enum": ["critical", "high", "medium", "low", "info"]},
          "title": {"type": "string", "minLength": 1},
          "detail": {"type": "string"},
          "location": {"type": "string"}
        }
      }
    }
  }
}`)

// StructuredFinding 表示从子智能体结构化回报中提取的单条审阅/验证发现。
type StructuredFinding struct {
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Detail   string `json:"detail,omitempty"`
	Location string `json:"location,omitempty"`
}

// StructuredSummary 汇总供面板「结论优先 + 发现按严重度排序」展示的结构化视图。
type StructuredSummary struct {
	Conclusion string
	Status     string
	Completed  []string
	Remaining  []string
	Blockers   []string
	Findings   []StructuredFinding
}

// ValidateJSONSchema 按常用 JSON Schema 子集校验 payloadRaw，返回可读字段级错误列表（空切片表示通过）。
func ValidateJSONSchema(schemaRaw, payloadRaw json.RawMessage) []string {
	trimmedPayload := strings.TrimSpace(string(payloadRaw))
	if trimmedPayload == "" {
		return []string{"$: yield payload is empty"}
	}
	var payload any
	dec := json.NewDecoder(bytes.NewReader(payloadRaw))
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil {
		return []string{fmt.Sprintf("$: invalid JSON payload: %v", err)}
	}
	if payload == nil {
		return []string{"$: yield payload cannot be null"}
	}
	if obj, ok := payload.(map[string]any); ok && len(obj) == 0 {
		return []string{"$: yield payload object cannot be empty"}
	}

	if len(strings.TrimSpace(string(schemaRaw))) == 0 {
		return nil
	}
	var schema map[string]any
	if err := json.Unmarshal(schemaRaw, &schema); err != nil {
		return []string{fmt.Sprintf("schema: invalid JSON Schema: %v", err)}
	}
	var errs []string
	validateNode("$", schema, payload, &errs)
	return errs
}

func validateNode(path string, schema map[string]any, val any, errs *[]string) {
	if schema == nil {
		return
	}
	if wantType, ok := schema["type"].(string); ok && wantType != "" {
		if !matchesJSONType(wantType, val) {
			*errs = append(*errs, fmt.Sprintf("%s: expected type %s", path, wantType))
			return
		}
	}
	if rawEnum, ok := schema["enum"].([]any); ok && len(rawEnum) > 0 {
		if !matchesEnum(val, rawEnum) {
			*errs = append(*errs, fmt.Sprintf("%s: value %v is not in allowed enum %v", path, val, rawEnum))
		}
	}

	switch v := val.(type) {
	case string:
		if minLen, ok := asFloat(schema["minLength"]); ok && float64(len([]rune(strings.TrimSpace(v)))) < minLen {
			*errs = append(*errs, fmt.Sprintf("%s: string length must be >= %d", path, int(minLen)))
		}
		if maxLen, ok := asFloat(schema["maxLength"]); ok && float64(len([]rune(v))) > maxLen {
			*errs = append(*errs, fmt.Sprintf("%s: string length must be <= %d", path, int(maxLen)))
		}
	case json.Number:
		if num, err := v.Float64(); err == nil {
			validateNumberBounds(path, schema, num, errs)
		}
	case float64:
		validateNumberBounds(path, schema, v, errs)
	case []any:
		if minItems, ok := asFloat(schema["minItems"]); ok && float64(len(v)) < minItems {
			*errs = append(*errs, fmt.Sprintf("%s: array must have at least %d item(s)", path, int(minItems)))
		}
		if itemSchema, ok := schema["items"].(map[string]any); ok {
			for i, item := range v {
				validateNode(fmt.Sprintf("%s[%d]", path, i), itemSchema, item, errs)
			}
		}
	case map[string]any:
		if reqs, ok := schema["required"].([]any); ok {
			for _, r := range reqs {
				field, _ := r.(string)
				if field == "" {
					continue
				}
				if _, exists := v[field]; !exists {
					*errs = append(*errs, fmt.Sprintf("%s.%s: required property missing", path, field))
				}
			}
		}
		props, _ := schema["properties"].(map[string]any)
		for key, propVal := range v {
			if props != nil {
				if sub, ok := props[key].(map[string]any); ok {
					validateNode(path+"."+key, sub, propVal, errs)
					continue
				}
			}
			if addProp, ok := schema["additionalProperties"].(bool); ok && !addProp {
				*errs = append(*errs, fmt.Sprintf("%s.%s: unexpected property", path, key))
			}
		}
	}
}

func validateNumberBounds(path string, schema map[string]any, num float64, errs *[]string) {
	if minV, ok := asFloat(schema["minimum"]); ok && num < minV {
		*errs = append(*errs, fmt.Sprintf("%s: value %v must be >= %v", path, num, minV))
	}
	if maxV, ok := asFloat(schema["maximum"]); ok && num > maxV {
		*errs = append(*errs, fmt.Sprintf("%s: value %v must be <= %v", path, num, maxV))
	}
}

func matchesJSONType(want string, val any) bool {
	switch want {
	case "null":
		return val == nil
	case "boolean":
		_, ok := val.(bool)
		return ok
	case "string":
		_, ok := val.(string)
		return ok
	case "object":
		_, ok := val.(map[string]any)
		return ok
	case "array":
		_, ok := val.([]any)
		return ok
	case "number":
		switch val.(type) {
		case float64, json.Number:
			return true
		default:
			return false
		}
	case "integer":
		switch n := val.(type) {
		case json.Number:
			if _, err := n.Int64(); err == nil {
				return true
			}
			f, err := n.Float64()
			return err == nil && math.Trunc(f) == f
		case float64:
			return math.Trunc(n) == n
		default:
			return false
		}
	default:
		return true
	}
}

func matchesEnum(val any, allowed []any) bool {
	vb, err := json.Marshal(val)
	if err != nil {
		return false
	}
	for _, a := range allowed {
		ab, err := json.Marshal(a)
		if err == nil && bytes.Equal(vb, ab) {
			return true
		}
	}
	return false
}

func asFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

// LookupDotPath 按点路径（支持 a.b.c、findings.0.title 与 findings[0].title）在 JSON 中提取字段值。
func LookupDotPath(raw json.RawMessage, dotPath string) (json.RawMessage, bool, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, false, nil
	}
	var root any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return nil, false, err
	}
	tokens := splitDotPath(dotPath)
	cur := root
	for _, tok := range tokens {
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[tok]
			if !ok {
				return nil, false, nil
			}
			cur = next
		case []any:
			idx, err := strconv.Atoi(tok)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, false, nil
			}
			cur = node[idx]
		default:
			return nil, false, nil
		}
	}
	encoded, err := json.MarshalIndent(cur, "", "  ")
	if err != nil {
		return nil, false, err
	}
	return encoded, true, nil
}

func splitDotPath(path string) []string {
	normalized := strings.ReplaceAll(strings.TrimSpace(path), "/", ".")
	normalized = strings.ReplaceAll(normalized, "[", ".")
	normalized = strings.ReplaceAll(normalized, "]", "")
	parts := strings.Split(normalized, ".")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// SeverityRank 返回发现严重度的降序权重（critical 最前，info 最后）。
func SeverityRank(sev string) int {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case "critical", "blocker", "p0":
		return 0
	case "high", "major", "error", "p1":
		return 1
	case "medium", "moderate", "warning", "warn", "p2":
		return 2
	case "low", "minor", "p3":
		return 3
	default:
		return 4
	}
}

// ExtractStructuredSummary 从结构化 JSON 回报中提取结论优先摘要与按严重度排序的发现列表。
func ExtractStructuredSummary(raw json.RawMessage) (StructuredSummary, bool) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return StructuredSummary{}, false
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || len(obj) == 0 {
		return StructuredSummary{}, false
	}
	var out StructuredSummary
	for _, key := range []string{"conclusion", "verdict", "summary", "answer", "result"} {
		if s, ok := obj[key].(string); ok && strings.TrimSpace(s) != "" {
			out.Conclusion = strings.TrimSpace(s)
			break
		}
	}
	if s, ok := obj["status"].(string); ok {
		out.Status = strings.TrimSpace(s)
	}
	out.Completed = extractStringSlice(obj["completed"])
	out.Remaining = extractStringSlice(obj["remaining"])
	out.Blockers = extractStringSlice(obj["blockers"])

	for _, key := range []string{"findings", "issues", "risks"} {
		arr, ok := obj[key].([]any)
		if !ok {
			continue
		}
		for _, item := range arr {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			f := StructuredFinding{
				Severity: strings.ToLower(strings.TrimSpace(stringField(m, "severity", "level", "priority"))),
				Title:    strings.TrimSpace(stringField(m, "title", "summary", "message")),
				Detail:   strings.TrimSpace(stringField(m, "detail", "description", "reason", "fix")),
				Location: strings.TrimSpace(stringField(m, "location", "file", "path")),
			}
			if f.Severity == "" {
				f.Severity = "info"
			}
			if f.Title != "" || f.Detail != "" {
				out.Findings = append(out.Findings, f)
			}
		}
	}
	slices.SortStableFunc(out.Findings, func(a, b StructuredFinding) int {
		return SeverityRank(a.Severity) - SeverityRank(b.Severity)
	})
	hasAny := out.Conclusion != "" || out.Status != "" || len(out.Findings) > 0 ||
		len(out.Completed) > 0 || len(out.Remaining) > 0 || len(out.Blockers) > 0
	return out, hasAny
}

func extractStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

func stringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// ReportMatchesProse 判断子智能体最后一条助手回复正文是否已被最终回报卡片完整涵盖（对齐 Electron reportProse includes 去重）。
func ReportMatchesProse(t TaskRecord, replyText string) bool {
	if t.State.IsActive() {
		return false
	}
	norm := func(s string) string { return strings.Join(strings.Fields(strings.TrimSpace(s)), " ") }
	rep := norm(replyText)
	if rep == "" {
		return false
	}
	if res := norm(t.ResultText); res != "" && (rep == res || strings.Contains(res, rep)) {
		return true
	}
	if sr, ok := ParseStructuredReport(t.Yielded); ok && sr.Summary != "" {
		sum := norm(sr.Summary)
		if rep == sum || strings.Contains(sum, rep) {
			return true
		}
	}
	return false
}
