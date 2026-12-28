// types.go 定义共享旋钮参数栏的数据模型、控件枚举、快照同步输入、键清洗及 Schema 稳定键计算。
package tweakbar

import (
	"cmp"
	"fmt"
	"maps"
	"strings"
	"time"
)

const (
	// DefaultDebounce 是旋钮控件连续编辑时的默认合批防抖窗口。
	DefaultDebounce = 80 * time.Millisecond

	// ControlSlider 等常量枚举原生旋钮栏支持的 6 类参数控件。
	ControlSlider ControlKind = "slider"
	ControlNumber ControlKind = "number"
	ControlToggle ControlKind = "toggle"
	ControlSelect ControlKind = "select"
	ControlColor  ControlKind = "color"
	ControlText   ControlKind = "text"
)

// ControlKind 表示旋钮参数栏的控件类型。
type ControlKind string

// Option 描述下拉或芯片选择控件的单个候选项。
type Option struct {
	Label string
	Value string
}

// Control 描述单个可调参数控件定义与初始默认值。
type Control struct {
	Key     string
	Label   string
	Type    ControlKind
	Value   any
	Min     float64
	Max     float64
	Step    float64
	Options []Option
}

// Group 描述旋钮栏内的一个参数分组。
type Group struct {
	ID       string
	Title    string
	Controls []Control
}

// Schema 描述预览快照声明的旋钮参数结构。
type Schema struct {
	Groups []Group
}

// Snapshot 描述宿主向 Store 同步的单一快照参数权威视图。
type Snapshot struct {
	ID     string
	Schema *Schema
	Values map[string]any
	Dirty  bool
}

// SchemaKey 计算快照 ID 与控件结构对应的稳定渲染键，用于 ui.DynamicOn 避免无效子树重建。
func SchemaKey(snapID string, schema *Schema) string {
	if snapID == "" || schema == nil || len(schema.Groups) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(snapID)
	for gi, g := range schema.Groups {
		b.WriteByte('|')
		b.WriteString(cmp.Or(strings.TrimSpace(g.ID), fmt.Sprintf("g%d", gi)))
		for _, ct := range g.Controls {
			b.WriteByte(',')
			b.WriteString(ct.Key)
			b.WriteByte(':')
			b.WriteString(string(ct.Type))
		}
	}
	return b.String()
}

// SanitizeKey 将任意标识规范化为仅含字母、数字、连字符与下划线的 UI 节点键段，空值回退为 "default"。
func SanitizeKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "default"
	}
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, trimmed)
}

func cloneAnyMap(src map[string]any) map[string]any {
	if len(src) == 0 {
		return map[string]any{}
	}
	return maps.Clone(src)
}

func toFloat64(v any, fallback float64) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	default:
		return fallback
	}
}

func stringifyValue(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
