// scene.go 实现首页背景的像素小图模拟：飘落、上升、绽放、静止四种运动，只算位置和透明度，不碰界面。
package backdrop

import (
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"slices"
	"time"
)

// SceneMotion 是一层小图的运动方式。
type SceneMotion uint8

// SceneFall 等常量列出支持的四种运动。
const (
	SceneFall SceneMotion = iota
	SceneRise
	SceneBurst
	SceneStill
)

// ScenePlace 是静止小图挂靠的地方：区域顶边或输入框上沿。
type ScenePlace uint8

// SceneTop 从顶边往下挂，SceneLedge 站在上沿。
const (
	SceneTop ScenePlace = iota
	SceneLedge
)

// SceneSide 是横向位置从哪里量起。
type SceneSide uint8

// SceneLeft 等常量列出三种起量位置。
const (
	SceneLeft SceneSide = iota
	SceneCenter
	SceneRight
)

// SceneInk 是一种颜色在浅色与深色主题下的取值；Twinkle 表示像灯一样一明一暗。
type SceneInk struct {
	Light, Dark color.NRGBA
	Twinkle     bool
}

// At 按深色程度 mix（0 浅、1 深）取这种颜色。
func (k SceneInk) At(mix float64) color.NRGBA {
	lerp := func(a, b uint8) uint8 { return uint8(math.Round(float64(a) + (float64(b)-float64(a))*mix)) }
	return color.NRGBA{
		R: lerp(k.Light.R, k.Dark.R), G: lerp(k.Light.G, k.Dark.G),
		B: lerp(k.Light.B, k.Dark.B), A: lerp(k.Light.A, k.Dark.A),
	}
}

// SceneRun 是小图一行里同色的一段。
type SceneRun struct{ X, Y, W, Ink int }

// SceneSprite 是一张像素小图。Glow 是身后柔光的颜色，小于 0 表示没有。
type SceneSprite struct {
	W, H int
	Runs []SceneRun
	Glow int

	from  image.Rectangle
	lamps []sceneLamps
}

// SceneAnchor 是一张静止小图的位置，单位为格：X 是中线离起量位置的距离，Y 是挂绳长度或离地高度。
type SceneAnchor struct {
	From SceneSide
	X, Y float64
}

// SceneLayer 描述一层小图。
type SceneLayer struct {
	Motion             SceneMotion
	Sprites            []int
	Count              int
	MinSpeed, MaxSpeed float64
	Sway               float64
	MinGap, MaxGap     time.Duration
	Place              ScenePlace
	Anchors            []SceneAnchor
	// Repeat 表示把唯一一张小图沿顶边铺满。
	Repeat bool
	// SettleInk 小于 0 表示不积。
	SettleInk int
}

// Scene 是一份不可变的首页背景内容，用 NewScene 生成。
type Scene struct {
	Inks        []SceneInk
	Sprites     []SceneSprite
	Layers      []SceneLayer
	BurstSparks int

	sheetH int
}

const (
	sceneMaxStep  = 0.05
	sceneSideFade = 34
	sceneTopFade  = 40
	sceneRiseTop  = 14
	sceneRiseLow  = 20
	// 飘动的小图只在输入框正上方往两侧多出这么宽的一带里出现，不铺满整个首页；窗口很高时也不从太高处落下。
	sceneOverhang = 78
	sceneMaxFall  = 330
)

type sceneFlake struct {
	layer, sprite int
	x, y          float64
	speed         float64
	phase, freq   float64
	lane          float64
}

// SceneBox 是一块矩形范围，单位为格。
type SceneBox struct{ X0, Y0, X1, Y1 float64 }

func (b SceneBox) overlaps(o SceneBox, slack float64) bool {
	return b.X0+slack < o.X1 && o.X0+slack < b.X1 && b.Y0 < o.Y1 && o.Y0 < b.Y1
}

// SceneArea 是背景所在的区域，单位为格，原点在左上角，Y 向下，底边就是输入框上沿。
// Ledge0 与 Ledge1 是上沿能站东西的左右两端，Keep 是静止小图要让开的标志和标题。
type SceneArea struct {
	W, H           float64
	Ledge0, Ledge1 float64
	Keep           []SceneBox
}

// snapped 把区域对齐到整格：静止的小图才能合成一张一格一像素的图。宽高往外取，上沿两端往里收。
func (a SceneArea) snapped() SceneArea {
	const slop = 1e-3
	a.W, a.H = math.Ceil(a.W-slop), math.Ceil(a.H-slop)
	a.Ledge0, a.Ledge1 = math.Ceil(a.Ledge0-slop), math.Floor(a.Ledge1+slop)
	return a
}

// Equal 报告两块区域是否完全相同。
func (a SceneArea) Equal(b SceneArea) bool {
	return a.W == b.W && a.H == b.H && a.Ledge0 == b.Ledge0 && a.Ledge1 == b.Ledge1 && slices.Equal(a.Keep, b.Keep)
}

// SceneSim 推进一份背景的全部粒子。
type SceneSim struct {
	scene        *Scene
	rng          *rand.Rand
	area         SceneArea
	band0, band1 float64
	sky          float64
	clock        float64
	flakes       []sceneFlake
	bursts       []sceneBurst
	props        []sceneProp
	drift        []uint8
	driftInk     int
	stillRev     int
	driftPhase   [2]float64
	lively       bool
	burstRight   bool
}

// NewSceneSim 创建模拟；seed 相同则画面逐帧相同。
func NewSceneSim(scene *Scene, seed uint64) *SceneSim {
	s := &SceneSim{scene: scene, rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
	s.driftPhase = [2]float64{s.between(0, 2*math.Pi), s.between(0, 2*math.Pi)}
	return s
}

// Resize 设置区域。首次调用时把粒子铺满全高，之后按比例搬动，不重新开始。
func (s *SceneSim) Resize(area SceneArea) {
	if area = area.snapped(); area.W < 1 || area.H < 1 || area.Equal(s.area) {
		return
	}
	first, old, from0, from1 := s.Empty(), s.area, s.band0, s.band1
	s.area = area
	s.band0, s.band1 = math.Max(0, area.Ledge0-sceneOverhang), math.Min(area.W, area.Ledge1+sceneOverhang)
	s.sky = math.Max(0, area.H-sceneMaxFall)
	if first {
		s.populate()
	} else {
		for i := range s.flakes {
			f := &s.flakes[i]
			f.x = s.band0 + (f.x-from0)*(s.band1-s.band0)/math.Max(1, from1-from0)
			f.y *= area.H / old.H
		}
	}
	s.arrange()
}

// Empty 报告模拟是否还没定过大小。
func (s *SceneSim) Empty() bool { return s.area.W == 0 }

// Size 返回区域宽高（格），都是整数。
func (s *SceneSim) Size() (w, h float64) { return s.area.W, s.area.H }

// StillRev 在静止小图重新摆放后变化，据此判断 StillPicture 要不要重画。
func (s *SceneSim) StillRev() int { return s.stillRev }

func (s *SceneSim) between(lo, hi float64) float64 { return lo + (hi-lo)*s.rng.Float64() }

func (s *SceneSim) pick(l *SceneLayer) int { return l.Sprites[s.rng.IntN(len(l.Sprites))] }

func (s *SceneSim) populate() {
	for li := range s.scene.Layers {
		l := &s.scene.Layers[li]
		switch l.Motion {
		case SceneFall, SceneRise:
			// 每片先占一条竖道再错开高度，稀疏时也不会挤成一团。
			order := s.rng.Perm(l.Count)
			for i := range l.Count {
				f := sceneFlake{layer: li, lane: (float64(i) + s.rng.Float64()) / float64(l.Count)}
				s.launchFlake(&f)
				f.y = s.sky + (float64(order[i])+s.rng.Float64())/float64(l.Count)*(s.area.H-s.sky)
				s.flakes = append(s.flakes, f)
			}
		case SceneBurst:
			for i := range l.Count {
				b := sceneBurst{layer: li, wait: 0.6 + float64(i)*s.between(l.MinGap.Seconds(), l.MaxGap.Seconds())/float64(l.Count)}
				s.bursts = append(s.bursts, b)
			}
		}
	}
}

func (s *SceneSim) launchFlake(f *sceneFlake) {
	l := &s.scene.Layers[f.layer]
	f.sprite = s.pick(l)
	f.speed = s.between(l.MinSpeed, l.MaxSpeed)
	f.phase = s.between(0, 2*math.Pi)
	f.freq = s.between(0.5, 1.1)
	f.lane = math.Mod(f.lane+0.38+s.between(-0.06, 0.06), 1)
	f.x = s.band0 + f.lane*(s.band1-s.band0)
	size := float64(s.scene.Sprites[f.sprite].H)
	if l.Motion == SceneRise {
		f.y = s.area.H + size
	} else {
		f.y = s.sky - size
	}
}

// Step 推进 dt 秒。
func (s *SceneSim) Step(dt float64) {
	if s.Empty() {
		return
	}
	for dt > 0 {
		d := math.Min(dt, sceneMaxStep)
		s.clock += d
		for i := range s.flakes {
			s.stepFlake(&s.flakes[i], d)
		}
		for i := range s.bursts {
			s.stepBurst(&s.bursts[i], d)
		}
		dt -= d
	}
}

func (s *SceneSim) stepFlake(f *sceneFlake, d float64) {
	size := float64(s.scene.Sprites[f.sprite].H)
	if s.scene.Layers[f.layer].Motion == SceneRise {
		if f.y -= f.speed * d; f.y < s.sky-size {
			s.launchFlake(f)
		}
		return
	}
	if f.y += f.speed * d; f.y >= s.area.H-size/2 {
		s.launchFlake(f)
	}
}

// flakeX 返回小图中心的横向位置。
func (s *SceneSim) flakeX(f *sceneFlake) float64 {
	return f.x + s.scene.Layers[f.layer].Sway*math.Sin(f.phase+s.clock*f.freq)
}

// NextWake 返回多久之后才需要下一帧；0 表示正在动，要逐帧推进。
func (s *SceneSim) NextWake() time.Duration {
	if len(s.flakes) > 0 || s.lively {
		return 0
	}
	next := math.Inf(1)
	for i := range s.bursts {
		if s.bursts[i].wait <= 0 {
			return 0
		}
		next = math.Min(next, s.bursts[i].wait)
	}
	if math.IsInf(next, 1) {
		return time.Hour
	}
	return time.Duration(next * float64(time.Second))
}

func easeOutCubic(t float64) float64 { return 1 - math.Pow(1-t, 3) }

func smooth01(v float64) float64 {
	v = math.Max(0, math.Min(1, v))
	return v * v * (3 - 2*v)
}

// SceneFill 画一块同色矩形，坐标以格为单位。
type SceneFill func(x, y, w, h float64, ink int, alpha float64)

// SceneStamp 把图集里 from 这一块贴到以 (x, y) 为左上角的地方，一个像素铺满一格。
type SceneStamp func(from image.Rectangle, x, y, alpha float64)

// SceneGlow 画一圈从圆心往外淡出的柔光，r 是半径。
type SceneGlow func(x, y, r float64, ink int, alpha float64)

// SceneBrush 是画会动的部分要用的三种笔。
type SceneBrush struct {
	Fill  SceneFill
	Stamp SceneStamp
	Glow  SceneGlow
}

// Paint 画出会动的部分：升起和绽放的在远处，最先画；然后是灯光和摇摆的挂饰；飘落的离人最近，最后画。
func (s *SceneSim) Paint(b SceneBrush) {
	if s.Empty() {
		return
	}
	s.paintMoving(b, true)
	s.paintLights(b)
	s.paintMoving(b, false)
}

func (s *SceneSim) paintMoving(brush SceneBrush, far bool) {
	for li := range s.scene.Layers {
		if m := s.scene.Layers[li].Motion; (m == SceneRise || m == SceneBurst) != far {
			continue
		}
		for i := range s.flakes {
			if f := &s.flakes[i]; f.layer == li {
				s.paintFlake(f, brush)
			}
		}
		for i := range s.bursts {
			if b := &s.bursts[i]; b.layer == li && b.wait <= 0 {
				s.paintBurst(b, brush)
			}
		}
	}
}

// flakeAlpha 让飘动的小图在左右两侧和顶部渐隐，看不出区域的边界。上升的小图在远处：过了布景的高度才显出来，
// 到顶边的花环之前就淡掉。
func (s *SceneSim) flakeAlpha(f *sceneFlake, x float64) float64 {
	a := smooth01(math.Min(x-s.band0, s.band1-x) / sceneSideFade)
	if s.scene.Layers[f.layer].Motion == SceneRise {
		return a * smooth01((f.y-s.sky-sceneRiseTop)/sceneTopFade) * smooth01((s.area.H-f.y-sceneRiseLow)/sceneTopFade)
	}
	return a * smooth01((f.y-s.sky)/sceneTopFade)
}

func (s *SceneSim) paintFlake(f *sceneFlake, brush SceneBrush) {
	sp := &s.scene.Sprites[f.sprite]
	x := s.flakeX(f)
	a := s.flakeAlpha(f, x)
	if a <= 0.01 {
		return
	}
	if sp.Glow >= 0 {
		brush.Glow(x, f.y, sceneGlowReach*float64(max(sp.W, sp.H)), sp.Glow, a*s.breath(f.phase))
	}
	brush.Stamp(sp.from, x-float64(sp.W)/2, f.y-float64(sp.H)/2, a)
}
