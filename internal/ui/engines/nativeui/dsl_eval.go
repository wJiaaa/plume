// dsl_eval.go 实现 Each 展开、模板插值与四大硬门限（200/4000/500x30/500x6）全树校验。
package nativeui

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ResolveAndValidate 解析源码并基于当前表单值完成安全求值、Each 展开与 4 大硬门限全量校验；
// 任一门限越界均直接返回错误与结构化诊断，整块退回源码绝不截断。
func ResolveAndValidate(src string, values map[string]any) ([]*ResolvedNode, *Diagnostic, error) {
	blk, err := Parse(src)
	if err != nil {
		return nil, &Diagnostic{Code: "parse_error", Message: err.Error()}, err
	}
	scope := make(map[string]any, len(blk.Data)+len(values))
	for k, v := range blk.Data {
		scope[k] = v
	}
	for k, v := range values {
		scope[k] = v
	}
	nodeCount := 0
	roots, err := expandNodes(blk.Roots, scope, &nodeCount, 0)
	if err != nil {
		return nil, &Diagnostic{Code: "validation_error", Message: err.Error()}, err
	}
	return roots, nil, nil
}

func expandNodes(nodes []*Node, scope map[string]any, count *int, depth int) ([]*ResolvedNode, error) {
	if depth > MaxNestDepth {
		return nil, fmt.Errorf("max_depth: nesting exceeds %d", MaxNestDepth)
	}
	out := make([]*ResolvedNode, 0, len(nodes))
	for _, n := range nodes {
		if n.Type == CompEach {
			expanded, err := expandEachNode(n, scope, count, depth)
			if err != nil {
				return nil, err
			}
			out = append(out, expanded...)
			continue
		}
		*count++
		if *count > MaxTotalNodes {
			return nil, fmt.Errorf("limit_nodes: expanded block exceeds hard limit of %d nodes", MaxTotalNodes)
		}
		txt, err := interpolateStrict(n.Text, scope)
		if err != nil {
			return nil, fmt.Errorf("eval_error on <%s> text: %w", n.Type, err)
		}
		rn := &ResolvedNode{
			Type:  n.Type,
			Props: make(map[string]any, len(n.Props)),
			Text:  txt,
		}
		for k, pv := range n.Props {
			if k == "send" {
				rn.Props[k] = propRawString(pv)
				continue
			}
			val, err := evalPropValue(pv, scope)
			if err != nil {
				return nil, fmt.Errorf("eval_error on <%s %s>: %w", n.Type, k, err)
			}
			rn.Props[k] = val
		}
		if err := validateComponentLimits(rn); err != nil {
			return nil, err
		}
		if len(n.Children) > 0 {
			kids, err := expandNodes(n.Children, scope, count, depth+1)
			if err != nil {
				return nil, err
			}
			rn.Children = kids
		}
		out = append(out, rn)
	}
	return out, nil
}

func expandEachNode(n *Node, scope map[string]any, count *int, depth int) ([]*ResolvedNode, error) {
	itemsProp, ok := n.Props["items"]
	if !ok {
		itemsProp, ok = n.Props["of"]
	}
	if !ok {
		return nil, fmt.Errorf("each_missing_items: <Each> requires items attribute")
	}
	val, err := evalPropValue(itemsProp, scope)
	if err != nil {
		return nil, fmt.Errorf("each_eval: %w", err)
	}
	items := toSlice(val)
	if len(items) > MaxEachItems {
		return nil, fmt.Errorf("limit_each: <Each> has %d items, exceeds hard limit of %d", len(items), MaxEachItems)
	}
	alias := "item"
	if asProp, ok := n.Props["as"]; ok {
		if s := strings.TrimSpace(propRawString(asProp)); s != "" {
			alias = s
		}
	}
	idxName := "index"
	if idxProp, ok := n.Props["index"]; ok {
		if s := strings.TrimSpace(propRawString(idxProp)); s != "" {
			idxName = s
		}
	}
	var out []*ResolvedNode
	for i, it := range items {
		childScope := make(map[string]any, len(scope)+2)
		for k, v := range scope {
			childScope[k] = v
		}
		childScope[alias] = it
		childScope[idxName] = float64(i)
		kids, err := expandNodes(n.Children, childScope, count, depth+1)
		if err != nil {
			return nil, err
		}
		out = append(out, kids...)
	}
	return out, nil
}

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
	}
	return nil
}

func propRawString(pv PropValue) string {
	if pv.IsEx {
		return "{" + pv.Expr + "}"
	}
	return formatAny(pv.Raw)
}

func evalPropValue(pv PropValue, scope map[string]any) (any, error) {
	if !pv.IsEx {
		if s, ok := pv.Raw.(string); ok {
			t := strings.TrimSpace(s)
			if strings.HasPrefix(t, "[") || strings.HasPrefix(t, "{") {
				var decoded any
				if json.Unmarshal([]byte(t), &decoded) == nil {
					return decoded, nil
				}
			}
			return interpolateStrict(s, scope)
		}
		return pv.Raw, nil
	}
	return EvalExpr(pv.Expr, scope)
}

// Interpolate 将字符串中的 {expr} 占位符替换为白名单安全求值结果。
func Interpolate(tpl string, scope map[string]any) string {
	res, err := interpolateStrict(tpl, scope)
	if err != nil {
		return tpl
	}
	return res
}

func interpolateStrict(tpl string, scope map[string]any) (string, error) {
	if !strings.Contains(tpl, "{") {
		return tpl, nil
	}
	var out strings.Builder
	out.Grow(len(tpl))
	for i := 0; i < len(tpl); {
		if tpl[i] != '{' {
			out.WriteByte(tpl[i])
			i++
			continue
		}
		end := strings.IndexByte(tpl[i+1:], '}')
		if end < 0 {
			out.WriteString(tpl[i:])
			break
		}
		expr := strings.TrimSpace(tpl[i+1 : i+1+end])
		if expr == "" {
			out.WriteString("{}")
			i += end + 2
			continue
		}
		val, err := EvalExpr(expr, scope)
		if err != nil {
			return "", err
		}
		if val != nil {
			out.WriteString(formatAny(val))
		}
		i += end + 2
	}
	return out.String(), nil
}

func scanQuoted(src string, pos int, quote byte) (string, int, error) {
	pos++
	var b strings.Builder
	for pos < len(src) {
		ch := src[pos]
		pos++
		if ch == '\\' && pos < len(src) {
			esc := src[pos]
			pos++
			switch esc {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(esc)
			}
			continue
		}
		if ch == quote {
			return b.String(), pos, nil
		}
		b.WriteByte(ch)
	}
	return "", pos, fmt.Errorf("unclosed string literal")
}

func scanBalanced(src string, pos int, openCh, closeCh byte) (string, int, error) {
	pos++
	start, depth, inQuote := pos, 1, byte(0)
	for pos < len(src) && depth > 0 {
		ch := src[pos]
		if inQuote != 0 {
			if ch == '\\' && pos+1 < len(src) {
				pos += 2
				continue
			}
			if ch == inQuote {
				inQuote = 0
			}
			pos++
			continue
		}
		switch ch {
		case '"', '\'':
			inQuote = ch
		case openCh:
			depth++
		case closeCh:
			depth--
			if depth == 0 {
				return src[start:pos], pos + 1, nil
			}
		}
		pos++
	}
	return "", pos, fmt.Errorf("unclosed %c", openCh)
}
