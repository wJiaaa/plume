// divider_row.go 提供带左右细线、居中图标与标签的对话流分隔行原子组件（供上下文压缩与模型切换分隔线复用）。
package display

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// DividerRowSpec 描述居中图标分隔行的文案、可选副标题与色彩语义。
type DividerRowSpec struct {
	Key    string
	Icon   *ui.SVG
	Text   string
	Detail string
	Color  ui.Color
}

// DividerRow 渲染一行左右 1px 浅细线夹居中图标和简短标签的静音分隔条。
func DividerRow(c *ui.Context, p theme.Palette, spec DividerRowSpec) ui.Element {
	fg := spec.Color
	if fg.A == 0 {
		fg = p.InkFaint
	}
	row := ui.Row(c.Key(spec.Key)).FillWidth().AlignItems(ui.Center).Gap(theme.Space10).Padding(theme.Space4, 0)
	row.Children(func() {
		ui.Box(c).Grow(1).MinWidth(16).Height(1).Background(p.LineSoft)
		ui.Row(c).Shrink(1).MinWidth(0).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			if spec.Icon != nil {
				ui.Icon(c, spec.Icon).Size(12, 12).TextColor(fg).Shrink(0)
			}
			tip := spec.Detail
			if tip == "" {
				tip = spec.Text
			}
			t := ui.Text(c, spec.Text).FontSize(11.5).TextColor(fg).SingleLine().Shrink(1).MinWidth(0)
			if tip != "" {
				t.Tooltip(tip)
			}
		})
		ui.Box(c).Grow(1).MinWidth(16).Height(1).Background(p.LineSoft)
	})
	return row
}
