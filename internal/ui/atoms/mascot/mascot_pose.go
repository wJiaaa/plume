// mascot_pose.go 实现四大 Mascot 家族共享的 6 态 + stopped 连续无缝运动学方程、
// 确定性自然眨眼（偶发 160ms 双眨）与轻瞥、临界阻尼视线弹簧步进，以及 420ms 态间连续插值 Pose。
package mascot

import (
	"math"
	"time"
)

// Pose 描述小精灵在某一帧的完整连续几何、表情与各态融合权重（用于 4 大家族 420ms 无缝融合）。
type Pose struct {
	BodyX, BodyY, BodyTilt     float32
	BodyScaleX, BodyScaleY     float32
	Desaturate, BodyAlpha      float32
	EyeOffsetX, EyeOffsetY     float32
	EyeScaleX, EyeScaleY       float32
	EyeSpacing                 float32
	HappyWeight, WorryWeight   float32
	SleepWeight, SparkleWeight float32
	ListenWeight, ThinkWeight  float32
	WriteWeight, ErrorWeight   float32
	SparkleSpin                float32
	DotX, DotY, DotRadius      float32
	DotAlpha, DotForeground    float32
	DotInkMix, DotAccentMix    float32
	DotPulseRing               float32
	DotTrailAlpha              float32
	DotTrailStart, DotTrailEnd float32
	GroundAlpha, GroundScale   float32
	WritingBaseline            float32
	TimeSec, SinceSec          float64
	Seed                       uint32
	StaticPose                 bool
}

// StaticPose 返回 ReduceMotion 或首帧落位时每种状态最具辨识度的静态代表姿态。
func StaticPose(st State) Pose {
	return EvaluatePose(st, 0, 2*time.Second, 0, true, true)
}

// EvaluatePose 纯函数计算任意状态在给定绝对时间与入态时长下的连续姿态，便于确定性单测。
func EvaluatePose(st State, elapsed, since time.Duration, seed uint32, staticIdle, reduced bool) Pose {
	st = NormalizeState(st)
	t, sSec := elapsed.Seconds(), max(0.0, since.Seconds())
	base := Pose{
		BodyScaleX: 1, BodyScaleY: 1, BodyAlpha: 1, EyeScaleX: 1, EyeScaleY: 1, EyeSpacing: 1,
		DotX: 83, DotY: 22, DotRadius: 5.0, DotAlpha: 0.96, DotForeground: 1, GroundAlpha: 1, GroundScale: 1,
		TimeSec: t, SinceSec: sSec, Seed: seed, StaticPose: reduced,
	}
	if reduced {
		return staticRepresentativePose(st, base)
	}
	phaseOff := float64(seed%1000) * 0.0062831853
	switch st {
	case StateIdle:
		if staticIdle {
			base.StaticPose = true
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
		base.StaticPose = true
		return staticRepresentativePose(StateStopped, base)
	default:
		return base
	}
}

func staticRepresentativePose(st State, p Pose) Pose {
	switch st {
	case StateListening:
		p.ListenWeight = 1
		p.BodyTilt, p.BodyY, p.BodyScaleX, p.BodyScaleY = 4.6, -1.6, 1.04, 1.03
		p.EyeScaleX, p.EyeScaleY, p.EyeOffsetY = 1.16, 1.16, -1.2
		p.DotX, p.DotY, p.DotRadius, p.DotAccentMix, p.DotPulseRing = 83, 20, 5.6, 0.90, 0.50
	case StateThinking:
		p.ThinkWeight = 1
		p.BodyTilt, p.BodyY, p.EyeOffsetX, p.EyeOffsetY = 2.6, -0.8, 2.2, -5.2
		p.DotX, p.DotY, p.DotRadius, p.DotForeground, p.DotInkMix = 70, 15, 5.1, 1, 0.25
	case StateWriting:
		p.WriteWeight = 1
		p.BodyTilt, p.BodyY, p.EyeOffsetX, p.EyeOffsetY = 5.4, -1.6, 3.0, 5.0
		p.DotX, p.DotY, p.DotRadius, p.DotForeground, p.DotInkMix = 68, 86.5, 4.3, 1, 0.45
		p.DotTrailAlpha, p.DotTrailStart, p.DotTrailEnd, p.WritingBaseline = 0.88, 26, 68, 1
	case StateDone:
		p.HappyWeight, p.SparkleWeight = 1, 1
		p.DotX, p.DotY, p.DotRadius, p.DotAccentMix = 82, 20, 6.8, 0.55
	case StateError:
		p.ErrorWeight, p.WorryWeight, p.BodyTilt, p.BodyY = 1, 1, -2.5, 1.4
		p.EyeScaleX, p.EyeScaleY, p.EyeOffsetY = 0.92, 0.84, 1.8
		p.DotX, p.DotY, p.DotRadius, p.DotAlpha = 80, 34, 4.0, 0.65
	case StateStopped:
		p.Desaturate, p.BodyAlpha, p.BodyY, p.SleepWeight = 0.72, 0.84, 1.4, 1
		p.DotX, p.DotY, p.DotRadius, p.DotAlpha, p.GroundAlpha = 80, 33, 3.8, 0.26, 0.55
	}
	return p
}

func evalIdlePose(p Pose, t, phaseOff float64, seed uint32) Pose {
	breath := math.Sin(t*1.65+phaseOff)*0.78 + math.Sin(t*0.72+phaseOff*1.7)*0.22
	p.BodyY = float32(-2.0 * breath)
	p.BodyTilt = float32(1.5 * math.Sin(t*0.92+phaseOff*0.6))
	p.BodyScaleX, p.BodyScaleY = 1+float32(0.014*breath), 1-float32(0.014*breath)
	p.GroundScale = 1 - float32(0.045*breath)
	blink, gx, gy := idleBlinkAndGlance(t, seed)
	p.EyeScaleY, p.EyeOffsetX, p.EyeOffsetY = 1-0.90*blink, gx, gy
	dotFloat := math.Sin(t*1.65+phaseOff-0.55)*0.8 + math.Sin(t*0.83+phaseOff)*0.2
	p.DotX = 83 + float32(1.0*math.Cos(t*0.85+phaseOff))
	p.DotY = 22 + float32(-2.4*dotFloat)
	p.DotRadius = 5.0 + float32(0.25*dotFloat)
	return p
}

func evalListeningPose(p Pose, t, phaseOff float64) Pose {
	p.ListenWeight = 1
	sway := math.Sin(t*2.4 + phaseOff)
	p.BodyTilt, p.BodyY = 4.6+float32(1.1*sway), -1.8+float32(-0.9*math.Sin(t*2.8+phaseOff))
	p.BodyScaleX, p.BodyScaleY = 1.04+float32(0.015*sway), 1.03+float32(0.012*math.Cos(t*2.4+phaseOff))
	p.EyeScaleX, p.EyeScaleY, p.EyeOffsetY = 1.16, 1.16, -1.2
	u := math.Mod(t/1.35+phaseOff/(2*math.Pi), 1)
	if u < 0 {
		u += 1
	}
	pulse := float32(min(1.0, math.Exp(-math.Pow((u-0.18)/0.09, 2))+0.65*math.Exp(-math.Pow((u-0.38)/0.10, 2))))
	p.DotX, p.DotY = 83, 20+float32(-1.2*pulse)
	p.DotRadius, p.DotAccentMix, p.DotPulseRing = 5.0+1.8*pulse, 0.68+0.32*pulse, float32(u)
	return p
}

func evalThinkingPose(p Pose, t, phaseOff float64) Pose {
	p.ThinkWeight = 1
	theta := t*2.45 + phaseOff
	cosT, sinT := math.Cos(theta), math.Sin(theta)
	p.BodyTilt, p.BodyY = 2.6+float32(1.6*math.Sin(t*1.3+phaseOff)), -0.8+float32(-1.2*math.Sin(t*1.9+phaseOff))
	p.EyeOffsetX, p.EyeOffsetY = float32(2.6*cosT), -5.2+float32(0.6*sinT)

	// 三维椭圆轨道绕头顶上方公转：收束在安全半径内绝不穿模出界，最左/最右离体端点切层，跨额前显露眼色 glint。
	const rx, ry, tiltRad = 32.0, 8.2, -0.14
	lx, ly := rx*cosT, ry*sinT
	rotX := lx*math.Cos(tiltRad) - ly*math.Sin(tiltRad)
	rotY := lx*math.Sin(tiltRad) + ly*math.Cos(tiltRad)
	depth := float32(sinT)
	p.DotX, p.DotY, p.DotRadius = 50+float32(rotX), 21.0+float32(rotY), 4.7+1.1*depth
	if depth >= 0 {
		p.DotForeground = 1
		p.DotInkMix = 0.85 * clamp01(1-float32(math.Abs(rotX))/26) * clamp01(depth*2.2)
		p.DotAlpha = 0.96
	} else {
		p.DotForeground, p.DotInkMix, p.DotAlpha = 0, 0, 0.80+0.14*(1+depth)
	}
	return p
}

func evalWritingPose(p Pose, t, phaseOff float64) Pose {
	p.WriteWeight = 1
	u := math.Mod(t/1.65+phaseOff/(2*math.Pi), 1)
	if u < 0 {
		u += 1
	}
	const startX, endX, baseY = 26.0, 74.0, 86.5
	var penX, penY, penR, trailAlpha, trailEnd float64
	if u < 0.72 {
		w := u / 0.72
		penX, penY = startX+(endX-startX)*w, baseY+1.3*math.Sin(w*6*math.Pi)
		penR = 4.3 + 0.30*math.Sin(w*12*math.Pi)
		trailAlpha, trailEnd = 0.88*min(1.0, w/0.10), penX
	} else {
		r := (u - 0.72) / 0.28
		eased := float64(easeInOutCubic(float32(r)))
		penX, penY = endX+(startX-endX)*eased, baseY-6.5*math.Sin(math.Pi*r)
		penR, trailAlpha, trailEnd = 4.3-0.55*math.Sin(math.Pi*r), 0.88*(1-eased), endX
	}
	lookNorm := float32((penX - 50) / 24)
	p.BodyTilt, p.BodyY, p.BodyX = 5.4+lookNorm*1.4, -1.6+float32(0.55*math.Sin(t*3.8+phaseOff)), lookNorm*1.2
	p.EyeOffsetX, p.EyeOffsetY = lookNorm*4.6, 5.0+float32((penY-baseY)*0.10)
	p.DotX = float32(penX)
	p.DotY = float32(penY)
	p.DotRadius = float32(penR)
	p.DotForeground = 1
	p.DotInkMix = 0.45
	p.DotTrailAlpha = float32(trailAlpha)
	p.DotTrailStart = float32(startX)
	p.DotTrailEnd = float32(trailEnd)
	p.WritingBaseline = 1
	return p
}

func evalDonePose(p Pose, sSec float64) Pose {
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
	p.DotX, p.DotY = 82, 20+float32(-1.6*bounce)
	p.DotRadius, p.DotAccentMix = 5.0+2.0*easeOutBack(clamp01(float32(sSec/0.62))), 0.55
	return p
}

func evalErrorPose(p Pose, sSec float64) Pose {
	p.ErrorWeight = 1
	var shakeX, shakeTilt, dotJitter float64
	if sSec < 0.72 {
		decay := math.Exp(-4.2 * sSec)
		wave := math.Sin(2 * math.Pi * 3.0 * sSec)
		shakeX, shakeTilt = 6.0*decay*wave, -4.6*decay*wave
		dotJitter = 2.2 * decay * math.Sin(2*math.Pi*4.0*sSec)
	}
	p.BodyX, p.BodyY, p.BodyTilt = float32(shakeX), 1.4, -2.2+float32(shakeTilt)
	p.WorryWeight, p.EyeScaleX, p.EyeScaleY, p.EyeOffsetY = 1, 0.92, 0.84, 1.8
	p.DotX, p.DotY, p.DotRadius, p.DotAlpha = 80+float32(dotJitter), 34, 4.0, 0.68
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
		SleepWeight: l(a.SleepWeight, b.SleepWeight), SparkleWeight: l(a.SparkleWeight, b.SparkleWeight),
		ListenWeight: l(a.ListenWeight, b.ListenWeight), ThinkWeight: l(a.ThinkWeight, b.ThinkWeight),
		WriteWeight: l(a.WriteWeight, b.WriteWeight), ErrorWeight: l(a.ErrorWeight, b.ErrorWeight),
		SparkleSpin: l(a.SparkleSpin, b.SparkleSpin),
		DotX:        l(a.DotX, b.DotX), DotY: l(a.DotY, b.DotY), DotRadius: l(a.DotRadius, b.DotRadius),
		DotAlpha: l(a.DotAlpha, b.DotAlpha), DotForeground: l(a.DotForeground, b.DotForeground),
		DotInkMix: l(a.DotInkMix, b.DotInkMix), DotAccentMix: l(a.DotAccentMix, b.DotAccentMix),
		DotPulseRing: l(a.DotPulseRing, b.DotPulseRing), DotTrailAlpha: l(a.DotTrailAlpha, b.DotTrailAlpha),
		DotTrailStart: l(a.DotTrailStart, b.DotTrailStart), DotTrailEnd: l(a.DotTrailEnd, b.DotTrailEnd),
		GroundAlpha: l(a.GroundAlpha, b.GroundAlpha), GroundScale: l(a.GroundScale, b.GroundScale),
		WritingBaseline: l(a.WritingBaseline, b.WritingBaseline),
		TimeSec:         b.TimeSec, SinceSec: b.SinceSec, Seed: b.Seed, StaticPose: a.StaticPose && b.StaticPose,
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
