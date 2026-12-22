// key_scope.go 实现局部焦点快捷键容器 PlumeKeyScope 与键名解析。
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

func parseScopedKeyBindings(raw string) []scopedKeyBinding {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	seen := make(map[ui.Key]bool, len(parts))
	out := make([]scopedKeyBinding, 0, len(parts))
	for _, part := range parts {
		k, name, ok := parseScopedKeyName(part)
		if !ok || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, scopedKeyBinding{key: k, name: name})
	}
	return out
}

func mountPlumeKeyScope(p tsx.Props, h Hooks) {
	key := strings.TrimSpace(p.String("key"))
	if key == "" {
		key = nextKey("plume-keys")
	}
	disabledFn := p.BoolFunc("disabled", false)
	onKey := p.Callback("onKey")
	bindings := parseScopedKeyBindings(p.String("keys"))

	box := ui.Column().Key(key).Style(s.Width(s.Fill))
	if p.Bool("focusable", false) {
		box.Focusable().FocusRing(false)
		// 点击作用域内非聚焦态子树时自动将焦点归位至当前容器，使 F2/Delete/方向键无需用户额外 Tab 即可生效；
		// 仅在 FocusWithin 为 false 时触发，避免从作用域内已聚焦文本框抢走焦点。
		box.OnPressInside(func() {
			if !ui.Untrack(disabledFn) && box.Valid() && !box.FocusWithin() {
				box.Focus(ui.FocusOptions{PreventScroll: true, NoRing: true})
			}
		})
	}
	p.ApplyStyle(box)
	// 元素级 OnShortcut 仅在子树持有焦点且未被文本框消费时触发，不注册全局窗口快捷键。
	for _, b := range bindings {
		binding := b
		box.OnShortcut(0, binding.key, func() {
			if ui.Untrack(disabledFn) {
				return
			}
			h.markTrustedInput()
			if onKey != nil {
				onKey(binding.name)
			}
		})
	}
	box.Children(func() {
		p.MountChildren()
	})
}
