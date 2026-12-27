// scene_stand.go 编排正式开场从站起来到起跳前的整段表演：
// 探头看窗口 → 右爪伸进去变成像素 → 惊喜地挥手 → 往下一蹲，撑起来把头探进窗口、双爪扒住窗沿张望 → 看见羽毛，落下来蓄力。
// 所有动作都是贯穿全段的连续曲线，眼睛最先动，头跟上，手再到，各部位不会同时起步同时停住。
package foxintro

import "math"

const (
	// armStandLen 是站起来时腕到肩的手臂长度，约三分之二个头高；armReachLen 是单手往窗口里够、以及趴低蓄力时舒展开的长度。
	armStandLen = 1.32
	armReachLen = 1.50
	// armGripLen 是扒住窗沿时的长度：肘只微微弯着，不垂成一道弧。
	armGripLen = 1.36
	// standLift 是举手时肩膀跟着耸起的高度；standLean 是单手举高时身体往那一侧探出的距离。
	standLift = 0.27
	standLean = 0.32
	// standTiptoe 是够窗口时身体踮起的高度。
	standTiptoe = 0.20
	// standWaveHz 是挥手的频率。
	standWaveHz = 2.0
)

// track 是贯穿全段的单值曲线：经过中间关键帧时不停顿，只在方向折返处自然减速。
type track []key

func (k track) at(t float64) float64 {
	last := len(k) - 1
	if t <= k[0].t {
		return k[0].v
	}
	if t >= k[last].t {
		return k[last].v
	}
	i := 0
	for t >= k[i+1].t {
		i++
	}
	h := k[i+1].t - k[i].t
	u := (t - k[i].t) / h
	u2, u3 := u*u, u*u*u
	return (2*u3-3*u2+1)*k[i].v + (u3-2*u2+u)*h*k.slope(i) + (3*u2-2*u3)*k[i+1].v + (u3-u2)*h*k.slope(i+1)
}

// slope 返回第 i 个关键帧处的速度：两侧同向时取调和平均，折返处与首尾为零，保证曲线不会冲过头。
func (k track) slope(i int) float64 {
	if i == 0 || i == len(k)-1 {
		return 0
	}
	a := (k[i].v - k[i-1].v) / (k[i].t - k[i-1].t)
	b := (k[i+1].v - k[i].v) / (k[i+1].t - k[i].t)
	if a*b <= 0 {
		return 0
	}
	return 2 * a * b / (a + b)
}

// 站立段的头部、视线与表情曲线。
var (
	// standRise：0 为趴在底边，1 为站起来眼睛刚好在窗沿下，2 为整张脸撑进窗口。
	standRise = track{
		{5.50, 0}, {5.85, 0.36}, {6.32, 1}, {6.92, 0.97}, {7.15, 0.84}, {7.50, 1.03}, {7.85, 0.99}, {8.76, 1}, {8.90, 0.94}, {9.10, 0.62},
		{9.48, 2.05}, {9.72, 1.94}, {10.02, 2}, {10.33, 0.12}, {10.54, 0.10}, {10.65, -0.08}, {10.72, -0.10},
	}
	standHX = track{
		{5.50, 0}, {6.30, -0.05}, {6.92, 0}, {7.06, 0.05}, {7.40, -0.36}, {8.00, -0.33}, {8.70, -0.35}, {9.06, 0},
		{9.22, 0}, {9.56, -0.72}, {9.74, -0.78}, {9.90, -0.73}, {10.04, -0.70}, {10.42, 0},
	}
	standGripX = track{{9.30, 0}, {9.66, -0.72}, {10.08, -0.72}, {10.46, 0}}
	standRoll  = track{
		{5.50, 0.05}, {6.00, 0}, {6.40, -0.15}, {6.90, -0.12}, {7.14, -0.03}, {7.54, 0.17}, {8.05, 0.12}, {8.55, 0.19},
		{8.80, 0.10}, {9.14, 0}, {9.44, 0}, {9.70, 0.08}, {9.88, -0.08}, {10.06, -0.03}, {10.34, 0},
	}
	standYaw = track{
		{5.50, 0}, {6.40, 0.12}, {6.90, 0.10}, {7.25, 0.22}, {7.70, 0.26}, {8.06, 0.06}, {8.86, 0}, {9.46, 0},
		{9.66, -0.17}, {9.70, -0.17}, {9.88, 0.20}, {10.04, 0.17}, {10.36, 0.10},
	}
	standPit = track{
		{5.50, -0.16}, {6.30, -0.12}, {7.50, -0.10}, {8.05, -0.02}, {8.85, 0}, {9.15, -0.10}, {9.50, 0}, {9.86, 0},
		{10.02, -0.10}, {10.36, -0.22},
	}
	standGX = track{
		{5.50, 0}, {6.10, 0}, {6.30, 0.35}, {6.85, 0.40}, {7.00, 0.85}, {7.84, 0.90}, {7.98, 0}, {9.38, 0},
		{9.52, -0.95}, {9.66, -0.95}, {9.78, 0.95}, {9.88, 0.90}, {10.08, 0.95}, {10.34, 0.45},
	}
	standGY = track{
		{5.50, 0.94}, {6.85, 0.90}, {7.00, 0.50}, {7.30, 0.75}, {7.84, 0.70}, {7.98, 0}, {8.82, 0}, {8.94, 0.90},
		{9.30, 0.90}, {9.46, 0.10}, {9.86, 0.12}, {9.97, 0.70}, {10.30, 1},
	}
	standMouth = track{
		{5.50, 0.16}, {5.90, 0}, {7.38, 0}, {7.52, 0.55}, {7.86, 0.35}, {8.04, 0.92}, {8.80, 0.90}, {9.00, 0.15},
		{9.34, 0.10}, {9.50, 0.80}, {9.90, 0.50}, {10.02, 0.30}, {10.30, 0},
	}
	standSmile = track{{5.50, 1}, {6.10, 1}, {6.45, 1.6}, {7.00, 1.4}, {7.60, 1.2}, {8.10, 1.6}, {8.90, 1.4}, {10.30, 1}}
	standPupil = track{
		{5.50, 0.5}, {6.20, 0}, {7.40, 0}, {7.54, 0.6}, {7.90, 0.1}, {9.30, 0}, {9.50, 0.7}, {9.88, 0.3}, {10.02, 0.9}, {10.72, 0.85},
	}
	// standLid 在 8.4–8.8 秒笑得眯起眼；撑进窗口后转头张望时顺势眨一下。
	standLid = track{
		{5.50, 1.04}, {8.38, 1}, {8.46, 0}, {8.80, 0}, {8.90, 1}, {9.50, 1.06}, {9.60, 1.06}, {9.65, 0.06}, {9.68, 0.06}, {9.76, 1.06}, {10.20, 1.04},
	}
	standSquint = track{{8.36, 0}, {8.46, 1}, {8.78, 1}, {8.88, 0}}
	standEar    = track{{5.50, 0.75}, {6.10, -0.04}, {7.50, -0.10}, {8.80, 0}, {9.12, 0.14}, {9.50, -0.12}, {10.05, -0.12}, {10.34, 0.10}, {10.72, 0.16}}
	standEarF   = track{{5.50, 0.08}, {6.00, 0}, {10.40, 0}, {10.62, 0.28}, {10.72, 0.30}}
	standWag    = track{{5.50, 0}, {6.60, 0.10}, {7.60, 0.20}, {8.05, 0.50}, {8.90, 0.45}, {9.60, 0.30}, {10.10, 0.05}, {10.30, 0.35}, {10.72, 0.10}}
)

// stepStand 推进从站起来到起跳前的整段表演。
func (s *Scene) stepStand(t, breath float64) {
	s.triggerOnce("stand", func() { s.stand = true })
	edge := s.winBot() / s.foxScale

	s.tg[chPit] = standPit.at(t)
	s.tg[chHY] = s.standHeadY(t, edge) + 0.010*breath
	s.tg[chHX], s.tg[chRol], s.tg[chYaw] = standHX.at(t), standRoll.at(t), standYaw.at(t)
	s.tg[chGX], s.tg[chGY] = standGX.at(t), standGY.at(t)
	s.tg[chMO], s.tg[chMS], s.tg[chTL] = standMouth.at(t), standSmile.at(t), 0
	s.tg[chLU], s.tg[chLO], s.tg[chLW] = standLid.at(t), standSquint.at(t), 0
	s.tg[chPupil] = standPupil.at(t)
	s.tg[chEL], s.tg[chER] = standEar.at(t), standEar.at(t)
	s.tg[chELf], s.tg[chERf] = standEarF.at(t), standEarF.at(t)
	s.tg[chTX], s.tg[chTY] = standWag.at(t)*math.Sin(t*2*math.Pi*1.7), 0.25
	s.tg[chK0], s.tg[chK1] = 0.06, -0.06

	// 蓄力时屁股左右晃两下，越晃越快，再猛地往下一沉。
	q := t - 10.32
	wiggle := math.Sin(q*2*math.Pi*(4.2+3*q)) * smoothstep64(0, 0.10, q) * (1 - smoothstep64(0.24, 0.34, q))
	s.tg[chHX] += 0.06 * wiggle
	s.tg[chRol] -= 0.05 * wiggle
	s.warp = tiltStretch(0, keyed(t, pounceStretch))

	s.stepStandArms(t, edge)
	s.stepStandSparks(t, edge)
}

// standHeadY 按「眼睛在窗沿下」「整张脸在窗沿上」两个位置换算头部高度，任何屏幕上窗沿都不会横在眼睛中间。
func (s *Scene) standHeadY(t, edge float64) float64 {
	hr := mat3FromEuler(0, s.ch[chPit].x, 0)
	level := func(local vec3, gap float64) float64 {
		w := mat3TransposeMulVec(hr, local)
		return (edge+gap)*(1-w[2]/7.5) - w[1]
	}
	rest := 0.12
	up := level(vec3{0, 0.31, 0.80}, -0.13)
	in := math.Max(level(vec3{0, -0.50, 0.92}, 0.33), up)
	v := standRise.at(t)
	if v <= 1 {
		return lerp64(rest, up, v)
	}
	return lerp64(up, in, v-1)
}

// stepStandArms 给出双爪的位置：撑在底边、举进窗口、扒住窗沿，再落回底边准备起跳。
func (s *Scene) stepStandArms(t, edge float64) {
	at := func(z float64) float64 { return edge * (1 - z/7.5) }
	plant := vec3{armRestX, 0.13, armRestZ}
	// 半路的位置跟着窗沿高低走，狐狸放大、窗沿相对变低时弧线形状不变。
	wind, out := vec3{1.40, 0.18, 1.00}, vec3{1.70, edge - 0.62, 0.62}
	up := vec3{1.06, at(0.10) + 0.16, 0.10}
	// 举手时从脸颊侧后方绕上去，放手时先往外让开脸颊再往下落，胳膊都不蹭到脸。
	rise := vec3{1.68, edge - 0.78, 0.30}
	aside := vec3{1.42, up[1] - 0.24, 0.20}
	// 头先撑进窗口，双爪贴着下巴两侧跟上来，整只爪子搭在窗沿上，爪背朝外，胳膊短短地收在下巴底下，像趴在窗台边。
	low, grip := vec3{0.72, math.Max(edge-0.62, 0.24), 1.30}, vec3{0.78, at(1.20) + 0.19, 1.20}
	// 先够到窗沿下一点，再轻轻搭实，不会冲过头。
	reach := vec3{grip[0], grip[1] - 0.12, grip[2] + 0.02}
	right := vecTrack{
		{7.00, plant}, {7.14, wind}, {7.31, rise}, {7.52, up}, {8.72, up}, {8.82, aside}, {8.94, out}, {9.11, plant}, {9.22, plant},
		{9.38, low}, {9.53, reach}, {9.70, grip}, {9.98, grip}, {10.16, low}, {10.32, plant},
	}.at(t)
	left := vecTrack{
		{9.24, plant}, {9.41, low}, {9.57, reach}, {9.74, grip}, {10.02, grip}, {10.20, low}, {10.35, plant},
	}.at(t)
	// 张望时整只往左让一点，把羽毛标志露出来；爪子跟着身体一起挪，搭稳以后就不动了，只有头在转。
	shift := standGripX.at(t)

	// 挥手靠小臂：爪子左右摆，手腕慢半拍跟着转。
	ph := 2 * math.Pi * standWaveHz * (t - 7.90)
	env := smoothstep64(7.84, 8.06, t) * (1 - smoothstep64(8.66, 8.86, t))
	right[0] += 0.19 * math.Sin(ph) * env
	right[1] -= 0.05 * math.Sin(ph) * math.Sin(ph) * env
	s.tg[chRR] = 0.36 * math.Sin(ph-0.7) * env
	s.tg[chRWI] = 0.45 * math.Sin((t-7.50)*22) * smoothstep64(7.48, 7.56, t) * (1 - smoothstep64(7.78, 7.88, t))

	s.tg[chR0], s.tg[chR1], s.tg[chR2] = right[0]+shift, right[1], right[2]
	s.tg[chL0], s.tg[chL1], s.tg[chL2] = shift-left[0], left[1], left[2]
	// 只有挥手时掌心朝外；撑地和扒窗沿都是爪背朝外、爪尖向前。
	s.tg[chRP], s.tg[chLP] = smoothstep64(7.02, 7.20, t)*(1-smoothstep64(8.88, 9.06, t)), 0
	s.tg[chRSO], s.tg[chLSO] = lerp64(0.1, 1, s.tg[chRP]), 0.1
	s.tg[chRCU], s.tg[chLCU] = lerp64(0.45, 0.02, s.tg[chRP]), 0.45
}

// stepStandSparks 在耳尖、爪子、脸依次碰到窗沿时给出水波与接缝亮线。
func (s *Scene) stepStandSparks(t, edge float64) {
	spark := func(name string, seam, x, amp float64) {
		s.triggerOnce(name, func() {
			s.seam, s.seamFlash = seam, 1.0
			s.strikeWindow(s.origin[0]+x*s.foxScale, amp)
		})
	}
	if s.ch[chHY].x+earTipRise(s.ch[chPit].x, s.ch[chEL].x) > edge {
		spark("firstTouch", 1.2, s.ch[chHX].x-0.9, 0.9)
	}
	if t > timelineReach && s.ch[chR1].x+0.40 > edge {
		spark("i2", 2, s.ch[chR0].x, 1.2)
	}
	if t > 8.95 && s.ch[chL1].x+0.40 > edge {
		spark("bt", 1.8, s.ch[chL0].x, 0.6)
	}
	if t > 9.20 && s.ch[chHY].x > edge {
		spark("face", 2.4, s.ch[chHX].x, 1.5)
	}
}

// standWeight 返回站立姿态的肩、臂在当前时刻的占比：起跳后很快过渡到跳跃时的短胳膊。
func (s *Scene) standWeight() float64 {
	if !s.winVisual.Enabled || !(s.stand || s.body) {
		return 0
	}
	launch := s.beats().launch
	return 1 - smoothstep64(launch-0.02, launch+0.32, s.t)
}

// standArmBlend 返回手臂从「根部藏在底边下」换到「接在肩上」的进度；这时肩膀还没露出底边，看不出切换。
func (s *Scene) standArmBlend() float64 {
	return smoothstep64(timelineYou+0.15, timelineYou+0.70, s.t)
}

// bodyArmLen 返回露出身体后当前的手臂长度。
func (s *Scene) bodyArmLen() float64 {
	reach := 1 - smoothstep64(6.00, 6.50, s.t) + smoothstep64(6.96, 7.40, s.t)
	hold := smoothstep64(9.12, 9.40, s.t) * (1 - smoothstep64(10.08, 10.32, s.t))
	return lerp64(armBodyLen, lerp64(lerp64(armStandLen, armReachLen, reach), armGripLen, hold), s.standWeight())
}

// standRaise 返回一侧手臂当前举起的程度，按爪子比肩高多少来算：手先抬起来，肩膀才跟着耸。
func (s *Scene) standRaise(idx int) float64 {
	up, y := chLP, chL1
	if idx == 1 {
		up, y = chRP, chR1
	}
	if s.body {
		return 0
	}
	high := smoothstep64(0.15, 1.35, s.ch[y].x-(s.ch[chHY].x-1.0))
	return clamp64(s.ch[up].x, 0, 1) * high * s.standWeight()
}

// shoulderLocal 返回肩点相对身体中心的位置：举手时肩膀耸起并后收，手臂从脸颊后面伸出来。
func (s *Scene) shoulderLocal(idx int, side float64) vec3 {
	r := s.standRaise(idx)
	return vec3{(0.36 - 0.05*r) * side, 0.22 + standLift*r, 0.05 - 0.16*r}
}

// bodyShift 返回身体相对头部的横向偏移：单手往上够时头让向另一侧，身体留在原处；换成双手扒窗沿时收回正中。
func (s *Scene) bodyShift() float64 {
	return standLean * (s.standRaise(1) - s.standRaise(0)) * (1 - smoothstep64(8.92, 9.16, s.t))
}

// bodyTiptoe 返回踮脚耸身时身体相对头部抬高的距离：够窗口、扒窗沿都靠身体往上送，而不是靠拉长胳膊。
func (s *Scene) bodyTiptoe() float64 {
	wave := standTiptoe * smoothstep64(7.38, 7.66, s.t) * (1 - smoothstep64(8.74, 8.98, s.t))
	hang := standTiptoe * smoothstep64(9.40, 9.64, s.t) * (1 - smoothstep64(9.98, 10.20, s.t))
	return (wave + hang) * s.standWeight()
}

// vecKey 与 vecTrack 是三维位置的连续曲线。
type vecKey struct {
	t float64
	v vec3
}

type vecTrack []vecKey

func (k vecTrack) at(t float64) vec3 {
	var out vec3
	buf := make(track, len(k))
	for axis := range out {
		for i, p := range k {
			buf[i] = key{p.t, p.v[axis]}
		}
		out[axis] = buf.at(t)
	}
	return out
}

// earTipRise 返回给定仰头角度与耳朵张角下，耳尖绒毛最高点比头部中心高多少（世界单位）。
func earTipRise(pit, ear float64) float64 {
	hr := mat3FromEuler(0, pit, 0)
	tip := v3Add(vec3{0.56, 0.52, -0.02}, mat3TransposeMulVec(buildEarMat(1, ear, 0), vec3{0, 0.84, 0}), 1)
	w := mat3TransposeMulVec(hr, tip)
	return w[1] + 0.10 + furEar
}

// tuckUnder 让狐狸在窗口下方尽量抬高露脸，同时耳尖离窗口下沿至少 gapPt；耳朵越往两边耷拉，脸能露得越多。
func (s *Scene) tuckUnder(pit, ear, gapPt float64) {
	room := (s.futureWinBot() - s.ground - gapPt*s.scaleD) / s.s0
	s.tg[chPit] = pit
	s.tg[chEL], s.tg[chER] = ear, ear
	s.tg[chHY] = clamp64(room-earTipRise(pit, ear), -0.30, 0.24)
}

// poseUnderWindow 在窗口出现前后覆盖头部目标：耳朵先松松耷拉着，听到动静一下竖起来，
// 耳尖戳进刚打开的窗口变成像素，吓得缩回去，再慢慢探出来看。
func (s *Scene) poseUnderWindow(t, breath float64) {
	if !s.winVisual.Enabled {
		return
	}
	const droop = 0.80
	switch {
	case t < timelineEye:
	case t < timelineUp:
		// 这时窗口还没出现，整双眼睛都露出来左右张望。
		s.tg[chHY] = 0.24
		s.tg[chPit] = -0.10
	case t < timelineRelaxDown:
	case t < timelineDiscEar:
		s.tuckUnder(-0.10, droop, 16)
		s.tg[chGY] = -0.10
	case t < timelineDuck+0.12:
		s.tg[chHY] = 0.14
		s.tg[chEL], s.tg[chER] = -0.04, -0.04
		if t >= timelineDiscHead {
			s.tg[chPit] = -0.22
			wig := 0.12 * math.Sin((t-timelineDiscHead)*24) * (1 - smoothstep64(timelineDiscStartle, timelineDuck, t))
			s.tg[chEL] += wig
			s.tg[chER] -= wig
		}
		s.sparkEarTips(t)
	case t < timelineDiscPause:
		s.tuckUnder(-0.06, droop+0.10, 16)
		s.tg[chHY] -= 0.24
	case t < timelineYou:
		s.tuckUnder(-0.14, droop-0.05, 14)
		s.tg[chHY] += 0.01 * breath
	}
}

// sparkEarTips 在耳尖第一次戳进窗口时给出水波与接缝亮线。
func (s *Scene) sparkEarTips(t float64) {
	if t < timelineWinAppear+timelineWinScaleDur || s.ch[chHY].x+earTipRise(s.ch[chPit].x, s.ch[chEL].x) < s.winBot()/s.foxScale {
		return
	}
	s.triggerOnce("earTips", func() {
		s.seam, s.seamFlash = 1.4, 1.0
		s.strikeWindow(s.origin[0]-0.60*s.foxScale, 0.9)
	})
}
