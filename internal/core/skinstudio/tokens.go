// tokens.go 实现换肤工坊细粒度 SkinToken 白名单与安全 CSS 值校验（拒绝 root-image 与注入字符）。
package skinstudio

import (
	"regexp"
	"strconv"
	"strings"
)

var colorSkinTokens = []string{
	"bg", "fg", "accent", "shell", "root", "accent-dim", "sidebar",
	"card", "card-hover", "elevated", "input", "float", "knob", "shade", "window-tint",
	"line", "line-soft", "line-float",
	"ink", "ink-muted", "ink-faint",
	"ok", "danger", "warning", "violet",
	"chart-2", "chart-3", "chart-4", "chart-5", "chart-6",
	"on-accent",
	"code-bg", "code-fg", "inline-code-bg", "inline-code-fg", "inline-code-ring",
	"diff-add", "diff-remove",
	"syntax-keyword", "syntax-string", "syntax-number", "syntax-comment",
	"syntax-function", "syntax-type", "syntax-variable", "syntax-operator",
	"syntax-punctuation", "syntax-tag", "syntax-attribute",
}

var radiusSkinTokens = []string{"radius-panel", "radius-field", "radius-item", "radius-menu"}
var fontSizeSkinTokens = []string{"ui-size", "code-size"}
var fontFamilySkinTokens = []string{"font-sans", "font-mono"}
var otherSkinTokens = []string{"contrast", "code-line-height", "code-tracking"}

// StudioSkinTokens 是换肤工坊允许覆写的全部安全 SkinToken 名称列表（不含 root-image）。
var StudioSkinTokens = func() []string {
	all := make([]string, 0, len(colorSkinTokens)+len(otherSkinTokens)+len(radiusSkinTokens)+len(fontSizeSkinTokens)+len(fontFamilySkinTokens))
	all = append(all, colorSkinTokens...)
	all = append(all, otherSkinTokens...)
	all = append(all, radiusSkinTokens...)
	all = append(all, fontSizeSkinTokens...)
	all = append(all, fontFamilySkinTokens...)
	return all
}()

var (
	colorTokenSet      = makeStringSet(colorSkinTokens)
	radiusTokenSet     = makeStringSet(radiusSkinTokens)
	fontSizeTokenSet   = makeStringSet(fontSizeSkinTokens)
	fontFamilyTokenSet = makeStringSet(fontFamilySkinTokens)
	studioTokenSet     = makeStringSet(StudioSkinTokens)
)

const maxTokenValueLength = 240

var (
	reHexColor        = regexp.MustCompile(`^(?i:#[\da-f]{3}|#[\da-f]{4}|#[\da-f]{6}|#[\da-f]{8})$`)
	reVarColor        = regexp.MustCompile(`^var\(\s*--plume-([a-z0-9-]+)\s*\)$`)
	reColorMixMethod  = regexp.MustCompile(`^(?i:in\s+(?:srgb|srgb-linear|display-p3|a98-rgb|prophoto-rgb|rec2020|lab|oklab|xyz|xyz-d50|xyz-d65|(?:hsl|hwb|lch|oklch)(?:\s+(?:shorter|longer|increasing|decreasing)\s+hue)?))$`)
	reColorFn         = regexp.MustCompile(`^([a-zA-Z]+)\(([^()]+)\)$`)
	reColorSpace      = regexp.MustCompile(`^([a-zA-Z0-9-]+)\s+(.+)$`)
	reColorArgPart    = regexp.MustCompile(`^(?:none|[+-]?(?:\d+(?:\.\d+)?|\.\d+)(?:%|deg|rad|grad|turn)?)$`)
	rePercentage      = regexp.MustCompile(`^(?:\d+(?:\.\d+)?|\.\d+)%$`)
	reNumberOnly      = regexp.MustCompile(`^(?:\d+(?:\.\d+)?|\.\d+)$`)
	reTrackingValue   = regexp.MustCompile(`^(-?(?:\d+(?:\.\d+)?|\.\d+))(em|px)$`)
	reRadiusValue     = regexp.MustCompile(`^((?:\d+(?:\.\d+)?|\.\d+))(px|rem|em)$`)
	reFontSizeValue   = regexp.MustCompile(`^((?:\d+(?:\.\d+)?|\.\d+))px$`)
	reFontIdent       = regexp.MustCompile(`^[A-Za-z0-9_-]+(?:\s+[A-Za-z0-9_-]+)*$`)
	reFontDoubleQuote = regexp.MustCompile(`^"[^"\\;{}()\r\n]{1,80}"$`)
	reFontSingleQuote = regexp.MustCompile(`^'[^'\\;{}()\r\n]{1,80}'$`)
)

var (
	colorKeywords = makeStringSet([]string{"transparent", "currentcolor"})
	colorFuncs    = makeStringSet([]string{"rgb", "rgba", "hsl", "hsla", "hwb", "lab", "lch", "oklab", "oklch"})
	colorSpaces   = makeStringSet([]string{"srgb", "srgb-linear", "display-p3", "a98-rgb", "prophoto-rgb", "rec2020", "xyz", "xyz-d50", "xyz-d65"})
)

func makeStringSet(items []string) map[string]struct{} {
	out := make(map[string]struct{}, len(items))
	for _, item := range items {
		out[item] = struct{}{}
	}
	return out
}

func hasForbiddenCSS(value string) bool {
	if strings.Contains(value, "/*") || strings.Contains(value, "*/") {
		return true
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f || r == ';' || r == '{' || r == '}' || r == '\\' {
			return true
		}
	}
	return false
}

func splitTopLevel(input string, sep byte) ([]string, bool) {
	var parts []string
	depth := 0
	start := 0
	for i := 0; i < len(input); i++ {
		ch := input[i]
		switch {
		case ch == '(':
			depth++
		case ch == ')':
			depth--
			if depth < 0 {
				return nil, false
			}
		case depth == 0 && sep == ',' && ch == ',':
			parts = append(parts, strings.TrimSpace(input[start:i]))
			start = i + 1
		case depth == 0 && sep == ' ' && (ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r'):
			if seg := strings.TrimSpace(input[start:i]); seg != "" {
				parts = append(parts, seg)
			}
			start = i + 1
		}
	}
	if depth != 0 {
		return nil, false
	}
	tail := strings.TrimSpace(input[start:])
	if sep == ',' {
		parts = append(parts, tail)
	} else if tail != "" {
		parts = append(parts, tail)
	}
	return parts, true
}

func isSafeColorArgs(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	slashParts := strings.Split(trimmed, "/")
	if len(slashParts) > 2 {
		return false
	}
	before := strings.TrimSpace(slashParts[0])
	if before == "" {
		return false
	}
	if len(slashParts) == 2 {
		alpha := strings.TrimSpace(slashParts[1])
		if alpha == "" || !reColorArgPart.MatchString(alpha) {
			return false
		}
	}
	var tokens []string
	if strings.Contains(before, ",") {
		for _, p := range strings.Split(before, ",") {
			tokens = append(tokens, strings.TrimSpace(p))
		}
	} else {
		tokens = strings.Fields(before)
	}
	if len(tokens) < 3 || len(tokens) > 4 {
		return false
	}
	for _, tok := range tokens {
		if !reColorArgPart.MatchString(tok) {
			return false
		}
	}
	return true
}

func isSafeColorMixStop(stop string, depth int) bool {
	if stop == "" {
		return false
	}
	if isSafeColorValue(stop, depth) {
		return true
	}
	parts, ok := splitTopLevel(stop, ' ')
	if !ok || len(parts) != 2 {
		return false
	}
	if rePercentage.MatchString(parts[1]) {
		pct, err := strconv.ParseFloat(strings.TrimSuffix(parts[1], "%"), 64)
		return err == nil && pct >= 0 && pct <= 100 && isSafeColorValue(parts[0], depth)
	}
	if rePercentage.MatchString(parts[0]) {
		pct, err := strconv.ParseFloat(strings.TrimSuffix(parts[0], "%"), 64)
		return err == nil && pct >= 0 && pct <= 100 && isSafeColorValue(parts[1], depth)
	}
	return false
}

func isSafeColorValue(raw string, depth int) bool {
	if depth > 3 {
		return false
	}
	value := strings.TrimSpace(raw)
	if value == "" {
		return false
	}
	if reHexColor.MatchString(value) {
		return true
	}
	if _, ok := colorKeywords[strings.ToLower(value)]; ok {
		return true
	}
	if m := reVarColor.FindStringSubmatch(value); m != nil {
		_, ok := colorTokenSet[m[1]]
		return ok
	}
	lower := strings.ToLower(value)
	if strings.HasPrefix(lower, "color-mix(") && strings.HasSuffix(value, ")") {
		inner := strings.TrimSpace(value[len("color-mix(") : len(value)-1])
		args, ok := splitTopLevel(inner, ',')
		if !ok || len(args) != 3 {
			return false
		}
		return reColorMixMethod.MatchString(args[0]) &&
			isSafeColorMixStop(args[1], depth+1) &&
			isSafeColorMixStop(args[2], depth+1)
	}
	m := reColorFn.FindStringSubmatch(value)
	if m == nil {
		return false
	}
	name := strings.ToLower(m[1])
	body := strings.TrimSpace(m[2])
	if name == "color" {
		sm := reColorSpace.FindStringSubmatch(body)
		if sm == nil {
			return false
		}
		if _, ok := colorSpaces[strings.ToLower(sm[1])]; !ok {
			return false
		}
		return isSafeColorArgs(sm[2])
	}
	if _, ok := colorFuncs[name]; !ok {
		return false
	}
	return isSafeColorArgs(body)
}

func isSafeFontFamily(value string) bool {
	items := strings.Split(value, ",")
	if len(items) == 0 || len(items) > 20 {
		return false
	}
	for _, item := range items {
		t := strings.TrimSpace(item)
		if !reFontDoubleQuote.MatchString(t) && !reFontSingleQuote.MatchString(t) && !reFontIdent.MatchString(t) {
			return false
		}
	}
	return true
}

// IsValidTokenValue 检验单个 SkinToken 及其取值是否落在白名单和安全语法范围内。
func IsValidTokenValue(token, value string) bool {
	if value == "" || len(value) > maxTokenValueLength || hasForbiddenCSS(value) {
		return false
	}
	if _, ok := colorTokenSet[token]; ok {
		return isSafeColorValue(value, 0)
	}
	switch token {
	case "contrast":
		if !reNumberOnly.MatchString(value) {
			return false
		}
		v, err := strconv.ParseFloat(value, 64)
		return err == nil && v >= 0 && v <= 1
	case "code-line-height":
		if !reNumberOnly.MatchString(value) {
			return false
		}
		v, err := strconv.ParseFloat(value, 64)
		return err == nil && v >= 1 && v <= 3
	case "code-tracking":
		if value == "0" {
			return true
		}
		m := reTrackingValue.FindStringSubmatch(value)
		if m == nil {
			return false
		}
		v, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			return false
		}
		if m[2] == "em" {
			return v >= -0.2 && v <= 0.5
		}
		return v >= -4 && v <= 8
	}
	if _, ok := radiusTokenSet[token]; ok {
		if value == "0" {
			return true
		}
		m := reRadiusValue.FindStringSubmatch(value)
		if m == nil {
			return false
		}
		v, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			return false
		}
		if m[2] == "px" {
			return v >= 0 && v <= 64
		}
		return v >= 0 && v <= 4
	}
	if _, ok := fontSizeTokenSet[token]; ok {
		m := reFontSizeValue.FindStringSubmatch(value)
		if m == nil {
			return false
		}
		v, err := strconv.ParseFloat(m[1], 64)
		return err == nil && v >= 10 && v <= 24
	}
	if _, ok := fontFamilyTokenSet[token]; ok {
		return isSafeFontFamily(value)
	}
	return false
}

// ParseTokenOverrides 解析并校验可选的 tokens 覆写表。
func ParseTokenOverrides(value any) (map[string]string, error) {
	if value == nil {
		return nil, newCodeError(ErrInvalidTokens, nil)
	}
	raw, ok := value.(map[string]any)
	if !ok {
		return nil, newCodeError(ErrInvalidTokens, nil)
	}
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(raw))
	for key, rawVal := range raw {
		if _, allowed := studioTokenSet[key]; !allowed {
			return nil, newCodeError(ErrInvalidTokens, nil)
		}
		str, ok := rawVal.(string)
		if !ok {
			return nil, newCodeError(ErrInvalidTokens, nil)
		}
		trimmed := strings.TrimSpace(str)
		if !IsValidTokenValue(key, trimmed) {
			return nil, newCodeError(ErrInvalidTokens, nil)
		}
		out[key] = trimmed
	}
	return out, nil
}
