// dsl_eval.go 实现严格/宽容双模式求值、State/Calc/If/Each 展开、模板平衡插值与门限校验。
package nativeui

import (
	"fmt"
	"strings"

	"plume/internal/ui/engines/nativeui/dsl"
)

type evalContext struct {
	budget         *dsl.EvalBudget
	lenient        bool
	open           bool
	diags          []Diagnostic
	defaults       map[string]any
	values         map[string]any
	stateVars      map[string]bool // 记录由 <State> 声明的变量名，防止未写 default 的同名控件覆盖初始值
	addedDef       bool
	declared       map[string]bool // 本遍已声明过的变量名
	calcNames      map[string]bool // 按变量名去重统计 <Calc> 声明，避免 <Each> 循环行重复计数
	chartNames     map[string]bool // 记录已求值的命名图表，仅补进按钮 CalcScope，不写入表单值
	selectedPoints map[string]int
	timed          []timedCalc    // 用到时间 t 的派生值，播放时逐帧重算
	defined        map[string]any // 本遍求出的派生值与图表，供写在它们前面的组件在下一遍引用
	inFigure       bool           // 正在展开 <Figure> 里的图形
}

// ResolveAndValidate 解析源码并基于当前表单值完成严格安全求值、Each/If 展开与门限全量校验；
// 任一门限越界均直接返回错误与结构化诊断，整块退回源码绝不截断。
func ResolveAndValidate(src string, values map[string]any) ([]*ResolvedNode, *Diagnostic, error) {
	blk, err := dsl.Parse(src)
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
		budget:     newChoiceBudget(collectChoiceOptions(blk.Roots), MaxEvalSteps),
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
	var forward map[string]any
	missing := map[string]bool{}
	for pass := range maxResolvePasses {
		ec := &evalContext{
			budget:         newChoiceBudget(blk.Choices, MaxEvalSteps),
			lenient:        true,
			open:           open,
			defaults:       defaults,
			values:         values,
			stateVars:      stateVars,
			calcNames:      map[string]bool{},
			chartNames:     map[string]bool{},
			selectedPoints: selected,
			defined:        map[string]any{},
		}
		scope := mergeScopes(blk.Data, forward, defaults, values)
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
		later := ec.forwardValues(forward)
		settled := equalAnyMap(later, forward)
		missing, forward = ec.budget.Missing, later
		if ec.budget.Exhausted() || (settled && (pass > 0 || !ec.addedDef)) {
			break
		}
	}
	if !open {
		diags = append(diags, missingNameDiagnostics(missing, forward)...)
		diags = append(diags, contentDiagnostics(roots, defaults)...)
	}
	countChecks(roots, values)
	return groupStats(roots), defaults, diags, nil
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
	if len(ec.diags) >= dsl.MaxDiagnostics {
		return
	}
	ec.diags = append(ec.diags, Diagnostic{Code: code, Message: msg})
}

func (ec *evalContext) recordDefault(name string, val any) {
	if name == "" || val == nil {
		return
	}
	// 因为第一遍开始时 defaults 必为空，且第二遍结束后不再读取 addedDef，
	// 直接写入并在用户未覆盖时置位即可，避免每次用 equalAny 整棵遍历大值。
	ec.defaults[name] = val
	if _, userSet := ec.values[name]; !userSet {
		ec.addedDef = true
	}
}

func (ec *evalContext) evalBound(tag, key string, pv PropValue, scope map[string]any) (val any, soft, fatal error) {
	val, err := dsl.EvalPropValueWithBudget(pv, scope, ec.budget, ec.lenient && ec.open)
	if ec.budget.TooBig != "" {
		ec.recordDiag("too_big", fmt.Sprintf("too_big: %s on <%s %s> is too large to compute; the formula feeding it is wrong", ec.budget.TooBig, tag, dsl.TruncateErrSnippet(key)))
		ec.budget.TooBig = ""
	}
	if err == nil {
		err = dsl.CheckValueSize(val, ec.budget)
	}
	if err == nil {
		return val, nil, nil
	}
	safeKey := dsl.TruncateErrSnippet(key)
	if !ec.lenient || isFatalEvalError(err) {
		return nil, nil, fmt.Errorf("eval_error on <%s %s>: %w", tag, safeKey, err)
	}
	ec.recordDiag("eval_error", fmt.Sprintf("eval_error on <%s %s>: %v", tag, safeKey, err))
	return nil, err, nil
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
			if name := dsl.PropString(rn.Props, "name"); name != "" && !dsl.IsForbiddenPropName(name) {
				if ec.chartNames == nil {
					ec.chartNames = map[string]bool{}
				}
				ec.chartNames[name] = true
				scope[name] = buildChartRef(rn.Props, rn.Path, ec.selectedPoints)
				ec.define(name, scope[name])
			}
		}
		if n.Type == CompFigure {
			if err := ec.resolveFigure(n, rn, scope); err != nil {
				return nil, err
			}
			out = append(out, rn)
			continue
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
	txt, err := ec.fillFormula(n.Type, n.Text, scope), error(nil)
	if !literalText(n.Type, "text") {
		txt, err = dsl.InterpolateWithBudget(ec.conditionalText(n.Text, scope), scope, ec.budget, ec.lenient && ec.open)
	}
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
		Complete:     n.Complete || !ec.open, // 整块写完后不再有写到一半的标签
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
	if nodeErr != "" && ec.budget.Exhausted() {
		return rn, nil
	}
	for _, k := range propKeysInOrder(n) {
		pv := n.Props[k]
		if k == "send" || k == "do" {
			raw := propRawString(pv)
			if k == "do" {
				// do 允许写成 do={a = a + 1}，外层花括号不属于动作语句。
				raw = dsl.FormatAny(pv.Raw)
				if pv.IsEx {
					raw = strings.TrimSpace(pv.Expr)
				}
			}
			if err := ec.budget.SpendBytes(len(raw)); err != nil {
				if !ec.lenient || isFatalEvalError(err) {
					return nil, fmt.Errorf("eval_error on <%s %s>: %w", n.Type, k, err)
				}
				rn.Error = err.Error()
				ec.recordDiag("eval_error", fmt.Sprintf("eval_error on <%s %s>: %v", n.Type, k, err))
				break
			}
			rn.Props[k] = raw
			continue
		}
		if src, ok := sourceProp(n.Type, k, pv); ok {
			rn.Props[k] = ec.fillFormula(n.Type, src, scope)
			continue
		}
		val, soft, fatal := ec.evalBound(n.Type, k, pv, scope)
		if fatal != nil {
			return nil, fatal
		}
		if soft != nil {
			rn.Error = soft.Error()
			if ec.budget.Exhausted() {
				break
			}
			continue
		}
		rn.Props[k] = ec.settleValue(n.Type, k, pv, val, scope)
	}
	return rn, nil
}

// conditionalText 处理整段写成 If(条件, 甲, 乙) 的文字，返回选中的那一句。
func (ec *evalContext) conditionalText(text string, scope map[string]any) string {
	call := strings.TrimSpace(text)
	if !strings.HasPrefix(call, "If(") && !strings.HasPrefix(call, "IF(") || !strings.HasSuffix(call, ")") {
		return text
	}
	if v, err := dsl.EvalExprWithBudget(call, scope, ec.budget, 0); err == nil {
		return dsl.FormatAny(v)
	}
	return text
}

// sourceProp 返回不参与插值、按原文保留的属性：题干与公式里的花括号，以及曲线随 x 变化的函数式。
func sourceProp(typ, key string, pv PropValue) (string, bool) {
	if pv.IsEx {
		return pv.Expr, typ == CompCurve && key == "fn"
	}
	text, ok := pv.Raw.(string)
	return text, ok && literalText(typ, key)
}

func (ec *evalContext) evalStateDecl(n *Node, scope map[string]any) error {
	for _, k := range propKeysInOrder(n) {
		if dsl.IsForbiddenPropName(k) {
			return fmt.Errorf("unsafe_prop: attribute %q is forbidden", k)
		}
		if ec.declared[k] {
			continue // 各页签重复声明同名变量时以第一次为准，否则滑块与算出来的数各用一个初值
		}
		val, soft, fatal := ec.evalBound(CompState, k, n.Props[k], scope)
		if fatal != nil {
			return fatal
		}
		if soft != nil {
			if ec.budget.Exhausted() {
				break
			}
			continue
		}
		if ec.stateVars != nil {
			ec.stateVars[k] = true
		}
		if ec.declared == nil {
			ec.declared = map[string]bool{}
		}
		ec.declared[k] = true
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
		if dsl.IsForbiddenPropName(k) {
			return calcScope, fmt.Errorf("unsafe_prop: attribute %q is forbidden", k)
		}
		ec.noteTimed(k, n.Props[k], scope)
		val, soft, fatal := ec.evalBound(CompCalc, k, n.Props[k], scope)
		if fatal != nil {
			return calcScope, fatal
		}
		if soft != nil {
			if ec.budget.Exhausted() {
				break
			}
			continue
		}
		ec.calcNames[k] = true
		calcScope[k] = val
		scope[k] = val
		ec.define(k, val)
	}
	return calcScope, checkStateVarLimit(ec.defaults, ec.values, ec.calcNames)
}

func (ec *evalContext) collectControlDefault(rn *ResolvedNode) {
	if !ec.lenient {
		return
	}
	name := dsl.PropString(rn.Props, "name", "id")
	if name == "" || ec.stateVars[name] {
		return
	}
	switch rn.Type {
	case CompSlider:
		minV := dsl.PropFloat(rn.Props, 0, "min")
		maxV := dsl.PropFloat(rn.Props, 100, "max")
		if maxV <= minV {
			maxV = minV + 100
		}
		step := dsl.PropFloat(rn.Props, 1, "step")
		if step <= 0 {
			step = 1
		}
		ec.recordDefault(name, sliderStart(rn.Props, minV, maxV, step))
	case CompInput:
		ec.recordDefault(name, dsl.PropString(rn.Props, "default", "value"))
	case CompSelect:
		def := dsl.PropString(rn.Props, "default", "value")
		if def == "" {
			if opts := extractOptions(rn.Props["options"]); len(opts) > 0 {
				def = opts[0].Value
			}
		}
		if def != "" {
			ec.recordDefault(name, def)
		}
	case CompChoice:
		if dsl.PropBool(rn.Props, "multiple", "multi") {
			def := dsl.ToSlice(rn.Props["default"])
			if len(def) == 0 {
				def = dsl.ToSlice(rn.Props["value"])
			}
			ec.recordDefault(name, def)
		} else {
			ec.recordDefault(name, dsl.PropString(rn.Props, "default", "value"))
		}
	case CompToggle:
		ec.recordDefault(name, dsl.PropBool(rn.Props, "default", "value", "checked"))
	case CompCheck:
		if _, hasVal := rn.Props["value"]; hasVal {
			ec.recordDefault(name, []any{})
		} else {
			ec.recordDefault(name, dsl.PropBool(rn.Props, "default", "checked"))
		}
	}
}

func (ec *evalContext) expandIfNode(n *Node, scope, dataScope, localScope, calcScope map[string]any, count *int, depth int, nodePath, eachPath string) ([]*ResolvedNode, error) {
	whenProp, ok := n.Props["when"]
	if !ok {
		return nil, nil
	}
	condVal, err := dsl.EvalPropValueWithBudget(whenProp, scope, ec.budget, ec.lenient && ec.open)
	if err != nil {
		if !ec.lenient || isFatalEvalError(err) {
			return nil, fmt.Errorf("eval_error on <If when>: %w", err)
		}
		ec.recordDiag("eval_error", fmt.Sprintf("eval_error on <If when>: %v", err))
		return nil, nil
	}
	cond, err := dsl.IsTruthyWithBudget(condVal, ec.budget)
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

// eachLimit 返回此处一个 <Each> 最多能展开多少项；图形里的一项很便宜，放得更宽。
func (ec *evalContext) eachLimit() int {
	if ec.inFigure {
		return dsl.MaxFigureEachItems
	}
	return MaxEachItems
}

// eachVarName 返回 <Each> 的循环变量名，没写时用 fallback。
func eachVarName(n *Node, prop, fallback string) string {
	if p, ok := n.Props[prop]; ok {
		if name := strings.TrimSpace(propRawString(p)); name != "" {
			return name
		}
	}
	return fallback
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
	val, err := dsl.EvalPropValueWithBudget(itemsProp, scope, ec.budget, ec.lenient && ec.open)
	if err != nil {
		if !ec.lenient || isFatalEvalError(err) {
			return nil, fmt.Errorf("each_eval: %w", err)
		}
		ec.recordDiag("each_eval", err.Error())
		return nil, nil
	}
	items, err := dsl.ItemsOf(val, ec.budget)
	if err != nil {
		if !ec.lenient || isFatalEvalError(err) {
			return nil, fmt.Errorf("each_eval: %w", err)
		}
		ec.recordDiag("each_eval", err.Error())
		return nil, nil
	}
	if limit := ec.eachLimit(); len(items) > limit {
		return nil, fmt.Errorf("limit_each: <Each> has %d items, exceeds hard limit of %d", len(items), limit)
	}
	alias, idxName := eachVarName(n, "as", "item"), eachVarName(n, "index", "index")
	var out []*ResolvedNode
	for i, it := range items {
		// 每次循环迭代扣减总预算与作用域复制成本，封堵宽 data 作用域或空体 <Each> 卡死。
		*count++
		if *count > MaxTotalNodes {
			return nil, fmt.Errorf("limit_nodes: expanded block exceeds hard limit of %d nodes", MaxTotalNodes)
		}
		if err := ec.budget.Spend(1 + len(scope) + len(localScope)); err != nil {
			if !ec.lenient || isFatalEvalError(err) {
				return nil, fmt.Errorf("each_eval: %w", err)
			}
			ec.recordDiag("each_eval", err.Error())
			break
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
