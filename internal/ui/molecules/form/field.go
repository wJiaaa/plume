// field.go 提供表单字段容器（标签 + 必填星标 + 控件槽 + 帮助说明 + 内联校验错误）。
// 遵循 Satin 表单规范：校验错误始终内联显示在字段下方，绝不用弹窗打断输入。
package form

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// FieldSpec 描述单个表单字段的元信息。
type FieldSpec struct {
	Key      string
	Label    string
	Required bool
	Hint     string
	Error    func() string // 可选内联错误文案读取器（nil 或空串时回退显示 Hint）
	Gap      float32
}

// Field 渲染标准表单字段包装容器，将控件与标签、说明和内联错误统一对齐。
func Field(spec FieldSpec, control func()) ui.Element {
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	gap := spec.Gap
	if gap <= 0 {
		gap = theme.Space4
	}
	col := ui.Column().Key(spec.Key).Style(s.Width(s.Fill), s.Gap(gap))
	col.Children(func() {
		if spec.Label != "" {
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space4), s.Align(s.Center)).Children(func() {
				ui.Text(spec.Label).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.TextMuted))
				if spec.Required {
					ui.Text("*").Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Danger))
				}
			})
		}
		if control != nil {
			control()
		}
		if spec.Error != nil {
			ui.Show(func() bool { return spec.Error() != "" }, func() {
				ui.Text(spec.Error).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(s.Palette.Danger))
			}, func() {
				if spec.Hint != "" {
					ui.Text(spec.Hint).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(inkFaint))
				}
			})
		} else if spec.Hint != "" {
			ui.Text(spec.Hint).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(inkFaint))
		}
	})
	return col
}
