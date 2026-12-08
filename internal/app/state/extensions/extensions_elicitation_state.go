// extensions_elicitation_state.go 定义对话区 MCP Elicitation 三出口表单卡状态机：
// 维护当前待答请求、平铺字段输入草稿、FocusBind 句柄、schema 校验问题与 accept/decline/cancel 决策。
package extensions

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/content"
)

// ElicitationState 维护对话区输入框上方 MCP Elicitation 表单卡的完整交互状态与 FIFO 排队队列。
type ElicitationState struct {
	Active       *mcp.ElicitContext
	QueuedCount  int
	Values       map[string]any
	TextDrafts   map[string]string
	FieldHandles map[string]*ui.Element
	FocusField   string
	Errors       map[string]string
	TriedSubmit  bool
	Submitting   bool
	SubmitError  string
	OnResolve    func(ans mcp.ElicitAnswer) error
	Scroll       *ui.ScrollState

	activeToken uint64
	nextToken   uint64
	queue       []queuedElicitation
}

// EnsureInit 惰性初始化内部字段映射表。
func (s *ElicitationState) EnsureInit() {
	if s == nil {
		return
	}
	if s.Values == nil {
		s.Values = map[string]any{}
	}
	if s.TextDrafts == nil {
		s.TextDrafts = map[string]string{}
	}
	if s.FieldHandles == nil {
		s.FieldHandles = map[string]*ui.Element{}
	}
	if s.Errors == nil {
		s.Errors = map[string]string{}
	}
	ensureScroll(&s.Scroll)
}

// ScrollState 返回表单卡的非空滚动状态（首次访问时惰性创建）。
func (s *ElicitationState) ScrollState() *ui.ScrollState {
	if s == nil {
		return ui.NewScrollState()
	}
	return ensureScroll(&s.Scroll)
}

// Open 激活一张新的 MCP Elicitation 表单卡，按字段 schema 预填默认值并重置校验错误（向后兼容旧签名）。
func (s *ElicitationState) Open(req mcp.ElicitContext, queued int, onResolve func(mcp.ElicitAnswer) error) {
	if s == nil {
		return
	}
	s.nextToken++
	s.activateEntry(queuedElicitation{
		token:     s.nextToken,
		req:       cloneElicitContext(req),
		onResolve: onResolve,
	})
	if len(s.queue) > queued {
		s.QueuedCount = len(s.queue)
	} else {
		s.QueuedCount = max(0, queued)
	}
}

// Close 关闭当前表单卡；若 FIFO 队列中仍有排队请求，自动出队激活下一条，否则清空全部交互状态。
func (s *ElicitationState) Close() {
	if s == nil {
		return
	}
	if len(s.queue) > 0 {
		next := s.queue[0]
		s.queue = s.queue[1:]
		s.activateEntry(next)
		return
	}
	s.clearActive()
}

func (s *ElicitationState) activateEntry(entry queuedElicitation) {
	cp := cloneElicitContext(entry.req)
	s.Active = &cp
	s.activeToken = entry.token
	s.QueuedCount = len(s.queue)
	s.Values = make(map[string]any, len(cp.Request.Fields))
	s.TextDrafts = make(map[string]string, len(cp.Request.Fields))
	s.FieldHandles = make(map[string]*ui.Element, len(cp.Request.Fields))
	s.Errors = map[string]string{}
	s.TriedSubmit = false
	s.Submitting = false
	s.SubmitError = ""
	s.OnResolve = entry.onResolve
	s.FocusField = ""
	resetScroll(&s.Scroll)

	for _, f := range cp.Request.Fields {
		switch f.Type {
		case "boolean":
			if def, ok := f.Default.(bool); ok {
				s.Values[f.Name] = def
			} else if f.Required {
				s.Values[f.Name] = false
			}
		case "number", "integer":
			if def, ok := asDefaultFloat(f.Default); ok {
				if f.Type == "integer" && math.Trunc(def) == def {
					s.TextDrafts[f.Name] = strconv.FormatInt(int64(def), 10)
					s.Values[f.Name] = int64(def)
				} else {
					s.TextDrafts[f.Name] = strconv.FormatFloat(def, 'f', -1, 64)
					s.Values[f.Name] = def
				}
			}
		default:
			if def, ok := f.Default.(string); ok {
				s.TextDrafts[f.Name] = def
				s.Values[f.Name] = def
			}
		}
		if s.FocusField == "" && isTextElicitField(f) {
			s.FocusField = FocusTagForField(f.Name)
		}
	}
}

func (s *ElicitationState) clearActive() {
	s.Active = nil
	s.activeToken = 0
	s.QueuedCount = 0
	s.Values = map[string]any{}
	s.TextDrafts = map[string]string{}
	s.FieldHandles = map[string]*ui.Element{}
	s.FocusField = ""
	s.Errors = map[string]string{}
	s.TriedSubmit = false
	s.Submitting = false
	s.SubmitError = ""
	s.OnResolve = nil
	resetScroll(&s.Scroll)
}

// FocusTagForField 返回指定字段名在 ui.FocusBind 中使用的稳定焦点标识。
func FocusTagForField(fieldName string) string {
	return "elicit-field-" + fieldName
}

// HandleFor 返回指定字段名对应的持久 ui.Element 引用槽位（不存在时惰性创建）。
func (s *ElicitationState) HandleFor(fieldName string) *ui.Element {
	if s == nil {
		return &ui.Element{}
	}
	s.EnsureInit()
	h, ok := s.FieldHandles[fieldName]
	if !ok || h == nil {
		h = &ui.Element{}
		s.FieldHandles[fieldName] = h
	}
	return h
}

// BlurField 经 FocusBind 清空当前表单输入焦点（支持按 Esc 真正失焦）。
func (s *ElicitationState) BlurField() {
	if s == nil {
		return
	}
	s.FocusField = ""
}

// SetTextDraft 更新字符串或数字字段的输入草稿，并在已尝试提交过时即时重算字段校验。
func (s *ElicitationState) SetTextDraft(fieldName, text string) {
	if s == nil {
		return
	}
	s.EnsureInit()
	s.TextDrafts[fieldName] = text
	s.SubmitError = ""
	s.syncRawValueForField(fieldName)
	if s.TriedSubmit {
		_, probs := s.Validate()
		s.Errors = probs
	}
}

// SetBool 更新布尔字段取值并刷新校验。
func (s *ElicitationState) SetBool(fieldName string, checked bool) {
	if s == nil {
		return
	}
	s.EnsureInit()
	s.Values[fieldName] = checked
	s.SubmitError = ""
	if s.TriedSubmit {
		_, probs := s.Validate()
		s.Errors = probs
	}
}

// SetOption 更新字符串枚举字段选中值并刷新校验。
func (s *ElicitationState) SetOption(fieldName, optionValue string) {
	if s == nil {
		return
	}
	s.EnsureInit()
	s.TextDrafts[fieldName] = optionValue
	if optionValue == "" {
		delete(s.Values, fieldName)
	} else {
		s.Values[fieldName] = optionValue
	}
	s.SubmitError = ""
	if s.TriedSubmit {
		_, probs := s.Validate()
		s.Errors = probs
	}
}

// CollectRawValues 将当前草稿转换为供 content.ValidateFormValues 校验的键值表。
func (s *ElicitationState) CollectRawValues() map[string]any {
	if s == nil || s.Active == nil {
		return nil
	}
	s.EnsureInit()
	raw := make(map[string]any, len(s.Active.Request.Fields))
	for _, f := range s.Active.Request.Fields {
		switch f.Type {
		case "boolean":
			if v, ok := s.Values[f.Name]; ok {
				raw[f.Name] = v
			}
		case "number", "integer":
			txt := strings.TrimSpace(s.TextDrafts[f.Name])
			if txt == "" {
				continue
			}
			if num, err := strconv.ParseFloat(txt, 64); err == nil && !math.IsNaN(num) && !math.IsInf(num, 0) {
				raw[f.Name] = num
			} else {
				// 无法解析为数字时保留原字符串，交由 ValidateFormValues 报 "type" 错误。
				raw[f.Name] = txt
			}
		default:
			if len(f.Options) > 0 {
				if v, ok := s.Values[f.Name].(string); ok && v != "" {
					raw[f.Name] = v
				} else if txt := s.TextDrafts[f.Name]; txt != "" {
					raw[f.Name] = txt
				}
				continue
			}
			if txt, exists := s.TextDrafts[f.Name]; exists && txt != "" {
				raw[f.Name] = txt
			} else if v, ok := s.Values[f.Name].(string); ok && v != "" {
				raw[f.Name] = v
			}
		}
	}
	return raw
}

// Validate 调用 MCP 核心包 content.ValidateFormValues 执行与后端完全一致的字段校验。
func (s *ElicitationState) Validate() (map[string]any, map[string]string) {
	if s == nil || s.Active == nil {
		return nil, nil
	}
	vals, probs := content.ValidateFormValues(s.Active.Request.Fields, s.CollectRawValues())
	if probs == nil {
		probs = map[string]string{}
	}
	return vals, probs
}

// TryAccept 尝试按「提交（accept）」出口完成表单；校验不通过时写入 Errors 并返回 false。
func (s *ElicitationState) TryAccept() (mcp.ElicitAnswer, bool) {
	if s == nil || s.Active == nil {
		return mcp.ElicitAnswer{Action: mcp.ElicitCancel}, false
	}
	s.TriedSubmit = true
	vals, probs := s.Validate()
	s.Errors = probs
	if len(probs) > 0 {
		return mcp.ElicitAnswer{}, false
	}
	s.Values = vals
	return mcp.ElicitAnswer{
		Action:  mcp.ElicitAccept,
		Content: vals,
	}, true
}

// DeclineAnswer 构造「拒绝提供（decline）」协议出口回答。
func (s *ElicitationState) DeclineAnswer() mcp.ElicitAnswer {
	return mcp.ElicitAnswer{Action: mcp.ElicitDecline}
}

// CancelAnswer 构造「取消（cancel）」协议出口回答。
func (s *ElicitationState) CancelAnswer() mcp.ElicitAnswer {
	return mcp.ElicitAnswer{Action: mcp.ElicitCancel}
}

func (s *ElicitationState) syncRawValueForField(fieldName string) {
	if s.Active == nil {
		return
	}
	for _, f := range s.Active.Request.Fields {
		if f.Name != fieldName {
			continue
		}
		txt := s.TextDrafts[fieldName]
		if f.Type == "number" || f.Type == "integer" {
			trimmed := strings.TrimSpace(txt)
			if trimmed == "" {
				delete(s.Values, fieldName)
				return
			}
			if num, err := strconv.ParseFloat(trimmed, 64); err == nil {
				s.Values[fieldName] = num
			} else {
				s.Values[fieldName] = trimmed
			}
			return
		}
		if txt == "" {
			delete(s.Values, fieldName)
		} else {
			s.Values[fieldName] = txt
		}
		return
	}
}

func isTextElicitField(f content.FormField) bool {
	if f.Type == "number" || f.Type == "integer" {
		return true
	}
	return f.Type == "string" && len(f.Options) == 0
}

func asDefaultFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return parsed, err == nil
	default:
		if v == nil {
			return 0, false
		}
		parsed, err := strconv.ParseFloat(strings.TrimSpace(fmt.Sprint(v)), 64)
		return parsed, err == nil
	}
}
