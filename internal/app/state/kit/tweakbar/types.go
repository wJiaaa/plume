// types.go 定义共享旋钮参数栏与交互网页预览的纯值模型（PreviewSnapshot、CardDetails）、
// 控件枚举、快照同步输入、真手势判定、键清洗及 Schema 稳定键计算。
package tweakbar

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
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

// PreviewSnapshot 描述单个交互网页预览快照的只读视图数据（单一事实源，供右侧预览面板与对话流卡片共同复用）。
type PreviewSnapshot struct {
	ID          string
	SessionID   string
	Title       string
	SourceKind  string
	Height      int
	Checked     bool
	CheckedOK   bool
	Published   bool
	InPanel     bool
	ReadOnly    bool
	Tweak       *Schema
	TweakValues map[string]any
	TweakDirty  bool
}

// TweakSnapshot 提取用于同步 tweakbar.Store 的最小参数快照视图。
func (p PreviewSnapshot) TweakSnapshot() Snapshot {
	return Snapshot{
		ID:     p.ID,
		Schema: p.Tweak,
		Values: p.TweakValues,
		Dirty:  p.TweakDirty,
	}
}

// CardDetails 描述写入 ToolOutput.Details 的交互网页预览结构化元数据（工具执行与对话卡片共用单一事实源）。
type CardDetails struct {
	SnapshotID    string   `json:"snapshotId"`
	Title         string   `json:"title"`
	SourceKind    string   `json:"sourceKind,omitempty"`
	Height        int      `json:"height"`
	Check         bool     `json:"check,omitempty"`
	CheckedOK     bool     `json:"checkedOk"`
	Published     bool     `json:"published"`
	Exceptions    []string `json:"exceptions,omitempty"`
	ConsoleErrors []string `json:"consoleErrors,omitempty"`
	ScreenshotRef string   `json:"screenshotRef,omitempty"`
}

// ParseCardDetails 从 ToolResult.Details JSON 解码交互网页预览元数据。
func ParseCardDetails(raw json.RawMessage) CardDetails {
	var det CardDetails
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return det
	}
	// 无效或残缺 JSON 按空元数据降级，交由卡片层走摘要回退分支。
	_ = json.Unmarshal(trimmed, &det)
	return det
}

// IsRealGestureEvent 判断输入事件是否构成真实的点击或按键手势（排除已取消的指针抬起与非触发类输入事件）。
func IsRealGestureEvent(ev ui.InputEvent) bool {
	switch ev.Kind {
	case ui.InputPointerDown, ui.InputKeyDown:
		return true
	case ui.InputPointerUp:
		return !ev.Canceled
	default:
		return false
	}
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
