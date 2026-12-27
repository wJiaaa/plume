// scene.go 实现纯 Go 的开场动作编排状态机，管理弹簧通道、鼠标注视、眨眼与光尘推进。
package foxintro

import (
	"math"
	"math/rand/v2"
)

type channelID int

const (
	chHX channelID = iota
	chHY
	chHZ
	chYaw
	chPit
	chRol
	chGX
	chGY
	chLU
	chLW
	chLO
	chEL
	chER
	chELf
	chERf
	chMO
	chMS
	chTL
	chSN
	chL0
	chL1
	chL2
	chR0
	chR1
	chR2
	chLP
	chRP
	chLR
	chRR
	chLSO
	chRSO
	chLCU
	chRCU
	chRWI
	chDim
	chSW
	chBL
	chBW
	chBR
	chBA
	chSX
	chTY
	chTX
	chK0
	chK1
	chWin
	chPupil
	chCount
)

type channelSpec struct {
	initVal float64
	freq    float64
	damp    float64
}

var defaultChannelSpecs = [chCount]channelSpec{
	chHX:    {initVal: 0, freq: 1.8, damp: 0.75},
	chHY:    {initVal: -2.1, freq: 2.1, damp: 0.62},
	chHZ:    {initVal: 0, freq: 3.0, damp: 0.8},
	chYaw:   {initVal: 0, freq: 1.9, damp: 0.74},
	chPit:   {initVal: 0, freq: 2.2, damp: 0.7},
	chRol:   {initVal: 0, freq: 2.0, damp: 0.6},
	chGX:    {initVal: 0, freq: 7.0, damp: 0.85},
	chGY:    {initVal: 0, freq: 7.0, damp: 0.85},
	chLU:    {initVal: 1, freq: 9.0, damp: 0.9},
	chLW:    {initVal: 0, freq: 10.0, damp: 0.9},
	chLO:    {initVal: 0, freq: 6.0, damp: 0.9},
	chEL:    {initVal: 0, freq: 4.2, damp: 0.32},
	chER:    {initVal: 0, freq: 4.6, damp: 0.32},
	chELf:   {initVal: 0, freq: 4.0, damp: 0.4},
	chERf:   {initVal: 0, freq: 4.0, damp: 0.4},
	chMO:    {initVal: 0, freq: 5.0, damp: 0.7},
	chMS:    {initVal: 1, freq: 3.0, damp: 0.8},
	chTL:    {initVal: 0, freq: 5.0, damp: 0.9},
	chSN:    {initVal: 0, freq: 16.0, damp: 1.0},
	chL0:    {initVal: -1.05, freq: 3.4, damp: 0.68},
	chL1:    {initVal: -2.6, freq: 3.4, damp: 0.62},
	chL2:    {initVal: 0.8, freq: 3.4, damp: 0.8},
	chR0:    {initVal: 1.05, freq: 3.4, damp: 0.68},
	chR1:    {initVal: -2.6, freq: 3.4, damp: 0.62},
	chR2:    {initVal: 0.8, freq: 3.4, damp: 0.8},
	chLP:    {initVal: 0, freq: 2.6, damp: 0.9},
	chRP:    {initVal: 0, freq: 2.6, damp: 0.9},
	chLR:    {initVal: 0, freq: 4.0, damp: 0.5},
	chRR:    {initVal: 0, freq: 4.0, damp: 0.5},
	chLSO:   {initVal: 0.1, freq: 5.0, damp: 0.5},
	chRSO:   {initVal: 0.1, freq: 5.0, damp: 0.5},
	chLCU:   {initVal: 0.35, freq: 5.0, damp: 0.55},
	chRCU:   {initVal: 0.35, freq: 5.0, damp: 0.55},
	chRWI:   {initVal: 0, freq: 9.0, damp: 0.9},
	chDim:   {initVal: 0, freq: 0.55, damp: 1.0},
	chSW:    {initVal: 0, freq: 0.6, damp: 0.9},
	chBL:    {initVal: 0, freq: 0.6, damp: 1.0},
	chBW:    {initVal: 0, freq: 0.62, damp: 0.9},
	chBR:    {initVal: 0.3, freq: 0.42, damp: 0.85},
	chBA:    {initVal: 0, freq: 0.42, damp: 0.9},
	chSX:    {initVal: 0, freq: 4.0, damp: 0.4},
	chTY:    {initVal: 0, freq: 1.6, damp: 0.4},
	chTX:    {initVal: 0, freq: 1.6, damp: 0.4},
	chK0:    {initVal: 0, freq: 3.0, damp: 0.8},
	chK1:    {initVal: 0, freq: 3.0, damp: 0.8},
	chWin:   {initVal: 0, freq: 1.1, damp: 0.86},
	chPupil: {initVal: 0, freq: 6.0, damp: 0.75},
}

// Scene 保存整段毛绒狐狸开场动画的纯数据状态。
// 同样的初始配置与时间步序列每次推进都会得到完全一致的结果。
type Scene struct {
	cfg SceneConfig

	canvasW     float64
	canvasH     float64
	scaleD      float64
	ground      float64
	s0          float64
	wn0         [4]float64
	wn1         [4]float64
	wn          [4]float64
	radius      float64
	foxFS       float64
	native      bool
	seed        uint64
	seatWin     [2]float64
	landCellPx  float64
	blankColor  [3]float32
	winVisual   WindowVisualConfig
	windowAlpha float64
	winAppearA  float64
	winShadowA  float64
	winScale    float64
	winSidebarA float64
	winLogoA    float64

	t         float64
	clock     float64
	origin    [2]float64
	foxScale  float64
	spin      float64
	headLead  float64
	warp      mat2
	body      bool
	stand     bool // 正式开场站起来、起跳前：身体已露出，爪子仍按屏幕底边坐标摆放
	leap      bool
	pix       bool
	landed    bool
	rev       float64
	seam      float64
	seamFlash float64
	blinkCD   float64
	blinkVal  float64
	prevHYVel float64
	leapX0    float64
	leapY0    float64
	lastLeapT float64

	ch   [chCount]spring
	tg   [chCount]float64
	lagL spring
	lagR spring
	flL  spring
	flR  spring

	once      map[string]bool
	ripples   [3][4]float64
	jelly     windowJelly
	rippleIdx int
	ring      *prismRing
	trail     []trailPoint

	mouseX  float64
	mouseY  float64
	mouseAt float64

	emitAcc     float64
	particles   []Particle
	particleRNG *rand.Rand
	blinkRNG    *rand.Rand
	armClear    armClearState
}

// NewScene 根据画布与窗口配置创建一个处于 0 秒起点的开场编排实例。
func NewScene(cfg SceneConfig) *Scene {
	s := &Scene{cfg: cfg}
	s.resolveLayout()
	s.Reset()
	return s
}

// Reset 将开场编排重置到 0 秒初始状态与确定性随机序列。
func (s *Scene) Reset() {
	s.t = 0
	s.clock = 0
	s.origin = [2]float64{s.canvasW / 2, s.ground}
	s.foxScale = s.s0
	s.spin = 0
	s.headLead = 0
	s.warp = identity2
	s.body, s.stand = false, false
	s.leap = false
	s.pix = true
	s.landed = false
	s.rev = 0
	s.seam = 0
	s.seamFlash = 0
	s.blinkCD = 1.2
	s.blinkVal = 1
	s.prevHYVel = 0
	s.leapX0 = 0
	s.leapY0 = 0
	s.lastLeapT = 0

	for i := channelID(0); i < chCount; i++ {
		spec := defaultChannelSpecs[i]
		s.ch[i] = newSpring(spec.initVal, spec.freq, spec.damp)
		s.tg[i] = spec.initVal
	}
	s.lagL = newSpring(0, 4, 0.4)
	s.lagR = newSpring(0, 4, 0.4)
	s.flL = newSpring(0, 4, 0.45)
	s.flR = newSpring(0, 4, 0.45)

	s.once = make(map[string]bool, 16)
	for i := range s.ripples {
		s.ripples[i] = [4]float64{0, 0, 9, 0}
	}
	s.rippleIdx = 0
	s.jelly = newWindowJelly()
	s.ring = nil
	s.trail = s.trail[:0]

	s.mouseX = 0
	s.mouseY = 0
	s.mouseAt = -9

	s.emitAcc = 0
	s.particles = s.particles[:0]
	s.windowAlpha = 1
	s.winAppearA = 0
	s.winShadowA = 0
	s.winScale = 0.92
	s.winSidebarA = 0
	s.winLogoA = 0
	s.updateWindowRect()

	s.particleRNG = rand.New(rand.NewPCG(s.seed, s.seed^0x9e3779b97f4a7c15))
	// 眨眼使用独立固定种子，避免首次重置落在 4.45..5.85s 窗口内导致与参考序列偏离。
	s.blinkRNG = rand.New(rand.NewPCG(0x51a7c3d9, 0x13579bdf))
	s.armClear.reset()
}

// SetMouse 更新画布像素坐标系（左上角原点）下的鼠标位置，仅在允许时段影响眼神和头部朝向。
func (s *Scene) SetMouse(x, y float64) {
	s.mouseX = x
	s.mouseY = y
	s.mouseAt = s.clock
}

// Step 按给定时间增量（单位：秒）推进开场编排。
// 单次大于 1/60 秒的步长会自动均分为不超过 1/60 秒的子步，防止变步长下发散或跳过短动作。
func (s *Scene) Step(dt float64) {
	if dt <= 0 || math.IsNaN(dt) || math.IsInf(dt, 0) {
		return
	}
	if dt <= fixedSubStep+1e-9 {
		s.stepOnce(dt)
		return
	}
	subCount := int(math.Ceil(dt / fixedSubStep))
	subDT := dt / float64(subCount)
	for i := 0; i < subCount; i++ {
		s.stepOnce(subDT)
	}
}

// Time 返回当前编排时间（单位：秒）。
func (s *Scene) Time() float64 { return s.t }

// Origin 返回狐狸世界原点在画布左下角像素坐标系中的位置。
func (s *Scene) Origin() [2]float64 { return s.origin }

// FoxScaleValue 返回狐狸当前世界到设备像素的缩放系数 S。
func (s *Scene) FoxScaleValue() float64 { return s.foxScale }

// WindowRect 返回当前插值后的窗口矩形 [x, y, w, h]（画布左上角像素）。
func (s *Scene) WindowRect() [4]float64 { return s.wn }

// StartWindowRect 返回起始窗口矩形 [x, y, w, h]（画布左上角像素）。
func (s *Scene) StartWindowRect() [4]float64 { return s.wn0 }

// TargetWindowRect 返回目标窗口矩形 [x, y, w, h]（画布左上角像素）。
func (s *Scene) TargetWindowRect() [4]float64 { return s.wn1 }

// SeatPos 返回目标窗口输入框右上角的小狐狸落座点（画布左下角像素坐标）。
func (s *Scene) SeatPos() [2]float64 {
	if s.seatWin[0] > 0 || s.seatWin[1] > 0 {
		return [2]float64{
			s.wn1[0] + s.seatWin[0],
			s.canvasH - (s.wn1[1] + s.seatWin[1]),
		}
	}
	return [2]float64{
		s.wn1[0] + s.wn1[2]*seatNormX,
		s.canvasH - (s.wn1[1] + s.wn1[3]*seatNormY),
	}
}

// SetWindowAlpha 调整合成层中玻璃窗体（含阴影）的可见不透明度 [0, 1]，
// 供真主窗口落地就位后快速退去内层玻璃、平滑露出底层真实首页与像素狐狸。
func (s *Scene) SetWindowAlpha(alpha float64) {
	s.windowAlpha = clamp64(alpha, 0, 1)
}

// SetWindowVisual 更新正式开场窗口视觉外观配置（含三圆点坐标、分割线与浅色暖光）。
func (s *Scene) SetWindowVisual(vis WindowVisualConfig) {
	s.cfg.WindowVisual = vis
	s.winVisual = vis
}

// SetFeatherWindow 更新羽毛标志方框在目标窗口内的真实像素矩形 [x, y, w, h]。
func (s *Scene) SetFeatherWindow(rect [4]float64) {
	s.cfg.FeatherWindow = rect
}

// SetSeatWindow 更新像素狐狸在目标窗口内的真实落座局部像素坐标及物理格宽（可选）。
func (s *Scene) SetSeatWindow(seatX, seatY, cellPx float64) {
	s.cfg.SeatWindow = [2]float64{seatX, seatY}
	s.seatWin = s.cfg.SeatWindow
	if cellPx > 0 {
		s.cfg.LandingCellPx = cellPx
		s.landCellPx = cellPx
	}
}

// Landed 报告狐狸是否已经跃入并落座于目标窗口。
func (s *Scene) Landed() bool { return s.landed }

// PixActive 报告当前是否处于狐狸像素化绘制生效阶段。
func (s *Scene) PixActive() bool { return s.pix }

// Leaping 报告狐狸是否已进入跃入窗口阶段。
func (s *Scene) Leaping() bool { return s.leap }

// HasRing 报告当前是否存在正在扩散的光环。
func (s *Scene) HasRing() bool { return s.ring != nil }

// ScaleValue 返回当前设备像素缩放比 D。
func (s *Scene) ScaleValue() float64 { return s.scaleD }

// SetResolution 在不重置动画时间线与弹簧状态的前提下更新画布分辨率、缩放比与狐狸渲染比例，
// 保证画质降档前后狐狸与窗口在逻辑坐标系中的位置与大小保持连续一致。
func (s *Scene) SetResolution(canvasW, canvasH int, scale, ground, foxScale float64) {
	if canvasW <= 0 || canvasH <= 0 || scale <= 0 {
		return
	}
	oldW, oldH := s.canvasW, s.canvasH
	rx := float64(canvasW) / oldW
	ry := float64(canvasH) / oldH
	if oldW <= 0 || oldH <= 0 {
		rx, ry = 1, 1
	}

	s.cfg.CanvasW = canvasW
	s.cfg.CanvasH = canvasH
	s.cfg.Scale = scale
	s.cfg.Ground = ground
	if foxScale > 0 {
		s.cfg.FoxScale = foxScale
	}
	if !isZeroRect4(s.cfg.StartWindow) {
		s.cfg.StartWindow = [4]float64{
			s.cfg.StartWindow[0] * rx,
			s.cfg.StartWindow[1] * ry,
			s.cfg.StartWindow[2] * rx,
			s.cfg.StartWindow[3] * ry,
		}
	}
	if !isZeroRect4(s.cfg.TargetWindow) {
		s.cfg.TargetWindow = [4]float64{
			s.cfg.TargetWindow[0] * rx,
			s.cfg.TargetWindow[1] * ry,
			s.cfg.TargetWindow[2] * rx,
			s.cfg.TargetWindow[3] * ry,
		}
	}
	if s.cfg.SeatWindow[0] > 0 || s.cfg.SeatWindow[1] > 0 {
		s.cfg.SeatWindow = [2]float64{
			s.cfg.SeatWindow[0] * rx,
			s.cfg.SeatWindow[1] * ry,
		}
	}
	s.cfg.FeatherWindow = [4]float64{
		s.cfg.FeatherWindow[0] * rx, s.cfg.FeatherWindow[1] * ry, s.cfg.FeatherWindow[2] * rx, s.cfg.FeatherWindow[3] * ry,
	}
	if s.cfg.LandingCellPx > 0 && ry > 0 {
		s.cfg.LandingCellPx *= ry
	}

	s.resolveLayout()
	s.updateWindowRect()

	if !s.leap {
		s.origin = [2]float64{s.canvasW / 2, s.ground}
		s.foxScale = s.s0
	} else {
		s.origin[0] *= rx
		s.origin[1] *= ry
		s.leapX0 *= rx
		s.leapY0 *= ry
		s.foxScale *= ry
	}
	for i := range s.ripples {
		s.ripples[i][0] *= rx
		s.ripples[i][1] *= ry
	}
	if s.ring != nil {
		s.ring.x *= rx
		s.ring.y *= ry
	}
	for i := range s.trail {
		s.trail[i].x *= rx
		s.trail[i].y *= ry
	}
	for i := range s.particles {
		s.particles[i].X *= rx
		s.particles[i].Y *= ry
	}
	s.mouseX *= rx
	s.mouseY *= ry
}

// Particles 返回当前存活尘粒的只读副本。
func (s *Scene) Particles() []Particle {
	out := make([]Particle, len(s.particles))
	copy(out, s.particles)
	return out
}

func (s *Scene) stepOnce(dt float64) {
	s.t += dt
	s.clock += dt

	t := s.t
	s.updateWindowAppearState(t)
	s.updateWindowRect()
	if !s.leap {
		s.origin = [2]float64{s.canvasW / 2, s.ground}
		s.foxScale = s.s0
	}
	wob := math.Sin(t * 2.1)
	breath := math.Sin(t * 2.6)

	s.stepBackdropChannels(t)
	beats := s.beats()
	switch {
	case s.winVisual.Enabled && t >= timelineYou && t < beats.launch:
		s.stepStand(t, breath)
	case t < timelineLook:
		s.stepPeekAndLookPhase(t)
		s.poseUnderWindow(t, breath)
	case t < timelineReach:
		s.stepDiscoverWindowPhase(t, breath)
		s.poseUnderWindow(t, breath)
	case t < beats.both:
		s.stepReachAndWavePhase(t)
	case t < beats.launch:
		s.stepCrouchPhase(t)
	default:
		s.stepLeapPhase(dt, t)
	}

	s.prevHYVel = s.ch[chHY].v
	lagY := clamp64(-s.ch[chHY].v*0.10, -0.5, 0.5)
	lagX := clamp64(s.ch[chYaw].v*0.10, -0.4, 0.4)

	s.stepMouseLook(t)
	s.stepSniffAndBlink(dt, t)
	s.stepAllSprings(dt, t, lagY, lagX, breath, wob)
	s.stepHeadYield(dt)
	s.stepEffectsAndParticles(dt, t)
}

func (s *Scene) stepMouseLook(t float64) {
	if s.clock-s.mouseAt >= 1.6 || t <= timelineYou+0.10 || t >= timelineReach {
		return
	}
	p := s.worldToPx(vec3{s.ch[chHX].x, s.ch[chHY].x, 0.8})
	mx := (s.mouseX - p[0]) / s.foxScale
	my := (s.canvasH - s.mouseY - p[1]) / s.foxScale
	s.tg[chGX] = clamp64(mx*0.55, -1.1, 1.1)
	s.tg[chGY] = clamp64(my*0.60, -1.0, 1.1)
	s.tg[chYaw] = clamp64(mx*0.20, -0.5, 0.5)
	s.tg[chPit] = clamp64(-my*0.14, -0.3, 0.28)
	s.tg[chLO] = 0
	s.tg[chLU] = 1
}

func (s *Scene) stepSniffAndBlink(dt, t float64) {
	cycle := math.Mod(s.clock, 4.6)
	sniffing := (t > timelineLookL-0.1 && t < timelineLookL+0.45) ||
		(t > timelineBack+0.05 && t < timelineIn-0.05) ||
		(t > timelineUp+1 && t < timelineReach && cycle > 3.9 && cycle < 4.35)
	if sniffing {
		s.tg[chSN] = math.Sin(t * 42)
	} else {
		s.tg[chSN] = 0
	}

	s.blinkCD -= dt
	bl := 1.0
	if s.blinkCD < 0.15 {
		v := math.Abs(s.blinkCD/0.075 - 1)
		if v < 1 {
			bl = v
		}
	}
	if s.blinkCD < 0 {
		s.blinkCD = 1.1 + s.blinkRNG.Float64()*2.4
	}
	if t < timelineUp+0.9 ||
		(t > timelineGrin-0.3 && t < timelineGrin+0.9) ||
		(t > timelineReach-0.1 && t < timelinePlay+0.5) ||
		t > s.beats().love {
		s.blinkCD = math.Max(s.blinkCD, 0.3)
	}
	s.blinkVal = bl
}

func (s *Scene) stepAllSprings(dt, t, lagY, lagX, breath, wob float64) {
	for i := channelID(0); i < chCount; i++ {
		v := s.tg[i]
		switch i {
		case chEL:
			v += lagY*0.5 + lagX
		case chER:
			v += lagY*0.5 - lagX
		case chELf, chERf:
			v += lagY
		case chHY:
			if t > timelineUp && t < s.beats().launch {
				v += 0.012 * breath
			}
		case chRol:
			if t > timelineUp {
				v += 0.012 * wob
			}
		}
		s.ch[i].stepTo(v, dt)
	}

	s.lagL.stepTo(clamp64(-s.ch[chL0].v*0.11, -0.65, 0.65), dt)
	s.lagR.stepTo(clamp64(-s.ch[chR0].v*0.11, -0.65, 0.65), dt)
	s.flL.stepTo(clamp64(s.ch[chL1].v*0.085, -0.65, 0.65), dt)
	s.flR.stepTo(clamp64(s.ch[chR1].v*0.085, -0.65, 0.65), dt)
}

func (s *Scene) stepEffectsAndParticles(dt, t float64) {
	for i := range s.ripples {
		s.ripples[i][2] += dt
	}
	s.stepJelly(dt)
	s.seam = math.Max(0, s.seam-dt*1.8)
	s.seamFlash = math.Max(0, s.seamFlash-dt/0.075)
	if s.ring != nil {
		s.ring.age += dt
		if s.ring.age > s.ring.dur {
			s.ring = nil
		}
	}
	if start := s.revealStart(); t > start {
		s.rev = t - start
	}

	rate := 0.0
	switch {
	case t < timelineDim:
		rate = 0
	case t < timelineUp:
		rate = 16
	case t < s.beats().launch:
		rate = 6
	default:
		rate = 3
	}
	s.emitAcc += dt * rate
	for s.emitAcc > 1 {
		s.emitAcc--
		s.emitDustParticle()
	}

	kept := s.particles[:0]
	for _, p := range s.particles {
		p.Age += dt
		p.VY += p.Gravity * s.scaleD * dt
		p.X += (p.VX + math.Sin(p.Age*2+p.Phase)*14*s.scaleD) * dt
		if p.Kind >= 2 {
			p.Y += p.VY * dt
		} else {
			p.Y += p.VY * dt * s.scaleD
		}
		p.VX *= 1 - p.Drag*dt
		if p.Gravity == 0 {
			p.VY *= 1 - p.Drag*dt*0.4
		}
		if p.Age < p.Life && p.Y > -40 {
			kept = append(kept, p)
		}
	}
	s.particles = kept
}

func (s *Scene) emitDustParticle() {
	if len(s.particles) >= maxParticles {
		return
	}
	r := s.particleRNG
	x := s.canvasW * (0.5 + (r.Float64()-0.5)*0.8)
	vx := (r.Float64() - 0.5) * 14
	vy := 30 + r.Float64()*90
	life := 4.0 * (0.6 + r.Float64()*0.8)
	size := 2.2 * (0.5 + r.Float64())
	phase := r.Float64() * 6
	s.particles = append(s.particles, Particle{
		X:     x,
		Y:     -8,
		VX:    vx,
		VY:    vy,
		Life:  life,
		Size:  size,
		Color: s.dustColor(),
		Kind:  0,
		Alpha: 0.55,
		Drag:  0.1,
		Phase: phase,
	})
}
