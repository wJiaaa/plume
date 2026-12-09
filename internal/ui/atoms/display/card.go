// card.go 提供实面卡片（Card）基础原子容器。
// 遵循 Satin 表面原则：卡片采用清晰实面底 + 1px 细腻描边，不加浮层阴影、悬停不上浮、不卡片套卡片。
package display

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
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
func Card(spec CardSpec, body func()) ui.Element {
	r := theme.Reader()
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

	col := ui.Column()
	if spec.Key != "" {
		col.Key(spec.Key)
	}
	col.Style(
		s.Width(s.Fill),
		s.Padding(padY, padX),
		s.Gap(gap),
		s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			radius := spec.Radius
			if radius <= 0 {
				radius = cur.RCard
			}
			bg, border := cur.Card, cur.LineSoft
			switch spec.Variant {
			case CardElevated:
				bg, border = cur.Shell, cur.Line
			case CardSubtle:
				bg, border = cur.Sidebar, cur.LineSoft
			}
			return s.Of(s.Radius(radius), s.Background(bg), s.BorderColor(border))
		}),
	)
	if spec.Dividers {
		col.Dividers(s.Rule{Width: 1, Color: s.Palette.Border})
	}
	if body != nil {
		col.Children(body)
	}
	return col
}
