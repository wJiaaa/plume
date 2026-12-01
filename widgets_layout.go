// 布局交互原语：边缘拖拽调宽条（edgeResizer）、分栏折叠按钮与开关（plumeSwitch）。
package main

import (
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"
)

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
	applyHoverColors(toggle.Background(background), p).TextColor(foreground)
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
	p.hoverWith(sw.Background(trackBg), ui.ElementTransition{
		Duration: motion.DurationSmall,
		Ease:     motion.EaseOut,
		Colors:   true,
	})
	knobX := float32(0)
	if on {
		knobX = 16
	}
	knobBorder := ui.RGBA(0, 0, 0, lerpFloat32(0.14, 0.32, p.darkMix))
	shadowBlur := lerpFloat32(2.5, 3, p.darkMix)
	shadowAlpha := lerpFloat32(0.16, 0.55, p.darkMix)
	sw.Children(func() {
		ui.Box(c.Key(key+"-knob")).Absolute().Left(3).Top(3).Size(16, 16).Radius(8).
			Background(ui.RGB(255, 255, 255)).Border(1, knobBorder).
			Shadow(0, 1, shadowBlur, 0, ui.RGBA(0, 0, 0, shadowAlpha)).
			AnimatePose(ui.Pose{X: knobX}, animOrInstant(motion.SwitchOvershootAnim(), reduced))
	})
}

// drawWhiteKnob 在自绘控件（推理滑杆、对比度滑杆）上画统一投影与描边的白色旋钮，阴影与描边随 darkMix 平滑过渡。
func drawWhiteKnob(painter *ui.Painter, rect ui.Rect, radius float32, darkMix float32) {
	painter.Shadow(rect, radius, 0, 1, lerpFloat32(2.5, 3, darkMix), 0, ui.RGBA(0, 0, 0, lerpFloat32(0.16, 0.55, darkMix)))
	painter.Fill(rect, ui.RGB(255, 255, 255), radius)
	painter.Stroke(rect, ui.RGBA(0, 0, 0, lerpFloat32(0.14, 0.32, darkMix)), radius, 1)
}
