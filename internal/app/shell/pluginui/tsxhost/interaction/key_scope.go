// key_scope.go 实现局部焦点快捷键容器 PlumeKeyScope，内置 PageKeepAlive 后台隐藏自动停用/失焦
// 与 macOS/Windows CJK IME 组合输入期（composing）按键礼让保护。
package interaction

import (
	"strings"

	tsx "github.com/egoist/mygo-tsx"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type plumeKeyScopeProps struct {
	Key       string `json:"key,omitempty"`
	Keys      string `json:"keys,omitempty"`
	Focusable bool   `json:"focusable,omitempty"`
	Disabled  bool   `json:"disabled,omitempty"`
	Composing bool   `json:"composing,omitempty"`
}

type scopedKeyBinding struct {
	key  ui.Key
	name string
}

func parseScopedKeyName(raw string) (ui.Key, string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "f1":
		return ui.KeyF1, "F1", true
	case "f2":
		return ui.KeyF2, "F2", true
	case "f3":
		return ui.KeyF3, "F3", true
	case "f4":
		return ui.KeyF4, "F4", true
	case "f5":
		return ui.KeyF5, "F5", true
	case "f6":
		return ui.KeyF6, "F6", true
	case "f7":
		return ui.KeyF7, "F7", true
	case "f8":
		return ui.KeyF8, "F8", true
	case "f9":
		return ui.KeyF9, "F9", true
	case "f10":
		return ui.KeyF10, "F10", true
	case "f11":
		return ui.KeyF11, "F11", true
	case "f12":
		return ui.KeyF12, "F12", true
	case "delete", "del":
		return ui.KeyDelete, "Delete", true
	case "backspace":
		return ui.KeyBackspace, "Backspace", true
	case "enter", "return":
		return ui.KeyEnter, "Enter", true
	case "escape", "esc":
		return ui.KeyEscape, "Escape", true
	case "arrowup", "up":
		return ui.KeyUp, "ArrowUp", true
	case "arrowdown", "down":
		return ui.KeyDown, "ArrowDown", true
	case "arrowleft", "left":
		return ui.KeyLeft, "ArrowLeft", true
	case "arrowright", "right":
		return ui.KeyRight, "ArrowRight", true
	case "home":
		return ui.KeyHome, "Home", true
	case "end":
		return ui.KeyEnd, "End", true
	case "pageup":
		return ui.KeyPageUp, "PageUp", true
	case "pagedown":
		return ui.KeyPageDown, "PageDown", true
	case "space":
		return ui.KeySpace, "Space", true
	case "tab":
		return ui.KeyTab, "Tab", true
	default:
		return ui.KeyUnknown, "", false
	}
}

func parseScopedKeyBindings(raw string) map[ui.Key]string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make(map[ui.Key]string, len(parts))
	for _, part := range parts {
		k, name, ok := parseScopedKeyName(part)
		if !ok {
			continue
		}
		if _, exists := out[k]; !exists {
			out[k] = name
		}
	}
	return out
}

// isIMEProtectedKey 报告该按键在中文/日文/韩文 IME 组合选词阶段必须礼让给输入法，
// 防止外层快捷键作用域在选词确认、取消组合或移动候选光标时误截获。
func isIMEProtectedKey(k ui.Key) bool {
	switch k {
	case ui.KeyEnter, ui.KeyEscape,
		ui.KeyUp, ui.KeyDown, ui.KeyLeft, ui.KeyRight,
		ui.KeySpace, ui.KeyBackspace, ui.KeyDelete, ui.KeyTab:
		return true
	default:
		return false
	}
}

func isTextEditingTypingKey(k ui.Key) bool {
	switch k {
	case ui.KeySpace, ui.KeyBackspace, ui.KeyDelete, ui.KeyHome, ui.KeyEnd:
		return true
	default:
		return false
	}
}

func bindKeyScopeVisibility(box ui.Element, surfaceVisible func() bool, resetCompose func()) {
	if surfaceVisible == nil {
		return
	}
	uiCtx := ui.Current()
	firstVis := true
	ui.Watch(surfaceVisible, func(vis, prev bool) {
		if firstVis {
			firstVis = false
			return
		}
		if !vis && prev {
			resetCompose()
			if uiCtx != nil {
				uiCtx.Post(func() {
					if box.Valid() && box.FocusWithin() && !ui.Untrack(surfaceVisible) {
						uiCtx.Blur()
					}
				})
			}
		}
	})
}

func bindKeyScopeKeyHandler(
	box ui.Element,
	bindingMap map[ui.Key]string,
	isInactive, isComposing func() bool,
	h Hooks,
	onKey func(...any),
) {
	if len(bindingMap) == 0 {
		return
	}
	uiCtx := ui.Current()
	box.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 || isInactive() {
			return false
		}
		if isComposing() && isIMEProtectedKey(k.Key) {
			return false
		}
		name, ok := bindingMap[k.Key]
		if !ok {
			return false
		}
		// 焦点位于子文本框内时，文本编辑键礼让给文本框本身，仅当文本框未消费且非文本输入键时响应。
		if !box.Focused() && uiCtx != nil && uiCtx.FocusTakesText() && isTextEditingTypingKey(k.Key) {
			return false
		}
		h.markTrustedInput()
		if onKey != nil {
			onKey(name)
		}
		return true
	})
}

func mountPlumeKeyScope(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-keys")
	}
	disabledFn := p.BoolFunc("disabled", false)
	composingPropFn := p.BoolFunc("composing", false)
	onKey := p.Callback("onKey")
	bindingMap := parseScopedKeyBindings(p.String("keys"))

	isInactive := func() bool {
		if ui.Untrack(disabledFn) {
			return true
		}
		return h.SurfaceVisible != nil && !ui.Untrack(h.SurfaceVisible)
	}

	// 在作用域根观测全部子树 IME 组合事件（覆盖 macOS NSTextInputClient 与 Windows TSF/IMM32 两条路径）。
	localComposing := false
	box := ui.Column().Key(key).Style(s.Width(s.Fill))
	box.ObserveInput(func(ev ui.InputEvent) {
		switch ev.Kind {
		case ui.InputCompose:
			localComposing = ev.Text != ""
		case ui.InputText:
			localComposing = false
		}
	})
	box.OnFocusLeave(func() {
		localComposing = false
	})

	if p.Bool("focusable", false) {
		box.Focusable().FocusRing(false)
		// 点击作用域内非聚焦态子树时自动将焦点归位至当前容器，使 F2/Delete/方向键无需用户额外 Tab 即可生效；
		// 仅在 FocusWithin 为 false 且作用域处于活跃可见态时触发，避免从作用域内已聚焦文本框抢走焦点。
		box.OnPressInside(func() {
			if !isInactive() && box.Valid() && !box.FocusWithin() {
				box.Focus(ui.FocusOptions{PreventScroll: true, NoRing: true})
			}
		})
	}
	p.ApplyStyle(box)

	// 常驻保活页切入后台隐藏态（visible=false）时立即停用快捷键并释放作用域内焦点与组合态。
	bindKeyScopeVisibility(box, h.SurfaceVisible, func() { localComposing = false })
	bindKeyScopeKeyHandler(
		box,
		bindingMap,
		isInactive,
		func() bool { return localComposing || ui.Untrack(composingPropFn) },
		h,
		onKey,
	)

	box.Children(func() {
		p.MountChildren()
	})
}
