// welcome_logo_motion.go 实现欢迎页双瓣羽毛 Logo 的羽根阻尼弹簧物理、落羽入场、悬停微风偏光与点击轻弹状态机。
package running

import (
	"math"
	"time"
)

const (
	// 上下羽瓣各自在原图坐标系中的左下角羽根旋转支点（由 512×512 logo.png 实测提取）。
	welcomePivotUpperX float32 = 0.127
	welcomePivotUpperY float32 = 0.721
	welcomePivotLowerX float32 = 0.080
	welcomePivotLowerY float32 = 0.943

	// 默认极淡偏光珠光上限（对应预览页确认的 24% 档位，兼顾材质感与克制）。
	welcomeLusterPeak float32 = 0.24

	// 单帧步进时长上限，避免切回前台或卡顿后弹簧一步发散。
	welcomeMaxStepSeconds = 0.04

	// 欢迎页 Logo 标准基准尺寸，用于按 70px/56px 等比缩放位移幅度。
	welcomeLogoRefSize float32 = 70.0
)

type welcomeBladeSpring struct {
	rot, vRot     float32
	dx, vDx       float32
	dy, vDy       float32
	scale, vScale float32
	stiffness     float32
	damping       float32
}

type welcomeBladeTarget struct {
	rot, dx, dy, scale float32
}

// welcomeBladePose 描述单瓣羽毛在一帧内的归一化渲染姿态与透明度。
type welcomeBladePose struct {
	dxNorm, dyNorm float32
	rotRad         float32
	invScale       float32
	alpha          float32
}

// welcomeLogoFrame 汇总单帧绘制上下双瓣羽毛所需的全部着色器参数。
type welcomeLogoFrame struct {
	upper       welcomeBladePose
	lower       welcomeBladePose
	lightX      float32
	lightY      float32
	lusterAlpha float32
	sheenPos    float32
	sheenAlpha  float32
	hoverGlow   float32
}

// welcomeLogoInitSpec 描述欢迎页 Logo 动效状态机的初始化参数。
type welcomeLogoInitSpec struct {
	Now          time.Time
	PlayEntrance bool
	Reduced      bool
}

// welcomeLogoMotion 维护欢迎页双瓣羽毛的纯数学动效状态，所有读写均在主线程进行，停稳后自动回到 0fps。
type welcomeLogoMotion struct {
	upper welcomeBladeSpring
	lower welcomeBladeSpring

	hovered      bool
	cursorX      float32
	cursorY      float32
	cursorNormDX float32
	cursorNormDY float32

	lusterMix  float32
	brightness float32
	lightX     float32
	lightY     float32

	entranceStart time.Time
	sheenStart    time.Time
	sheenDuration time.Duration
	sheenStrength float32
	lastFrameAt   time.Time
}

func newWelcomeLogoMotion(spec welcomeLogoInitSpec) *welcomeLogoMotion {
	m := &welcomeLogoMotion{
		upper:   welcomeBladeSpring{scale: 1, stiffness: 112, damping: 13.5},
		lower:   welcomeBladeSpring{scale: 1, stiffness: 132, damping: 16.5},
		cursorX: 0.58,
		cursorY: 0.42,
		lightX:  0.62,
		lightY:  0.36,
	}
	if spec.PlayEntrance && !spec.Reduced {
		m.triggerEntrance(spec.Now)
	}
	return m
}

func (m *welcomeLogoMotion) triggerEntrance(now time.Time) {
	m.entranceStart = now
	m.sheenStart = now.Add(220 * time.Millisecond)
	m.sheenDuration = 720 * time.Millisecond
	m.sheenStrength = 0.92
	m.lastFrameAt = time.Time{}

	m.upper.rot, m.upper.vRot = -4.2, 0
	m.upper.dx, m.upper.vDx = 1.2, 0
	m.upper.dy, m.upper.vDy = -6.5, 0
	m.upper.scale, m.upper.vScale = 0.96, 0

	m.lower.rot, m.lower.vRot = 2.4, 0
	m.lower.dx, m.lower.vDx = -0.6, 0
	m.lower.dy, m.lower.vDy = -4.0, 0
	m.lower.scale, m.lower.vScale = 0.97, 0
}

func (m *welcomeLogoMotion) snapToRest() {
	m.entranceStart = time.Time{}
	m.sheenStart = time.Time{}
	m.lastFrameAt = time.Time{}
	m.upper.resetRest()
	m.lower.resetRest()
	m.lusterMix = 0
	m.brightness = 0
	m.lightX = 0.62
	m.lightY = 0.36
}

func (sp *welcomeBladeSpring) resetRest() {
	sp.rot, sp.vRot = 0, 0
	sp.dx, sp.vDx = 0, 0
	sp.dy, sp.vDy = 0, 0
	sp.scale, sp.vScale = 1, 0
}

func (m *welcomeLogoMotion) setHovered(in bool, reduced bool) bool {
	if reduced {
		m.hovered = in
		m.snapToRest()
		return false
	}
	if m.hovered == in {
		return false
	}
	m.hovered = in
	m.lastFrameAt = time.Time{}
	return true
}

func (m *welcomeLogoMotion) setPointer(localX, localY, boxW, boxH float32, reduced bool) bool {
	if boxW <= 0 || boxH <= 0 {
		return false
	}
	nx := clampF32(localX/boxW, 0, 1)
	ny := clampF32(localY/boxH, 0, 1)
	m.cursorX = nx
	m.cursorY = ny
	m.cursorNormDX = clampF32((nx-0.5)/0.375, -1, 1)
	m.cursorNormDY = clampF32((ny-0.5)/0.375, -1, 1)
	if reduced {
		return false
	}
	return m.hovered
}

func (m *welcomeLogoMotion) triggerClickFlick(now time.Time, reduced bool) bool {
	if reduced {
		m.snapToRest()
		return false
	}
	m.upper.vRot -= 88
	m.upper.vDy -= 24
	m.lower.vRot += 40
	m.lower.vDy -= 10
	if m.lusterMix < 0.95 {
		m.lusterMix = 0.95
	}
	m.sheenStart = now
	m.sheenDuration = 640 * time.Millisecond
	m.sheenStrength = 1.05
	m.lastFrameAt = time.Time{}
	return true
}

// step 推进一帧双瓣阻尼弹簧与光泽包络，返回当前帧渲染参数及是否仍需继续推进下一帧（false 即回 0fps）。
func (m *welcomeLogoMotion) step(now time.Time, logoSize float32, reduced bool) (welcomeLogoFrame, bool) {
	if logoSize <= 0 {
		logoSize = welcomeLogoRefSize
	}
	if reduced {
		m.snapToRest()
		return m.buildFrame(logoSize, 1, 1, -1, 0), false
	}

	dt := float32(1.0 / 60.0)
	if !m.lastFrameAt.IsZero() {
		sec := now.Sub(m.lastFrameAt).Seconds()
		if sec > 0 {
			dt = float32(math.Min(sec, welcomeMaxStepSeconds))
		}
	}
	m.lastFrameAt = now

	sizeRatio := logoSize / welcomeLogoRefSize
	uT, lT, targetLuster, targetBright, uAlpha, lAlpha, ongoing := m.computeTargets(now, sizeRatio)

	m.upper.step(uT, dt)
	m.lower.step(lT, dt)

	k := float32(1 - math.Exp(float64(-9.5*dt)))
	m.lusterMix += (targetLuster - m.lusterMix) * k
	m.brightness += (targetBright - m.brightness) * k

	wantLX, wantLY := float32(0.62), float32(0.36)
	if m.hovered {
		wantLX, wantLY = m.cursorX, m.cursorY
	}
	m.lightX += (wantLX - m.lightX) * k
	m.lightY += (wantLY - m.lightY) * k

	sheenPos, sheenAlpha, sheenActive := m.evalSheen(now)
	keepRunning := ongoing || sheenActive
	if !m.upper.settled(uT) || !m.lower.settled(lT) {
		keepRunning = true
	}
	if absF32(m.lusterMix-targetLuster) > 0.004 ||
		absF32(m.brightness-targetBright) > 0.003 ||
		absF32(m.lightX-wantLX) > 0.004 ||
		absF32(m.lightY-wantLY) > 0.004 {
		keepRunning = true
	}

	if !keepRunning {
		// 停帧收敛瞬间消除浮点残差，保证稳态 0fps 时双瓣精确归位。
		m.upper.snapTarget(uT)
		m.lower.snapTarget(lT)
		m.lusterMix = targetLuster
		m.brightness = targetBright
		m.lightX = wantLX
		m.lightY = wantLY
		m.lastFrameAt = time.Time{}
	}

	return m.buildFrame(logoSize, uAlpha, lAlpha, sheenPos, sheenAlpha), keepRunning
}

func (m *welcomeLogoMotion) computeTargets(now time.Time, sizeRatio float32) (
	uT, lT welcomeBladeTarget,
	targetLuster, targetBright float32,
	uAlpha, lAlpha float32,
	ongoing bool,
) {
	uT = welcomeBladeTarget{scale: 1}
	lT = welcomeBladeTarget{scale: 1}
	uAlpha, lAlpha = 1, 1

	if !m.entranceStart.IsZero() {
		dtMs := float32(now.Sub(m.entranceStart).Seconds() * 1000)
		const lowerDur = 540.0
		const upperDelay = 58.0
		const upperDur = 620.0
		if dtMs < upperDelay+upperDur+40 {
			ongoing = true
		} else {
			m.entranceStart = time.Time{}
		}
		lAlpha = smoothstepF32(0, 260, dtMs)
		uAlpha = smoothstepF32(upperDelay, upperDelay+280, dtMs)

		lp := quintOutF32(dtMs / lowerDur)
		up := quintOutF32((dtMs - upperDelay) / upperDur)
		lT.rot += (1 - lp) * 2.1
		lT.dy += (1 - lp) * (-3.2 * sizeRatio)
		uT.rot += (1 - up) * (-3.8)
		uT.dy += (1 - up) * (-5.5 * sizeRatio)

		entLuster := float32(math.Sin(float64(clampF32(dtMs/760.0, 0, 1))*math.Pi)) * 0.65
		if entLuster > targetLuster {
			targetLuster = entLuster
		}
	}

	if m.hovered {
		dx := clampF32(m.cursorNormDX, -1, 1)
		dy := clampF32(m.cursorNormDY, -1, 1)

		uT.rot += -1.9 + dx*1.45 - dy*0.7
		uT.dy += (-1.3 + dy*0.7) * sizeRatio
		uT.dx += dx * 0.7 * sizeRatio
		uT.scale = 1.015

		lT.rot += 0.55 + dx*0.75 - dy*0.35
		lT.dy += (-0.45 + dy*0.35) * sizeRatio
		lT.dx += dx * 0.35 * sizeRatio
		lT.scale = 1.006

		targetLuster = 1.0
		targetBright = 0.08
	}

	return uT, lT, targetLuster, targetBright, uAlpha, lAlpha, ongoing
}

func (m *welcomeLogoMotion) evalSheen(now time.Time) (pos, alpha float32, active bool) {
	if m.sheenStart.IsZero() || m.sheenDuration <= 0 {
		return -1, 0, false
	}
	st := float32(now.Sub(m.sheenStart).Seconds() / m.sheenDuration.Seconds())
	if st < 0 {
		// 入场后 220ms 才起扫掠光，等待期保持帧循环唤醒。
		return -1, 0, true
	}
	if st > 1 {
		m.sheenStart = time.Time{}
		return -1, 0, false
	}
	eased := cubicOutF32(st)
	pos = -0.35 + eased*1.75
	alpha = float32(math.Sin(float64(st)*math.Pi)) * m.sheenStrength
	return pos, alpha, true
}

func (m *welcomeLogoMotion) buildFrame(logoSize, uAlpha, lAlpha, sheenPos, sheenAlpha float32) welcomeLogoFrame {
	lusterAlpha := welcomeLusterPeak * clampF32(m.lusterMix+sheenAlpha*0.42, 0, 1)
	return welcomeLogoFrame{
		upper:       m.upper.toPose(logoSize, uAlpha),
		lower:       m.lower.toPose(logoSize, lAlpha),
		lightX:      m.lightX,
		lightY:      m.lightY,
		lusterAlpha: lusterAlpha,
		sheenPos:    sheenPos,
		sheenAlpha:  sheenAlpha,
		hoverGlow:   m.brightness,
	}
}

func (sp *welcomeBladeSpring) step(tgt welcomeBladeTarget, dt float32) {
	stepScalar := func(pos, vel *float32, target float32) {
		force := (target - *pos) * sp.stiffness
		damp := *vel * sp.damping
		*vel += (force - damp) * dt
		*pos += *vel * dt
	}
	stepScalar(&sp.rot, &sp.vRot, tgt.rot)
	stepScalar(&sp.dx, &sp.vDx, tgt.dx)
	stepScalar(&sp.dy, &sp.vDy, tgt.dy)
	stepScalar(&sp.scale, &sp.vScale, tgt.scale)
}

func (sp *welcomeBladeSpring) settled(tgt welcomeBladeTarget) bool {
	return absF32(sp.rot-tgt.rot) < 0.015 && absF32(sp.vRot) < 0.05 &&
		absF32(sp.dx-tgt.dx) < 0.015 && absF32(sp.vDx) < 0.05 &&
		absF32(sp.dy-tgt.dy) < 0.015 && absF32(sp.vDy) < 0.05 &&
		absF32(sp.scale-tgt.scale) < 0.0005 && absF32(sp.vScale) < 0.002
}

func (sp *welcomeBladeSpring) snapTarget(tgt welcomeBladeTarget) {
	sp.rot, sp.vRot = tgt.rot, 0
	sp.dx, sp.vDx = tgt.dx, 0
	sp.dy, sp.vDy = tgt.dy, 0
	sp.scale, sp.vScale = tgt.scale, 0
}

func (sp *welcomeBladeSpring) toPose(logoSize, alpha float32) welcomeBladePose {
	sc := sp.scale
	if sc <= 0.01 {
		sc = 1
	}
	return welcomeBladePose{
		dxNorm:   sp.dx / logoSize,
		dyNorm:   sp.dy / logoSize,
		rotRad:   sp.rot * (math.Pi / 180.0),
		invScale: 1.0 / sc,
		alpha:    clampF32(alpha, 0, 1),
	}
}

func clampF32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func absF32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func cubicOutF32(t float32) float32 {
	u := 1 - clampF32(t, 0, 1)
	return 1 - u*u*u
}

func quintOutF32(t float32) float32 {
	u := 1 - clampF32(t, 0, 1)
	return 1 - u*u*u*u*u
}

func smoothstepF32(edge0, edge1, x float32) float32 {
	if edge1 <= edge0 {
		if x >= edge1 {
			return 1
		}
		return 0
	}
	t := clampF32((x-edge0)/(edge1-edge0), 0, 1)
	return t * t * (3 - 2*t)
}
