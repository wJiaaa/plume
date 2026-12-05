// Package nativeui 实现 Plume 原生界面块（```ui）的 L2 声明式 DSL 解析、安全求值、
// 4 大硬门限校验、22 类原生 MyGo 组件渲染、状态序列化、复制转 Markdown 表格与 :followup 解析。
// 本包零 *app / 业务领域包依赖，严格遵循主题平滑过渡与 MyGo 交互契约。
//
// types.go 定义 22 类白名单组件、4 大硬门限常量、AST 节点与渲染配置类型。
package nativeui

import "encoding/json"

// 四大硬门限常量：任一越界一律整块退回源码并产出诊断，绝不静默截断。
const (
	MaxEachItems   = 200
	MaxTotalNodes  = 4000
	MaxTableRows   = 500
	MaxTableCols   = 30
	MaxChartPoints = 500
	MaxChartSeries = 6
	MaxNestDepth   = 32
	MaxSourceBytes = 256 * 1024
)

// 22 类原生组件名称常量。
const (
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

// AllowedComponents 为完整 22 类原生组件白名单。
var AllowedComponents = map[string]bool{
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
	Type     string
	Props    map[string]PropValue
	Text     string
	Children []*Node
}

// ResolvedNode 表示完成安全表达式求值、Each 展开与 4 大硬门限校验后的静态可渲染节点树。
type ResolvedNode struct {
	Type       string
	Props      map[string]any
	Text       string
	Children   []*ResolvedNode
	Path       string         // 确定性展开路径，消除无 id 按钮碰撞
	EachPath   string         // 位于 <Each> 内部时的循环索引路径
	DataScope  map[string]any // Button 保留的块级 data 作用域
	LocalScope map[string]any // Button 保留的 <Each> 循环局部变量作用域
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
	Interactive   bool // 仅顶层助手完整回复为 true；用户气泡、流式未完与中断后必须为 false
	ReducedMotion bool
	Labels        Labels
	OnStateChange func(raw json.RawMessage)
	OnSend        func(displayText, modelText string) bool
}
