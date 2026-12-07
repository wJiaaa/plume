// select.go 提供扁平克制的标准下拉选择触发器（Select），与 overlay.Popover 组合承载选项菜单。
package form

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// SelectSpec 描述下拉选择框触发按钮的展示与交互状态。
type SelectSpec struct {
	Key              string
	Label            string
	Value            string
	Placeholder      string
	LeadingImage     ui.ImageSource // 可选前置应用/品牌图标，nil 时不占宽
	LeadingImageSize float32        // 0 时默认 15
	Width            float32        // >0 固定宽，否则按内容自适应或填满父容器
	FillWidth        bool
	Height           float32 // 0 时默认 HeightDefault (30)
	Open             bool
	Disabled         bool
	Anchor           *ui.Handle
	OnClick          func()
}

func hasValidImage(src ui.ImageSource) bool {
	if src == nil {
		return false
	}
	switch s := src.(type) {
	case *ui.Bitmap:
		return s != nil
	case *ui.SVG:
		return s != nil
	default:
		w, h := ui.ImageSize(src)
		return w > 0 && h > 0
	}
}

// Select 渲染标准单行下拉选择触发器，遵循 Satin 扁平实面、聚焦/展开描边与主题平滑过渡规范。
func Select(c *ui.Context, p theme.Palette, spec SelectSpec) ui.Element {
	h := spec.Height
	if h <= 0 {
		h = theme.HeightDefault
	}
	display := spec.Value
	textCol := p.Ink
	if display == "" {
		display = spec.Placeholder
		textCol = p.InkFaint
	}
	label := spec.Label
	if label == "" {
		label = display
	}

	btn := ui.ButtonBase(c.Key(spec.Key)).Height(h).Padding(0, theme.Space8, 0, theme.Space10).
		Radius(p.RBtn).AlignItems(ui.Center).Label(label).Disabled(spec.Disabled)
	if spec.FillWidth {
		btn.FillWidth()
	} else if spec.Width > 0 {
		btn.Width(spec.Width)
	}
	if spec.Anchor != nil {
		btn.Bind(spec.Anchor)
	}
	if spec.Disabled {
		btn.Opacity(0.45)
	} else {
		btn.Cursor(ui.CursorPointer)
	}

	bg := p.Card
	borderCol := p.Line
	if spec.Open {
		borderCol = p.Accent.Alpha(theme.Lerp(0.45, 0.55, p.DarkMix))
		bg = p.CardHover
	} else if !spec.Disabled && btn.Hovered() {
		bg = p.CardHover
	}
	p.Hover(btn.Background(bg).Border(1, borderCol))
	btn.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).MinWidth(0).Children(func() {
			if hasValidImage(spec.LeadingImage) {
				imgSize := spec.LeadingImageSize
				if imgSize <= 0 {
					imgSize = 15
				}
				ui.Image(c, spec.LeadingImage).Size(imgSize, imgSize).Fit(ui.Contain).Shrink(0)
			}
			ui.Text(c, display).FontSize(theme.FontControl).TextColor(textCol).SingleLine().Grow(1).MinWidth(0)
			chevKey := spec.Key
			if chevKey == "" {
				chevKey = spec.Label
			}
			action.AnimatedIcon(c, chevKey+"-chev", icons.ChevronDown, 14, p.IconMuted, !spec.Disabled && (spec.Open || btn.Hovered()), p.Reduced)
		})
	})
	if !spec.Disabled && spec.OnClick != nil {
		btn.OnClick(spec.OnClick)
	}
	return btn
}
