// scroll_gesture.go 基于 MyGo 原生 ScrollEvent.Phase 判定真实触控板手势会话，
// 在 L2 原子层实现零平台桥接的「触控板回弹 / 鼠标滚轮零回弹」。
package layout

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const scrollTouchFreshWindow = 1500 * time.Millisecond

// scrollGestureState 描述单笔 ScrollEvent 经原生 Phase 状态机判定后的设备手势语义。
type scrollGestureState struct {
	allowBounce bool // 仅真实触控板手势（或其紧随惯性）为 true；普通/平滑滚轮鼠标一律 false
	touchEnded  bool // 触控板手指明确抬起或取消（0ms 立即启动回弹）
	momentum    bool // 是否处于系统惯性滑行阶段
}

// scrollGestureTracker 跟踪单个滚动容器上的真实触控板手势会话：
//   - 真实触控板手势（macOS NSEvent.phase / Windows DirectManipulation / Linux Wayland）会发出非 ScrollNoPhase 的阶段事件；
//   - 普通滚轮与平滑滚轮鼠标（Logi Options+/Mos/LinearMouse）永远只有 ScrollNoPhase，即使驱动伪造 Momentum 也因无前置触摸阶段而零回弹。
type scrollGestureTracker struct {
	touchActive bool
	lastTouchAt time.Time
}

func (t *scrollGestureTracker) observe(now time.Time, ev ui.ScrollEvent) scrollGestureState {
	switch ev.Phase {
	case ui.ScrollBegan, ui.ScrollMoved:
		t.touchActive = ev.Precise
		if ev.Precise {
			t.lastTouchAt = now
		}
		return scrollGestureState{allowBounce: ev.Precise}
	case ui.ScrollEnded:
		// 保留短窗口内的活跃标记，使紧随抬手到达的同波惯性事件被识别为真实触控板惯性。
		t.touchActive = ev.Precise
		if ev.Precise {
			t.lastTouchAt = now
		}
		return scrollGestureState{allowBounce: ev.Precise, touchEnded: true}
	case ui.ScrollCanceled:
		t.touchActive = false
		return scrollGestureState{allowBounce: ev.Precise, touchEnded: true}
	default:
		if ev.Momentum {
			if ev.Precise && t.touchActive && !t.lastTouchAt.IsZero() && now.Sub(t.lastTouchAt) <= scrollTouchFreshWindow {
				t.lastTouchAt = now
				return scrollGestureState{allowBounce: true, momentum: true}
			}
			// 未经过真实触摸阶段却带有 Momentum 的事件（如第三方平滑鼠标驱动伪造惯性）一律禁止回弹。
			t.touchActive = false
			return scrollGestureState{momentum: true}
		}
		// 无阶段且非惯性的事件属于滚轮输入（含平滑滚轮鼠标），立即结束触控手势会话。
		t.touchActive = false
		return scrollGestureState{}
	}
}
