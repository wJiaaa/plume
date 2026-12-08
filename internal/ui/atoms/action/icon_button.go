// icon_button.go 提供无边框纯图标按钮原语（遵循 Satin 简洁图标原则：默认无框、自带读屏标签与 Tooltip）。
package action

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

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
	Ref              *ui.Element // 可选元素引用捕获，取代 0.x 的 *ui.Handle
	OnClick          func()
	OnRightClick     func(ui.Element)
}

type iconButtonColors struct {
	bg, hoverBg, pressBg s.Color
	fg, hoverFg, pressFg s.Color
}

func resolveIconColors(p theme.Palette, spec IconSpec) iconButtonColors {
	if spec.Disabled {
		bg := s.Transparent
		fg := p.Icon.Alpha(theme.IconDisabledAlpha)
		switch spec.Tone {
		case IconToneAccent:
			fg = p.Accent.Alpha(theme.IconDisabledAlpha)
		case IconToneSubtle:
			bg = p.CardHover.Alpha(0.45)
		}
		return iconButtonColors{bg: bg, fg: fg}
	}

	baseBg := s.Transparent
	baseFg := p.Icon
	switch {
	case spec.Tone == IconToneMuted:
		baseFg = p.Icon
	case spec.Tone == IconToneAccent:
		baseFg = p.Accent
	case spec.Tone == IconToneSubtle:
		baseBg = p.CardHover
		baseFg = p.Icon
	case spec.Emphasis:
		baseFg = p.Ink
	}

	switch spec.Tone {
	case IconToneAccent:
		if spec.Active {
			baseBg = p.AccentDim
		}
		return iconButtonColors{
			bg:      baseBg,
			hoverBg: p.AccentDim,
			pressBg: p.AccentDim,
			fg:      p.Accent,
			hoverFg: p.Accent,
			pressFg: p.Accent,
		}
	case IconToneSubtle:
		if spec.Active {
			baseBg = p.Elevated
			baseFg = p.Ink
		}
		return iconButtonColors{
			bg:      baseBg,
			hoverBg: p.Elevated,
			pressBg: p.Elevated,
			fg:      baseFg,
			hoverFg: p.Ink,
			pressFg: p.Ink,
		}
	case IconToneActiveAccent:
		if spec.Active {
			return iconButtonColors{
				bg:      p.AccentDim,
				hoverBg: p.AccentDim,
				pressBg: p.AccentDim,
				fg:      p.Accent,
				hoverFg: p.Accent,
				pressFg: p.Accent,
			}
		}
		return iconButtonColors{
			bg:      baseBg,
			hoverBg: p.CardHover,
			pressBg: p.Elevated,
			fg:      baseFg,
			hoverFg: p.Ink,
			pressFg: p.Ink,
		}
	case IconToneDangerHover:
		if spec.Active {
			baseBg = p.CardHover
			baseFg = p.Ink
		}
		return iconButtonColors{
			bg:      baseBg,
			hoverBg: p.Danger.Alpha(0.10),
			pressBg: p.Danger.Alpha(0.16),
			fg:      baseFg,
			hoverFg: p.Danger,
			pressFg: p.Danger,
		}
	default:
		if spec.Active {
			baseBg = p.CardHover
			baseFg = p.Ink
		}
		return iconButtonColors{
			bg:      baseBg,
			hoverBg: p.CardHover,
			pressBg: p.Elevated,
			fg:      baseFg,
			hoverFg: p.Ink,
			pressFg: p.Ink,
		}
	}
}

// IconButton 渲染统一悬停、按压、禁用与无障碍提示的纯图标按钮。
func IconButton(p theme.Palette, spec IconSpec) ui.Element {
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

	col := resolveIconColors(p, spec)
	attrs := make([]s.Attr, 0, 14)
	attrs = append(attrs,
		s.Width(size), s.Height(size),
		s.Radius(radius),
		s.Align(s.Center), s.Justify(s.Center),
		s.Background(col.bg),
		s.TextColor(col.fg),
	)
	if spec.ShrinkZero {
		attrs = append(attrs, s.NoShrink(true))
	}
	if !spec.Disabled {
		attrs = append(attrs,
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(col.hoverBg), s.TextColor(col.hoverFg)),
		)
		// 非弹出菜单锚点按钮按压时施加全局统一 scale(0.94) 弹性回弹；带 HasExpanded 的锚点按钮保持静止防止浮层抖动。
		if !spec.HasExpanded && !p.Reduced {
			attrs = append(attrs,
				s.Pressed(s.Background(col.pressBg), s.TextColor(col.pressFg), s.Scale(theme.PressScaleDown)),
				theme.HoverWithAttr(motion.ButtonTransitionSpec(), p.Animating),
			)
		} else {
			attrs = append(attrs,
				s.Pressed(s.Background(col.pressBg), s.TextColor(col.pressFg)),
				theme.HoverAttr(p.Animating),
			)
		}
	} else {
		attrs = append(attrs, theme.HoverAttr(p.Animating))
	}

	btn := ui.ButtonBase().Key(spec.Key).Style(attrs...).Label(spec.Label).Disabled(spec.Disabled)
	if spec.Disabled {
		btn.DimDisabled(false)
	} else {
		btn.Group()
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
			theme.AttachTooltip(btn, tip, placement)
		}
	}
	if spec.HasExpanded {
		btn.Expanded(spec.Expanded)
	}
	if spec.Ref != nil {
		btn.Ref(spec.Ref)
	}

	btn.Children(func() {
		if !spec.StaticIcon && !spec.Rotate90 {
			animKey := spec.Key
			if animKey == "" {
				animKey = spec.Label
			}
			AnimatedIconGroup(animKey+"-anim", spec.Icon, iconSize, s.Color{}, p.Reduced || spec.Disabled)
		} else {
			icAttrs := []s.Attr{s.Width(iconSize), s.Height(iconSize)}
			if spec.Rotate90 {
				icAttrs = append(icAttrs, s.Rotate(90))
			}
			ui.Icon(spec.Icon).Style(icAttrs...)
		}
		if spec.Badge > 0 {
			badgeCol := p.Ink
			if spec.Disabled {
				badgeCol = p.InkFaint.Alpha(0.6)
			}
			ui.Text(strconv.Itoa(spec.Badge)).Style(
				s.Position(s.Absolute), s.Top(-2), s.Right(-3),
				s.Font("monospace"), s.FontSize(9), s.LineHeight(1),
				s.FontFeatures("tnum"), s.TextColor(badgeCol), s.SingleLine(true),
			).IgnoreInput(true)
		}
	})
	if !spec.Disabled && spec.OnRightClick != nil {
		btn.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress && ev.Button == 1 {
				spec.OnRightClick(btn)
			}
		})
	}
	if !spec.Disabled && spec.OnClick != nil {
		btn.OnClick(spec.OnClick)
	}
	return btn
}
