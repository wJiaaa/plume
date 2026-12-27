// scene_pounce.go 编排正式开场的跳跃：盯住羽毛、蓄力、扑过去拍一下、借力蹬开转一圈、张开手脚落到输入框上。
// 狐狸的位置按窗口内坐标计算，窗口放大时与羽毛、输入框一起移动，互相不打滑。
package foxintro

import "math"

const (
	// pouncePivotDrop 是倾斜与压扁的支点：头部中心往下这么多（世界单位），约为整只狐狸的中心。
	pouncePivotDrop = 0.6
	// pounceHitZoom 是拍中羽毛时狐狸相对首页大小的倍数。
	pounceHitZoom = 2.1
	// pounceHopUnits 是蹬开后抛物线额外的高度（以首页狐狸的世界单位计）。
	pounceHopUnits = 2.1
	// pounceWindup 是转圈前向反方向拧身的角度（弧度）。
	pounceWindup = 0.34
)

// 整只狐狸的压扁拉长与倾斜（向右为正）关键帧。
var (
	pounceStretch = []key{
		{formalBeats.launch - 0.17, 1}, {formalBeats.launch - 0.03, 0.85}, {formalBeats.launch + 0.09, 1.18},
		{pounceHit - 0.08, 1.06}, {pounceHit + 0.05, 0.88}, {pounceHit + 0.15, 1.02},
		{pounceKick - 0.03, 0.86}, {pounceKick + 0.07, 1.14}, {pounceKick + 0.24, 0.97},
		{pounceSpinEnd, 1.05}, {timelineLand - HandoffSettleLeadSec - 0.10, 1.05}, {timelineLand - HandoffSettleLeadSec, 0.86},
	}
	pounceLean = []key{
		{formalBeats.launch, 0}, {formalBeats.launch + 0.15, 0.30}, {pounceHit - 0.10, 0.02}, {pounceHit + 0.04, 0.26},
		{pounceHit + 0.14, 0.14}, {pounceKick - 0.02, -0.20}, {pounceKick + 0.09, 0.24},
		{pounceSpinEnd - 0.05, 0.06}, {pounceSpinEnd + 0.12, -0.05}, {timelineLand - HandoffSettleLeadSec, 0},
	}
)

// stepPounce 推进从起跳到落在输入框上沿的整段动作。
func (s *Scene) stepPounce(t float64) {
	land := timelineLand
	if s.landCellPx > 0 {
		land -= HandoffSettleLeadSec
	}
	last := land - fixedSubStep
	launch := s.beats().launch

	s.triggerOnce("go", func() {
		pivot := s.pouncePivotPx()
		s.leapX0, s.leapY0 = pivot[0], pivot[1]
		s.body, s.stand = true, false
		s.leap = true
		s.ch[chL0].x -= s.ch[chHX].x
		s.ch[chL1].x += 0.3 - s.ch[chHY].x
		s.ch[chR0].x -= s.ch[chHX].x
		s.ch[chR1].x += 0.3 - s.ch[chHY].x
	})

	// 窗口像镜头跟着狐狸推进：一条缓入缓出的曲线，落地前刚好到位。
	zoom := clamp64((t-launch-0.04)/(land-0.10-launch-0.04), 0, 1)
	zoom = zoom * zoom * zoom * (zoom*(zoom*6-15) + 10)
	s.tg[chWin] = zoom
	s.ch[chWin].x, s.ch[chWin].v = zoom, 0
	s.updateWindowRect()
	s.tg[chSW] = 0
	if t >= timelineLand {
		s.tg[chDim] = 0
		s.tg[chBL] = 0.8
	}

	if t >= land {
		s.triggerOnce("ld", func() {
			s.placePounce(last, land)
			s.pix = false
			s.landed = true
		})
		return
	}
	s.posePounce(t)
	s.placePounce(math.Min(t, last), land)
	s.lastLeapT = math.Min(t, last)
	if pivot := s.pouncePivotPx(); pivot[1] > s.winBot() {
		s.triggerOnce("br", func() {
			s.seam = 3
			s.seamFlash = 1.0
			s.strikeWindow(pivot[0], 1.5)
			// 冲破窗口的一瞬，一圈柔光从破口向外散开。
			s.ring = &prismRing{x: pivot[0], y: s.winBot(), amp: 0.20, dur: 0.52, r0: 0.20, r1: 1.9, band: 0.30, crown: 1}
		})
	}
}

// posePounce 设置跳跃各阶段的表情、手脚与尾巴目标；位置、倾斜与拉伸由 placePounce 统一计算。
func (s *Scene) posePounce(t float64) {
	launch := s.beats().launch
	s.tg[chHX], s.tg[chHY] = 0, 0.1
	s.tg[chRol], s.tg[chYaw], s.tg[chPit] = 0, 0, 0
	s.tg[chLU], s.tg[chLO] = 1, 0
	s.tg[chMO], s.tg[chMS] = 0, 1.2
	s.tg[chEL], s.tg[chER] = 0, 0
	s.tg[chELf], s.tg[chERf] = 0, 0
	s.tg[chPupil] = 0
	s.tg[chLP], s.tg[chRP] = 1, 1
	s.tg[chRR], s.tg[chLR] = 0, 0

	arms := func(lx, ly, lz, rx, ry, rz float64) {
		s.tg[chL0], s.tg[chL1], s.tg[chL2] = lx, ly, lz
		s.tg[chR0], s.tg[chR1], s.tg[chR2] = rx, ry, rz
	}
	legs := func(l, r, tail, sway float64) {
		s.tg[chK0], s.tg[chK1], s.tg[chTY], s.tg[chTX] = l, r, tail, sway
	}
	toes := func(spread, curl float64) {
		s.tg[chLSO], s.tg[chRSO] = spread, spread
		s.tg[chLCU], s.tg[chRCU] = curl, curl
	}
	switch {
	case t < pounceHit-0.16:
		// 弹射：眼睛盯着羽毛，后腿蹬直，尾巴拖在后面，耳朵被风压平。
		s.tg[chGX], s.tg[chGY] = 0.55, 0.75
		s.tg[chYaw], s.tg[chPit] = 0.26, -0.10
		s.tg[chPupil] = 0.7
		s.tg[chELf], s.tg[chERf] = 0.30, 0.30
		s.tg[chMO] = 0.55
		// 右爪朝羽毛够过去，左爪收在下巴边，身子拧成一条斜线。
		reach := smoothstep64(launch+0.07, launch+0.24, t)
		arms(
			lerp64(-1.06, -0.72, reach), lerp64(-0.14, -0.46, reach), lerp64(0.66, 0.84, reach),
			lerp64(1.06, 1.18, reach), lerp64(-0.14, -0.06, reach), 0.62,
		)
		toes(0.8, 0.05)
		legs(0.45, -0.95, -0.8, -0.3)
	case t < pounceHit:
		// 扬起右爪。
		s.tg[chGX], s.tg[chGY] = 0.80, 0.55
		s.tg[chYaw] = 0.24
		s.tg[chPupil] = 0.7
		s.tg[chMO] = 0.8
		arms(-0.70, -0.52, 0.82, 1.30, -0.02, 0.50)
		toes(1, 0)
		legs(0.35, -0.30, -0.6, -0.5)
	case t < pounceKick-0.10:
		// 啪地拍在羽毛上，得意地眯起眼。
		s.triggerOnce("smack", func() {
			s.ch[chR2].v += 7
			s.ch[chR1].v -= 5
			s.ch[chRol].v -= 0.8
			s.splashPaint()
		})
		s.tg[chGX], s.tg[chGY] = 0.6, 0.3
		s.tg[chYaw], s.tg[chRol] = 0.20, -0.08
		s.tg[chLU], s.tg[chLO] = 0, 1
		s.tg[chMO], s.tg[chMS] = 0.85, 1.6
		arms(-0.74, -0.50, 0.80, 1.26, 0.06, 0.45)
		toes(1, 0)
		legs(0.10, -0.10, -0.1, 0.6)
	case t < pounceSpinEnd-0.12:
		// 先往反方向一拧，再收紧手脚转一圈；头比身体先转，尾巴最后甩过来。
		s.tg[chLU] = 1
		s.tg[chMO] = 0.5
		s.tg[chELf], s.tg[chERf] = 0.18, 0.18
		s.tg[chYaw] = 0.10
		tuck := smoothstep64(pounceKick-0.10, pounceKick+0.07, t)
		arms(
			lerp64(-0.74, -0.52, tuck), lerp64(-0.50, -0.66, tuck), lerp64(0.80, 0.78, tuck),
			lerp64(1.26, 0.52, tuck), lerp64(0.06, -0.66, tuck), lerp64(0.45, 0.78, tuck),
		)
		toes(0.34, 0.32)
		legs(-0.45, -0.45, -0.45, 0.55)
	default:
		// 转回正面，手脚一下子张开亮相，再看向落点。
		s.tg[chMO], s.tg[chMS] = 0.95, 1.6
		s.tg[chEL], s.tg[chER] = -0.12, -0.12
		s.tg[chGY] = 0.1
		if t > pounceSpinEnd+0.16 {
			s.tg[chGY] = -0.6
			s.tg[chMO] = 0.6
		}
		open := smoothstep64(pounceSpinEnd-0.12, pounceSpinEnd+0.09, t)
		x, y, z := lerp64(0.52, 1.10, open), lerp64(-0.66, -0.22, open), lerp64(0.78, 0.52, open)
		arms(-x, y, z, x, y, z)
		toes(1, 0)
		legs(0.30, -0.30, 0.4, 0.3)
	}
	s.spin = pounceSpinAt(t)
	s.headLead = (pounceSpinAt(t+0.035) - s.spin) * 0.9
}

// pounceSpinAt 返回 t 时刻的转身角度：先反拧，再转整一圈回到正面，两头慢中间快。
func pounceSpinAt(t float64) float64 {
	wind := -pounceWindup * smoothstep64(pounceKick-0.13, pounceKick-0.01, t)
	u := clamp64((t-pounceKick+0.01)/(pounceSpinEnd-pounceKick+0.01), 0, 1)
	return wind + (twoPi+pounceWindup)*u*u*(3-2*u)
}

// placePounce 计算 t 时刻狐狸在画面中的位置、大小、倾斜与拉伸。
func (s *Scene) placePounce(t, land float64) {
	launch := s.beats().launch
	homeUnit := (s.wn1[2] / homeWinW) * 12.4 * homePixelScale
	if s.landCellPx > 0 {
		homeUnit = 11.0 * s.landCellPx
	}
	hitUnit := homeUnit * pounceHitZoom
	s.warp = tiltStretch(keyed(t, pounceLean), keyed(t, pounceStretch))

	hit := s.pounceHitPoint(hitUnit)
	var p [2]float64
	if t < pounceHit {
		u := clamp64((t-launch)/(pounceHit-launch), 0, 1)
		// 先蹿起来再往羽毛靠过去，到顶略微越过再压下来，走一条弧线。
		rise := 1 - math.Pow(1-u, 2.3)
		drift := u * u * (3 - 2*u)
		hop := 0.55 * hitUnit * math.Sin(math.Pi*smoothstep64(0.35, 1, u))
		p = [2]float64{lerp64(s.leapX0, hit[0], drift), lerp64(s.leapY0, hit[1], rise) + hop}
		s.foxScale = s.s0 * math.Pow(hitUnit/s.s0, 1-math.Pow(1-u, 1.9))
	} else {
		sag := 0.22 * hitUnit * smoothstep64(pounceHit, pounceKick, math.Min(t, pounceKick))
		from := [2]float64{hit[0], hit[1] - sag}
		p = from
		s.foxScale = hitUnit
		if t > pounceKick {
			u := clamp64((t-pounceKick)/(land-fixedSubStep-pounceKick), 0, 1)
			to := s.pounceSeatPoint(homeUnit)
			// 羽毛停得低，起点也低；弧线相应抬高，不从问候语前面挡过去。
			hop := 0.5*math.Abs(to[1]-from[1]) + pounceHopUnits*homeUnit + 0.62*s.featherSink()*s.wn[3]
			p = [2]float64{lerp64(from[0], to[0], u), lerp64(from[1], to[1], u) + 4*hop*u*(1-u)}
			s.foxScale = hitUnit * math.Pow(homeUnit/hitUnit, u)
		}
	}
	dx, dy := s.warp.apply(s.ch[chHX].x*s.foxScale, (s.ch[chHY].x-pouncePivotDrop)*s.foxScale)
	s.origin = [2]float64{p[0] - dx, p[1] - dy}
}

// pouncePivotPx 返回狐狸支点当前在画布上的位置（左下角原点）。
func (s *Scene) pouncePivotPx() [2]float64 {
	dx, dy := s.warp.apply(s.ch[chHX].x*s.foxScale, (s.ch[chHY].x-pouncePivotDrop)*s.foxScale)
	return [2]float64{s.origin[0] + dx, s.origin[1] + dy}
}

// pounceHitPoint 返回拍中羽毛那一刻狐狸支点的位置：整只在羽毛左下方，右爪正好够到羽毛。
func (s *Scene) pounceHitPoint(unit float64) [2]float64 {
	f := s.featherRectPx()
	return [2]float64{f[0] + f[2]*featherHitX - 1.24*unit, s.canvasH - (f[1] + f[3]*featherHitY) - 0.04*unit}
}

// pounceSeatPoint 返回落地那一刻狐狸支点的位置：双脚踩在输入框上沿。
func (s *Scene) pounceSeatPoint(unit float64) [2]float64 {
	x, y := s.wn[0]+s.wn[2]*seatNormX, s.wn[1]+s.wn[3]*seatNormY
	if s.seatWin[0] > 0 || s.seatWin[1] > 0 {
		x, y = s.wn[0]+s.seatWin[0]*s.wn[2]/s.wn1[2], s.wn[1]+s.seatWin[1]*s.wn[3]/s.wn1[3]
	}
	return [2]float64{x, s.canvasH - y + 1.48*unit}
}

// featherLiftSec 是羽毛被蹬开后飘回首页位置的时长，赶在问候语浮现之前归位。
const featherLiftSec = 0.30

// featherSink 返回羽毛在内容区正中时比首页位置低多少（窗口高度的比例）：界面还空着的时候标志放在正中才稳。
func (s *Scene) featherSink() float64 {
	if !s.winVisual.Enabled {
		return 0
	}
	n := s.featherNorm()
	title := float64(s.winVisual.TitleHNorm)
	if title <= 0 {
		title = 0.0533
	}
	return math.Max(0, (1+title)/2-(n[1]+n[3]/2))
}

// featherOffset 返回羽毛当前比首页位置低多少：狐狸蹬开的那一下把它弹回首页位置，略微过头再落稳。
func (s *Scene) featherOffset() float64 {
	sink := s.featherSink()
	if !s.leap || s.t <= pounceKick {
		return sink
	}
	u := clamp64((s.t-pounceKick)/featherLiftSec, 0, 1) - 1
	return sink * -(2.2*u*u*u + 1.2*u*u)
}

// featherRectPx 返回羽毛标志方框在画布上的矩形（左上角原点），按它停在内容区正中时计算。
func (s *Scene) featherRectPx() [4]float64 {
	n := s.featherNorm()
	n[1] += s.featherSink()
	return [4]float64{s.wn[0] + n[0]*s.wn[2], s.wn[1] + n[1]*s.wn[3], n[2] * s.wn[2], n[3] * s.wn[3]}
}

// featherNorm 返回羽毛标志方框在窗口内的归一化矩形；首页还没回传真实位置时按主区域居中估算。
func (s *Scene) featherNorm() [4]float64 {
	f := s.cfg.FeatherWindow
	if f[2] > 0 && f[3] > 0 {
		return [4]float64{f[0] / s.wn1[2], f[1] / s.wn1[3], f[2] / s.wn1[2], f[3] / s.wn1[3]}
	}
	w, h := 70.0*s.scaleD/s.wn1[2], 70.0*s.scaleD/s.wn1[3]
	return [4]float64{(1+float64(s.winVisual.SplitXNorm))/2 - w/2, 0.325, w, h}
}

// featherHitX、featherHitY 是爪子拍中的位置，也是颜色漫开的起点（羽毛方框内归一化，y 向下）。
const featherHitX, featherHitY = 0.36, 0.56

// featherParams 返回羽毛方框、涂色进度与被拍歪的角度；拍中后像挂着的牌子一样晃两下停住。
func (s *Scene) featherParams() (rect, paint [4]float32) {
	n := s.featherNorm()
	for i, v := range n {
		rect[i] = float32(v)
	}
	paint = [4]float32{0, 0, featherHitX, featherHitY}
	if s.winVisual.Enabled && s.leap && s.t > pounceHit {
		q := s.t - pounceHit
		paint[0] = float32(smoothstep64(0, 0.62, q))
		swing := 0.20 * math.Exp(-q*5.5) * math.Sin(q*21) * (1 - smoothstep64(0.55, 0.9, q))
		paint[1] = float32(swing)
	}
	return rect, paint
}

// homeBlend 返回窗口底色由开场的暖光氛围过渡到首页真实颜色的进度，横跨整段跳跃，避免交接时底色闪一下。
func (s *Scene) homeBlend() float64 {
	if !s.winVisual.Enabled || !s.leap {
		return 0
	}
	return smoothstep64(formalBeats.launch, timelineLand-HandoffSettleLeadSec-0.08, s.t)
}

// homeMatch 返回整窗换成首页原样画面的进度：狐狸交给首页组件之后才开始。
func (s *Scene) homeMatch() float64 {
	land := timelineLand - HandoffSettleLeadSec
	return smoothstep64(land, land+0.15, s.t)
}

// splashPaint 从拍中点溅出几滴颜料，沿抛物线落到输入框上沿。
func (s *Scene) splashPaint() {
	f, seat := s.featherRectPx(), s.pounceSeatPoint(0)
	x0, y0 := f[0]+f[2]*featherHitX, s.canvasH-(f[1]+f[3]*featherHitY)
	colors := [4][3]float32{{0.42, 0.50, 0.86}, {0.52, 0.45, 0.86}, {0.63, 0.50, 0.88}, {0.74, 0.55, 0.87}}
	const n = 6
	for i := range n {
		if len(s.particles) >= maxParticles {
			return
		}
		r := s.particleRNG
		life := 0.30 + 0.12*r.Float64()
		up := (30 + 190*r.Float64()) * s.scaleD
		g := 2 * (seat[1] - y0 - up*life) / (life * life)
		toX := x0 + (float64(i)/(n-1)+0.05)*f[2]*2.8 + (r.Float64()-0.5)*f[2]*0.4
		s.particles = append(s.particles, Particle{
			X: x0, Y: y0, VX: (toX - x0) / life, VY: up, Gravity: g / s.scaleD,
			Life: life, Size: 3.2 + 3.0*r.Float64(), Color: colors[i%len(colors)], Kind: 3, Alpha: 1,
		})
	}
}

// pounceCellSize 返回跳跃中像素格的边长：很快收到首页狐狸的画法精度，并取整到物理像素，每一格都是锐利的正方形。
func (s *Scene) pounceCellSize(scale, launchRatio float64) float64 {
	ratio := lerp64(launchRatio, 11, smoothstep64(formalBeats.launch, pounceHit, s.t))
	return math.Max(math.Max(2, s.landCellPx), math.Round(scale/ratio))
}
