// split_toggle.go 提供侧栏与右侧面板顶栏共用的 28×28 自绘分栏开关图标按钮。
package layout

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/tokens/theme"
)

// SplitPaneToggle 绘制 28×28 分栏开关图标按钮：
// rightSide=false 时填充左侧格（侧边栏），rightSide=true 时填充右侧格（右侧面板）。
func SplitPaneToggle[V ui.BoolValue, L ui.StringValue](p theme.Palette, key string, label, tip L, open V, rightSide, reduced bool, onClick func()) ui.Element {
	if sTip, ok := any(tip).(string); ok && sTip == "" {
		tip = label
	}
	isOpen, staticOpen, isStatic := boolValueReader(open)
	effReduced := reduced || p.Reduced

	hovered := ui.NewSignal(false)
	pressed := ui.NewSignal(false)

	var fillAlpha *ui.Animated
	staticFillAlpha := float32(0)
	if isStatic {
		if staticOpen {
			staticFillAlpha = 0.55
		}
	} else {
		fillAlpha = theme.AnimateToOrJump(func() float32 {
			if isOpen() {
				return 0.55
			}
			return 0
		}, ui.Animation{
			Duration: motion.DurationSmall,
			Ease:     motion.EaseInOut,
		}, func() bool { return effReduced })
	}

	dividerShift := theme.AnimateToOrJump(func() float32 {
		if !hovered.Get() {
			return 0
		}
		shift := float32(0.65)
		if isOpen() {
			shift = -0.65
		}
		if rightSide {
			shift = -shift
		}
		return shift
	}, ui.Animation{
		Duration: motion.DurationSmall,
		Ease:     motion.EaseOut,
	}, func() bool { return effReduced })

	attrs := []s.Attr{
		s.Width(theme.HeightMD), s.Height(theme.HeightMD),
		s.Radius(p.RBtn),
		s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Background(s.Transparent),
		s.Hover(s.Background(p.CardHover)),
	}
	if effReduced {
		attrs = append(attrs,
			s.Pressed(s.Background(p.Elevated)),
			theme.HoverAttr(p.Animating),
		)
	} else {
		attrs = append(attrs,
			s.Pressed(s.Background(p.Elevated), s.Scale(theme.PressScaleDown)),
			theme.HoverWithAttr(motion.ButtonTransitionSpec(), p.Animating),
		)
	}

	toggle := ui.ButtonBase().Key(key).Style(attrs...).Label(label).Expanded(open)
	theme.AttachTooltipWithHover(toggle, tip, theme.TooltipBottom, hovered.Set)
	toggle.OnPress(pressed.Set)

	ui.Effect(func() {
		_ = hovered.Get()
		_ = pressed.Get()
		_ = dividerShift.Get()
		if fillAlpha != nil {
			_ = fillAlpha.Get()
		}
		toggle.Repaint()
	})

	toggle.Draw(func(painter *ui.Painter, r ui.Rect) {
		iconColor := p.Icon
		if pressed.Peek() || hovered.Peek() {
			iconColor = p.Ink
		}
		fa := staticFillAlpha
		if fillAlpha != nil {
			fa = fillAlpha.Peek()
		}
		shift := dividerShift.Peek()

		iconWidth, iconHeight := float32(15), float32(12.5)
		iconX := r.X + (r.W-iconWidth)/2
		iconY := r.Y + (r.H-iconHeight)/2
		if rightSide {
			splitX := iconX + iconWidth - 5.4 + shift
			fillW := iconX + iconWidth - splitX - 0.8
			if fa > 0.01 && fillW > 0.5 {
				painter.Fill(ui.Rect{X: splitX + 0.4, Y: iconY + 0.8, W: fillW, H: iconHeight - 1.6}, iconColor.Alpha(fa), 1.5)
			}
			painter.Border(ui.Rect{X: iconX, Y: iconY, W: iconWidth, H: iconHeight}, iconColor, 1.4, 2.4)
			painter.Line(splitX, iconY+0.7, splitX, iconY+iconHeight-0.7, 1.3, iconColor)
			return
		}
		splitX := iconX + 5.4 + shift
		fillW := splitX - iconX - 1.0
		if fa > 0.01 && fillW > 0.5 {
			painter.Fill(ui.Rect{X: iconX + 0.8, Y: iconY + 0.8, W: fillW, H: iconHeight - 1.6}, iconColor.Alpha(fa), 1.5)
		}
		painter.Border(ui.Rect{X: iconX, Y: iconY, W: iconWidth, H: iconHeight}, iconColor, 1.4, 2.4)
		painter.Line(splitX, iconY+0.7, splitX, iconY+iconHeight-0.7, 1.3, iconColor)
	})
	if onClick != nil {
		toggle.OnClick(onClick)
	}
	return toggle
}
