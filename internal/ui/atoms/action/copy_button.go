// copy_button.go 提供带 1.5s 对勾反馈与自动定时重绘的复制图标按钮。
package action

import (
	"math"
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

// CopyPillSpec 描述带文字标签的固定宽度复制按钮参数，用于代码块与工具卡片顶栏。
type CopyPillSpec struct {
	Key        string
	Label      string
	Tooltip    string
	CopyText   string
	CopiedText string
	Text       string
	Until      *time.Time
	Height     float32
	FontSize   float32
	IconSize   float32
	Radius     float32
	Ink        ui.Color
	OnWrite    func(text string)
}

// CopyPillButton 渲染锁定固定宽度、零横向跳动与零白色遮罩的图标+文字复制按钮（支持 Lucide Animated 与对勾弹性弹出）。
func CopyPillButton(c *ui.Context, p theme.Palette, spec CopyPillSpec) (ui.Element, bool) {
	copyText := spec.CopyText
	if copyText == "" {
		copyText = "Copy"
	}
	copiedText := spec.CopiedText
	if copiedText == "" {
		copiedText = "Copied"
	}
	label := spec.Label
	if label == "" {
		label = copyText
	}
	tip := spec.Tooltip
	if tip == "" {
		tip = label
	}
	height := spec.Height
	if height <= 0 {
		height = 26
	}
	fontSize := spec.FontSize
	if fontSize <= 0 {
		fontSize = 12
	}
	iconSize := spec.IconSize
	if iconSize <= 0 {
		iconSize = 13.5
	}
	radius := spec.Radius
	if radius <= 0 {
		radius = p.RSM
	}
	ink := spec.Ink
	if ink.A == 0 {
		ink = p.Ink
	}

	wCopy, _ := c.MeasureText(0, ui.Span{Text: copyText, Size: fontSize})
	wCopied, _ := c.MeasureText(0, ui.Span{Text: copiedText, Size: fontSize})
	padX := float32(8)
	gap := float32(5)
	if height <= 22 {
		padX = 6
		gap = 4
	}
	stableW := float32(math.Ceil(float64(max(wCopy, wCopied)))) + iconSize + gap + padX*2 + 6

	btn := p.Hover(ui.ButtonBase(c.Key(spec.Key)).Height(height).Width(stableW).Padding(0, padX).Radius(radius).
		Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(label).Tooltip(tip).Shrink(0))

	untilPtr := spec.Until
	if untilPtr == nil {
		untilPtr = ui.Local(btn, "copy-pill-until", func() time.Time { return time.Time{} })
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

	fg := ink.Alpha(0.74)
	bg := ui.Transparent
	if btn.Pressed() {
		bg = ink.Alpha(0.12)
		fg = ink
	} else if btn.Hovered() {
		bg = ink.Alpha(0.07)
		fg = ink
	}
	btn.Background(bg)
	theme.ApplyPressMotion(btn, btn.Pressed(), p.Reduced)

	stateTag, shownText := "copy", copyText
	if copied {
		stateTag, shownText = "copied", copiedText
		fg = p.Ok
	}
	btn.Children(func() {
		ui.Row(c).Gap(gap).AlignItems(ui.Center).Children(func() {
			if !copied {
				AnimatedIcon(c, spec.Key+"-ico-copy", icons.Copy, iconSize, fg, btn.Hovered(), p.Reduced)
			} else {
				slot := ui.Box(c.Key(spec.Key+"-ico-copied")).Size(iconSize, iconSize).Center().Shrink(0)
				if !p.Reduced {
					popped := ui.Local(slot, "pop", func() bool { return false })
					if !*popped {
						*popped = true
						slot.Scale(0.68, 0.68)
						c.AnimationFrame()
					} else {
						slot.AnimatePose(ui.Pose{Scale: 1}, ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond, Bounce: 0.22}})
					}
				}
				slot.Children(func() {
					ui.Icon(c, icons.Check).Size(iconSize, iconSize).TextColor(fg)
				})
			}
			ui.Text(c.Key(spec.Key+"-txt-"+stateTag), shownText).FontSize(fontSize).TextColor(fg).SingleLine().Unselectable()
		})
	})
	return btn, copied
}
