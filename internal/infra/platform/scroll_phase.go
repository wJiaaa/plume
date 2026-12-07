// scroll_phase.go 定义跨平台滚轮事件手势阶段类型、只读元数据快照与环形匹配缓冲，
// 用于区分 macOS 原生触控板多点手势与外接鼠标滚轮（含 Logi Options+/Mos/LinearMouse 等平滑滚轮）。
package platform

import (
	"sync"
	"time"
)

// ScrollPhase 对应 macOS AppKit NSEventPhase 触摸手势阶段位掩码。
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

// ScrollWheelMeta 描述一笔操作系统原生滚轮事件的手势阶段与已归一化位移。
type ScrollWheelMeta struct {
	At               time.Time
	DX, DY           float32     // 已归一化为 MyGo 坐标系（向下、向右滚动为正）
	Precise          bool        // hasPreciseScrollingDeltas
	Phase            ScrollPhase // 手指直接接触触控板的手势阶段
	MomentumPhase    ScrollPhase // 抬手后的系统惯性滑行阶段
	RealTouchGesture bool        // 本波手势是否由真实手指触摸阶段（Phase != 0）发起
	FromMonitor      bool        // 是否来自真实的 OS 事件监听
}

// Momentum 返回该滚轮事件是否处于系统惯性滑行阶段。
func (m ScrollWheelMeta) Momentum() bool {
	return m.MomentumPhase != ScrollPhaseNone
}

const (
	scrollMetaRingSize     = 8
	scrollMetaMatchMaxAge  = 50 * time.Millisecond
	scrollMetaMatchMaxLead = 5 * time.Millisecond
	scrollMetaSyncFallback = 5 * time.Millisecond
	scrollMetaDeltaTol     = float32(0.5)
	scrollTouchFreshWindow = 1500 * time.Millisecond
)

type scrollMetaStore struct {
	mu          sync.RWMutex
	ring        [scrollMetaRingSize]ScrollWheelMeta
	next        int
	count       int
	touchActive bool
	lastTouchAt time.Time
}

var globalScrollMeta scrollMetaStore

func (s *scrollMetaStore) reset() {
	s.mu.Lock()
	s.ring = [scrollMetaRingSize]ScrollWheelMeta{}
	s.next = 0
	s.count = 0
	s.touchActive = false
	s.lastTouchAt = time.Time{}
	s.mu.Unlock()
}

// record 写入最新一笔原生滚轮元数据，并维护真实触摸手势会话状态，
// 防止仅伪造 MomentumPhase 却从未发送手指触摸 Phase 的第三方鼠标驱动误触发回弹。
func (s *scrollMetaStore) record(m ScrollWheelMeta) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if m.At.IsZero() {
		m.At = time.Now()
	}
	switch {
	case m.Phase != ScrollPhaseNone:
		s.touchActive = true
		s.lastTouchAt = m.At
		m.RealTouchGesture = true
	case m.MomentumPhase != ScrollPhaseNone:
		if s.touchActive && !s.lastTouchAt.IsZero() && m.At.Sub(s.lastTouchAt) <= scrollTouchFreshWindow {
			m.RealTouchGesture = true
			s.lastTouchAt = m.At
			if m.MomentumPhase&(ScrollPhaseEnded|ScrollPhaseCancelled) != 0 {
				s.touchActive = false
			}
		} else {
			s.touchActive = false
			m.RealTouchGesture = false
		}
	default:
		// Phase == 0 && MomentumPhase == 0：纯鼠标滚轮（含平滑滚轮鼠标），立即终止触控手势上下文。
		s.touchActive = false
		m.RealTouchGesture = false
	}

	m.FromMonitor = true
	s.ring[s.next] = m
	s.next = (s.next + 1) % scrollMetaRingSize
	if s.count < scrollMetaRingSize {
		s.count++
	}
}

// lookup 以只读幂等方式匹配当前 ui.InputEvent 对应的原生滚轮元数据：
// 优先匹配同时间窗内精确位移、Precise 与 Momentum 一致的记录；
// 若极窄同步派发窗（<=5ms）内因视图变换存在位移差异，则按 Precise+Momentum 兜底命中。
func (s *scrollMetaStore) lookup(evTime time.Time, dx, dy float32, precise, momentum bool) (ScrollWheelMeta, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.count == 0 {
		return ScrollWheelMeta{}, false
	}
	if evTime.IsZero() {
		evTime = time.Now()
	}

	var fallback ScrollWheelMeta
	hasFallback := false

	for i := range s.count {
		idx := (s.next - 1 - i + scrollMetaRingSize) % scrollMetaRingSize
		m := s.ring[idx]
		if !m.FromMonitor {
			continue
		}
		age := evTime.Sub(m.At)
		if age > scrollMetaMatchMaxAge || age < -scrollMetaMatchMaxLead {
			continue
		}
		if m.Precise != precise || m.Momentum() != momentum {
			continue
		}
		if absFloat32(m.DX-dx) <= scrollMetaDeltaTol && absFloat32(m.DY-dy) <= scrollMetaDeltaTol {
			return m, true
		}
		if !hasFallback && age <= scrollMetaSyncFallback && age >= -2*time.Millisecond {
			fallback = m
			hasFallback = true
		}
	}
	if hasFallback {
		return fallback, true
	}
	return ScrollWheelMeta{}, false
}

// LookupMacScrollWheelMeta 查询与当前滚轮输入匹配的原生手势阶段元数据。
func LookupMacScrollWheelMeta(evTime time.Time, dx, dy float32, precise, momentum bool) (ScrollWheelMeta, bool) {
	return globalScrollMeta.lookup(evTime, dx, dy, precise, momentum)
}

func absFloat32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
