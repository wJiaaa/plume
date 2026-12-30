// dsl_eval_props.go 实现原生界面块的解析入口装配、组件门限校验、选项收集、清单整理与数值卡格式化。
package nativeui

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/engines/nativeui/quiz"
	"plume/internal/ui/tokens/theme"
)

// Parse 解析 ```ui 源码为严格模式 AST（透传至 nativeui/dsl）。
func Parse(src string) (*Block, error) {
	return dsl.Parse(src)
}

// ParseLenient 以宽容模式解析 ```ui 源码，并完成单选选项收集、滑块非零纠偏与清单/闲置控件语义诊断。
func ParseLenient(src string, open bool) (*Block, []Diagnostic, error) {
	blk, diags, err := dsl.ParseLenient(src, open)
	if err != nil {
		return nil, diags, err
	}
	blk.Choices = collectChoiceOptions(blk.Roots)
	if blk.FromJSON {
		return blk, diags, nil
	}
	liftFlatSliders(blk.Roots)
	checks := tidyChecklist(blk.Roots)
	if !open {
		diags = append(diags, checks...)
		diags = append(diags, idleControlDiagnostics(blk.Roots)...)
	}
	return blk, diags, nil
}

// EvalExpr 仅支持白名单安全表达式求值（透传至 nativeui/dsl）。
func EvalExpr(expr string, scope map[string]any) (any, error) {
	return dsl.EvalExpr(expr, scope)
}

// Interpolate 将字符串中的 {expr} 占位符替换为白名单安全求值结果（透传至 nativeui/dsl）。
func Interpolate(tpl string, scope map[string]any) string {
	return dsl.Interpolate(tpl, scope)
}

// literalText 判断组件文字是否按原文保留：题目与公式里的花括号属于内容本身，不做插值。
func literalText(typ, key string) bool {
	switch typ {
	case CompQuestion:
		return key == "text" || key == "prompt" || key == "explain" || key == "answer"
	case CompFormula:
		return key == "text" || key == "tex" // 其中的函数调用由 fillFormula 单独计算
	case CompCardFace:
		return true
	}
	return false
}

// collectChoiceOptions 收集整块中静态声明的单选控件选项，供判断「变量 == 字母」形式的答案。
func collectChoiceOptions(roots []*Node) map[string][]string {
	var out map[string][]string
	var walk func(nodes []*Node, depth int)
	walk = func(nodes []*Node, depth int) {
		if depth > MaxNestDepth {
			return
		}
		for _, n := range nodes {
			if n.Type == CompChoice || n.Type == CompSelect {
				name, _ := n.Props["name"].Raw.(string)
				opts, err := dsl.EvalPropValueWithBudget(n.Props["options"], nil, dsl.NewEvalBudget(MaxEvalSteps/20), false)
				items := extractOptions(opts)
				if name != "" && err == nil && len(items) > 0 && len(items) <= MaxEachItems {
					values := make([]string, len(items))
					for i, it := range items {
						values[i] = it.Value
					}
					if out == nil {
						out = map[string][]string{}
					}
					out[name] = values
				}
			}
			walk(n.Children, depth+1)
		}
	}
	walk(roots, 0)
	return out
}

// contentDiagnostics 在内容写完后检查测验与画图，供当场要求模型更正；declared 为块内已声明的变量名。
func contentDiagnostics(roots []*ResolvedNode, declared map[string]any) []Diagnostic {
	var out []Diagnostic
	var walk func(nodes []*ResolvedNode)
	walk = func(nodes []*ResolvedNode) {
		for _, n := range nodes {
			switch n.Type {
			case CompQuiz:
				z, diags := quizFromNode(n.Props, n.Children, quiz.Labels{}.WithDefaults())
				if len(z.Questions) == 0 {
					diags = append(diags, Diagnostic{Code: "quiz_empty", Message: "quiz_empty: <Quiz> has no <Question>"})
				}
				out = append(out, diags...)
			case CompFigure:
				out = append(out, figureDiagnostics(n, declared)...)
			case CompChart:
				out = append(out, chartDiagnostics(n)...)
			case CompTable:
				out = append(out, tableDiagnostics(n)...)
			case CompDeck, CompDiagram, CompWeather:
				out = append(out, learningDiagnostics(n)...)
			}
			walk(n.Children)
		}
	}
	walk(roots)
	return out
}

func newChoiceBudget(choices map[string][]string, limit int) *dsl.EvalBudget {
	b := dsl.NewEvalBudget(limit)
	b.Choices = choices
	b.ResolveChoice = quiz.ResolveAnswer
	return b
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

const (
	maxResolvePasses = 4 // 首遍收集默认值，其余让写在前面的组件读到写在后面的派生值与图表
	statUnitRunes    = 8 // 数值后的单位超过这个长度时按说明文字处理
)

func (ec *evalContext) define(name string, val any) {
	if ec.defined != nil {
		ec.defined[name] = val
	}
}

// forwardValues 返回被提前引用的派生值与图表；known 是上一遍已补上的名字，继续保留并刷新取值。
func (ec *evalContext) forwardValues(known map[string]any) map[string]any {
	out := map[string]any{}
	for name, val := range ec.defined {
		if _, seen := known[name]; seen || ec.budget.Missing[name] {
			out[name] = val
		}
	}
	return out
}

// timedCalc 是一个随播放时间变化的派生值。
type timedCalc struct {
	name string
	expr PropValue
}

// noteTimed 记下直接或间接用到时间 t 的派生值；t 被声明为普通变量时不算。
func (ec *evalContext) noteTimed(name string, pv PropValue, scope map[string]any) {
	if strings.TrimSpace(name) == "" {
		return
	}
	if v, ok := scope[figureTimeVar]; ok && (len(ec.timed) == 0 || v != 0.0) {
		return
	}
	timed := dsl.HasWord(pv.Expr, figureTimeVar) || slices.ContainsFunc(ec.timed, func(c timedCalc) bool { return dsl.HasWord(pv.Expr, c.name) })
	if !timed {
		return
	}
	scope[figureTimeVar] = 0.0
	ec.timed = append(ec.timed, timedCalc{name, pv})
}

// retime 把随时间变化的派生值换成时刻 t 的结果。
func (ec *evalContext) retime(calcs []timedCalc, frame map[string]any) {
	for _, c := range calcs {
		if v, err := dsl.EvalPropValueWithBudget(c.expr, frame, ec.budget, false); err == nil {
			frame[c.name] = v
		}
	}
}

func missingNameDiagnostics(missing map[string]bool, forward map[string]any) []Diagnostic {
	var out []Diagnostic
	for _, name := range slices.Sorted(maps.Keys(missing)) {
		if _, ok := forward[name]; ok {
			continue
		}
		out = append(out, Diagnostic{Code: "unknown_name", Message: fmt.Sprintf(
			"unknown_name: {%s} is not defined by any State, Calc, control or Chart; define it, or write literal braces as {\"{%s}\"}", truncateErrSnippet(name), truncateErrSnippet(name))})
	}
	return out
}

// idleControlDiagnostics 找出拖动或选择后不会引起任何变化的控件；块内有发送按钮时，控件值会随消息发出，不算闲置。
func idleControlDiagnostics(roots []*Node) []Diagnostic {
	type control struct {
		node *Node
		name string
	}
	var controls []control
	sends := false
	walkNodes(roots, func(n *Node) {
		_, send := n.Props["send"]
		sends = sends || send
		switch n.Type {
		case CompSlider, CompToggle, CompChoice, CompSelect:
			if name, _ := n.Props["name"].Raw.(string); name != "" {
				controls = append(controls, control{n, name})
			}
		}
	})
	if sends {
		return nil
	}
	var out []Diagnostic
	for _, c := range controls {
		used := false
		walkNodes(roots, func(n *Node) { used = used || n != c.node && n.Mentions(c.name) })
		if !used {
			out = append(out, Diagnostic{Code: "control_idle", Message: fmt.Sprintf(
				"control_idle: <%s name=%q> changes nothing; use %s in an expression, or remove the control", c.node.Type, c.name, c.name)})
		}
	}
	return out
}

func walkNodes(nodes []*Node, visit func(*Node)) {
	for _, n := range nodes {
		visit(n)
		walkNodes(n.Children, visit)
	}
}

// tidyChecklist 收拾清单与日程：文字写在 name 里的当作标签，同名又没写 value 的各自独立，
// 没有跟着勾选变化的进度条改为按勾选数计，日程（写了时间段）不标成已完成。
func tidyChecklist(roots []*Node) []Diagnostic {
	var out []Diagnostic
	var checks, bars []*Node
	same := map[string]int{}
	walkNodes(roots, func(n *Node) {
		switch n.Type {
		case CompCheck:
			out = append(out, labelCheck(n)...)
			same[formatAny(n.Props["name"].Raw)]++
			checks = append(checks, n)
		case CompProgress:
			bars = append(bars, n)
		case CompSteps:
			tidySchedule(n)
		}
	})
	for _, n := range checks {
		name, _ := n.Props["name"].Raw.(string)
		if _, hasValue := n.Props["value"]; !hasValue && name != "" && same[name] > 1 && n.Props["label"].Raw != nil {
			n.SetProp("value", n.Props["label"])
		}
	}
	if len(checks) < 2 {
		return out
	}
	live := liveNames(roots)
	for _, n := range bars {
		value, given := n.Props["value"]
		_, isRange := n.Props["from"]
		text := strings.TrimSpace(value.Expr)
		if given && text == "" {
			text = formatAny(value.Raw)
		}
		moves := slices.ContainsFunc(live, func(name string) bool { return dsl.HasWord(text, name) })
		if !isRange && !moves && (text == "" || text == "0" || strings.ContainsFunc(text, unicode.IsLetter)) {
			n.SetProp("checks", PropValue{Raw: true})
		}
	}
	return out
}

// labelCheck 给没有文字的勾选项补上标签：名称是一句话就拿来用，是变量名则报告缺标签。
func labelCheck(n *Node) []Diagnostic {
	name, _ := n.Props["name"].Raw.(string)
	_, labelled := n.Props["label"]
	if labelled || strings.TrimSpace(n.Text) != "" || n.Props["text"] != (PropValue{}) || len(n.Children) > 0 {
		return nil
	}
	if name == "" || isSimpleActionIdent(name) && isASCIIAlpha(name[0]) {
		return []Diagnostic{{Code: "check_label", Message: fmt.Sprintf("check_label: <Check name=%q> has no text; write label=\"...\"", name)}}
	}
	n.SetProp("label", PropValue{Raw: name})
	return nil
}

// liveNames 返回会随操作变化的名称：控件、图表、按钮改动的变量，以及由它们算出来的值。
func liveNames(roots []*Node) []string {
	var live []string
	walkNodes(roots, func(n *Node) {
		if name, _ := n.Props["name"].Raw.(string); name != "" && n.Type != CompFigure {
			live = append(live, name)
		}
	})
	for range maxResolvePasses {
		before := len(live)
		walkNodes(roots, func(n *Node) {
			if n.Type == CompCalc {
				for key, pv := range n.Props {
					if strings.TrimSpace(key) == "" || slices.Contains(live, key) {
						continue
					}
					if slices.ContainsFunc(live, func(name string) bool { return dsl.HasWord(pv.Expr, name) }) {
						live = append(live, key)
					}
				}
			}
			for _, act := range []string{n.Props["do"].Expr, propText(n.Props["do"])} {
				if name, _, ok := strings.Cut(act, "="); ok {
					if trimmed := strings.TrimSpace(name); trimmed != "" && !slices.Contains(live, trimmed) {
						live = append(live, trimmed)
					}
				}
			}
		})
		if len(live) == before {
			break
		}
	}
	return live
}

func propText(pv PropValue) string {
	text, _ := pv.Raw.(string)
	return text
}

// tidySchedule 去掉日程上的 current：每一步都写了时间、且有起止时段时是安排而不是进度，不该显示成已完成。
func tidySchedule(n *Node) {
	if pv, ok := n.Props["current"]; !ok || strings.ContainsFunc(pv.Expr, unicode.IsLetter) {
		return
	}
	span := false
	for _, step := range n.Children {
		if step.Type != CompStep {
			continue
		}
		at := propText(step.Props["time"])
		if !strings.Contains(at, ":") && !strings.Contains(at, "：") {
			return
		}
		span = span || strings.Count(at, ":")+strings.Count(at, "：") > 1
	}
	if span {
		delete(n.Props, "current")
		n.PropOrder = slices.DeleteFunc(n.PropOrder, func(key string) bool { return key == "current" })
	}
}

// countChecks 给按勾选计数的进度条填上已勾数量与总数。
func countChecks(roots []*ResolvedNode, values map[string]any) {
	done, total := 0, 0
	var bars []*ResolvedNode
	var walk func(nodes []*ResolvedNode)
	walk = func(nodes []*ResolvedNode) {
		for _, n := range nodes {
			switch {
			case n.Type == CompProgress && propBool(n.Props, "checks"):
				bars = append(bars, n)
			case n.Type == CompCheck:
				total++
				name := propString(n.Props, "name", "id")
				if checkValueOn(values[name], checkHasValue(n.Props), formatAny(n.Props["value"])) {
					done++
				}
			}
			walk(n.Children)
		}
	}
	walk(roots)
	for _, n := range bars {
		n.Props["value"], n.Props["max"] = float64(done), float64(max(total, 1))
	}
}

// groupStats 把连续的数值卡并成一行，避免一个个竖着排开；已在 Row 或 Grid 中的保持原样。
func groupStats(nodes []*ResolvedNode) []*ResolvedNode {
	out := make([]*ResolvedNode, 0, len(nodes))
	for i := 0; i < len(nodes); {
		n := nodes[i]
		end := i
		for end < len(nodes) && nodes[end].Type == CompStat {
			end++
		}
		if end-i < 2 {
			if n.Type != CompRow && n.Type != CompGrid && len(n.Children) > 0 {
				n.Children = groupStats(n.Children)
			}
			out = append(out, n)
			i++
			continue
		}
		out = append(out, &ResolvedNode{
			Type: CompRow, Path: n.Path + "r", Props: map[string]any{"gap": float64(theme.Space16)},
			Children: nodes[i:end:end], Complete: true, OpenComplete: true, Synthetic: true,
		})
		i = end
	}
	return out
}

// sliderStart 返回滑块的初始值：未指定时，范围跨过 0 取 0，否则取中间，避免一出来就停在最边上。
func sliderStart(props map[string]any, minV, maxV, step float64) float64 {
	start := minV + (maxV-minV)/2
	if minV < 0 && maxV > 0 {
		start = 0
	}
	// 作者写明的初始值不按步长取整，否则和正文里的数对不上。
	return clampStep(propFloat(props, clampStep(start, minV, maxV, step), "default", "value"), minV, maxV, 0)
}

// statText 是一张数值卡最终显示的文字；trend 为 1 上升、-1 下降、0 无方向。
type statText struct {
	value, note, tone string
	trend             int
}

// statTextOf 整理数值卡：计算出的小数收敛到两位，过长的单位移到旁边的说明里，变化量带上正负号。
func statTextOf(props map[string]any) statText {
	raw := props["value"]
	if f, ok := raw.(float64); ok {
		raw = roundTo(f, 2)
	}
	out := statText{value: formatNumericText(formatAny(raw))}
	unit, aside := strings.TrimSpace(propString(props, "unit")), ""
	if cut := strings.IndexAny(unit, "（("); cut > 0 {
		unit, aside = strings.TrimSpace(unit[:cut]), strings.Trim(unit[cut:], "（()） ")
	} else if utf8.RuneCountInString(unit) > statUnitRunes {
		unit, aside = "", unit
	}
	out.value = formatUnitValue(out.value, unit)
	delta := props["delta"]
	if delta == nil {
		delta = props["change"]
	}
	if f, ok := delta.(float64); ok {
		delta = ""
		if f = roundTo(f, 2); f != 0 {
			delta = formatNumericText(formatAny(f))
			if f > 0 {
				delta = "+" + delta.(string)
			}
		}
	}
	out.note = strings.TrimSpace(formatAny(delta))
	// 颜色名写进了 delta：只用来上色，不当文字显示。
	if slices.Contains([]string{"success", "danger", "warning", "accent", "muted", "neutral"}, out.note) {
		out.tone, out.note = out.note, ""
	}
	for _, mark := range []struct {
		glyphs string
		trend  int
	}{{"↑▲⬆", 1}, {"↓▼⬇", -1}} {
		if r, size := utf8.DecodeRuneInString(out.note); size > 0 && strings.ContainsRune(mark.glyphs, r) {
			out.note, out.trend = strings.TrimSpace(strings.TrimPrefix(out.note[size:], "\uFE0F")), mark.trend
		}
	}
	switch {
	case aside == "":
	case out.note == "":
		out.note = aside
	default:
		out.note += " · " + aside
	}
	return out
}
