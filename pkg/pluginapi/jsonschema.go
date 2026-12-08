// 纯 Go 标准库递归 JSON Schema 校验器，强制执行 256 KiB 体积上限与 16 层递归深度上限。
package pluginapi

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/internal/manifestcheck"
	"github.com/wJiaaa/plume/pkg/internal/strictjson"
)

// ValidateJSONSchema 校验原始 JSON Schema 自身是否合法且满足 v2 资源上限。
func ValidateJSONSchema(raw json.RawMessage) error {
	_, err := parseAndValidateSchema(raw)
	return err
}

// ValidateJSONValue 校验原始 JSON 实例数据是否满足给定的标准 JSON Schema。
// 同时强制校验 Schema 与实例的 256 KiB 体积上限、严格 RFC 8259 语法与 16 层嵌套深度上限。
func ValidateJSONValue(schema, value json.RawMessage) error {
	schemaNode, err := parseAndValidateSchema(schema)
	if err != nil {
		return err
	}
	if len(value) == 0 {
		return NewError(CodeInvalidArgument, "json value is empty")
	}
	if len(value) > MaxPayloadBytes {
		return NewError(CodeInvalidArgument, "json value exceeds 256 KiB limit")
	}
	valNode, err := strictjson.Parse(value, MaxJSONDepth)
	if err != nil {
		return NewError(CodeInvalidArgument, "invalid json value: "+err.Error())
	}
	if err := validateValueNode(schemaNode, valNode, 1, 1); err != nil {
		return NewError(CodeInvalidArgument, err.Error())
	}
	return nil
}

func parseAndValidateSchema(raw json.RawMessage) (*strictjson.Node, error) {
	root, err := manifestcheck.ParseAndValidateSchema(raw, MaxPayloadBytes, MaxJSONDepth)
	if err != nil {
		return nil, NewError(CodeInvalidArgument, err.Error())
	}
	return root, nil
}

func validateValueNode(s, v *strictjson.Node, valDepth, schemaDepth int) error {
	if valDepth > MaxJSONDepth || schemaDepth > MaxJSONDepth {
		return fmt.Errorf("nesting depth exceeds %d", MaxJSONDepth)
	}
	if tn := s.Get("type"); tn != nil && !matchesSchemaType(tn, v) {
		return fmt.Errorf("value does not match declared type")
	}
	if cn := s.Get("const"); cn != nil && !strictjson.Equal(cn, v) {
		return fmt.Errorf("value does not match const")
	}
	if en := s.Get("enum"); en != nil {
		if !matchesAnyNode(en.Elems, v) {
			return fmt.Errorf("value is not one of enum values")
		}
	}
	var err error
	switch v.Kind {
	case strictjson.KindString:
		err = validateStringConstraints(s, v.StrVal)
	case strictjson.KindNumber:
		err = validateNumberConstraints(s, v)
	case strictjson.KindArray:
		err = validateArrayConstraints(s, v, valDepth, schemaDepth)
	case strictjson.KindObject:
		err = validateObjectConstraints(s, v, valDepth, schemaDepth)
	}
	if err != nil {
		return err
	}
	if ao := s.Get("anyOf"); ao != nil {
		if countMatchingSchemas(ao.Elems, v, valDepth, schemaDepth+1) == 0 {
			return fmt.Errorf("value matches none of anyOf schemas")
		}
	}
	if oo := s.Get("oneOf"); oo != nil {
		if n := countMatchingSchemas(oo.Elems, v, valDepth, schemaDepth+1); n != 1 {
			return fmt.Errorf("value must match exactly one of oneOf schemas (matched %d)", n)
		}
	}
	return nil
}

func matchesAnyNode(list []*strictjson.Node, v *strictjson.Node) bool {
	for _, elem := range list {
		if strictjson.Equal(elem, v) {
			return true
		}
	}
	return false
}

func countMatchingSchemas(subs []*strictjson.Node, v *strictjson.Node, valDepth, schemaDepth int) int {
	n := 0
	for _, sub := range subs {
		if validateValueNode(sub, v, valDepth, schemaDepth) == nil {
			n++
		}
	}
	return n
}

func matchesSchemaType(typeNode, v *strictjson.Node) bool {
	if typeNode.Kind == strictjson.KindString {
		return matchesSingleType(typeNode.StrVal, v)
	}
	for _, elem := range typeNode.Elems {
		if matchesSingleType(elem.StrVal, v) {
			return true
		}
	}
	return false
}

func matchesSingleType(t string, v *strictjson.Node) bool {
	switch t {
	case "null":
		return v.Kind == strictjson.KindNull
	case "boolean":
		return v.Kind == strictjson.KindBool
	case "string":
		return v.Kind == strictjson.KindString
	case "array":
		return v.Kind == strictjson.KindArray
	case "object":
		return v.Kind == strictjson.KindObject
	case "number":
		_, err := v.AsFloat64()
		return err == nil
	case "integer":
		if v.Kind != strictjson.KindNumber {
			return false
		}
		if v.IsInt {
			if _, err := strconv.ParseInt(v.NumRaw, 10, 64); err == nil {
				return true
			}
		}
		f, err := v.AsFloat64()
		return err == nil && math.Trunc(f) == f
	default:
		return false
	}
}

func validateStringConstraints(s *strictjson.Node, val string) error {
	runes := int64(utf8.RuneCountInString(val))
	if minL, ok, _ := s.OptInt64("minLength"); ok && runes < minL {
		return fmt.Errorf("string length %d is less than minLength %d", runes, minL)
	}
	if maxL, ok, _ := s.OptInt64("maxLength"); ok && runes > maxL {
		return fmt.Errorf("string length %d exceeds maxLength %d", runes, maxL)
	}
	return nil
}

func validateNumberConstraints(s, v *strictjson.Node) error {
	fv, err := v.AsFloat64()
	if err != nil {
		return err
	}
	if minN := s.Get("minimum"); minN != nil {
		if lo, _ := minN.AsFloat64(); fv < lo {
			return fmt.Errorf("number %g is less than minimum %g", fv, lo)
		}
	}
	if maxN := s.Get("maximum"); maxN != nil {
		if hi, _ := maxN.AsFloat64(); fv > hi {
			return fmt.Errorf("number %g exceeds maximum %g", fv, hi)
		}
	}
	return nil
}

func validateArrayConstraints(s, v *strictjson.Node, valDepth, schemaDepth int) error {
	count := int64(len(v.Elems))
	if minI, ok, _ := s.OptInt64("minItems"); ok && count < minI {
		return fmt.Errorf("array length %d is less than minItems %d", count, minI)
	}
	if maxI, ok, _ := s.OptInt64("maxItems"); ok && count > maxI {
		return fmt.Errorf("array length %d exceeds maxItems %d", count, maxI)
	}
	it := s.Get("items")
	if it == nil {
		return nil
	}
	if it.Kind == strictjson.KindBool {
		if !it.BoolVal && len(v.Elems) > 0 {
			return fmt.Errorf("array items are disallowed")
		}
		return nil
	}
	for i, elem := range v.Elems {
		if err := validateValueNode(it, elem, valDepth+1, schemaDepth+1); err != nil {
			return fmt.Errorf("[%d]: %w", i, err)
		}
	}
	return nil
}

func validateObjectConstraints(s, v *strictjson.Node, valDepth, schemaDepth int) error {
	if reqNode := s.Get("required"); reqNode != nil {
		for _, elem := range reqNode.Elems {
			if v.Get(elem.StrVal) == nil {
				return fmt.Errorf("missing required property %q", elem.StrVal)
			}
		}
	}
	props, addProps := s.Get("properties"), s.Get("additionalProperties")
	for _, f := range v.Fields {
		if props != nil {
			if ps := props.Get(f.Key); ps != nil {
				if err := validateValueNode(ps, f.Value, valDepth+1, schemaDepth+1); err != nil {
					return fmt.Errorf("property %q: %w", f.Key, err)
				}
				continue
			}
		}
		if addProps == nil {
			continue
		}
		if addProps.Kind == strictjson.KindBool {
			if !addProps.BoolVal {
				return fmt.Errorf("unexpected additional property %q", f.Key)
			}
			continue
		}
		if err := validateValueNode(addProps, f.Value, valDepth+1, schemaDepth+1); err != nil {
			return fmt.Errorf("additional property %q: %w", f.Key, err)
		}
	}
	return nil
}
