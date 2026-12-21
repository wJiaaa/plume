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

// Field 渲染标准表单字段包装容器，将控件与标签、说明和内联错误统一对齐，
// 并绑定 MyGo 原生无障碍关系（LabelledBy / DescribedBy / ErrorMessage / Invalid）。
func Field(spec FieldSpec, control func()) ui.Element {
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	gap := spec.Gap
	if gap <= 0 {
		gap = theme.Space4
	}
	var (
		labelEl ui.Element
		hintEl  ui.Element
		errEl   ui.Element
		errMemo *ui.Memo[string]
		hasErr  func() bool
		noErr   func() bool
	)
	if spec.Error != nil {
		errMemo = ui.NewMemo(spec.Error)
		hasErr = func() bool { return errMemo.Get() != "" }
		noErr = func() bool { return errMemo.Get() == "" }
	}
	col := ui.Column().Key(spec.Key).Style(s.Width(s.Fill), s.Gap(gap))
	col.Children(func() {
		if spec.Label != "" {
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space4), s.Align(s.Center)).Children(func() {
				labelEl = ui.Text(spec.Label).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.TextMuted))
				if spec.Required {
					ui.Text("*").Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Danger))
				}
			})
		}
		if control != nil {
			control()
		}
		// 因为 MyGo 的 ErrorMessage/DescribedBy 绑定在稳定节点上且自动忽略 Hidden 节点，
		// 所以用 Hidden 切换错误与提示文本，既保持「Error 覆盖 Hint」视觉与零占位，又维持稳定的无障碍关联。
		if errMemo != nil {
			errEl = ui.Text(errMemo).
				Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(s.Palette.Danger)).
				Hidden(noErr)
			if spec.Hint != "" {
				hintEl = ui.Text(spec.Hint).
					Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(inkFaint)).
					Hidden(hasErr)
			}
		} else if spec.Hint != "" {
			hintEl = ui.Text(spec.Hint).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(inkFaint))
		}
	})
	if labelEl.Valid() {
		col.LabelledBy(labelEl)
	}
	if hintEl.Valid() {
		col.DescribedBy(hintEl)
	}
	if errEl.Valid() {
		col.Invalid(hasErr).ErrorMessage(errEl)
	}
	return col
}
