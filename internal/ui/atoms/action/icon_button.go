// icon_button.go 提供无边框纯图标按钮原语（遵循 Satin 简洁图标原则：默认无框、自带读屏标签与 Tooltip）。
package action

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// IconTone 定义纯图标按钮的语义配色档位。
type IconTone uint8

const (
	IconToneGhost        IconTone = iota // 透明底，Icon → Ink，悬停 CardHover，按下 Elevated
	IconToneMuted                        // 透明底，Icon → Ink（活动栏、弹窗关闭、表格换行）
	IconToneActiveAccent                 // 激活时使用 AccentDim 底 + Accent 图标（置顶/开启态）
	IconToneDangerHover                  // 悬停使用 Danger 10% 底 + Danger 图标（删除、移除动作）
	IconToneAccent                       // 透明底，Accent 图标，悬停/按下 AccentDim（换肤工坊圆形工具按钮）
	IconToneSubtle                       // 常态 CardHover 底 + Icon 图标，悬停/按下 Elevated + Ink（卡片内迷你圆按钮）
)

// IconSpec 描述纯图标按钮的尺寸、状态与交互回调。
type IconSpec struct {
	Key              string
	Icon             *ui.SVG
	Label            string
	Tooltip          string
	NoTooltip        bool
	TooltipBelow     bool                   // 为真时提示气泡锚定在按钮下方，避免遮挡上方关联内容（等价于 TooltipPlacement: theme.TooltipBottom）
	TooltipPlacement theme.TooltipPlacement // 指定提示气泡优先弹出方向（默认上方；左侧活动栏用 Right，顶栏用 Bottom）
	Size             float32
	IconSize         float32
	Radius           float32
	Tone             IconTone
	Active           bool
	AnimatedIcon     bool // 保留兼容字段：IconButton 现已全站默认启用 Lucide Animated 悬停微动效（自动尊重 p.Reduced）
	StaticIcon       bool // 仅当显式为真时退回单层静态绘制（例如不适合悬停位移的装饰型图标）
	Emphasis         bool // 满色前景（工具条中当前值得优先按下的动作，对齐 Electron IconButton emphasis）
	Badge            int  // 右上角等宽计数角标，<=0 时不渲染
	Disabled         bool
	Expanded         bool
	HasExpanded      bool
	Rotate90         bool
	ShrinkZero       bool
	Handle           *ui.Handle
	OnClick          func()
	OnRightClick     func(ui.Element)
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
			placement := spec.TooltipPlacement
			if placement == theme.TooltipTop && spec.TooltipBelow {
				placement = theme.TooltipBottom
			}
			theme.AttachTooltip(c, btn, tip, placement)
		}
	}
	if spec.HasExpanded {
		btn.Expanded(spec.Expanded)
	}
	if spec.Handle != nil {
		btn.Bind(spec.Handle)
	}

	bg := ui.Transparent
	fg := p.Icon
	switch {
	case spec.Tone == IconToneMuted:
		fg = p.Icon
	case spec.Tone == IconToneAccent:
		fg = p.Accent
	case spec.Tone == IconToneSubtle:
		bg = p.CardHover
		fg = p.Icon
	case spec.Emphasis:
		fg = p.Ink
	}
	switch {
	case spec.Disabled:
		if spec.Tone == IconToneAccent {
			fg = p.Accent.Alpha(theme.IconDisabledAlpha)
		} else {
			fg = p.Icon.Alpha(theme.IconDisabledAlpha)
			if spec.Tone == IconToneSubtle {
				bg = p.CardHover.Alpha(0.45)
			}
		}
	case spec.Tone == IconToneAccent && (spec.Active || btn.Pressed() || btn.Hovered()):
		bg = p.AccentDim
		fg = p.Accent
	case spec.Tone == IconToneSubtle && (spec.Active || btn.Pressed() || btn.Hovered()):
		bg = p.Elevated
		fg = p.Ink
	case spec.Tone == IconToneActiveAccent && spec.Active:
		bg = p.AccentDim
		fg = p.Accent
	case spec.Tone == IconToneDangerHover && (btn.Pressed() || btn.Hovered()):
		if btn.Pressed() {
			bg = p.Danger.Alpha(0.16)
		} else {
			bg = p.Danger.Alpha(0.10)
		}
		fg = p.Danger
	case btn.Pressed():
		bg = p.Elevated
		fg = p.Ink
	case spec.Active || btn.Hovered():
		bg = p.CardHover
		fg = p.Ink
	}

	hovered := !spec.Disabled && btn.Hovered()
	p.Hover(btn.Background(bg)).TextColor(fg)
	// 非弹出菜单锚点按钮按压时施加全局统一 scale(0.94) 弹性回弹；带 HasExpanded 的锚点按钮保持静止防止浮层抖动。
	if !spec.HasExpanded && !spec.Disabled {
		theme.ApplyPressMotion(btn, btn.Pressed(), p.Reduced)
	}
	btn.Children(func() {
		if !spec.StaticIcon && !spec.Rotate90 {
			animKey := spec.Key
			if animKey == "" {
				animKey = spec.Label
			}
			AnimatedIcon(c, animKey+"-anim", spec.Icon, iconSize, fg, hovered, p.Reduced)
		} else {
			ic := ui.Icon(c, spec.Icon).Size(iconSize, iconSize).TextColor(fg)
			if spec.Rotate90 {
				ic.Rotate(90)
			}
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
