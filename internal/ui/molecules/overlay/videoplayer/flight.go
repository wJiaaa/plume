// flight.go 实现视频播放器共享元素 FLIP 几何求解、灯箱居中舞台计算与全屏/灯箱状态切换控制。
package videoplayer

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
)

const (
	flightFallbackScale float32 = 0.92
	flightEpsilon       float32 = 0.002
	flightChromeOpenAt  float32 = 0.70
	flightChromeCloseAt float32 = 0.72
	flightUnmountPad            = 120 * time.Millisecond
)

// FlightOrigin 描述视频进入/退出灯箱或全屏时的来源几何矩形（窗口 DIP 坐标）。
type FlightOrigin struct {
	Rect  ui.Rect
	Valid bool
}

// ComputeContentRect 计算 ui.Contain 下视频画面在容器 box 内的真实内容矩形（窗口 DIP 坐标）。
func ComputeContentRect(box ui.Rect, natW, natH int) ui.Rect {
	if box.W <= 0 || box.H <= 0 {
		return ui.Rect{}
	}
	if natW <= 0 || natH <= 0 {
		return box
	}
	fit := motion.FitStageRect(float32(natW), float32(natH), box.W, box.H, 0, 0)
	return ui.Rect{X: box.X + fit.X, Y: box.Y + fit.Y, W: fit.W, H: fit.H}
}

// ComputeLightboxRect 计算居中视频灯箱舞台的窗口 DIP 目标矩形，对齐图片灯箱四周留白比例。
func ComputeLightboxRect(winW, winH float32, natW, natH int) ui.Rect {
	if winW <= 0 || winH <= 0 {
		return ui.Rect{}
	}
	maxW := min(winW, max(float32(200), min(winW-120, winW*0.82)))
	maxH := min(winH, max(float32(200), min(winH-140, winH*0.78)))
	box := ui.Rect{
		X: (winW - maxW) * 0.5,
		Y: (winH - maxH) * 0.5,
		W: maxW,
		H: maxH,
	}
	if natW <= 0 || natH <= 0 {
		return ComputeContentRect(box, 16, 9)
	}
	return ComputeContentRect(box, natW, natH)
}

// ComputeFlightPose 求解进度 t∈[0,1] 下，以目标矩形 target（居中于窗口）为基准的纯 GPU 变换与透明度。
func ComputeFlightPose(origin FlightOrigin, target ui.Rect, t float32) (tr s.Transform, opacity float32) {
	u := min(float32(1), max(float32(0), t))
	if target.W <= 0 || target.H <= 0 {
		return s.Transform{Scale: 1}, 1
	}
	if !origin.Valid || origin.Rect.W <= 0 || origin.Rect.H <= 0 {
		sc := flightFallbackScale + (1-flightFallbackScale)*u
		return s.Transform{Scale: max(float32(minScale), sc)}, u
	}
	startScale := min(origin.Rect.W/target.W, origin.Rect.H/target.H)
	startScale = min(float32(4), max(float32(minScale), startScale))
	sc := startScale + (1-startScale)*u
	fromCX := origin.Rect.X + origin.Rect.W*0.5
	fromCY := origin.Rect.Y + origin.Rect.H*0.5
	toCX := target.X + target.W*0.5
	toCY := target.Y + target.H*0.5
	return s.Transform{
		X:     (fromCX - toCX) * (1 - u),
		Y:     (fromCY - toCY) * (1 - u),
		Scale: max(float32(minScale), sc),
	}, 1
}

// FlightChromeAlpha 计算浮层控件层在放大与缩小期间的错峰透明度与轻移距离。
func FlightChromeAlpha(t float32, opening bool) (alpha, offsetY float32) {
	u := min(float32(1), max(float32(0), t))
	if opening {
		if u <= flightChromeOpenAt {
			return 0, 10
		}
		k := (u - flightChromeOpenAt) / (1 - flightChromeOpenAt)
		return k, (1 - k) * 10
	}
	if u <= flightChromeCloseAt {
		return 0, 8
	}
	k := (u - flightChromeCloseAt) / (1 - flightChromeCloseAt)
	return k, (1 - k) * 8
}

// FlightShadowAlpha 返回飞行途中悬浮景深阴影的钟形不透明度（sin(πt)）。
func FlightShadowAlpha(originValid bool, t float32) float32 {
	if !originValid {
		return 0
	}
	u := min(float32(1), max(float32(0), t))
	if u <= flightEpsilon || u >= 1-flightEpsilon {
		return 0
	}
	return float32(math.Sin(float64(u) * math.Pi))
}

func (ctrl *Controller) fallbackNaturalSize() (int, int) {
	if ctrl == nil || ctrl.naturalW <= 0 || ctrl.naturalH <= 0 {
		return 0, 0
	}
	return ctrl.naturalW, ctrl.naturalH
}

func (ctrl *Controller) resolvedNaturalSize() (int, int) {
	var natW, natH int
	if ctrl.vp != nil {
		natW, natH = ctrl.vp.Size()
	}
	if natW <= 0 || natH <= 0 {
		natW, natH = ctrl.fallbackNaturalSize()
	}
	return natW, natH
}

func (ctrl *Controller) visualReady() bool {
	if ctrl.vp == nil || ctrl.hasErrMemo.Get() {
		return false
	}
	return ctrl.videoReadyMemo.Get() || ctrl.poster != nil
}

func (ctrl *Controller) openFlightReady() bool {
	if ctrl.vp == nil || ctrl.hasErrMemo.Get() || ctrl.poster != nil {
		return true
	}
	return ctrl.videoReadyMemo.Get() || ctrl.bufferingShownSig.Get()
}

func (ctrl *Controller) naturalVideoSize() (int, int) {
	var w, h int
	if ctrl.vp != nil {
		ui.Untrack(func() int {
			w, h = ctrl.vp.Size()
			return 0
		})
	}
	if w <= 0 || h <= 0 {
		return ctrl.fallbackNaturalSize()
	}
	return w, h
}

func (ctrl *Controller) captureInlineOrigin() {
	if ctrl.fsOriginSig == nil || ctrl.standaloneFS {
		return
	}
	if !ctrl.inlineRoot.Valid() {
		ctrl.fsOriginSig.Set(FlightOrigin{})
		return
	}
	box := ctrl.inlineRoot.Bounds()
	if box.W <= 4 || box.H <= 4 {
		ctrl.fsOriginSig.Set(FlightOrigin{})
		return
	}
	natW, natH := ctrl.naturalVideoSize()
	ctrl.fsOriginSig.Set(FlightOrigin{
		Rect:  ComputeContentRect(box, natW, natH),
		Valid: true,
	})
}

// ToggleFullscreen 切换全屏/灯箱状态。
func (ctrl *Controller) ToggleFullscreen() {
	if ctrl.fullscreenSig.Peek() {
		ctrl.ExitFullscreen()
		return
	}
	ctrl.EnterFullscreen()
}

// ToggleExpanded 在居中灯箱模式与满窗全屏模式之间切换。
func (ctrl *Controller) ToggleExpanded() {
	if !ctrl.lightboxMode || !ctrl.fullscreenSig.Peek() {
		return
	}
	ctrl.expandedSig.Set(!ctrl.expandedSig.Peek())
	ctrl.wake()
}

func (ctrl *Controller) handleOverlayEscape() {
	if ctrl.lightboxMode && ctrl.expandedSig.Peek() {
		ctrl.expandedSig.Set(false)
		ctrl.wake()
		return
	}
	ctrl.ExitFullscreen()
}

// EnterFullscreen 触发共享元素 FLIP 展开至灯箱或全屏。
func (ctrl *Controller) EnterFullscreen() {
	if ctrl.fullscreenSig.Peek() {
		return
	}
	stopTimer(&ctrl.cancelFsUnmount)
	ctrl.clearHoverStates()
	ctrl.captureInlineOrigin()
	ctrl.expandedSig.Set(false)
	ctrl.fullscreenSig.Set(true)
	ctrl.fsMountedSig.Set(true)
	if ctrl.isReduced() || ctrl.fsFlightAnim == nil || ctrl.fsBackdropAnim == nil {
		if ctrl.fsFlightAnim != nil {
			ctrl.fsFlightAnim.Jump(1)
		}
		if ctrl.fsBackdropAnim != nil {
			ctrl.fsBackdropAnim.Jump(1)
		}
		ctrl.wake()
		return
	}
	if ctrl.fsFlightAnim.Peek() <= flightEpsilon {
		ctrl.fsFlightAnim.Jump(0)
		ctrl.fsBackdropAnim.Jump(0)
	}
	ctrl.fsFlightAnim.Animate(1, motion.FlightOpenAnim())
	ctrl.fsBackdropAnim.Animate(1, motion.FlightBackdropAnim(true))
	ctrl.wake()
}

// ExitFullscreen 触发共享元素 FLIP 退回原位置并归还焦点。
func (ctrl *Controller) ExitFullscreen() {
	if !ctrl.fullscreenSig.Peek() {
		return
	}
	ctrl.clearHoverStates()
	ctrl.captureInlineOrigin()
	ctrl.fullscreenSig.Set(false)
	ctrl.wake()
	if ctrl.isReduced() || ctrl.fsFlightAnim == nil || ctrl.fsBackdropAnim == nil {
		if ctrl.fsFlightAnim != nil {
			ctrl.fsFlightAnim.Jump(0)
		}
		if ctrl.fsBackdropAnim != nil {
			ctrl.fsBackdropAnim.Jump(0)
		}
		ctrl.finishExitFullscreen()
		return
	}
	// 因为无封面等待首帧期间动画尚未起步（均为 0），退场监听不会再次触发，所以此处直接收口避免白等兜底定时器。
	if ctrl.fsFlightAnim.Peek() <= flightEpsilon && ctrl.fsBackdropAnim.Peek() <= flightEpsilon {
		ctrl.finishExitFullscreen()
		return
	}
	if !ctrl.standaloneFS {
		ctrl.focusInlineDeferred()
	}
	ctrl.fsFlightAnim.Animate(0, motion.FlightBackAnim())
	ctrl.fsBackdropAnim.Animate(0, motion.FlightBackdropAnim(false))
	stopTimer(&ctrl.cancelFsUnmount)
	if ctrl.alive && ctrl.ctx != nil {
		ctrl.cancelFsUnmount = ctrl.ctx.After(motion.DurationLightboxBack+flightUnmountPad, ctrl.finishExitFullscreen)
	}
}

func (ctrl *Controller) finishExitFullscreen() {
	stopTimer(&ctrl.cancelFsUnmount)
	if ctrl.fullscreenSig.Peek() {
		return
	}
	if ctrl.fsMountedSig.Peek() {
		ctrl.fsMountedSig.Set(false)
	}
	if ctrl.expandedSig.Peek() {
		ctrl.expandedSig.Set(false)
	}
	if ctrl.standaloneFS {
		if ctrl.onCloseFS != nil {
			cb := ctrl.onCloseFS
			ctrl.onCloseFS = nil
			cb(ctrl.displayPosSig.Peek())
		}
		return
	}
	ctrl.focusInlineDeferred()
}

func (ctrl *Controller) focusInlineDeferred() {
	if ctrl.ctx == nil {
		return
	}
	ctrl.ctx.Post(func() {
		if ctrl.alive && !ctrl.fullscreenSig.Peek() && ctrl.inlineRoot.Valid() {
			ctrl.inlineRoot.Focus()
		}
	})
}
