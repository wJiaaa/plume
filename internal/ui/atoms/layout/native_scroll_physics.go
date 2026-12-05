// native_scroll_physics.go 实现 macOS 原生滚动纯物理状态机：
// 中段触控板与外接鼠标滚轮 100% 交还 MyGo 原生 Pass 2 通道（120Hz 零拦截、1-pass、安全跨 ui.List 未测量行、自动打断 ScrollTo），
// 仅在精准触控板边界叠加光滑无硬墙橡皮筋拉伸、首帧防瞬移临界阻尼弹簧与单波次惯性锁，外接滚轮抵边静默停稳零抽搐。
package layout

import (
	"time"

	"github.com/egoist/mygo/ui"
)

type nativeScrollPhysics struct {
	overRaw            float32
	overVisual         float32
	overVel            float32
	bouncing           bool
	bounceFresh        bool // 刚启动回弹标记，确保首帧使用 120Hz 微步而非陈旧 lastStepAt
	lastTouchAt        time.Time
	lastEventAt        time.Time
	lastScrollVel      float32
	momentumBouncedDir int // -1 顶边本波惯性已弹，+1 底边本波惯性已弹，0 未弹（stopBounce 绝不清除）

	nestedLockDir     int
	nestedLastAt      time.Time
	nestedWasMomentum bool
	glideDir          int
	glideTarget       float32
	glideUntil        time.Time

	lastY      float32
	hasLastY   bool
	lastStepAt time.Time
	edgeHot    bool
}

// stopBounce 仅收敛当前越界位移与弹簧状态，绝不重置 momentumBouncedDir，杜绝 macOS 尾部惯性在静止后再次弹飞。
func (ph *nativeScrollPhysics) stopBounce() {
	ph.overRaw, ph.overVisual, ph.overVel = 0, 0, 0
	ph.bouncing, ph.bounceFresh = false, false
}

// cancelBounce 用于显式用户拖拽滚动条、程序化跳转或减弱动效等中止场景，同步清零残余惯性速度。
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

// stepPhysics 仅推进纯 GPU 橡皮筋弹簧回弹（绝不改写 ScrollState.Y，保证 1-pass 零重排），返回像素对齐后的越界位移。
func (ph *nativeScrollPhysics) stepPhysics(c *ui.Context, st *ui.ScrollState, opts NativeScrollOptions) float32 {
	now := c.Now()
	if opts.Reduced || st == nil {
		ph.cancelBounce()
		ph.momentumBouncedDir = 0
		ph.lastStepAt = now
		if st != nil {
			ph.lastY, ph.hasLastY = st.Y, true
		}
		return 0
	}

	// 检测程序化 ScrollTo 或任意外部 st.Y 跳变：橡皮筋期间不改 st.Y，一旦真实滚动或外部跳转则收敛回弹。
	if !ph.hasLastY {
		ph.lastY, ph.hasLastY = st.Y, true
	} else {
		moved := abs32(st.Y-ph.lastY) > 1
		if st.Scrolling() || moved {
			ph.stopBounce()
			if st.Scrolling() || (st.Y > 1 && st.Y < st.MaxY-1) {
				ph.momentumBouncedDir = 0
			}
		}
		ph.lastY = st.Y
	}

	dt := float64(0)
	if !ph.lastStepAt.IsZero() && now.After(ph.lastStepAt) {
		dt = now.Sub(ph.lastStepAt).Seconds()
	}
	ph.lastStepAt = now

	animating := false

	// 1. 触控板手指停顿超 40ms 自动归零极小位移或平滑启动临界阻尼弹簧回弹。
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

	// 2. 推进临界阻尼弹簧回弹（首帧强制 120Hz 微步防瞬移、防穿零过冲、高阈值干脆收尾零微颤）。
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

func (ph *nativeScrollPhysics) nestedHitBoundary(ev ui.InputEvent, dir int) bool {
	if ph.nestedLockDir != dir {
		ph.resetNested()
		return false
	}
	gap := ev.Time.Sub(ph.nestedLastAt)
	if ev.Momentum {
		if gap < nestedMomentumGap {
			ph.nestedLastAt, ph.nestedWasMomentum = ev.Time, true
			return true
		}
		ph.resetNested()
		return false
	}
	if ph.nestedWasMomentum || gap >= nestedIdleGap {
		ph.resetNested()
		return false
	}
	ph.nestedLastAt, ph.nestedWasMomentum = ev.Time, false
	return true
}

func (ph *nativeScrollPhysics) handleNested(ev ui.InputEvent, st *ui.ScrollState, opts NativeScrollOptions, claim *innerScrollClaim) bool {
	dir := scrollDir(ev.DY)
	effPos := st.Y
	if !ev.Precise && !opts.Reduced && ph.glideDir == dir && ev.Time.Before(ph.glideUntil) {
		if dir > 0 && ph.glideTarget > effPos {
			effPos = ph.glideTarget
		} else if dir < 0 && ph.glideTarget < effPos {
			effPos = ph.glideTarget
		}
	}
	canMove := (dir > 0 && effPos < st.MaxY-0.5) || (dir < 0 && effPos > 0.5)
	if canMove {
		ph.nestedLockDir, ph.nestedLastAt, ph.nestedWasMomentum = dir, ev.Time, ev.Momentum
		if !ev.Precise && !opts.Reduced {
			ph.glideDir = dir
			ph.glideTarget = max(float32(0), min(effPos+ev.DY, st.MaxY))
			ph.glideUntil = ev.Time.Add(nestedWheelGlideWindow)
		} else {
			ph.glideDir = 0
		}
		if claim != nil {
			claim.mark(ev)
		}
		if opts.Reduced && !ev.Precise && !opts.DisableWheel {
			st.Y = max(float32(0), min(st.MaxY, st.Y+ev.DY))
			ph.lastY = st.Y
			return true
		}
		return false
	}
	return ph.nestedHitBoundary(ev, dir)
}

// handleEdgeHover 在既有 HandleInput 上零开销监测右缘 10px 悬停跨线：
// 仅在指针跨入或跨出右缘边线那 1 帧返回 true 唤醒重绘，内容区日常晃动鼠标恒返回 false（0 额外重建）。
func (ph *nativeScrollPhysics) handleEdgeHover(ev ui.InputEvent, st *ui.ScrollState, viewW, viewH float32, opts NativeScrollOptions) bool {
	if ev.Kind != ui.InputPointerMove || opts.HideScrollbar || st == nil || st.MaxY <= 1 {
		if ph.edgeHot && (st == nil || st.MaxY <= 1) {
			ph.edgeHot = false
		}
		return false
	}
	topInset := max(float32(0), opts.TopInset)
	bottomInset := max(float32(0), opts.BottomInset)
	inEdge := viewW > overlayBarWakeWidth &&
		ev.X >= viewW-overlayBarWakeWidth &&
		ev.Y >= topInset &&
		ev.Y <= viewH-bottomInset
	if inEdge == ph.edgeHot {
		return false
	}
	ph.edgeHot = inEdge
	return true
}

func (ph *nativeScrollPhysics) handleScroll(ev ui.InputEvent, st *ui.ScrollState, viewH float32, opts NativeScrollOptions, claim *innerScrollClaim) bool {
	if st == nil || ev.Kind != ui.InputScroll || ev.DY == 0 {
		return false
	}
	// 放行缩放、Shift 水平滚轮以及横向主导手势（避免斜滑宽表格时被竖向橡皮筋截胡）。
	if ev.Mods&(ui.Ctrl|ui.Cmd) != 0 || (ev.Mods&ui.Shift != 0 && ev.DX == 0) || abs32(ev.DX) > abs32(ev.DY) {
		return false
	}
	// 程序化 ScrollTo 动画期间，立刻放行事件给 MyGo 原生路径打断 st.glide 完成用户接管。
	if st.Scrolling() {
		ph.cancelBounce()
		ph.momentumBouncedDir = 0
		return false
	}
	// 已被内层可滚控件（内层 NativeScroll / TextArea）认领，外层绝不抢跑。
	if claim != nil && claim.matched(ev) {
		return false
	}
	if st.MaxY <= 0.5 {
		ph.cancelBounce()
		ph.momentumBouncedDir = 0
		ph.resetNested()
		return false
	}

	// 内嵌防穿透锁在 ReduceMotion 下同样生效，保证嵌套滚动行为一致。
	if opts.GuardNested {
		return ph.handleNested(ev, st, opts, claim)
	}

	now := ev.Time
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

	if ev.Precise {
		return ph.handlePreciseTrackpad(ev, st, viewH, dt, now, opts, claim)
	}
	return ph.handleDiscreteWheel(ev, st, opts, claim)
}

func (ph *nativeScrollPhysics) handlePreciseTrackpad(ev ui.InputEvent, st *ui.ScrollState, viewH, dt float32, now time.Time, opts NativeScrollOptions, claim *innerScrollClaim) bool {
	if !ev.Momentum {
		ph.momentumBouncedDir = 0
	}
	instVel := max(-maxTrackpadImpactVel, min(maxTrackpadImpactVel, ev.DY/dt))
	ph.lastScrollVel = ph.lastScrollVel*0.35 + instVel*0.65

	hasOver := ph.bouncing || abs32(ph.overVisual) >= bounceStopVisual || abs32(ph.overRaw) > 0.05
	// 处于橡皮筋拉伸或回弹途中：手指精确逆映射无缝接管；同向首次惯性柔和注入初速度，反向或已弹则零初速优雅收拢。
	if !opts.Reduced && !opts.DisableBounce && hasOver {
		if ev.Momentum {
			dir := scrollDir(ev.DY)
			sameSide := (ph.overVisual < 0 && dir < 0) || (ph.overVisual > 0 && dir > 0)
			if !ph.bouncing && sameSide && ph.momentumBouncedDir != dir {
				ph.momentumBouncedDir = dir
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
			ph.lastY, ph.hasLastY = st.Y, true
			return true
		}
		if ph.bouncing {
			ph.bouncing, ph.bounceFresh, ph.overVel = false, false, 0
			if abs32(ph.overVisual) > 0 {
				ph.overRaw = rubberbandInverse(ph.overVisual, viewH)
			}
		}
		prevSign := ph.overRaw
		if prevSign == 0 {
			prevSign = ph.overVisual
		}
		if prevSign != 0 {
			nextRaw := ph.overRaw + ev.DY
			if (prevSign < 0 && nextRaw >= 0) || (prevSign > 0 && nextRaw <= 0) {
				ph.stopBounce()
				st.Y = min(st.MaxY, max(float32(0), st.Y+nextRaw))
				ph.lastY, ph.hasLastY = st.Y, true
				return true
			}
			ph.overRaw = nextRaw
			ph.overVisual = applyRubberband(ph.overRaw, viewH)
			ph.lastTouchAt = now
			ph.lastY, ph.hasLastY = st.Y, true
			return true
		}
	}

	atTopPush := st.Y <= 0.5 && ev.DY < 0
	atBotPush := st.Y >= st.MaxY-0.5 && ev.DY > 0
	if !atTopPush && !atBotPush {
		// 中段可滚：认领该事件防止更外层容器抢跑，并返回 false 100% 直通 MyGo 原生 120Hz scrollBy。
		if claim != nil {
			claim.mark(ev)
		}
		return false
	}
	if opts.Reduced || opts.DisableBounce {
		return false
	}

	if !ev.Momentum {
		ph.bouncing, ph.bounceFresh, ph.overVel = false, false, 0
		ph.overRaw += ev.DY
		ph.overVisual = applyRubberband(ph.overRaw, viewH)
		ph.lastTouchAt = now
		ph.lastY, ph.hasLastY = st.Y, true
		return true
	}

	dir := scrollDir(ev.DY)
	if ph.momentumBouncedDir != dir {
		ph.momentumBouncedDir = dir
		impact := ph.lastScrollVel
		if (atTopPush && impact >= 0) || (atBotPush && impact <= 0) {
			impact = instVel
		}
		ph.lastScrollVel = 0
		if abs32(impact) >= minMomentumImpactVel {
			v0 := max(-maxBounceImpactVel, min(maxBounceImpactVel, impact*momentumImpactGain))
			ph.startBounce(v0)
		}
	}
	ph.lastY, ph.hasLastY = st.Y, true
	return true
}

func (ph *nativeScrollPhysics) handleDiscreteWheel(ev ui.InputEvent, st *ui.ScrollState, opts NativeScrollOptions, claim *innerScrollClaim) bool {
	if ph.bouncing || abs32(ph.overVisual) > 0 || abs32(ph.overRaw) > 0 {
		ph.cancelBounce()
	}
	atTopPush := st.Y <= 0.5 && ev.DY < 0
	atBotPush := st.Y >= st.MaxY-0.5 && ev.DY > 0
	if !atTopPush && !atBotPush {
		// 中段外接鼠标滚轮：认领防止外层截胡；减弱动效下 1 帧直达，常规下 100% 交还 MyGo 原生增量 wheelGlide。
		if claim != nil {
			claim.mark(ev)
		}
		if opts.Reduced && !opts.DisableWheel {
			st.Y = min(st.MaxY, max(float32(0), st.Y+ev.DY))
			ph.lastY = st.Y
			return true
		}
		return false
	}
	// 外接鼠标滚轮抵达顶/底边界时与 macOS AppKit 保持一致：稳重停靠零抽搐，并允许普通嵌套外层自然接管。
	return false
}
