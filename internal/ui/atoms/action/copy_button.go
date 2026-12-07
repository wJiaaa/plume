// copy_button.go 提供带 1.5s 对勾反馈与自动定时重绘的复制图标按钮。
package action

import (
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// CopyFeedbackDuration 是复制成功后保持对勾状态的标准时长（对齐 Arc CopyButton 1800ms）。
const CopyFeedbackDuration = 1800 * time.Millisecond

// CopySpec 描述复制按钮的尺寸、文本来源与外部状态同步参数。
type CopySpec struct {
	Key      string
	Label    string
	Tooltip  string
	Text     string
	Until    *time.Time // 可选外部截止时间（供父行保持悬停显示）；为 nil 时由 ui.Local 托管
	Size     float32
	IconSize float32
	Radius   float32
	IdleBg   ui.Color
	HoverBg  ui.Color
	IdleFg   ui.Color
	HoverFg  ui.Color
	OnWrite  func(text string) // 可选自定义写入钩子（测试注入用，默认写系统剪贴板）
}

// CopyButton 渲染带 1.5s 已复制对勾反馈的复制图标按钮，返回按钮元素与当前是否处于已复制反馈态。
func CopyButton(c *ui.Context, p theme.Palette, spec CopySpec) (ui.Element, bool) {
	size := spec.Size
	if size <= 0 {
		size = theme.HeightSM
	}
	iconSize := spec.IconSize
	if iconSize <= 0 {
		if size >= theme.HeightCompact {
			iconSize = 12.5
		} else if size >= theme.HeightSM {
			iconSize = 13.5
		} else {
			iconSize = 12
		}
	}
	radius := spec.Radius
	if radius <= 0 {
		if size >= theme.HeightCompact {
			radius = p.RBtn
		} else {
			radius = p.RSM
		}
	}
	label := spec.Label
	if label == "" {
		label = "Copy"
	}
	tip := spec.Tooltip
	if tip == "" {
		tip = label
	}

	btn := p.Hover(ui.ButtonBase(c.Key(spec.Key)).Size(size, size).Radius(radius).Center().
		Cursor(ui.CursorPointer).Label(label).Tooltip(tip))

	untilPtr := spec.Until
	if untilPtr == nil {
		untilPtr = ui.Local(btn, "copy-until", func() time.Time { return time.Time{} })
	}
	if btn.Clicked() {
		if spec.OnWrite != nil {
			spec.OnWrite(spec.Text)
		} else {
			c.WriteClipboard(spec.Text)
		}
		*untilPtr = c.Now().Add(CopyFeedbackDuration)
	}

	copied := c.Now().Before(*untilPtr)
	if copied {
		c.After(untilPtr.Sub(c.Now()))
	}

	bg := spec.IdleBg
	if bg == (ui.Color{}) {
		bg = ui.Transparent
	}
	hoverBg := spec.HoverBg
	if hoverBg == (ui.Color{}) {
		hoverBg = p.CardHover
	}
	fg := spec.IdleFg
	if fg == (ui.Color{}) {
		fg = p.Icon
	}
	hoverFg := spec.HoverFg
	if hoverFg == (ui.Color{}) {
		hoverFg = p.Ink
	}

	if btn.Pressed() {
		bg = p.Elevated
		fg = hoverFg
	} else if btn.Hovered() {
		bg = hoverBg
		fg = hoverFg
	}
	ic := icons.Copy
	if copied {
		ic = icons.Check
		fg = p.Ok
	}

	btn.Background(bg)
	theme.ApplyPressMotion(btn, btn.Pressed(), p.Reduced)
	btn.Children(func() {
		// 未复制态启用 Lucide Animated 双页错开微动效；点击切对勾时从 0.68 轻盈弹性弹出至 1.0，零模糊零抖动。
		if !copied {
			AnimatedIcon(c, spec.Key+"-copy-anim", icons.Copy, iconSize, fg, btn.Hovered(), p.Reduced)
			return
		}
		glyph := ui.Box(c.Key(spec.Key+"-check")).Size(iconSize, iconSize).Center()
		if !p.Reduced {
			seen := ui.Local(glyph, "popped", func() bool { return false })
			if !*seen {
				*seen = true
				glyph.Scale(0.68, 0.68)
				c.AnimationFrame()
			} else {
				glyph.AnimatePose(ui.Pose{Scale: 1}, ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond, Bounce: 0.25}})
			}
		}
		glyph.Children(func() {
			ui.Icon(c, ic).Size(iconSize, iconSize).TextColor(fg)
		})
	})
	return btn, copied
}
