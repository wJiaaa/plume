// focus_ring.go 提供全站统一的键盘聚焦环原子，遵循 FocusVisible 可见策略与主题强调色语义。
package primitive

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// FocusRingSpec 描述控件键盘聚焦环的颜色、外扩偏移与可见性。
type FocusRingSpec struct {
	Disabled bool           // true 时隐藏原生聚焦环（用于自定义外框高亮或焦点锚点）
	Offset   float32        // 聚焦环外扩像素（默认 1.5）
	Color    func() s.Color // 可选聚焦环颜色（nil 使用当前主题 Accent 半透明强调色）
}

// ApplyFocusRing 将统一的键盘聚焦环契约挂接到交互元素 el 上，并在主题/强调色热切换时同步更新环色。
func ApplyFocusRing(el ui.Element, spec FocusRingSpec) ui.Element {
	if spec.Disabled {
		return el.FocusRing(false)
	}
	offset := spec.Offset
	if offset <= 0 {
		offset = 1.5
	}
	r := theme.Reader()
	ringColor := func(p theme.Palette) s.Color {
		if spec.Color != nil {
			return ui.Untrack(spec.Color)
		}
		return p.Accent.Alpha(theme.Lerp(0.45, 0.58, p.DarkMix))
	}
	el.FocusRing(true).FocusRingOffset(offset).FocusRingColor(ringColor(r.Peek()))
	if _, scoped := theme.Scoped(); !scoped {
		first := true
		theme.WatchOn(r, func(next, _ theme.Palette) {
			if first {
				first = false
				return
			}
			if el.Valid() {
				el.FocusRingColor(ringColor(next))
			}
		})
	}
	return el
}

// FocusVisibleAttr 返回基于 s.FocusVisible 的响应式聚焦外描边样式属性，供输入框等自定义聚焦轮廓控件复用。
func FocusVisibleAttr(r ui.Reader[theme.Palette]) s.Attr {
	if r == nil {
		r = theme.Reader()
	}
	return theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		ring := cur.Accent.Alpha(theme.Lerp(0.42, 0.54, cur.DarkMix))
		return s.FocusVisible(
			s.BorderColor(cur.Accent),
			s.Shadow(s.BoxShadow{Spread: 2, Color: ring}),
		)
	})
}
