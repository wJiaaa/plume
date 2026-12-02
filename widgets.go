// widgets.go 提供全应用统一的图标按钮与操作按钮（iconButton / actionButton）基础组件。
package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// widgets.go 集中管理 Plume 的通用基础控件：
// - iconButton：各尺寸图标按钮（ghost / muted / activeAccent / dangerHover），统一悬停、按下、禁用与图标尺寸；
// - actionButton：文字或图标+文字动作按钮（outline / card / secondary / primary / danger / dangerOutline / ghost）；
// - copyIconButton：带 1.5s 已复制对勾反馈与定时刷新的复制图标按钮；
// - searchInputBox：带搜索图标与清除钮的卡片式搜索输入框；
// - panelPlaceholder：面板空态/错误态居中占位视图；
// - diffStat：统一绿 +N / 红 −M（Unicode 负号 + tnum 等宽）的改动行数统计；
// - statusDot：统一实心/空心状态圆点；
// - edgeResizerState / buildEdgeResizer：侧栏与右侧面板共用的拖拽调宽热区（含双击重置）；
// - splitPaneToggleButton：侧栏与面板顶栏共用的分栏图标开关按钮；
// - plumeSwitch / drawWhiteKnob：带弹性过冲动效的开关与白色圆角旋钮绘制。

const copyFeedbackDuration = 1500 * time.Millisecond

type iconButtonTone uint8

const (
	iconToneGhost        iconButtonTone = iota // 透明底，inkFaint → ink，悬停 cardHover，按下 elevated
	iconToneMuted                              // 透明底，inkMuted → ink（活动栏、弹窗关闭、表格换行）
	iconToneActiveAccent                       // active 时使用 accentDim 底 + accent 图标（弹出窗置顶钮）
	iconToneDangerHover                        // 悬停使用 danger 10% 底 + danger 图标（队列删除、移除源目录）
)

type iconButtonSpec struct {
	key          string
	icon         *ui.SVG
	label        string
	tooltip      string
	noTooltip    bool
	size         float32
	iconSize     float32
	radius       float32
	tone         iconButtonTone
	active       bool
	disabled     bool
	expanded     bool
	hasExpanded  bool
	rotate90     bool
	shrinkZero   bool
	handle       *ui.Handle
	onClick      func()
	onRightClick func(ui.Element)
}

func iconButton(c *ui.Context, p palette, spec iconButtonSpec) ui.Element {
	size := spec.size
	if size <= 0 {
		size = 24
	}
	iconSize := spec.iconSize
	if iconSize <= 0 {
		switch {
		case size >= 32:
			iconSize = 17
		case size >= 28:
			iconSize = 15
		case size >= 26:
			iconSize = 13.5
		case size >= 22:
			iconSize = 13
		default:
			iconSize = 11
		}
	}
	radius := spec.radius
	if radius <= 0 {
		if size >= 26 {
			radius = p.rBtn
		} else {
			radius = p.rSM
		}
	}

	btn := ui.ButtonBase(c.Key(spec.key)).Size(size, size).Radius(radius).Center().
		Label(spec.label).Disabled(spec.disabled)
	if spec.shrinkZero {
		btn.Shrink(0)
	}
	if !spec.disabled {
		btn.Cursor(ui.CursorPointer)
	}
	if !spec.noTooltip {
		tip := spec.tooltip
		if tip == "" {
			tip = spec.label
		}
		if tip != "" {
			btn.Tooltip(tip)
		}
	}
	if spec.hasExpanded {
		btn.Expanded(spec.expanded)
	}
	if spec.handle != nil {
		btn.Bind(spec.handle)
	}

	bg := ui.Transparent
	fg := p.inkFaint
	if spec.tone == iconToneMuted {
		fg = p.inkMuted
	}
	switch {
	case spec.disabled:
		fg = p.inkFaint.Alpha(0.45)
	case spec.tone == iconToneActiveAccent && spec.active:
		bg = p.accentDim
		fg = p.accent
	case spec.tone == iconToneDangerHover && btn.Hovered():
		bg = p.danger.Alpha(0.10)
		fg = p.danger
	case btn.Pressed():
		bg = p.elevated
		fg = p.ink
	case spec.active || btn.Hovered():
		bg = p.cardHover
		fg = p.ink
	}

	applyHoverColors(btn.Background(bg), p).TextColor(fg)
	btn.Children(func() {
		ic := ui.Icon(c, spec.icon).Size(iconSize, iconSize).TextColor(fg)
		if spec.rotate90 {
			ic.AnimatePose(ui.Pose{Rotate: 90}, ui.Animation{})
		}
	})
	if spec.onRightClick != nil && btn.RightClicked() {
		spec.onRightClick(btn)
	}
	if !spec.disabled && spec.onClick != nil {
		btn.OnClick(spec.onClick)
	}
	return btn
}

type actionButtonTone uint8

const (
	actionToneOutline       actionButtonTone = iota // 透明底 + line 描边 + ink 字
	actionToneCard                                  // card 底 + lineFloat/lineSoft 描边
	actionToneSecondary                             // cardHover 底 + ink 字（弹窗次钮）
	actionTonePrimary                               // ink 实底 + shell 字（主操作钮）
	actionToneDanger                                // danger 实底 + 白字（危险主操作）
	actionToneDangerOutline                         // 透明底 + line→danger 描边 + danger 字
	actionToneGhost                                 // 透明底 + inkMuted→ink（无框轻操作）
)

type actionButtonSize uint8

const (
	actionSizeMD actionButtonSize = iota // 28px 高（默认：设置/面板常规按钮）
	actionSizeXS                         // 22px 高，rSM（Git 顶部/内联小药丸）
	actionSizeSM                         // 24px 高，rSM（行内小操作钮）
	actionSizeLG                         // 30px 高（审批条/提交按钮）
	actionSizeXL                         // 34px 高（弹窗底部按钮）
)

type actionButtonSpec struct {
	key        string
	label      string
	tooltip    string
	icon       *ui.SVG
	iconSize   float32
	tone       actionButtonTone
	size       actionButtonSize
	fontWeight int
	disabled   bool
	onClick    func()
}

func actionButton(c *ui.Context, p palette, spec actionButtonSpec) ui.Element {
	var h, padX, fontSize, radius, gap, iconSize float32
	defaultWeight := 400
	switch spec.size {
	case actionSizeXS:
		h, padX, fontSize, radius, gap, iconSize = 22, 8, 11.5, p.rSM, 4, 12
	case actionSizeSM:
		h, padX, fontSize, radius, gap, iconSize = 24, 8, 11.5, p.rSM, 4, 12
	case actionSizeLG:
		h, padX, fontSize, radius, gap, iconSize = 30, 12, 13, p.rBtn, 5, 14
		defaultWeight = 500
	case actionSizeXL:
		h, padX, fontSize, radius, gap, iconSize = 34, 16, 14, p.rBtn, 6, 14
		defaultWeight = 500
	default: // actionSizeMD
		h, padX, fontSize, radius, gap, iconSize = 28, 10, 12.5, p.rBtn, 6, 13.5
		if spec.tone == actionToneCard {
			padX = 12
			defaultWeight = 500
		}
	}
	if spec.iconSize > 0 {
		iconSize = spec.iconSize
	}
	weight := spec.fontWeight
	if weight <= 0 {
		weight = defaultWeight
	}

	btn := ui.ButtonBase(c.Key(spec.key)).Height(h).Padding(0, padX).Radius(radius).
		Center().Label(spec.label).Disabled(spec.disabled)
	if !spec.disabled {
		btn.Cursor(ui.CursorPointer)
	}
	if spec.tooltip != "" {
		btn.Tooltip(spec.tooltip)
	}

	hovered := btn.Hovered()
	pressed := btn.Pressed()
	var bg, fg, border ui.Color
	hasBorder := false

	switch spec.tone {
	case actionTonePrimary:
		bg, fg = p.ink, p.shell
		if !spec.disabled {
			if pressed {
				bg = p.ink.Mix(p.shell, 0.26)
			} else if hovered {
				bg = p.ink.Mix(p.shell, 0.16)
			}
		}
	case actionToneDanger:
		bg, fg = p.danger, ui.Hex("#ffffff")
		if !spec.disabled {
			if pressed {
				bg = p.danger.Mix(ui.RGB(0, 0, 0), 0.22)
			} else if hovered {
				bg = p.danger.Mix(ui.RGB(0, 0, 0), 0.12)
			}
		}
	case actionToneSecondary:
		bg, fg = p.cardHover, p.ink
		if !spec.disabled {
			if pressed {
				bg = p.ink.Alpha(lerpFloat32(0.16, 0.22, p.darkMix))
			} else if hovered {
				bg = p.elevated
			}
		}
	case actionToneCard:
		hasBorder = true
		bg = p.card
		if spec.size == actionSizeXS {
			border = p.lineSoft
			fg = p.inkMuted
		} else {
			border = p.lineFloat
			fg = p.ink
		}
		if spec.disabled {
			fg = p.inkFaint
		} else if hovered {
			bg = p.cardHover
			fg = p.ink
		}
	case actionToneDangerOutline:
		hasBorder = true
		bg = ui.Transparent
		fg = p.danger
		border = p.line
		if !spec.disabled {
			if pressed {
				bg = p.danger.Alpha(0.15)
				border = p.danger.Alpha(0.50)
			} else if hovered {
				bg = p.danger.Alpha(0.10)
				border = p.danger.Alpha(0.50)
			}
		}
	case actionToneGhost:
		bg, fg = ui.Transparent, p.inkMuted
		if !spec.disabled && hovered {
			bg = p.cardHover
			fg = p.ink
		}
	default: // actionToneOutline
		hasBorder = true
		bg, fg, border = ui.Transparent, p.ink, p.line
		if !spec.disabled && hovered {
			bg = p.cardHover
		}
	}

	if spec.disabled && (spec.tone == actionTonePrimary || spec.tone == actionToneDanger || spec.tone == actionToneSecondary || spec.tone == actionToneGhost) {
		btn.Opacity(0.42)
	}
	applyHoverColors(btn.Background(bg), p)
	if hasBorder {
		btn.Border(1, border)
	}
	btn.Children(func() {
		if spec.icon != nil {
			ui.Row(c).AlignItems(ui.Center).Gap(gap).Children(func() {
				ui.Icon(c, spec.icon).Size(iconSize, iconSize).TextColor(fg).Shrink(0)
				ui.Text(c, spec.label).FontSize(fontSize).FontWeight(weight).TextColor(fg).SingleLine()
			})
			return
		}
		ui.Text(c, spec.label).FontSize(fontSize).FontWeight(weight).TextColor(fg).SingleLine()
	})
	if !spec.disabled && spec.onClick != nil {
		btn.OnClick(spec.onClick)
	}
	return btn
}
