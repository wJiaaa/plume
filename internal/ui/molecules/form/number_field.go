// number_field.go 提供带合法草稿过滤、范围钳制与步进支持的数值输入控件，供字号、行高、重试参数等设置项共用。
package form

import (
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// NumberFieldSpec 描述数值输入框的配置与回调。
type NumberFieldSpec struct {
	Key          string
	Label        string
	Value        float64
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

type numberFieldState struct {
	initialized bool
	draft       string
	lastProp    string
	wasFocused  bool
}

// NumberField 渲染数值输入控件：支持合法草稿过滤、上下方向键、微调步进按钮、回车与失焦自动钳制提交。
func NumberField(c *ui.Context, p theme.Palette, spec NumberFieldSpec) ui.Element {
	step := spec.Step
	if step <= 0 {
		step = 1
	}
	bounds := NumberBounds{Min: spec.Min, Max: spec.Max, Step: step}
	decimals := DecimalsOf(step)
	propText := ""
	if !spec.Empty {
		propText = FormatNumber(spec.Value, decimals)
	}
	width := spec.Width
	if width <= 0 {
		width = 82
	}
	height := spec.Height
	if height <= 0 {
		height = theme.HeightDefault
	}

	row := ui.Row(c.Key(spec.Key + "-wrap")).AlignItems(ui.Center).Gap(theme.Space6)
	st := ui.Local(row, "num-state", func() numberFieldState { return numberFieldState{} })
	if !st.initialized {
		st.initialized = true
		st.draft = propText
		st.lastProp = propText
	}

	commit := func(raw string) {
		if spec.Disabled {
			st.draft = propText
			st.lastProp = propText
			return
		}
		if next, ok := CommitNumberDraft(raw, bounds); ok {
			formatted := FormatNumber(next, decimals)
			st.draft = formatted
			st.lastProp = formatted
			if spec.OnChange != nil && (spec.Empty || math.Abs(next-spec.Value) > 1e-9) {
				spec.OnChange(next)
			}
			return
		}
		st.draft = propText
		st.lastProp = propText
	}

	applyStep := func(delta float64) {
		if spec.Disabled || spec.Empty {
			return
		}
		base := spec.Value
		if parsed, ok := CommitNumberDraft(st.draft, bounds); ok {
			base = parsed
		}
		next := StepNumber(base, delta, bounds)
		formatted := FormatNumber(next, decimals)
		st.draft = formatted
		st.lastProp = formatted
		if spec.OnChange != nil && math.Abs(next-spec.Value) > 1e-9 {
			spec.OnChange(next)
		}
	}

	row.Children(func() {
		box := ui.Row(c.Key(spec.Key+"-box")).Width(width).Height(height).
			Padding(0, theme.Space4, 0, theme.Space8).Gap(theme.Space2).
			Radius(p.RBtn).Background(p.Input).AlignItems(ui.Center)
		border := p.Line
		if !spec.Disabled && (st.wasFocused || box.Hovered()) {
			border = p.InkFaint.Alpha(0.55)
		}
		p.HoverWith(box.Border(1, border), motion.FieldFocus())
		if spec.Disabled {
			box.Opacity(0.45)
		}

		box.Children(func() {
			prevDraft := st.draft
			input := ui.TextInputBase(c.Key(spec.Key), &st.draft).
				Label(spec.Label).
				FontSize(theme.FontControl).FontFeatures("tnum").TextColor(p.Ink).
				Disabled(spec.Disabled).Grow(1).MinWidth(0).
				ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
			input.OnTextKey(func(k ui.TextKey) bool {
				switch k.Key {
				case ui.KeyEnter:
					commit(k.Text())
					k.SetText(st.draft)
					return true
				case ui.KeyUp:
					applyStep(step)
					k.SetText(st.draft)
					return true
				case ui.KeyDown:
					applyStep(-step)
					k.SetText(st.draft)
					return true
				}
				return false
			})

			focused := input.Focused()
			if st.draft != prevDraft {
				if !IsLegalNumberDraft(st.draft, bounds) {
					st.draft = prevDraft
				}
			}
			if st.wasFocused && !focused {
				commit(st.draft)
			} else if !focused && propText != st.lastProp {
				st.draft = propText
				st.lastProp = propText
			}
			st.wasFocused = focused

			if !spec.HideSteppers && !spec.Disabled && !spec.Empty {
				ui.Column(c).Shrink(0).Justify(ui.Center).Gap(1).Children(func() {
					incBtn := ui.ButtonBase(c.Key(spec.Key+"-inc")).Size(16, 11).Radius(3).Center().
						Cursor(ui.CursorPointer).Label(spec.Label + " +")
					incBg := ui.Transparent
					if incBtn.Hovered() {
						incBg = p.CardHover
					}
					p.Hover(incBtn.Background(incBg))
					incBtn.Children(func() {
						ui.Icon(c, icons.ChevronUp).Size(10, 10).TextColor(p.InkMuted)
					})
					incBtn.OnClick(func() { applyStep(step) })

					decBtn := ui.ButtonBase(c.Key(spec.Key+"-dec")).Size(16, 11).Radius(3).Center().
						Cursor(ui.CursorPointer).Label(spec.Label + " -")
					decBg := ui.Transparent
					if decBtn.Hovered() {
						decBg = p.CardHover
					}
					p.Hover(decBtn.Background(decBg))
					decBtn.Children(func() {
						ui.Icon(c, icons.ChevronDown).Size(10, 10).TextColor(p.InkMuted)
					})
					decBtn.OnClick(func() { applyStep(-step) })
				})
			}
		})

		if spec.Unit != "" {
			unit := ui.Text(c, spec.Unit).FontSize(theme.FontSmall).TextColor(p.InkFaint).Shrink(0)
			if spec.Disabled {
				unit.Opacity(0.45)
			}
		}
	})
	return row
}
