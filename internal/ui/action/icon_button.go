// icon_button.go 提供无边框纯图标按钮原语（遵循 Satin 简洁图标原则：默认无框、自带读屏标签与 Tooltip）。
package action

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/theme"
)

// IconTone 定义纯图标按钮的语义配色档位。
type IconTone uint8

const (
	IconToneGhost        IconTone = iota // 透明底，InkFaint → Ink，悬停 CardHover，按下 Elevated
	IconToneMuted                        // 透明底，InkMuted → Ink（活动栏、弹窗关闭、表格换行）
	IconToneActiveAccent                 // 激活时使用 AccentDim 底 + Accent 图标（置顶/开启态）
	IconToneDangerHover                  // 悬停使用 Danger 10% 底 + Danger 图标（删除、移除动作）
)

// IconSpec 描述纯图标按钮的尺寸、状态与交互回调。
type IconSpec struct {
	Key          string
	Icon         *ui.SVG
	Label        string
	Tooltip      string
	NoTooltip    bool
	TooltipBelow bool // 为真时提示气泡锚定在按钮下方，避免遮挡上方关联内容
	Size         float32
	IconSize     float32
	Radius       float32
	Tone         IconTone
	Active       bool
	Emphasis     bool // 满色前景（工具条中当前值得优先按下的动作，对齐 Electron IconButton emphasis）
	Badge        int  // 右上角等宽计数角标，<=0 时不渲染
	Disabled     bool
	Expanded     bool
	HasExpanded  bool
	Rotate90     bool
	ShrinkZero   bool
	Handle       *ui.Handle
	OnClick      func()
	OnRightClick func(ui.Element)
}

// IconButton 渲染统一悬停、按压、禁用与无障碍提示的纯图标按钮。
func IconButton(c *ui.Context, p theme.Palette, spec IconSpec) ui.Element {
	size := spec.Size
	if size <= 0 {
		size = theme.HeightSM
	}
	iconSize := spec.IconSize
	if iconSize <= 0 {
		switch {
		case size >= theme.HeightForm:
			iconSize = 17
		case size >= theme.HeightMD:
			iconSize = 15
		case size >= theme.HeightCompact:
			iconSize = 13.5
		case size >= theme.HeightXS:
			iconSize = 13
		default:
			iconSize = 11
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

	btn := ui.ButtonBase(c.Key(spec.Key)).Size(size, size).Radius(radius).Center().
		Label(spec.Label).Disabled(spec.Disabled)
	if spec.ShrinkZero {
		btn.Shrink(0)
	}
	if !spec.disabled() {
		btn.Cursor(ui.CursorPointer)
	}
	if !spec.NoTooltip {
		tip := spec.Tooltip
		if tip == "" {
			tip = spec.Label
		}
		if tip != "" {
			if spec.TooltipBelow {
				attachIconTooltipBelow(c, btn, tip)
			} else {
				btn.Tooltip(tip)
			}
		}
	}
	if spec.HasExpanded {
		btn.Expanded(spec.Expanded)
	}
	if spec.Handle != nil {
		btn.Bind(spec.Handle)
	}

	bg := ui.Transparent
	fg := p.InkFaint
	if spec.Tone == IconToneMuted {
		fg = p.InkMuted
	} else if spec.Emphasis {
		fg = p.Ink
	}
	switch {
	case spec.Disabled:
		fg = p.InkFaint.Alpha(0.45)
	case spec.Tone == IconToneActiveAccent && spec.Active:
		bg = p.AccentDim
		fg = p.Accent
	case spec.Tone == IconToneDangerHover && btn.Hovered():
		bg = p.Danger.Alpha(0.10)
		fg = p.Danger
	case btn.Pressed():
		bg = p.Elevated
		fg = p.Ink
	case spec.Active || btn.Hovered():
		bg = p.CardHover
		fg = p.Ink
	}

	p.Hover(btn.Background(bg)).TextColor(fg)
	btn.Children(func() {
		ic := ui.Icon(c, spec.Icon).Size(iconSize, iconSize).TextColor(fg)
		if spec.Rotate90 {
			ic.AnimatePose(ui.Pose{Rotate: 90}, ui.Animation{})
		}
		if spec.Badge > 0 {
			badgeCol := p.Ink
			if spec.Disabled {
				badgeCol = p.InkFaint.Alpha(0.6)
			}
			ui.Text(c, strconv.Itoa(spec.Badge)).Absolute().Top(-2).Right(-3).
				Font("monospace").FontSize(9).LineHeight(1).FontFeatures("tnum").
				TextColor(badgeCol).IgnoreInput(true).SingleLine()
		}
	})
	if !spec.Disabled && spec.OnRightClick != nil && btn.RightClicked() {
		spec.OnRightClick(btn)
	}
	if !spec.Disabled && spec.OnClick != nil {
		btn.OnClick(spec.OnClick)
	}
	return btn
}

func (s IconSpec) disabled() bool { return s.Disabled }

func attachIconTooltipBelow(c *ui.Context, btn ui.Element, text string) {
	btn.Description(text)
	t := c.Theme()
	fill, fg := t.Inverse, t.InverseText
	if fill == ui.Transparent {
		fill = t.Text
	}
	if fg == ui.Transparent {
		fg = t.Background
	}
	ui.TooltipBase(c, btn, func(tip ui.Element) {
		tip.MaxWidth(t.Space(80)).Padding(t.Space(1.25), t.Space(2)).Radius(t.Space(1.25)).
			Background(fill).TextColor(fg).FontSize(t.FontSize - 1)
		tip.Shadow(0, 2, 8, 0, ui.RGBA(0, 0, 0, 0.2))
		tip.Children(func() { ui.Text(c, text) })
		tip.AttachTo(btn, ui.AnchorBottom, ui.AnchorTop).Margin(t.Space(1.5), 0, 0, 0)
	})
}
