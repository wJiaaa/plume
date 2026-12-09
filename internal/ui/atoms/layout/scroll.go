// scroll.go 提供全站统一滚动条样式、兼容委托竖向滑块入口以及边缘渐隐遮罩梯度。
package layout

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

var easeOut = ui.CubicBezier(0.22, 1, 0.36, 1)

// Float32Value 接受静态 float32、函数、信号或 Memo，用于布局组件的响应式尺寸/位移参数。
type Float32Value interface {
	float32 | func() float32 | *ui.Signal[float32] | *ui.Memo[float32]
}

func boolValueReader[V ui.BoolValue](v V) (read func() bool, staticVal bool, isStatic bool) {
	switch x := any(v).(type) {
	case bool:
		return func() bool { return x }, x, true
	case func() bool:
		if x == nil {
			return func() bool { return false }, false, true
		}
		return x, false, false
	case *ui.Signal[bool]:
		return x.Get, false, false
	case *ui.Memo[bool]:
		return x.Get, false, false
	case *ui.Async[bool]:
		return x.Get, false, false
	default:
		return func() bool { return false }, false, true
	}
}

func float32ValueReader[V Float32Value](v V) (read func() float32, staticVal float32, isStatic bool) {
	switch x := any(v).(type) {
	case float32:
		return func() float32 { return x }, x, true
	case func() float32:
		if x == nil {
			return func() float32 { return 0 }, 0, true
		}
		return x, 0, false
	case *ui.Signal[float32]:
		return x.Get, 0, false
	case *ui.Memo[float32]:
		return x.Get, 0, false
	default:
		return func() float32 { return 0 }, 0, true
	}
}

// ScrollbarStyle 返回标准 4px 细滚动条样式（轨道 8px，悬停/拖动时清晰显出）。
func ScrollbarStyle(p theme.Palette) ui.ScrollbarStyle {
	return ui.ScrollbarStyle{
		TrackWidth: 8,
		ThumbWidth: 4,
		MinLength:  28,
		Thumb:      p.InkFaint.Alpha(0.5),
		Hover:      p.InkFaint.Alpha(0.85),
		Active:     p.InkFaint.Alpha(0.85),
	}
}

// SubtleScrollbarStyle 返回更克制的细滚动条样式，供浮层列表、侧栏与横向滚动区域复用。
func SubtleScrollbarStyle(p theme.Palette, trackWidth float32) ui.ScrollbarStyle {
	if trackWidth <= 0 {
		trackWidth = 8
	}
	return ui.ScrollbarStyle{
		TrackWidth: trackWidth,
		ThumbWidth: 4,
		MinLength:  24,
		Thumb:      p.Ink.Alpha(0.18),
		Hover:      p.Ink.Alpha(0.36),
		Active:     p.Ink.Alpha(0.50),
	}
}

// VerticalScrollThumb 委托独立 OverlayScrollbar 组件绘制 4px→6px 悬停加宽、滚时淡入淡出的统一竖向滑块。
func VerticalScrollThumb[V Float32Value, H ui.BoolValue](key string, st *ui.ScrollState, viewH V, hostHovered H) {
	readVH, staticVH, vhStatic := float32ValueReader(viewH)
	readHov, staticHov, hovStatic := boolValueReader(hostHovered)
	spec := OverlayScrollbarSpec{
		Key:         key,
		State:       st,
		ViewHeight:  staticVH,
		HostHovered: staticHov,
	}
	if !vhStatic {
		spec.ViewHeightFunc = readVH
	}
	if !hovStatic {
		spec.HostHoveredFunc = readHov
	}
	OverlayScrollbar(spec)
}

// EdgeFadeGradient 返回 8 段 ease-out 边缘渐隐梯度（angle=180 顶缘向下、0 底缘向上、90 左缘向右、270 右缘向左）。
func EdgeFadeGradient(base s.Color, angle float32) ui.LinearGradient {
	return ui.LinearGradient{
		Angle: angle,
		Stops: []ui.GradientStop{
			{Color: base.Alpha(1.00), At: 0.00},
			{Color: base.Alpha(0.94), At: 0.12},
			{Color: base.Alpha(0.81), At: 0.26},
			{Color: base.Alpha(0.62), At: 0.41},
			{Color: base.Alpha(0.40), At: 0.57},
			{Color: base.Alpha(0.20), At: 0.72},
			{Color: base.Alpha(0.06), At: 0.86},
			{Color: base.Alpha(0.00), At: 1.00},
		},
	}
}

func renderEdgeFadeStrip[V ui.BoolValue, H Float32Value](key string, bgFn func() s.Color, angle float32, fadeH H, show V, atTop bool, reducedFn func() bool) {
	readShow, staticShow, isStatic := boolValueReader(show)
	readH, staticH, hStatic := float32ValueReader(fadeH)
	posAttr := s.Bottom(0)
	if atTop {
		posAttr = s.Top(0)
	}
	heightAttr := func() s.Attr {
		if hStatic {
			h := staticH
			if h <= 0 {
				h = 26
			}
			return s.Height(h)
		}
		return s.Height(func() s.Length {
			h := readH()
			if h <= 0 {
				h = 26
			}
			return s.Px(h)
		})
	}()
	paintFade := func(el ui.Element) {
		el.Draw(func(painter *ui.Painter, r ui.Rect) {
			col := ui.Untrack(bgFn)
			if col.IsSet() && col.A > 0 {
				painter.FillGradient(r, EdgeFadeGradient(col, angle), 0)
			}
		})
		theme.RepaintOnTheme(el)
	}
	if isStatic {
		if !staticShow {
			return
		}
		el := ui.Box().Key(key).Style(
			s.Position(s.Absolute), posAttr, s.Left(0), s.Right(0), heightAttr, s.ZIndex(20),
		).IgnoreInput(true)
		paintFade(el)
		return
	}
	fadeAnim := ui.Animation{Duration: 140 * time.Millisecond, Ease: easeOut, NonMotion: true}
	alpha := theme.AnimateToOrJump(func() float32 {
		if readShow() {
			return 1
		}
		return 0
	}, fadeAnim, reducedFn)
	ui.Show(func() bool { return alpha.Get() > 0.004 }, func() {
		el := ui.Box().Key(key).Style(
			s.Position(s.Absolute), posAttr, s.Left(0), s.Right(0), heightAttr, s.ZIndex(20),
			ui.LiveOpacity(alpha),
		).IgnoreInput(true)
		paintFade(el)
	})
}

// VerticalEdgeFade 在滚动容器上下边界绘制纯 GPU 8 段 ease-out 虚化渐隐遮罩，
// 通过 140ms 平滑淡入淡出避免刚滚动 1px 时突兀闪现，全程 IgnoreInput(true) 零输入拦截。
func VerticalEdgeFade[T, B ui.BoolValue](key string, bg s.Color, fadeH float32, showTop T, showBottom B) {
	if !bg.IsSet() || bg.A == 0 {
		return
	}
	VerticalEdgeFadeDynamic(key, func() s.Color { return bg }, fadeH, showTop, showBottom)
}

// VerticalEdgeFadeDynamic 支持响应式渐隐底色、动态高度与动态减弱动效判定，避免首帧高度或主题色冻结。
func VerticalEdgeFadeDynamic[T, B ui.BoolValue, H Float32Value](key string, bgFn func() s.Color, fadeH H, showTop T, showBottom B) {
	if bgFn == nil {
		return
	}
	reducedFn := theme.Reduced()
	renderEdgeFadeStrip(key+"-fade-top", bgFn, 180, fadeH, showTop, true, reducedFn)
	renderEdgeFadeStrip(key+"-fade-bot", bgFn, 0, fadeH, showBottom, false, reducedFn)
}

// HorizontalEdgeFade 在不透明背景横向滚动容器左右边界绘制纯 GPU 8 段 ease-out 渐隐条，
// 零 Element.Mask（杜绝 CPU ClipMask 与 Metal waitLast() 停顿），全程 IgnoreInput(true)。
func HorizontalEdgeFade[L, R Float32Value](key string, bg s.Color, leftW L, rightW R) {
	if !bg.IsSet() || bg.A == 0 {
		return
	}
	readL, staticL, lStatic := float32ValueReader(leftW)
	readR, staticR, rStatic := float32ValueReader(rightW)
	paintSide := func(sideKey string, angle float32, atLeft bool, read func() float32, staticV float32, isStatic bool) {
		grad := EdgeFadeGradient(bg, angle)
		posAttr := s.Right(0)
		if atLeft {
			posAttr = s.Left(0)
		}
		if isStatic {
			if staticV <= 0.5 {
				return
			}
			ui.Box().Key(sideKey).Style(
				s.Position(s.Absolute), posAttr, s.Top(0), s.Bottom(0), s.Width(staticV), s.ZIndex(10),
			).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.FillGradient(r, grad, 0)
			})
			return
		}
		ui.Show(func() bool { return read() > 0.5 }, func() {
			ui.Box().Key(sideKey).Style(
				s.Position(s.Absolute), posAttr, s.Top(0), s.Bottom(0),
				s.Width(func() s.Length { return s.Px(max(float32(0), read())) }), s.ZIndex(10),
			).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.FillGradient(r, grad, 0)
			})
		})
	}
	paintSide(key+"-fade-left", 90, true, readL, staticL, lStatic)
	paintSide(key+"-fade-right", 270, false, readR, staticR, rStatic)
}

type overlayBarMetrics struct {
	viewH    float32
	trackH   float32
	thumbTop float32
	thumbH   float32
	travel   float32
	grabTop  float32
	grabH    float32
	downTop  float32
	downH    float32
	hasUp    bool
	hasDown  bool
}

func computeOverlayBarMetrics(viewH, topInset, bottomInset, scrollY, maxY, overscroll float32) overlayBarMetrics {
	trackH := max(float32(0), viewH-topInset-bottomInset)
	if trackH <= overlayBarMinSquish+4 || maxY <= 1 {
		return overlayBarMetrics{viewH: viewH, trackH: trackH}
	}
	baseThumbH := max(overlayBarMinThumb, trackH*(viewH/(maxY+viewH)))
	if baseThumbH > trackH {
		baseThumbH = trackH
	}
	thumbH := baseThumbH
	overAbs := abs32(overscroll)
	if overAbs > 0.5 {
		shrink := float32(1) / (1 + (overAbs-0.5)/(max(viewH, 120)*0.45))
		thumbH = max(overlayBarMinSquish, baseThumbH*shrink)
	}
	travel := max(float32(0), trackH-thumbH)
	var thumbTop float32
	switch {
	case overscroll <= -0.5:
		thumbTop = 0
	case overscroll >= 0.5:
		thumbTop = travel
	case maxY > 0:
		thumbTop = travel * min(float32(1), max(float32(0), scrollY/maxY))
	}
	thumbTop = float32(math.Round(float64(thumbTop)*2) / 2)
	thumbH = float32(math.Round(float64(thumbH)*2) / 2)

	grabTop := max(float32(0), thumbTop-4)
	grabH := min(trackH-grabTop, thumbH+8)
	downTop := grabTop + grabH
	downH := trackH - downTop
	return overlayBarMetrics{
		viewH: viewH, trackH: trackH, thumbTop: thumbTop, thumbH: thumbH, travel: travel,
		grabTop: grabTop, grabH: grabH, downTop: downTop, downH: downH,
		hasUp: grabTop >= 8, hasDown: downH >= 8,
	}
}

func computeDraggedBarMetrics(viewH, topInset, bottomInset, thumbTop, thumbH, travel float32) overlayBarMetrics {
	trackH := max(float32(0), viewH-topInset-bottomInset)
	return buildOverlayBarMetrics(viewH, trackH, min(travel, max(float32(0), thumbTop)), min(trackH, max(float32(0), thumbH)), travel)
}

func buildOverlayBarMetrics(viewH, trackH, thumbTop, thumbH, travel float32) overlayBarMetrics {
	top := float32(math.Round(float64(min(travel, max(float32(0), thumbTop)))*2) / 2)
	h := float32(math.Round(float64(min(trackH, max(float32(0), thumbH)))*2) / 2)
	grabTop := max(float32(0), top-4)
	grabH := min(trackH-grabTop, h+8)
	downTop := grabTop + grabH
	downH := trackH - downTop
	return overlayBarMetrics{
		viewH: viewH, trackH: trackH, thumbTop: top, thumbH: h, travel: travel,
		grabTop: grabTop, grabH: grabH, downTop: downTop, downH: downH,
		hasUp: grabTop >= 8, hasDown: downH >= 8,
	}
}

func fallbackGetter[T any](fn func() T, v T) func() T {
	if fn != nil {
		return fn
	}
	return func() T { return v }
}
