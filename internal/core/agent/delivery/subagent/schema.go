// schema.go 实现子智能体结构化 yield 的 JSON Schema 子集校验、3 次重试裁决（permissive/strict）
// 及 agent://<taskId>/<field.path> 点路径字段提取。
package subagent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	// DefaultCheckpointTurns 是子智能体单个检查点分段的默认步数上限。
	DefaultCheckpointTurns = 60
	// HardCheckpointTurnsCap 是角色可配置检查点步数的硬上限。
	HardCheckpointTurnsCap = 200
	// SalvageSteps 是检查点进入讨交接（Salvage）阶段时保留的最后步数。
	SalvageSteps = 2
	// YieldMaxRetries 是结构化 yield 校验失败允许的最大重试次数。
	YieldMaxRetries = 3
	// StalledContinuations 是待办清单无进展时允许宽限继续的最大连续段数。
	StalledContinuations = 1
	// MaxContinuations 是单个子智能体最多允许自动续段的次数。
	MaxContinuations = 10
	// AwaitPollNudgeSteps 是存在活跃子智能体时每隔多少步注入防轮询提醒。
	AwaitPollNudgeSteps = 4
)

// HandoffSchemaJSON 是检查点进入 Salvage 讨交接阶段时内置的阶段交接 Schema。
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

// ClampTurnSteps 将角色检查点步数钳制到 [1, HardCheckpointTurnsCap]，未设置时回落默认 60。
func ClampTurnSteps(n int) int {
	if n <= 0 {
		return DefaultCheckpointTurns
	}
	if n > HardCheckpointTurnsCap {
		return HardCheckpointTurnsCap
	}
	return n
}

// YieldVerdict 描述单次 yield 校验的裁决结果（接受、附告警接受、重试或严格拒收）。
type YieldVerdict struct {
	Accepted  bool
	Warnings  []string
	Errors    []string
	RetryNum  int
	Exhausted bool
}

// EvaluateYield 按角色 Schema、收尾模式与当前重试次数评判 yield 载荷，返回裁决与下一重试计数。
func EvaluateYield(schemaRaw, payloadRaw json.RawMessage, mode YieldMode, retries int) (YieldVerdict, int) {
	errs := ValidateJSONSchema(schemaRaw, payloadRaw)
	if len(errs) == 0 {
		return YieldVerdict{Accepted: true}, retries
	}
	next := retries + 1
	if next < YieldMaxRetries {
		return YieldVerdict{Accepted: false, Errors: errs, RetryNum: next}, next
	}
	if mode == YieldStrict {
		return YieldVerdict{Accepted: false, Errors: errs, RetryNum: next, Exhausted: true}, next
	}
	return YieldVerdict{Accepted: true, Warnings: errs, RetryNum: next, Exhausted: true}, next
}

// ValidateJSONSchema 按常用 JSON Schema 子集校验 payloadRaw，返回可读字段级错误列表。
func ValidateJSONSchema(schemaRaw, payloadRaw json.RawMessage) []string {
	if len(bytes.TrimSpace(payloadRaw)) == 0 {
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
	if len(bytes.TrimSpace(schemaRaw)) == 0 {
		return nil
	}
	var schema map[string]any
	if err := json.Unmarshal(schemaRaw, &schema); err != nil {
		return []string{fmt.Sprintf("schema: invalid JSON Schema: %v", err)}
	}
	var errs []string
	validateSchemaNode("$", schema, payload, &errs)
	return errs
}

func validateSchemaNode(path string, schema map[string]any, val any, errs *[]string) {
	if schema == nil {
		return
	}
	if wantType, ok := schema["type"].(string); ok && wantType != "" {
		if !matchesJSONType(wantType, val) {
			*errs = append(*errs, fmt.Sprintf("%s: expected type %s", path, wantType))
			return
		}
	}
	if rawEnum, ok := schema["enum"].([]any); ok && len(rawEnum) > 0 && !matchesEnum(val, rawEnum) {
		*errs = append(*errs, fmt.Sprintf("%s: value %v is not in allowed enum %v", path, val, rawEnum))
	}
	switch v := val.(type) {
	case string:
		validateStringNode(path, schema, v, errs)
	case json.Number:
		if num, err := v.Float64(); err == nil {
			validateNumberBounds(path, schema, num, errs)
		}
	case float64:
		validateNumberBounds(path, schema, v, errs)
	case []any:
		validateArrayNode(path, schema, v, errs)
	case map[string]any:
		validateObjectNode(path, schema, v, errs)
	}
}

func validateStringNode(path string, schema map[string]any, v string, errs *[]string) {
	if minLen, ok := asFloat(schema["minLength"]); ok && float64(len([]rune(strings.TrimSpace(v)))) < minLen {
		*errs = append(*errs, fmt.Sprintf("%s: string length must be >= %d", path, int(minLen)))
	}
	if maxLen, ok := asFloat(schema["maxLength"]); ok && float64(len([]rune(v))) > maxLen {
		*errs = append(*errs, fmt.Sprintf("%s: string length must be <= %d", path, int(maxLen)))
	}
}

func validateArrayNode(path string, schema map[string]any, v []any, errs *[]string) {
	if minItems, ok := asFloat(schema["minItems"]); ok && float64(len(v)) < minItems {
		*errs = append(*errs, fmt.Sprintf("%s: array must have at least %d item(s)", path, int(minItems)))
	}
	if itemSchema, ok := schema["items"].(map[string]any); ok {
		for i, item := range v {
			validateSchemaNode(fmt.Sprintf("%s[%d]", path, i), itemSchema, item, errs)
		}
	}
}

func validateObjectNode(path string, schema map[string]any, v map[string]any, errs *[]string) {
	if reqs, ok := schema["required"].([]any); ok {
		for _, r := range reqs {
			if field, _ := r.(string); field != "" {
				if _, exists := v[field]; !exists {
					*errs = append(*errs, fmt.Sprintf("%s.%s: required property missing", path, field))
				}
			}
		}
	}
	props, _ := schema["properties"].(map[string]any)
	for key, propVal := range v {
		if props != nil {
			if sub, ok := props[key].(map[string]any); ok {
				validateSchemaNode(path+"."+key, sub, propVal, errs)
				continue
			}
		}
		if addProp, ok := schema["additionalProperties"].(bool); ok && !addProp {
			*errs = append(*errs, fmt.Sprintf("%s.%s: unexpected property", path, key))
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
		_, isF := val.(float64)
		_, isN := val.(json.Number)
		return isF || isN
	case "integer":
		if n, ok := val.(json.Number); ok {
			if _, err := n.Int64(); err == nil {
				return true
			}
			f, err := n.Float64()
			return err == nil && math.Trunc(f) == f
		}
		if f, ok := val.(float64); ok {
			return math.Trunc(f) == f
		}
		return false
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
		if ab, aErr := json.Marshal(a); aErr == nil && bytes.Equal(vb, ab) {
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

// LookupDotPath 按点路径（支持 a.b.c、findings.0.title 与 findings[0].title）提取 JSON 字段。
func LookupDotPath(raw json.RawMessage, dotPath string) (json.RawMessage, bool, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, false, nil
	}
	var root any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return nil, false, err
	}
	cur := root
	for _, tok := range splitDotPath(dotPath) {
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

func splitDotPath(raw string) []string {
	norm := strings.NewReplacer("/", ".", "[", ".", "]", "").Replace(strings.TrimSpace(raw))
	var out []string
	for part := range strings.SplitSeq(norm, ".") {
		if t := strings.TrimSpace(part); t != "" {
			out = append(out, t)
		}
	}
	return out
}
