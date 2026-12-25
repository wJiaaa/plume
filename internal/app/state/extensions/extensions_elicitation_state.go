// extensions_elicitation_state.go 定义单请求 MCP Elicitation 表单状态 ElicitationForm：
// 挂入 state.PendingApproval 复用统一浮卡槽位，维护平铺字段草稿、焦点句柄、schema 校验问题与三出口一次性结算。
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

// ElicitationForm 维护单条 MCP Elicitation 表单卡的交互草稿、焦点句柄、schema 校验问题与三出口结算状态（主线程独占，零锁）。
type ElicitationForm struct {
	Req          mcp.ElicitContext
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

	settled bool
}

// NewElicitationForm 为单条 MCP Elicitation 请求构造并初始化表单状态，深拷贝字段切片并按 schema 预填默认值。
func NewElicitationForm(req mcp.ElicitContext, onResolve func(mcp.ElicitAnswer) error) *ElicitationForm {
	cp := req
	cp.Request.Fields = append([]content.FormField(nil), req.Request.Fields...)
	f := &ElicitationForm{
		Req:          cp,
		Values:       make(map[string]any, len(cp.Request.Fields)),
		TextDrafts:   make(map[string]string, len(cp.Request.Fields)),
		FieldHandles: make(map[string]*ui.Element, len(cp.Request.Fields)),
		Errors:       map[string]string{},
		OnResolve:    onResolve,
		Scroll:       ui.NewScrollState(),
	}
	for _, field := range cp.Request.Fields {
		switch field.Type {
		case "boolean":
			if def, ok := field.Default.(bool); ok {
				f.Values[field.Name] = def
			} else if field.Required {
				f.Values[field.Name] = false
			}
		case "number", "integer":
			if def, ok := asDefaultFloat(field.Default); ok {
				if field.Type == "integer" && math.Trunc(def) == def {
					f.TextDrafts[field.Name] = strconv.FormatInt(int64(def), 10)
					f.Values[field.Name] = int64(def)
				} else {
					f.TextDrafts[field.Name] = strconv.FormatFloat(def, 'f', -1, 64)
					f.Values[field.Name] = def
				}
			}
		default:
			if def, ok := field.Default.(string); ok {
				f.TextDrafts[field.Name] = def
				f.Values[field.Name] = def
			}
		}
		if f.FocusField == "" && isTextElicitField(field) {
			f.FocusField = FocusTagForField(field.Name)
		}
	}
	return f
}

// EnsureInit 惰性初始化内部字段映射表与滚动句柄。
func (f *ElicitationForm) EnsureInit() {
	if f == nil {
		return
	}
	if f.Values == nil {
		f.Values = map[string]any{}
	}
	if f.TextDrafts == nil {
		f.TextDrafts = map[string]string{}
	}
	if f.FieldHandles == nil {
		f.FieldHandles = map[string]*ui.Element{}
	}
	if f.Errors == nil {
		f.Errors = map[string]string{}
	}
	ensureScroll(&f.Scroll)
}

// ScrollState 返回表单卡的非空滚动状态（首次访问时惰性创建）。
func (f *ElicitationForm) ScrollState() *ui.ScrollState {
	if f == nil {
		return ui.NewScrollState()
	}
	return ensureScroll(&f.Scroll)
}

// FocusTagForField 返回指定字段名在 ui.FocusBind 中使用的稳定焦点标识。
func FocusTagForField(fieldName string) string {
	return "elicit-field-" + fieldName
}

// HandleFor 返回指定字段名对应的持久 ui.Element 引用槽位（不存在时惰性创建）。
func (f *ElicitationForm) HandleFor(fieldName string) *ui.Element {
	if f == nil {
		return &ui.Element{}
	}
	f.EnsureInit()
	h, ok := f.FieldHandles[fieldName]
	if !ok || h == nil {
		h = &ui.Element{}
		f.FieldHandles[fieldName] = h
	}
	return h
}

// BlurField 经 FocusBind 清空当前表单输入焦点（支持按 Esc 真正失焦）。
func (f *ElicitationForm) BlurField() {
	if f == nil {
		return
	}
	f.FocusField = ""
}

// SetTextDraft 更新字符串或数字字段的输入草稿，并在已尝试提交过时即时重算字段校验。
func (f *ElicitationForm) SetTextDraft(fieldName, text string) {
	if f == nil {
		return
	}
	f.EnsureInit()
	f.TextDrafts[fieldName] = text
	f.SubmitError = ""
	f.syncRawValueForField(fieldName)
	if f.TriedSubmit {
		_, probs := f.Validate()
		f.Errors = probs
	}
}

// SetBool 更新布尔字段取值并刷新校验。
func (f *ElicitationForm) SetBool(fieldName string, checked bool) {
	if f == nil {
		return
	}
	f.EnsureInit()
	f.Values[fieldName] = checked
	f.SubmitError = ""
	if f.TriedSubmit {
		_, probs := f.Validate()
		f.Errors = probs
	}
}

// SetOption 更新字符串枚举字段选中值并刷新校验。
func (f *ElicitationForm) SetOption(fieldName, optionValue string) {
	if f == nil {
		return
	}
	f.EnsureInit()
	f.TextDrafts[fieldName] = optionValue
	if optionValue == "" {
		delete(f.Values, fieldName)
	} else {
		f.Values[fieldName] = optionValue
	}
	f.SubmitError = ""
	if f.TriedSubmit {
		_, probs := f.Validate()
		f.Errors = probs
	}
}

// CollectRawValues 将当前草稿转换为供 content.ValidateFormValues 校验的键值表。
func (f *ElicitationForm) CollectRawValues() map[string]any {
	if f == nil {
		return nil
	}
	f.EnsureInit()
	raw := make(map[string]any, len(f.Req.Request.Fields))
	for _, field := range f.Req.Request.Fields {
		switch field.Type {
		case "boolean":
			if v, ok := f.Values[field.Name]; ok {
				raw[field.Name] = v
			}
		case "number", "integer":
			txt := strings.TrimSpace(f.TextDrafts[field.Name])
			if txt == "" {
				continue
			}
			if num, err := strconv.ParseFloat(txt, 64); err == nil && !math.IsNaN(num) && !math.IsInf(num, 0) {
				raw[field.Name] = num
			} else {
				// 无法解析为数字时保留原字符串，交由 ValidateFormValues 报 "type" 错误。
				raw[field.Name] = txt
			}
		default:
			if len(field.Options) > 0 {
				if v, ok := f.Values[field.Name].(string); ok && v != "" {
					raw[field.Name] = v
				} else if txt := f.TextDrafts[field.Name]; txt != "" {
					raw[field.Name] = txt
				}
				continue
			}
			if txt, exists := f.TextDrafts[field.Name]; exists && txt != "" {
				raw[field.Name] = txt
			} else if v, ok := f.Values[field.Name].(string); ok && v != "" {
				raw[field.Name] = v
			}
		}
	}
	return raw
}

// Validate 调用 MCP 核心包 content.ValidateFormValues 执行与后端完全一致的字段校验。
func (f *ElicitationForm) Validate() (map[string]any, map[string]string) {
	if f == nil {
		return nil, nil
	}
	vals, probs := content.ValidateFormValues(f.Req.Request.Fields, f.CollectRawValues())
	if probs == nil {
		probs = map[string]string{}
	}
	return vals, probs
}

// TryAccept 尝试按「提交（accept）」出口完成表单；校验不通过时写入 Errors 并返回 false，保持卡片展开。
func (f *ElicitationForm) TryAccept() (mcp.ElicitAnswer, bool) {
	if f == nil {
		return mcp.ElicitAnswer{Action: mcp.ElicitCancel}, false
	}
	f.TriedSubmit = true
	vals, probs := f.Validate()
	f.Errors = probs
	if len(probs) > 0 {
		return mcp.ElicitAnswer{}, false
	}
	f.Values = vals
	return mcp.ElicitAnswer{
		Action:  mcp.ElicitAccept,
		Content: vals,
	}, true
}

// DeclineAnswer 构造「拒绝提供（decline）」协议出口回答。
func (f *ElicitationForm) DeclineAnswer() mcp.ElicitAnswer {
	return mcp.ElicitAnswer{Action: mcp.ElicitDecline}
}

// CancelAnswer 构造「取消（cancel）」协议出口回答。
func (f *ElicitationForm) CancelAnswer() mcp.ElicitAnswer {
	return mcp.ElicitAnswer{Action: mcp.ElicitCancel}
}

// Resolve 一次性投递表单回答并标记已结算（重复调用为空操作，避免重复回写通道）。
func (f *ElicitationForm) Resolve(ans mcp.ElicitAnswer) error {
	if f == nil || f.settled {
		return nil
	}
	f.settled = true
	cb := f.OnResolve
	f.OnResolve = nil
	if cb != nil {
		return cb(ans)
	}
	return nil
}

// Cancel 无参取消当前表单并以 ElicitCancel 一次性唤醒阻塞协程，供上层状态包零 mcp 依赖安全清理。
func (f *ElicitationForm) Cancel() {
	if f == nil {
		return
	}
	resetScroll(&f.Scroll)
	_ = f.Resolve(mcp.ElicitAnswer{Action: mcp.ElicitCancel})
}

// Settled 报告该表单是否已提交或取消结算。
func (f *ElicitationForm) Settled() bool {
	return f != nil && f.settled
}

func (f *ElicitationForm) syncRawValueForField(fieldName string) {
	for _, field := range f.Req.Request.Fields {
		if field.Name != fieldName {
			continue
		}
		txt := f.TextDrafts[fieldName]
		if field.Type == "number" || field.Type == "integer" {
			trimmed := strings.TrimSpace(txt)
			if trimmed == "" {
				delete(f.Values, fieldName)
				return
			}
			if num, err := strconv.ParseFloat(trimmed, 64); err == nil {
				f.Values[fieldName] = num
			} else {
				f.Values[fieldName] = trimmed
			}
			return
		}
		if txt == "" {
			delete(f.Values, fieldName)
		} else {
			f.Values[fieldName] = txt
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
