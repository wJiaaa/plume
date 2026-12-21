// builder.go 提供面向 uischema.Document 与全量原子/复合/重型原生节点的类型安全 Go 构造辅助函数。
package uibuild

import "github.com/wJiaaa/plume/pkg/uischema"

// PageDoc 构造第一层独立主舞台页面（SlotPage）声明式文档。
func PageDoc(id, title string, nodes ...uischema.Node) uischema.Document {
	return uischema.Document{
		SchemaVersion: uischema.SchemaVersion,
		Slot:          uischema.SlotPage,
		ID:            id,
		Title:         title,
		Nodes:         nodes,
	}
}

// PanelDoc 构造第一层右侧面板（SlotPanel）声明式文档。
func PanelDoc(id, title string, nodes ...uischema.Node) uischema.Document {
	return uischema.Document{
		SchemaVersion: uischema.SchemaVersion,
		Slot:          uischema.SlotPanel,
		ID:            id,
		Title:         title,
		Nodes:         nodes,
	}
}

// SettingsDoc 构造第一层设置页（SlotSettings）声明式文档。
func SettingsDoc(id, title string, nodes ...uischema.Node) uischema.Document {
	return uischema.Document{
		SchemaVersion: uischema.SchemaVersion,
		Slot:          uischema.SlotSettings,
		ID:            id,
		Title:         title,
		Nodes:         nodes,
	}
}

// ToolCardDoc 构造第一层工具卡片（SlotToolCard）声明式文档。
func ToolCardDoc(id, title string, nodes ...uischema.Node) uischema.Document {
	return uischema.Document{
		SchemaVersion: uischema.SchemaVersion,
		Slot:          uischema.SlotToolCard,
		ID:            id,
		Title:         title,
		Nodes:         nodes,
	}
}

// ModalDoc 构造原生居中模态窗（SlotModal）声明式文档。
func ModalDoc(id, title string, modal *uischema.ModalSpec, nodes ...uischema.Node) uischema.Document {
	return uischema.Document{
		SchemaVersion: uischema.SchemaVersion,
		Slot:          uischema.SlotModal,
		ID:            id,
		Title:         title,
		Modal:         modal,
		Nodes:         nodes,
	}
}

// Heading 构造 1..3 级标题节点（level 为 0 时默认 2 级）。
func Heading(text string, level int) uischema.Node {
	return uischema.Node{Kind: uischema.NodeHeading, Text: text, Level: level}
}

// Text 构造正文文本节点，可选传入语义色阶。
func Text(text string, tone ...uischema.Tone) uischema.Node {
	n := uischema.Node{Kind: uischema.NodeText, Text: text}
	if len(tone) > 0 {
		n.Tone = tone[0]
	}
	return n
}

// MutedText 构造弱化辅助说明文本节点。
func MutedText(text string) uischema.Node {
	return uischema.Node{Kind: uischema.NodeText, Text: text, Muted: true}
}

// Badge 构造语义状态徽标节点。
func Badge(text string, tone uischema.Tone) uischema.Node {
	return uischema.Node{Kind: uischema.NodeBadge, Text: text, Tone: tone}
}

// Button 构造操作按钮节点，可选传入按钮视觉样式（缺省 secondary）。
func Button(id, label string, style ...uischema.ActionStyle) uischema.Node {
	n := uischema.Node{Kind: uischema.NodeButton, ID: id, Label: label}
	if len(style) > 0 {
		n.Style = style[0]
	}
	return n
}

// Input 构造单行文本输入控件节点。
func Input(id, label, value, placeholder string) uischema.Node {
	return uischema.Node{
		Kind:        uischema.NodeInput,
		ID:          id,
		Label:       label,
		Value:       value,
		Placeholder: placeholder,
	}
}

// SearchInput 构造绑定宿主本地状态键（bindState）的零 RPC 实时搜索输入框节点。
func SearchInput(id, label, placeholder, bindState string) uischema.Node {
	return uischema.Node{
		Kind:        uischema.NodeInput,
		ID:          id,
		Label:       label,
		Value:       "",
		Placeholder: placeholder,
		BindState:   bindState,
	}
}

// Toggle 构造布尔开关控件节点。
func Toggle(id, label string, value bool) uischema.Node {
	return uischema.Node{Kind: uischema.NodeToggle, ID: id, Label: label, Value: value}
}

// Select 构造单选下拉控件节点。
func Select(id, label, value string, opts ...uischema.Option) uischema.Node {
	return uischema.Node{
		Kind:    uischema.NodeSelect,
		ID:      id,
		Label:   label,
		Value:   value,
		Options: opts,
	}
}

// Row 构造水平排列容器节点。
func Row(gap int, children ...uischema.Node) uischema.Node {
	return uischema.Node{Kind: uischema.NodeRow, Gap: gap, Children: children}
}

// Stack 构造垂直堆叠容器节点。
func Stack(gap int, children ...uischema.Node) uischema.Node {
	return uischema.Node{Kind: uischema.NodeStack, Gap: gap, Children: children}
}

// Divider 构造水平分隔线节点，可选附带居中文案。
func Divider(label ...string) uischema.Node {
	n := uischema.Node{Kind: uischema.NodeDivider}
	if len(label) > 0 {
		n.Label = label[0]
	}
	return n
}

// KV 构造键值对信息行节点，可选开启等宽字体显示。
func KV(key, value string, mono ...bool) uischema.Node {
	n := uischema.Node{Kind: uischema.NodeKV, Key: key, Value: value}
	if len(mono) > 0 {
		n.Mono = mono[0]
	}
	return n
}

// Callout 构造语义提示块节点。
func Callout(title, text string, tone uischema.Tone, children ...uischema.Node) uischema.Node {
	return uischema.Node{
		Kind:     uischema.NodeCallout,
		Title:    title,
		Text:     text,
		Tone:     tone,
		Children: children,
	}
}

// Progress 构造确定进度条节点。
func Progress(label string, value, maxVal float64, tone uischema.Tone) uischema.Node {
	return uischema.Node{
		Kind:  uischema.NodeProgress,
		Label: label,
		Value: value,
		Max:   maxVal,
		Tone:  tone,
	}
}

// Stat 构造通用指标卡节点。
func Stat(label, value, delta string, tone uischema.Tone) uischema.Node {
	return uischema.Node{
		Kind: uischema.NodeStat,
		Stat: &uischema.StatSpec{
			Label: label,
			Value: value,
			Delta: delta,
			Tone:  tone,
			Mono:  true,
		},
	}
}

// Tab 构造单个页签定义，供 Tabs 组合使用。
func Tab(id, label string, children ...uischema.Node) uischema.TabSpec {
	return uischema.TabSpec{ID: id, Label: label, Children: children}
}

// Tabs 构造多页签容器节点（宿主本地零 RPC 切页）。
func Tabs(active string, items ...uischema.TabSpec) uischema.Node {
	return uischema.Node{
		Kind: uischema.NodeTabs,
		Tabs: &uischema.TabsSpec{
			Active: active,
			Items:  items,
		},
	}
}

// Table 构造通用原生数据表格节点，可选传入 filterBy 绑定本地搜索状态键实现零 RPC 实时过滤。
func Table(cols []uischema.TableColumn, rows []uischema.TableRow, filterBy ...string) uischema.Node {
	spec := &uischema.TableSpec{
		Columns: cols,
		Rows:    rows,
	}
	if len(filterBy) > 0 {
		spec.FilterBy = filterBy[0]
	}
	return uischema.Node{Kind: uischema.NodeTable, Table: spec}
}

// CodeView 构造只读语法高亮代码块节点。
func CodeView(title, language, code string) uischema.Node {
	return uischema.Node{
		Kind: uischema.NodeCodeView,
		CodeView: &uischema.CodeViewSpec{
			Title:    title,
			Language: language,
			Code:     code,
		},
	}
}

// DiffView 构造多文件差异对比器节点（支持 unified/split 模式与可选行级批注动作 ID）。
func DiffView(mode, lineActionID string, files ...uischema.DiffFileSpec) uischema.Node {
	return uischema.Node{
		Kind: uischema.NodeDiffView,
		DiffView: &uischema.DiffViewSpec{
			Mode:         mode,
			LineActionID: lineActionID,
			Files:        files,
		},
	}
}

// RichInput 构造宿主内置原生富文本输入作曲器节点。
func RichInput(id, label, placeholder, submitActionID string) uischema.Node {
	return uischema.Node{
		Kind: uischema.NodeRichInput,
		RichInput: &uischema.RichInputSpec{
			ID:             id,
			Label:          label,
			Placeholder:    placeholder,
			SubmitActionID: submitActionID,
		},
	}
}
