// divider_row.go 提供带左右细线、居中图标与标签的对话流分隔行原子组件（供上下文压缩与模型切换分隔线复用）。
package display

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// DividerRowSpec 描述居中图标分隔行的文案、可选副标题与色彩语义。
type DividerRowSpec struct {
	Key      string
	Icon     *ui.SVG
	Text     string
	TextFunc func() string // 可选响应式标签文案，非空时优先于 Text 原地更新
	Detail   string
	Color    s.Color
}

// DividerRow 渲染一行左右 1px 浅细线夹居中图标和简短标签的静音分隔条。
func DividerRow(spec DividerRowSpec) ui.Element {
	r := theme.Reader()
	lineCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })
	fgAttr := s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint }))
	if spec.Color.IsSet() && spec.Color.A != 0 {
		fgAttr = s.TextColor(spec.Color)
	}
	row := ui.Row().Key(spec.Key).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10), s.Padding(theme.Space4, 0))
	row.Children(func() {
		ui.Box().Style(s.Grow(1), s.MinWidth(16), s.Height(1), s.Background(lineCol))
		ui.Row().Style(s.Shrink(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			if spec.Icon != nil {
				ui.Icon(spec.Icon).Style(s.Width(12), s.Height(12), fgAttr, s.NoShrink(true))
			}
			if spec.TextFunc != nil {
				t := ui.Text(spec.TextFunc).Style(s.FontSize(11.5), fgAttr, s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
				if spec.Detail != "" {
					t.Tooltip(spec.Detail)
				} else {
					t.Tooltip(spec.TextFunc)
				}
			} else {
				tip := spec.Detail
				if tip == "" {
					tip = spec.Text
				}
				t := ui.Text(spec.Text).Style(s.FontSize(11.5), fgAttr, s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
				if tip != "" {
					t.Tooltip(tip)
				}
			}
		})
		ui.Box().Style(s.Grow(1), s.MinWidth(16), s.Height(1), s.Background(lineCol))
	})
	return row
}
