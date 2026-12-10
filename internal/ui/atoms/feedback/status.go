// status.go 提供统一状态圆点与内联语义提示横幅（遵循 Satin 原则：颜色仅表达明确状态）。
package feedback

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// StatusDot 渲染实心或空心圆形状态指示点（用于连接态、运行态、未读角标等）。
func StatusDot(size float32, col s.Color, hollow bool) ui.Element {
	if size <= 0 {
		size = 7
	}
	r := size / 2
	attrs := []s.Attr{s.Width(size), s.Height(size), s.Radius(r), s.NoShrink(true)}
	if hollow {
		attrs = append(attrs, s.BorderWidth(1.2), s.BorderColor(col))
	} else {
		attrs = append(attrs, s.Background(col))
	}
	return ui.Box().Style(attrs...)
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
	Title   func() string // 可选标题文案读取器（nil 或返回空串时不占布局行）
	Detail  func() string // 可选正文文案读取器（nil 或返回空串时不占布局行）
	Actions func()
}

func bannerAccent(p theme.Palette, tone BannerTone) s.Color {
	switch tone {
	case BannerSuccess:
		return p.Ok
	case BannerWarning:
		return p.Warning
	case BannerDanger:
		return p.Danger
	default:
		return p.Accent
	}
}

// Banner 渲染带语义浅底与细描边的内联提示横幅。
func Banner(spec BannerSpec) ui.Element {
	r := theme.Reader()
	box := ui.Row().Key(spec.Key).Style(
		s.Width(s.Fill),
		s.Padding(theme.Space8, theme.Space12),
		s.Gap(theme.Space8),
		s.BorderWidth(1),
		s.Align(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			accent := bannerAccent(cur, spec.Tone)
			bg := accent.Alpha(theme.Lerp(0.08, 0.14, cur.DarkMix))
			border := accent.Alpha(theme.Lerp(0.24, 0.34, cur.DarkMix))
			return s.Of(s.Radius(cur.RBtn), s.Background(bg), s.BorderColor(border))
		}),
	)
	box.Children(func() {
		if spec.Icon != nil {
			ui.Icon(spec.Icon).Style(
				s.Width(15), s.Height(15),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return bannerAccent(cur, spec.Tone) })),
				s.NoShrink(true),
			)
		}
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
			if spec.Title != nil {
				ui.Show(func() bool { return spec.Title() != "" }, func() {
					ui.Text(spec.Title).Style(
						s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
						s.TextColor(s.Palette.Text),
					)
				})
			}
			if spec.Detail != nil {
				ui.Show(func() bool { return spec.Detail() != "" }, func() {
					ui.Text(spec.Detail).Style(
						s.FontSize(theme.FontCaption), s.LineHeight(1.4),
						s.TextColor(s.Palette.TextMuted),
					)
				})
			}
		})
		if spec.Actions != nil {
			spec.Actions()
		}
	})
	return box
}
