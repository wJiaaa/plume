// color_field.go 提供带色块预览与 #RRGGBB 等宽编辑的颜色输入控件（不依赖 overlay，浮层由调用方按需锚定）。
package form

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// CanonicalHex 转发 theme.CanonicalHex，保持调用方兼容。
func CanonicalHex(text string) (string, bool) {
	return theme.CanonicalHex(text)
}

// ColorToHex 转发 theme.ColorToHex，保持调用方兼容。
func ColorToHex(col s.Color) string {
	return theme.ColorToHex(col)
}

// ContrastingHexInk 转发 theme.ContrastingHexInk，保持调用方兼容。
func ContrastingHexInk(hex string) s.Color {
	return theme.ContrastingHexInk(hex)
}

// ColorFieldSpec 描述颜色输入控件的配置与交互回调。
type ColorFieldSpec struct {
	Key         string
	Label       string
	Value       *ui.Signal[string] // 目标 Hex 颜色值信号，如 "#339CFF"
	Width       float32
	ReadOnly    bool
	OnChange    func(hex string)
	OnPickClick func() // 可选：点击左侧色块时通知调用方展开/收起外部选色浮层
}

func displayHex(raw string) string {
	if norm, ok := CanonicalHex(raw); ok {
		return norm
	}
	return raw
}

// ColorField 渲染色块触发器 + 等宽 #RRGGBB 输入框，返回外框容器与色块触发按钮（供调用方挂接 overlay.Popover）。
func ColorField(spec ColorFieldSpec) (box, trigger ui.Element) {
	r := theme.Reader()
	val := spec.Value
	if val == nil {
		val = ui.NewSignal("")
	}
	initDisp := displayHex(val.Peek())
	draft := ui.NewSignal(initDisp)
	lastSynced := initDisp
	focused := false

	// 外部值切换（如切换浅/深模式、点选预设或外部 ColorPicker 拖色）时同步显示，但不打断用户半截输入。
	ui.Watch(val.Get, func(next, _ string) {
		disp := displayHex(next)
		if spec.ReadOnly {
			lastSynced = disp
			draft.Set(disp)
			return
		}
		if disp == lastSynced {
			return
		}
		curNorm, curOK := CanonicalHex(draft.Peek())
		if !focused || (curOK && curNorm == lastSynced) {
			draft.Set(disp)
		}
		lastSynced = disp
	})

	width := spec.Width
	if width <= 0 {
		width = 112
	}

	validMemo := ui.NewMemo(func() bool {
		_, ok := CanonicalHex(draft.Get())
		return ok
	})
	swatchColor := ui.NewMemo(func() s.Color {
		if col, ok := theme.ParseHex(draft.Get()); ok {
			return col
		}
		if col, ok := theme.ParseHex(val.Get()); ok {
			return col
		}
		return r.Get().CardHover
	})

	boxAttrs := []s.Attr{
		s.Width(width), s.Height(theme.HeightDefault),
		s.Padding(0, theme.Space8, 0, theme.Space6), s.Gap(theme.Space6),
		s.BorderWidth(1), s.Align(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			base := []s.Attr{
				s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.Line),
				theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
			}
			if !spec.ReadOnly {
				focusBorder := cur.InkFaint.Alpha(0.55)
				base = append(base, s.Hover(s.BorderColor(focusBorder)), s.FocusWithin(s.BorderColor(focusBorder)))
			}
			base = append(base, s.When(func() bool { return !validMemo.Get() },
				s.BorderColor(cur.Danger),
				s.Hover(s.BorderColor(cur.Danger)),
				s.FocusWithin(s.BorderColor(cur.Danger)),
			))
			return s.Of(base...)
		}),
	}
	if spec.ReadOnly {
		boxAttrs = append(boxAttrs, s.Opacity(0.75))
	}

	box = ui.Row().Key(spec.Key + "-box").Style(boxAttrs...)
	box.Children(func() {
		canPick := !spec.ReadOnly && spec.OnPickClick != nil
		var disFn func() bool
		if !canPick {
			disFn = func() bool { return true }
		}
		var onPick func()
		if canPick {
			onPick = spec.OnPickClick
		}
		swatchLabel := spec.Label + " color"
		trigger = primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:        spec.Key + "-swatch",
			Label:      func() string { return swatchLabel },
			Tone:       primitive.ToneBare,
			Radius:     primitive.RadiusXS,
			Width:      18,
			Height:     18,
			ShrinkZero: true,
			Disabled:   disFn,
			ExtraStyle: []s.Attr{
				s.Background(swatchColor),
				s.BorderWidth(1),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.BorderColor(cur.Ink.Alpha(0.18))
				}),
			},
			OnClick: onPick,
		})

		ti := ui.TextInputBase(draft)
		ti.OnChange(func() {
			if spec.ReadOnly {
				return
			}
			if norm, ok := CanonicalHex(draft.Peek()); ok && norm != lastSynced {
				lastSynced = norm
				val.Set(norm)
				if spec.OnChange != nil {
					spec.OnChange(norm)
				}
			}
		})
		ti.OnTextKey(func(k ui.TextKey) bool {
			if k.Key != ui.KeyEnter {
				return false
			}
			if norm, ok := CanonicalHex(k.Text()); ok {
				draft.Set(norm)
				k.SetText(norm)
				if !spec.ReadOnly && norm != lastSynced {
					lastSynced = norm
					val.Set(norm)
					if spec.OnChange != nil {
						spec.OnChange(norm)
					}
				}
			} else {
				disp := displayHex(val.Peek())
				draft.Set(disp)
				k.SetText(disp)
			}
			return true
		})

		input := ti.Key(spec.Key).
			Label(spec.Label).
			Style(
				s.Font("monospace"), s.FontSize(theme.FontSmall),
				s.TextColor(func() s.Color {
					cur := r.Get()
					if !validMemo.Get() {
						return cur.Danger
					}
					return cur.Ink
				}),
				s.Grow(1), s.MinWidth(0),
			).
			Disabled(spec.ReadOnly).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		input.OnFocus(func(in bool) {
			focused = in
			if !in {
				if norm, ok := CanonicalHex(draft.Peek()); ok {
					lastSynced = norm
					draft.Set(norm)
				} else {
					draft.Set(displayHex(val.Peek()))
				}
			}
		})
	})
	return box, trigger
}
