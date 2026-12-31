// scene_types.go 定义开场编排的配置结构、渲染遍参数、尘粒状态与基础数学工具。
package foxintro

import "math"

const (
	twoPi         = math.Pi * 2
	fixedSubStep  = 1.0 / 60.0
	springSubRate = 300.0
	maxParticles  = 700
	defaultSeed   = 2026041701

	// 首页逻辑坐标系常量，与样片 home.js 保持一致。
	homeWinX       = 50.0
	homeWinY       = 34.0
	homeWinW       = 1180.0
	homeWinH       = 732.0
	homeCompY      = 300.0
	homeSeatX      = 1021.0
	homePixelScale = 2.25

	seatNormX = (homeSeatX - homeWinX) / homeWinW
	seatNormY = (homeCompY - homeWinY) / homeWinH

	// 开场动作时间线关键点（单位：秒）。
	// 第一幕（0..4.30s）：只有桌面和狐狸，无窗口、无影子、无像素化。
	// 3.30..3.95s 撑起露全脸笑一下歪头，3.95..4.30s 自然把下巴搁回底边放松。
	timelineDim       = 0.15
	timelineEar       = 0.95
	timelineTwitch    = 1.35
	timelineEye       = 1.95
	timelineLookL     = 2.25
	timelineLookR     = 2.75
	timelineUp        = 3.15
	timelineSlapL     = 3.20
	timelineSlapR     = 3.30
	timelineFullFace  = 3.30
	timelineRelaxDown = 3.95

	// 第二幕（4.30..4.75s）：应用窗口自然打开（整张真实界面 0.30s 同步放大淡入，影子 0.45s 长满）。
	timelineWinAppear   = 4.30
	timelineWinScaleDur = 0.30
	timelineWinShadow0  = 0.06
	timelineWinShadow1  = 0.45

	// 第三幕（4.30..7.00s）：狐狸发现应用（竖耳 → 抬眼 → 抬头 → 吓一跳张嘴/瞳孔放大/短缩 0.3s → 探上来露全脸好奇歪头看）。
	timelineLook        = 4.30
	timelineDiscEar     = 4.40
	timelineDiscEye     = 4.50
	timelineDiscHead    = 4.60
	timelineDiscStartle = 4.82
	timelineDuck        = 4.92
	timelineDiscPause   = 5.34
	timelineYou         = 5.50
	timelineGrin        = 6.15

	// 第四幕与第五幕（7.00..12.75s）：伸爪试探、双爪玩耍、蹲蓄与跃入落地，沿用原版节奏。
	timelineReach     = 7.00
	timelineTouch     = 7.48
	timelineBack      = 7.68
	timelineIn        = 8.12
	timelinePlay      = 8.45
	timelineLove      = 9.25
	timelineBoth      = 10.10
	timelineCrouch    = 10.65
	timelineTuckStart = 10.80
	timelineTuckDur   = 0.25
	timelineGo        = 11.15
	timelineFree      = 11.75
	timelineLand      = 12.75
	timelineHi        = 13.05
	timelineEnd       = 15.30
	// 导出给正式开场编排与交接测试的时间线里程碑常量（单位：秒）。
	WindowAppearTimeSec  = timelineWinAppear
	WindowFullTimeSec    = timelineWinAppear + timelineWinShadow1
	TimelineLeapStart    = timelineGo
	LandTimeSec          = timelineLand
	EndTimeSec           = timelineEnd
	HandoffSettleLeadSec = 0.40
)

// TrafficLightsConfig 描述窗口控制按钮（macOS 左上角三圆点 / Windows 右上角三按钮）的归一化几何参数。
// CenterXNorm 相对目标窗口宽度归一化，CenterYNorm 与 RadiusNormH 相对目标窗口高度归一化。
type TrafficLightsConfig struct {
	Enabled      bool
	CenterXNorm  [3]float32
	CenterYNorm  float32
	RadiusNormH  float32
	WindowsStyle bool
}

// WindowVisualConfig 控制正式开场中真实 Plume 窗口的视觉外观：轻阴影、分阶段淡入、控制圆点与浅色暖光。
// 默认零值保持旧样片行为，供 28 时刻给定参数画面比对继续零误差通过。
type WindowVisualConfig struct {
	Enabled       bool
	IsLight       bool
	SplitXNorm    float32
	TitleHNorm    float32
	MaskRectNorm  [4]float32
	TrafficLights TrafficLightsConfig
}

// maskInsetNorm 是问候语与输入框的遮挡范围比主区域左沿多缩进多少（窗口宽度的比例）。
const maskInsetNorm = 0.014

// WithMainLeft 返回主区域左沿落在窗口宽度 leftNorm 处的配置；遮挡范围跟着从主区域里起算，不会盖到侧栏上。
func (v WindowVisualConfig) WithMainLeft(leftNorm float64) WindowVisualConfig {
	v.SplitXNorm = float32(leftNorm)
	v.MaskRectNorm[0] = float32(leftNorm + maskInsetNorm)
	return v
}

// DefaultWindowVisualConfig 返回与真实 Plume 首页布局对齐的窗口视觉配置，并按目标窗口逻辑尺寸自适应侧栏与标题栏比例。
// 侧栏先按默认宽度估算，量到真实位置后由 Player.SetMainLeftPt 换掉。
func DefaultWindowVisualConfig(isLight bool, targetW, targetH float64) WindowVisualConfig {
	if targetW <= 0 {
		targetW = 1240
	}
	if targetH <= 0 {
		targetH = 760
	}
	splitX := clamp64(248.0/targetW, 0.12, 0.40)
	titleH := clamp64(40.0/targetH, 0.03, 0.12)
	maskLeft := clamp64(splitX+maskInsetNorm, 0.14, 0.44)
	return WindowVisualConfig{
		Enabled:      true,
		IsLight:      isLight,
		SplitXNorm:   float32(splitX),
		TitleHNorm:   float32(titleH),
		MaskRectNorm: [4]float32{float32(maskLeft), 0.425, 0.985, 0.780},
		TrafficLights: TrafficLightsConfig{
			Enabled:     true,
			CenterXNorm: [3]float32{float32(20.0 / targetW), float32(40.0 / targetW), float32(60.0 / targetW)},
			CenterYNorm: float32(19.0 / targetH),
			RadiusNormH: float32(6.0 / targetH),
		},
	}
}

// DefaultDarkBlankColor 返回深色主题开场玻璃窗默认底色（sRGB）。
func DefaultDarkBlankColor() [3]float32 {
	return [3]float32{0.118, 0.125, 0.168}
}

// DefaultLightBlankColor 返回浅色主题开场玻璃窗默认底色（sRGB），过渡至浅色主窗口无闪烁。
func DefaultLightBlankColor() [3]float32 {
	return [3]float32{0.935, 0.942, 0.960}
}

// SceneConfig 描述开场编排所需的画布尺寸、缩放、地面高度与窗口布局。
// StartWindow 或 TargetWindow 全零时，按样片默认比例自动推导出不越界的窗口矩形。
// FeatherWindow 是羽毛标志方框在目标窗口内的像素矩形，全零时按主区域居中估算。
// SeatWindow、LandingCellPx 与 BlankColor 为可选交接对齐字段；全零时与样片默认行为完全一致。
type SceneConfig struct {
	CanvasW       int
	CanvasH       int
	Scale         float64
	Ground        float64
	StartWindow   [4]float64
	TargetWindow  [4]float64
	SeatWindow    [2]float64
	FeatherWindow [4]float64
	LandingCellPx float64
	BlankColor    [3]float32
	WindowVisual  WindowVisualConfig
	Radius        float64
	FoxScale      float64
	NonNative     bool
	Seed          uint64
}

// CompParams 对应合成着色器（bg / gl / sc）单次绘制所需的全部数值参数。
type CompParams struct {
	Width      int
	Height     int
	Resolution [2]float32
	Scale      float32
	Time       float32
	Dim        float32
	Sw         float32
	Blur       float32
	Win        [4]float32
	Rad        float32
	WinA       float32
	Nat        float32
	Bow        [4]float32
	BowC       [2]float32
	Grid       [3]float32
	PixOn      float32
	Rip        [12]float32
	Rev        [3]float32
	Blank      [3]float32
	Seam       float32
	Mode       int
	BgOn       float32

	// 正式 Plume 窗口视觉增强参数（WinStyle == 0 时全部关闭，保持旧样片 28 时刻比对零差异）。
	WinStyle   float32
	ShadowA    float32
	ContentA   [4]float32
	LayoutNorm [4]float32
	MaskRect   [4]float32
	// Feather 是羽毛标志方框在窗口内的归一化矩形；Paint 依次为涂色进度、被拍歪的角度、起涂点 x 与 y（方框内归一化）。
	Feather  [4]float32
	Paint    [4]float32
	TrafficA [4]float32
	TrafficB [4]float32
	// Glow 依次为光心横坐标、彩雾浓度、狐狸单位长度；Arc 为光晕圆心、半径与强度，ArcB 为带宽与拱顶相对两脚的亮度。
	Glow [4]float32
	Arc  [4]float32
	ArcB [2]float32
	// Jelly 依次为窗口抖动的支点（像素）、底边歪斜角与拉伸；JellyTop 为顶边慢半拍的歪斜角与拉伸、下沿被拽下的高度与宽度。
	Jelly    [4]float32
	JellyTop [4]float32
}

// FinParams 对应收尾着色器（fin）所需的全部数值参数。
type FinParams struct {
	Width      int
	Height     int
	Bloom      float32
	Nat        float32
	DimA       float32
	Veil       [3]float32 // 压暗桌面用的暖色，不用纯黑，免得浅色桌面发灰
	CutoutWin  float32
	Flat       float32
	UIMatch    float32
	Feather    [4]float32
	PaintOn    float32
	WinStyle   float32
	Rad        float32
	Time       float32
	Resolution [2]float32
	Win        [4]float32
	WinA       float32
	TrafficA   [4]float32
	TrafficB   [4]float32
}

// FramePasses 汇总当前时刻狐狸、像素化、合成与收尾全部渲染遍的参数。
type FramePasses struct {
	HasFox    bool
	Fox       Params
	HasPx     bool
	Px        Params
	HasCompBg bool
	CompBg    CompParams
	CompGl    CompParams
	CompSc    CompParams
	Fin       FinParams
}

// Particle 表示单颗开场光尘粒子的实时物理与外观属性。
type Particle struct {
	X       float64
	Y       float64
	VX      float64
	VY      float64
	Gravity float64
	Age     float64
	Life    float64
	Size    float64
	Color   [3]float32
	Kind    int
	Alpha   float32
	Drag    float64
	Phase   float64
}

type prismRing struct {
	x   float64
	y   float64
	amp float64
	dur float64
	age float64
	// 正式开场的暖光晕：起止半径、带宽（狐狸单位）与拱顶相对两脚的亮度。
	r0, r1, band, crown float64
}

type trailPoint struct {
	x   float64
	y   float64
	age float64
}

// spring 实现与样片 rig.js 一致的阻尼二阶弹簧积分器。
type spring struct {
	x float64
	v float64
	f float64
	z float64
}

func newSpring(initial, freq, damp float64) spring {
	return spring{x: initial, f: freq, z: damp}
}

func (sp *spring) stepTo(target, dt float64) float64 {
	if dt <= 0 {
		return sp.x
	}
	w := twoPi * sp.f
	steps := int(math.Ceil(dt * springSubRate))
	if steps < 1 {
		steps = 1
	}
	h := dt / float64(steps)
	for i := 0; i < steps; i++ {
		sp.v += (w*w*(target-sp.x) - 2*sp.z*w*sp.v) * h
		sp.x += sp.v * h
	}
	return sp.x
}

type vec3 [3]float64

func v3Add(a, b vec3, k float64) vec3 {
	return vec3{a[0] + b[0]*k, a[1] + b[1]*k, a[2] + b[2]*k}
}

func v3Dot(a, b vec3) float64 {
	return a[0]*b[0] + a[1]*b[1] + a[2]*b[2]
}

func v3Len(v vec3) float64 {
	return math.Sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])
}

func v3Norm(v vec3) vec3 {
	l := v3Len(v)
	if l == 0 {
		return vec3{}
	}
	return vec3{v[0] / l, v[1] / l, v[2] / l}
}

func v3Cross(a, b vec3) vec3 {
	return vec3{
		a[1]*b[2] - a[2]*b[1],
		a[2]*b[0] - a[0]*b[2],
		a[0]*b[1] - a[1]*b[0],
	}
}

func v3Lerp(a, b vec3, t float64) vec3 {
	return vec3{
		lerp64(a[0], b[0], t),
		lerp64(a[1], b[1], t),
		lerp64(a[2], b[2], t),
	}
}

// mat3FromEuler 生成与样片 gl.js 中 M3(y, p, r) 完全一致的 3×3 矩阵（行主序局部→世界）。
func mat3FromEuler(yaw, pitch, roll float64) [9]float32 {
	cy, sy := math.Cos(yaw), math.Sin(yaw)
	cp, sp := math.Cos(pitch), math.Sin(pitch)
	cr, sr := math.Cos(roll), math.Sin(roll)

	rotY := [9]float64{
		cy, 0, sy,
		0, 1, 0,
		-sy, 0, cy,
	}
	rotX := [9]float64{
		1, 0, 0,
		0, cp, -sp,
		0, sp, cp,
	}
	rotZ := [9]float64{
		cr, -sr, 0,
		sr, cr, 0,
		0, 0, 1,
	}
	prod := mulMat3(mulMat3(rotZ, rotY), rotX)
	var out [9]float32
	for i := 0; i < 9; i++ {
		out[i] = float32(prod[i])
	}
	return out
}

func mulMat3(a, b [9]float64) [9]float64 {
	var out [9]float64
	for r := 0; r < 3; r++ {
		for c := 0; c < 3; c++ {
			out[r*3+c] = a[r*3]*b[c] + a[r*3+1]*b[3+c] + a[r*3+2]*b[6+c]
		}
	}
	return out
}

func clamp64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func lerp64(a, b, t float64) float64 {
	return a + (b-a)*t
}

func smoothstep64(edge0, edge1, x float64) float64 {
	u := clamp64((x-edge0)/(edge1-edge0), 0, 1)
	return u * u * (3 - 2*u)
}

func easeOutCubic(t float64) float64 {
	u := 1 - clamp64(t, 0, 1)
	return 1 - u*u*u
}

func easeInOutCubic(t float64) float64 {
	u := clamp64(t, 0, 1)
	if u < 0.5 {
		return 4 * u * u * u
	}
	k := -2*u + 2
	return 1 - k*k*k/2
}

// easeOutBackSubtle 提供先快后慢且轻微回弹（在 0.92→1.00 映射下峰值约 1.0039，回弹 ≤ 1%）的窗口打开曲线。
func easeOutBackSubtle(t float64) float64 {
	u := clamp64(t, 0, 1)
	const c1 = 1.15
	const c3 = c1 + 1.0
	d := u - 1.0
	return 1.0 + c3*d*d*d + c1*d*d
}

func (s *Scene) triggerOnce(key string, fn func()) {
	if s.once[key] {
		return
	}
	s.once[key] = true
	fn()
}

func (s *Scene) spawnRing(x, y, amp, dur float64) {
	s.ring = &prismRing{x: x, y: y, amp: amp, dur: dur}
}

func (s *Scene) spawnRipple(x, y, weight float64) {
	s.ripples[s.rippleIdx%3] = [4]float64{x, y, 0, weight}
	s.rippleIdx++
}

func (s *Scene) worldToPx(p vec3) [2]float64 {
	proj := s.foxScale * 7.5 / (7.5 - p[2])
	return [2]float64{
		s.origin[0] + p[0]*proj,
		s.origin[1] + p[1]*proj,
	}
}

func (s *Scene) winBot() float64 {
	return s.canvasH - (s.wn[1] + s.wn[3])
}

func (s *Scene) futureWinBot() float64 {
	return s.canvasH - (s.wn0[1] + s.wn0[3])
}

// maxRestHeadY 计算第一幕与发现初段允许的最大头部高度，保证耳尖距将来窗口下沿至少保留 16pt 净空。
func (s *Scene) maxRestHeadY(earTipWorld float64) float64 {
	if s.s0 <= 0 {
		return 0.16
	}
	avail := s.futureWinBot() - s.ground - 16.0*s.scaleD
	lim := avail/s.s0 - earTipWorld
	return clamp64(lim, -0.35, 0.24)
}

func (s *Scene) updateWindowAppearState(t float64) {
	if t <= timelineWinAppear {
		s.winAppearA = 0
		s.winShadowA = 0
		s.winScale = 0.92
		s.winSidebarA = 0
		s.winLogoA = 0
		return
	}
	dtWin := t - timelineWinAppear
	u := clamp64(dtWin/timelineWinScaleDur, 0, 1)
	// 先快后慢且单帧不透明度增量 ≤ 0.123（60Hz 下远小于 0.20 上限）。
	s.winAppearA = 1.0 - math.Pow(1.0-u, 2.2)
	s.winScale = 0.92 + 0.08*easeOutBackSubtle(u)
	s.winShadowA = smoothstep64(timelineWinShadow0, timelineWinShadow1, dtWin)
	// 标题栏、三圆点、侧栏、羽毛与外框是一整张画面，从第一帧起同进同退，内容不透明度始终与外框一致。
	s.winSidebarA = 1.0
	s.winLogoA = 1.0
}

func (s *Scene) currentWindowRect() [4]float64 {
	w := s.ch[chWin].x
	base := [4]float64{
		lerp64(s.wn0[0], s.wn1[0], w),
		lerp64(s.wn0[1], s.wn1[1], w),
		lerp64(s.wn0[2], s.wn1[2], w),
		lerp64(s.wn0[3], s.wn1[3], w),
	}
	sc := s.winScale
	if sc <= 0 {
		sc = 1
	}
	if math.Abs(sc-1.0) > 1e-6 && w < 0.01 {
		cx := base[0] + base[2]*0.5
		cy := base[1] + base[3]*0.5
		sw := base[2] * sc
		sh := base[3] * sc
		return [4]float64{cx - sw*0.5, cy - sh*0.5, sw, sh}
	}
	return base
}

func (s *Scene) updateWindowRect() {
	s.wn = s.currentWindowRect()
}
