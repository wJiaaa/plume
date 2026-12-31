// Package nativeui 实现 Plume 原生界面块（```ui）的 L2 声明式 DSL 解析（严格/宽容双模式）、安全求值、
// 硬门限校验、本地动作执行、原生 MyGo 1.0 Retained 活节点树渲染、信号化状态序列化、复制转 Markdown 表格与 :followup 解析。
// 本包零 *app / 业务领域包依赖，严格遵循主题平滑过渡与 MyGo 1.0 信号驱动交互契约。
//
// types.go 复用 nativeui/dsl 的白名单组件、硬门限与 AST 类型，并定义渲染节点树、文案与配置。
package nativeui

import (
	"encoding/json"

	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/engines/nativeui/figure"
	"plume/internal/ui/engines/nativeui/quiz"
)

// 硬门限常量：任一越界一律整块退回或报致命错误，绝不静默截断。
const (
	MaxEachItems      = dsl.MaxEachItems
	MaxTotalNodes     = dsl.MaxTotalNodes
	MaxTableRows      = dsl.MaxTableRows
	MaxTableCols      = dsl.MaxTableCols
	MaxChartPoints    = dsl.MaxChartPoints
	MaxChartSeries    = dsl.MaxChartSeries
	MaxNestDepth      = dsl.MaxNestDepth
	MaxSourceBytes    = dsl.MaxSourceBytes
	MaxRangeItems     = dsl.MaxRangeItems
	MaxEvalSteps      = dsl.MaxEvalSteps
	MaxStateVars      = dsl.MaxStateVars
	MaxActionStmts    = dsl.MaxActionStmts
	LiveParseMaxBytes = dsl.LiveParseMaxBytes
)

// 原生组件与控制标签名称常量。
const (
	CompState    = dsl.CompState
	CompCalc     = dsl.CompCalc
	CompIf       = dsl.CompIf
	CompCard     = dsl.CompCard
	CompStack    = dsl.CompStack
	CompRow      = dsl.CompRow
	CompGrid     = dsl.CompGrid
	CompTabs     = dsl.CompTabs
	CompTab      = dsl.CompTab
	CompEach     = dsl.CompEach
	CompDivider  = dsl.CompDivider
	CompText     = dsl.CompText
	CompHeading  = dsl.CompHeading
	CompStat     = dsl.CompStat
	CompBadge    = dsl.CompBadge
	CompCallout  = dsl.CompCallout
	CompProgress = dsl.CompProgress
	CompTable    = dsl.CompTable
	CompChart    = dsl.CompChart
	CompSteps    = dsl.CompSteps
	CompStep     = dsl.CompStep
	CompInput    = dsl.CompInput
	CompSelect   = dsl.CompSelect
	CompChoice   = dsl.CompChoice
	CompToggle   = dsl.CompToggle
	CompCheck    = dsl.CompCheck
	CompSlider   = dsl.CompSlider
	CompButton   = dsl.CompButton
	CompQuiz     = dsl.CompQuiz
	CompQuestion = dsl.CompQuestion
	CompFormula  = dsl.CompFormula
	CompDeck     = dsl.CompDeck
	CompCardFace = dsl.CompCardFace
	CompDiagram  = dsl.CompDiagram
	CompNode     = dsl.CompNode
	CompEdge     = dsl.CompEdge
	CompWeather  = dsl.CompWeather
	CompDay      = dsl.CompDay
	CompFigure   = dsl.CompFigure
	CompCurve    = dsl.CompCurve
	CompLine     = dsl.CompLine
	CompArrow    = dsl.CompArrow
	CompPoint    = dsl.CompPoint
	CompCircle   = dsl.CompCircle
	CompArc      = dsl.CompArc
	CompPolygon  = dsl.CompPolygon
	CompLabel    = dsl.CompLabel
	CompBody     = dsl.CompBody
)

// AllowedComponents 为原生组件与控制标签白名单。
var AllowedComponents = dsl.AllowedComponents

// PropValue 表示声明式属性或字面量，IsEx 为 true 时由白名单安全求值器在作用域内计算。
type PropValue = dsl.PropValue

// Node 表示 DSL 解析后的原生界面 AST 节点。
type Node = dsl.Node

// Block 表示校验通过的完整 ```ui 原生界面块。
type Block = dsl.Block

// Diagnostic 记录单次 ```ui 解析或校验失败的诊断信息（供下条用户消息请求副本回传模型）。
type Diagnostic = dsl.Diagnostic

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
	Redraw            string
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
		l.NodeError = "This part could not be drawn"
	}
	if l.Redraw == "" {
		l.Redraw = "Redraw"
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
	CanRedraw     func() bool                           // 整块画不出来时此刻能否请模型重画；nil 时不显示「重新画」
	OnRedraw      func()
	// RenderRich 渲染含行内代码、代码块或公式的 Markdown 文本；nil 时按纯文本显示。
	RenderRich func(key, markdown string)
	// RenderFormula 渲染一条块级公式；nil 时显示公式原文。
	RenderFormula func(tex string)
}

// --- 渲染层高频值辅助转发到 dsl 子包 ---

func formatAny(v any) string { return dsl.FormatAny(v) }
func toFloat(v any) float64  { return dsl.ToFloat(v) }
func toBool(v any) bool      { return dsl.ToBool(v) }
func isTruthy(v any) bool    { return dsl.IsTruthy(v) }
func toSlice(v any) []any    { return dsl.ToSlice(v) }
func roundTo(f float64, digits int) float64 {
	return dsl.RoundTo(f, digits)
}
func propString(props map[string]any, keys ...string) string { return dsl.PropString(props, keys...) }
func propBool(props map[string]any, keys ...string) bool     { return dsl.PropBool(props, keys...) }
func propFloat(props map[string]any, fallback float64, keys ...string) float64 {
	return dsl.PropFloat(props, fallback, keys...)
}
func formatNumericText(raw string) string         { return dsl.FormatNumericText(raw) }
func formatUnitValue(numText, unit string) string { return dsl.FormatUnitValue(numText, unit) }
func formatGroupedNumber(v float64, digits int, hasDigits bool) string {
	return dsl.FormatGroupedNumber(v, digits, hasDigits)
}
func truncateErrSnippet(s string) string { return dsl.TruncateErrSnippet(s) }
func isASCIIAlpha(b byte) bool           { return dsl.IsASCIIAlpha(b) }
func wordEnd(src string, pos, limit int, dash bool) int {
	return dsl.WordEnd(src, pos, limit, dash)
}
func scanQuoted(src string, pos int, quote byte) (string, int, error) {
	return dsl.ScanQuoted(src, pos, quote)
}
func scanBalanced(src string, pos int, openCh, closeCh byte) (string, int, error) {
	return dsl.ScanBalanced(src, pos, openCh, closeCh)
}
