// scroll_lock.go 实现内嵌滚动区与代码编辑器的滚动防穿透状态锁，避免滚轮误触外层容器。
package kit

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	// nestedScrollIdleGap 区分“同一波连续滚动推到边界”与“停顿后再次主动滚动”。
	nestedScrollIdleGap = 220 * time.Millisecond
	// nestedScrollMomentumGap 容忍连续惯性帧间隔（macOS 触控板惯性约 8–16ms 一帧）。
	nestedScrollMomentumGap = 500 * time.Millisecond
	// nestedScrollWheelGlideWindow 覆盖 MyGo 鼠标滚轮平滑动画时长（150ms），避免连滚提前穿透外层。
	nestedScrollWheelGlideWindow = 160 * time.Millisecond
)

// NestedScrollLock 阻止内嵌滚动区在单次滑动或惯性滑到底/到顶时顺带滚走外层容器；
// 仅在停顿后或惯性结束后再次主动滚动时才放行给外层容器。
type NestedScrollLock struct {
	lockDir         int
	lastEventAt     time.Time
	lastWasMomentum bool
	glideDir        int
	glideTarget     float64
	glideUntil      time.Time
	lastPos         float64
	posInit         bool
}

// GuardNestedScroll 为标准 ui.ScrollView 容器附加防穿透滚动锁（可选传入外部已绑定的 *ui.ScrollState）。
func GuardNestedScroll(sc ui.Element, state ...*ui.ScrollState) {
	var st *ui.ScrollState
	if len(state) > 0 && state[0] != nil {
		st = state[0]
	} else {
		st = ui.NewScrollState()
		sc.TrackScroll(st)
	}
	c := ui.Current()
	lock := &NestedScrollLock{}
	sc.OnScroll(func(ev ui.ScrollEvent) bool {
		return lock.HandleScroll(ev, c.Now(), float64(st.Y()), float64(st.MaxY()))
	})
}

// GuardNestedEditorScroll 为带独立滚动偏移的编辑器或 Diff 视图附加防穿透滚动锁。
func GuardNestedEditorScroll(box ui.Element, scrollY func() float64) {
	c := ui.Current()
	lock := &NestedScrollLock{}
	if scrollY != nil {
		lock.ObservePosition(c.Now(), scrollY())
	}
	box.OnScroll(func(ev ui.ScrollEvent) bool {
		pos := 0.0
		if scrollY != nil {
			pos = scrollY()
		}
		return lock.HandleBubbledScroll(ev, c.Now(), pos)
	})
}

func isVerticalScrollEvent(ev ui.ScrollEvent) bool {
	if ev.DY == 0 {
		return false
	}
	// Shift + 滚轮在 MyGo 内会被转成横向滚动，不纳入竖向边界锁。
	if ev.Mods&ui.Shift != 0 && ev.DX == 0 {
		return false
	}
	return true
}

// HandleScroll 处理标准滚动容器的滚轮事件，返回 true 表示由内层吞掉、不向外层冒泡。
func (l *NestedScrollLock) HandleScroll(ev ui.ScrollEvent, now time.Time, pos, maxY float64) bool {
	if !isVerticalScrollEvent(ev) {
		return false
	}
	if maxY <= 0.5 {
		l.lockDir = 0
		l.glideDir = 0
		return false
	}
	dir := 1
	if ev.DY < 0 {
		dir = -1
	}

	effectivePos := pos
	if !ev.Precise && l.glideDir == dir && now.Before(l.glideUntil) {
		if dir > 0 && l.glideTarget > effectivePos {
			effectivePos = l.glideTarget
		} else if dir < 0 && l.glideTarget < effectivePos {
			effectivePos = l.glideTarget
		}
	}

	canMove := (dir > 0 && effectivePos < maxY-0.5) || (dir < 0 && effectivePos > 0.5)
	if canMove {
		l.lockDir = dir
		l.lastEventAt = now
		l.lastWasMomentum = ev.Momentum
		if !ev.Precise {
			l.glideDir = dir
			l.glideTarget = max(0, min(effectivePos+float64(ev.DY), maxY))
			l.glideUntil = now.Add(nestedScrollWheelGlideWindow)
		} else {
			l.glideDir = 0
		}
		return false
	}

	return l.handleBoundaryHit(ev, now, dir)
}

// ObservePosition 追踪子编辑器外部滚动位置变化以推断最近一次主动滑动方向。
func (l *NestedScrollLock) ObservePosition(now time.Time, pos float64) {
	if !l.posInit {
		l.lastPos = pos
		l.posInit = true
		return
	}
	delta := pos - l.lastPos
	if delta > 0.5 {
		l.lockDir = 1
		l.lastEventAt = now
		l.lastWasMomentum = false
		l.lastPos = pos
	} else if delta < -0.5 {
		l.lockDir = -1
		l.lastEventAt = now
		l.lastWasMomentum = false
		l.lastPos = pos
	}
}

// HandleBubbledScroll 在子编辑器滚动冒泡到外层前决定是否拦截惯性或紧邻边界帧。
func (l *NestedScrollLock) HandleBubbledScroll(ev ui.ScrollEvent, now time.Time, pos float64) bool {
	if !isVerticalScrollEvent(ev) {
		return false
	}
	l.ObservePosition(now, pos)
	dir := 1
	if ev.DY < 0 {
		dir = -1
	}
	return l.handleBoundaryHit(ev, now, dir)
}

func (l *NestedScrollLock) handleBoundaryHit(ev ui.ScrollEvent, now time.Time, dir int) bool {
	if l.lockDir != dir {
		l.lockDir = 0
		l.lastWasMomentum = false
		l.glideDir = 0
		return false
	}
	gap := now.Sub(l.lastEventAt)
	if ev.Momentum {
		if gap < nestedScrollMomentumGap {
			l.lastEventAt = now
			l.lastWasMomentum = true
			return true
		}
		l.lockDir = 0
		l.lastWasMomentum = false
		l.glideDir = 0
		return false
	}
	if l.lastWasMomentum || gap >= nestedScrollIdleGap {
		l.lockDir = 0
		l.lastWasMomentum = false
		l.glideDir = 0
		return false
	}
	l.lastEventAt = now
	l.lastWasMomentum = false
	return true
}

// EnsureScroll 惰性初始化 *ui.ScrollState，避免 MyGo 1.0 零值 ScrollState 在首帧前访问触发 nil 信号解引用。
func EnsureScroll(dst **ui.ScrollState) *ui.ScrollState {
	if dst == nil {
		return nil
	}
	if *dst == nil {
		*dst = ui.NewScrollState()
	}
	return *dst
}

// ScrollY 安全读取滚动纵坐标（nil 时返回 0）。
func ScrollY(st *ui.ScrollState) float32 {
	if st == nil {
		return 0
	}
	return st.Y()
}

// ScrollMaxY 安全读取滚动纵向最大可滚距离（nil 时返回 0）。
func ScrollMaxY(st *ui.ScrollState) float32 {
	if st == nil {
		return 0
	}
	return st.MaxY()
}
