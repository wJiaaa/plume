// dsl_eval.go 实现严格/宽容双模式求值、State/Calc/If/Each 展开、模板平衡插值与门限校验。
package nativeui

import (
	"encoding/json"
	"fmt"
	"strings"
)

type evalContext struct {
	budget         *evalBudget
	lenient        bool
	open           bool
	diags          []Diagnostic
	defaults       map[string]any
	values         map[string]any
	stateVars      map[string]bool // 记录由 <State> 声明的变量名，防止未写 default 的同名控件覆盖初始值
	addedDef       bool
	calcNames      map[string]bool // 按变量名去重统计 <Calc> 声明，避免 <Each> 循环行重复计数
	chartNames     map[string]bool // 记录已求值的命名图表，仅补进按钮 CalcScope，不写入表单值
	selectedPoints map[string]int
}

// ResolveAndValidate 解析源码并基于当前表单值完成严格安全求值、Each/If 展开与门限全量校验；
// 任一门限越界均直接返回错误与结构化诊断，整块退回源码绝不截断。
func ResolveAndValidate(src string, values map[string]any) ([]*ResolvedNode, *Diagnostic, error) {
	blk, err := Parse(src)
	if err != nil {
		return nil, &Diagnostic{Code: "parse_error", Message: err.Error()}, err
	}
	roots, err := resolveStrictBlock(blk, values)
	if err != nil {
		return nil, &Diagnostic{Code: "validation_error", Message: err.Error()}, err
	}
	return roots, nil, nil
}

func mergeScopes(maps ...map[string]any) map[string]any {
	total := 0
	for _, m := range maps {
		total += len(m)
	}
	out := make(map[string]any, total)
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func resolveStrictBlock(blk *Block, values map[string]any) ([]*ResolvedNode, error) {
	ec := &evalContext{
		budget:     newEvalBudget(MaxEvalSteps),
		values:     values,
		defaults:   map[string]any{},
		chartNames: map[string]bool{},
	}
	nodeCount := 0
	return ec.expandNodes(blk.Roots, mergeScopes(blk.Data, values), blk.Data, nil, nil, &nodeCount, 0, "", "")
}

// ResolveLenient 使用宽容模式解析并求值源码；收集默认值（不写 values），有新增默认值时最多再求一遍。
func ResolveLenient(src string, values map[string]any, open bool) ([]*ResolvedNode, map[string]any, []Diagnostic, error) {
	blk, diags, err := ParseLenient(src, open)
	if err != nil {
		return nil, nil, diags, err
	}
	roots, defs, evalDiags, err := ResolveBlockLenient(blk, values, open)
	diags = append(diags, evalDiags...)
	return roots, defs, diags, err
}

// ResolveBlockLenient 复用已解析 AST 执行宽容求值与两遍默认值收集；返回展开节点树与收集到的默认值映射。
func ResolveBlockLenient(blk *Block, values map[string]any, open bool) ([]*ResolvedNode, map[string]any, []Diagnostic, error) {
	return ResolveBlockLenientSelected(blk, values, nil, open)
}

// ResolveBlockLenientSelected 与 ResolveBlockLenient 相同，并向命名图表表达式注入已选点位置。
func ResolveBlockLenientSelected(blk *Block, values map[string]any, selected map[string]int, open bool) ([]*ResolvedNode, map[string]any, []Diagnostic, error) {
	if blk == nil {
		return nil, map[string]any{}, nil, nil
	}
	defaults := map[string]any{}
	stateVars := map[string]bool{}
	var roots []*ResolvedNode
	var diags []Diagnostic
	for pass := 0; pass < 2; pass++ {
		ec := &evalContext{
			budget:         newEvalBudget(MaxEvalSteps),
			lenient:        true,
			open:           open,
			defaults:       defaults,
			values:         values,
			stateVars:      stateVars,
			calcNames:      map[string]bool{},
			chartNames:     map[string]bool{},
			selectedPoints: selected,
		}
		scope := mergeScopes(blk.Data, defaults, values)
		nodeCount := 0
		r, err := ec.expandNodes(blk.Roots, scope, blk.Data, nil, nil, &nodeCount, 0, "", "")
		if err != nil {
			return nil, defaults, ec.diags, err
		}
		if err := checkStateVarLimit(defaults, values, ec.calcNames); err != nil {
			return nil, defaults, ec.diags, err
		}
		roots = r
		diags = ec.diags
		if !ec.addedDef {
			break
		}
	}
	return roots, defaults, diags, nil
}

func checkStateVarLimit(defaults, values map[string]any, calcNames map[string]bool) error {
	total := len(defaults)
	for k := range values {
		if _, ok := defaults[k]; !ok {
			total++
		}
	}
	for k := range calcNames {
		if _, ok := defaults[k]; !ok {
			if _, ok := values[k]; !ok {
				total++
			}
		}
	}
	if total > MaxStateVars {
		return fmt.Errorf("limit_state_vars: state variables exceed hard limit of %d", MaxStateVars)
	}
	return nil
}

func isFatalEvalError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	for _, prefix := range []string{
		"source_too_large:", "empty_block:", "unsafe_payload:", "unsafe_prop:", "forbidden_call:",
		"max_depth:", "limit_each:", "limit_nodes:", "limit_table_cols:", "limit_table_rows:",
		"limit_chart_points:", "limit_chart_series:", "limit_options:", "limit_range:", "limit_state_vars:",
	} {
		if strings.HasPrefix(msg, prefix) {
			return true
		}
	}
	return false
}

func (ec *evalContext) recordDiag(code, msg string) {
	ec.diags = append(ec.diags, Diagnostic{Code: code, Message: msg})
}

func (ec *evalContext) recordDefault(name string, val any) {
	if name == "" || val == nil {
		return
	}
	// 始终收集默认值，避免用户改值后 defaults 丢失导致 reset() 回不到初始值；
	// 仅当用户未覆盖该变量时才触发第二遍求值。
	if prev, ok := ec.defaults[name]; !ok || !equalAny(prev, val) {
		ec.defaults[name] = val
		if _, userSet := ec.values[name]; !userSet {
			ec.addedDef = true
		}
	}
}

func propKeysInOrder(n *Node) []string {
	if len(n.PropOrder) > 0 {
		return n.PropOrder
	}
	keys := make([]string, 0, len(n.Props))
	for k := range n.Props {
		keys = append(keys, k)
	}
	return keys
}

func (ec *evalContext) expandNodes(
	nodes []*Node,
	scope, dataScope, localScope, calcScope map[string]any,
	count *int,
	depth int,
	pathPrefix, eachPath string,
) ([]*ResolvedNode, error) {
	if depth > MaxNestDepth {
		return nil, fmt.Errorf("max_depth: nesting exceeds %d", MaxNestDepth)
	}
	out := make([]*ResolvedNode, 0, len(nodes))
	seqIdx, synthIdx := 0, 0
	for _, n := range nodes {
		nodePath := fmt.Sprintf("%d", seqIdx)
		if n.Synthetic {
			nodePath = fmt.Sprintf("t%d", synthIdx)
			synthIdx++
		} else {
			seqIdx++
		}
		if pathPrefix != "" {
			nodePath = pathPrefix + "." + nodePath
		}
		*count++
		if *count > MaxTotalNodes {
			return nil, fmt.Errorf("limit_nodes: expanded block exceeds hard limit of %d nodes", MaxTotalNodes)
		}
		switch n.Type {
		case CompState:
			if err := ec.evalStateDecl(n, scope); err != nil {
				return nil, err
			}
			continue
		case CompCalc:
			var err error
			calcScope, err = ec.evalCalcDecl(n, scope, calcScope)
			if err != nil {
				return nil, err
			}
			continue
		case CompIf:
			expanded, err := ec.expandIfNode(n, scope, dataScope, localScope, calcScope, count, depth, nodePath, eachPath)
			if err != nil {
				return nil, err
			}
			out = append(out, expanded...)
			continue
		case CompEach:
			expanded, err := ec.expandEachNode(n, scope, dataScope, localScope, calcScope, count, depth, nodePath, eachPath)
			if err != nil {
				return nil, err
			}
			out = append(out, expanded...)
			continue
		}
		// Row 未闭合前暂不渲染，避免后到兄弟推动前面元素；序号已占位，闭合后位置稳定。
		if ec.lenient && ec.open && n.Type == CompRow && !n.Complete {
			continue
		}
		rn, err := ec.evalSingleNode(n, scope, dataScope, localScope, calcScope, nodePath, eachPath)
		if err != nil {
			return nil, err
		}
		if err := validateComponentLimits(rn); err != nil {
			return nil, err
		}
		ec.collectControlDefault(rn)
		if rn.Type == CompChart {
			if name := propString(rn.Props, "name"); name != "" && !isForbiddenPropName(name) {
				if ec.chartNames == nil {
					ec.chartNames = map[string]bool{}
				}
				ec.chartNames[name] = true
				scope[name] = buildChartRef(rn.Props, rn.Path, ec.selectedPoints)
			}
		}
		if len(n.Children) > 0 {
			kids, err := ec.expandNodes(n.Children, scope, dataScope, localScope, calcScope, count, depth+1, nodePath, eachPath)
			if err != nil {
				return nil, err
			}
			rn.Children = kids
		}
		out = append(out, rn)
	}
	return out, nil
}

func (ec *evalContext) evalSingleNode(n *Node, scope, dataScope, localScope, calcScope map[string]any, nodePath, eachPath string) (*ResolvedNode, error) {
	txt, err := interpolateWithBudget(n.Text, scope, ec.budget, ec.lenient && ec.open)
	nodeErr := ""
	if err != nil {
		if !ec.lenient || isFatalEvalError(err) {
			return nil, fmt.Errorf("eval_error on <%s> text: %w", n.Type, err)
		}
		txt = n.Text
		nodeErr = err.Error()
		ec.recordDiag("eval_error", fmt.Sprintf("eval_error on <%s> text: %v", n.Type, err))
	}
	rn := &ResolvedNode{
		Type:         n.Type,
		Props:        make(map[string]any, len(n.Props)),
		Text:         txt,
		Path:         nodePath,
		EachPath:     eachPath,
		Complete:     n.Complete,
		OpenComplete: n.OpenComplete,
		PartialData:  n.PartialData,
		Synthetic:    n.Synthetic,
		Error:        nodeErr,
	}
	if n.Type == CompButton {
		rn.DataScope = dataScope
		rn.LocalScope = cloneScopeMap(localScope)
		rn.CalcScope = mergeChartRefs(calcScope, scope, ec.chartNames)
	}
	for _, k := range propKeysInOrder(n) {
		pv := n.Props[k]
		if k == "do" {
			rn.Props[k] = strings.TrimSpace(pv.Expr)
			if !pv.IsEx {
				rn.Props[k] = formatAny(pv.Raw)
			}
			continue
		}
		if k == "send" {
			rn.Props[k] = propRawString(pv)
			continue
		}
		val, err := evalPropValueWithBudget(pv, scope, ec.budget, ec.lenient && ec.open)
		if err == nil {
			err = checkValueSize(val, ec.budget)
		}
		if err != nil {
			if !ec.lenient || isFatalEvalError(err) {
				return nil, fmt.Errorf("eval_error on <%s %s>: %w", n.Type, k, err)
			}
			rn.Error = err.Error()
			ec.recordDiag("eval_error", fmt.Sprintf("eval_error on <%s %s>: %v", n.Type, k, err))
			continue
		}
		rn.Props[k] = val
	}
	return rn, nil
}

func (ec *evalContext) evalStateDecl(n *Node, scope map[string]any) error {
	for _, k := range propKeysInOrder(n) {
		if isForbiddenPropName(k) {
			return fmt.Errorf("unsafe_prop: attribute %q is forbidden", k)
		}
		val, err := evalPropValueWithBudget(n.Props[k], scope, ec.budget, ec.lenient && ec.open)
		if err != nil {
			if !ec.lenient || isFatalEvalError(err) {
				return fmt.Errorf("eval_error on <State %s>: %w", k, err)
			}
			ec.recordDiag("eval_error", fmt.Sprintf("eval_error on <State %s>: %v", k, err))
			continue
		}
		if ec.stateVars != nil {
			ec.stateVars[k] = true
		}
		ec.recordDefault(k, val)
		if _, userSet := ec.values[k]; !userSet {
			scope[k] = val
		}
	}
	return checkStateVarLimit(ec.defaults, ec.values, ec.calcNames)
}

func (ec *evalContext) evalCalcDecl(n *Node, scope, calcScope map[string]any) (map[string]any, error) {
	if calcScope == nil {
		calcScope = map[string]any{}
	}
	if ec.calcNames == nil {
		ec.calcNames = map[string]bool{}
	}
	for _, k := range propKeysInOrder(n) {
		if isForbiddenPropName(k) {
			return calcScope, fmt.Errorf("unsafe_prop: attribute %q is forbidden", k)
		}
		val, err := evalPropValueWithBudget(n.Props[k], scope, ec.budget, ec.lenient && ec.open)
		if err != nil {
			if !ec.lenient || isFatalEvalError(err) {
				return calcScope, fmt.Errorf("eval_error on <Calc %s>: %w", k, err)
			}
			ec.recordDiag("eval_error", fmt.Sprintf("eval_error on <Calc %s>: %v", k, err))
			continue
		}
		ec.calcNames[k] = true
		calcScope[k] = val
		scope[k] = val
	}
	return calcScope, checkStateVarLimit(ec.defaults, ec.values, ec.calcNames)
}

func (ec *evalContext) collectControlDefault(rn *ResolvedNode) {
	if !ec.lenient {
		return
	}
	name := propString(rn.Props, "name", "id")
	if name == "" || ec.stateVars[name] {
		return
	}
	switch rn.Type {
	case CompSlider:
		minV := propFloat(rn.Props, 0, "min")
		maxV := propFloat(rn.Props, 100, "max")
		if maxV <= minV {
			maxV = minV + 100
		}
		step := propFloat(rn.Props, 1, "step")
		if step <= 0 {
			step = 1
		}
		def := propFloat(rn.Props, minV, "default", "value")
		ec.recordDefault(name, clampStep(def, minV, maxV, step))
	case CompInput:
		ec.recordDefault(name, propString(rn.Props, "default", "value"))
	case CompSelect:
		def := propString(rn.Props, "default", "value")
		if def == "" {
			if opts := extractOptions(rn.Props["options"]); len(opts) > 0 {
				def = opts[0].Value
			}
		}
		if def != "" {
			ec.recordDefault(name, def)
		}
	case CompChoice:
		if propBool(rn.Props, "multiple", "multi") {
			def := toSlice(rn.Props["default"])
			if len(def) == 0 {
				def = toSlice(rn.Props["value"])
			}
			ec.recordDefault(name, def)
		} else {
			ec.recordDefault(name, propString(rn.Props, "default", "value"))
		}
	case CompToggle:
		ec.recordDefault(name, propBool(rn.Props, "default", "value", "checked"))
	case CompCheck:
		if _, hasVal := rn.Props["value"]; hasVal {
			ec.recordDefault(name, []any{})
		} else {
			ec.recordDefault(name, propBool(rn.Props, "default", "checked"))
		}
	}
}

func (ec *evalContext) expandIfNode(n *Node, scope, dataScope, localScope, calcScope map[string]any, count *int, depth int, nodePath, eachPath string) ([]*ResolvedNode, error) {
	whenProp, ok := n.Props["when"]
	if !ok {
		return nil, nil
	}
	condVal, err := evalPropValueWithBudget(whenProp, scope, ec.budget, ec.lenient && ec.open)
	if err != nil {
		if !ec.lenient || isFatalEvalError(err) {
			return nil, fmt.Errorf("eval_error on <If when>: %w", err)
		}
		ec.recordDiag("eval_error", fmt.Sprintf("eval_error on <If when>: %v", err))
		return nil, nil
	}
	cond, err := isTruthyWithBudget(condVal, ec.budget)
	if err != nil {
		if !ec.lenient || isFatalEvalError(err) {
			return nil, fmt.Errorf("eval_error on <If when>: %w", err)
		}
		ec.recordDiag("eval_error", fmt.Sprintf("eval_error on <If when>: %v", err))
		return nil, nil
	}
	if !cond {
		return nil, nil
	}
	return ec.expandNodes(n.Children, scope, dataScope, localScope, calcScope, count, depth+1, nodePath, eachPath)
}

func (ec *evalContext) expandEachNode(n *Node, scope, dataScope, localScope, calcScope map[string]any, count *int, depth int, nodePath, eachPath string) ([]*ResolvedNode, error) {
	itemsProp, ok := n.Props["items"]
	if !ok {
		itemsProp, ok = n.Props["of"]
	}
	if !ok {
		if ec.lenient {
			ec.recordDiag("each_missing_items", "<Each> requires items attribute")
			return nil, nil
		}
		return nil, fmt.Errorf("each_missing_items: <Each> requires items attribute")
	}
	val, err := evalPropValueWithBudget(itemsProp, scope, ec.budget, ec.lenient && ec.open)
	if err != nil {
		if !ec.lenient || isFatalEvalError(err) {
			return nil, fmt.Errorf("each_eval: %w", err)
		}
		ec.recordDiag("each_eval", err.Error())
		return nil, nil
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
		childScope := cloneScopeMap(scope)
		if childScope == nil {
			childScope = make(map[string]any, 2)
		}
		childScope[alias] = it
		childScope[idxName] = float64(i)

		childLocal := cloneScopeMap(localScope)
		if childLocal == nil {
			childLocal = make(map[string]any, 2)
		}
		childLocal[alias] = it
		childLocal[idxName] = float64(i)

		iterEach := fmt.Sprintf("e%d", i)
		if eachPath != "" {
			iterEach = fmt.Sprintf("%s.%d", eachPath, i)
		}
		iterPath := fmt.Sprintf("%s[%d]", nodePath, i)
		kids, err := ec.expandNodes(n.Children, childScope, dataScope, childLocal, calcScope, count, depth+1, iterPath, iterEach)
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

func evalPropValueWithBudget(pv PropValue, scope map[string]any, budget *evalBudget, truncOpen bool) (any, error) {
	if !pv.IsEx {
		if s, ok := pv.Raw.(string); ok {
			t := strings.TrimSpace(s)
			if strings.HasPrefix(t, "[") || strings.HasPrefix(t, "{") {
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
