// number_field.go 提供带合法草稿过滤、范围钳制与步进支持的数值输入控件，供字号、行高、重试参数等设置项共用。
package form

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// NumberFieldSpec 描述数值输入框的配置与回调。
type NumberFieldSpec struct {
	Key          string
	Label        string
	Value        *ui.Signal[float64]
	Empty        bool // true 时展示空串（例如「不限」禁用态）
	Min          float64
	Max          float64
	Step         float64 // <= 0 时默认 1
	Width        float32 // <= 0 时默认 82
	Height       float32 // <= 0 时默认 HeightDefault(30)
	Unit         string  // 可选后缀单位，如 "px"、"秒"、"次"
	HideSteppers bool    // 为 true 时不渲染右侧加减步进按钮
	Disabled     bool
	OnChange     func(float64)
}

// NumberField 渲染数值输入控件：支持合法草稿过滤、上下方向键、微调步进按钮、回车与失焦自动钳制提交。
func NumberField(spec NumberFieldSpec) ui.Element {
	r := theme.Reader()
	step := spec.Step
	if step <= 0 {
		step = 1
	}
	bounds := NumberBounds{Min: spec.Min, Max: spec.Max, Step: step}
	decimals := DecimalsOf(step)
	val := spec.Value
	if val == nil {
		val = ui.NewSignal(spec.Min)
	}

	formatProp := func(v float64) string {
		if spec.Empty {
			return ""
		}
		return FormatNumber(v, decimals)
	}
	initDraft := formatProp(val.Peek())
	draft := ui.NewSignal(initDraft)
	lastLegal := initDraft
	focused := false

	ui.Watch(val.Get, func(next, _ float64) {
		if spec.Empty || focused {
			return
		}
		formatted := FormatNumber(next, decimals)
		lastLegal = formatted
		draft.Set(formatted)
	})

	width := spec.Width
	if width <= 0 {
		width = 82
	}
	height := spec.Height
	if height <= 0 {
		height = theme.HeightDefault
	}

	commit := func(raw string) string {
		curProp := formatProp(val.Peek())
		if spec.Disabled {
			lastLegal = curProp
			draft.Set(curProp)
			return curProp
		}
		if next, ok := CommitNumberDraft(raw, bounds); ok {
			formatted := FormatNumber(next, decimals)
			lastLegal = formatted
			draft.Set(formatted)
			changed := spec.Empty || math.Abs(next-val.Peek()) > 1e-9
			if changed {
				val.Set(next)
				if spec.OnChange != nil {
					spec.OnChange(next)
				}
			}
			return formatted
		}
		lastLegal = curProp
		draft.Set(curProp)
		return curProp
	}

	applyStep := func(delta float64) string {
		if spec.Disabled || spec.Empty {
			return draft.Peek()
		}
		base := val.Peek()
		if parsed, ok := CommitNumberDraft(draft.Peek(), bounds); ok {
			base = parsed
		}
		next := StepNumber(base, delta, bounds)
		formatted := FormatNumber(next, decimals)
		lastLegal = formatted
		draft.Set(formatted)
		if math.Abs(next-val.Peek()) > 1e-9 {
			val.Set(next)
			if spec.OnChange != nil {
				spec.OnChange(next)
			}
		}
		return formatted
	}

	row := ui.Row().Key(spec.Key+"-wrap").Style(s.Align(s.Center), s.Gap(theme.Space6))
	row.Children(func() {
		boxAttrs := []s.Attr{
			s.Width(width), s.Height(height),
			s.Padding(0, theme.Space4, 0, theme.Space8), s.Gap(theme.Space2),
			s.BorderWidth(1), s.Align(s.Center),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				base := []s.Attr{
					s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.Line),
					theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
				}
				if !spec.Disabled {
					focusBorder := cur.InkFaint.Alpha(0.55)
					base = append(base, s.Hover(s.BorderColor(focusBorder)), s.FocusWithin(s.BorderColor(focusBorder)))
				}
				return s.Of(base...)
			}),
		}
		if spec.Disabled {
			boxAttrs = append(boxAttrs, s.Opacity(0.45))
		}

		box := ui.Row().Key(spec.Key + "-box").Style(boxAttrs...)
		box.Children(func() {
			ti := ui.TextInputBase(draft)
			ti.OnChange(func() {
				cur := draft.Peek()
				if !IsLegalNumberDraft(cur, bounds) {
					draft.Set(lastLegal)
					return
				}
				lastLegal = cur
			})
			ti.OnTextKey(func(k ui.TextKey) bool {
				switch k.Key {
				case ui.KeyEnter:
					k.SetText(commit(k.Text()))
					return true
				case ui.KeyUp:
					k.SetText(applyStep(step))
					return true
				case ui.KeyDown:
					k.SetText(applyStep(-step))
					return true
				}
				return false
			})
			input := ti.Key(spec.Key).
				Label(spec.Label).
				Style(s.FontSize(theme.FontControl), s.FontFeatures("tnum"), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })), s.Grow(1), s.MinWidth(0)).
				Disabled(spec.Disabled).
				ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
			input.OnFocus(func(in bool) {
				focused = in
				if !in {
					commit(draft.Peek())
				}
			})

			if !spec.HideSteppers && !spec.Disabled && !spec.Empty {
				ui.Column().Style(s.NoShrink(true), s.Justify(s.Center), s.Gap(1)).Children(func() {
					stepAttrs := s.Of(
						s.Width(16), s.Height(11),
						s.Radius(3), s.Align(s.Center), s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Background(s.Transparent),
						theme.StyleOf(r, func(cur theme.Palette) s.Attr {
							return s.Of(s.Hover(s.Background(cur.CardHover)), theme.HoverAttr(cur.Animating))
						}),
					)
					stepIconCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
					ui.ButtonBase().Key(spec.Key + "-inc").Style(stepAttrs).Label(spec.Label + " +").Children(func() {
						ui.Icon(icons.ChevronUp).Style(s.Width(10), s.Height(10), s.TextColor(stepIconCol))
					}).OnClick(func() { applyStep(step) })

					ui.ButtonBase().Key(spec.Key + "-dec").Style(stepAttrs).Label(spec.Label + " -").Children(func() {
						ui.Icon(icons.ChevronDown).Style(s.Width(10), s.Height(10), s.TextColor(stepIconCol))
					}).OnClick(func() { applyStep(-step) })
				})
			}
		})

		if spec.Unit != "" {
			unitAttrs := []s.Attr{s.FontSize(theme.FontSmall), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })), s.NoShrink(true)}
			if spec.Disabled {
				unitAttrs = append(unitAttrs, s.Opacity(0.45))
			}
			ui.Text(spec.Unit).Style(unitAttrs...)
		}
	})
	return row
}
