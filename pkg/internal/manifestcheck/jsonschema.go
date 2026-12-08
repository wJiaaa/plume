// jsonschema.go 提供纯标准库严格 JSON Schema 结构校验与受控 JSON 对象校验，供 manifestcheck 与 pluginapi 共享。
package manifestcheck

import (
	"encoding/json"
	"fmt"

	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// ParseAndValidateSchema 严格解析并校验 JSON Schema 自身结构合法性与体积/深度上限。
func ParseAndValidateSchema(raw json.RawMessage, maxBytes, maxDepth int) (*strictjson.Node, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("json schema is empty")
	}
	if len(raw) > maxBytes {
		return nil, fmt.Errorf("json schema exceeds %d byte limit", maxBytes)
	}
	root, err := strictjson.Parse(raw, maxDepth)
	if err != nil {
		return nil, fmt.Errorf("invalid json schema: %w", err)
	}
	if err := validateSchemaNode(root, 1, maxDepth); err != nil {
		return nil, err
	}
	return root, nil
}

// ValidateJSONSchema 校验原始 JSON Schema 是否满足 Plume v2 语法、关键字与资源上限约束。
func ValidateJSONSchema(raw json.RawMessage) error {
	_, err := ParseAndValidateSchema(raw, MaxPayloadBytes, MaxJSONDepth)
	return err
}

// ValidateStrictJSONObject 校验原始字节是否为满足体积与嵌套深度上限的严格 JSON 对象。
func ValidateStrictJSONObject(raw json.RawMessage) error {
	if len(raw) > MaxPayloadBytes {
		return fmt.Errorf("exceeds %d byte limit", MaxPayloadBytes)
	}
	node, err := strictjson.Parse(raw, MaxJSONDepth)
	if err != nil || node.Kind != strictjson.KindObject {
		return fmt.Errorf("must be a valid JSON object")
	}
	return nil
}

func validateSchemaNode(s *strictjson.Node, depth, maxDepth int) error {
	if depth > maxDepth {
		return fmt.Errorf("schema nesting depth exceeds %d", maxDepth)
	}
	if s == nil || s.Kind != strictjson.KindObject {
		return fmt.Errorf("schema must be a JSON object")
	}
	for _, f := range s.Fields {
		if err := validateSchemaKeyword(f.Key, f.Value, depth, maxDepth); err != nil {
			return err
		}
	}
	if minL, ok1, _ := s.OptInt64("minLength"); ok1 {
		if maxL, ok2, _ := s.OptInt64("maxLength"); ok2 && minL > maxL {
			return fmt.Errorf("minLength exceeds maxLength")
		}
	}
	if minI, ok1, _ := s.OptInt64("minItems"); ok1 {
		if maxI, ok2, _ := s.OptInt64("maxItems"); ok2 && minI > maxI {
			return fmt.Errorf("minItems exceeds maxItems")
		}
	}
	if minN, maxN := s.Get("minimum"), s.Get("maximum"); minN != nil && maxN != nil {
		lo, _ := minN.AsFloat64()
		hi, _ := maxN.AsFloat64()
		if lo > hi {
			return fmt.Errorf("minimum exceeds maximum")
		}
	}
	return nil
}

func validateSchemaKeyword(key string, val *strictjson.Node, depth, maxDepth int) error {
	switch key {
	case "type":
		return validateSchemaTypeKeyword(val)
	case "properties":
		if val.Kind != strictjson.KindObject {
			return fmt.Errorf("properties must be an object")
		}
		for _, pf := range val.Fields {
			if err := validateSchemaNode(pf.Value, depth+1, maxDepth); err != nil {
				return fmt.Errorf("properties.%s: %w", pf.Key, err)
			}
		}
	case "required":
		items, err := val.AsStringSlice()
		if err != nil {
			return fmt.Errorf("required: %w", err)
		}
		seen := make(map[string]struct{}, len(items))
		for _, name := range items {
			if _, dup := seen[name]; dup {
				return fmt.Errorf("duplicate required property %q", name)
			}
			seen[name] = struct{}{}
		}
	case "additionalProperties", "items":
		if val.Kind == strictjson.KindBool {
			return nil
		}
		if val.Kind != strictjson.KindObject {
			return fmt.Errorf("%s must be a boolean or schema object", key)
		}
		return validateSchemaNode(val, depth+1, maxDepth)
	case "enum":
		if val.Kind != strictjson.KindArray || len(val.Elems) == 0 {
			return fmt.Errorf("enum must be a non-empty array")
		}
	case "const", "default":
		return nil
	case "minLength", "maxLength", "minItems", "maxItems":
		if n, err := val.AsInt64(); err != nil || n < 0 {
			return fmt.Errorf("%s must be a non-negative integer", key)
		}
	case "minimum", "maximum":
		if _, err := val.AsFloat64(); err != nil {
			return fmt.Errorf("%s must be a finite number", key)
		}
	case "anyOf", "oneOf":
		if val.Kind != strictjson.KindArray || len(val.Elems) == 0 {
			return fmt.Errorf("%s must be a non-empty schema array", key)
		}
		for i, elem := range val.Elems {
			if err := validateSchemaNode(elem, depth+1, maxDepth); err != nil {
				return fmt.Errorf("%s[%d]: %w", key, i, err)
			}
		}
	case "$schema", "title", "description", "format":
		if _, err := val.AsString(); err != nil {
			return fmt.Errorf("%s must be a string", key)
		}
	case "examples":
		if val.Kind != strictjson.KindArray {
			return fmt.Errorf("examples must be an array")
		}
	case "deprecated", "readOnly", "writeOnly":
		if _, err := val.AsBool(); err != nil {
			return fmt.Errorf("%s must be a boolean", key)
		}
	default:
		return fmt.Errorf("unsupported schema keyword %q", key)
	}
	return nil
}

func validateSchemaTypeKeyword(val *strictjson.Node) error {
	if val.Kind == strictjson.KindString {
		if !isValidSchemaTypeName(val.StrVal) {
			return fmt.Errorf("unsupported schema type %q", val.StrVal)
		}
		return nil
	}
	if val.Kind != strictjson.KindArray || len(val.Elems) == 0 {
		return fmt.Errorf("type must be a schema type string or non-empty array")
	}
	seen := make(map[string]struct{}, len(val.Elems))
	for i, elem := range val.Elems {
		s, err := elem.AsString()
		if err != nil || !isValidSchemaTypeName(s) {
			return fmt.Errorf("type[%d] is not a valid schema type", i)
		}
		if _, dup := seen[s]; dup {
			return fmt.Errorf("duplicate type %q", s)
		}
		seen[s] = struct{}{}
	}
	return nil
}

func isValidSchemaTypeName(t string) bool {
	switch t {
	case "object", "array", "string", "number", "integer", "boolean", "null":
		return true
	default:
		return false
	}
}
