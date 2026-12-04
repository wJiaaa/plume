// tool_args.go 提供工具顶层参数的无歧义强转（CoerceArgs）、必填/类型/枚举校验（ArgumentProblems）与批量丢参检测（IsArgumentsLost）。
package guard

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"plume/internal/core/llm"
)

// CoerceArgs 按工具 JSON Schema 的顶层 properties 对字符串化数字/布尔/数组/对象做无歧义强转。
// 若输入非合法对象或无任何需要转换的字段，原样返回。
func CoerceArgs(raw json.RawMessage, schema map[string]any) json.RawMessage {
	if len(raw) == 0 || len(schema) == 0 {
		return raw
	}
	props, _ := schema["properties"].(map[string]any)
	if len(props) == 0 {
		return raw
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return raw
	}
	changed := false
	for k, v := range obj {
		spec, ok := props[k].(map[string]any)
		if !ok {
			continue
		}
		wantType, _ := spec["type"].(string)
		if wantType == "" {
			continue
		}
		if next, ok := coerceValue(v, wantType); ok {
			obj[k] = next
			changed = true
		}
	}
	if !changed {
		return raw
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return out
}

func coerceValue(v any, wantType string) (any, bool) {
	s, isStr := v.(string)
	if !isStr {
		return nil, false
	}
	trimmed := strings.TrimSpace(s)
	switch wantType {
	case "integer":
		if trimmed == "" {
			return nil, false
		}
		n, err := strconv.ParseInt(trimmed, 10, 64)
		if err != nil {
			return nil, false
		}
		return float64(n), true
	case "number":
		if trimmed == "" {
			return nil, false
		}
		f, err := strconv.ParseFloat(trimmed, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, false
		}
		return f, true
	case "boolean":
		switch strings.ToLower(trimmed) {
		case "true":
			return true, true
		case "false":
			return false, true
		}
	case "array":
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			var arr []any
			if err := json.Unmarshal([]byte(trimmed), &arr); err == nil {
				return arr, true
			}
		}
	case "object":
		if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
			var sub map[string]any
			if err := json.Unmarshal([]byte(trimmed), &sub); err == nil && sub != nil {
				return sub, true
			}
		}
	}
	return nil, false
}

// ArgumentProblems 校验工具调用参数的顶层 required、type 与 enum 约束；无错误时返回 nil。
func ArgumentProblems(raw json.RawMessage, schema map[string]any) []string {
	if len(schema) == 0 {
		return nil
	}
	var obj map[string]any
	if len(raw) == 0 {
		obj = map[string]any{}
	} else if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return []string{"arguments must be a valid JSON object"}
	}

	var problems []string
	for _, req := range requiredKeys(schema) {
		val, exists := obj[req]
		if !exists || val == nil {
			problems = append(problems, fmt.Sprintf("missing required argument %q", req))
		}
	}

	props, _ := schema["properties"].(map[string]any)
	for k, v := range obj {
		if v == nil {
			continue
		}
		spec, ok := props[k].(map[string]any)
		if !ok {
			continue
		}
		if wantType, _ := spec["type"].(string); wantType != "" {
			if !matchesJSONType(v, wantType) {
				problems = append(problems, fmt.Sprintf("argument %q must be of type %s", k, wantType))
				continue
			}
		}
		if enumVals := enumValues(spec); len(enumVals) > 0 {
			if !matchesEnum(v, enumVals) {
				problems = append(problems, fmt.Sprintf("argument %q must be one of %s", k, strings.Join(enumVals, ", ")))
			}
		}
	}
	return problems
}

// IsArgumentsLost 识别弱模型批量调用丢参：同一步内有 >=2 个工具调用缺失其 schema 声明的必填参数。
func IsArgumentsLost(calls []llm.Content, schemaOf func(name string) map[string]any) bool {
	if len(calls) < 2 || schemaOf == nil {
		return false
	}
	lostCount := 0
	for _, call := range calls {
		if call.InputMalformed {
			continue
		}
		schema := schemaOf(call.Name)
		reqs := requiredKeys(schema)
		if len(reqs) == 0 {
			continue
		}
		var obj map[string]any
		if len(call.Input) == 0 || json.Unmarshal(call.Input, &obj) != nil || obj == nil {
			lostCount++
			continue
		}
		for _, r := range reqs {
			if val, ok := obj[r]; !ok || val == nil {
				lostCount++
				break
			}
		}
	}
	return lostCount >= 2
}

func requiredKeys(schema map[string]any) []string {
	if len(schema) == 0 {
		return nil
	}
	switch req := schema["required"].(type) {
	case []string:
		return req
	case []any:
		out := make([]string, 0, len(req))
		for _, item := range req {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func matchesJSONType(v any, want string) bool {
	switch want {
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "number":
		f, ok := v.(float64)
		return ok && !math.IsNaN(f) && !math.IsInf(f, 0)
	case "integer":
		f, ok := v.(float64)
		return ok && !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f
	case "array":
		_, ok := v.([]any)
		return ok
	case "object":
		m, ok := v.(map[string]any)
		return ok && m != nil
	default:
		return true
	}
}

func enumValues(spec map[string]any) []string {
	raw, ok := spec["enum"]
	if !ok {
		return nil
	}
	switch vals := raw.(type) {
	case []string:
		return vals
	case []any:
		out := make([]string, 0, len(vals))
		for _, item := range vals {
			out = append(out, fmt.Sprint(item))
		}
		return out
	default:
		return nil
	}
}

func matchesEnum(v any, allowed []string) bool {
	got := fmt.Sprint(v)
	for _, item := range allowed {
		if got == item {
			return true
		}
	}
	return false
}
