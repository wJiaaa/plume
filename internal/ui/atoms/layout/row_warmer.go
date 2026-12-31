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
	rowWarmReach  = 60                     // 视口两侧各提前预量高度的行数上限
	rowHoldReach  = 24                     // 视口两侧各常驻保留挂载的行数上限，控制离屏子树内存占用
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

// RowWarmer 记录哪些行已搭好或已量过高度；列表按它给出的下标保留视口外的行。仅在主线程访问。
type RowWarmer[T any, K comparable] struct {
	spec     RowWarmerSpec[T, K]
	c        *ui.Context
	hidden   ui.Reader[bool]
	warm     map[K]bool // 当前落在常驻窗口内且保持挂载的行
	measured map[K]bool // 当前宽度下已完成真实高度测量的行
	measure  int        // 本次排版只为量高度而搭建的行，-1 表示没有
	kept     []int
	lastLo   int
	lastHi   int
	cancel   func()
	width    float32
	movedAt  time.Time // 用户最近一次滚动的时刻
}

// NewRowWarmer 为列表接上提前搭建，须在列表所在组件的构建期调用。
func NewRowWarmer[T any, K comparable](spec RowWarmerSpec[T, K]) *RowWarmer[T, K] {
	c := ui.Current()
	w := &RowWarmer[T, K]{
		spec:     spec,
		c:        c,
		hidden:   c.WindowHidden(),
		warm:     map[K]bool{},
		measured: map[K]bool{},
		measure:  -1,
		lastLo:   -1,
		lastHi:   -1,
	}
	spec.List.Keep(w.rows)
	type phase struct {
		idle   bool
		hidden bool
		count  int
	}
	ui.Watch(func() phase {
		return phase{idle: spec.Idle(), hidden: w.hidden.Get(), count: len(spec.Items())}
	}, func(cur, _ phase) {
		w.stop()
		if cur.hidden {
			// 窗口隐藏时释放全部离屏常驻行，让 MyGo 卸载离屏子树并释放内存；恢复显示后再按空闲节拍渐进预搭。
			clear(w.warm)
			w.measure = -1
			w.lastLo, w.lastHi = -1, -1
			if spec.List.Valid() {
				spec.List.Keep(w.rows)
			}
			return
		}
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
			if w.cancel == nil && ui.Untrack(w.spec.Idle) && !w.hidden.Peek() {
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
	clear(w.measured)
	w.measure = -1
	w.lastLo, w.lastHi = -1, -1
	w.stop()
	if ui.Untrack(w.spec.Idle) && !w.hidden.Peek() {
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
	leftWarm := make(map[K]bool, len(w.warm))
	leftMeasured := make(map[K]bool, len(w.measured))
	for _, it := range ui.Untrack(w.spec.Items) {
		key := w.spec.Key(it)
		if w.warm[key] {
			leftWarm[key] = true
		}
		if w.measured[key] {
			leftMeasured[key] = true
		}
	}
	w.warm = leftWarm
	w.measured = leftMeasured
}

// next 搭好离视口最近的一行，报告是否还有剩余；优先往上，因为对话停在底部时用户只会往上翻。
// 常驻窗口（rowHoldReach）内按 Hold 决定保留或单帧测高；超出常驻窗口但在 rowWarmReach 内仅单帧量高度后即卸载。
func (w *RowWarmer[T, K]) next() bool {
	prevMeasure := w.measure
	w.measure = -1
	if w.hidden != nil && w.hidden.Peek() {
		return false
	}
	items := ui.Untrack(w.spec.Items)
	first, last := w.spec.List.Visible()
	if !w.spec.List.Valid() || last <= first {
		return false
	}
	tryHold := func(i int) bool {
		if i < 0 || i >= len(items) {
			return false
		}
		key := w.spec.Key(items[i])
		if !w.spec.Hold(items[i]) {
			if w.measured[key] {
				return false
			}
			w.measured[key] = true
			w.measure = i
			w.spec.List.Keep(w.rows)
			return true
		}
		if w.warm[key] {
			return false
		}
		w.warm[key] = true
		w.measured[key] = true
		// 重新登记同一函数只为请求一次排版；HoldPlace 也能请求，但会打断贴底跟随。
		w.spec.List.Keep(w.rows)
		return true
	}
	tryMeasure := func(i int) bool {
		if i < 0 || i >= len(items) {
			return false
		}
		key := w.spec.Key(items[i])
		if w.measured[key] {
			return false
		}
		w.measured[key] = true
		w.measure = i
		w.spec.List.Keep(w.rows)
		return true
	}
	for d := 1; d <= rowHoldReach; d++ {
		if tryHold(first-d) || tryHold(last-1+d) {
			return true
		}
	}
	for d := rowHoldReach + 1; d <= rowWarmReach; d++ {
		if tryMeasure(first-d) || tryMeasure(last-1+d) {
			return true
		}
	}
	if w.spec.More != nil && first < rowWarmReach {
		// 载入后行数变化会重新安排搭建，这里不必续约。
		w.spec.More()
	}
	if prevMeasure >= 0 {
		// 上一拍仅为了测高临时挂载的行已无新行接替，请求一次排版及时卸载。
		w.spec.List.Keep(w.rows)
	}
	return false
}

// rows 返回此刻要保留的行；列表每次排版时调用。仅在 rowHoldReach 内常驻离屏行，窗口隐藏时全部释放。
func (w *RowWarmer[T, K]) rows() []int {
	w.kept = w.kept[:0]
	if w.hidden != nil && w.hidden.Peek() {
		return w.kept
	}
	items := ui.Untrack(w.spec.Items)
	first, last := w.spec.List.Visible()
	lo := max(0, first-rowHoldReach)
	hi := min(len(items), last+rowHoldReach)
	for i := lo; i < hi; i++ {
		key := w.spec.Key(items[i])
		if i >= first-rowWarmBeside && i < last+rowWarmBeside {
			w.warm[key] = true
			w.measured[key] = true
		}
		if i == w.measure || (w.warm[key] && w.spec.Hold(items[i])) {
			w.kept = append(w.kept, i)
		}
	}
	if w.measure >= 0 && w.measure < len(items) && (w.measure < lo || w.measure >= hi) {
		w.kept = append(w.kept, w.measure)
	}
	// 视口常驻区间移动后清理已滑出的 warm 键，避免滚回时在一帧内批量重搭历史行。
	if (lo != w.lastLo || hi != w.lastHi) && len(w.warm) > 0 {
		w.lastLo, w.lastHi = lo, hi
		inWindow := make(map[K]bool, min(len(w.warm), hi-lo))
		for i := lo; i < hi; i++ {
			if key := w.spec.Key(items[i]); w.warm[key] {
				inWindow[key] = true
			}
		}
		w.warm = inWindow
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
	_, h := row.MeasureWithin(width, math.MaxFloat32)
	return wholePixelPadForHeight(h, scale)
}

func wholePixelPadForHeight(h, scale float32) float32 {
	if scale <= 0 {
		return 0
	}
	const tolerance = 0.01 // 排版的浮点误差，不当成零头
	px := float64(h * scale)
	if px-math.Floor(px) < tolerance {
		return 0
	}
	return float32(math.Ceil(px-tolerance)-px) / scale
}

// WholePixelPadSignal 为列表行维护随宽度与缩放倍率动态重算的整像素底补信号，
// 首次挂载时同步量算初值，后续宽/缩放变化时按当前内容净高重算，避免拖拽改宽或跨屏缩放后残余小数像素抖动。
func WholePixelPadSignal(row ui.Element, readWidth func() float32) *ui.Signal[float32] {
	c := ui.Current()
	initW := float32(0)
	if readWidth != nil {
		initW = ui.Untrack(readWidth)
	}
	padSig := ui.NewSignal(WholePixelPad(row, initW))
	if c == nil || readWidth == nil {
		return padSig
	}
	first := true
	ui.Watch(func() [2]float32 {
		return [2]float32{readWidth(), c.Scale().Get() * c.Zoom()}
	}, func(cur, _ [2]float32) {
		if first {
			first = false
			return
		}
		if !row.Valid() {
			return
		}
		w, scale := cur[0], cur[1]
		if w <= 0 || scale <= 0 {
			padSig.Set(0)
			return
		}
		prevPad := padSig.Peek()
		_, totalH := row.MeasureWithin(w, math.MaxFloat32)
		naturalH := totalH - prevPad
		if naturalH < 0 {
			naturalH = totalH
		}
		nextPad := wholePixelPadForHeight(naturalH, scale)
		if math.Abs(float64(nextPad-prevPad)) > 0.001 {
			padSig.Set(nextPad)
		}
	})
	return padSig
}
