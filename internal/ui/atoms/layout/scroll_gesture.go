// scroll_gesture.go 定义滚动手势阶段领域类型与全局只读解析器注册点，
// 在 L2 原子层内实现零平台依赖的「触控板手势回弹 / 鼠标滚轮零回弹」统一判定。
package layout

import (
	"sync/atomic"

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
