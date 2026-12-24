// Package nativeui 实现 Plume 原生界面块（```ui）的 L2 声明式 DSL 解析（严格/宽容双模式）、安全求值、
// 硬门限校验、本地动作执行、原生 MyGo 1.0 Retained 活节点树渲染、信号化状态序列化、复制转 Markdown 表格与 :followup 解析。
// 本包零 *app / 业务领域包依赖，严格遵循主题平滑过渡与 MyGo 1.0 信号驱动交互契约。
//
// types.go 定义白名单组件、硬门限常量、AST 节点、渲染配置与通用值转换辅助。
package nativeui

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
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
	CompInput    = "Input"
	CompSelect   = "Select"
	CompChoice   = "Choice"
	CompToggle   = "Toggle"
	CompSlider   = "Slider"
	CompButton   = "Button"
)

// AllowedComponents 为原生组件与控制标签白名单。
var AllowedComponents = map[string]bool{
	CompState:    true,
	CompCalc:     true,
	CompIf:       true,
	CompCard:     true,
	CompStack:    true,
	CompRow:      true,
	CompGrid:     true,
	CompTabs:     true,
	CompTab:      true,
	CompEach:     true,
	CompDivider:  true,
	CompText:     true,
	CompHeading:  true,
	CompStat:     true,
	CompBadge:    true,
	CompCallout:  true,
	CompProgress: true,
	CompTable:    true,
	CompChart:    true,
	CompInput:    true,
	CompSelect:   true,
	CompChoice:   true,
	CompToggle:   true,
	CompSlider:   true,
	CompButton:   true,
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
	Error        string // 非致命节点级错误说明
}

// Block 表示校验通过的完整 ```ui 原生界面块。
type Block struct {
	Data      map[string]any
	Roots     []*Node
	NodeCount int
}

// Diagnostic 记录单次 ```ui 解析或校验失败的诊断信息（供下条用户消息请求副本回传模型）。
type Diagnostic struct {
	BlockKey string `json:"blockKey,omitempty"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

// Labels 承载全部可本地化文案（由调用方注入 locales.Messages，零业务层耦合）。
type Labels struct {
	Streaming   string
	Sent        string
	Send        string
	EmptyTable  string
	SelectEmpty string
	On          string
	Off         string
	DisabledTip string
}

func (l Labels) withDefaults() Labels {
	if l.Streaming == "" {
		l.Streaming = "正在构建界面…"
	}
	if l.Sent == "" {
		l.Sent = "已发送"
	}
	if l.Send == "" {
		l.Send = "发送"
	}
	if l.EmptyTable == "" {
		l.EmptyTable = "暂无数据"
	}
	if l.SelectEmpty == "" {
		l.SelectEmpty = "请选择"
	}
	if l.On == "" {
		l.On = "开启"
	}
	if l.Off == "" {
		l.Off = "关闭"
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
	Labels        Labels
	OnStateChange func(raw json.RawMessage)
	OnSend        func(displayText, modelText string) bool
}

// canSendReader 返回带 send 按钮的权限读取器，未配置时回退到 Interactive。
func (o RenderOptions) canSendReader() func() bool {
	if o.CanSend != nil {
		return o.CanSend
	}
	return o.Interactive
}

// --- 类型转换与通用值辅助 ---

func formatAny(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		if math.Trunc(x) == x && math.Abs(x) < 1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case []any:
		parts := make([]string, 0, len(x))
		for _, it := range x {
			parts = append(parts, formatAny(it))
		}
		return strings.Join(parts, ", ")
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprint(x)
		}
		return string(b)
	}
}

func toFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	case bool:
		if x {
			return 1
		}
		return 0
	default:
		return 0
	}
}

func toBool(v any) bool {
	return isTruthy(v)
}

func isTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && !math.IsNaN(x)
	case int:
		return x != 0
	case string:
		s := strings.TrimSpace(strings.ToLower(x))
		return s != "" && s != "false" && s != "0"
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	default:
		return true
	}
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

func compareValues(a, b any, op string) bool {
	_, sa := a.(string)
	_, sb := b.(string)
	if sa || sb {
		fa, fb := formatAny(a), formatAny(b)
		switch op {
		case "==":
			return fa == fb
		case "!=":
			return fa != fb
		case "<":
			return fa < fb
		case "<=":
			return fa <= fb
		case ">":
			return fa > fb
		case ">=":
			return fa >= fb
		}
	}
	na, nb := toFloat(a), toFloat(b)
	switch op {
	case "==":
		return na == nb
	case "!=":
		return na != nb
	case "<":
		return na < nb
	case "<=":
		return na <= nb
	case ">":
		return na > nb
	case ">=":
		return na >= nb
	}
	return false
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
