// form.go 实现 MCP Elicitation 表单 Schema 解析与提交值后端二次校验（仅支持平铺单层 string/number/integer/boolean 字段）。
package content

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"time"
	"unicode/utf8"
)

var (
	emailFormatRe    = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)
	uriFormatRe      = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*:\S+$`)
	dateFormatRe     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	dateTimeFormatRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(:\d{2}(\.\d+)?)?(Z|[+-]\d{2}:\d{2})$`)
)

// FormOption 描述字符串枚举字段的单个候选项。
type FormOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// FormField 描述 Elicitation 表单中的单个平铺字段定义。
type FormField struct {
	Name        string       `json:"name"`
	Label       string       `json:"label"`
	Description string       `json:"description,omitempty"`
	Required    bool         `json:"required"`
	Type        string       `json:"type"` // "string" | "number" | "integer" | "boolean"
	Options     []FormOption `json:"options,omitempty"`
	Format      string       `json:"format,omitempty"` // "email" | "uri" | "date" | "date-time"
	MinLength   *int         `json:"minLength,omitempty"`
	MaxLength   *int         `json:"maxLength,omitempty"`
	Minimum     *float64     `json:"minimum,omitempty"`
	Maximum     *float64     `json:"maximum,omitempty"`
	Default     any          `json:"default,omitempty"`
}

// FormRequest 描述向前端表单卡传递的 Elicitation 载荷。
type FormRequest struct {
	Message string      `json:"message"`
	Fields  []FormField `json:"fields"`
}

// UnsupportedFormError 表示服务端发送了超出 MCP Elicitation 规范支持的表单 Schema。
type UnsupportedFormError struct {
	Reason string
}

// Error 返回不支持原因。
func (e *UnsupportedFormError) Error() string {
	return "unsupported elicitation schema: " + e.Reason
}

// ParseFormSchema 将 elicitation/create 的 requestedSchema 解析为平铺字段列表；遇到嵌套对象或数组等不支持类型返回 *UnsupportedFormError。
func ParseFormSchema(schema any) ([]FormField, error) {
	root, ok := schema.(map[string]any)
	if !ok || root == nil {
		return nil, &UnsupportedFormError{Reason: "requestedSchema must be an object schema"}
	}
	if typ, _ := root["type"].(string); typ != "object" {
		return nil, &UnsupportedFormError{Reason: "requestedSchema must be an object schema"}
	}
	props, _ := root["properties"].(map[string]any)
	reqSet := make(map[string]bool)
	if reqRaw, ok := root["required"].([]any); ok {
		for _, item := range reqRaw {
			if name, ok := item.(string); ok {
				reqSet[name] = true
			}
		}
	}
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	fields := make([]FormField, 0, len(keys))
	for _, name := range keys {
		f, err := parseFormField(name, props[name], reqSet[name])
		if err != nil {
			return nil, err
		}
		fields = append(fields, f)
	}
	return fields, nil
}

func parseFormField(name string, raw any, required bool) (FormField, error) {
	schema, ok := raw.(map[string]any)
	if !ok || schema == nil {
		return FormField{}, &UnsupportedFormError{Reason: fmt.Sprintf("field %q has no schema", name)}
	}
	label, _ := schema["title"].(string)
	if label == "" {
		label = name
	}
	desc, _ := schema["description"].(string)
	typ, _ := schema["type"].(string)

	f := FormField{
		Name:        name,
		Label:       label,
		Description: desc,
		Required:    required,
		Type:        typ,
	}

	switch typ {
	case "boolean":
		if def, ok := schema["default"].(bool); ok {
			f.Default = def
		}
		return f, nil
	case "number", "integer":
		f.Minimum = floatProp(schema, "minimum")
		f.Maximum = floatProp(schema, "maximum")
		if def, ok := asFloat64(schema["default"]); ok {
			f.Default = def
		}
		return f, nil
	case "string":
		opts, err := parseFormOptions(name, schema)
		if err != nil {
			return FormField{}, err
		}
		f.Options = opts
		if len(opts) == 0 {
			if fmtStr, ok := schema["format"].(string); ok && isAllowedFormat(fmtStr) {
				f.Format = fmtStr
			}
			f.MinLength = intProp(schema, "minLength")
			f.MaxLength = intProp(schema, "maxLength")
		}
		if def, ok := schema["default"].(string); ok {
			f.Default = def
		}
		return f, nil
	default:
		return FormField{}, &UnsupportedFormError{Reason: fmt.Sprintf("field %q has unsupported type %q", name, typ)}
	}
}

func parseFormOptions(name string, schema map[string]any) ([]FormOption, error) {
	if rawEnum, ok := schema["enum"].([]any); ok {
		names, _ := schema["enumNames"].([]any)
		opts := make([]FormOption, 0, len(rawEnum))
		for i, item := range rawEnum {
			val, ok := item.(string)
			if !ok {
				return nil, &UnsupportedFormError{Reason: fmt.Sprintf("field %q has a non-string option", name)}
			}
			label := val
			if i < len(names) {
				if lbl, ok := names[i].(string); ok && lbl != "" {
					label = lbl
				}
			}
			opts = append(opts, FormOption{Value: val, Label: label})
		}
		return opts, nil
	}
	if rawOneOf, ok := schema["oneOf"].([]any); ok {
		opts := make([]FormOption, 0, len(rawOneOf))
		for _, entry := range rawOneOf {
			m, ok := entry.(map[string]any)
			if !ok {
				return nil, &UnsupportedFormError{Reason: fmt.Sprintf("field %q has an invalid oneOf option", name)}
			}
			val, ok := m["const"].(string)
			if !ok {
				return nil, &UnsupportedFormError{Reason: fmt.Sprintf("field %q has an option without a string const", name)}
			}
			label, _ := m["title"].(string)
			if label == "" {
				label = val
			}
			opts = append(opts, FormOption{Value: val, Label: label})
		}
		return opts, nil
	}
	return nil, nil
}

// ValidateFormValues 对用户提交的 Elicitation 表单值执行严格后端校验，返回规范化结果与字段问题表。
func ValidateFormValues(fields []FormField, raw map[string]any) (values map[string]any, problems map[string]string) {
	values = make(map[string]any)
	problems = make(map[string]string)
	for _, f := range fields {
		val, exists := raw[f.Name]
		if !exists || val == nil || val == "" {
			if f.Required {
				problems[f.Name] = "required"
			}
			continue
		}
		norm, prob := checkFieldValue(f, val)
		if prob != "" {
			problems[f.Name] = prob
		} else {
			values[f.Name] = norm
		}
	}
	if len(problems) == 0 {
		return values, nil
	}
	return nil, problems
}

func checkFieldValue(f FormField, raw any) (any, string) {
	switch f.Type {
	case "boolean":
		b, ok := raw.(bool)
		if !ok {
			return nil, "type"
		}
		return b, ""
	case "number", "integer":
		if f.Type == "integer" {
			if iv, ok := exactInt64(raw); ok {
				num := float64(iv)
				if f.Minimum != nil && num < *f.Minimum {
					return nil, "minimum"
				}
				if f.Maximum != nil && num > *f.Maximum {
					return nil, "maximum"
				}
				return iv, ""
			}
		}
		num, ok := asFloat64(raw)
		if !ok || math.IsNaN(num) || math.IsInf(num, 0) {
			return nil, "type"
		}
		if f.Type == "integer" {
			if math.Trunc(num) != num {
				return nil, "type"
			}
			// float64(math.MaxInt64) 会舍入到 +2^63（0x1p63），直接强转 int64 会溢出翻转，
			// 必须严格限定在 [-2^63, 2^63) 无溢出区间内。
			if num < -0x1p63 || num >= 0x1p63 {
				return nil, "type"
			}
		}
		if f.Minimum != nil && num < *f.Minimum {
			return nil, "minimum"
		}
		if f.Maximum != nil && num > *f.Maximum {
			return nil, "maximum"
		}
		if f.Type == "integer" {
			return int64(num), ""
		}
		return num, ""
	case "string":
		s, ok := raw.(string)
		if !ok {
			return nil, "type"
		}
		if len(f.Options) > 0 {
			for _, opt := range f.Options {
				if opt.Value == s {
					return s, ""
				}
			}
			return nil, "option"
		}
		rlen := utf8.RuneCountInString(s)
		if f.MinLength != nil && rlen < *f.MinLength {
			return nil, "minLength"
		}
		if f.MaxLength != nil && rlen > *f.MaxLength {
			return nil, "maxLength"
		}
		if f.Format != "" && !checkStringFormat(f.Format, s) {
			return nil, "format"
		}
		return s, ""
	default:
		return nil, "type"
	}
}

func checkStringFormat(format, val string) bool {
	switch format {
	case "email":
		return emailFormatRe.MatchString(val)
	case "uri":
		return uriFormatRe.MatchString(val)
	case "date":
		if !dateFormatRe.MatchString(val) {
			return false
		}
		_, err := time.Parse("2006-01-02", val)
		return err == nil
	case "date-time":
		if !dateTimeFormatRe.MatchString(val) {
			return false
		}
		if _, err := time.Parse(time.RFC3339, val); err == nil {
			return true
		}
		_, err := time.Parse("2006-01-02T15:04Z07:00", val)
		return err == nil
	default:
		return true
	}
}

func isAllowedFormat(s string) bool {
	return s == "email" || s == "uri" || s == "date" || s == "date-time"
}

func exactInt64(raw any) (int64, bool) {
	switch v := raw.(type) {
	case int:
		return int64(v), true
	case int64:
		return v, true
	case int32:
		return int64(v), true
	default:
		return 0, false
	}
}

func asFloat64(raw any) (float64, bool) {
	switch v := raw.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case int32:
		return float64(v), true
	default:
		return 0, false
	}
}

func floatProp(m map[string]any, key string) *float64 {
	if v, ok := asFloat64(m[key]); ok && !math.IsNaN(v) && !math.IsInf(v, 0) {
		return &v
	}
	return nil
}

func intProp(m map[string]any, key string) *int {
	raw, exists := m[key]
	if !exists || raw == nil {
		return nil
	}
	if iv, ok := exactInt64(raw); ok {
		if iv < 0 || iv > math.MaxInt {
			return nil
		}
		n := int(iv)
		return &n
	}
	v, ok := asFloat64(raw)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v || v < 0 {
		return nil
	}
	// float64(math.MaxInt) 在 64 位平台上会舍入为 +2^63（0x1p63），强转 int 会静默溢出为负数，
	// 按平台严格开区间上界过滤。
	var maxIntExclusive float64 = 0x1p63
	if math.MaxInt == math.MaxInt32 {
		maxIntExclusive = 0x1p31
	}
	if v >= maxIntExclusive {
		return nil
	}
	n := int(v)
	return &n
}
