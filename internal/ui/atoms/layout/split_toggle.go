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
func SplitPaneToggle[V ui.BoolValue, L ui.StringValue](key string, label, tip L, open V, rightSide, reduced bool, onClick func()) ui.Element {
	if sTip, ok := any(tip).(string); ok && sTip == "" {
		tip = label
	}
	palReader := theme.Reader()
	themeReduced := theme.ReducedOf(palReader)
	reducedFn := func() bool { return reduced || themeReduced() }
	isOpen, staticOpen, isStatic := boolValueReader(open)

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
		}, reducedFn)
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
	}, reducedFn)

	attrs := []s.Attr{
		s.Width(theme.HeightMD), s.Height(theme.HeightMD),
		s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer),
		s.Background(s.Transparent),
		theme.StyleOf(palReader, func(cur theme.Palette) s.Attr {
			parts := make([]s.Attr, 0, 4)
			parts = append(parts, s.Radius(cur.RBtn), s.Hover(s.Background(cur.CardHover)))
			if reduced || cur.Reduced {
				parts = append(parts,
					s.Pressed(s.Background(cur.Elevated)),
					theme.HoverAttr(cur.Animating),
				)
			} else {
				parts = append(parts,
					s.Pressed(s.Background(cur.Elevated), s.Scale(theme.PressScaleDown)),
					theme.HoverWithAttr(motion.ButtonTransitionSpec(), cur.Animating),
				)
			}
			return s.Of(parts...)
		}),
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
	theme.RepaintOn(toggle, palReader)

	toggle.Draw(func(painter *ui.Painter, rect ui.Rect) {
		cur := palReader.Peek()
		iconColor := cur.Icon
		if pressed.Peek() || hovered.Peek() {
			iconColor = cur.Ink
		}
		fa := staticFillAlpha
		if fillAlpha != nil {
			fa = fillAlpha.Peek()
		}
		shift := dividerShift.Peek()

		iconWidth, iconHeight := float32(15), float32(12.5)
		iconX := rect.X + (rect.W-iconWidth)/2
		iconY := rect.Y + (rect.H-iconHeight)/2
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
