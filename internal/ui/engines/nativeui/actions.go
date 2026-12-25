// actions.go 实现 Button 的本地安全动作脚本解析与原子执行（分号隔开的赋值与 reset()）。
package nativeui

import (
	"fmt"
	"strings"
)

func cloneScopeMap(src map[string]any) map[string]any {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// mergeChartRefs 将当前作用域内已登记的命名图表引用补进按钮私有 CalcScope，
// 避免污染共享 calcScope 或写入持久化表单值 merged。
func mergeChartRefs(calcScope, scope map[string]any, chartNames map[string]bool) map[string]any {
	out := cloneScopeMap(calcScope)
	for name := range chartNames {
		if val, ok := scope[name]; ok {
			if out == nil {
				out = make(map[string]any, len(chartNames))
			}
			out[name] = val
		}
	}
	return out
}

// ExecuteAction 解析并原子执行 <Button do="..."> 本地动作脚本，返回是否产生实际状态变更。
// 单次最多执行 MaxActionStmts 条语句、共享 MaxEvalSteps 步数预算、总状态变量不超过 MaxStateVars；
// 任意语句校验或求值失败时直接返回错误，不写入半截脏状态。
func ExecuteAction(
	script string,
	st *BlockState,
	dataScope, localScope, calcScope map[string]any,
) (bool, error) {
	if st == nil || strings.TrimSpace(script) == "" {
		return false, nil
	}
	st.ensureMaps()
	stmts, err := splitActionStatements(script)
	if err != nil {
		return false, err
	}
	if len(stmts) == 0 {
		return false, nil
	}
	if len(stmts) > MaxActionStmts {
		return false, fmt.Errorf("limit_action_stmts: action exceeds %d statements", MaxActionStmts)
	}

	nextValues := cloneScopeMap(st.Values)
	if nextValues == nil {
		nextValues = map[string]any{}
	}
	evalScope := buildActionScope(dataScope, st.defaults, nextValues, calcScope, localScope)
	budget := newEvalBudget(MaxEvalSteps)
	changed := false

	for _, stmt := range stmts {
		if isResetCall(stmt) {
			if len(nextValues) > 0 {
				changed = true
			}
			nextValues = map[string]any{}
			evalScope = buildActionScope(dataScope, st.defaults, nextValues, calcScope, localScope)
			continue
		}
		target, rhs, err := splitAssignment(stmt)
		if err != nil {
			return false, err
		}
		if err := validateActionTarget(target, st.defaults, nextValues, calcScope); err != nil {
			return false, err
		}
		val, err := evalExprWithBudget(rhs, evalScope, budget, 0)
		if err != nil {
			return false, fmt.Errorf("action_eval on %q: %w", target, err)
		}
		if err := checkValueSize(val, budget); err != nil {
			return false, fmt.Errorf("action_eval on %q: %w", target, err)
		}
		prev, existed := nextValues[target]
		if !existed || !equalAny(prev, val) {
			changed = true
		}
		nextValues[target] = val
		evalScope[target] = val
	}

	if !changed {
		return false, nil
	}
	st.Values = nextValues
	st.Dirty = true
	st.bumpRev()
	return true, nil
}

func buildActionScope(
	dataScope, defaults, values, calcScope, localScope map[string]any,
) map[string]any {
	size := len(dataScope) + len(defaults) + len(values) + len(calcScope) + len(localScope)
	out := make(map[string]any, size)
	for _, m := range []map[string]any{dataScope, defaults, values, calcScope, localScope} {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func splitActionStatements(script string) ([]string, error) {
	var out []string
	depthParen, depthBracket, depthBrace := 0, 0, 0
	inQuote := byte(0)
	start := 0
	for i := 0; i < len(script); i++ {
		ch := script[i]
		if inQuote != 0 {
			if ch == '\\' && i+1 < len(script) {
				i++
				continue
			}
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			inQuote = ch
		case '(':
			depthParen++
		case ')':
			if depthParen > 0 {
				depthParen--
			}
		case '[':
			depthBracket++
		case ']':
			if depthBracket > 0 {
				depthBracket--
			}
		case '{':
			depthBrace++
		case '}':
			if depthBrace > 0 {
				depthBrace--
			}
		case ';':
			if depthParen == 0 && depthBracket == 0 && depthBrace == 0 {
				if seg := strings.TrimSpace(script[start:i]); seg != "" {
					out = append(out, seg)
				}
				start = i + 1
			}
		}
	}
	if inQuote != 0 {
		return nil, fmt.Errorf("action_syntax: unclosed string literal")
	}
	if seg := strings.TrimSpace(script[start:]); seg != "" {
		out = append(out, seg)
	}
	return out, nil
}

func isResetCall(stmt string) bool {
	s := strings.TrimSpace(stmt)
	if !strings.HasPrefix(s, "reset") {
		return false
	}
	rest := strings.TrimSpace(s[len("reset"):])
	if !strings.HasPrefix(rest, "(") || !strings.HasSuffix(rest, ")") {
		return false
	}
	return strings.TrimSpace(rest[1:len(rest)-1]) == ""
}

func splitAssignment(stmt string) (target, rhs string, err error) {
	depthParen, depthBracket, depthBrace := 0, 0, 0
	inQuote := byte(0)
	eqIdx := -1
	for i := 0; i < len(stmt); i++ {
		ch := stmt[i]
		if inQuote != 0 {
			if ch == '\\' && i+1 < len(stmt) {
				i++
				continue
			}
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			inQuote = ch
		case '(':
			depthParen++
		case ')':
			if depthParen > 0 {
				depthParen--
			}
		case '[':
			depthBracket++
		case ']':
			if depthBracket > 0 {
				depthBracket--
			}
		case '{':
			depthBrace++
		case '}':
			if depthBrace > 0 {
				depthBrace--
			}
		case '=':
			if depthParen != 0 || depthBracket != 0 || depthBrace != 0 {
				continue
			}
			var prev, next byte
			if i > 0 {
				prev = stmt[i-1]
			}
			if i+1 < len(stmt) {
				next = stmt[i+1]
			}
			if prev == '=' || prev == '!' || prev == '<' || prev == '>' || next == '=' {
				continue
			}
			eqIdx = i
		}
		if eqIdx >= 0 {
			break
		}
	}
	if eqIdx <= 0 {
		return "", "", fmt.Errorf("action_syntax: invalid statement %q", stmt)
	}
	target = strings.TrimSpace(stmt[:eqIdx])
	rhs = strings.TrimSpace(stmt[eqIdx+1:])
	if target == "" || rhs == "" {
		return "", "", fmt.Errorf("action_syntax: invalid assignment %q", stmt)
	}
	return target, rhs, nil
}

func validateActionTarget(target string, defaults, values, calcScope map[string]any) error {
	if !isSimpleActionIdent(target) {
		return fmt.Errorf("action_syntax: invalid variable name %q", target)
	}
	if target == "true" || target == "false" || target == "null" || target == "nil" {
		return fmt.Errorf("action_syntax: reserved identifier %q", target)
	}
	if isForbiddenPropName(target) {
		return fmt.Errorf("unsafe_prop: variable %q is forbidden", target)
	}
	if _, ok := defaults[target]; ok {
		return nil
	}
	if _, ok := values[target]; ok {
		return nil
	}
	total := len(defaults)
	for k := range values {
		if _, ok := defaults[k]; !ok {
			total++
		}
	}
	for k := range calcScope {
		if _, ok := defaults[k]; ok {
			continue
		}
		if _, ok := values[k]; ok {
			continue
		}
		total++
	}
	if total+1 > MaxStateVars {
		return fmt.Errorf("limit_state_vars: state variables exceed hard limit of %d", MaxStateVars)
	}
	return nil
}

func isSimpleActionIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		isLetter := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_'
		isDigit := ch >= '0' && ch <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit {
			return false
		}
	}
	return true
}
