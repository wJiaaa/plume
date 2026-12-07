// native_scroll_physics.go 实现轴无关的 macOS 原生滚动纯物理状态机（同时支持竖向与横向容器）：
// 中段触控板与鼠标滚轮 100% 交还 MyGo 原生 Pass 2 通道，仅对真实触控板手势在边界叠加光滑橡皮筋与临界阻尼回弹，
// 支持 NSEventPhaseEnded 0ms 立即回弹且保留紧随惯性动量，所有鼠标滚轮（含平滑滚轮驱动）抵边静默停稳零回弹。
package layout

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const endedMomentumCatchWindow = 32 * time.Millisecond

type nativeScrollPhysics struct {
	overRaw            float32
	overVisual         float32
	overVel            float32
	bouncing           bool
	bounceFresh        bool // 刚启动回弹标记，确保首帧使用 120Hz 微步而非陈旧 lastStepAt
	endedAwaitingMom   bool // 刚收到 PhaseEnded 0ms 启弹，32ms 内仍允许紧随的首笔同向惯性注入柔和动量
	endedAt            time.Time
	lastTouchAt        time.Time
	lastEventAt        time.Time
	lastScrollVel      float32
	momentumBouncedDir int // -1 首边本波惯性已弹，+1 尾边本波惯性已弹，0 未弹（stopBounce 绝不清除）

	nestedLockDir     int
	nestedLastAt      time.Time
	nestedWasMomentum bool
	glideDir          int
	glideTarget       float32
	glideUntil        time.Time

	lastY      float32 // 复用记录竖向或横向已追踪轴偏移（竖向兼容历史测试字段名）
	hasLastY   bool
	lastStepAt time.Time
	edgeHot    bool
}

// stopBounce 仅收敛当前越界位移与弹簧状态，绝不重置 momentumBouncedDir，杜绝尾部惯性在静止后再次弹飞。
func (ph *nativeScrollPhysics) stopBounce() {
	ph.overRaw, ph.overVisual, ph.overVel = 0, 0, 0
	ph.bouncing, ph.bounceFresh, ph.endedAwaitingMom = false, false, false
}

// cancelBounce 用于用户拖拽滚动条、鼠标介入、程序化跳转或减弱动效等中止场景，同步清零残余惯性速度。
func (ph *nativeScrollPhysics) cancelBounce() {
	ph.stopBounce()
	ph.lastScrollVel = 0
}

func (ph *nativeScrollPhysics) startBounce(vel float32) {
	if !ph.bouncing {
		ph.bounceFresh = true
	}
	ph.bouncing = true
	ph.overRaw = 0
	ph.overVel = vel
}

func (ph *nativeScrollPhysics) resetNested() {
	ph.nestedLockDir, ph.nestedWasMomentum, ph.glideDir = 0, false, 0
}

func (ph *nativeScrollPhysics) hasOverscroll() bool {
	return ph.bouncing || abs32(ph.overVisual) >= bounceStopVisual || abs32(ph.overRaw) > 0.05
}

// stepPhysics 推进竖向容器纯 GPU 橡皮筋弹簧回弹（绝不改写 ScrollState.Y），返回像素对齐后的越界位移。
func (ph *nativeScrollPhysics) stepPhysics(c *ui.Context, st *ui.ScrollState, opts NativeScrollOptions) float32 {
	if st == nil {
		return ph.stepAxisPhysics(c, 0, 0, false, true)
	}
	return ph.stepAxisPhysics(c, st.Y, st.MaxY, st.Scrolling(), opts.Reduced)
}

func (ph *nativeScrollPhysics) stepAxisPhysics(c *ui.Context, pos, maxPos float32, scrolling, reduced bool) float32 {
	now := c.Now()
	if reduced {
		ph.cancelBounce()
		ph.momentumBouncedDir = 0
		ph.lastStepAt = now
		ph.lastY, ph.hasLastY = pos, true
		return 0
	}

	if !ph.hasLastY {
		ph.lastY, ph.hasLastY = pos, true
	} else {
		moved := abs32(pos-ph.lastY) > 1
		if scrolling || moved {
			ph.stopBounce()
			if scrolling || (pos > 1 && pos < maxPos-1) {
				ph.momentumBouncedDir = 0
			}
		}
		ph.lastY = pos
	}

	dt := float64(0)
	if !ph.lastStepAt.IsZero() && now.After(ph.lastStepAt) {
		dt = now.Sub(ph.lastStepAt).Seconds()
	}
	ph.lastStepAt = now

	animating := false

	// 1. 兜底抬手超时窗口（40ms）：即使无头测试或极端丢包未收到 PhaseEnded，也保证不悬空僵停。
	if !ph.bouncing && (abs32(ph.overVisual) > 0 || abs32(ph.overRaw) > 0) {
		idle := now.Sub(ph.lastTouchAt)
		if idle >= touchReleaseIdleWindow {
			if abs32(ph.overVisual) < bounceStopVisual {
				ph.stopBounce()
			} else {
				ph.startBounce(0)
				animating = true
			}
		} else {
			c.After(touchReleaseIdleWindow - idle)
		}
	}

	// 2. 推进临界阻尼弹簧回弹（首帧 120Hz 微步防瞬移、防穿零过冲、高阈值干脆收尾零微颤）。
	if ph.bouncing {
		stepDt := dt
		if ph.bounceFresh {
			ph.bounceFresh = false
			if stepDt <= 0 || stepDt > bounceFirstFrameDt {
				stepDt = bounceFirstFrameDt
			}
		} else if stepDt > bounceMaxStepDt {
			stepDt = bounceMaxStepDt
		}
		if stepDt > 0 {
			prevOver := ph.overVisual
			nx, nv := stepCriticallyDamped(float64(prevOver), float64(ph.overVel), bounceSpringOmega, stepDt)
			if (prevOver < 0 && nx > 0) || (prevOver > 0 && nx < 0) {
				ph.stopBounce()
				return 0
			}
			ph.overVisual, ph.overVel = float32(nx), float32(nv)
		}
		if abs32(ph.overVisual) < bounceStopVisual && abs32(ph.overVel) < bounceStopVel {
			ph.stopBounce()
		} else {
			animating = true
		}
	}

	if animating {
		c.AnimationFrame()
	}
	return quantizeOverscroll(ph.overVisual)
}

func (ph *nativeScrollPhysics) sampleDeltaTime(now time.Time) float32 {
	dt := float32(0.016)
	if !ph.lastEventAt.IsZero() && now.After(ph.lastEventAt) {
		gap := now.Sub(ph.lastEventAt)
		if gap > scrollVelStaleWindow {
			ph.lastScrollVel = 0
		}
		if d := float32(gap.Seconds()); d > 0.002 && d < 0.12 {
			dt = d
		}
	}
	ph.lastEventAt = now
	return dt
}

// handleTouchEnded 处理触控板明确抬手（NSEventPhaseEnded/Cancelled，往往 DX==0 && DY==0）：
// 若当前正处于橡皮筋拉伸态，立即 0ms 启动回弹并标记 32ms 惯性衔接窗口，返回 true 触发即刻首帧。
func (ph *nativeScrollPhysics) handleTouchEnded(now time.Time, pos float32, gesture ScrollGestureInfo, allowBounce bool) bool {
	if !allowBounce || !gesture.IsTouchEnded() || ph.bouncing {
		return false
	}
	if abs32(ph.overVisual) < bounceStopVisual && abs32(ph.overRaw) <= 0.05 {
		if ph.overVisual != 0 || ph.overRaw != 0 {
			ph.stopBounce()
			ph.lastY, ph.hasLastY = pos, true
			return true
		}
		return false
	}
	ph.startBounce(0)
	ph.endedAwaitingMom = true
	ph.endedAt = now
	ph.lastY, ph.hasLastY = pos, true
	return true
}

func (ph *nativeScrollPhysics) handleScroll(ev ui.InputEvent, st *ui.ScrollState, viewH float32, opts NativeScrollOptions, claim *innerScrollClaim) bool {
	if st == nil || ev.Kind != ui.InputScroll {
		return false
	}
	gesture := resolveScrollGesture(ev)
	if ev.DY == 0 {
		return ph.handleTouchEnded(ev.Time, st.Y, gesture, !opts.Reduced && !opts.DisableBounce && !opts.GuardNested)
	}
	// 放行缩放、Shift 水平滚轮以及横向主导手势（避免斜滑宽表格时被竖向橡皮筋截胡）。
	if ev.Mods&(ui.Ctrl|ui.Cmd) != 0 || (ev.Mods&ui.Shift != 0 && ev.DX == 0) || abs32(ev.DX) > abs32(ev.DY) {
		return false
	}
	if st.Scrolling() {
		ph.cancelBounce()
		ph.momentumBouncedDir = 0
		return false
	}
	if claim != nil && claim.matched(ev) {
		return false
	}
	if st.MaxY <= 0.5 {
		ph.cancelBounce()
		ph.momentumBouncedDir = 0
		ph.resetNested()
		return false
	}
	if opts.GuardNested {
		return ph.handleNested(ev, st, opts, claim)
	}
	dt := ph.sampleDeltaTime(ev.Time)
	if gesture.AllowsBounce(ev) {
		return ph.handleAxisTrackpad(&st.Y, st.MaxY, ev.DY, viewH, dt, ev.Time, ev, gesture, !opts.Reduced && !opts.DisableBounce, claim)
	}
	return ph.handleAxisMouse(&st.Y, st.MaxY, ev.DY, ev, opts.Reduced, opts.DisableWheel, claim)
}

func (ph *nativeScrollPhysics) handleAxisTrackpad(
	pos *float32, maxPos, delta, viewDim, dt float32, now time.Time,
	ev ui.InputEvent, gesture ScrollGestureInfo, allowBounce bool, claim *innerScrollClaim,
) bool {
	momentum := gesture.IsMomentum(ev)
	if !momentum {
		ph.momentumBouncedDir = 0
	}
	instVel := max(-maxTrackpadImpactVel, min(maxTrackpadImpactVel, delta/dt))
	ph.lastScrollVel = ph.lastScrollVel*0.35 + instVel*0.65

	if allowBounce && ph.hasOverscroll() {
		if momentum {
			dir := scrollDir(delta)
			sameSide := (ph.overVisual < 0 && dir < 0) || (ph.overVisual > 0 && dir > 0)
			canInjectAfterEnd := ph.endedAwaitingMom && !ph.endedAt.IsZero() && now.Sub(ph.endedAt) <= endedMomentumCatchWindow
			if (!ph.bouncing || canInjectAfterEnd) && sameSide && ph.momentumBouncedDir != dir {
				ph.momentumBouncedDir = dir
				ph.endedAwaitingMom = false
				impact := ph.lastScrollVel
				if (dir < 0 && impact >= 0) || (dir > 0 && impact <= 0) {
					impact = instVel
				}
				ph.lastScrollVel = 0
				v0 := float32(0)
				if abs32(impact) >= minMomentumImpactVel {
					v0 = max(-maxBounceImpactVel, min(maxBounceImpactVel, impact*momentumImpactGain))
				}
				ph.startBounce(v0)
			} else {
				ph.endedAwaitingMom = false
				if ph.overVisual < 0 {
					ph.momentumBouncedDir = -1
				} else if ph.overVisual > 0 {
					ph.momentumBouncedDir = 1
				}
				if !ph.bouncing {
					ph.startBounce(0)
				}
				ph.lastScrollVel = 0
			}
			ph.lastY, ph.hasLastY = *pos, true
			return true
		}
		ph.endedAwaitingMom = false
		if ph.bouncing {
			ph.bouncing, ph.bounceFresh, ph.overVel = false, false, 0
			if abs32(ph.overVisual) > 0 {
				ph.overRaw = rubberbandInverse(ph.overVisual, viewDim)
			}
		}
		prevSign := ph.overRaw
		if prevSign == 0 {
			prevSign = ph.overVisual
		}
		if prevSign != 0 {
			nextRaw := ph.overRaw + delta
			if (prevSign < 0 && nextRaw >= 0) || (prevSign > 0 && nextRaw <= 0) {
				ph.stopBounce()
				*pos = min(maxPos, max(float32(0), *pos+nextRaw))
				ph.lastY, ph.hasLastY = *pos, true
				return true
			}
			ph.overRaw = nextRaw
			ph.overVisual = applyRubberband(ph.overRaw, viewDim)
			ph.lastTouchAt = now
			ph.lastY, ph.hasLastY = *pos, true
			return true
		}
	}

	atStartPush := *pos <= 0.5 && delta < 0
	atEndPush := *pos >= maxPos-0.5 && delta > 0
	if !atStartPush && !atEndPush {
		if claim != nil {
			claim.mark(ev)
		}
		return false
	}
	if !allowBounce {
		return false
	}

	if !momentum {
		ph.bouncing, ph.bounceFresh, ph.overVel, ph.endedAwaitingMom = false, false, 0, false
		ph.overRaw += delta
		ph.overVisual = applyRubberband(ph.overRaw, viewDim)
		ph.lastTouchAt = now
		ph.lastY, ph.hasLastY = *pos, true
		return true
	}

	dir := scrollDir(delta)
	if ph.momentumBouncedDir != dir {
		ph.momentumBouncedDir = dir
		impact := ph.lastScrollVel
		if (atStartPush && impact >= 0) || (atEndPush && impact <= 0) {
			impact = instVel
		}
		ph.lastScrollVel = 0
		if abs32(impact) >= minMomentumImpactVel {
			v0 := max(-maxBounceImpactVel, min(maxBounceImpactVel, impact*momentumImpactGain))
			ph.startBounce(v0)
		}
	}
	ph.lastY, ph.hasLastY = *pos, true
	return true
}

func (ph *nativeScrollPhysics) handleAxisMouse(
	pos *float32, maxPos, delta float32, ev ui.InputEvent, reduced, disableWheel bool, claim *innerScrollClaim,
) bool {
	if ph.bouncing || abs32(ph.overVisual) > 0 || abs32(ph.overRaw) > 0 {
		ph.cancelBounce()
	}
	atStartPush := *pos <= 0.5 && delta < 0
	atEndPush := *pos >= maxPos-0.5 && delta > 0
	if !atStartPush && !atEndPush {
		if claim != nil {
			claim.mark(ev)
		}
		if reduced && !ev.Precise && !disableWheel {
			*pos = min(maxPos, max(float32(0), *pos+delta))
			ph.lastY = *pos
			return true
		}
		return false
	}
	// 所有鼠标滚轮（含平滑滚轮鼠标）抵边一律静默停稳、零越界、零回弹。
	return false
}
