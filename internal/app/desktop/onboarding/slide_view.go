// slide_view.go 实现液态玻璃滑动确认控件的 MyGo 1.0 Retained 组件壳层、响应式信号绑定、OnPointer 指针手势与 OnFrame 物理步进。
package onboarding

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

type slideSpec struct {
	key          string
	palette      func() glassPalette // 响应式色板来源（nil 返回零值 glassPalette）
	label        func() string       // 轨道提示文字读取器（nil 视为空串；支持语言热更新）
	pendingLabel func() string       // 收拢态左侧文字读取器（nil 视为空串）
	maxWidth     func() float32      // 最大宽度读取器（nil 默认 0 -> slideDefaultW）
	reduced      func() bool         // 减弱动效标志读取器（nil 默认 false）
	onSweepStart func(origin ui.Point)
}

// slideSpill 为液态玻璃扩展渲染留出的 28px 溢出空间，避免阴影与折射边缘被裁剪。
const slideSpill float32 = 28

func (s *SlideState) setViewWake(fn *func()) { s.viewWake = fn }
func (s *SlideState) clearViewWake(fn *func()) {
	if s != nil && s.viewWake == fn {
		s.viewWake = nil
	}
}
func (s *SlideState) setHostWake(fn *func()) { s.hostWake = fn }
func (s *SlideState) clearHostWake(fn *func()) {
	if s != nil && s.hostWake == fn {
		s.hostWake = nil
	}
}

func slideGeometry(maxWidth float32) (trackW, trackH, scaleRatio, pad, thumbD float32, travel float64) {
	trackW = slideDefaultW
	if maxWidth > 0 && maxWidth < trackW {
		trackW = max(float32(280), maxWidth)
	}
	scaleRatio = trackW / slideDefaultW
	trackH = float32(math.Round(float64(slideDefaultH * scaleRatio)))
	pad = max(float32(3), slidePad*scaleRatio)
	thumbD = trackH - 2*pad
	travel = float64(trackW - trackH)
	return
}

func (spec slideSpec) peekPalette() glassPalette {
	if spec.palette != nil {
		return ui.Untrack(spec.palette)
	}
	return glassPalette{}
}

func (spec slideSpec) peekLabel() string {
	if spec.label != nil {
		return ui.Untrack(spec.label)
	}
	return ""
}

func (spec slideSpec) peekPending() string {
	if spec.pendingLabel != nil {
		return ui.Untrack(spec.pendingLabel)
	}
	return ""
}

func (spec slideSpec) peekMaxWidth() float32 {
	if spec.maxWidth != nil {
		return ui.Untrack(spec.maxWidth)
	}
	return 0
}

func (spec slideSpec) peekReduced() bool {
	if spec.reduced != nil {
		return ui.Untrack(spec.reduced)
	}
	return false
}

// buildSlideToConfirm 构建 384x96px（窄窗等比自适应）液态玻璃滑动确认控件（MyGo 1.0 Retained + Signals）。
func buildSlideToConfirm(st *SlideState, spec slideSpec) {
	if st == nil {
		return
	}
	sizeAttrs := slideSizeAttrs(spec)

	var host ui.Element
	host = ui.Box().Key(spec.key).
		Style(s.Of(sizeAttrs...), s.NoShrink(true), s.Cursor(theme.ControlCursor())).
		Role(ui.RoleButton).
		Ref(&host).
		Ref(&st.Element)
	if spec.label != nil {
		host.Label(spec.label)
	} else {
		host.Label("")
	}

	attachSlidePointer(host, st, spec)

	// 1.0 帧循环：按需步进全部阻尼谐振子，Reduced 静止态与完成态自动暂停零空转。
	loop := ui.OnFrame(func(f ui.Frame) bool {
		_, _, _, _, _, travel := slideGeometry(spec.peekMaxWidth())
		reduced := spec.peekReduced()
		animating, triggerSweep := st.step(f.Now, travel, reduced)
		if triggerSweep && spec.onSweepStart != nil {
			origin := st.ThumbCenter
			if origin.X == 0 && origin.Y == 0 {
				origin = host.Bounds().Center()
			}
			spec.onSweepStart(origin)
		}
		host.Repaint()
		return animating || (!reduced && st.Phase == SlideIdle)
	})

	wakeFn := func() {
		loop.Start()
		host.Repaint()
	}
	st.setViewWake(&wakeFn)
	ui.OnCleanup(func() { st.clearViewWake(&wakeFn) })
	watchSlideReaders(spec, wakeFn)

	lensVals := lensShader.NewValues()
	shimmerVals := shimmerShader.NewValues()
	host.Draw(func(painter *ui.Painter, r ui.Rect) {
		drawSlideControl(painter, r, spec.peekPalette(), st, spec, lensVals, shimmerVals)
	})
}

func slideSizeAttrs(spec slideSpec) []s.Attr {
	if spec.maxWidth != nil {
		return []s.Attr{
			s.Width(func() s.Length {
				w, _, _, _, _, _ := slideGeometry(spec.maxWidth())
				return s.Px(w + 2*slideSpill)
			}),
			s.Height(func() s.Length {
				_, h, _, _, _, _ := slideGeometry(spec.maxWidth())
				return s.Px(h + 2*slideSpill)
			}),
		}
	}
	trackW, trackH, _, _, _, _ := slideGeometry(0)
	return []s.Attr{s.Width(trackW + 2*slideSpill), s.Height(trackH + 2*slideSpill)}
}

func attachSlidePointer(host ui.Element, st *SlideState, spec slideSpec) {
	c := ui.Current()
	var (
		pressed  bool
		lastWinX float32
	)
	host.OnPointer(func(ev ui.PointerEvent) {
		now := c.Now()
		_, _, _, _, _, travel := slideGeometry(spec.peekMaxWidth())
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			pressed = true
			lastWinX = ev.Window.X
			st.beginDrag(now)
		case ui.PointerMove:
			if !pressed || !st.Dragging {
				return
			}
			dx := float64(ev.Window.X - lastWinX)
			lastWinX = ev.Window.X
			st.updateDrag(dx, travel, now)
		case ui.PointerRelease:
			if !pressed {
				return
			}
			pressed = false
			st.endDrag(travel, now)
		case ui.PointerCancel:
			pressed = false
			st.cancelDrag(now)
		}
	})
}

func watchSlideReaders(spec slideSpec, wake func()) {
	if spec.palette == nil && spec.label == nil && spec.pendingLabel == nil && spec.maxWidth == nil && spec.reduced == nil {
		return
	}
	winSize := ui.Current().Size()
	ui.Effect(func() {
		_ = winSize.Get()
		if spec.palette != nil {
			spec.palette()
		}
		if spec.label != nil {
			spec.label()
		}
		if spec.pendingLabel != nil {
			spec.pendingLabel()
		}
		if spec.maxWidth != nil {
			spec.maxWidth()
		}
		if spec.reduced != nil {
			spec.reduced()
		}
		wake()
	})
}
