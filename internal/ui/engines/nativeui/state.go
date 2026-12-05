// state.go 实现原生界面块交互状态（表单值、Tab、已发送指纹解锁）、SQLite JSON 序列化与 <interface-values> 回发载荷。
package nativeui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const (
	interfaceValuesOpen  = "<interface-values>"
	interfaceValuesClose = "</interface-values>"
)

// PaneTransient 保存单个窗格内不落盘的瞬态交互状态，避免多窗格共用 BlockState 时互相串扰。
type PaneTransient struct {
	OpenSelect  string
	SliderDrag  string
	SliderStart float32
	SliderAccX  float32
}

// BlockState 持久化单个 ```ui 块的表单值、激活 Tab 与按钮已发送状态快照（值指纹变化自动解锁）。
type BlockState struct {
	Values map[string]any    `json:"values,omitempty"`
	Tabs   map[string]string `json:"tabs,omitempty"`
	Sent   map[string]string `json:"sent,omitempty"` // btnKey -> 发送时的 ValuesFingerprint
	Dirty  bool              `json:"-"`              // 是否已发生用户真实交互（区分 EnsureDefault 默认填充）
	mu     sync.Mutex
	panes  map[string]*PaneTransient // 按 RenderOptions.PaneKey 隔离的瞬态状态，不落盘
}

// Transient 返回指定窗格（paneKey）对应的隔离瞬态状态，避免主窗与分屏/独立窗互串。
func (s *BlockState) Transient(paneKey string) *PaneTransient {
	if s == nil {
		return &PaneTransient{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.panes == nil {
		s.panes = map[string]*PaneTransient{}
	}
	tr, ok := s.panes[paneKey]
	if !ok {
		tr = &PaneTransient{}
		s.panes[paneKey] = tr
	}
	return tr
}

// NewBlockState 创建初始化完毕的块级状态。
func NewBlockState() *BlockState {
	return &BlockState{
		Values: map[string]any{},
		Tabs:   map[string]string{},
		Sent:   map[string]string{},
	}
}

func (s *BlockState) ensureMaps() {
	if s.Values == nil {
		s.Values = map[string]any{}
	}
	if s.Tabs == nil {
		s.Tabs = map[string]string{}
	}
	if s.Sent == nil {
		s.Sent = map[string]string{}
	}
}

// SetValue 更新表单字段值，并返回是否产生真实变更（改值后 ValuesFingerprint 随之变化，自动解锁已发送按钮）。
func (s *BlockState) SetValue(name string, val any) bool {
	if s == nil || strings.TrimSpace(name) == "" {
		return false
	}
	s.ensureMaps()
	if prev, ok := s.Values[name]; ok && formatAny(prev) == formatAny(val) {
		return false
	}
	s.Values[name] = val
	s.Dirty = true
	return true
}

// EnsureDefault 在字段尚无值时写入组件声明的默认值，不触发持久化脏标记。
func (s *BlockState) EnsureDefault(name string, def any) any {
	if s == nil || strings.TrimSpace(name) == "" {
		return def
	}
	s.ensureMaps()
	if cur, ok := s.Values[name]; ok {
		return cur
	}
	if def != nil {
		s.Values[name] = def
	}
	return def
}

// ValuesFingerprint 计算当前全部表单值的稳定确定性指纹；用户修改任意字段后指纹立刻改变，使已发送按钮解锁。
func (s *BlockState) ValuesFingerprint() string {
	if s == nil || len(s.Values) == 0 {
		return "empty"
	}
	keys := make([]string, 0, len(s.Values))
	for k := range s.Values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		_, _ = h.Write([]byte(k))
		_, _ = h.Write([]byte{0})
		raw, _ := json.Marshal(s.Values[k])
		_, _ = h.Write(raw)
		_, _ = h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// IsButtonSent 判断指定按钮在当前表单值下是否已发送（若用户修改了任意表单值，指纹不再匹配则自动解锁）。
func (s *BlockState) IsButtonSent(btnKey string) bool {
	if s == nil || len(s.Sent) == 0 {
		return false
	}
	fp, ok := s.Sent[btnKey]
	return ok && fp != "" && fp == s.ValuesFingerprint()
}

// MarkButtonSent 记录指定按钮在当前表单值下已完成发送。
func (s *BlockState) MarkButtonSent(btnKey string) {
	if s == nil || btnKey == "" {
		return
	}
	s.ensureMaps()
	s.Sent[btnKey] = s.ValuesFingerprint()
	s.Dirty = true
}

// MarshalState 将持久状态序列化为 JSON，供 session.Store.SaveNativeUIState 写入 SQLite。
func (s *BlockState) MarshalState() json.RawMessage {
	if s == nil {
		return nil
	}
	b, err := json.Marshal(s)
	if err != nil {
		return nil
	}
	return json.RawMessage(b)
}

// UnmarshalState 从持久化 JSON 恢复块级状态；坏 JSON 安全返回空白状态。
func UnmarshalState(raw json.RawMessage) *BlockState {
	st := NewBlockState()
	if len(raw) == 0 {
		return st
	}
	_ = json.Unmarshal(raw, st)
	st.ensureMaps()
	return st
}

// BuildSendPayload 构造 Button send 点击后的双载荷：
// - displayText：仅用于聊天流用户气泡显示的干净文本（插值后的可读发送语）；
// - modelText：实际发给模型的文本，在 displayText 后附带结构化 <interface-values>…</interface-values>。
func BuildSendPayload(sendTemplate, buttonLabel string, values map[string]any) (displayText, modelText string) {
	return buildSendPayloadWithScope(sendTemplate, buttonLabel, values, values)
}

func buildSendPayloadWithScope(sendTemplate, buttonLabel string, interpScope, formValues map[string]any) (displayText, modelText string) {
	displayText = strings.TrimSpace(Interpolate(sendTemplate, interpScope))
	if displayText == "" {
		displayText = strings.TrimSpace(buttonLabel)
	}
	if displayText == "" {
		return "", ""
	}
	if len(formValues) == 0 {
		return displayText, displayText
	}
	rawJSON, err := json.Marshal(formValues)
	if err != nil || string(rawJSON) == "{}" {
		return displayText, displayText
	}
	modelText = displayText + "\n\n" + interfaceValuesOpen + "\n" + string(rawJSON) + "\n" + interfaceValuesClose
	return displayText, modelText
}

// StripInterfaceValues 剥离用户消息末尾供模型消费的 <interface-values>…</interface-values> 块，
// 返回面向用户气泡与复制展示的干净正文。
func StripInterfaceValues(text string) (clean string, stripped bool) {
	idx := strings.LastIndex(text, interfaceValuesOpen)
	if idx < 0 {
		return text, false
	}
	closeIdx := strings.Index(text[idx:], interfaceValuesClose)
	if closeIdx < 0 {
		return text, false
	}
	after := strings.TrimSpace(text[idx+closeIdx+len(interfaceValuesClose):])
	if after != "" {
		return text, false
	}
	return strings.TrimRight(text[:idx], " \t\r\n"), true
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
