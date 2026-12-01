package uischema

import (
	"encoding/json"
)

const (
	// SchemaVersion 是 UI Schema v1 的固定版本号。
	SchemaVersion = 1
	// MaxDocumentBytes 是单份 UI 文档的最大 UTF-8 JSON 字节数（64 KiB）。
	MaxDocumentBytes = 64 * 1024
	// MaxJSONDepth 是严格 JSON 解析的最大嵌套深度。
	MaxJSONDepth = 16
	// MaxRevision 是 revision 允许的最大安全整数 2^53 - 1。
	MaxRevision uint64 = 9007199254740991

	MaxBlocks     = 32
	MaxFields     = 24
	MaxActions    = 4
	MaxOptions    = 20
	MaxIDLen      = 32
	MaxLabelRunes = 128
	MaxTextRunes  = 2048
)

// SurfaceKind 表示 v1 支持的四种宿主渲染表面类型。
type SurfaceKind string

const (
	KindCard     SurfaceKind = "card"
	KindPanel    SurfaceKind = "panel"
	KindForm     SurfaceKind = "form"
	KindSettings SurfaceKind = "settings"
)

// BlockKind 表示 card/panel 内容块类型。
type BlockKind string

const (
	BlockText  BlockKind = "text"
	BlockBadge BlockKind = "badge"
)

// Tone 表示 badge 的语义色等级。
type Tone string

const (
	ToneNeutral Tone = "neutral"
	ToneInfo    Tone = "info"
	ToneSuccess Tone = "success"
	ToneWarning Tone = "warning"
)

// FieldKind 表示 form/settings 字段控件类型。
type FieldKind string

const (
	FieldText   FieldKind = "text"
	FieldToggle FieldKind = "toggle"
	FieldSelect FieldKind = "select"
)

// ActionStyle 表示动作按钮的视觉层级。
type ActionStyle string

const (
	StylePrimary   ActionStyle = "primary"
	StyleSecondary ActionStyle = "secondary"
)

// Document 是 ui-v1.schema.json 的强类型 Go 镜像，不含任何 UI 句柄、回调或 SDK 状态。
type Document struct {
	SchemaVersion int         `json:"schemaVersion"`
	Kind          SurfaceKind `json:"kind"`
	ID            string      `json:"id"`
	Title         string      `json:"title"`
	Body          []Block     `json:"body,omitempty"`
	Fields        []Field     `json:"fields,omitempty"`
	Actions       []Action    `json:"actions,omitempty"`
}

// Block 表示 card 或 panel 中的纯文本或语义徽章块。
type Block struct {
	Kind BlockKind `json:"kind"`
	Text string    `json:"text"`
	Tone Tone      `json:"tone,omitempty"`
}

// EffectiveTone 返回 badge 的生效语义等级（缺省为 neutral）。
func (b Block) EffectiveTone() Tone {
	if b.Tone == "" {
		return ToneNeutral
	}
	return b.Tone
}

// Option 表示 select 字段的一个已声明选项。
type Option struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Field 表示 form 或 settings 中的单个标量字段。
// Value 只能是 string（text/select）或 bool（toggle）。
type Field struct {
	Kind     FieldKind `json:"kind"`
	ID       string    `json:"id"`
	Label    string    `json:"label"`
	Required bool      `json:"required,omitempty"`
	Value    any       `json:"value"`
	Options  []Option  `json:"options,omitempty"`
}

// StringValue 返回 text/select 字段的字符串值。
func (f Field) StringValue() (string, bool) {
	s, ok := f.Value.(string)
	return s, ok
}

// BoolValue 返回 toggle 字段的布尔值。
func (f Field) BoolValue() (bool, bool) {
	b, ok := f.Value.(bool)
	return b, ok
}

// Action 表示表面底部或操作区中的显式动作按钮。
type Action struct {
	ID    string      `json:"id"`
	Label string      `json:"label"`
	Style ActionStyle `json:"style,omitempty"`
}

// EffectiveStyle 返回按钮的生效样式（缺省为 secondary）。
func (a Action) EffectiveStyle() ActionStyle {
	if a.Style == "" {
		return StyleSecondary
	}
	return a.Style
}

// ActionEvent 是用户显式触发已验证文档动作后送回插件的事件载荷。
// Values 中每个键值必须是对应字段所需标量类型（JSON string 或 JSON bool）。
type ActionEvent struct {
	DocumentID string                     `json:"documentId"`
	Revision   uint64                     `json:"revision"`
	ActionID   string                     `json:"actionId"`
	Values     map[string]json.RawMessage `json:"values"`
}

// MarshalJSON 确保空 Values 输出为 {} 而非 null。
func (e ActionEvent) MarshalJSON() ([]byte, error) {
	vals := e.Values
	if vals == nil {
		vals = map[string]json.RawMessage{}
	}
	type wireActionEvent struct {
		DocumentID string                     `json:"documentId"`
		Revision   uint64                     `json:"revision"`
		ActionID   string                     `json:"actionId"`
		Values     map[string]json.RawMessage `json:"values"`
	}
	return json.Marshal(wireActionEvent{
		DocumentID: e.DocumentID,
		Revision:   e.Revision,
		ActionID:   e.ActionID,
		Values:     vals,
	})
}

// Clone 返回 Document 的深拷贝，便于跨线程作为不可变快照安全投递给 UI。
func (d Document) Clone() Document {
	out := Document{
		SchemaVersion: d.SchemaVersion,
		Kind:          d.Kind,
		ID:            d.ID,
		Title:         d.Title,
	}
	if len(d.Body) > 0 {
		out.Body = make([]Block, len(d.Body))
		copy(out.Body, d.Body)
	}
	if len(d.Fields) > 0 {
		out.Fields = make([]Field, len(d.Fields))
		for i, f := range d.Fields {
			fc := f
			if len(f.Options) > 0 {
				fc.Options = make([]Option, len(f.Options))
				copy(fc.Options, f.Options)
			}
			out.Fields[i] = fc
		}
	}
	if len(d.Actions) > 0 {
		out.Actions = make([]Action, len(d.Actions))
		copy(out.Actions, d.Actions)
	}
	return out
}
