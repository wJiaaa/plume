// mascot_pose.go 实现 AI Mascot 的 6 态 + stopped 连续无缝运动学方程、确定性自然眨眼（偶发 160ms 双眨）
// 与轻瞥、临界阻尼视线弹簧步进、以及用于 420ms 状态融合的 Pose 连续插值函数。
package mascot

import (
	"math"
	"time"
)

// Pose 描述小精灵在某一帧的完整连续几何与表情姿态（归一化 100×100 视图空间）。
type Pose struct {
	BodyX, BodyY, BodyTilt     float32
	BodyScaleX, BodyScaleY     float32
	Desaturate, BodyAlpha      float32
	EyeOffsetX, EyeOffsetY     float32
	EyeScaleX, EyeScaleY       float32
	EyeSpacing                 float32
	HappyWeight, WorryWeight   float32
	SleepWeight, SparkleWeight float32
	SparkleSpin                float32
	DotX, DotY, DotRadius      float32
	DotAlpha, DotForeground    float32
	DotInkMix, DotAccentMix    float32
	DotPulseRing               float32
	DotTrailAlpha              float32
	DotTrailStart, DotTrailEnd float32
	GroundAlpha, GroundScale   float32
	WritingBaseline            float32
}

// StaticPose 返回 ReduceMotion 或首帧落位时每种状态最具辨识度的静态代表姿态。
func StaticPose(st State) Pose {
	return EvaluatePose(st, 0, 2*time.Second, 0, true, true)
}

// EvaluatePose 纯函数计算任意状态在给定绝对时间与入态时长下的连续姿态，便于确定性单测。
func EvaluatePose(st State, elapsed, since time.Duration, seed uint32, staticIdle, reduced bool) Pose {
	st = NormalizeState(st)
	base := Pose{
		BodyScaleX: 1, BodyScaleY: 1, BodyAlpha: 1, EyeScaleX: 1, EyeScaleY: 1, EyeSpacing: 1,
		DotX: 80, DotY: 24, DotRadius: 5.2, DotAlpha: 0.95, DotForeground: 1, GroundAlpha: 1, GroundScale: 1,
	}
	if reduced {
		return staticRepresentativePose(st, base)
	}
	t, sSec := elapsed.Seconds(), max(0.0, since.Seconds())
	phaseOff := float64(seed%1000) * 0.0062831853
	switch st {
	case StateIdle:
		if staticIdle {
			return staticRepresentativePose(StateIdle, base)
		}
		return evalIdlePose(base, t, phaseOff, seed)
	case StateListening:
		return evalListeningPose(base, t, phaseOff)
	case StateThinking:
		return evalThinkingPose(base, t, phaseOff)
	case StateWriting:
		return evalWritingPose(base, t, phaseOff)
	case StateDone:
		return evalDonePose(base, sSec)
	case StateError:
		return evalErrorPose(base, sSec)
	case StateStopped:
		return staticRepresentativePose(StateStopped, base)
	default:
		return base
	}
}

func staticRepresentativePose(st State, p Pose) Pose {
	switch st {
	case StateListening:
		p.BodyTilt, p.BodyY, p.BodyScaleX, p.BodyScaleY = 5.4, -1.6, 1.03, 1.03
		p.EyeScaleX, p.EyeScaleY, p.EyeOffsetY = 1.24, 1.22, -1.2
		p.DotX, p.DotY, p.DotRadius, p.DotAccentMix, p.DotPulseRing = 80, 21, 5.8, 0.90, 0.50
	case StateThinking:
		p.BodyTilt, p.BodyY, p.EyeOffsetX, p.EyeOffsetY = -6.8, -0.6, 2.0, -5.4
		p.DotX, p.DotY, p.DotRadius, p.DotForeground, p.DotInkMix = 71, 13, 5.3, 1, 0.20
	case StateWriting:
		p.BodyTilt, p.BodyY, p.EyeOffsetX, p.EyeOffsetY = 5.8, -1.8, 3.2, 5.2
		p.DotX, p.DotY, p.DotRadius, p.DotForeground, p.DotInkMix = 68, 86.5, 4.4, 1, 0.45
		p.DotTrailAlpha, p.DotTrailStart, p.DotTrailEnd, p.WritingBaseline = 0.88, 26, 68, 1
	case StateDone:
		p.HappyWeight, p.SparkleWeight = 1, 1
		p.DotX, p.DotY, p.DotRadius, p.DotAccentMix = 80, 20, 7.2, 0.58
	case StateError:
		p.WorryWeight, p.BodyTilt, p.BodyY = 1, -2.5, 1.2
		p.EyeScaleX, p.EyeScaleY, p.EyeOffsetY = 0.94, 0.84, 1.8
		p.DotX, p.DotY, p.DotRadius, p.DotAlpha = 78, 35, 4.1, 0.72
	case StateStopped:
		p.Desaturate, p.BodyAlpha, p.BodyY, p.SleepWeight = 0.72, 0.84, 1.4, 1
		p.DotX, p.DotY, p.DotRadius, p.DotAlpha, p.GroundAlpha = 78, 34, 3.8, 0.28, 0.55
	}
	return p
}

func evalIdlePose(p Pose, t, phaseOff float64, seed uint32) Pose {
	breath := math.Sin(t*1.65+phaseOff)*0.78 + math.Sin(t*0.72+phaseOff*1.7)*0.22
	p.BodyY = float32(-2.1 * breath)
	p.BodyTilt = float32(1.5 * math.Sin(t*0.92+phaseOff*0.6))
	p.BodyScaleX, p.BodyScaleY = 1+float32(0.014*breath), 1-float32(0.014*breath)
	p.GroundScale = 1 - float32(0.045*breath)
	blink, gx, gy := idleBlinkAndGlance(t, seed)
	p.EyeScaleY, p.EyeOffsetX, p.EyeOffsetY = 1-0.90*blink, gx, gy
	dotFloat := math.Sin(t*1.65+phaseOff-0.55)*0.8 + math.Sin(t*0.83+phaseOff)*0.2
	p.DotX, p.DotY, p.DotRadius = 80+float32(1.1*math.Cos(t*0.85+phaseOff)), 24+float32(-2.6*dotFloat), 5.2+float32(0.25*dotFloat)
	return p
}

func evalListeningPose(p Pose, t, phaseOff float64) Pose {
	sway := math.Sin(t*2.4 + phaseOff)
	p.BodyTilt, p.BodyY = 5.4+float32(1.1*sway), -1.8+float32(-0.9*math.Sin(t*2.8+phaseOff))
	p.BodyScaleX, p.BodyScaleY = 1.03+float32(0.016*sway), 1.03+float32(0.012*math.Cos(t*2.4+phaseOff))
	p.EyeScaleX, p.EyeScaleY, p.EyeOffsetY = 1.24, 1.22, -1.2
	u := math.Mod(t/1.35+phaseOff/(2*math.Pi), 1)
	if u < 0 {
		u += 1
	}
	pulse := float32(min(1.0, math.Exp(-math.Pow((u-0.18)/0.09, 2))+0.65*math.Exp(-math.Pow((u-0.38)/0.10, 2))))
	p.DotX, p.DotY = 80, 21+float32(-1.3*pulse)
	p.DotRadius, p.DotAccentMix, p.DotPulseRing = 5.1+2.0*pulse, 0.68+0.32*pulse, float32(u)
	return p
}

func evalThinkingPose(p Pose, t, phaseOff float64) Pose {
	theta := t*2.45 + phaseOff
	cosT, sinT := math.Cos(theta), math.Sin(theta)
	p.BodyTilt, p.BodyY = -6.8+float32(1.8*math.Sin(t*1.3+phaseOff)), -0.6+float32(-1.3*math.Sin(t*1.9+phaseOff))
	p.EyeOffsetX, p.EyeOffsetY = float32(2.6*cosT), -5.4+float32(0.6*sinT)

	// 三维椭圆轨道绕头顶上方公转：在最左/最右离体端点（sinT==0）切层，前景划过额头上缘不遮双眼。
	const rx, ry, tiltRad = 35.0, 8.8, -0.15
	lx, ly := rx*cosT, ry*sinT
	rotX := lx*math.Cos(tiltRad) - ly*math.Sin(tiltRad)
	rotY := lx*math.Sin(tiltRad) + ly*math.Cos(tiltRad)
	depth := float32(sinT)
	p.DotX, p.DotY, p.DotRadius = 50+float32(rotX), 18.5+float32(rotY), 4.9+1.2*depth
	if depth >= 0 {
		p.DotForeground = 1
		// 经过头顶前景时自动融合眼色，确保在任意亮暗本体色前清晰可读。
		p.DotInkMix = 0.85 * clamp01(1-float32(math.Abs(rotX))/28) * clamp01(depth*2.2)
		p.DotAlpha = 0.96
	} else {
		p.DotForeground, p.DotInkMix, p.DotAlpha = 0, 0, 0.80+0.14*(1+depth)
	}
	return p
}

func evalWritingPose(p Pose, t, phaseOff float64) Pose {
	u := math.Mod(t/1.65+phaseOff/(2*math.Pi), 1)
	if u < 0 {
		u += 1
	}
	const startX, endX, baseY = 26.0, 74.0, 86.5
	var penX, penY, penR, trailAlpha, trailEnd float64
	if u < 0.72 {
		w := u / 0.72
		penX, penY = startX+(endX-startX)*w, baseY+1.3*math.Sin(w*6*math.Pi)
		penR = 4.4 + 0.30*math.Sin(w*12*math.Pi)
		trailAlpha, trailEnd = 0.88*min(1.0, w/0.10), penX
	} else {
		r := (u - 0.72) / 0.28
		eased := float64(easeInOutCubic(float32(r)))
		penX, penY = endX+(startX-endX)*eased, baseY-6.5*math.Sin(math.Pi*r)
		penR, trailAlpha, trailEnd = 4.4-0.55*math.Sin(math.Pi*r), 0.88*(1-eased), endX
	}
	lookNorm := float32((penX - 50) / 24)
	p.BodyTilt, p.BodyY, p.BodyX = 5.6+lookNorm*1.4, -1.8+float32(0.55*math.Sin(t*3.8+phaseOff)), lookNorm*1.2
	p.EyeOffsetX, p.EyeOffsetY = lookNorm*4.8, 5.2+float32((penY-baseY)*0.10)
	p.DotX, p.DotY, p.DotRadius, p.DotForeground, p.DotInkMix = float32(penX), float32(penY), float32(penR), 1, 0.48
	p.DotTrailAlpha, p.DotTrailStart, p.DotTrailEnd, p.WritingBaseline = float32(trailAlpha), float32(startX), float32(trailEnd), 1
	return p
}

func evalDonePose(p Pose, sSec float64) Pose {
	// 0..0.15s 胶囊眼收至水平闭合线 -> 0.15..0.49s 闭合线弯成开心月牙笑眼 + 光点收束变四角星芒。
	bounce := 0.0
	if sSec < 0.50 {
		bounce = math.Sin(math.Pi * sSec / 0.50)
	}
	p.BodyY, p.BodyScaleX, p.BodyScaleY = float32(-3.2*bounce), 1+float32(0.035*bounce), 1-float32(0.025*bounce)
	if sSec < 0.15 {
		p.EyeScaleY, p.HappyWeight = 1-0.90*float32(sSec/0.15), 0
	} else {
		p.EyeScaleY = 0.10
		p.HappyWeight = easeOutCubic(clamp01(float32((sSec - 0.15) / 0.34)))
	}
	p.SparkleWeight = clamp01(float32(sSec / 0.42))
	p.SparkleSpin = float32(28 * (1 - clamp01(float32(sSec/0.72))))
	p.DotX, p.DotY = 80, 21+float32(-1.6*bounce)
	p.DotRadius, p.DotAccentMix = 5.2+2.3*easeOutBack(clamp01(float32(sSec/0.62))), 0.55
	return p
}

func evalErrorPose(p Pose, sSec float64) Pose {
	var shakeX, shakeTilt, dotJitter float64
	if sSec < 0.72 {
		decay := math.Exp(-4.2 * sSec)
		wave := math.Sin(2 * math.Pi * 3.0 * sSec)
		shakeX, shakeTilt = 6.2*decay*wave, -4.8*decay*wave
		dotJitter = 2.4 * decay * math.Sin(2*math.Pi*4.0*sSec)
	}
	p.BodyX, p.BodyY, p.BodyTilt = float32(shakeX), 1.2, -2.2+float32(shakeTilt)
	p.WorryWeight, p.EyeScaleX, p.EyeScaleY, p.EyeOffsetY = 1, 0.94, 0.86, 1.6
	p.DotX, p.DotY, p.DotRadius, p.DotAlpha = 77+float32(dotJitter), 34, 4.2, 0.72
	return p
}

func applyHoverLook(p *Pose, st State, lx, ly float32) {
	if lx == 0 && ly == 0 {
		return
	}
	w := float32(1.0)
	switch st {
	case StateListening:
		w = 0.72
	case StateThinking, StateWriting:
		w = 0.35
	case StateDone, StateError:
		w = 0.25
	case StateStopped:
		w = 0.12
	}
	p.EyeOffsetX += lx * 5.2 * w
	p.EyeOffsetY += ly * 3.8 * w
	p.BodyTilt += lx * 2.4 * w
	p.BodyX += lx * 1.4 * w
	p.BodyY += ly * 1.1 * w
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
	switch m.state {
	case StateListening, StateThinking, StateWriting:
		return activeFrameRate
	case StateDone:
		if since < doneSettleDuration {
			return activeFrameRate
		}
		return 0
	case StateError:
		if since < errorShakeDuration {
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

// idleBlinkAndGlance 基于时间与种子确定性计算 2.4s–5.2s 自然眨眼（160ms 单眨 + 25% 偶发双眨）与轻瞥。
func idleBlinkAndGlance(t float64, seed uint32) (blink, glanceX, glanceY float32) {
	if t < 0 {
		t = 0
	}
	const avgSlot = 3.8
	slot := int64(math.Floor(t / avgSlot))
	local := t - float64(slot)*avgSlot
	h := mixHash(uint64(seed) ^ uint64(slot)*0x9e3779b97f4a7c15)
	blinkAt := 0.4 + float64(h%2400)/1000.0
	b := blinkPulse(local - blinkAt)
	if ((h >> 16) & 3) == 0 {
		b = max(b, blinkPulse(local-(blinkAt+0.24)))
	}
	if ((h >> 20) & 7) < 3 {
		dt := local - math.Mod(blinkAt+1.35, avgSlot-1.0)
		if dt > 0 && dt < 0.95 {
			env := float32(math.Sin(math.Pi * dt / 0.95))
			dir := float32(1)
			if ((h >> 24) & 1) == 1 {
				dir = -1
			}
			glanceX, glanceY = dir*2.1*env, -0.8*env
		}
	}
	return b, glanceX, glanceY
}

func blinkPulse(dt float64) float32 {
	if dt <= 0 || dt >= 0.160 {
		return 0
	}
	return float32(math.Sin(math.Pi * dt / 0.160))
}

func mixHash(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	return x ^ (x >> 31)
}

// BlendPose 在两帧 Pose 之间按 t∈[0,1] 逐字段连续插值，实现 420ms 无接缝状态融合。
func BlendPose(a, b Pose, t float32) Pose {
	t = clamp01(t)
	l := func(x, y float32) float32 { return x + (y-x)*t }
	return Pose{
		BodyX: l(a.BodyX, b.BodyX), BodyY: l(a.BodyY, b.BodyY), BodyTilt: l(a.BodyTilt, b.BodyTilt),
		BodyScaleX: l(a.BodyScaleX, b.BodyScaleX), BodyScaleY: l(a.BodyScaleY, b.BodyScaleY),
		Desaturate: l(a.Desaturate, b.Desaturate), BodyAlpha: l(a.BodyAlpha, b.BodyAlpha),
		EyeOffsetX: l(a.EyeOffsetX, b.EyeOffsetX), EyeOffsetY: l(a.EyeOffsetY, b.EyeOffsetY),
		EyeScaleX: l(a.EyeScaleX, b.EyeScaleX), EyeScaleY: l(a.EyeScaleY, b.EyeScaleY), EyeSpacing: l(a.EyeSpacing, b.EyeSpacing),
		HappyWeight: l(a.HappyWeight, b.HappyWeight), WorryWeight: l(a.WorryWeight, b.WorryWeight),
		SleepWeight: l(a.SleepWeight, b.SleepWeight), SparkleWeight: l(a.SparkleWeight, b.SparkleWeight), SparkleSpin: l(a.SparkleSpin, b.SparkleSpin),
		DotX: l(a.DotX, b.DotX), DotY: l(a.DotY, b.DotY), DotRadius: l(a.DotRadius, b.DotRadius),
		DotAlpha: l(a.DotAlpha, b.DotAlpha), DotForeground: l(a.DotForeground, b.DotForeground),
		DotInkMix: l(a.DotInkMix, b.DotInkMix), DotAccentMix: l(a.DotAccentMix, b.DotAccentMix),
		DotPulseRing: l(a.DotPulseRing, b.DotPulseRing), DotTrailAlpha: l(a.DotTrailAlpha, b.DotTrailAlpha),
		DotTrailStart: l(a.DotTrailStart, b.DotTrailStart), DotTrailEnd: l(a.DotTrailEnd, b.DotTrailEnd),
		GroundAlpha: l(a.GroundAlpha, b.GroundAlpha), GroundScale: l(a.GroundScale, b.GroundScale),
		WritingBaseline: l(a.WritingBaseline, b.WritingBaseline),
	}
}

func easeInOutCubic(t float32) float32 {
	if t < 0.5 {
		return 4 * t * t * t
	}
	f := -2*t + 2
	return 1 - (f*f*f)/2
}

func easeOutCubic(t float32) float32 {
	f := 1 - t
	return 1 - f*f*f
}

func easeOutBack(t float32) float32 {
	const c1, c3 = 1.70158, 2.70158
	f := t - 1
	return 1 + c3*f*f*f + c1*f*f
}
