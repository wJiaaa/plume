// field.go 提供表单字段容器（标签 + 必填星标 + 控件槽 + 帮助说明 + 内联校验错误）。
// 遵循 Satin 表单规范：校验错误始终内联显示在字段下方，绝不用弹窗打断输入。
package form

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// FieldSpec 描述单个表单字段的元信息。
type FieldSpec struct {
	Key      string
	Label    string
	Required bool
	Hint     string
	Error    string
	Gap      float32
}

// Field 渲染标准表单字段包装容器，将控件与标签、说明和内联错误统一对齐。
func Field(c *ui.Context, p theme.Palette, spec FieldSpec, control func()) ui.Element {
	gap := spec.Gap
	if gap <= 0 {
		gap = theme.Space4
	}
	col := ui.Column(c.Key(spec.Key)).FillWidth().Gap(gap)
	col.Children(func() {
		if spec.Label != "" {
			ui.Row(c).FillWidth().Gap(theme.Space4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, spec.Label).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(p.InkMuted)
				if spec.Required {
					ui.Text(c, "*").FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(p.Danger)
				}
			})
		}
		if control != nil {
			control()
		}
		if spec.Error != "" {
			ui.Text(c, spec.Error).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.Danger)
		} else if spec.Hint != "" {
			ui.Text(c, spec.Hint).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkFaint)
		}
	})
	return col
}
