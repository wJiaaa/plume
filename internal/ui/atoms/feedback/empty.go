// empty.go 提供居中空态与错误态占位视图（图标 + 标题 + 副标题 + 可选操作区）。
package feedback

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// EmptySpec 描述空状态或错误占位视图的内容与布局参数。
type EmptySpec struct {
	Key          string
	Icon         *ui.SVG
	IconSize     float32
	IconColor    s.Color
	Title        string
	TitleFunc    func() string // 可选响应式主标题，非空时优先于 Title 原地更新
	Subtitle     string
	SubtitleFunc func() string // 可选响应式副标题，非空时优先于 Subtitle 原地更新
	SubColor     s.Color
	SubSize      float32
	Gap          float32
	PadBottom    float32
	Actions      func()
}

// EmptyState 渲染居中对齐的空状态或异常占位组件。
func EmptyState(spec EmptySpec) {
	r := theme.Reader()
	iconSize := spec.IconSize
	if iconSize <= 0 {
		iconSize = 28
	}
	iconColorAttr := s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint }))
	if spec.IconColor.IsSet() {
		iconColorAttr = s.TextColor(spec.IconColor)
	}
	subColorAttr := s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted }))
	if spec.SubColor.IsSet() {
		subColorAttr = s.TextColor(spec.SubColor)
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
			ui.Icon(spec.Icon).Style(s.Width(iconSize), s.Height(iconSize), iconColorAttr)
		}
		if spec.TitleFunc != nil {
			ui.Text(spec.TitleFunc).Style(
				s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			)
		} else if spec.Title != "" {
			ui.Text(spec.Title).Style(
				s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })),
			)
		}
		if spec.SubtitleFunc != nil {
			ui.Text(spec.SubtitleFunc).Style(s.FontSize(subSize), subColorAttr, s.TextAlign(s.Center))
		} else if spec.Subtitle != "" {
			ui.Text(spec.Subtitle).Style(s.FontSize(subSize), subColorAttr, s.TextAlign(s.Center))
		}
		if spec.Actions != nil {
			spec.Actions()
		}
	})
}
