// card.go 提供输入框卡片的表面样式：圆角、底色、描边和两层阴影随聚焦、悬停变化，主对话和共用输入框同源。
package composer

import (
	s "github.com/egoist/mygo/style"

	"plume/internal/ui/tokens/theme"
)

// CardSurface 返回输入框卡片在给定聚焦、悬停态下的外观。
// 聚焦时描边和阴影最重，悬停次之；暗色下阴影按 DarkMix 连续加深，明暗切换时不跳变。
func CardSurface(cur theme.Palette, focused, hovered bool) s.Attr {
	d := cur.DarkMix
	borderCol := cur.Ink.Alpha(theme.Lerp(0.13, 0.16, d))
	contactA := theme.Lerp(0.08, 0.34, d)
	ambientA := theme.Lerp(0.11, 0.48, d)
	ambientBlur := float32(28)
	ambientY := float32(10)
	if focused {
		borderCol = cur.Ink.Alpha(theme.Lerp(0.26, 0.36, d))
		contactA = theme.Lerp(0.11, 0.42, d)
		ambientA = theme.Lerp(0.15, 0.56, d)
		ambientBlur = 32
		ambientY = 12
	} else if hovered {
		borderCol = cur.Ink.Alpha(theme.Lerp(0.18, 0.24, d))
		contactA = theme.Lerp(0.095, 0.38, d)
		ambientA = theme.Lerp(0.13, 0.52, d)
	}
	return s.Of(
		s.Radius(cur.RDialog),
		s.Background(cur.Float),
		s.BorderColor(borderCol),
		s.Shadow(
			s.BoxShadow{Y: 2, Blur: 8, Spread: -2, Color: s.RGBA(0, 0, 0, contactA)},
			s.BoxShadow{Y: ambientY, Blur: ambientBlur, Spread: -6, Color: s.RGBA(0, 0, 0, ambientA)},
		),
	)
}

// CardDisabledSurface 返回输入框整体不可用时的静态外观：无阴影、浅描边。
func CardDisabledSurface(cur theme.Palette) s.Attr {
	return s.Of(s.Radius(cur.RDialog), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
}
