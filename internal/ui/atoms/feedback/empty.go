// empty.go 提供居中空态与错误态占位视图（图标 + 标题 + 副标题 + 可选操作区）。
package feedback

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// EmptySpec 描述空状态或错误占位视图的内容与布局参数。
type EmptySpec struct {
	Key       string
	Icon      *ui.SVG
	IconSize  float32
	IconColor s.Color
	Title     string
	Subtitle  string
	SubColor  s.Color
	SubSize   float32
	Gap       float32
	PadBottom float32
	Actions   func()
}

// EmptyState 渲染居中对齐的空状态或异常占位组件。
func EmptyState(p theme.Palette, spec EmptySpec) {
	iconSize := spec.IconSize
	if iconSize <= 0 {
		iconSize = 28
	}
	iconColor := spec.IconColor
	if !iconColor.IsSet() {
		iconColor = p.InkFaint
	}
	subColor := spec.SubColor
	if !subColor.IsSet() {
		subColor = p.InkMuted
	}
	subSize := spec.SubSize
	if subSize <= 0 {
		subSize = theme.FontSmall
	}
	gap := spec.Gap
	if gap <= 0 {
		gap = theme.Space10
	}

	col := ui.Column().Key(spec.Key).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Align(s.Center), s.Justify(s.Center),
		s.Gap(gap), s.Padding(0, theme.Space24, spec.PadBottom, theme.Space24),
	)
	col.Children(func() {
		if spec.Icon != nil {
			ui.Icon(spec.Icon).Style(s.Width(iconSize), s.Height(iconSize), s.TextColor(iconColor))
		}
		if spec.Title != "" {
			ui.Text(spec.Title).Style(s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
		}
		if spec.Subtitle != "" {
			ui.Text(spec.Subtitle).Style(s.FontSize(subSize), s.TextColor(subColor), s.TextAlign(s.Center))
		}
		if spec.Actions != nil {
			spec.Actions()
		}
	})
}
