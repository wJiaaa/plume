// table_scroll.go 提供横向溢出容器底边的 4px→6px 悬停加宽拖拽横滚滑块（表格与代码块共用）。
package table

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

const scrollThumbDurationBase = 200 * time.Millisecond

var (
	scrollThumbEaseOut  = ui.CubicBezier(0.22, 1, 0.36, 1)
	hThumbGrabBaseStyle = s.Of(s.Position(s.Absolute), s.Bottom(0), s.Height(14), s.ZIndex(20))
	hThumbPillBaseStyle = s.Of(s.Position(s.Absolute), s.Left(4))
)

type hScrollMetrics struct {
	valid  bool
	left   float32
	thumbW float32
	travel float32
	maxX   float32
}

func computeHScrollMetrics(viewW, contentW, curX, maxX float32) hScrollMetrics {
	if maxX <= 1 && contentW > viewW+1 {
		maxX = contentW - viewW
	}
	if viewW <= 16 || maxX <= 1 {
		return hScrollMetrics{}
	}
	const inset float32 = 4
	trackW := max(float32(0), viewW-2*inset)
	if trackW <= 0 {
		return hScrollMetrics{}
	}
	thumbW := min(trackW, max(float32(28), viewW/(maxX+viewW)*trackW))
	travel := max(float32(0), trackW-thumbW)
	left := inset + travel*min(float32(1), max(float32(0), curX/maxX))
	return hScrollMetrics{valid: true, left: left, thumbW: thumbW, travel: travel, maxX: maxX}
}

func readFloat32Val[V layout.Float32Value](v V) func() float32 {
	switch x := any(v).(type) {
	case float32:
		return func() float32 { return x }
	case func() float32:
		if x == nil {
			return func() float32 { return 0 }
		}
		return x
	case *ui.Signal[float32]:
		return x.Get
	case *ui.Memo[float32]:
		return x.Get
	default:
		return func() float32 { return 0 }
	}
}

func readBoolVal[V ui.BoolValue](v V) func() bool {
	switch x := any(v).(type) {
	case bool:
		return func() bool { return x }
	case func() bool:
		if x == nil {
			return func() bool { return false }
		}
		return x
	case *ui.Signal[bool]:
		return x.Get
	case *ui.Memo[bool]:
		return x.Get
	case *ui.Async[bool]:
		return x.Get
	default:
		return func() bool { return false }
	}
}

// HorizontalScrollThumb 在横向溢出的容器底边自绘 4px 细横滚滑块：
// 悬停容器淡入，悬停滑块或拖动时加深并加宽至 6px，支持直接拖拽水平滚动。
func HorizontalScrollThumb[V layout.Float32Value, C layout.Float32Value, H ui.BoolValue](
	key string, st *ui.ScrollState, viewW V, contentW C, hostHovered H, reduced bool,
) {
	if st == nil {
		return
	}
	r := theme.Reader()
	themeReduced := theme.ReducedOf(r)
	reducedFn := func() bool { return reduced || themeReduced() }
	readViewW := readFloat32Val(viewW)
	readContentW := readFloat32Val(contentW)
	readHostHov := readBoolVal(hostHovered)

	metrics := ui.NewMemo(func() hScrollMetrics {
		return computeHScrollMetrics(readViewW(), readContentW(), st.X(), st.MaxX())
	})

	ui.Show(func() bool { return metrics.Get().valid }, func() {
		hoveredSig := ui.NewSignal(false)
		draggingSig := ui.NewSignal(false)

		opacityAnim := theme.AnimateToOrJump(func() float32 {
			if hoveredSig.Get() || draggingSig.Get() {
				return 0.85
			}
			if readHostHov() {
				return 0.50
			}
			return 0
		}, ui.Animation{Duration: scrollThumbDurationBase, Ease: scrollThumbEaseOut, NonMotion: true}, reducedFn)

		heightAnim := theme.AnimateToOrJump(func() float32 {
			if hoveredSig.Get() || draggingSig.Get() {
				return 6
			}
			return 4
		}, ui.Animation{Duration: motion.DurationInstant, Ease: scrollThumbEaseOut}, reducedFn)

		var dragStartWinX, dragStartX, dragStartTravel, dragStartMaxX float32
		grab := applyKey(ui.Box(), key).Style(
			hThumbGrabBaseStyle,
			s.Left(func() s.Length { return s.Offset(metrics.Get().left - 4) }),
			s.Width(func() s.Length { return s.Px(metrics.Get().thumbW + 8) }),
		).IgnoreInput(func() bool {
			return !draggingSig.Get() && !readHostHov() && opacityAnim.Get() <= 0.05
		}).OnHover(hoveredSig.Set).OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 {
					return
				}
				m := metrics.Peek()
				dragStartWinX = ev.Window.X
				dragStartX = ui.Untrack(st.X)
				dragStartTravel = m.travel
				dragStartMaxX = m.maxX
				draggingSig.Set(true)
			case ui.PointerMove:
				if !draggingSig.Peek() || dragStartTravel <= 0 {
					return
				}
				maxX := ui.Untrack(st.MaxX)
				if maxX <= 1 {
					maxX = dragStartMaxX
				}
				dx := ev.Window.X - dragStartWinX
				nextX := min(maxX, max(float32(0), dragStartX+dx*maxX/dragStartTravel))
				st.ScrollTo(nextX, ui.Untrack(st.Y))
			case ui.PointerRelease, ui.PointerCancel:
				if draggingSig.Peek() {
					draggingSig.Set(false)
				}
			}
		})

		grab.Children(func() {
			ui.Box().Style(
				hThumbPillBaseStyle,
				s.Bottom(func() s.Length { return s.Offset(2 - (heightAnim.Get()-4)/2) }),
				s.Width(func() s.Length { return s.Px(metrics.Get().thumbW) }),
				s.Height(func() s.Length { return s.Px(heightAnim.Get()) }),
				s.Radius(func() float32 { return heightAnim.Get() / 2 }),
				s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
				ui.LiveOpacity(opacityAnim),
			).IgnoreInput(true)
		})
	})
}
