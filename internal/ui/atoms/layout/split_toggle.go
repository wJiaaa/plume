// split_toggle.go 提供侧栏与右侧面板顶栏共用的 28×28 自绘分栏开关图标按钮。
package layout

import (
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/tokens/theme"
)

// SplitPaneToggle 绘制 28×28 分栏开关图标按钮：
// rightSide=false 时填充左侧格（侧边栏），rightSide=true 时填充右侧格（右侧面板）。
func SplitPaneToggle(c *ui.Context, p theme.Palette, key, label, tip string, open, rightSide, reduced bool, onClick func()) ui.Element {
	if tip == "" {
		tip = label
	}
	toggle := ui.ButtonBase(c.Key(key)).Size(theme.HeightMD, theme.HeightMD).Radius(p.RBtn).Center().
		Cursor(ui.CursorPointer).Label(label).Expanded(open)
	theme.AttachTooltip(c, toggle, tip, theme.TooltipBottom)
	background := ui.Transparent
	foreground := p.Icon
	if toggle.Pressed() {
		background = p.Elevated
		foreground = p.Ink
	} else if toggle.Hovered() {
		background = p.CardHover
		foreground = p.Ink
	}
	p.Hover(toggle.Background(background)).TextColor(foreground)
	theme.ApplyPressMotion(toggle, toggle.Pressed(), reduced)
	fillTarget := float32(0)
	if open {
		fillTarget = 0.55
	}
	fillAlpha := theme.AnimateToOrJump(toggle, "fill", fillTarget, ui.Animation{
		Duration: motion.DurationSmall,
		Ease:     motion.EaseInOut,
	}, reduced)
	dividerTarget := float32(0)
	if toggle.Hovered() {
		if open {
			dividerTarget = -0.65
		} else {
			dividerTarget = 0.65
		}
		if rightSide {
			dividerTarget = -dividerTarget
		}
	}
	dividerShift := theme.AnimateToOrJump(toggle, "split-shift", dividerTarget, ui.Animation{
		Duration: motion.DurationSmall,
		Ease:     motion.EaseOut,
	}, reduced)
	iconColor := foreground
	toggle.Draw(func(painter *ui.Painter, r ui.Rect) {
		iconWidth, iconHeight := float32(15), float32(12.5)
		iconX := r.X + (r.W-iconWidth)/2
		iconY := r.Y + (r.H-iconHeight)/2
		if rightSide {
			splitX := iconX + iconWidth - 5.4 + dividerShift
			fillW := iconX + iconWidth - splitX - 0.8
			if fillAlpha > 0.01 && fillW > 0.5 {
				painter.Fill(ui.Rect{X: splitX + 0.4, Y: iconY + 0.8, W: fillW, H: iconHeight - 1.6}, iconColor.Alpha(fillAlpha), 1.5)
			}
			painter.Stroke(ui.Rect{X: iconX, Y: iconY, W: iconWidth, H: iconHeight}, iconColor, 2.4, 1.4)
			painter.Line(splitX, iconY+0.7, splitX, iconY+iconHeight-0.7, 1.3, iconColor)
			return
		}
		splitX := iconX + 5.4 + dividerShift
		fillW := splitX - iconX - 1.0
		if fillAlpha > 0.01 && fillW > 0.5 {
			painter.Fill(ui.Rect{X: iconX + 0.8, Y: iconY + 0.8, W: fillW, H: iconHeight - 1.6}, iconColor.Alpha(fillAlpha), 1.5)
		}
		painter.Stroke(ui.Rect{X: iconX, Y: iconY, W: iconWidth, H: iconHeight}, iconColor, 2.4, 1.4)
		painter.Line(splitX, iconY+0.7, splitX, iconY+iconHeight-0.7, 1.3, iconColor)
	})
	if onClick != nil {
		toggle.OnClick(onClick)
	}
	return toggle
}
