package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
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

	btn.Background(bg).Transition(motion.HoverColors()).TextColor(fg)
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
				alpha := float32(0.16)
				if p.dark {
					alpha = 0.22
				}
				bg = p.ink.Alpha(alpha)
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
	btn.Background(bg).Transition(motion.HoverColors())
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

type copyButtonSpec struct {
	key      string
	label    string
	tooltip  string
	text     string
	until    *time.Time // 可选外部截止时间（供父行保持悬停显示）；为 nil 时使用 ui.Local
	size     float32
	iconSize float32
	radius   float32
	idleBg   ui.Color
	hoverBg  ui.Color
	idleFg   ui.Color
	hoverFg  ui.Color
}

// copyIconButton 画带 1.5s 对勾反馈的复制图标按钮，自动写入剪贴板并安排反馈到期重绘。
func copyIconButton(c *ui.Context, p palette, spec copyButtonSpec) (ui.Element, bool) {
	size := spec.size
	if size <= 0 {
		size = 24
	}
	iconSize := spec.iconSize
	if iconSize <= 0 {
		if size >= 26 {
			iconSize = 12.5
		} else if size >= 24 {
			iconSize = 13.5
		} else {
			iconSize = 12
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
	label := spec.label
	if label == "" {
		label = locales.In(c.Locale()).CommonCopy()
	}
	tip := spec.tooltip
	if tip == "" {
		tip = label
	}

	btn := ui.ButtonBase(c.Key(spec.key)).Size(size, size).Radius(radius).Center().
		Cursor(ui.CursorPointer).Label(label).Tooltip(tip).Transition(motion.HoverColors())

	untilPtr := spec.until
	if untilPtr == nil {
		untilPtr = ui.Local(btn, "copy-until", func() time.Time { return time.Time{} })
	}
	if btn.Clicked() {
		mygo.Clipboard.WriteText(spec.text)
		*untilPtr = c.Now().Add(copyFeedbackDuration)
	}

	copied := c.Now().Before(*untilPtr)
	if copied {
		c.After(untilPtr.Sub(c.Now()))
	}

	bg := spec.idleBg
	if bg == (ui.Color{}) {
		bg = ui.Transparent
	}
	hoverBg := spec.hoverBg
	if hoverBg == (ui.Color{}) {
		hoverBg = p.cardHover
	}
	fg := spec.idleFg
	if fg == (ui.Color{}) {
		fg = p.inkFaint
	}
	hoverFg := spec.hoverFg
	if hoverFg == (ui.Color{}) {
		hoverFg = p.ink
	}

	if btn.Hovered() {
		bg = hoverBg
		fg = hoverFg
	}
	ic := iconCopy
	if copied {
		ic = iconCheck
		fg = p.ok
	}

	btn.Background(bg).Children(func() {
		ui.Icon(c, ic).Size(iconSize, iconSize).TextColor(fg).ContentTransition(ui.ContentTransition{})
	})
	return btn, copied
}

type searchInputSpec struct {
	boxKey      string
	inputKey    string
	clearKey    string
	query       *string
	label       string
	placeholder string
	clearLabel  string
	height      float32
	fontSize    float32
	iconSize    float32
	padX        float32
	handle      *ui.Handle
}

// searchInputBox 画带搜索图标与条件清除钮的卡片式搜索输入框，供设置页与文件面板共用。
func searchInputBox(c *ui.Context, p palette, spec searchInputSpec) ui.Element {
	h := spec.height
	if h <= 0 {
		h = 28
	}
	fontSize := spec.fontSize
	if fontSize <= 0 {
		fontSize = 12.5
	}
	iconSize := spec.iconSize
	if iconSize <= 0 {
		iconSize = 13
	}
	padX := spec.padX
	if padX <= 0 {
		padX = 8
	}
	clearLabel := spec.clearLabel
	if clearLabel == "" {
		clearLabel = locales.In(c.Locale()).CommonClearSearch()
	}

	field := ui.Row(c.Key(spec.boxKey)).Grow(1).MinWidth(0).Height(h).Padding(0, padX).Gap(6).
		Radius(p.rBtn).Background(p.card).Border(1, p.lineSoft).AlignItems(ui.Center)
	field.Children(func() {
		ui.Icon(c, iconSearch).Size(iconSize, iconSize).TextColor(p.inkFaint).Shrink(0)
		in := ui.TextInputBase(c.Key(spec.inputKey), spec.query).
			Label(spec.label).Placeholder(spec.placeholder).PlaceholderColor(p.inkFaint).
			FontSize(fontSize).TextColor(p.ink).Grow(1).MinWidth(0)
		if spec.handle != nil {
			in.Bind(spec.handle)
		}
		if *spec.query != "" {
			iconButton(c, p, iconButtonSpec{
				key:      spec.clearKey,
				icon:     iconClose,
				label:    clearLabel,
				size:     18,
				iconSize: 11,
				radius:   p.rSM,
				onClick:  func() { *spec.query = "" },
			})
		}
	})
	return field
}

type placeholderSpec struct {
	key       string
	icon      *ui.SVG
	iconSize  float32
	iconColor ui.Color
	title     string
	subtitle  string
	subColor  ui.Color
	subSize   float32
	gap       float32
	padBottom float32
	actions   func()
}

// panelPlaceholder 画居中图标 + 标题 + 副标题 + 可选操作按钮的空态或错误态占位视图。
func panelPlaceholder(c *ui.Context, p palette, spec placeholderSpec) {
	iconSize := spec.iconSize
	if iconSize <= 0 {
		iconSize = 28
	}
	iconColor := spec.iconColor
	if iconColor == (ui.Color{}) {
		iconColor = p.inkFaint
	}
	subColor := spec.subColor
	if subColor == (ui.Color{}) {
		subColor = p.inkMuted
	}
	subSize := spec.subSize
	if subSize <= 0 {
		subSize = 12.5
	}
	gap := spec.gap
	if gap <= 0 {
		gap = 10
	}

	col := ui.Column(c.Key(spec.key)).Grow(1).MinHeight(0).FillWidth().Center().Gap(gap).
		Padding(0, 24, spec.padBottom, 24)
	col.Children(func() {
		if spec.icon != nil {
			ui.Icon(c, spec.icon).Size(iconSize, iconSize).TextColor(iconColor)
		}
		if spec.title != "" {
			ui.Text(c, spec.title).FontSize(14).FontWeight(500).TextColor(p.ink)
		}
		if spec.subtitle != "" {
			ui.Text(c, spec.subtitle).FontSize(subSize).TextColor(subColor).TextAlign(ui.Center)
		}
		if spec.actions != nil {
			spec.actions()
		}
	})
}

// diffStat 画统一风格的绿 +N / 红 −M 改动行数统计（等宽数字 tnum + Unicode 负号 −）。
func diffStat(c *ui.Context, p palette, added, removed int, fontSize, gap float32, grouped, showZero bool) {
	if !showZero && added <= 0 && removed <= 0 {
		return
	}
	if fontSize <= 0 {
		fontSize = 12
	}
	if gap <= 0 {
		gap = 4
	}
	fmtNum := func(n int) string {
		if grouped {
			return formatGroupedInt(n)
		}
		return fmt.Sprintf("%d", n)
	}
	ui.Row(c).Gap(gap).AlignItems(ui.Center).Shrink(0).Children(func() {
		if showZero || added > 0 {
			ui.Text(c, "+"+fmtNum(added)).Font("monospace").FontSize(fontSize).TextColor(p.ok).FontFeatures("tnum").SingleLine()
		}
		if showZero || removed > 0 {
			ui.Text(c, "−"+fmtNum(removed)).Font("monospace").FontSize(fontSize).TextColor(p.danger).FontFeatures("tnum").SingleLine()
		}
	})
}

// statusDot 画实心或空心状态圆点（常用于侧栏状态、通知项、Magpie 连接状态与未读角标）。
func statusDot(c *ui.Context, size float32, col ui.Color, hollow bool) ui.Element {
	if size <= 0 {
		size = 7
	}
	r := size / 2
	el := ui.Box(c).Size(size, size).Radius(r).Shrink(0)
	if hollow {
		el.Border(1.2, col)
	} else {
		el.Background(col)
	}
	return el
}

// edgeResizerState 保存侧栏或右侧面板分界线的拖拽状态。
type edgeResizerState struct {
	dragging  bool
	dirty     bool
	overshoot float32
}

func (s *edgeResizerState) reset() {
	s.dragging = false
	s.dirty = false
	s.overshoot = 0
}

func (s *edgeResizerState) finish(onCommit func()) {
	if !s.dragging && !s.dirty {
		return
	}
	dirty := s.dirty
	s.reset()
	if dirty && onCommit != nil {
		onCommit()
	}
}

type edgeResizerSpec struct {
	key          string
	label        string
	enabled      bool
	topInset     float32
	curWidth     float32
	minWidth     float32
	maxWidth     float32
	defaultWidth float32
	prefWidth    *float32
	invertDelta  bool // 右侧面板向左拖（dx < 0）变宽时设为 true
	leftX        func(width float32) float32
	recompute    func() float32
	onReset      func()
	onCommit     func()
}

// buildEdgeResizer 画无可见外观的分界线拖拽热区：悬停切左右调宽光标、拖动即时改宽、双击恢复默认宽度。
func buildEdgeResizer(c *ui.Context, st *edgeResizerState, spec edgeResizerSpec) (width float32, active bool) {
	width = spec.curWidth
	if !spec.enabled {
		st.finish(spec.onCommit)
		return width, false
	}
	handle := ui.Box(c.Key(spec.key)).Absolute().Top(spec.topInset).Bottom(cardInset).Width(8).ZIndex(25).
		Cursor(ui.CursorResizeColumn).Role(ui.RoleSplitter).Label(spec.label)
	hovered := handle.Hovered()
	doubleClicked := handle.DoubleClicked()
	dx, _, held := handle.Dragged()

	if doubleClicked {
		st.reset()
		if *spec.prefWidth != spec.defaultWidth {
			*spec.prefWidth = spec.defaultWidth
			if spec.onReset != nil {
				spec.onReset()
			}
		}
		if spec.recompute != nil {
			width = spec.recompute()
		}
	} else if held {
		if !st.dragging {
			st.dragging = true
			st.overshoot = 0
		}
		if dx != 0 {
			delta := dx
			if spec.invertDelta {
				delta = -dx
			}
			want := width + delta + st.overshoot
			clamped := min(max(want, spec.minWidth), spec.maxWidth)
			st.overshoot = want - clamped
			if clamped != *spec.prefWidth {
				*spec.prefWidth = clamped
				st.dirty = true
			}
			if spec.recompute != nil {
				width = spec.recompute()
			}
		}
	} else if st.dragging {
		st.finish(spec.onCommit)
	}

	if spec.leftX != nil {
		handle.Left(spec.leftX(width))
	}
	return width, held || hovered
}

// splitPaneToggleButton 画侧栏与右侧面板共用的 28×28 分栏开关图标按钮；
// rightSide=false 时填充左侧格（侧边栏），rightSide=true 时填充右侧格（右侧面板）。
func splitPaneToggleButton(c *ui.Context, key, label, tip string, open, rightSide, reduced bool, p palette, onClick func()) ui.Element {
	if tip == "" {
		tip = label
	}
	toggle := ui.ButtonBase(c.Key(key)).Size(28, 28).Radius(p.rBtn).Center().
		Cursor(ui.CursorPointer).Label(label).Tooltip(tip)
	background := ui.Transparent
	foreground := p.inkFaint
	if toggle.Hovered() {
		background = p.cardHover
		foreground = p.ink
	}
	toggle.Background(background).Transition(motion.HoverColors()).TextColor(foreground)
	fillTarget := float32(0)
	if open {
		fillTarget = 0.55
	}
	fillAlpha := toggle.AnimateTo("fill", fillTarget, animOrInstant(ui.Animation{
		Duration: motion.DurationSmall,
		Ease:     motion.EaseInOut,
	}, reduced))
	iconColor := foreground
	toggle.Draw(func(painter *ui.Painter, r ui.Rect) {
		iconWidth, iconHeight := float32(15), float32(12.5)
		iconX := r.X + (r.W-iconWidth)/2
		iconY := r.Y + (r.H-iconHeight)/2
		if rightSide {
			splitX := iconX + iconWidth - 5.4
			if fillAlpha > 0.01 {
				painter.Fill(ui.Rect{X: splitX + 0.6, Y: iconY + 0.8, W: 4.8, H: iconHeight - 1.6}, iconColor.Alpha(fillAlpha), 1.5)
			}
			painter.Stroke(ui.Rect{X: iconX, Y: iconY, W: iconWidth, H: iconHeight}, iconColor, 2.4, 1.4)
			painter.Line(splitX, iconY+0.7, splitX, iconY+iconHeight-0.7, 1.3, iconColor)
			return
		}
		if fillAlpha > 0.01 {
			painter.Fill(ui.Rect{X: iconX + 0.8, Y: iconY + 0.8, W: 4.8, H: iconHeight - 1.6}, iconColor.Alpha(fillAlpha), 1.5)
		}
		painter.Stroke(ui.Rect{X: iconX, Y: iconY, W: iconWidth, H: iconHeight}, iconColor, 2.4, 1.4)
		painter.Line(iconX+5.4, iconY+0.7, iconX+5.4, iconY+iconHeight-0.7, 1.3, iconColor)
	})
	toggle.OnClick(onClick)
	return toggle
}

// plumeSwitch 画带弹性过冲动效的 38×22 开关，遵循三态 ReduceMotion 降级。
func plumeSwitch(c *ui.Context, key, label string, checked, reduced bool, p palette, onChange func(bool)) {
	on := checked
	sw := ui.SwitchBase(c.Key(key), &on).Size(38, 22).Radius(11).
		Cursor(ui.CursorPointer).Label(label)
	if sw.Changed() {
		sw.Checked(on)
		onChange(on)
	}
	trackBg := p.line
	if on {
		trackBg = p.accent
	}
	sw.Background(trackBg).Transition(ui.ElementTransition{
		Duration: motion.DurationSmall,
		Ease:     motion.EaseOut,
		Colors:   true,
	})
	knobX := float32(0)
	if on {
		knobX = 16
	}
	knobBorder := ui.RGBA(0, 0, 0, 0.14)
	shadowBlur, shadowAlpha := float32(2.5), float32(0.16)
	if p.dark {
		knobBorder = ui.RGBA(0, 0, 0, 0.32)
		shadowBlur, shadowAlpha = 3, 0.55
	}
	sw.Children(func() {
		ui.Box(c.Key(key+"-knob")).Absolute().Left(3).Top(3).Size(16, 16).Radius(8).
			Background(ui.RGB(255, 255, 255)).Border(1, knobBorder).
			Shadow(0, 1, shadowBlur, 0, ui.RGBA(0, 0, 0, shadowAlpha)).
			AnimatePose(ui.Pose{X: knobX}, animOrInstant(motion.SwitchOvershootAnim(), reduced))
	})
}

// drawWhiteKnob 在自绘控件（推理滑杆、对比度滑杆）上画统一投影与描边的白色旋钮。
func drawWhiteKnob(painter *ui.Painter, rect ui.Rect, radius float32, dark bool) {
	if dark {
		painter.Shadow(rect, radius, 0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.55))
		painter.Fill(rect, ui.RGB(255, 255, 255), radius)
		painter.Stroke(rect, ui.RGBA(0, 0, 0, 0.32), radius, 1)
		return
	}
	painter.Shadow(rect, radius, 0, 1, 2.5, 0, ui.RGBA(0, 0, 0, 0.16))
	painter.Fill(rect, ui.RGB(255, 255, 255), radius)
	painter.Stroke(rect, ui.RGBA(0, 0, 0, 0.14), radius, 1)
}
