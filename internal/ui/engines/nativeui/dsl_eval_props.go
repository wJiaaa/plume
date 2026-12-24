// dsl_eval_props.go 实现组件数据门限校验、属性值求值与模板 {expr} 平衡插值。
package nativeui

import (
	"encoding/json"
	"fmt"
	"strings"
)

func validateComponentLimits(n *ResolvedNode) error {
	switch n.Type {
	case CompTable:
		cols := extractTableColumns(n.Props["columns"])
		rows := toSlice(n.Props["rows"])
		if len(cols) > MaxTableCols {
			return fmt.Errorf("limit_table_cols: table has %d columns, exceeds hard limit of %d", len(cols), MaxTableCols)
		}
		if len(rows) > MaxTableRows {
			return fmt.Errorf("limit_table_rows: table has %d rows, exceeds hard limit of %d", len(rows), MaxTableRows)
		}
		for _, r := range rows {
			if m, ok := r.(map[string]any); ok && len(m) > MaxTableCols {
				return fmt.Errorf("limit_table_cols: table row has %d fields, exceeds hard limit of %d", len(m), MaxTableCols)
			}
			if arr, ok := r.([]any); ok && len(arr) > MaxTableCols {
				return fmt.Errorf("limit_table_cols: table row has %d cells, exceeds hard limit of %d", len(arr), MaxTableCols)
			}
		}
	case CompChart:
		data := toSlice(n.Props["data"])
		if len(data) > MaxChartPoints {
			return fmt.Errorf("limit_chart_points: chart has %d points, exceeds hard limit of %d", len(data), MaxChartPoints)
		}
		series := extractSeriesKeys(n.Props["y"])
		if len(series) > MaxChartSeries {
			return fmt.Errorf("limit_chart_series: chart has %d series, exceeds hard limit of %d", len(series), MaxChartSeries)
		}
	case CompSelect, CompChoice:
		if opts := toSlice(n.Props["options"]); len(opts) > MaxEachItems {
			return fmt.Errorf("limit_options: <%s> has %d options, exceeds hard limit of %d", n.Type, len(opts), MaxEachItems)
		}
	}
	return nil
}

func propRawString(pv PropValue) string {
	if pv.IsEx {
		return "{" + pv.Expr + "}"
	}
	return formatAny(pv.Raw)
}

func evalPropValueWithBudget(pv PropValue, scope map[string]any, budget *evalBudget, truncOpen bool) (any, error) {
	if !pv.IsEx {
		if s, ok := pv.Raw.(string); ok {
			t := strings.TrimSpace(s)
			if strings.HasPrefix(t, "[") || strings.HasPrefix(t, "{") {
				if err := budget.spend(len(t)/8 + 1); err != nil {
					return nil, err
				}
				var decoded any
				if json.Unmarshal([]byte(t), &decoded) == nil {
					return decoded, nil
				}
			}
			return interpolateWithBudget(s, scope, budget, truncOpen)
		}
		return pv.Raw, nil
	}
	return evalExprWithBudget(pv.Expr, scope, budget, 0)
}

// Interpolate 将字符串中的 {expr} 占位符替换为白名单安全求值结果。
func Interpolate(tpl string, scope map[string]any) string {
	res, err := interpolateWithBudget(tpl, scope, newEvalBudget(MaxEvalSteps), false)
	if err != nil {
		return tpl
	}
	return res
}

func interpolateWithBudget(tpl string, scope map[string]any, budget *evalBudget, truncOpen bool) (string, error) {
	err := budget.spendBytes(len(tpl))
	if !strings.Contains(tpl, "{") {
		return tpl, nil
	}
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.Grow(len(tpl))
	for i := 0; i < len(tpl); {
		if tpl[i] != '{' {
			out.WriteByte(tpl[i])
			i++
			continue
		}
		// 使用 scanBalanced 跳过字符串内引号及嵌套花括号；流式未闭合时截断余串避免露出半截公式。
		inner, next, err := scanBalanced(tpl, i, '{', '}')
		if err != nil {
			if !truncOpen {
				out.WriteString(tpl[i:])
			}
			break
		}
		expr := strings.TrimSpace(inner)
		if expr == "" {
			out.WriteString("{}")
			i = next
			continue
		}
		val, err := evalExprWithBudget(expr, scope, budget, 0)
		if err != nil {
			return "", err
		}
		if val != nil {
			s, err := formatAnyWithBudget(val, budget)
			if err != nil {
				return "", err
			}
			if out.Len()+len(s) > maxExprStringBytes {
				return "", fmt.Errorf("expr_string_limit: interpolated text exceeds %d bytes", maxExprStringBytes)
			}
			out.WriteString(s)
		}
		i = next
	}
	return out.String(), nil
}

type tabDefaultFrame struct {
	cur    int
	active int
}

func newTabDefaultFrame(tabsRN *ResolvedNode, children []*Node) *tabDefaultFrame {
	defaultID := propString(tabsRN.Props, "default", "value")
	active := 0
	if defaultID != "" {
		tabIdx := 0
		for _, ch := range children {
			if ch == nil || ch.Type != CompTab {
				continue
			}
			id := strings.TrimSpace(propRawString(ch.Props["id"]))
			if id == "" {
				id = strings.TrimSpace(propRawString(ch.Props["name"]))
			}
			if id == "" {
				id = fmt.Sprintf("tab-%d", tabIdx)
			}
			if id == defaultID {
				active = tabIdx
				break
			}
			tabIdx++
		}
	}
	return &tabDefaultFrame{active: active}
}
