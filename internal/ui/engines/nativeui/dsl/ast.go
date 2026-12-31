// ast.go 定义 ```ui 白名单组件、硬门限常量、AST 数据结构、脚本注入拦截与孤立子节点归位辅助。
package dsl

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 硬门限常量：任一越界一律整块退回或报致命错误，绝不静默截断。
const (
	MaxEachItems       = 200
	MaxFigureEachItems = 500 // 图形里的一项只是一段线或一个点，比正文组件便宜得多，和 range() 的上限一致
	MaxTotalNodes      = 4000
	MaxTableRows       = 500
	MaxTableCols       = 30
	MaxChartPoints     = 500
	MaxChartSeries     = 6
	MaxNestDepth       = 32
	MaxSourceBytes     = 256 * 1024
	MaxRangeItems      = 500
	MaxEvalSteps       = 200_000
	MaxStateVars       = 200
	MaxActionStmts     = 16
	LiveParseMaxBytes  = 64 * 1024
	MaxDiagnostics     = 200
	MaxExprDepth       = 64
	MaxExprStringBytes = 64 * 1024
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

// ErrStreamingJSON 标识 JSON 写法在流式未闭合时等待完整输出后再解析。
var ErrStreamingJSON = errors.New("streaming_json_pending")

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

// IsForbiddenPropName 判断属性名是否命中脚本或注入禁用清单（含一切 on* 事件属性）。
func IsForbiddenPropName(k string) bool {
	if forbiddenProps[k] {
		return true
	}
	low := strings.ToLower(k)
	return strings.HasPrefix(low, "on") && len(low) > 2
}

// PropValue 表示声明式属性或字面量，IsEx 为 true 时由白名单安全求值器在作用域内计算。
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

// SetProp 写入节点属性并在已记录顺序时维持 PropOrder 一致。
func (n *Node) SetProp(key string, value PropValue) {
	if _, ok := n.Props[key]; !ok && len(n.PropOrder) > 0 {
		n.PropOrder = append(n.PropOrder, key)
	}
	n.Props[key] = value
}

// Mentions 报告节点的文字或属性是否用到完整标识符 name。
func (n *Node) Mentions(name string) bool {
	if HasWord(n.Text, name) {
		return true
	}
	for _, pv := range n.Props {
		if HasWord(pv.Expr, name) || RawHasWord(pv.Raw, name) {
			return true
		}
	}
	return false
}

// Block 表示解析完成后的 ```ui 原生界面块 AST。
type Block struct {
	Data      map[string]any
	Roots     []*Node
	NodeCount int
	Choices   map[string][]string // 单选控件名 → 选项值，供判断字母答案
	FromJSON  bool                // 是否来自 JSON 组件树输入
}

// Diagnostic 记录单次 ```ui 解析或校验失败的诊断信息（供下条用户消息请求副本回传模型）。
type Diagnostic struct {
	BlockKey string `json:"blockKey,omitempty"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

// scriptScheme 匹配能执行的脚本地址：链接或属性值以它开头，或后面跟着调用、赋值；「JavaScript: 基础题」这样的标题不算。
var scriptScheme = regexp.MustCompile(`(?i)(?:\]\(|[=:{]\s*["'])\s*(?:java|vb)script:[!-~]|(?:java|vb)script:\s*[\w$./+]*[(=%\[\x60]`)

// Executable 报告内容里是否夹带可执行的脚本。引号里提到 <script> 是在讲网页知识，界面只当文字画，不算。
func Executable(src string) bool {
	if scriptScheme.MatchString(src) {
		return true
	}
	low := strings.ToLower(src)
	if !strings.Contains(low, "<script") {
		return false
	}
	inTag, quote := false, byte(0)
	for i := range len(low) {
		ch := low[i]
		switch {
		case quote != 0:
			if ch == quote && low[i-1] != '\\' {
				quote = 0
			}
		case strings.HasPrefix(low[i:], "<script"):
			return true
		case ch == '<':
			inTag = true
		case ch == '>':
			inTag = false
		case inTag && (ch == '"' || ch == '\''):
			quote = ch
		}
	}
	return false
}

// strayHome 是只能放在特定容器里的标签；模型有时提前结束容器，把它们写到了外面。
var strayHome = map[string]string{
	CompQuestion: CompQuiz,
	CompCardFace: CompDeck,
	CompStep:     CompSteps,
	CompTab:      CompTabs,
	CompNode:     CompDiagram,
	CompEdge:     CompDiagram,
	CompDay:      CompWeather,
}

// GatherStrays 把写在外面的题目、卡片、步骤等收回紧挨着的前一个容器；前面没有容器时补一个。
func GatherStrays(nodes []*Node, within []string) []*Node {
	out := make([]*Node, 0, len(nodes))
	var last *Node
	for _, n := range nodes {
		n.Children = GatherStrays(n.Children, append(slices.Clip(within), n.Type))
		home := strayHome[n.Type]
		if home == "" || slices.Contains(within, home) {
			out = append(out, n)
			last = n
			continue
		}
		if last == nil || last.Type != home {
			last = &Node{Type: home, Props: map[string]PropValue{}, OpenComplete: true, Complete: n.Complete}
			out = append(out, last)
		}
		last.Children = append(last.Children, n)
	}
	return out
}

// RawHasWord 递归检查属性原始字面量值中是否出现完整标识符 word。
func RawHasWord(raw any, word string) bool {
	if word == "" {
		return false
	}
	switch v := raw.(type) {
	case string:
		return HasWord(v, word)
	case []any:
		return slices.ContainsFunc(v, func(it any) bool { return RawHasWord(it, word) })
	case map[string]any:
		for _, it := range v {
			if RawHasWord(it, word) {
				return true
			}
		}
	}
	return false
}

// HasWord 报告 text 中是否出现完整的标识符 word。
func HasWord(text, word string) bool {
	if word == "" {
		return false
	}
	part := func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	for at := 0; ; {
		i := strings.Index(text[at:], word)
		if i < 0 {
			return false
		}
		start, end := at+i, at+i+len(word)
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[end:])
		if (start == 0 || !part(before)) && (end == len(text) || !part(after)) {
			return true
		}
		at = end
	}
}
