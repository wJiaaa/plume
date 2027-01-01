// appearance_state.go 定义外观设置页独占的本机字体探测状态、取色器锚点缓存与细粒度主线程响应式信号。
package appearance

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
)

// AppearanceFontsState 保存外观设置页的本机等宽字体异步探测缓存与 UI/代码字体输入框编辑草稿（主线程零锁）。
type AppearanceFontsState struct {
	ProbeStarted      bool
	Probed            bool
	ProbedSig         *ui.Signal[bool]
	AllFamilies       map[string]bool // lower-case family name -> installed
	ExtraMono         []string
	CodeCustomOpen    bool
	codeCustomOpenSig *ui.Signal[bool]
	UiFontEditing     bool
	UiFontDraft       string
	UiFontHandle      ui.Element
	CodeFontEditing   bool
	CodeFontDraft     string
	CodeFontHandle    ui.Element
	draftRev          *ui.Signal[uint64]
}

// WatchDraftRev 响应式订阅字体草稿重置修订号，确保纯空白草稿在偏好值未变时也能同步清空输入框。
func (s *AppearanceFontsState) WatchDraftRev() uint64 {
	if s == nil {
		return 0
	}
	return kit.EnsureRevSignal(&s.draftRev).Get()
}

// BumpDraftRev 在主线程递增字体草稿重置修订号。
func (s *AppearanceFontsState) BumpDraftRev() {
	if s != nil {
		kit.BumpRevSignal(&s.draftRev)
	}
}

// WatchProbed 响应式订阅本机等宽字体探测完成态。
func (s *AppearanceFontsState) WatchProbed() bool {
	if s == nil {
		return false
	}
	return kit.WatchLazySignal(&s.ProbedSig, s.Probed)
}

// SetProbed 在主线程更新等宽字体探测完成态并直接推送信号。
func (s *AppearanceFontsState) SetProbed(probed bool) {
	if s != nil {
		kit.SetLazySignal(&s.Probed, &s.ProbedSig, probed)
	}
}

// WatchCodeCustomOpen 响应式订阅自定义等宽字体输入框展开态。
func (s *AppearanceFontsState) WatchCodeCustomOpen() bool {
	if s == nil {
		return false
	}
	return kit.WatchLazySignal(&s.codeCustomOpenSig, s.CodeCustomOpen)
}

// SetCodeCustomOpen 在主线程更新自定义等宽字体输入框展开态并同步信号。
func (s *AppearanceFontsState) SetCodeCustomOpen(open bool) {
	if s != nil {
		kit.SetLazySignal(&s.CodeCustomOpen, &s.codeCustomOpenSig, open)
	}
}

// AppearanceUIState 保存外观设置页取色器锚点元素与当前打开的取色器键（主线程零锁）。
type AppearanceUIState struct {
	ColorPickerAnchors map[string]*ui.Element

	colorPickerKey    string
	colorPickerKeySig *ui.Signal[string]
}

// ColorPickerAnchorFor 返回或惰性创建指定取色器键对应的锚点元素指针。
func (s *AppearanceUIState) ColorPickerAnchorFor(key string) *ui.Element {
	if s.ColorPickerAnchors == nil {
		s.ColorPickerAnchors = map[string]*ui.Element{}
	}
	h := s.ColorPickerAnchors[key]
	if h == nil {
		h = &ui.Element{}
		s.ColorPickerAnchors[key] = h
	}
	return h
}

// PeekColorPickerKey 非追踪读取当前打开的取色器锚点键（空串表示关闭）。
func (s *AppearanceUIState) PeekColorPickerKey() string {
	if s == nil {
		return ""
	}
	return s.colorPickerKey
}

// WatchColorPickerKey 响应式订阅当前打开的取色器锚点键（空串表示关闭）。
func (s *AppearanceUIState) WatchColorPickerKey() string {
	if s == nil {
		return ""
	}
	return kit.WatchLazySignal(&s.colorPickerKeySig, s.colorPickerKey)
}

// SetColorPickerKey 在主线程更新取色器锚点键并同步原生信号。
func (s *AppearanceUIState) SetColorPickerKey(key string) {
	if s != nil {
		kit.SetLazySignal(&s.colorPickerKey, &s.colorPickerKeySig, key)
	}
}

// WatchHasChildOverlay 响应式报告外观设置页是否存在展开中的取色器浮层。
func (s *AppearanceUIState) WatchHasChildOverlay() bool {
	return s.WatchColorPickerKey() != ""
}

// HasChildOverlay 非追踪报告外观设置页是否存在展开中的取色器浮层。
func (s *AppearanceUIState) HasChildOverlay() bool {
	return s.PeekColorPickerKey() != ""
}

// CloseTransientOverlays 关闭外观设置页展开中的取色器临时浮层。
func (s *AppearanceUIState) CloseTransientOverlays() {
	s.SetColorPickerKey("")
}
