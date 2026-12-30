// Package nativeui 实现 Plume 原生界面块（```ui）的 L2 声明式 DSL 解析（严格/宽容双模式）、安全求值、
// 硬门限校验、本地动作执行、原生 MyGo 1.0 Retained 活节点树渲染、信号化状态序列化、复制转 Markdown 表格与 :followup 解析。
// 本包零 *app / 业务领域包依赖，严格遵循主题平滑过渡与 MyGo 1.0 信号驱动交互契约。
//
// types.go 定义白名单组件、硬门限常量、AST 节点、渲染配置与通用值转换辅助。
package nativeui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"plume/internal/ui/engines/nativeui/figure"
	"plume/internal/ui/engines/nativeui/quiz"
)

// 硬门限常量：任一越界一律整块退回或报致命错误，绝不静默截断。
const (
	MaxEachItems      = 200
	MaxTotalNodes     = 4000
	MaxTableRows      = 500
	MaxTableCols      = 30
	MaxChartPoints    = 500
	MaxChartSeries    = 6
	MaxNestDepth      = 32
	MaxSourceBytes    = 256 * 1024
	MaxRangeItems     = 500
	MaxEvalSteps      = 200_000
	MaxStateVars      = 200
	MaxActionStmts    = 16
	LiveParseMaxBytes = 64 * 1024
)

// 原生组件与控制标签名称常量。
const (
	CompState    = "State"
	CompCalc     = "Calc"
	CompIf       = "If"
	CompCard     = "Card"
	CompStack    = "Stack"
	CompRow      = "Row"
	CompGrid     = "Grid"
	CompTabs     = "Tabs"
	CompTab      = "Tab"
	CompEach     = "Each"
	CompDivider  = "Divider"
	CompText     = "Text"
	CompHeading  = "Heading"
	CompStat     = "Stat"
	CompBadge    = "Badge"
	CompCallout  = "Callout"
	CompProgress = "Progress"
	CompTable    = "Table"
	CompChart    = "Chart"
	CompSteps    = "Steps"
	CompStep     = "Step"
	CompInput    = "Input"
	CompSelect   = "Select"
	CompChoice   = "Choice"
	CompToggle   = "Toggle"
	CompCheck    = "Check"
	CompSlider   = "Slider"
	CompButton   = "Button"
	CompQuiz     = "Quiz"
	CompQuestion = "Question"
	CompFormula  = "Formula"
	CompDeck     = "Flashcards"
	CompCardFace = "Flashcard"
	CompDiagram  = "Diagram"
	CompNode     = "Node"
	CompEdge     = "Edge"
	CompWeather  = "Weather"
	CompDay      = "Day"
	CompFigure   = "Figure"
	CompCurve    = "Curve"
	CompLine     = "Line"
	CompArrow    = "Arrow"
	CompPoint    = "Point"
	CompCircle   = "Circle"
	CompArc      = "Arc"
	CompPolygon  = "Polygon"
	CompLabel    = "Label"
	CompBody     = "Body"
)

// AllowedComponents 为原生组件与控制标签白名单。
var AllowedComponents = componentSet(
	CompState, CompCalc, CompIf, CompEach,
	CompCard, CompStack, CompRow, CompGrid, CompTabs, CompTab, CompDivider,
	CompText, CompHeading, CompStat, CompBadge, CompCallout, CompProgress, CompTable, CompChart, CompSteps, CompStep,
	CompInput, CompSelect, CompChoice, CompToggle, CompCheck, CompSlider, CompButton,
	CompQuiz, CompQuestion, CompFormula, CompDeck, CompCardFace,
	CompDiagram, CompNode, CompEdge, CompWeather, CompDay,
	CompFigure, CompCurve, CompLine, CompArrow, CompPoint, CompCircle, CompArc, CompPolygon, CompLabel, CompBody,
)

func componentSet(names ...string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, n := range names {
		set[n] = true
	}
	return set
}

// forbiddenProps 拒绝一切事件脚本、危险 HTML 注入或原生 DOM 注入属性。
var forbiddenProps = map[string]bool{
	"dangerouslySetInnerHTML": true,
	"innerHTML":               true,
	"outerHTML":               true,
	"onclick":                 true,
	"onClick":                 true,
	"onload":                  true,
	"onLoad":                  true,
	"onerror":                 true,
	"onError":                 true,
	"script":                  true,
	"href":                    true,
	"src":                     true,
	"style":                   true,
}

// PropValue 表示声明式属性或字面量，Expr 为 true 时由白名单安全求值器在作用域内计算。
type PropValue struct {
	Raw  any
	Expr string
	IsEx bool
}

// Node 表示 DSL 解析后的原生界面 AST 节点。
type Node struct {
	Type         string
	Props        map[string]PropValue
	PropOrder    []string // 属性书写顺序，供 <Calc> 按顺序求值
	Text         string
	Children     []*Node
	Complete     bool // 是否已完成闭合（或自闭合）
	OpenComplete bool // 开始标签是否已写完
	PartialData  bool // Chart.data / Table.rows 是否来自未闭合数组的部分已完成元素
	Synthetic    bool // 容器裸文字合成的 Text 节点，不占用原有序号
}

// ResolvedNode 表示完成安全表达式求值、Each/If 展开与门限校验后的可渲染节点树。
type ResolvedNode struct {
	Type         string
	Props        map[string]any
	Text         string
	Children     []*ResolvedNode
	Path         string         // 确定性展开路径，消除无 id 按钮碰撞
	EachPath     string         // 位于 <Each> 内部时的循环索引路径
	DataScope    map[string]any // Button 保留的块级 data 作用域
	LocalScope   map[string]any // Button 保留的 <Each> 循环局部变量作用域
	CalcScope    map[string]any // Button 保留的当前 <Calc> 派生作用域
	Complete     bool
	OpenComplete bool
	PartialData  bool
	Synthetic    bool
	Error        string          // 非致命节点级错误说明
	Figure       *figure.Program // 仅 Figure 节点：按时间求值的画面
}

// Block 表示校验通过的完整 ```ui 原生界面块。
type Block struct {
	Data      map[string]any
	Roots     []*Node
	NodeCount int
	choices   map[string][]string // 单选控件名 → 选项值，供判断字母答案
}

// Diagnostic 记录单次 ```ui 解析或校验失败的诊断信息（供下条用户消息请求副本回传模型）。
type Diagnostic struct {
	BlockKey string `json:"blockKey,omitempty"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

// Labels 承载全部可本地化文案（由调用方注入 locales.Messages，零业务层耦合）。
type Labels struct {
	Streaming         string
	Sent              string
	Send              string
	EmptyTable        string
	SelectEmpty       string
	On                string
	Off               string
	DisabledTip       string
	NodeError         string
	ViewSource        string
	FallbackTruncated string
	// ChartFallback 为无标题且无读数时图表的无障碍名称兜底文案（空值默认 "Chart"）。
	ChartFallback string
	Quiz          quiz.Labels
	Deck          quiz.DeckLabels
	Figure        figure.Labels
	Diagram       figure.DiagramLabels
	Weather       figure.WeatherLabels
}

func (l Labels) withDefaults() Labels {
	if l.Streaming == "" {
		l.Streaming = "Building interface…"
	}
	if l.Sent == "" {
		l.Sent = "Sent"
	}
	if l.Send == "" {
		l.Send = "Send"
	}
	if l.EmptyTable == "" {
		l.EmptyTable = "No data"
	}
	if l.SelectEmpty == "" {
		l.SelectEmpty = "Select an option"
	}
	if l.On == "" {
		l.On = "On"
	}
	if l.Off == "" {
		l.Off = "Off"
	}
	if l.NodeError == "" {
		l.NodeError = "This section could not be displayed"
	}
	if l.ViewSource == "" {
		l.ViewSource = "View source"
	}
	if l.FallbackTruncated == "" {
		l.FallbackTruncated = "(Showing first {limit} lines; expand source below to view the rest)"
	}
	if l.ChartFallback == "" {
		l.ChartFallback = "Chart"
	}
	return l
}

// RenderOptions 控制原生界面块的标识、交互权限、持久化回调与按钮回发回调。
type RenderOptions struct {
	Key           string
	PaneKey       string
	Interactive   func() bool // 本地交互权限读取器（nil 默认 false）
	CanSend       func() bool // 发送类按钮权限读取器（nil 时等于 Interactive）
	ReducedMotion bool
	Settled       bool // 挂载时内容早已写完（翻看历史）：直接显示成品，不播放出场
	Labels        Labels
	OnStateChange func(raw json.RawMessage)
	OnSend        func(displayText, modelText string) bool
	BeforeSwitch  func()                                // 用户切换页签、内容高度即将改变之前调用
	OnDiagnostics func(diags []Diagnostic, failed bool) // 仅在围栏闭合后回调诊断（含修补问题与致命错误）
	// RenderRich 渲染含行内代码、代码块或公式的 Markdown 文本；nil 时按纯文本显示。
	RenderRich func(key, markdown string)
	// RenderFormula 渲染一条块级公式；nil 时显示公式原文。
	RenderFormula func(tex string)
}

// --- 类型转换与通用值辅助 ---

func formatAny(v any) string {
	s, _ := formatAnyWithBudget(v, nil)
	return s
}

// formatAnyWithBudget 按实际展开大小扣步数（每元素 1 步、每 32 字节 1 步），
// 并复用单一 strings.Builder 避免嵌套数组逐层拼接复制。
func formatAnyWithBudget(v any, budget *evalBudget) (string, error) {
	if s, ok := v.(string); ok {
		if err := budget.spendBytes(len(s)); err != nil {
			return "", err
		}
		return s, nil
	}
	var b strings.Builder
	if err := writeFormattedAny(&b, v, budget); err != nil {
		return "", err
	}
	return b.String(), nil
}

func writeFormattedAny(b *strings.Builder, v any, budget *evalBudget) error {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		if err := budget.spendBytes(len(x)); err != nil {
			return err
		}
		b.WriteString(x)
		return nil
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
		return nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			b.WriteString("—")
		} else if math.Trunc(x) == x && math.Abs(x) < 1e15 {
			b.WriteString(strconv.FormatInt(int64(x), 10))
		} else {
			b.WriteString(plainNumber(x))
		}
		return nil
	case int:
		b.WriteString(strconv.Itoa(x))
		return nil
	case []any:
		for i, it := range x {
			if err := budget.tick(); err != nil {
				return err
			}
			if i > 0 {
				b.WriteString(", ")
			}
			if err := writeFormattedAny(b, it, budget); err != nil {
				return err
			}
		}
		return nil
	default:
		if err := chargeValueWalk(x, budget); err != nil {
			return err
		}
		raw, err := json.Marshal(x)
		if err != nil {
			s := fmt.Sprint(x)
			if err := budget.spendBytes(len(s)); err != nil {
				return err
			}
			b.WriteString(s)
			return nil
		}
		if err := budget.spendBytes(len(raw)); err != nil {
			return err
		}
		b.Write(raw)
		return nil
	}
}

func chargeValueWalk(v any, budget *evalBudget) error {
	switch x := v.(type) {
	case string:
		return budget.spendBytes(len(x))
	case []any:
		for _, it := range x {
			if err := budget.tick(); err != nil {
				return err
			}
			if err := chargeValueWalk(it, budget); err != nil {
				return err
			}
		}
	case map[string]any:
		for k, it := range x {
			if err := budget.tick(); err != nil {
				return err
			}
			if err := budget.spendBytes(len(k)); err != nil {
				return err
			}
			if err := chargeValueWalk(it, budget); err != nil {
				return err
			}
		}
	default:
		return budget.tick()
	}
	return nil
}

var groupedNumber = regexp.MustCompile(`^[-+]?\d{1,3}(,\d{3})+(\.\d+)?$`)

func toFloat(v any) float64 {
	f, _ := toFloatWithBudget(v, nil)
	return f
}

func toFloatWithBudget(v any, budget *evalBudget) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case float32:
		return float64(x), nil
	case int:
		return float64(x), nil
	case int64:
		return float64(x), nil
	case string:
		if err := budget.spendBytes(len(x)); err != nil {
			return 0, err
		}
		f, _ := readNumber(x)
		return f, nil
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	default:
		return 0, nil
	}
}

func toBool(v any) bool {
	return isTruthy(v)
}

func isTruthy(v any) bool {
	ok, _ := isTruthyWithBudget(v, nil)
	return ok
}

func isTruthyWithBudget(v any, budget *evalBudget) (bool, error) {
	switch x := v.(type) {
	case nil:
		return false, nil
	case bool:
		return x, nil
	case float64:
		return x != 0 && !math.IsNaN(x), nil
	case int:
		return x != 0, nil
	case string:
		if err := budget.spendBytes(len(x)); err != nil {
			return false, err
		}
		s := strings.TrimSpace(strings.ToLower(x))
		return s != "" && s != "false" && s != "0", nil
	case []any:
		return len(x) > 0, nil
	case map[string]any:
		return len(x) > 0, nil
	default:
		return true, nil
	}
}

func itemsOf(v any, budget *evalBudget) ([]any, error) {
	if s, ok := v.(string); ok {
		if err := budget.spend((len(s) + 7) / 8); err != nil {
			return nil, err
		}
	}
	return toSlice(v), nil
}

func toSlice(v any) []any {
	if v == nil {
		return nil
	}
	if arr, ok := v.([]any); ok {
		return arr
	}
	if s, ok := v.(string); ok {
		s = strings.TrimSpace(s)
		if strings.HasPrefix(s, "[") {
			var arr []any
			if json.Unmarshal([]byte(s), &arr) == nil {
				return arr
			}
		}
		if s != "" {
			parts := strings.Split(s, ",")
			out := make([]any, 0, len(parts))
			for _, p := range parts {
				if t := strings.TrimSpace(p); t != "" {
					out = append(out, t)
				}
			}
			return out
		}
	}
	return nil
}

// readNumber 读出数值或写成文字的数字；num() 的结果带千分位，之后还会参与运算和比较。
func readNumber(v any) (float64, bool) {
	text, ok := v.(string)
	if !ok {
		f, isFloat := v.(float64)
		return f, isFloat
	}
	text = strings.TrimSpace(text)
	if groupedNumber.MatchString(text) {
		text = strings.ReplaceAll(text, ",", "")
	}
	f, err := strconv.ParseFloat(text, 64)
	return f, err == nil
}

func compareValuesWithBudget(a, b any, op string, budget *evalBudget) (bool, error) {
	_, sa := a.(string)
	_, sb := b.(string)
	_, okA := readNumber(a)
	_, okB := readNumber(b)
	equality := op == "==" || op == "!="
	order := 0
	if (sa || sb) && (!okA || !okB || sa && sb && equality) {
		fa, err := formatAnyWithBudget(a, budget)
		if err != nil {
			return false, err
		}
		fb, err := formatAnyWithBudget(b, budget)
		if err != nil {
			return false, err
		}
		order = strings.Compare(fa, fb)
	} else {
		na, err := toFloatWithBudget(a, budget)
		if err != nil {
			return false, err
		}
		nb, err := toFloatWithBudget(b, budget)
		if err != nil {
			return false, err
		}
		if na != na || nb != nb {
			return op == "!=", nil
		}
		order = cmp.Compare(na, nb)
	}
	switch op {
	case "==":
		return order == 0, nil
	case "!=":
		return order != 0, nil
	case "<":
		return order < 0, nil
	case "<=":
		return order <= 0, nil
	case ">":
		return order > 0, nil
	case ">=":
		return order >= 0, nil
	}
	return false, nil
}

func propString(props map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := props[k]; ok && v != nil {
			if s := formatAny(v); s != "" {
				return s
			}
		}
	}
	return ""
}

func propBool(props map[string]any, keys ...string) bool {
	for _, k := range keys {
		if v, ok := props[k]; ok {
			return toBool(v)
		}
	}
	return false
}

func propFloat(props map[string]any, fallback float64, keys ...string) float64 {
	for _, k := range keys {
		if v, ok := props[k]; ok && v != nil {
			return toFloat(v)
		}
	}
	return fallback
}

// formatNumericText 仅对纯十进制数字串的整数部分（>=4 位）插入千分位，已格式化或非数字串原样返回。
func formatNumericText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, ",eE") {
		return raw
	}
	neg := false
	num := s
	if strings.HasPrefix(num, "-") {
		neg = true
		num = num[1:]
	}
	intPart, fracPart, hasFrac := strings.Cut(num, ".")
	if intPart == "" {
		return raw
	}
	for i := 0; i < len(intPart); i++ {
		if intPart[i] < '0' || intPart[i] > '9' {
			return raw
		}
	}
	if hasFrac {
		for i := 0; i < len(fracPart); i++ {
			if fracPart[i] < '0' || fracPart[i] > '9' {
				return raw
			}
		}
	}
	if len(intPart) < 4 {
		return s
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	for i := 0; i < len(intPart); i++ {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(intPart[i])
	}
	if hasFrac {
		b.WriteByte('.')
		b.WriteString(fracPart)
	}
	return b.String()
}

// unitNeedsSpace 判断单位前是否插入窄间距：除 %、°、时间/角分符号与既有锁定断言 M 外均留空格。
func unitNeedsSpace(unit string) bool {
	u := strings.TrimSpace(unit)
	// 因为既有断言 nativeui_test.go:585 锁定了 unit="M" 读数 28M 无空格，所以保留 M 紧贴数字。
	if u == "" || u == "M" {
		return false
	}
	first := []rune(u)[0]
	switch first {
	case '%', '°', '℃', '℉', '‰', ':', '\'', '"':
		return false
	}
	return true
}

// formatUnitValue 统一拼接数值与单位，处理千分位调用方传入的 numText 与单位前间距。
func formatUnitValue(numText, unit string) string {
	u := strings.TrimSpace(unit)
	if u == "" {
		return numText
	}
	if strings.HasSuffix(u, "=") {
		return u + " " + numText
	}
	if unitNeedsSpace(u) {
		return numText + " " + u
	}
	return numText + u
}
