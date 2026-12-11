// toolline.go 定义零 IPC 工具行摘要规则（ToolLineRule）、展开字段契约与安全点分路径求值器。
package uischema

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	// MaxToolLineExprDepth 是工具行安全点分路径允许的最大段数（含根作用域 args/details）。
	MaxToolLineExprDepth = 6
	// MaxToolLineExprLen 是工具行安全路径表达式的最大字节长度。
	MaxToolLineExprLen = 128
	// MaxToolLineSegLen 是路径表达式单个字段段的最大长度。
	MaxToolLineSegLen = 32
	// MaxToolLineAliases 是单条规则允许的最大工具别名数。
	MaxToolLineAliases = 16
	// MaxToolLineLangs 是单条规则允许的最大多语动词条目数。
	MaxToolLineLangs = 16
	// MaxToolLineExpandFields 是工具行展开区允许声明的最大字段数。
	MaxToolLineExpandFields = 12
)

// ToolLineFieldKind 表示工具行展开区字段的原生展示类型。
type ToolLineFieldKind string

// ToolLineFieldText 等常量定义工具摘要单行布局支持的字段渲染类型枚举。
const (
	ToolLineFieldText  ToolLineFieldKind = "text"
	ToolLineFieldPath  ToolLineFieldKind = "path"
	ToolLineFieldCode  ToolLineFieldKind = "code"
	ToolLineFieldBadge ToolLineFieldKind = "badge"
	ToolLineFieldCount ToolLineFieldKind = "count"
)

// Valid 报告工具行展开字段展示类型是否属于白名单枚举。
func (k ToolLineFieldKind) Valid() bool {
	switch k {
	case ToolLineFieldText, ToolLineFieldPath, ToolLineFieldCode, ToolLineFieldBadge, ToolLineFieldCount:
		return true
	default:
		return false
	}
}

// ToolLineField 描述工具行展开区中的单个零 IPC 字段提取定义。
type ToolLineField struct {
	Label string            `json:"label"`
	Expr  string            `json:"expr"`
	Kind  ToolLineFieldKind `json:"kind,omitempty"`
}

// EffectiveKind 返回展开字段的生效展示类型（缺省为 text）。
func (f ToolLineField) EffectiveKind() ToolLineFieldKind {
	if f.Kind == "" {
		return ToolLineFieldText
	}
	return f.Kind
}

// Validate 校验单个工具行展开字段的标签、安全路径表达式与展示类型。
func (f ToolLineField) Validate() error {
	if !isValidLabel(f.Label) {
		return fmt.Errorf("invalid expand field label")
	}
	if err := ValidateExpr(f.Expr); err != nil {
		return fmt.Errorf("expand field %q expr: %w", f.Label, err)
	}
	if f.Kind != "" && !f.Kind.Valid() {
		return fmt.Errorf("expand field %q: unsupported kind %q", f.Label, f.Kind)
	}
	return nil
}

// ToolLineRule 描述插件通过清单零 IPC 声明的工具行摘要与展开提取规则。
type ToolLineRule struct {
	Tool         string            `json:"tool"`
	Aliases      []string          `json:"aliases,omitempty"`
	Verb         string            `json:"verb"`
	VerbByLang   map[string]string `json:"verbByLang,omitempty"`
	TargetExpr   string            `json:"targetExpr,omitempty"`
	PathExpr     string            `json:"pathExpr,omitempty"`
	DetailExpr   string            `json:"detailExpr,omitempty"`
	ExpandFields []ToolLineField   `json:"expandFields,omitempty"`
}

// ResolveVerb 按语言标签优先返回本地化动词（精确匹配 → 主语种前缀匹配 → 默认 Verb）。
func (r ToolLineRule) ResolveVerb(lang string) string {
	if len(r.VerbByLang) > 0 && lang != "" {
		if v, ok := r.VerbByLang[lang]; ok && v != "" {
			return v
		}
		if idx := strings.IndexByte(lang, '-'); idx > 0 {
			if v, ok := r.VerbByLang[lang[:idx]]; ok && v != "" {
				return v
			}
		}
	}
	return r.Verb
}

// Validate 校验工具行规则的工具名、别名、动词、多语映射、安全路径表达式与展开字段。
func (r ToolLineRule) Validate() error {
	if !isValidToolName(r.Tool) {
		return fmt.Errorf("invalid toolLine tool name %q", r.Tool)
	}
	if len(r.Aliases) > MaxToolLineAliases {
		return fmt.Errorf("toolLine %q: aliases exceed %d items", r.Tool, MaxToolLineAliases)
	}
	seenAliases := map[string]struct{}{r.Tool: {}}
	for i, alias := range r.Aliases {
		if !isValidToolName(alias) {
			return fmt.Errorf("toolLine %q: aliases[%d] invalid tool name %q", r.Tool, i, alias)
		}
		if _, dup := seenAliases[alias]; dup {
			return fmt.Errorf("toolLine %q: duplicate alias %q", r.Tool, alias)
		}
		seenAliases[alias] = struct{}{}
	}
	if !isValidLabel(r.Verb) {
		return fmt.Errorf("toolLine %q: invalid verb", r.Tool)
	}
	if len(r.VerbByLang) > MaxToolLineLangs {
		return fmt.Errorf("toolLine %q: verbByLang exceeds %d entries", r.Tool, MaxToolLineLangs)
	}
	for lang, verb := range r.VerbByLang {
		if !isValidLangTag(lang) {
			return fmt.Errorf("toolLine %q: invalid language tag %q", r.Tool, lang)
		}
		if !isValidLabel(verb) {
			return fmt.Errorf("toolLine %q: invalid verb for language %q", r.Tool, lang)
		}
	}
	for _, named := range []struct {
		name string
		expr string
	}{
		{"targetExpr", r.TargetExpr},
		{"pathExpr", r.PathExpr},
		{"detailExpr", r.DetailExpr},
	} {
		if named.expr != "" {
			if err := ValidateExpr(named.expr); err != nil {
				return fmt.Errorf("toolLine %q %s: %w", r.Tool, named.name, err)
			}
		}
	}
	if len(r.ExpandFields) > MaxToolLineExpandFields {
		return fmt.Errorf("toolLine %q: expandFields exceed %d items", r.Tool, MaxToolLineExpandFields)
	}
	for i, f := range r.ExpandFields {
		if err := f.Validate(); err != nil {
			return fmt.Errorf("toolLine %q expandFields[%d]: %w", r.Tool, i, err)
		}
	}
	return nil
}

// ValidateExpr 严格校验工具行表达式是否为安全点分路径（仅允许 args.* 或 details.*，深度 <= 6）。
// 严禁任何脚本语法、原型链保留段、空段、空白或注入字符。
func ValidateExpr(expr string) error {
	if expr == "" {
		return fmt.Errorf("expression must not be empty")
	}
	if len(expr) > MaxToolLineExprLen {
		return fmt.Errorf("expression exceeds %d bytes", MaxToolLineExprLen)
	}
	parts := strings.Split(expr, ".")
	if len(parts) < 2 {
		return fmt.Errorf("expression %q must include root scope and field path", expr)
	}
	if len(parts) > MaxToolLineExprDepth {
		return fmt.Errorf("expression %q depth %d exceeds limit %d", expr, len(parts), MaxToolLineExprDepth)
	}
	if parts[0] != "args" && parts[0] != "details" {
		return fmt.Errorf("expression %q root must be \"args\" or \"details\"", expr)
	}
	for i := 1; i < len(parts); i++ {
		if !isValidExprSegment(parts[i]) {
			return fmt.Errorf("expression %q has unsafe segment %q", expr, parts[i])
		}
	}
	return nil
}

// ResolveExpr 在零 IPC 前提下安全求值工具行点分路径表达式，将命中的标量值格式化为字符串返回。
// 表达式不合法、路径缺失、叶节点为空字符串/nil/容器对象时返回 ("", false)。
func ResolveExpr(expr string, args, details map[string]any) (string, bool) {
	if err := ValidateExpr(expr); err != nil {
		return "", false
	}
	parts := strings.Split(expr, ".")
	var cur any
	if parts[0] == "args" {
		if args == nil {
			return "", false
		}
		cur = args
	} else {
		if details == nil {
			return "", false
		}
		cur = details
	}
	for i := 1; i < len(parts); i++ {
		seg := parts[i]
		switch container := cur.(type) {
		case map[string]any:
			next, ok := container[seg]
			if !ok {
				return "", false
			}
			cur = next
		case []any:
			idx, ok := parseArrayIndex(seg, len(container))
			if !ok {
				return "", false
			}
			cur = container[idx]
		case []string:
			idx, ok := parseArrayIndex(seg, len(container))
			if !ok {
				return "", false
			}
			cur = container[idx]
		default:
			return "", false
		}
	}
	return formatExprScalar(cur)
}

func isValidExprSegment(seg string) bool {
	if len(seg) == 0 || len(seg) > MaxToolLineSegLen {
		return false
	}
	// 禁止原型链污染相关保留键。
	switch seg {
	case "__proto__", "prototype", "constructor":
		return false
	}
	// 允许非负整数数组下标段（0..999，禁前导零如 01）。
	if seg[0] >= '0' && seg[0] <= '9' {
		if len(seg) > 3 || (len(seg) > 1 && seg[0] == '0') {
			return false
		}
		for i := 1; i < len(seg); i++ {
			if seg[i] < '0' || seg[i] > '9' {
				return false
			}
		}
		return true
	}
	// 标识符段仅允许 [A-Za-z_][A-Za-z0-9_-]*。
	if !((seg[0] >= 'a' && seg[0] <= 'z') || (seg[0] >= 'A' && seg[0] <= 'Z') || seg[0] == '_') {
		return false
	}
	for i := 1; i < len(seg); i++ {
		c := seg[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func parseArrayIndex(seg string, length int) (int, bool) {
	if len(seg) == 0 || seg[0] < '0' || seg[0] > '9' {
		return 0, false
	}
	idx, err := strconv.Atoi(seg)
	if err != nil || idx < 0 || idx >= length {
		return 0, false
	}
	return idx, true
}

func formatExprScalar(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", false
	case string:
		if x == "" || !isValidText(x) {
			return "", false
		}
		return x, true
	case bool:
		return strconv.FormatBool(x), true
	case int:
		return strconv.Itoa(x), true
	case int32:
		return strconv.FormatInt(int64(x), 10), true
	case int64:
		return strconv.FormatInt(x, 10), true
	case uint:
		return strconv.FormatUint(uint64(x), 10), true
	case uint32:
		return strconv.FormatUint(uint64(x), 10), true
	case uint64:
		return strconv.FormatUint(x, 10), true
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return "", false
		}
		return strconv.FormatFloat(f, 'f', -1, 32), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return "", false
		}
		if math.Trunc(x) == x && x >= -9007199254740991 && x <= 9007199254740991 {
			return strconv.FormatInt(int64(x), 10), true
		}
		return strconv.FormatFloat(x, 'f', -1, 64), true
	case json.Number:
		s := x.String()
		if s == "" {
			return "", false
		}
		return s, true
	default:
		return "", false
	}
}

func isValidLangTag(s string) bool {
	if len(s) < 2 || len(s) > 16 {
		return false
	}
	if s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-'
		if !ok {
			return false
		}
	}
	return s[len(s)-1] != '-'
}
