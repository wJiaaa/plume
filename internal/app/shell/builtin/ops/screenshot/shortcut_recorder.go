// shortcut_recorder.go 实现对齐旧版 ShortcutRecorder.tsx 的实时按键录制控件：
// 点击进入录制态并高亮提示，直接监听真实键盘组合键（优先读取 Physical 规避 macOS Option 变音），
// 按 Esc 取消录制，按 Backspace / Delete 清空快捷键，失焦自动退出录制。
package screenshot

import (
	"fmt"
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/screenshot"
	"plume/internal/ui/tokens/theme"
)

type shortcutRecorderState struct {
	recording bool
	el        ui.Element
	recSig    *ui.Signal[bool]
	focusSig  *ui.Signal[bool]
}

func (st *shortcutRecorderState) stop() {
	if st == nil {
		return
	}
	st.recording = false
	if st.recSig != nil && st.recSig.Peek() {
		st.recSig.Set(false)
	}
	if st.focusSig != nil && st.focusSig.Peek() {
		st.focusSig.Set(false)
	}
}

func buildShortcutRecorder(pal theme.Palette, m locales.Messages, st *shortcutRecorderState, value string, onChange func(string)) {
	if st == nil {
		return
	}
	recSig := ui.NewSignal(st.recording)
	focusSig := ui.NewSignal(st.recording)
	st.recSig = recSig
	st.focusSig = focusSig

	trimmed := strings.TrimSpace(value)
	idleDisplay := m.ShotShortcutPress()
	idleTextCol := pal.InkMuted
	if trimmed != "" {
		idleDisplay = domain.FormatShortcutLabel(trimmed, runtime.GOOS)
		idleTextCol = pal.Ink
	}

	btn := ui.ButtonBase().Key("shot-hk-recorder").Style(
		s.MinWidth(148), s.Height(30), s.Padding(0, 12),
		s.Radius(pal.RBtn), s.Align(s.Center), s.Justify(s.Center),
		s.Background(pal.Input), s.BorderWidth(1), s.BorderColor(pal.Line),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(pal.CardHover)),
		s.When(recSig, s.Background(pal.AccentDim), s.BorderColor(pal.Accent)),
	).Label(m.ShotShortcutPress()).Ref(&st.el).FocusBind(focusSig, true)
	pal.Hover(btn)

	btn.OnFocus(func(in bool) {
		if !in && st.recording {
			st.recording = false
			recSig.Set(false)
		}
	})
	btn.OnKey(func(ev ui.KeyEvent) bool {
		if !st.recording {
			return false
		}
		if ev.Key == ui.KeyEscape {
			st.stop()
			return true
		}
		if ev.Key == ui.KeyBackspace || ev.Key == ui.KeyDelete {
			st.stop()
			if onChange != nil {
				onChange("")
			}
			return true
		}
		acc := recordAcceleratorFromEvent(ev)
		if acc == "" {
			return true
		}
		st.stop()
		if onChange != nil {
			onChange(acc)
		}
		return true
	})
	btn.Children(func() {
		ui.Text(func() string {
			if recSig.Get() {
				return m.ShotShortcutPressHint()
			}
			return idleDisplay
		}).Style(
			s.FontSize(theme.FontCaption), s.FontFeatures("tnum"),
			s.FontWeight(theme.WeightMedium), s.SingleLine(true),
			s.TextColor(func() s.Color {
				if recSig.Get() {
					return pal.Accent
				}
				return idleTextCol
			}),
		)
	})
	btn.OnClick(func() {
		st.recording = true
		recSig.Set(true)
		focusSig.Set(true)
	})
}

// recordAcceleratorFromEvent 将真实按下事件转换为规范全局热键字符串（至少含一个修饰键，或 F1-F12 功能键）。
func recordAcceleratorFromEvent(ev ui.KeyEvent) string {
	key := ev.Physical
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
