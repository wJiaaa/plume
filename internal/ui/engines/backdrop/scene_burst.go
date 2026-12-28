// scene_burst.go 实现首页背景的绽放：一点光升空，炸开内外两圈拖尾火花，再慢慢落下淡掉。
package backdrop

import "math"

const (
	sceneRocketSec = 0.95
	sceneSparkSec  = 2.1
	sceneSparkDrag = 2.6
	sceneSparkFall = 22
	sceneSparkTail = 10
	sceneTailSec   = 0.045
	sceneTrail     = 9
	sceneSparkFade = 12
	// 炸开的一瞬照亮四周，光圈半径按格算，很快暗下去。
	sceneFlashSec = 0.55
	sceneFlashR   = 46
	// 区域至少这么大时烟花才开足，再小就按比例收一点。
	sceneBurstFullW = 420
	sceneBurstFullH = 170
)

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
	size     float64
	exploded bool
	sparks   []sceneSpark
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
		b.y = s.area.H + (b.peak-s.area.H)*easeOutCubic(t)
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
	// 一左一右轮着放，避开正中的标志与标题，两朵也不会叠在一起。
	at := s.between(0.1, 0.24)
	if s.burstRight = !s.burstRight; s.burstRight {
		at = 1 - at
	}
	b.x = s.band0 + (s.band1-s.band0)*at
	b.size = s.between(0.8, 1.12) * math.Min(1, math.Min((s.band1-s.band0)/sceneBurstFullW, s.area.H/sceneBurstFullH))
	b.y, b.peak = s.area.H, s.sky+(s.area.H-s.sky)*s.between(0.3, 0.5)
}

// explode 绽开内外两圈火花；一朵只用两种小图，外圈一种、内圈一种，颜色才干净。每朵大小略有不同。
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
		v := b.size * reach * s.between(118, 130)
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

func (s *SceneSim) paintBurst(b *sceneBurst, brush SceneBrush) {
	if !b.exploded {
		ink := s.scene.Sprites[s.scene.Layers[b.layer].Sprites[0]].Runs[0].Ink
		fadeIn := smooth01(b.age / 0.15)
		for i := range sceneTrail {
			if y := b.y + float64(i)*1.5; y+1 <= s.area.H {
				brush.Fill(b.x, y, 1, 1, ink, fadeIn*(1-float64(i)/sceneTrail))
			}
		}
		return
	}
	if b.age < sceneFlashSec && len(b.sparks) > 0 {
		ink := s.scene.Sprites[b.sparks[len(b.sparks)-1].sprite].Runs[0].Ink
		brush.Glow(b.x, b.y, sceneFlashR*b.size, ink, 1-smooth01(b.age/sceneFlashSec))
	}
	for i := range b.sparks {
		k := &b.sparks[i]
		t := k.life / k.lifespan
		if t >= 1 {
			continue
		}
		// 飞到区域边上的火花提前淡掉，看不出被切了一刀。
		alpha := (1 - smooth01((t-0.4)/0.6)) * smooth01(math.Min(math.Min(k.x, s.area.W-k.x), k.y)/sceneSparkFade)
		sp := &s.scene.Sprites[k.sprite]
		for n, at := range k.tail {
			if far := math.Hypot(at[0]-b.x, at[1]-b.y); far > 3 {
				brush.Fill(at[0]-0.5, at[1]-0.5, 1, 1, sp.Runs[0].Ink, alpha*0.6*(1-float64(n)/sceneSparkTail))
			}
		}
		brush.Stamp(sp.from, k.x-float64(sp.W)/2, k.y-float64(sp.H)/2, alpha)
	}
}
