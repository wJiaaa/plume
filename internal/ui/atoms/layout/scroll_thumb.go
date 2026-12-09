// scroll_thumb.go 提供全站独立、视觉与交互完全统一的 macOS 风格 Overlay 滚动条与滚动块组件：
// 支持滚动活跃淡入、静止自动淡出、右缘无拦截唤醒（不可见时零吞点击、零打断内容悬停）、
// 悬停 4px→6px 平滑加宽、跟手拖拽、轨道上下点击翻页及越界橡皮筋弹性缩条。
package layout

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/tokens/theme"
)

const (
	overlayBarHoldDuration  = 800 * time.Millisecond
	overlayBarHitWidth      = float32(10)
	overlayBarWakeWidth     = float32(10)
	overlayBarRestWidth     = float32(4)
	overlayBarHoverWidth    = float32(6)
	overlayBarMinThumb      = float32(28)
	overlayBarMinSquish     = float32(18)
	overlayBarPageJumpRatio = float32(0.85)
)

// OverlayScrollbarSpec 描述独立竖向 Overlay 滚动条与滚动块组件的全部外观与联动参数。
type OverlayScrollbarSpec struct {
	Key             string
	State           *ui.ScrollState
	ScrollElement   ui.Element     // 可选滚动容器元素，供拖拽滑块时同步触发立即滚动
	ViewHeight      float32        // 静态视口高度（当 ViewHeightFunc 为 nil 时使用）
	ViewHeightFunc  func() float32 // 可选响应式视口高度
	Overscroll      float32        // 静态越界位移（当 OverscrollFunc 为 nil 时使用）
	OverscrollFunc  func() float32 // 可选响应式越界位移
	HostHovered     bool           // 静态宿主悬停（当 HostHoveredFunc 为 nil 时使用）
	HostHoveredFunc func() bool    // 可选响应式宿主悬停状态
	EdgeHovered     bool           // 静态右缘热区悬停（当 EdgeHoveredFunc 为 nil 时使用）
	EdgeHoveredFunc func() bool    // 可选响应式右缘热区悬停状态
	Reduced         bool
	ReducedFn       func() bool // 可选实时减弱动态效果读取器
	TopInset        float32
	BottomInset     float32
	RightInset      float32
	AlwaysShow      bool
	ShowOnHover     bool
	OnUserDrag      func()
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

func fallbackGetter[T any](fn func() T, v T) func() T {
	if fn != nil {
		return fn
	}
	return func() T { return v }
}

// OverlayScrollbar 在滚动容器外层绘制独立的跨端统一 Overlay 滚动条与滚动块组件。
// 遵循 macOS AppKit NSScrollerStyleOverlay 交互：隐身及非右缘悬停时 100% PassThrough/IgnoreInput，绝不吞右侧按钮点击或打断悬停。
func OverlayScrollbar(spec OverlayScrollbarSpec) {
	st := spec.State
	if st == nil {
		return
	}
	c := ui.Current()
	topInset := max(float32(0), spec.TopInset)
	bottomInset := max(float32(0), spec.BottomInset)
	rightInset := spec.RightInset
	if rightInset <= 0 {
		rightInset = 2
	}
	barKey := spec.Key
	if barKey == "" {
		barKey = "plume-overlay-scrollbar"
	}
	palReader := theme.Reader()
	themeReduced := theme.ReducedOf(palReader)
	reducedFn := func() bool {
		return spec.Reduced || (spec.ReducedFn != nil && spec.ReducedFn()) || themeReduced()
	}

	readViewH := fallbackGetter(spec.ViewHeightFunc, spec.ViewHeight)
	readOverscroll := fallbackGetter(spec.OverscrollFunc, spec.Overscroll)
	readHostHov := fallbackGetter(spec.HostHoveredFunc, spec.HostHovered)
	readEdgeHot := fallbackGetter(spec.EdgeHoveredFunc, spec.EdgeHovered)

	hasOverflow := ui.NewMemo(func() bool {
		vh := readViewH()
		return st.MaxY() > 1 && vh-topInset-bottomInset > overlayBarMinSquish+4
	})

	ui.Show(hasOverflow, func() {
		activeSig := ui.NewSignal(false)
		draggingSig := ui.NewSignal(false)
		zoneHoveredSig := ui.NewSignal(false)

		var cancelHold func()
		stopHold := func() {
			if cancelHold != nil {
				cancelHold()
				cancelHold = nil
			}
		}
		ui.OnCleanup(stopHold)
		bumpActive := func() {
			activeSig.Set(true)
			stopHold()
			cancelHold = c.After(overlayBarHoldDuration, func() {
				cancelHold = nil
				activeSig.Set(false)
			})
		}

		// 监听滚动偏移与越界变化：发生真实移动时唤醒滚动条并在 800ms 静止后自动淡出。
		hasLastY := false
		lastY := float32(0)
		type scrollSample struct{ y, over float32 }
		ui.Watch(func() scrollSample {
			return scrollSample{y: st.Y(), over: readOverscroll()}
		}, func(cur, _ scrollSample) {
			if !hasLastY {
				hasLastY = true
				lastY = cur.y
			} else if abs32(cur.y-lastY) > 0.25 {
				lastY = cur.y
				bumpActive()
			}
			if abs32(cur.over) >= 0.5 {
				bumpActive()
			}
		})

		metrics := ui.NewMemo(func() overlayBarMetrics {
			return computeOverlayBarMetrics(readViewH(), topInset, bottomInset, st.Y(), st.MaxY(), readOverscroll())
		})

		targetOpacityFn := func() float32 {
			dm := palReader.Get().DarkMix
			switch {
			case draggingSig.Get():
				return theme.Lerp(0.74, 0.82, dm)
			case readEdgeHot() || zoneHoveredSig.Get():
				return theme.Lerp(0.60, 0.68, dm)
			case activeSig.Get() || spec.AlwaysShow:
				return theme.Lerp(0.36, 0.44, dm)
			case spec.ShowOnHover && readHostHov():
				return theme.Lerp(0.28, 0.36, dm)
			default:
				return 0
			}
		}

		initOp := ui.Untrack(targetOpacityFn)
		opacityAnim := ui.NewAnimated(initOp, ui.Animation{Duration: 150 * time.Millisecond, Ease: easeOut, NonMotion: true})
		ui.Watch(targetOpacityFn, func(target, _ float32) {
			dur := 150 * time.Millisecond
			if target == 0 {
				dur = 280 * time.Millisecond
			}
			theme.JumpOrAnimate(opacityAnim, target, ui.Animation{Duration: dur, Ease: easeOut, NonMotion: true}, ui.Untrack(reducedFn))
		})

		trackAlphaAnim := theme.AnimateToOrJump(func() float32 {
			dm := palReader.Get().DarkMix
			switch {
			case draggingSig.Get():
				return theme.Lerp(0.05, 0.08, dm)
			case readEdgeHot() || zoneHoveredSig.Get():
				return theme.Lerp(0.04, 0.06, dm)
			default:
				return 0
			}
		}, ui.Animation{Duration: 150 * time.Millisecond, Ease: easeOut, NonMotion: true}, reducedFn)

		widthAnim := theme.AnimateToOrJump(func() float32 {
			if draggingSig.Get() || readEdgeHot() || zoneHoveredSig.Get() {
				return overlayBarHoverWidth
			}
			return overlayBarRestWidth
		}, ui.Animation{Duration: motion.DurationInstant, Ease: easeOut}, reducedFn)

		// 仅当滑块已真正淡入可见（>12%）且指针位于右缘（或常驻/拖拽中）时才挂载交互热区，
		// 隐藏期 100% PassThrough 杜绝吞右侧按钮点击。
		interactive := ui.NewMemo(func() bool {
			return draggingSig.Get() || (opacityAnim.Get() > 0.12 && (readEdgeHot() || spec.AlwaysShow))
		})

		jumpScrollY := func(target float32) {
			curX := ui.Untrack(st.X)
			if spec.ScrollElement.Valid() {
				spec.ScrollElement.ScrollTo(curX, target)
			}
			st.ScrollTo(curX, target)
			lastY = target
		}

		pageJump := func(dir float32) {
			m := metrics.Peek()
			maxY := ui.Untrack(st.MaxY)
			curY := ui.Untrack(st.Y)
			curX := ui.Untrack(st.X)
			pageStep := max(float32(48), m.viewH*overlayBarPageJumpRatio)
			target := min(maxY, max(float32(0), curY+dir*pageStep))
			if spec.OnUserDrag != nil {
				spec.OnUserDrag()
			}
			if ui.Untrack(reducedFn) {
				jumpScrollY(target)
			} else {
				st.ScrollTo(curX, target, ui.Animation{Duration: 220 * time.Millisecond, Ease: easeOut})
			}
			bumpActive()
		}

		track := ui.Box().Key(barKey+"-track").PassThrough(true).Style(
			s.Position(s.Absolute),
			s.Top(topInset), s.Right(0),
			s.Width(overlayBarHitWidth),
			s.Height(func() s.Length { return s.Px(metrics.Get().trackH) }),
			s.ZIndex(25),
		)

		track.Children(func() {
			ui.Show(interactive, func() {
				var upHov, downHov, grabHov bool
				syncZoneHov := func() { zoneHoveredSig.Set(upHov || downHov || grabHov) }
				ui.OnCleanup(func() {
					if zoneHoveredSig.Peek() {
						zoneHoveredSig.Set(false)
					}
				})

				ui.Show(func() bool { return metrics.Get().hasUp }, func() {
					ui.Box().Key(barKey+"-up").Style(
						s.Position(s.Absolute), s.Top(0), s.Right(0), s.Width(overlayBarHitWidth),
						s.Height(func() s.Length { return s.Px(metrics.Get().grabTop) }), s.ZIndex(1),
					).OnHover(func(in bool) {
						upHov = in
						syncZoneHov()
					}).OnClick(func() {
						if !draggingSig.Peek() {
							pageJump(-1)
						}
					})
				})

				ui.Show(func() bool { return metrics.Get().hasDown }, func() {
					ui.Box().Key(barKey+"-down").Style(
						s.Position(s.Absolute),
						s.Top(func() s.Length { return s.Px(metrics.Get().downTop) }), s.Right(0), s.Width(overlayBarHitWidth),
						s.Height(func() s.Length { return s.Px(metrics.Get().downH) }), s.ZIndex(1),
					).OnHover(func(in bool) {
						downHov = in
						syncZoneHov()
					}).OnClick(func() {
						if !draggingSig.Peek() {
							pageJump(1)
						}
					})
				})

				var dragStartWinY, dragStartY, dragStartTravel float32
				ui.Box().Key(barKey+"-grab").Style(
					s.Position(s.Absolute),
					s.Top(func() s.Length { return s.Px(metrics.Get().grabTop) }), s.Right(0), s.Width(overlayBarHitWidth),
					s.Height(func() s.Length { return s.Px(metrics.Get().grabH) }), s.ZIndex(2),
				).OnHover(func(in bool) {
					grabHov = in
					syncZoneHov()
				}).OnPointer(func(ev ui.PointerEvent) {
					switch ev.Kind {
					case ui.PointerPress:
						if ev.Button != 0 {
							return
						}
						draggingSig.Set(true)
						dragStartWinY = ev.Window.Y
						dragStartY = ui.Untrack(st.Y)
						dragStartTravel = metrics.Peek().travel
						bumpActive()
					case ui.PointerMove:
						if !draggingSig.Peek() || dragStartTravel <= 0 {
							return
						}
						dy := ev.Window.Y - dragStartWinY
						maxY := ui.Untrack(st.MaxY)
						nextY := min(maxY, max(float32(0), dragStartY+dy*maxY/dragStartTravel))
						jumpScrollY(nextY)
						if spec.OnUserDrag != nil {
							spec.OnUserDrag()
						}
						bumpActive()
					case ui.PointerRelease, ui.PointerCancel:
						if draggingSig.Peek() {
							draggingSig.Set(false)
							bumpActive()
						}
					}
				})
			})

			ui.Show(func() bool { return trackAlphaAnim.Get() > 0.002 }, func() {
				slotW := overlayBarHoverWidth + 2
				ui.Box().Key(barKey+"-slot").Style(
					s.Position(s.Absolute),
					s.Top(2),
					s.Right(max(float32(0), rightInset-1)),
					s.Width(slotW),
					s.Height(func() s.Length { return s.Px(max(float32(0), metrics.Get().trackH-4)) }),
					s.Radius(slotW/2),
					s.Background(func() s.Color { return palReader.Get().Ink.Alpha(trackAlphaAnim.Get()) }),
					s.ZIndex(0),
				).IgnoreInput(true)
			})

			ui.Show(func() bool {
				m := metrics.Get()
				h := min(m.thumbH, max(float32(0), m.trackH-m.thumbTop))
				return opacityAnim.Get() > 0.005 && h > 1
			}, func() {
				ui.Box().Key(barKey+"-pill").Style(
					s.Position(s.Absolute),
					s.Top(func() s.Length { return s.Px(metrics.Get().thumbTop) }),
					s.Right(rightInset),
					s.Width(func() s.Length { return s.Px(widthAnim.Get()) }),
					s.Height(func() s.Length {
						m := metrics.Get()
						return s.Px(min(m.thumbH, max(float32(0), m.trackH-m.thumbTop)))
					}),
					s.Radius(func() float32 { return widthAnim.Get() / 2 }),
					s.Background(func() s.Color {
						cur := palReader.Get()
						col := cur.InkMuted
						if draggingSig.Get() {
							col = cur.Ink
						}
						return col.Alpha(opacityAnim.Get())
					}),
					s.ZIndex(3),
				).IgnoreInput(true)
			})
		})
	})
}
