// section.go 提供带分组标题与行分隔线的设置分组块（SectionBlock）与设置行（SettingRow）分子组件。
package table

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// SectionBlock 渲染带分组标题的设置/详情列表容器，内部子行自动带 1px 细腻分隔线。
func SectionBlock(c *ui.Context, p theme.Palette, title string, rows func()) {
	SectionBlockWithAction(c, p, title, nil, rows)
}

// SectionBlockWithAction 渲染带分组标题与可选右侧头部操作（如独立「恢复默认」）的设置分组容器。
func SectionBlockWithAction(c *ui.Context, p theme.Palette, title string, headerAction func(), rows func()) {
	ui.Column(c).FillWidth().Gap(theme.Space8).Children(func() {
		if title != "" || headerAction != nil {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(0, theme.Space2).Gap(theme.Space8).Children(func() {
				if title != "" {
					ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.InkMuted).Grow(1).MinWidth(0)
				} else {
					ui.Spacer(c)
				}
				if headerAction != nil {
					ui.Box(c).Shrink(0).Children(headerAction)
				}
			})
		}
		ui.Column(c).FillWidth().Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).
			Dividers(1, p.LineSoft).Gap(1).Clip().Children(rows)
	})
}

// SettingRow 渲染设置分组中的标准项：左侧标题+可选可复制说明，右侧紧凑控件槽。
// 容器过窄时保留左侧最低可读宽度，右侧控件自动换至下一行，避免正文被压成竖条或顶出卡片。
func SettingRow(c *ui.Context, p theme.Palette, title, detail string, control func()) {
	ui.Row(c).FillWidth().Wrap().Padding(14, theme.Space16).
		GapX(theme.Space16).GapY(theme.Space10).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Basis(180).MinWidth(0).MaxWidthPercent(100).Gap(3).Children(func() {
			ui.Text(c, title).FontSize(theme.FontBody).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			if detail != "" {
				ui.Text(c, detail).FontSize(theme.FontCaption).TextColor(p.InkFaint).Selectable()
			}
		})
		if control != nil {
			ui.Box(c).Shrink(0).MaxWidthPercent(100).Children(control)
		}
	})
}
