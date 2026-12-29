// chip.go 提供克制的切换芯片按钮（Chip），底层组合 primitive.ClickableBox 统一悬停、选中与禁用态。
package action

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

// ChipSpec 描述可切换/可选中芯片按钮的外观与行为。
type ChipSpec struct {
	Key      string
	Label    func() string // 芯片文案读取器（nil 视为空串；支持静态闭包或响应式语言绑定）
	Tooltip  func() string // 可选悬停提示文案读取器（nil 时不挂载 Tooltip）
	Icon     *ui.SVG
	Selected func() bool // 可选选中态读取器（nil 表示未选中）
	Accent   bool        // 选中时使用 AccentDim 底 + Accent 边框与文字；默认使用克制中性 CardHover + Line
	Height   float32
	PadX     float32
	FontSize float32
	Disabled bool
	OnClick  func()
}

// Chip 渲染克制圆角芯片按钮，组合 primitive.ClickableBox 统一管理悬停、无障碍选中态与禁用态。
func Chip(spec ChipSpec) ui.Element {
	r := theme.Reader()
	h := spec.Height
	if h <= 0 {
		h = theme.HeightCompact
	}
	padX := spec.PadX
	if padX <= 0 {
		padX = 9
	}
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = theme.FontCaption
	}

	labelFn := spec.Label
	if labelFn == nil {
		labelFn = func() string { return "" }
	}
	var disFn func() bool
	if spec.Disabled {
		disFn = func() bool { return true }
	}
	selFn := spec.Selected
	if selFn == nil {
		selFn = func() bool { return false }
	}

	tone := primitive.ToneCard
	if spec.Accent {
		tone = primitive.ToneActiveAccent
	}
	extra := []s.Attr{
		s.BorderWidth(1),
		s.Dynamic(func() s.Attr {
			cur := r.Get()
			if selFn() {
				if spec.Accent {
					return s.Of(s.BorderColor(cur.Accent), s.FontWeight(theme.WeightMedium))
				}
				return s.Of(s.BorderColor(cur.Line), s.FontWeight(theme.WeightMedium))
			}
			return s.Of(s.Background(cur.Input), s.BorderColor(cur.LineSoft), s.TextColor(cur.InkMuted), s.FontWeight(theme.WeightRegular))
		}),
	}
	if spec.Disabled {
		extra = append(extra, s.Opacity(0.45))
	}

	return primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        spec.Key,
		Label:      labelFn,
		Tooltip:    spec.Tooltip,
		Tone:       tone,
		Radius:     primitive.RadiusSM,
		Height:     h,
		Padding:    s.Padding(0, padX),
		Justify:    s.Center,
		Selected:   selFn,
		Disabled:   disFn,
		ExtraStyle: extra,
		OnClick:    spec.OnClick,
		Children: func(_ primitive.InteractiveState) {
			if spec.Icon != nil {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
					ui.Icon(spec.Icon).Style(s.Width(12.5), s.Height(12.5), s.NoShrink(true))
					ui.Text(labelFn).Style(s.FontSize(fontSize), s.TextBoxTrim(s.TrimBoth), s.TextBoxEdge(s.EdgeIdeographic), s.SingleLine(true))
				})
				return
			}
			ui.Text(labelFn).Style(s.FontSize(fontSize), s.TextBoxTrim(s.TrimBoth), s.TextBoxEdge(s.EdgeIdeographic), s.SingleLine(true))
		},
	})
}
