// empty.go 提供居中空态与错误态占位视图（图标 + 标题 + 副标题 + 可选操作区）。
package feedback

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// EmptySpec 描述空状态或错误占位视图的内容与布局参数。
type EmptySpec struct {
	Key       string
	Icon      *ui.SVG
	IconSize  float32
	IconColor ui.Color
	Title     string
	Subtitle  string
	SubColor  ui.Color
	SubSize   float32
	Gap       float32
	PadBottom float32
	Actions   func()
}

// EmptyState 渲染居中对齐的空状态或异常占位组件。
func EmptyState(c *ui.Context, p theme.Palette, spec EmptySpec) {
	iconSize := spec.IconSize
	if iconSize <= 0 {
		iconSize = 28
	}
	iconColor := spec.IconColor
	if iconColor == (ui.Color{}) {
		iconColor = p.InkFaint
	}
	subColor := spec.SubColor
	if subColor == (ui.Color{}) {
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

	col := ui.Column(c.Key(spec.Key)).Grow(1).MinHeight(0).FillWidth().Center().Gap(gap).
		Padding(0, theme.Space24, spec.PadBottom, theme.Space24)
	col.Children(func() {
		if spec.Icon != nil {
			ui.Icon(c, spec.Icon).Size(iconSize, iconSize).TextColor(iconColor)
		}
		if spec.Title != "" {
			ui.Text(c, spec.Title).FontSize(theme.FontTitle).FontWeight(theme.WeightMedium).TextColor(p.Ink)
		}
		if spec.Subtitle != "" {
			ui.Text(c, spec.Subtitle).FontSize(subSize).TextColor(subColor).TextAlign(ui.Center)
		}
		if spec.Actions != nil {
			spec.Actions()
		}
	})
}
