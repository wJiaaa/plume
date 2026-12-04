// skills_frontmatter.go 实现纯 Go 的 SKILL.md YAML Frontmatter 解析器，
// 支持单行键值、引号串、`|`/`>` 多行块、布尔值、嵌套块忽略与常见非法 YAML 语法检测。
package skills

import (
	"fmt"
	"strings"
)

// SkillFrontmatter 保存解析后的 SKILL.md 头部字段与正文。
type SkillFrontmatter struct {
	Values      map[string]any
	Body        string
	Unclosed    bool
	InvalidYAML string
}

// ParseSkillFrontmatter 解析 SKILL.md 顶部的 YAML frontmatter。
// 规则对齐旧版 Electron：
// - 去除 UTF-8 BOM 并统一换行符为 `\n`；
// - 开头为 `---\n` 但未找到闭合 `\n---` 时，返回 Unclosed=true 并将全文作为 Body；
// - 头部包含非法 YAML 语法（如未闭合引号/括号、Tab 缩进、无冒号顶层裸行）时返回 InvalidYAML。
func ParseSkillFrontmatter(raw string) SkillFrontmatter {
	text := strings.ReplaceAll(strings.TrimPrefix(raw, "\uFEFF"), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return SkillFrontmatter{Values: map[string]any{}, Body: text}
	}
	endRel := strings.Index(text[3:], "\n---")
	if endRel < 0 {
		return SkillFrontmatter{Values: map[string]any{}, Body: text, Unclosed: true}
	}
	end := 3 + endRel
	header := ""
	if end > 4 {
		header = text[4:end]
	}
	body := text[end+4:]
	if nl := strings.IndexByte(body, '\n'); nl >= 0 {
		body = body[nl+1:]
	} else {
		body = ""
	}
	body = strings.TrimLeft(body, "\n")

	vals, err := parseSimpleYAMLMap(header)
	if err != nil {
		return SkillFrontmatter{Values: map[string]any{}, Body: body, InvalidYAML: err.Error()}
	}
	return SkillFrontmatter{Values: vals, Body: body}
}

func parseSimpleYAMLMap(src string) (map[string]any, error) {
	out := make(map[string]any)
	if strings.TrimSpace(src) == "" {
		return out, nil
	}
	lines := strings.Split(src, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(line, "\t") {
			return nil, fmt.Errorf("line %d: tab indentation is not allowed in YAML", i+1)
		}
		// 跳过属于前一个顶层嵌套键的缩进行。
		if strings.HasPrefix(line, " ") {
			return nil, fmt.Errorf("line %d: unexpected indentation at top level", i+1)
		}

		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			return nil, fmt.Errorf("line %d: missing ':' in mapping entry", i+1)
		}
		key := strings.TrimSpace(line[:colon])
		if !isValidYAMLKey(key) {
			return nil, fmt.Errorf("line %d: invalid key %q", i+1, key)
		}
		rawVal := strings.TrimSpace(line[colon+1:])

		// 多行块标量 `|` / `>` / `|-` / `>-` / `|+` / `>+`。
		if isBlockScalarHeader(rawVal) {
			blockText, nextIdx, err := consumeBlockScalar(lines, i, rawVal)
			if err != nil {
				return nil, err
			}
			out[key] = blockText
			i = nextIdx
			continue
		}

		// 顶层空值后接缩进子映射或列表（例如 `metadata:\n  version: 2`）：校验缩进无 Tab 后忽略嵌套值。
		if rawVal == "" {
			nextIdx, err := consumeNestedBlock(lines, i)
			if err != nil {
				return nil, err
			}
			out[key] = ""
			i = nextIdx
			continue
		}

		val, err := parseYAMLScalar(rawVal, i+1)
		if err != nil {
			return nil, err
		}
		out[key] = val
	}
	return out, nil
}

func isValidYAMLKey(key string) bool {
	if key == "" {
		return false
	}
	for _, r := range key {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func isBlockScalarHeader(val string) bool {
	switch val {
	case "|", "|-", "|+", ">", ">-", ">+":
		return true
	default:
		return false
	}
}

func consumeBlockScalar(lines []string, start int, header string) (string, int, error) {
	var parts []string
	idx := start
	baseIndent := -1
	for idx+1 < len(lines) {
		next := lines[idx+1]
		if strings.TrimSpace(next) == "" {
			parts = append(parts, "")
			idx++
			continue
		}
		if strings.HasPrefix(next, "\t") {
			return "", idx, fmt.Errorf("line %d: tab indentation in block scalar", idx+2)
		}
		indent := countLeadingSpaces(next)
		if indent == 0 {
			break
		}
		if baseIndent < 0 {
			baseIndent = indent
		}
		cut := baseIndent
		if cut > indent {
			cut = indent
		}
		parts = append(parts, next[cut:])
		idx++
	}
	for len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}

	var joined string
	if strings.HasPrefix(header, "|") {
		joined = strings.Join(parts, "\n")
	} else {
		var folded []string
		for _, p := range parts {
			if p == "" {
				folded = append(folded, "\n")
			} else {
				folded = append(folded, strings.TrimSpace(p))
			}
		}
		joined = strings.TrimSpace(strings.Join(folded, " "))
		joined = strings.ReplaceAll(joined, " \n ", "\n")
	}
	if !strings.HasSuffix(header, "-") && joined != "" {
		joined += "\n"
	}
	return joined, idx, nil
}

func consumeNestedBlock(lines []string, start int) (int, error) {
	idx := start
	for idx+1 < len(lines) {
		next := lines[idx+1]
		if strings.TrimSpace(next) == "" {
			idx++
			continue
		}
		if strings.HasPrefix(next, "\t") {
			return idx, fmt.Errorf("line %d: tab indentation in nested YAML block", idx+2)
		}
		if countLeadingSpaces(next) == 0 {
			break
		}
		idx++
	}
	return idx, nil
}

func parseYAMLScalar(raw string, lineNo int) (any, error) {
	if strings.HasPrefix(raw, `"`) {
		if len(raw) < 2 || !strings.HasSuffix(raw, `"`) || isEscapedQuoteEnd(raw) {
			return nil, fmt.Errorf("line %d: unclosed double-quoted string", lineNo)
		}
		inner := raw[1 : len(raw)-1]
		inner = strings.ReplaceAll(inner, `\"`, `"`)
		inner = strings.ReplaceAll(inner, `\n`, "\n")
		inner = strings.ReplaceAll(inner, `\t`, "\t")
		inner = strings.ReplaceAll(inner, `\\`, `\`)
		return inner, nil
	}
	if strings.HasPrefix(raw, "'") {
		if len(raw) < 2 || !strings.HasSuffix(raw, "'") {
			return nil, fmt.Errorf("line %d: unclosed single-quoted string", lineNo)
		}
		return strings.ReplaceAll(raw[1:len(raw)-1], "''", "'"), nil
	}
	if strings.HasPrefix(raw, "[") || strings.HasPrefix(raw, "{") {
		if err := validateBalancedFlow(raw, lineNo); err != nil {
			return nil, err
		}
		return raw, nil
	}

	cleaned := stripYAMLInlineComment(raw)
	switch strings.ToLower(cleaned) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "null", "~":
		return nil, nil
	default:
		return cleaned, nil
	}
}

func validateBalancedFlow(raw string, lineNo int) error {
	var stack []byte
	var quote byte
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if quote != 0 {
			if ch == '\\' && quote == '"' && i+1 < len(raw) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
		case '[', '{':
			stack = append(stack, ch)
		case ']':
			if len(stack) == 0 || stack[len(stack)-1] != '[' {
				return fmt.Errorf("line %d: mismatched ']'", lineNo)
			}
			stack = stack[:len(stack)-1]
		case '}':
			if len(stack) == 0 || stack[len(stack)-1] != '{' {
				return fmt.Errorf("line %d: mismatched '}'", lineNo)
			}
			stack = stack[:len(stack)-1]
		}
	}
	if quote != 0 {
		return fmt.Errorf("line %d: unclosed quote in flow collection", lineNo)
	}
	if len(stack) > 0 {
		return fmt.Errorf("line %d: unclosed %q in flow collection", lineNo, stack[len(stack)-1])
	}
	return nil
}

func isEscapedQuoteEnd(raw string) bool {
	slashes := 0
	for i := len(raw) - 2; i >= 1 && raw[i] == '\\'; i-- {
		slashes++
	}
	return slashes%2 == 1
}

func stripYAMLInlineComment(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '#' && i > 0 && (s[i-1] == ' ' || s[i-1] == '\t') {
			return strings.TrimSpace(s[:i])
		}
	}
	return strings.TrimSpace(s)
}

func countLeadingSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

func frontmatterString(vals map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := vals[k]; ok {
			if s, ok := v.(string); ok {
				return s
			}
		}
	}
	return ""
}

func frontmatterBool(vals map[string]any, keys ...string) bool {
	for _, k := range keys {
		if v, ok := vals[k]; ok {
			if b, ok := v.(bool); ok {
				return b
			}
			return false
		}
	}
	return false
}
