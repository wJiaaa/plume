// scene.go 实现首页背景的像素小图模拟：飘落、上升、绽放、静止四种运动，只算位置和透明度，不碰界面。
package backdrop

import (
	"image/color"
	"math"
	"math/rand/v2"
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

// SceneInk 是一种颜色在浅色与深色主题下的取值。
type SceneInk struct{ Light, Dark color.NRGBA }

// At 按深色程度 mix（0 浅、1 深）取这种颜色。
func (k SceneInk) At(mix float64) color.NRGBA {
	lerp := func(a, b uint8) uint8 { return uint8(math.Round(float64(a) + (float64(b)-float64(a))*mix)) }
	return color.NRGBA{
		R: lerp(k.Light.R, k.Dark.R), G: lerp(k.Light.G, k.Dark.G),
		B: lerp(k.Light.B, k.Dark.B), A: lerp(k.Light.A, k.Dark.A),
	}
}

// SceneRun 是小图一行里同色的连续几格。
type SceneRun struct{ X, Y, W, Ink int }

// SceneSprite 是一张已按行合并的像素小图。
type SceneSprite struct {
	W, H int
	Runs []SceneRun
}

// SceneAnchor 是静止小图顶边中点的位置，X 为 [-1,1]、Y 为 [0,1]，按区域大小换算。
type SceneAnchor struct{ X, Y float64 }

// SceneLayer 描述一层小图。
type SceneLayer struct {
	Motion             SceneMotion
	Sprites            []int
	Count              int
	MinSpeed, MaxSpeed float64
	Sway               float64
	MinGap, MaxGap     time.Duration
	Anchors            []SceneAnchor
	// SettleInk 小于 0 表示不积。
	SettleInk int
}

// Scene 是一份不可变的首页背景内容。
type Scene struct {
	Inks        []SceneInk
	Sprites     []SceneSprite
	Layers      []SceneLayer
	BurstSparks int
}

const (
	sceneMaxStep   = 0.05
	scenePileMax   = 3
	sceneRocketSec = 0.95
	sceneSparkSec  = 1.7
	sceneSparkDrag = 2.7
	sceneSparkFall = 24
	sceneSparkTail = 5
	sceneTailSec   = 0.045
	sceneSideFade  = 34
	sceneTopFade   = 40
	sceneTrail     = 7
	sceneSparkFade = 12
)

type sceneFlake struct {
	layer, sprite int
	x, y          float64
	speed         float64
	phase, freq   float64
	lane          float64
}

type sceneSpark struct {
	sprite         int
	x, y, vx, vy   float64
	life, lifespan float64
	tail           [sceneSparkTail][2]float64
	tailAge        float64
}

type sceneBurst struct {
	layer    int
	wait     float64
	age      float64
	x, y     float64
	peak     float64
	exploded bool
	sparks   []sceneSpark
}

type scenePile struct {
	ink    int
	height []uint8
}

// SceneSim 推进一份背景的全部粒子。坐标以格为单位，原点在区域左上角，Y 向下，区域底边就是输入框上沿。
type SceneSim struct {
	scene  *Scene
	rng    *rand.Rand
	w, h   float64
	ledge0 float64
	ledge1 float64
	clock  float64
	flakes []sceneFlake
	bursts []sceneBurst
	pile   *scenePile
}

// NewSceneSim 创建模拟；seed 相同则画面逐帧相同。
func NewSceneSim(scene *Scene, seed uint64) *SceneSim {
	return &SceneSim{scene: scene, rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
}

// Resize 设置区域大小与可以积雪的上沿范围（格）。首次调用时把粒子铺满全高，之后按比例搬动，不重新开始。
func (s *SceneSim) Resize(w, h, ledgeFrom, ledgeTo float64) {
	if w < 1 || h < 1 || (w == s.w && h == s.h && ledgeFrom == s.ledge0 && ledgeTo == s.ledge1) {
		return
	}
	first := s.w == 0
	kx, ky := 1.0, 1.0
	if !first {
		kx, ky = w/s.w, h/s.h
	}
	s.w, s.h, s.ledge0, s.ledge1 = w, h, ledgeFrom, ledgeTo
	if first {
		s.populate()
	} else {
		for i := range s.flakes {
			s.flakes[i].x *= kx
			s.flakes[i].y *= ky
		}
	}
	s.resetPile()
}

// Empty 报告模拟是否还没定过大小。
func (s *SceneSim) Empty() bool { return s.w == 0 }

// Height 返回区域高度（格）。
func (s *SceneSim) Height() float64 { return s.h }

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
				f.y = (float64(order[i]) + s.rng.Float64()) / float64(l.Count) * s.h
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
	f.x = f.lane * s.w
	size := float64(s.scene.Sprites[f.sprite].H)
	if l.Motion == SceneRise {
		f.y = s.h + size
	} else {
		f.y = -size
	}
}

func (s *SceneSim) resetPile() {
	s.pile = nil
	for li := range s.scene.Layers {
		l := &s.scene.Layers[li]
		if l.Motion != SceneFall || l.SettleInk < 0 || s.ledge1-s.ledge0 < 8 {
			continue
		}
		p := &scenePile{ink: l.SettleInk, height: make([]uint8, int(s.ledge1-s.ledge0))}
		// 一小堆一小堆地散开：每堆中间高、两头斜着落到边框上，堆与堆之间露出边框。
		for x := s.between(4, 26); x < float64(len(p.height)); {
			width, top := s.between(16, 54), s.between(1.2, scenePileMax+0.4)
			for i := range int(width) {
				at := int(x) + i
				if at >= len(p.height) {
					break
				}
				t := (float64(i)+0.5)/width*2 - 1
				p.height[at] = uint8(math.Min(scenePileMax, math.Round(top*math.Sqrt(1-t*t))))
			}
			x += width + s.between(6, 40)
		}
		s.pile = p
		return
	}
}

// Step 推进 dt 秒。
func (s *SceneSim) Step(dt float64) {
	if s.w == 0 {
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
	l := &s.scene.Layers[f.layer]
	size := float64(s.scene.Sprites[f.sprite].H)
	if l.Motion == SceneRise {
		if f.y -= f.speed * d; f.y < -size {
			s.launchFlake(f)
		}
		return
	}
	if f.y += f.speed * d; f.y < s.h-size/2 {
		return
	}
	s.settle(s.flakeX(f), l)
	s.launchFlake(f)
}

// flakeX 返回小图中心的横向位置。
func (s *SceneSim) flakeX(f *sceneFlake) float64 {
	return f.x + s.scene.Layers[f.layer].Sway*math.Sin(f.phase+s.clock*f.freq)
}

// settle 让落到上沿的一片雪抬高脚下最低的一格；总量到顶后随机化掉一格，厚度始终很薄。
func (s *SceneSim) settle(x float64, l *SceneLayer) {
	p := s.pile
	if p == nil || l.SettleInk < 0 {
		return
	}
	at := int(x - s.ledge0)
	if at < 2 || at >= len(p.height)-2 {
		return
	}
	best := at
	for _, i := range [4]int{at - 1, at + 1, at - 2, at + 2} {
		if p.height[i] < p.height[best] {
			best = i
		}
	}
	if p.height[best] < scenePileMax {
		p.height[best]++
	}
	total := 0
	for _, v := range p.height {
		total += int(v)
	}
	for total > len(p.height)*3/2 {
		if i := s.rng.IntN(len(p.height)); p.height[i] > 0 {
			p.height[i]--
			total--
		}
	}
}

func (s *SceneSim) stepBurst(b *sceneBurst, d float64) {
	l := &s.scene.Layers[b.layer]
	if b.wait > 0 {
		if b.wait -= d; b.wait > 0 {
			return
		}
		s.launchBurst(b)
	}
	b.age += d
	if !b.exploded {
		t := math.Min(1, b.age/sceneRocketSec)
		b.y = s.h + (b.peak*s.h-s.h)*easeOutCubic(t)
		if t >= 1 {
			s.explode(b)
		}
		return
	}
	alive := false
	for i := range b.sparks {
		k := &b.sparks[i]
		drag := math.Exp(-sceneSparkDrag * d)
		k.vx *= drag
		k.vy = k.vy*drag + sceneSparkFall*d
		if k.tailAge += d; k.tailAge >= sceneTailSec {
			k.tailAge = 0
			copy(k.tail[1:], k.tail[:sceneSparkTail-1])
			k.tail[0] = [2]float64{k.x, k.y}
		}
		k.x += k.vx * d
		k.y += k.vy * d
		k.life += d
		alive = alive || k.life < k.lifespan
	}
	if !alive {
		b.sparks = b.sparks[:0]
		b.wait = s.between(l.MinGap.Seconds(), l.MaxGap.Seconds()) * float64(max(1, l.Count))
	}
}

func (s *SceneSim) launchBurst(b *sceneBurst) {
	b.age, b.exploded = 0, false
	// 左右轮流放，避开正中的标志与标题。
	side := 0.0
	if s.rng.IntN(2) == 1 {
		side = 1
	}
	b.x = s.w * (side*0.72 + s.between(0.06, 0.23))
	b.y, b.peak = s.h, s.between(0.2, 0.46)
}

// explode 绽开内外两圈火花；一朵只用两种小图，外圈一种、内圈一种，颜色才干净。
func (s *SceneSim) explode(b *sceneBurst) {
	l := &s.scene.Layers[b.layer]
	b.exploded, b.age = true, 0
	outer, inner := s.pick(l), s.pick(l)
	spin := s.between(0, math.Pi)
	small := s.scene.BurstSparks / 3
	for i := range s.scene.BurstSparks {
		sprite, reach, at, count := outer, 1.0, i-small, s.scene.BurstSparks-small
		if i < small {
			sprite, reach, at, count = inner, 0.5, i, small
		}
		ang := spin/reach + 2*math.Pi*float64(at)/float64(count) + s.between(-0.06, 0.06)
		v := reach * s.between(84, 94)
		k := sceneSpark{
			sprite: sprite, x: b.x, y: b.y,
			vx: math.Cos(ang) * v, vy: math.Sin(ang)*v - 5,
			lifespan: sceneSparkSec * s.between(0.75, 1),
		}
		for n := range k.tail {
			k.tail[n] = [2]float64{b.x, b.y}
		}
		b.sparks = append(b.sparks, k)
	}
}

// NextWake 返回多久之后才需要下一帧；0 表示正在动，要逐帧推进。
func (s *SceneSim) NextWake() time.Duration {
	if len(s.flakes) > 0 {
		return 0
	}
	for li := range s.scene.Layers {
		if l := &s.scene.Layers[li]; l.Motion == SceneStill && l.Sway > 0 {
			return 0
		}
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

// Paint 按从后往前的图层顺序画出当前画面。
func (s *SceneSim) Paint(fill SceneFill) {
	if s.w == 0 {
		return
	}
	for li := range s.scene.Layers {
		switch l := &s.scene.Layers[li]; l.Motion {
		case SceneFall, SceneRise:
			for i := range s.flakes {
				if f := &s.flakes[i]; f.layer == li {
					s.paintFlake(f, fill)
				}
			}
		case SceneBurst:
			for i := range s.bursts {
				if b := &s.bursts[i]; b.layer == li && b.wait <= 0 {
					s.paintBurst(b, fill)
				}
			}
		case SceneStill:
			s.paintStill(l, fill)
		}
	}
	s.paintPile(fill)
}

// edgeAlpha 让画面在左右两侧和顶部渐隐，看不出区域的边界。
func (s *SceneSim) edgeAlpha(x, y float64) float64 {
	return smooth01(math.Min(x, s.w-x)/sceneSideFade) * smooth01(y/sceneTopFade)
}

func (s *SceneSim) paintFlake(f *sceneFlake, fill SceneFill) {
	sp := &s.scene.Sprites[f.sprite]
	x := s.flakeX(f)
	if a := s.edgeAlpha(x, f.y); a > 0.01 {
		s.paintSprite(sp, x-float64(sp.W)/2, f.y-float64(sp.H)/2, a, fill)
	}
}

func (s *SceneSim) paintSprite(sp *SceneSprite, x, y, alpha float64, fill SceneFill) {
	for _, r := range sp.Runs {
		fill(x+float64(r.X), y+float64(r.Y), float64(r.W), 1, r.Ink, alpha)
	}
}

func (s *SceneSim) paintBurst(b *sceneBurst, fill SceneFill) {
	if !b.exploded {
		ink := s.scene.Sprites[s.scene.Layers[b.layer].Sprites[0]].Runs[0].Ink
		fadeIn := smooth01(b.age / 0.15)
		for i := range sceneTrail {
			fill(b.x, b.y+float64(i)*1.5, 1, 1, ink, fadeIn*(1-float64(i)/sceneTrail))
		}
		return
	}
	for i := range b.sparks {
		k := &b.sparks[i]
		t := k.life / k.lifespan
		if t >= 1 {
			continue
		}
		// 飞到区域边上的火花提前淡掉，看不出被切了一刀。
		alpha := (1 - smooth01((t-0.4)/0.6)) * smooth01(math.Min(math.Min(k.x, s.w-k.x), k.y)/sceneSparkFade)
		sp := &s.scene.Sprites[k.sprite]
		for n, at := range k.tail {
			if far := math.Hypot(at[0]-b.x, at[1]-b.y); far > 3 {
				fill(at[0]-0.5, at[1]-0.5, 1, 1, sp.Runs[0].Ink, alpha*0.55*(1-float64(n)/sceneSparkTail))
			}
		}
		s.paintSprite(sp, k.x-float64(sp.W)/2, k.y-float64(sp.H)/2, alpha, fill)
	}
}

// paintStill 画挂着的小图：以顶边为轴轻轻摆动，越往下摆得越多。
func (s *SceneSim) paintStill(l *SceneLayer, fill SceneFill) {
	for i, a := range l.Anchors {
		sp := &s.scene.Sprites[l.Sprites[i%len(l.Sprites)]]
		x := s.w/2 + a.X*s.w/2 - float64(sp.W)/2
		y := a.Y * s.h
		swing := l.Sway * math.Sin(s.clock*1.25+float64(i)*1.9)
		for _, r := range sp.Runs {
			lean := swing * math.Pow(float64(r.Y)/float64(max(1, sp.H-1)), 1.3)
			fill(x+float64(r.X)+lean, y+float64(r.Y), float64(r.W), 1, r.Ink, 1)
		}
	}
}

func (s *SceneSim) paintPile(fill SceneFill) {
	p := s.pile
	if p == nil {
		return
	}
	for row := range scenePileMax {
		for i := 0; i < len(p.height); {
			if int(p.height[i]) <= row {
				i++
				continue
			}
			from := i
			for i < len(p.height) && int(p.height[i]) > row {
				i++
			}
			fill(s.ledge0+float64(from), s.h-float64(row+1), float64(i-from), 1, p.ink, 1)
		}
	}
}
