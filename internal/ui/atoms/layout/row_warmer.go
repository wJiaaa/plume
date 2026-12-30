// row_warmer.go 让变高长列表趁空闲提前搭好视口附近的行并保留下来：滚动时不再临时搭建重内容，行高提前量准，滚动条和画面都不跳。
package layout

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	rowWarmQuiet  = 240 * time.Millisecond // 停下多久后才开始提前搭建
	rowWarmStep   = 32 * time.Millisecond  // 相邻两行的搭建间隔，中间留出空帧响应输入
	rowWarmReach  = 60                     // 视口两侧各提前搭建的行数上限
	rowWarmBeside = 2                      // 与列表默认 Overscan 一致，这些行已经建好
)

// RowWarmerSpec 描述提前搭建所需的列表信息；所有函数都在主线程调用。
type RowWarmerSpec[T any, K comparable] struct {
	List   *ui.ListElement[T, K]
	Scroll *ui.ScrollState // 列表的滚动位置，用来判断用户是否正在滚动
	Items  func() []T
	Key    func(T) K
	Hold   func(T) bool // 建好后是否一直保留；返回 false 的行只量一次高度
	Idle   func() bool  // 响应式读取：此刻没有拖动或流式输出；滚动由 Scroll 判断
	More   func() bool  // 可选：附近的行都已搭好时载入更多行，报告是否载入了
}

// RowWarmer 记录哪些行已搭好；列表按它给出的下标保留视口外的行。仅在主线程访问。
type RowWarmer[T any, K comparable] struct {
	spec    RowWarmerSpec[T, K]
	c       *ui.Context
	warm    map[K]bool
	measure int // 本次排版只为量高度而搭建的行，-1 表示没有
	kept    []int
	cancel  func()
	width   float32
	movedAt time.Time // 用户最近一次滚动的时刻
}

// NewRowWarmer 为列表接上提前搭建，须在列表所在组件的构建期调用。
func NewRowWarmer[T any, K comparable](spec RowWarmerSpec[T, K]) *RowWarmer[T, K] {
	w := &RowWarmer[T, K]{spec: spec, c: ui.Current(), warm: map[K]bool{}, measure: -1}
	spec.List.Keep(w.rows)
	type phase struct {
		idle  bool
		count int
	}
	ui.Watch(func() phase { return phase{idle: spec.Idle(), count: len(spec.Items())} }, func(cur, _ phase) {
		w.stop()
		w.forgetGone()
		if cur.idle {
			w.schedule(rowWarmQuiet)
		}
	})
	// ScrollState.Scrolling 只认程序发起的滚动动画，滚轮和触控板要看位置：上方的行量准后 Y 与 MaxY 同步变化，
	// 其余的 Y 变化都是有人在滚。
	type place struct{ y, maxY float32 }
	ui.Watch(func() place { return place{y: spec.Scroll.Y(), maxY: spec.Scroll.MaxY()} }, func(cur, prev place) {
		const still = 0.5
		dy, grew := float64(cur.y-prev.y), float64(cur.maxY-prev.maxY)
		if math.Abs(dy) > still && math.Abs(dy-grew) > still {
			w.movedAt = w.c.Now()
			// 上一轮预搭跑完后 cancel 为空，滚动进入新视口时须重新预约停稳后的预搭。
			if w.cancel == nil && ui.Untrack(w.spec.Idle) {
				w.schedule(rowWarmQuiet)
			}
		}
	})
	ui.OnCleanup(w.stop)
	return w
}

// OnWidth 在列表宽度变化时放开视口外的行（尚未建立时忽略）：拖动窗口时只重排看得见的内容，停下后再重新搭好。
func (w *RowWarmer[T, K]) OnWidth(width float32) {
	if w == nil || width == w.width {
		return
	}
	first := w.width == 0
	w.width = width
	if first {
		return
	}
	clear(w.warm)
	w.measure = -1
	w.stop()
	if ui.Untrack(w.spec.Idle) {
		w.schedule(rowWarmQuiet)
	}
}

func (w *RowWarmer[T, K]) stop() {
	if w.cancel != nil {
		w.cancel()
		w.cancel = nil
	}
}

func (w *RowWarmer[T, K]) schedule(after time.Duration) {
	w.cancel = w.c.After(after, func() {
		w.cancel = nil
		if quiet := w.c.Now().Sub(w.movedAt); quiet < rowWarmQuiet {
			w.schedule(rowWarmQuiet - quiet)
			return
		}
		if w.next() {
			w.schedule(rowWarmStep)
		}
	})
}

// forgetGone 忘掉已移出列表的行；它们以后随历史载回时逐行重新搭建，不会在同一帧里一次建完。
func (w *RowWarmer[T, K]) forgetGone() {
	w.measure = -1
	left := make(map[K]bool, len(w.warm))
	for _, it := range ui.Untrack(w.spec.Items) {
		if key := w.spec.Key(it); w.warm[key] {
			left[key] = true
		}
	}
	w.warm = left
}

// next 搭好离视口最近的一行，报告是否还有剩余；优先往上，因为对话停在底部时用户只会往上翻。
func (w *RowWarmer[T, K]) next() bool {
	w.measure = -1
	items := ui.Untrack(w.spec.Items)
	first, last := w.spec.List.Visible()
	if !w.spec.List.Valid() || last <= first {
		return false
	}
	try := func(i int) bool {
		if i < 0 || i >= len(items) || w.warm[w.spec.Key(items[i])] {
			return false
		}
		w.warm[w.spec.Key(items[i])] = true
		if !w.spec.Hold(items[i]) {
			w.measure = i
		}
		// 重新登记同一函数只为请求一次排版；HoldPlace 也能请求，但会打断贴底跟随。
		w.spec.List.Keep(w.rows)
		return true
	}
	for d := 1; d <= rowWarmReach; d++ {
		if try(first-d) || try(last-1+d) {
			return true
		}
	}
	if w.spec.More != nil && first < rowWarmReach {
		// 载入后行数变化会重新安排搭建，这里不必续约。
		w.spec.More()
	}
	return false
}

// rows 返回此刻要保留的行；列表每次排版时调用。看见过的行一并保留，滚回来不必重建。
func (w *RowWarmer[T, K]) rows() []int {
	items := ui.Untrack(w.spec.Items)
	first, last := w.spec.List.Visible()
	w.kept = w.kept[:0]
	for i := max(0, first-rowWarmReach); i < min(len(items), last+rowWarmReach); i++ {
		key := w.spec.Key(items[i])
		if i >= first-rowWarmBeside && i < last+rowWarmBeside {
			w.warm[key] = true
		}
		if i == w.measure || w.warm[key] && w.spec.Hold(items[i]) {
			w.kept = append(w.kept, i)
		}
	}
	return w.kept
}

// WholePixelPad 在一行刚搭好时量出它的高度，返回补成整像素还差多少，由调用方加在行底。
// 列表按视口上方各行高度之和对齐像素，提前搭好的行若带小数，看得见的文字会跟着挪一个像素。
func WholePixelPad(row ui.Element, width float32) float32 {
	c := ui.Current()
	scale := ui.Untrack(func() float32 { return c.Scale().Get() * c.Zoom() })
	if width <= 0 || scale <= 0 {
		return 0
	}
	const tolerance = 0.01 // 排版的浮点误差，不当成零头
	_, h := row.MeasureWithin(width, math.MaxFloat32)
	px := float64(h * scale)
	if px-math.Floor(px) < tolerance {
		return 0
	}
	return float32(math.Ceil(px-tolerance)-px) / scale
}
