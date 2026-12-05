// native_scroll_physics.go 实现 macOS 原生滚动纯物理状态机：
// 中段触控板与外接鼠标滚轮 100% 交还 MyGo 原生 Pass 2 通道（120Hz 零拦截、1-pass、安全跨 ui.List 未测量行、自动打断 ScrollTo），
// 仅在容器边界叠加 Apple c=0.55 橡皮筋拉伸、临界阻尼闭式弹簧回弹、惯性/滚轮单次撞边缓冲，并通过内层认领与 GuardNested 彻底消除嵌套抢跑与穿透。
package layout

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	bounceSpringOmega      = float64(14.14)        // Apple 临界阻尼弹簧角频率（~360ms 无过冲归零）
	touchReleaseIdleWindow = 75 * time.Millisecond // 触控板手指停顿抬手判定窗口
	nestedIdleGap          = 220 * time.Millisecond
	nestedMomentumGap      = 500 * time.Millisecond
	nestedWheelGlideWindow = 160 * time.Millisecond // 覆盖 MyGo 原生 150ms 滚轮平滑动画
	innerScrollClaimWindow = 2 * time.Millisecond   // 真机同笔事件 Pass 1 微秒级跨层认领窗口
	maxRubberbandVisual    = float32(96)            // 单侧最大橡皮筋拉伸像素
	maxBounceImpactVel     = float32(1500)          // 惯性/滚轮撞边最大弹簧初速度
	wheelImpactBoost       = float32(2.4)           // 外接鼠标撞边微回弹系数
)

// innerScrollClaim 挂在根上下文上，在 Pass 1 由内向外遍历同一笔 InputScroll 时记录内层可滚控件认领。
type innerScrollClaim struct {
	at                time.Time
	dx, dy            float32
	precise, momentum bool
}

func (cl *innerScrollClaim) mark(ev ui.InputEvent) {
	cl.at, cl.dx, cl.dy, cl.precise, cl.momentum = ev.Time, ev.DX, ev.DY, ev.Precise, ev.Momentum
}

func (cl *innerScrollClaim) matched(ev ui.InputEvent) bool {
	if cl.at.IsZero() {
		return false
	}
	d := ev.Time.Sub(cl.at)
	return d >= 0 && d < innerScrollClaimWindow && cl.dx == ev.DX && cl.dy == ev.DY && cl.precise == ev.Precise && cl.momentum == ev.Momentum
}

type nativeScrollPhysics struct {
	overRaw         float32
	overVisual      float32
	overVel         float32
	bouncing        bool
	lastTouchAt     time.Time
	lastEventAt     time.Time
	lastScrollVel   float32
	momentumBounced bool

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

func (ph *nativeScrollPhysics) cancelBounce() {
	ph.overRaw, ph.overVisual, ph.overVel = 0, 0, 0
	ph.bouncing, ph.momentumBounced = false, false
}

func (ph *nativeScrollPhysics) resetNested() {
	ph.nestedLockDir, ph.nestedWasMomentum, ph.glideDir = 0, false, 0
}

func scrollDir(dy float32) int {
	if dy < 0 {
		return -1
	}
	return 1
}

func clampRubberband(raw, viewH float32) float32 {
	dim := max(viewH, 160)
	lim := min(maxRubberbandVisual, dim*0.24)
	return max(-lim, min(lim, ui.Rubberband(raw, 0, 0, dim)))
}

// stepCriticallyDamped 解析求解临界阻尼弹簧一步（帧率无关、永不震荡发散）。
func stepCriticallyDamped(x0, v0, omega, dt float64) (x, v float64) {
	if dt <= 0 {
		return x0, v0
	}
	if dt > 0.05 {
		dt = 0.05
	}
	e := math.Exp(-omega * dt)
	c2 := v0 + omega*x0
	x = (x0 + c2*dt) * e
	v = (v0 - omega*c2*dt) * e
	return x, v
}

// stepPhysics 仅推进纯 GPU 橡皮筋弹簧回弹（绝不改写 ScrollState.Y，保证 1-pass 零重排），返回当前越界像素位移。
func (ph *nativeScrollPhysics) stepPhysics(c *ui.Context, st *ui.ScrollState, opts NativeScrollOptions) float32 {
	now := c.Now()
	if opts.Reduced || st == nil {
		ph.cancelBounce()
		ph.lastStepAt = now
		if st != nil {
			ph.lastY, ph.hasLastY = st.Y, true
		}
		return 0
	}

	// 检测程序化 ScrollTo 或任意外部 st.Y 跳变（含顶底端点直跳）：橡皮筋期间不改 st.Y，一旦跳变立即清理回弹。
	if !ph.hasLastY {
		ph.lastY, ph.hasLastY = st.Y, true
	} else {
		if st.Scrolling() || abs32(st.Y-ph.lastY) > 1 {
			ph.cancelBounce()
		}
		ph.lastY = st.Y
	}

	dt := float64(0)
	if !ph.lastStepAt.IsZero() && now.After(ph.lastStepAt) {
		dt = now.Sub(ph.lastStepAt).Seconds()
	}
	ph.lastStepAt = now

	animating := false

	// 1. 触控板手指停顿超 75ms 自动清零亚像素或启动临界阻尼弹簧回弹。
	if !ph.bouncing && (abs32(ph.overVisual) > 0 || abs32(ph.overRaw) > 0) {
		idle := now.Sub(ph.lastTouchAt)
		if idle >= touchReleaseIdleWindow {
			if abs32(ph.overVisual) <= 0.25 {
				ph.cancelBounce()
			} else {
				ph.bouncing, ph.overRaw, ph.overVel = true, 0, 0
				animating = true
			}
		} else {
			c.After(touchReleaseIdleWindow - idle)
		}
	}

	// 2. 推进临界阻尼弹簧回弹（收敛停止阈值 0.05 与渲染阈值完全一致，且防穿零过冲）。
	if ph.bouncing {
		if dt > 0 {
			prevOver := ph.overVisual
			nx, nv := stepCriticallyDamped(float64(prevOver), float64(ph.overVel), bounceSpringOmega, dt)
			// 数学兜底：若出现反向穿零过冲，立即精准归零防止弹至对侧边界。
			if (prevOver < 0 && nx > 0) || (prevOver > 0 && nx < 0) {
				ph.cancelBounce()
				return 0
			}
			ph.overVisual, ph.overVel = float32(nx), float32(nv)
		}
		if abs32(ph.overVisual) < 0.05 && abs32(ph.overVel) < 4 {
			ph.cancelBounce()
		} else {
			animating = true
		}
	}

	if animating {
		c.AnimationFrame()
	}
	return ph.overVisual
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
		return false
	}
	// 已被内层可滚控件（内层 NativeScroll / TextArea）认领，外层绝不抢跑。
	if claim != nil && claim.matched(ev) {
		return false
	}
	if st.MaxY <= 0.5 {
		ph.cancelBounce()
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
		if d := float32(now.Sub(ph.lastEventAt).Seconds()); d > 0.002 && d < 0.12 {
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
		ph.momentumBounced = false
	}
	instVel := max(-maxBounceImpactVel, min(maxBounceImpactVel, ev.DY/dt))
	if abs32(instVel) > 10 {
		ph.lastScrollVel = ph.lastScrollVel*0.35 + instVel*0.65
	}

	hasOver := abs32(ph.overVisual) > 0.05 || abs32(ph.overRaw) > 0.05
	// 处于橡皮筋拉伸或回弹途中：手指继续推拉或惯性反转均平滑衔接，绝不悬空抖动。
	if !opts.Reduced && !opts.DisableBounce && hasOver {
		if ev.Momentum {
			// 无论同向还是反向惯性，均只以零初速度启动一次平滑临界阻尼归零，绝不反复注入速度导致穿零过冲。
			if !ph.bouncing {
				ph.bouncing, ph.overRaw, ph.overVel = true, 0, 0
			}
			return true
		}
		if ph.bouncing {
			ph.bouncing, ph.overVel = false, 0
			ph.overRaw = ph.overVisual * 1.45
		}
		prevSign := ph.overRaw
		if prevSign == 0 {
			prevSign = ph.overVisual
		}
		nextRaw := ph.overRaw + ev.DY
		if (prevSign < 0 && nextRaw >= 0) || (prevSign > 0 && nextRaw <= 0) {
			ph.cancelBounce()
			st.Y = min(st.MaxY, max(float32(0), st.Y+nextRaw))
			ph.lastY = st.Y
			return true
		}
		ph.overRaw = nextRaw
		ph.overVisual = clampRubberband(ph.overRaw, viewH)
		ph.lastTouchAt = now
		return true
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
		ph.bouncing, ph.overVel = false, 0
		ph.overRaw += ev.DY
		ph.overVisual = clampRubberband(ph.overRaw, viewH)
		ph.lastTouchAt = now
		return true
	}
	if !ph.momentumBounced {
		ph.momentumBounced = true
		impact := ph.lastScrollVel
		if (atTopPush && impact > 0) || (atBotPush && impact < 0) {
			impact = instVel
		}
		if abs32(impact) > 120 {
			ph.bouncing, ph.overRaw = true, 0
			ph.overVel = max(-maxBounceImpactVel*0.55, min(maxBounceImpactVel*0.55, impact*0.42))
		}
	}
	return true
}

func (ph *nativeScrollPhysics) handleDiscreteWheel(ev ui.InputEvent, st *ui.ScrollState, opts NativeScrollOptions, claim *innerScrollClaim) bool {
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
	if opts.Reduced || opts.DisableBounce || opts.DisableWheel {
		return false
	}
	// 外接鼠标已抵顶/底时给予轻微临界阻尼撞边缓冲（不修改 st.Y）。
	ph.bouncing, ph.overRaw = true, 0
	bump := max(-420, min(420, ev.DY*wheelImpactBoost))
	ph.overVel = max(-520, min(520, ph.overVel*0.35+bump))
	return true
}
