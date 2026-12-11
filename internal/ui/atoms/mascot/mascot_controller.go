// mascot_controller.go 实现 Mascot 主线程动画状态机控制器：
// 首帧静位 420ms 缓入、任意态切换 420ms 无缝融合、临界阻尼悬停视线弹簧与终态/静息/Pixel 25fps 帧率调度停钟。
package mascot

import (
	"math"
	"time"
)

type mascotController struct {
	variant    Variant
	state      State
	stateSince time.Time
	originTime time.Time
	seed       uint32
	staticMode bool
	paused     bool
	reduced    bool

	pendingIntro bool
	blending     bool
	blendStart   time.Time
	fromPose     Pose
	lastPose     Pose
	hasLast      bool

	pointerHover, hostHovered, hasPointer bool
	targetLookX, targetLookY              float32
	lookX, lookY, velX, velY              float32
	lastSpringAt                          time.Time
	lastW, lastH                          float32
}

type mascotControllerOpts struct {
	variant    Variant
	initState  State
	seed       uint32
	staticMode bool
	paused     bool
	reduced    bool
	hovered    bool
	now        time.Time
}

type mascotHoverState struct {
	pointerHover bool
	hostHovered  bool
	hasPointer   bool
}

func newMascotController(opts mascotControllerOpts) *mascotController {
	now := opts.now
	if now.IsZero() {
		now = time.Unix(0, 0)
	}
	ctrl := &mascotController{
		variant: opts.variant, state: opts.initState, stateSince: now, originTime: now, seed: opts.seed,
		staticMode: opts.staticMode, paused: opts.paused, reduced: opts.reduced,
		hostHovered: opts.hovered, lastSpringAt: now,
	}
	isTerminal := opts.initState == StateDone || opts.initState == StateError || opts.initState == StateStopped
	if opts.staticMode || opts.reduced || isTerminal {
		ctrl.stateSince = now.Add(-2 * time.Second)
	} else {
		ctrl.pendingIntro = true
		ctrl.fromPose = StaticPose(opts.initState)
	}
	return ctrl
}

func (m *mascotController) setState(next State, now time.Time) {
	next = NormalizeState(next)
	if next == m.state {
		return
	}
	if now.IsZero() {
		now = m.originTime
	}
	snap := m.snapshot(now, m.reduced)
	m.pendingIntro, m.fromPose, m.hasLast = false, snap, true
	m.blending, m.blendStart, m.state, m.stateSince = true, now, next, now
}

func (m *mascotController) setHover(hv mascotHoverState, now time.Time) {
	m.pointerHover, m.hostHovered, m.hasPointer = hv.pointerHover, hv.hostHovered, hv.hasPointer
	if !hv.pointerHover && !hv.hostHovered {
		m.targetLookX, m.targetLookY = 0, 0
	} else if !hv.hasPointer && hv.hostHovered {
		m.targetLookX, m.targetLookY = 0.25, -0.20
	}
	m.lastSpringAt = now
}

func (m *mascotController) setPointerLocal(x, y float32, now time.Time) {
	w, h := max(m.lastW, 24), max(m.lastH, 24)
	m.pointerHover, m.hasPointer = true, true
	m.targetLookX = max(-1, min(1, (x/w)*2-1))
	m.targetLookY = max(-1, min(1, (y/h)*2-1))
	if m.lastSpringAt.IsZero() {
		m.lastSpringAt = now
	}
}

func (m *mascotController) snapshot(now time.Time, reduced bool) Pose {
	if reduced {
		return StaticPose(m.state)
	}
	if m.pendingIntro {
		return m.fromPose
	}
	if m.hasLast && !m.blending {
		return m.lastPose
	}
	target := EvaluatePose(m.state, now.Sub(m.originTime), now.Sub(m.stateSince), m.seed, m.staticMode, false)
	applyHoverLook(&target, m.state, m.lookX, m.lookY)
	if m.blending {
		if bt := float32(now.Sub(m.blendStart)) / float32(BlendDuration); bt < 1 {
			return BlendPose(m.fromPose, target, easeInOutCubic(clamp01(bt)))
		}
	}
	return target
}

func (m *mascotController) sample(now time.Time, reduced bool) (Pose, float32) {
	if reduced {
		m.pendingIntro, m.blending = false, false
		m.lookX, m.lookY, m.velX, m.velY = 0, 0, 0, 0
		p := StaticPose(m.state)
		m.lastPose, m.hasLast = p, true
		return p, 0
	}
	if m.pendingIntro {
		m.pendingIntro, m.blending = false, true
		m.blendStart, m.originTime, m.stateSince, m.lastSpringAt = now, now, now, now
	}
	springMoving := m.stepSpring(now)
	elapsed, since := now.Sub(m.originTime), now.Sub(m.stateSince)
	target := EvaluatePose(m.state, elapsed, since, m.seed, m.staticMode, false)
	applyHoverLook(&target, m.state, m.lookX, m.lookY)

	out, blendingNow := target, false
	if m.blending {
		if bt := float32(now.Sub(m.blendStart)) / float32(BlendDuration); bt < 1 {
			out, blendingNow = BlendPose(m.fromPose, target, easeInOutCubic(clamp01(bt))), true
		} else {
			m.blending = false
		}
	}
	m.lastPose, m.hasLast = out, true
	if m.paused {
		return out, 0
	}
	if blendingNow || springMoving {
		if m.variant == VariantPixel {
			return out, pixelFrameRate
		}
		return out, activeFrameRate
	}
	return out, m.desiredFPS(since, elapsed)
}

func criticalSpringStep(pos, vel, target float32, omega, dt float64) (float32, float32) {
	x0, v0 := float64(pos-target), float64(vel)
	e := math.Exp(-omega * dt)
	c2 := v0 + omega*x0
	x := (x0 + c2*dt) * e
	v := (c2 - omega*(x0+c2*dt)) * e
	return target + float32(x), float32(v)
}

func (m *mascotController) stepSpring(now time.Time) bool {
	tx, ty := m.targetLookX, m.targetLookY
	if !m.pointerHover && !m.hostHovered {
		tx, ty = 0, 0
	}
	if m.lastSpringAt.IsZero() || !now.After(m.lastSpringAt) {
		m.lastSpringAt = now
		return math.Abs(float64(tx-m.lookX)) > 0.004 || math.Abs(float64(ty-m.lookY)) > 0.004
	}
	dt := min(0.08, now.Sub(m.lastSpringAt).Seconds())
	m.lastSpringAt = now
	const omega = 16.0
	m.lookX, m.velX = criticalSpringStep(m.lookX, m.velX, tx, omega, dt)
	m.lookY, m.velY = criticalSpringStep(m.lookY, m.velY, ty, omega, dt)
	sx := math.Abs(float64(tx-m.lookX)) < 0.003 && math.Abs(float64(m.velX)) < 0.01
	sy := math.Abs(float64(ty-m.lookY)) < 0.003 && math.Abs(float64(m.velY)) < 0.01
	if sx {
		m.lookX, m.velX = tx, 0
	}
	if sy {
		m.lookY, m.velY = ty, 0
	}
	return !(sx && sy)
}

func (m *mascotController) desiredFPS(since, elapsed time.Duration) float32 {
	if m.variant == VariantPixel {
		return m.desiredPixelFPS(since)
	}
	switch m.state {
	case StateListening, StateThinking, StateWriting:
		return activeFrameRate
	case StateDone:
		if since < doneSettleDuration {
			return activeFrameRate
		}
		return 0
	case StateError:
		limit := errorShakeDuration
		if m.variant == VariantGhost {
			limit = ghostErrorSettleDuration
		}
		if since < limit {
			return activeFrameRate
		}
		return 0
	case StateStopped:
		return 0
	default:
		if m.staticMode {
			return 0
		}
		if b, gx, gy := idleBlinkAndGlance(elapsed.Seconds(), m.seed); b > 0.01 || gx != 0 || gy != 0 {
			return activeFrameRate
		}
		return idleBreathFrameRate
	}
}

func (m *mascotController) desiredPixelFPS(since time.Duration) float32 {
	switch m.state {
	case StateListening, StateThinking, StateWriting:
		return pixelFrameRate
	case StateDone:
		if since < doneSettleDuration {
			return pixelFrameRate
		}
		return 0
	case StateError:
		if since < errorShakeDuration {
			return pixelFrameRate
		}
		return 0
	case StateStopped:
		return 0
	default:
		if m.staticMode {
			return 0
		}
		return pixelFrameRate
	}
}
