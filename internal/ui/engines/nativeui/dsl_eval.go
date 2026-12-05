// dsl_eval.go 实现 Each 展开、模板插值与四大硬门限（200/4000/500x30/500x6）全树校验。
package nativeui

import (
	"encoding/json"
	"fmt"
	"math"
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
	roots, err := expandNodes(blk.Roots, scope, blk.Data, nil, &nodeCount, 0, "", "")
	if err != nil {
		return nil, &Diagnostic{Code: "validation_error", Message: err.Error()}, err
	}
	return roots, nil, nil
}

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

func expandNodes(nodes []*Node, scope, dataScope, localScope map[string]any, count *int, depth int, pathPrefix, eachPath string) ([]*ResolvedNode, error) {
	if depth > MaxNestDepth {
		return nil, fmt.Errorf("max_depth: nesting exceeds %d", MaxNestDepth)
	}
	out := make([]*ResolvedNode, 0, len(nodes))
	for idx, n := range nodes {
		nodePath := fmt.Sprintf("%d", idx)
		if pathPrefix != "" {
			nodePath = fmt.Sprintf("%s.%d", pathPrefix, idx)
		}
		if n.Type == CompEach {
			expanded, err := expandEachNode(n, scope, dataScope, localScope, count, depth, nodePath, eachPath)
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
			Type:     n.Type,
			Props:    make(map[string]any, len(n.Props)),
			Text:     txt,
			Path:     nodePath,
			EachPath: eachPath,
		}
		if n.Type == CompButton {
			rn.DataScope = dataScope
			rn.LocalScope = cloneScopeMap(localScope)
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
			kids, err := expandNodes(n.Children, scope, dataScope, localScope, count, depth+1, nodePath, eachPath)
			if err != nil {
				return nil, err
			}
			rn.Children = kids
		}
		out = append(out, rn)
	}
	return out, nil
}

func expandEachNode(n *Node, scope, dataScope, localScope map[string]any, count *int, depth int, nodePath, eachPath string) ([]*ResolvedNode, error) {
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
		// 每次循环迭代扣减总预算，封堵多层空体 <Each> 指数级循环卡死。
		*count++
		if *count > MaxTotalNodes {
			return nil, fmt.Errorf("limit_nodes: expanded block exceeds hard limit of %d nodes", MaxTotalNodes)
		}
		childScope := make(map[string]any, len(scope)+2)
		for k, v := range scope {
			childScope[k] = v
		}
		childScope[alias] = it
		childScope[idxName] = float64(i)

		childLocal := make(map[string]any, len(localScope)+2)
		for k, v := range localScope {
			childLocal[k] = v
		}
		childLocal[alias] = it
		childLocal[idxName] = float64(i)

		iterEach := fmt.Sprintf("e%d", i)
		if eachPath != "" {
			iterEach = fmt.Sprintf("%s.%d", eachPath, i)
		}
		iterPath := fmt.Sprintf("%s[%d]", nodePath, i)
		kids, err := expandNodes(n.Children, childScope, dataScope, childLocal, count, depth+1, iterPath, iterEach)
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
			s := formatAny(val)
			if out.Len()+len(s) > maxExprStringBytes {
				return "", fmt.Errorf("expr_string_limit: interpolated text exceeds %d bytes", maxExprStringBytes)
			}
			out.WriteString(s)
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

func applyWhitelistFunc(fn string, args []any) (any, error) {
	var a0 any
	if len(args) > 0 {
		a0 = args[0]
	}
	switch fn {
	case "len":
		if len(args) != 1 {
			return 0.0, nil
		}
		switch v := a0.(type) {
		case []any:
			return float64(len(v)), nil
		case string:
			return float64(len([]rune(v))), nil
		case map[string]any:
			return float64(len(v)), nil
		default:
			return 0.0, nil
		}
	case "sum":
		total := 0.0
		for _, a := range args {
			if arr, ok := a.([]any); ok {
				for _, x := range arr {
					total += toFloat(x)
				}
			} else {
				total += toFloat(a)
			}
		}
		return total, nil
	case "min", "max":
		if len(args) == 0 {
			return 0.0, nil
		}
		best := toFloat(a0)
		for _, a := range args[1:] {
			v := toFloat(a)
			if (fn == "min" && v < best) || (fn == "max" && v > best) {
				best = v
			}
		}
		return best, nil
	case "round":
		return math.Round(toFloat(a0)), nil
	case "abs":
		return math.Abs(toFloat(a0)), nil
	case "upper":
		return strings.ToUpper(formatAny(a0)), nil
	case "lower":
		return strings.ToLower(formatAny(a0)), nil
	default:
		return nil, fmt.Errorf("forbidden_call: function %q is not allowed", fn)
	}
}
