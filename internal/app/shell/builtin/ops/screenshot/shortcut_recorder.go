// shortcut_recorder.go 实现对齐旧版 ShortcutRecorder.tsx 的实时按键录制控件：
// 点击进入录制态并高亮提示，直接监听真实键盘组合键（优先读取 PhysicalKey 规避 macOS Option 变音），
// 按 Esc 取消录制，按 Backspace / Delete 清空快捷键，失焦自动退出录制。
package screenshot

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/screenshot"
	"plume/internal/ui/tokens/theme"
)

type shortcutRecorderState struct {
	recording bool
	handle    ui.Handle
}

func buildShortcutRecorder(c *ui.Context, pal theme.Palette, m locales.Messages, st *shortcutRecorderState, value string, onChange func(string)) {
	if st == nil {
		return
	}
	if st.recording && !st.handle.Focused(c) {
		st.recording = false
	}

	display := m.ShotShortcutPress()
	textCol := pal.InkMuted
	bg := pal.Input
	borderCol := pal.Line
	switch {
	case st.recording:
		display = m.ShotShortcutPressHint()
		textCol = pal.Accent
		bg = pal.AccentDim
		borderCol = pal.Accent
	case strings.TrimSpace(value) != "":
		display = domain.FormatShortcutLabel(value, runtime.GOOS)
		textCol = pal.Ink
	}

	btn := ui.ButtonBase(c.Key("shot-hk-recorder")).MinWidth(148).Height(30).Padding(0, 12).
		Radius(pal.RBtn).Center().Background(bg).Border(1, borderCol).
		Cursor(ui.CursorPointer).Label(m.ShotShortcutPress()).Bind(&st.handle)
	if !st.recording && btn.Hovered() {
		pal.Hover(btn.Background(pal.CardHover))
	} else {
		pal.Hover(btn)
	}
	btn.HandleInput(func(ev ui.InputEvent) bool {
		if !st.recording || ev.Kind != ui.InputKeyDown {
			return false
		}
		if ev.Key == ui.KeyEscape {
			st.recording = false
			st.handle.CancelFocus(c)
			return true
		}
		if ev.Key == ui.KeyBackspace || ev.Key == ui.KeyDelete {
			st.recording = false
			st.handle.CancelFocus(c)
			if onChange != nil {
				onChange("")
			}
			return true
		}
		acc := recordAcceleratorFromEvent(ev)
		if acc == "" {
			return true
		}
		st.recording = false
		st.handle.CancelFocus(c)
		if onChange != nil {
			onChange(acc)
		}
		return true
	})
	btn.Children(func() {
		ui.Text(c, display).FontSize(theme.FontCaption).FontFeatures("tnum").
			FontWeight(theme.WeightMedium).TextColor(textCol).SingleLine()
	})
	btn.OnClick(func() {
		st.recording = true
		st.handle.Focus(c)
	})
}

// recordAcceleratorFromEvent 将真实按下事件转换为规范全局热键字符串（至少含一个修饰键，或 F1-F12 功能键）。
func recordAcceleratorFromEvent(ev ui.InputEvent) string {
	key := ev.PhysicalKey
	if key == ui.KeyUnknown {
		key = ev.Key
	}
	keyName, isFuncKey := keyToAcceleratorName(key)
	if keyName == "" {
		return ""
	}
	var parts []string
	if ev.Mods&ui.Cmd != 0 {
		parts = append(parts, "CmdOrCtrl")
	}
	if ev.Mods&ui.Ctrl != 0 && ev.Mods&ui.Cmd == 0 {
		parts = append(parts, "Ctrl")
	}
	if ev.Mods&ui.Alt != 0 {
		parts = append(parts, "Alt")
	}
	if ev.Mods&ui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	if len(parts) == 0 && !isFuncKey {
		return ""
	}
	parts = append(parts, keyName)
	return strings.Join(parts, "+")
}

func keyToAcceleratorName(k ui.Key) (name string, isFunc bool) {
	if k >= ui.KeyA && k <= ui.KeyZ {
		return string(rune('A' + (k - ui.KeyA))), false
	}
	if k >= ui.Key0 && k <= ui.Key9 {
		return string(rune('0' + (k - ui.Key0))), false
	}
	if k >= ui.KeyF1 && k <= ui.KeyF12 {
		return fmt.Sprintf("F%d", int(k-ui.KeyF1)+1), true
	}
	switch k {
	case ui.KeySpace:
		return "Space", false
	case ui.KeyMinus:
		return "-", false
	case ui.KeyEqual:
		return "=", false
	case ui.KeyComma:
		return ",", false
	case ui.KeyPeriod:
		return ".", false
	case ui.KeySlash:
		return "/", false
	case ui.KeySemicolon:
		return ";", false
	case ui.KeyQuote:
		return "'", false
	case ui.KeyBracketLeft:
		return "[", false
	case ui.KeyBracketRight:
		return "]", false
	case ui.KeyBackslash:
		return `\`, false
	case ui.KeyBackquote:
		return "`", false
	case ui.KeyUp:
		return "Up", false
	case ui.KeyDown:
		return "Down", false
	case ui.KeyLeft:
		return "Left", false
	case ui.KeyRight:
		return "Right", false
	default:
		return "", false
	}
}
