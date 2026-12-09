// section.go 提供带分组标题与行分隔线的设置分组块（SectionBlock）与设置行（SettingRow）分子组件。
package table

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

var (
	sectionOuterStyle       = s.Of(s.Width(s.Fill), s.Gap(theme.Space8))
	sectionHeadRowStyle     = s.Of(s.Width(s.Fill), s.Align(s.Center), s.Padding(0, theme.Space2), s.Gap(theme.Space8))
	sectionTitleBaseStyle   = s.Of(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.Grow(1), s.MinWidth(0))
	sectionActionWrapStyle  = s.NoShrink(true)
	sectionCardBaseStyle    = s.Of(s.Width(s.Fill), s.BorderWidth(1), s.Gap(1), s.Overflow(s.Clip))
	settingRowStyle         = s.Of(s.Width(s.Fill), s.Wrap(true), s.Padding(14, theme.Space16), s.GapX(theme.Space16), s.GapY(theme.Space10), s.Align(s.Center))
	settingMetaStyle        = s.Of(s.Grow(1), s.Basis(180), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(3))
	settingTitleBaseStyle   = s.Of(s.FontSize(theme.FontBody), s.FontWeight(theme.WeightMedium))
	settingDetailBaseStyle  = s.FontSize(theme.FontCaption)
	settingControlWrapStyle = s.Of(s.NoShrink(true), s.MaxWidth(s.Percent(100)))
)

// SectionBlock 渲染带分组标题的设置/详情列表容器，内部子行自动带 1px 细腻分隔线。
func SectionBlock(title string, rows func()) {
	SectionBlockWithAction(title, nil, rows)
}

// SectionBlockWithAction 渲染带分组标题与可选右侧头部操作（如独立「恢复默认」）的设置分组容器。
func SectionBlockWithAction(title string, headerAction func(), rows func()) {
	r := theme.Reader()
	ui.Column().Style(sectionOuterStyle).Children(func() {
		if title != "" || headerAction != nil {
			ui.Row().Style(sectionHeadRowStyle).Children(func() {
				if title != "" {
					ui.Text(title).Style(sectionTitleBaseStyle, s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })))
				} else {
					ui.Spacer()
				}
				if headerAction != nil {
					ui.Box().Style(sectionActionWrapStyle).Children(headerAction)
				}
			})
		}
		ui.Column().Style(
			sectionCardBaseStyle,
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
			}),
		).Dividers(s.Rule{Width: 1, Color: s.Palette.Border}).Children(rows)
	})
}

// SettingRow 渲染设置分组中的标准项：左侧标题+可选可复制说明，右侧紧凑控件槽。
// 容器过窄时保留左侧最低可读宽度，右侧控件自动换至下一行，避免正文被压成竖条或顶出卡片。
func SettingRow(title, detail string, control func()) {
	r := theme.Reader()
	ui.Row().Style(settingRowStyle).Children(func() {
		ui.Column().Style(settingMetaStyle).Children(func() {
			ui.Text(title).Style(settingTitleBaseStyle, s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })))
			if detail != "" {
				ui.Text(detail).Style(settingDetailBaseStyle, s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint }))).Selectable()
			}
		})
		if control != nil {
			ui.Box().Style(settingControlWrapStyle).Children(control)
		}
	})
}
