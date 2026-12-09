// scroll_gesture.go 定义滚动手势阶段领域类型、全局只读解析器注册点，以及虚拟列表方向一致滑块稳定器，
// 在 L2 原子层内实现零平台依赖的「触控板手势回弹 / 鼠标滚轮零回弹」与跨未测量行滑块零反跳判定。
package layout

import (
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
)

// ScrollPhase 对应操作系统原生触控手势阶段位掩码（与 macOS AppKit NSEventPhase 对齐）。
type ScrollPhase uint32

const (
	ScrollPhaseNone       ScrollPhase = 0
	ScrollPhaseBegan      ScrollPhase = 1 << 0
	ScrollPhaseStationary ScrollPhase = 1 << 1
	ScrollPhaseChanged    ScrollPhase = 1 << 2
	ScrollPhaseEnded      ScrollPhase = 1 << 3
	ScrollPhaseCancelled  ScrollPhase = 1 << 4
	ScrollPhaseMayBegin   ScrollPhase = 1 << 5
)

// Active 返回是否处于手指仍在触控板上的活跃触摸阶段。
func (p ScrollPhase) Active() bool {
	return p&(ScrollPhaseBegan|ScrollPhaseStationary|ScrollPhaseChanged|ScrollPhaseMayBegin) != 0
}

// Ended 返回是否收到明确的手指抬起或手势取消阶段。
func (p ScrollPhase) Ended() bool {
	return p&(ScrollPhaseEnded|ScrollPhaseCancelled) != 0
}

// ScrollGestureInfo 描述当前 ScrollEvent 对应的底层设备手势语义。
type ScrollGestureInfo struct {
	Known            bool        // OS 监听器是否命中本笔事件；false 表示无头测试或非 macOS 回退路径
	Precise          bool        // 是否为像素级连续滚动（hasPreciseScrollingDeltas）
	Phase            ScrollPhase // 手指直接接触触控板的阶段
	MomentumPhase    ScrollPhase // 抬手后的系统惯性阶段
	RealTouchGesture bool        // 本波手势是否由真实手指触摸阶段（Phase != 0）发起
}

// AllowsBounce 判断本笔滚动是否允许触发边界橡皮筋回弹：
//   - 当 OS 监听器命中（Known=true）时，严格对齐 macOS NSScrollView 标准：
//     仅真实触控板手势（Precise && RealTouchGesture && (Phase!=0 || MomentumPhase!=0)）允许回弹；
//     普通滚轮鼠标、Logi Options+/Mos/LinearMouse 平滑滚轮鼠标（Phase=0 && MomentumPhase=0）
//     以及仅伪造 MomentumPhase 却从未发送触摸 Phase 的鼠标驱动一律禁止回弹。
//   - 当未安装 OS 监听器（Known=false，如无头单测或非 macOS 平台）时，回退至 ev.Precise。
func (g ScrollGestureInfo) AllowsBounce(ev ui.ScrollEvent) bool {
	if !g.Known {
		return ev.Precise
	}
	if !ev.Precise || !g.RealTouchGesture {
		return false
	}
	return g.Phase != ScrollPhaseNone || g.MomentumPhase != ScrollPhaseNone
}

// IsTouchEnded 返回本笔事件是否为触控板手指刚抬起（无惯性）的明确结束信号。
func (g ScrollGestureInfo) IsTouchEnded() bool {
	return g.Known && g.Phase.Ended() && g.MomentumPhase == ScrollPhaseNone
}

// IsMomentum 返回本笔事件是否处于系统惯性滑行阶段。
func (g ScrollGestureInfo) IsMomentum(ev ui.ScrollEvent) bool {
	if g.Known {
		return g.MomentumPhase != ScrollPhaseNone
	}
	return ev.Momentum
}

// ScrollGestureResolver 根据当前 ScrollEvent 查询操作系统原生滚动手势元数据。
type ScrollGestureResolver func(ev ui.ScrollEvent) ScrollGestureInfo

var scrollGestureResolver atomic.Pointer[ScrollGestureResolver]

// SetScrollGestureResolver 注册全局只读滚动手势解析器并返回恢复函数（并发安全）。
func SetScrollGestureResolver(fn ScrollGestureResolver) (restore func()) {
	var next *ScrollGestureResolver
	if fn != nil {
		f := fn
		next = &f
	}
	prev := scrollGestureResolver.Swap(next)
	return func() {
		scrollGestureResolver.Store(prev)
	}
}

func resolveScrollGesture(ev ui.ScrollEvent) ScrollGestureInfo {
	if p := scrollGestureResolver.Load(); p != nil && *p != nil {
		return (*p)(ev)
	}
	return ScrollGestureInfo{Precise: ev.Precise}
}

const (
	scrollbarIntentWindow    = 240 * time.Millisecond
	scrollbarMaxShrinkStep   = float32(6)
	scrollbarMaxGrowStep     = float32(8)
	scrollbarEdgeSnapEpsilon = float32(0.5)
)

// scrollbarStabilizer 针对变高虚拟列表跨未测量大块行滚动导致 maxY 突变的问题，
// 用剩余路程比例微分映射保持滑块位置与真实滚动方向严格单调一致，并阻尼滑块高度骤缩，
// 同时保证触顶归 0、触底归底、调头无瞬移且拖拽结束零跳变衔接。
type scrollbarStabilizer struct {
	initialized bool
	trackH      float32
	dispTop     float32
	dispH       float32
	lastY       float32
	lastMaxY    float32
	intentDir   int
	intentAt    time.Time
}

func (s *scrollbarStabilizer) noteIntent(dir int, now time.Time) {
	if dir != 0 {
		s.intentDir, s.intentAt = dir, now
	}
}

func (s *scrollbarStabilizer) syncFromDrag(top, h, trackH, scrollY, maxY float32) {
	s.initialized = trackH > overlayBarMinSquish+4 && maxY > 1
	s.trackH, s.dispTop, s.dispH = trackH, top, h
	s.lastY, s.lastMaxY, s.intentDir = scrollY, maxY, 0
}

func (s *scrollbarStabilizer) activeDir(now time.Time, scrollY, maxY float32, extDir int, extAt time.Time) int {
	if extDir != 0 && !extAt.IsZero() && now.Sub(extAt) <= scrollbarIntentWindow {
		return extDir
	}
	if s.intentDir != 0 && !s.intentAt.IsZero() && now.Sub(s.intentAt) <= scrollbarIntentWindow {
		return s.intentDir
	}
	prevDist, curDist := max(float32(0), s.lastMaxY-s.lastY), max(float32(0), maxY-scrollY)
	dY, dMaxY, dDist := scrollY-s.lastY, maxY-s.lastMaxY, curDist-prevDist
	if dMaxY > 1 {
		if dDist > 0.5 {
			return -1
		}
		if dY > 0.5 && dDist <= 0.5 {
			return 1
		}
	}
	if abs32(dMaxY) <= 1 {
		if dY < -0.5 {
			return -1
		}
		if dY > 0.5 {
			return 1
		}
	}
	return 0
}

func (s *scrollbarStabilizer) resolve(
	now time.Time,
	viewH, topInset, bottomInset, scrollY, maxY, overscroll float32,
	reduced bool,
	extDir int,
	extAt time.Time,
) overlayBarMetrics {
	raw := computeOverlayBarMetrics(viewH, topInset, bottomInset, scrollY, maxY, overscroll)
	if raw.trackH <= overlayBarMinSquish+4 || maxY <= 1 {
		s.initialized = false
		return raw
	}
	if abs32(overscroll) >= 0.5 {
		s.lastY, s.lastMaxY = scrollY, maxY
		return raw
	}
	if !s.initialized || abs32(raw.trackH-s.trackH) > 1 {
		s.initialized = true
		s.trackH = raw.trackH
		s.dispTop = raw.thumbTop
		s.dispH = raw.thumbH
		s.lastY, s.lastMaxY = scrollY, maxY
		return raw
	}
	if scrollY <= scrollbarEdgeSnapEpsilon {
		s.dispH, s.dispTop, s.lastY, s.lastMaxY = raw.thumbH, 0, scrollY, maxY
		return buildOverlayBarMetrics(viewH, raw.trackH, 0, raw.thumbH, max(float32(0), raw.trackH-raw.thumbH))
	}
	if maxY-scrollY <= scrollbarEdgeSnapEpsilon {
		travel := max(float32(0), raw.trackH-raw.thumbH)
		s.dispH, s.dispTop, s.lastY, s.lastMaxY = raw.thumbH, travel, scrollY, maxY
		return buildOverlayBarMetrics(viewH, raw.trackH, travel, raw.thumbH, travel)
	}
	if abs32(scrollY-s.lastY) < 0.01 && abs32(maxY-s.lastMaxY) < 0.01 {
		return buildOverlayBarMetrics(viewH, raw.trackH, s.dispTop, s.dispH, max(float32(0), raw.trackH-s.dispH))
	}
	dir := s.activeDir(now, scrollY, maxY, extDir, extAt)
	if dir == 0 {
		s.dispTop, s.dispH, s.lastY, s.lastMaxY = raw.thumbTop, raw.thumbH, scrollY, maxY
		return raw
	}
	nextH := raw.thumbH
	if !reduced && abs32(raw.thumbH-s.dispH) > 0.5 {
		if dh := raw.thumbH - s.dispH; dh < 0 {
			nextH = s.dispH - min(-dh, min(scrollbarMaxShrinkStep, max(float32(1), -dh*0.20)))
		} else {
			nextH = s.dispH + min(dh, min(scrollbarMaxGrowStep, max(float32(1), dh*0.25)))
		}
		nextH = min(raw.trackH, max(overlayBarMinThumb, nextH))
	}
	nextTravel := max(float32(0), raw.trackH-nextH)
	prevDist, curDist := max(float32(0), s.lastMaxY-s.lastY), max(float32(0), maxY-scrollY)
	nextTop := s.dispTop
	if dir < 0 {
		stepUp := curDist - prevDist
		if stepUp <= 0.1 {
			stepUp = max(float32(0), s.lastY-scrollY)
		}
		if stepUp > 0 && scrollY+stepUp > 0 {
			nextTop = max(float32(0), s.dispTop-s.dispTop*(stepUp/(scrollY+stepUp)))
		}
		if raw.thumbTop <= s.dispTop && abs32(maxY-s.lastMaxY) <= 2 && abs32(raw.thumbTop-nextTop) <= 1.5 {
			nextTop = raw.thumbTop
		}
		nextTop = min(nextTop, min(s.dispTop, nextTravel))
	} else {
		stepDown := scrollY - s.lastY
		if stepDown <= 0.1 {
			stepDown = max(float32(0), prevDist-curDist)
		}
		remBot := max(float32(0), nextTravel-s.dispTop)
		if stepDown > 0 && curDist+stepDown > 0 {
			nextTop = min(nextTravel, s.dispTop+remBot*(stepDown/(curDist+stepDown)))
		}
		if raw.thumbTop >= s.dispTop && abs32(maxY-s.lastMaxY) <= 2 && abs32(raw.thumbTop-nextTop) <= 1.5 {
			nextTop = raw.thumbTop
		}
		nextTop = max(nextTop, min(s.dispTop, nextTravel))
	}
	s.dispTop, s.dispH, s.lastY, s.lastMaxY = nextTop, nextH, scrollY, maxY
	return buildOverlayBarMetrics(viewH, raw.trackH, nextTop, nextH, nextTravel)
}
