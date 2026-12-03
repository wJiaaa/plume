// status.go 提供统一状态圆点与内联语义提示横幅（遵循 Satin 原则：颜色仅表达明确状态）。
package feedback

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// StatusDot 渲染实心或空心圆形状态指示点（用于连接态、运行态、未读角标等）。
func StatusDot(c *ui.Context, size float32, col ui.Color, hollow bool) ui.Element {
	if size <= 0 {
		size = 7
	}
	r := size / 2
	el := ui.Box(c).Size(size, size).Radius(r).Shrink(0)
	if hollow {
		el.Border(1.2, col)
	} else {
		el.Background(col)
	}
	return el
}

// BannerTone 定义内联提示横幅的语义级别。
type BannerTone uint8

const (
	BannerInfo BannerTone = iota
	BannerSuccess
	BannerWarning
	BannerDanger
)

// BannerSpec 描述页面或卡片内联横幅（用于需用户修复的常驻错误或重要提示）。
type BannerSpec struct {
	Key     string
	Tone    BannerTone
	Icon    *ui.SVG
	Title   string
	Detail  string
	Actions func()
}

// Banner 渲染带语义浅底与细描边的内联提示横幅。
func Banner(c *ui.Context, p theme.Palette, spec BannerSpec) ui.Element {
	var accent ui.Color
	switch spec.Tone {
	case BannerSuccess:
		accent = p.Ok
	case BannerWarning:
		accent = p.Warning
	case BannerDanger:
		accent = p.Danger
	default:
		accent = p.Accent
	}
	bg := accent.Alpha(theme.Lerp(0.08, 0.14, p.DarkMix))
	border := accent.Alpha(theme.Lerp(0.24, 0.34, p.DarkMix))

	box := ui.Row(c.Key(spec.Key)).FillWidth().Padding(theme.Space8, theme.Space12).Gap(theme.Space8).
		Radius(p.RBtn).Background(bg).Border(1, border).AlignItems(ui.Center)
	box.Children(func() {
		if spec.Icon != nil {
			ui.Icon(c, spec.Icon).Size(15, 15).TextColor(accent).Shrink(0)
		}
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			if spec.Title != "" {
				ui.Text(c, spec.Title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			}
			if spec.Detail != "" {
				ui.Text(c, spec.Detail).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkMuted)
			}
		})
		if spec.Actions != nil {
			spec.Actions()
		}
	})
	return box
}
