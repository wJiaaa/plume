// card.go 提供实面卡片（Card）、设置分组块（SectionBlock）与设置行（SettingRow）容器。
// 遵循 Satin 表面原则：卡片采用清晰实面底 + 1px 细腻描边，不加浮层阴影、悬停不上浮、不卡片套卡片。
package data

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/theme"
)

// CardVariant 定义卡片的底色表面层次。
type CardVariant uint8

const (
	CardSurface  CardVariant = iota // Card 实面底 + LineSoft 细边（常规内容卡）
	CardElevated                    // Shell 实面底 + Line 描边（插件面板、主内容卡片）
	CardSubtle                      // Sidebar 柔和次级底 + LineSoft 细边
)

// CardSpec 描述标准卡片容器的布局与外观。
type CardSpec struct {
	Key      string
	Variant  CardVariant
	PadY     float32
	PadX     float32
	Gap      float32
	Radius   float32
	Dividers bool // 为 true 时在子元素间自动绘制 1px LineSoft 分隔线
}

// Card 渲染带清晰实面与 1px 细腻描边的卡片容器。
func Card(c *ui.Context, p theme.Palette, spec CardSpec, body func()) ui.Element {
	padY := spec.PadY
	if padY <= 0 {
		padY = theme.Space12
	}
	padX := spec.PadX
	if padX <= 0 {
		padX = theme.Space12
	}
	gap := spec.Gap
	if gap <= 0 {
		gap = theme.Space8
	}
	radius := spec.Radius
	if radius <= 0 {
		radius = p.RCard
	}
	bg := p.Card
	border := p.LineSoft
	switch spec.Variant {
	case CardElevated:
		bg = p.Shell
		border = p.Line
	case CardSubtle:
		bg = p.Sidebar
		border = p.LineSoft
	}

	var col ui.Element
	if spec.Key != "" {
		col = ui.Column(c.Key(spec.Key))
	} else {
		col = ui.Column(c)
	}
	col.FillWidth().Padding(padY, padX).Gap(gap).Radius(radius).Background(bg).Border(1, border)
	if spec.Dividers {
		col.Dividers(1, p.LineSoft)
	}
	if body != nil {
		col.Children(body)
	}
	return col
}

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
			Dividers(1, p.LineSoft).Gap(1).Children(rows)
	})
}

// SettingRow 渲染设置分组中的标准项：左侧标题+可选可复制说明，右侧紧凑控件槽。
func SettingRow(c *ui.Context, p theme.Palette, title, detail string, control func()) {
	ui.Row(c).FillWidth().Padding(14, theme.Space16).Gap(theme.Space16).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, title).FontSize(theme.FontBody).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			if detail != "" {
				ui.Text(c, detail).FontSize(theme.FontCaption).TextColor(p.InkFaint).Selectable()
			}
		})
		if control != nil {
			ui.Box(c).Shrink(0).Children(control)
		}
	})
}
