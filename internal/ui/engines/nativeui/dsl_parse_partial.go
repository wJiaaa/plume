// dsl_parse_partial.go 从流式未闭合的 Chart.data/Table.rows 数组中提取已完成元素，并共享单份求值步数预算。
package nativeui

import (
	"encoding/json"
	"fmt"
	"strings"
)

func tryPartialArray(slice string, allowPartial bool, maxElems int, limitCode string) (PropValue, bool, error) {
	if !allowPartial || !strings.HasPrefix(strings.TrimSpace(slice), "[") {
		return PropValue{}, false, nil
	}
	arrStart := strings.IndexByte(slice, '[')
	elems, err := extractCompletedArrayElements(slice[arrStart:], maxElems, limitCode)
	if err != nil || len(elems) == 0 {
		return PropValue{}, false, err
	}
	return PropValue{Raw: elems}, true, nil
}

func hasPartialStreamData(node *Node) bool {
	if node == nil {
		return false
	}
	switch node.Type {
	case CompChart:
		pv, ok := node.Props["data"]
		if !ok {
			return false
		}
		return pv.IsEx || len(toSlice(pv.Raw)) > 0
	case CompTable:
		pv, ok := node.Props["rows"]
		if !ok {
			return false
		}
		return pv.IsEx || len(toSlice(pv.Raw)) > 0
	default:
		return false
	}
}

// extractCompletedArrayElements 从未闭合的 JSON/字面量数组前缀中提取已写完的顶级元素；
// 全部元素共享同一份 MaxEvalSteps 预算，步数耗尽后立即停止并返回已提取前缀。
func extractCompletedArrayElements(raw string, maxElems int, limitCode string) ([]any, error) {
	if len(raw) == 0 || raw[0] != '[' {
		return nil, nil
	}
	var out []any
	budget := newEvalBudget(MaxEvalSteps)
	depth := 0
	inQuote := byte(0)
	elemStart := 1
	for i := 1; i < len(raw); i++ {
		ch := raw[i]
		if inQuote != 0 {
			if ch == '\\' && i+1 < len(raw) {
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
		case '{', '[', '(':
			depth++
		case '}', ')', ']':
			if ch == ']' && depth == 0 {
				if v, ok := decodeCompletedElem(raw[elemStart:i], budget); ok {
					out = append(out, v)
					if len(out) > maxElems {
						return nil, fmt.Errorf("%s: exceeds %d elements", limitCode, maxElems)
					}
				}
				return out, nil
			}
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				if v, ok := decodeCompletedElem(raw[elemStart:i], budget); ok {
					out = append(out, v)
					if len(out) > maxElems {
						return nil, fmt.Errorf("%s: exceeds %d elements", limitCode, maxElems)
					}
				}
				if budget.exhausted() {
					return out, nil
				}
				elemStart = i + 1
			}
		}
	}
	return out, nil
}

func decodeCompletedElem(seg string, budget *evalBudget) (any, bool) {
	if budget.exhausted() {
		return nil, false
	}
	s := strings.TrimSpace(seg)
	if s == "" {
		return nil, false
	}
	if err := budget.spend(len(s)/8 + 1); err != nil {
		return nil, false
	}
	var v any
	if json.Unmarshal([]byte(s), &v) == nil {
		return v, true
	}
	if val, err := evalExprWithBudget(s, nil, budget, 0); err == nil {
		return val, true
	}
	return nil, false
}
