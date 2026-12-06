package pluginapi

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestValidateJSONSchemaValidAndInvalid(t *testing.T) {
	validSchemas := []string{
		`{"type":"object","properties":{"name":{"type":"string","minLength":1,"maxLength":32}},"required":["name"],"additionalProperties":false}`,
		`{"type":["string","null"],"enum":["a","b",null]}`,
		`{"const":{"k":1,"arr":[true,null]}}`,
		`{"type":"array","items":{"type":"integer","minimum":0,"maximum":10},"minItems":1,"maxItems":5}`,
		`{"type":"object","additionalProperties":{"type":"number","minimum":-10.5,"maximum":10.5}}`,
		`{"anyOf":[{"type":"string"},{"type":"integer"}]}`,
		`{"oneOf":[{"type":"object","required":["a"]},{"type":"object","required":["b"]}]}`,
		`{"$schema":"https://json-schema.org/draft/2020-12/schema","title":"Cfg","description":"Desc","default":"x","format":"uri","type":"string"}`,
	}
	for i, raw := range validSchemas {
		if err := ValidateJSONSchema(json.RawMessage(raw)); err != nil {
			t.Fatalf("valid schema[%d] rejected: %v", i, err)
		}
	}

	invalidSchemas := []struct {
		name string
		raw  string
	}{
		{"empty", ``},
		{"not_object", `[]`},
		{"unsupported_type", `{"type":"decimal"}`},
		{"duplicate_type_array", `{"type":["string","string"]}`},
		{"empty_type_array", `{"type":[]}`},
		{"unsupported_keyword_ref", `{"$ref":"#/$defs/x"}`},
		{"unknown_keyword_typo", `{"propeties":{}}`},
		{"duplicate_required", `{"type":"object","required":["a","a"]}`},
		{"bad_additional_properties", `{"type":"object","additionalProperties":123}`},
		{"bad_items", `{"type":"array","items":"string"}`},
		{"empty_enum", `{"enum":[]}`},
		{"negative_min_length", `{"type":"string","minLength":-1}`},
		{"min_gt_max_length", `{"type":"string","minLength":5,"maxLength":3}`},
		{"min_gt_max_number", `{"type":"number","minimum":10,"maximum":2}`},
		{"min_gt_max_items", `{"type":"array","minItems":4,"maxItems":2}`},
		{"empty_any_of", `{"anyOf":[]}`},
		{"empty_one_of", `{"oneOf":[]}`},
		{"duplicate_json_key", `{"type":"string","type":"integer"}`},
		{"oversized_schema", `{"description":"` + strings.Repeat("a", MaxPayloadBytes) + `"}`},
		{"too_deep_schema", strings.Repeat(`{"items":`, 17) + `{"type":"string"}` + strings.Repeat(`}`, 17)},
	}
	for _, tc := range invalidSchemas {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateJSONSchema(json.RawMessage(tc.raw))
			if err == nil {
				t.Fatalf("expected error for invalid schema %s", tc.name)
			}
			var perr *Error
			if !errors.As(err, &perr) || perr.Code != CodeInvalidArgument {
				t.Fatalf("expected invalid_argument error, got %T %v", err, err)
			}
		})
	}
}

func TestValidateJSONValueNestedAndAllKeywords(t *testing.T) {
	nestedSchema := json.RawMessage(`{
		"type": "object",
		"additionalProperties": false,
		"required": ["query", "tags", "meta"],
		"properties": {
			"query": {"type": "string", "minLength": 2, "maxLength": 10},
			"tags": {
				"type": "array",
				"minItems": 1,
				"maxItems": 3,
				"items": {"type": "string", "enum": ["bug", "feat", "docs"]}
			},
			"meta": {
				"type": "object",
				"properties": {
					"priority": {"type": "integer", "minimum": 1, "maximum": 5},
					"score": {"type": "number", "minimum": 0, "maximum": 100},
					"active": {"type": "boolean"},
					"owner": {"type": ["string", "null"]}
				},
				"additionalProperties": {"type": "integer"}
			},
			"mode": {"const": "strict"}
		}
	}`)

	validValues := []string{
		`{"query":"你好","tags":["bug"],"meta":{"priority":3,"score":99.5,"active":true,"owner":null,"extraNum":7},"mode":"strict"}`,
		`{"query":"abcdefghij","tags":["bug","feat","docs"],"meta":{"priority":1,"owner":"alice"}}`,
	}
	for i, val := range validValues {
		if err := ValidateJSONValue(nestedSchema, json.RawMessage(val)); err != nil {
			t.Fatalf("valid nested value[%d] failed: %v", i, err)
		}
	}

	invalidValues := []struct {
		name string
		val  string
	}{
		{"missing_required", `{"query":"ok","tags":["bug"]}`},
		{"disallowed_additional_prop", `{"query":"ok","tags":["bug"],"meta":{},"unknown":1}`},
		{"min_length_runes", `{"query":"你","tags":["bug"],"meta":{}}`},
		{"max_length_runes", `{"query":"01234567890","tags":["bug"],"meta":{}}`},
		{"min_items", `{"query":"ok","tags":[],"meta":{}}`},
		{"max_items", `{"query":"ok","tags":["bug","feat","docs","bug"],"meta":{}}`},
		{"enum_mismatch", `{"query":"ok","tags":["invalid"],"meta":{}}`},
		{"float_for_integer", `{"query":"ok","tags":["bug"],"meta":{"priority":2.5}}`},
		{"below_minimum", `{"query":"ok","tags":["bug"],"meta":{"priority":0}}`},
		{"above_maximum", `{"query":"ok","tags":["bug"],"meta":{"score":100.1}}`},
		{"additional_prop_schema_mismatch", `{"query":"ok","tags":["bug"],"meta":{"extra":"not_int"}}`},
		{"const_mismatch", `{"query":"ok","tags":["bug"],"meta":{},"mode":"loose"}`},
		{"duplicate_key", `{"query":"ok","query":"ok","tags":["bug"],"meta":{}}`},
	}
	for _, tc := range invalidValues {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateJSONValue(nestedSchema, json.RawMessage(tc.val)); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestValidateJSONValueAnyOfOneOfAndConstEquality(t *testing.T) {
	anySchema := json.RawMessage(`{"anyOf":[{"type":"string","minLength":3},{"type":"integer","minimum":10}]}`)
	if err := ValidateJSONValue(anySchema, json.RawMessage(`"abc"`)); err != nil {
		t.Fatalf("anyOf string should pass: %v", err)
	}
	if err := ValidateJSONValue(anySchema, json.RawMessage(`10`)); err != nil {
		t.Fatalf("anyOf integer should pass: %v", err)
	}
	if err := ValidateJSONValue(anySchema, json.RawMessage(`"ab"`)); err == nil {
		t.Fatal("anyOf should reject short string")
	}

	oneSchema := json.RawMessage(`{"oneOf":[{"type":"number","minimum":0},{"type":"number","maximum":10}]}`)
	if err := ValidateJSONValue(oneSchema, json.RawMessage(`-5`)); err != nil {
		t.Fatalf("oneOf matching second only should pass: %v", err)
	}
	if err := ValidateJSONValue(oneSchema, json.RawMessage(`20`)); err != nil {
		t.Fatalf("oneOf matching first only should pass: %v", err)
	}
	if err := ValidateJSONValue(oneSchema, json.RawMessage(`5`)); err == nil {
		t.Fatal("oneOf matching both branches must fail")
	}

	constSchema := json.RawMessage(`{"const":{"a":1,"b":[2,"x"]}}`)
	if err := ValidateJSONValue(constSchema, json.RawMessage(`{"b":[2.0,"x"],"a":1}`)); err != nil {
		t.Fatalf("const order-independent deep equality should pass: %v", err)
	}
}

func TestValidateJSONValueDepthAndSizeLimits(t *testing.T) {
	openSchema := json.RawMessage(`{"type":"array"}`)
	depth16 := strings.Repeat("[", MaxJSONDepth) + strings.Repeat("]", MaxJSONDepth)
	if err := ValidateJSONValue(openSchema, json.RawMessage(depth16)); err != nil {
		t.Fatalf("depth 16 value should pass: %v", err)
	}
	depth17 := strings.Repeat("[", MaxJSONDepth+1) + strings.Repeat("]", MaxJSONDepth+1)
	if err := ValidateJSONValue(openSchema, json.RawMessage(depth17)); err == nil {
		t.Fatal("depth 17 value must be rejected")
	}

	strSchema := json.RawMessage(`{"type":"string"}`)
	oversized := `"` + strings.Repeat("a", MaxPayloadBytes) + `"`
	if err := ValidateJSONValue(strSchema, json.RawMessage(oversized)); err == nil {
		t.Fatal("value exceeding 256 KiB must be rejected")
	}
}
