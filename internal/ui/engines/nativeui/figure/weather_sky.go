// weather_sky.go 管理会动的天空：日月、云、雨、雪、雾、风与闪电各有强弱，切换天气时平滑过渡。
// 有显卡加速时交给 weather_shader.go 画；没有时用本文件的矢量画法。
// 画面没有自己的底色，直接画在正文背景上；滚出可见区域后不再重绘，没人理一阵后慢慢停住。
package figure

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

const (
	skyFPS       = float32(30)
	skyPace      = 7.5 // 天气之间过渡的快慢，约 0.8 秒到位
	restingClock = 1.4 // 减少动态效果时停住的时刻
	rainSlant    = float32(11)
	boltPeriod   = 4.6
	boltFaint    = 0.05 // 闪光暗到这个程度就看不出来了，也只在这时候停住
	maxRain      = 64
	maxSnow      = 40
)

// 画面里的各种元素；skyMix 按这些下标记录强弱，0 为没有，1 为最强。
const (
	partSun = iota
	partCloud
	partDark
	partRain
	partSnow
	partFog
	partWind
	partBolt
	partNight
	skyParts
)

type skyMix [skyParts]float64

var skyMixes = map[Sky]skyMix{
	SkyClear:    {partSun: 1},
	SkyPartly:   {partSun: 1, partCloud: 0.55},
	SkyCloudy:   {partCloud: 1, partDark: 0.22},
	SkyDrizzle:  {partCloud: 0.9, partDark: 0.3, partRain: 0.4},
	SkyRain:     {partCloud: 1, partDark: 0.5, partRain: 0.65},
	SkyDownpour: {partCloud: 1, partDark: 0.8, partRain: 1},
	SkyThunder:  {partCloud: 1, partDark: 1, partRain: 0.8, partBolt: 1},
	SkySnow:     {partCloud: 0.95, partDark: 0.12, partSnow: 1},
	SkyFog:      {partCloud: 0.4, partDark: 0.1, partFog: 1},
	SkyWind:     {partSun: 0.8, partCloud: 0.4, partWind: 1},
}

func (m Moment) mix() skyMix {
	mix := skyMixes[m.Sky]
	if m.night() {
		mix[partNight] = 1
	}
	return mix
}

// sky 保存画面当前的强弱、变化速度与时钟，仅在绘制时推进。
type sky struct {
	mix   skyMix
	speed skyMix
	ready bool
	last  time.Time
	clock float64
	shade skyCanvas
	lull  lull
}

// step 推进到这一帧；减少动态效果时直接到位并停在固定时刻。
func (k *sky) step(p *ui.Painter, target skyMix, reduced bool) {
	if reduced {
		k.mix, k.speed, k.ready, k.clock = target, skyMix{}, true, restingClock
		return
	}
	now := p.Now()
	dt := 0.0
	if !k.last.IsZero() {
		dt = min(0.1, max(0, now.Sub(k.last).Seconds()))
	}
	k.last = now
	k.clock += dt * k.lull.advance(now, dt, k.mix[partBolt] <= 0.01 || boltFlash(k.clock) < boltFaint)
	if !k.ready {
		k.mix, k.ready, k.clock = target, true, restingClock
	}
	switch {
	case !k.approach(target, dt):
		p.AnimationFrame() // 换天气的那一下按屏幕刷新率走，平时减半省电
	case !k.lull.resting():
		p.AnimationFrameRate(skyFPS)
	}
}

// approach 让各元素像有阻尼的弹簧一样移向目标：慢慢起步、慢慢停下、不越过；中途改目标时保持已有的速度。
func (k *sky) approach(target skyMix, dt float64) (settled bool) {
	settled = true
	decay := math.Exp(-skyPace * dt)
	for i := range k.mix {
		away, speed := k.mix[i]-target[i], k.speed[i]
		if math.Abs(away) < 0.002 && math.Abs(speed) < 0.02 {
			k.mix[i], k.speed[i] = target[i], 0
			continue
		}
		settled = false
		push := speed + skyPace*away
		k.mix[i] = target[i] + (away+push*dt)*decay
		k.speed[i] = (speed - skyPace*push*dt) * decay
	}
	return settled
}

// skyPaint 是一帧画面的画笔；坐标以画面中心为原点，unit 为缩放。
type skyPaint struct {
	p      *ui.Painter
	pal    theme.Palette
	mix    skyMix
	t      float64
	cx, cy float32
	unit   float32
}

// paintSky 在 r 内绘制整个天空。
func paintSky(p *ui.Painter, pal theme.Palette, r ui.Rect, k *sky) {
	if p.Accelerated() {
		k.shade.paint(p, pal, r, k.mix, k.clock)
		return
	}
	unit := min(r.W/300, r.H/150)
	c := &skyPaint{p: p, pal: pal, mix: k.mix, t: k.clock, cx: r.X + r.W*0.56, cy: r.Y + r.H*0.42, unit: unit}
	p.Clip(r, 0, func() {
		c.haze()
		c.stars()
		c.moon()
		c.sun()
		c.cloud(farCloud)
		c.bolt()
		c.rain()
		c.snow()
		c.cloud(mainCloud)
		c.cloud(nearCloud)
		c.fog()
		c.wind()
	})
}

func (c *skyPaint) at(x, y float32) (float32, float32) { return c.cx + x*c.unit, c.cy + y*c.unit }

func (c *skyPaint) wave(period, phase float64) float32 {
	return float32(math.Sin(c.t*2*math.Pi/period + phase))
}

func (c *skyPaint) tone(light, dark s.Color) s.Color { return light.Mix(dark, c.pal.DarkMix) }

func (c *skyPaint) disc(x, y, r float32, col s.Color) {
	c.p.Fill(ui.Rect{X: x - r, Y: y - r, W: 2 * r, H: 2 * r}, col, r)
}

func (c *skyPaint) glow(x, y, r float32, col s.Color) {
	c.p.FillRadialGradient(ui.Rect{X: x - r, Y: y - r, W: 2 * r, H: 2 * r}, ui.RadialGradient{Radius: r, Stops: []ui.GradientStop{
		{Color: col, At: 0}, {Color: col.Alpha(0.35), At: 0.45}, {Color: col.Alpha(0), At: 1},
	}}, r)
}

// haze 是天空后面一片很淡的光，晴天暖、阴雨冷、夜里偏蓝；边缘淡到没有，不会显出一块底色。
func (c *skyPaint) haze() {
	m := c.mix
	warm, cool := m[partSun]*(1-m[partNight]), max(m[partCloud], m[partFog], m[partNight])
	if warm+cool <= 0.01 {
		return
	}
	tint := s.RGB(255, 190, 96).Mix(s.RGB(112, 146, 204).Mix(s.RGB(96, 104, 190), float32(m[partNight])), float32(cool/(warm+cool)))
	strength := float32(min(1, max(warm, cool))) * theme.Lerp(0.13, 0.16, c.pal.DarkMix)
	x, y := c.at(4+38*float32(warm*(1-m[partCloud])), 6)
	c.p.Transform(ui.Scaling(2, 1).Around(x, y), func() { c.glow(x, y, 70*c.unit, tint.Alpha(strength)) })
}

func (c *skyPaint) sun() {
	amount := float32(c.mix[partSun] * max(0, 1-2*c.mix[partNight])) // 日夜交替时太阳先落尽，月亮再出来
	if amount <= 0.01 {
		return
	}
	x, y := c.at(54, -6+(1-amount)*34)
	r := 26 * c.unit * (0.7 + 0.3*amount)
	warm := s.RGB(255, 172, 44)
	c.glow(x, y, r*(2.6+0.1*c.wave(5.5, 0)), warm.Alpha(theme.Lerp(0.34, 0.3, c.pal.DarkMix)*amount))
	// 两圈光晕一前一后地舒张，比转动的光芒安静。
	for i, ring := range []float32{1.86, 1.42} {
		c.disc(x, y, r*(ring+0.06*c.wave(5.5, 1.1*float64(i+1))), warm.Alpha((0.10+0.07*float32(i))*amount))
	}
	c.p.FillPathGradient((&ui.Path{}).Circle(x, y, r), ui.LinearGradient{
		From: s.RGB(255, 214, 98).Alpha(amount), To: s.RGB(255, 150, 38).Alpha(amount), Angle: 160,
	})
}

func (c *skyPaint) moon() {
	amount := float32(c.mix[partSun] * max(0, 2*c.mix[partNight]-1))
	if amount <= 0.01 {
		return
	}
	x, y := c.at(54, -2+(1-amount)*40)
	r := 23 * c.unit * (0.7 + 0.3*amount)
	pale := c.tone(s.RGB(240, 200, 96), s.RGB(250, 226, 160))
	c.glow(x, y, r*(2.5+0.1*c.wave(6, 0)), pale.Alpha(0.3*amount))
	path := moonPath(x, y, r)
	c.p.FillPathGradient(path, ui.LinearGradient{From: pale.Mix(s.RGB(255, 255, 255), 0.25), To: pale, Angle: 160})
}

// moonPath 用两段弧拼成弯月，缺口处露出背景而不是另一块颜色。
func moonPath(x, y, r float32) *ui.Path {
	const k = float32(0.5523)
	path := &ui.Path{}
	path.MoveTo(x+r*0.28, y-r*0.96)
	path.CubeTo(x-r*0.55, y-r*1.12, x-r, y-r*k, x-r, y)
	path.CubeTo(x-r, y+r*k, x-r*k, y+r, x, y+r)
	path.CubeTo(x+r*0.46, y+r, x+r*0.84, y+r*0.72, x+r*0.97, y+r*0.3)
	path.CubeTo(x+r*0.5, y+r*0.56, x-r*0.12, y+r*0.42, x-r*0.28, y-r*0.06)
	path.CubeTo(x-r*0.4, y-r*0.44, x-r*0.14, y-r*0.82, x+r*0.28, y-r*0.96)
	return path.Close()
}

func (c *skyPaint) stars() {
	amount := float32(c.mix[partNight] * (1 - 0.85*c.mix[partCloud]*(1-c.mix[partSun])))
	if amount <= 0.01 {
		return
	}
	col := c.tone(s.RGB(214, 178, 92), s.RGB(255, 240, 205))
	for i := range 14 {
		sx, sy := scatter(i, 1)*300-160, scatter(i, 2)*92-62
		if math.Hypot(float64(sx-54), float64(sy+6)) < 38 { // 月亮的缺口里不该有星星
			continue
		}
		x, y := c.at(sx, sy)
		twinkle := 0.55 + 0.45*c.wave(2.4+float64(scatter(i, 3))*2, float64(i))
		c.disc(x, y, (0.9+scatter(i, 4))*c.unit, col.Alpha(amount*twinkle))
	}
}

// cloudSpec 是一朵云的位置、大小与漂移；side 为它飘进来的方向，0 是一直在中间的主云。
type cloudSpec struct {
	x, y, scale, side float32
	period, phase     float64
	far               float32 // 越远越淡
}

var (
	farCloud  = cloudSpec{x: -80, y: -22, scale: 0.6, side: -1, period: 14, phase: 0.9, far: 0.34}
	mainCloud = cloudSpec{x: 4, y: 0, scale: 1.1, period: 11}
	nearCloud = cloudSpec{x: 86, y: 18, scale: 0.68, side: 1, period: 13, phase: 1.7}
)

// cloudPuffs 是组成云的圆，坐标以云的中心为原点；下面另有一条两头圆的平底。
var cloudPuffs = [][3]float32{{-21, 1, 19}, {7, -9, 27}, {31, 5, 16}}

func cloudPath(size float32) *ui.Path {
	path := &ui.Path{}
	for _, puff := range cloudPuffs {
		path.Circle(puff[0]*size, puff[1]*size, puff[2]*size)
	}
	const half, base = 13, 15
	path.Circle(-33*size, base*size, half*size).Circle(35*size, base*size, half*size)
	path.MoveTo(-33*size, (base-half)*size).LineTo(35*size, (base-half)*size).LineTo(35*size, (base+half)*size).LineTo(-33*size, (base+half)*size).Close()
	return path.FillRule(ui.NonZero)
}

func (c *skyPaint) cloud(k cloudSpec) {
	amount := float32(c.mix[partCloud])
	if k.side != 0 { // 云量少时只留主云，多了再从两侧飘进来
		amount = max(0, (amount-0.6)/0.4)
	}
	show := min(1, amount/0.35)
	if show <= 0.01 {
		return
	}
	size := k.scale * c.unit * (0.76 + 0.24*amount)
	x, y := k.x+k.side*(1-amount)*44+c.wave(k.period, k.phase)*6, k.y
	if k.side == 0 { // 有太阳时主云往左下让一让
		x -= float32(c.mix[partSun]) * 18
		y += float32(c.mix[partSun]) * 14
	}
	px, py := c.at(x, y)
	dark := float32(c.mix[partDark])
	upper := c.tone(s.RGB(226, 235, 247), s.RGB(156, 169, 192)).Mix(c.tone(s.RGB(158, 172, 196), s.RGB(102, 115, 138)), dark)
	lower := c.tone(s.RGB(176, 196, 224), s.RGB(88, 101, 126)).Mix(c.tone(s.RGB(100, 116, 146), s.RGB(54, 64, 84)), dark)
	upper, lower = upper.Mix(c.pal.Shell, k.far).Alpha(show), lower.Mix(c.pal.Shell, k.far).Alpha(show)
	light := s.RGB(255, 255, 255).Alpha(show * (1 - 0.55*dark) * theme.Lerp(0.6, 0.17, c.pal.DarkMix))
	c.p.Transform(ui.Translation(px, py), func() {
		c.p.FillPathGradient(cloudPath(size), ui.LinearGradient{From: upper, To: lower, Angle: 180})
		// 每一团上方受光，云才有厚度；光很宽很淡，看不出一个个圆球。
		for _, puff := range cloudPuffs {
			r := puff[2] * size
			c.p.FillPathRadialGradient((&ui.Path{}).Circle(puff[0]*size, puff[1]*size, r), ui.RadialGradient{
				Center: ui.Point{X: 0.44, Y: 0.12}, Radius: r * 1.5,
				Stops: []ui.GradientStop{{Color: light, At: 0}, {Color: light.Alpha(0.4), At: 0.45}, {Color: light.Alpha(0), At: 1}},
			})
		}
	})
}

// spread 把第 i 个雨滴或雪花均匀错开地排在 0 到 1 之间，不会一处密一处空。
func spread(i int) float32 {
	const golden = 0.618034
	v := float64(i)*golden + 0.13
	return float32(v - math.Floor(v))
}

// portion 返回第 i 个雨滴或雪花的显示程度：变大变小时一滴一滴地淡入淡出，不会整批出现或消失。
func portion(amount float64, most, i int) float32 {
	return float32(max(0, min(1, (amount*float64(most)-float64(i))/6)))
}

func (c *skyPaint) rain() {
	if c.mix[partRain] <= 0.01 {
		return
	}
	col := c.tone(s.RGB(58, 132, 232), s.RGB(122, 180, 255))
	x0, y0 := c.at(0, 0)
	c.p.Transform(ui.Rotation(rainSlant).Around(x0, y0), func() {
		for i := range maxRain {
			show := portion(c.mix[partRain], maxRain, i)
			if show <= 0 {
				break
			}
			near := scatter(i, 5) // 近处的雨更粗更快更实
			fall := math.Mod(c.t*(1.05+0.45*float64(near))+float64(scatter(i, 6)), 1)
			x, y := c.at(spread(i)*206-88, 14+float32(fall)*84)
			long, w := (9+8*near)*c.unit, (1.1+0.6*near)*c.unit
			tip := col.Alpha((0.5 + 0.4*near) * show * float32(min(1, fall*5)*min(1, (1-fall)*3)))
			c.p.FillGradient(ui.Rect{X: x, Y: y, W: w, H: long}, ui.LinearGradient{From: tip.Alpha(0.1), To: tip, Angle: 180}, w/2)
		}
	})
}

func (c *skyPaint) snow() {
	if c.mix[partSnow] <= 0.01 {
		return
	}
	col := c.tone(s.RGB(150, 178, 216), s.RGB(232, 240, 252))
	for i := range maxSnow {
		show := portion(c.mix[partSnow], maxSnow, i)
		if show <= 0 {
			break
		}
		fall := math.Mod(c.t*(0.15+0.11*float64(scatter(i, 5)))+float64(scatter(i, 6)), 1)
		sway := c.wave(3+2*float64(scatter(i, 9)), float64(i)) * 5
		x, y := c.at(spread(i)*222-102+sway, 16+float32(fall)*88)
		c.disc(x, y, (1.2+1.6*scatter(i, 8))*c.unit, col.Alpha(0.95*show*float32(min(1, fall*6)*min(1, (1-fall)*4))))
	}
}

// fogBanks 是几团横着飘的雾：中心位置、半宽、半高与快慢；四周淡尽，没有边线。
var fogBanks = []struct{ x, y, wide, tall, period float32 }{
	{-34, 4, 92, 15, 13}, {42, 16, 104, 17, 17}, {-14, 34, 122, 18, 15}, {30, 52, 106, 16, 19}, {-40, 62, 88, 13, 14},
}

func (c *skyPaint) fog() {
	if c.mix[partFog] <= 0.01 {
		return
	}
	col := c.tone(s.RGB(166, 180, 202), s.RGB(158, 170, 190)).Alpha(float32(c.mix[partFog]) * theme.Lerp(0.7, 0.56, c.pal.DarkMix))
	for i, bank := range fogBanks {
		x, y := c.at(bank.x+c.wave(float64(bank.period), float64(i)*1.3)*20, bank.y)
		r := bank.tall * c.unit
		c.p.Transform(ui.Scaling(bank.wide/bank.tall, 1).Around(x, y), func() { c.glow(x, y, r, col) })
	}
}

func (c *skyPaint) wind() {
	if c.mix[partWind] <= 0.01 {
		return
	}
	col := c.tone(s.RGB(120, 146, 178), s.RGB(176, 194, 218))
	for i, y := range []float32{50, 62, 74} { // 都在云的下方，不从云上划过
		length := []float32{140, 120, 110}[i]
		x, py := c.at([]float32{-60, -96, -20}[i], y)
		path := &ui.Path{}
		path.MoveTo(x, py)
		path.CubeTo(x+length*0.3*c.unit, py-9*c.unit, x+length*0.6*c.unit, py+9*c.unit, x+length*c.unit, py)
		if curl := []float32{-1, 0, 1}[i] * c.unit; curl != 0 { // 上面一条向上卷，下面一条向下卷，互不交叉
			path.CubeTo(x+(length+16)*c.unit, py+5*curl, x+(length+10)*c.unit, py+19*curl, x+(length-3)*c.unit, py+13*curl)
		}
		head := float32(math.Mod(c.t*0.34+float64(i)*0.27, 1.62))
		from, to := max(0, head-0.62), min(1, head)
		if to <= from {
			continue
		}
		path.Trim(from, to).Cap(ui.RoundCap).Join(ui.RoundJoin)
		// 刚起头和快收尾时只剩一小截，跟着变淡，不留下孤零零的一个点。
		c.p.StrokePath(path, 2.4*c.unit, col.Alpha(float32(c.mix[partWind])*0.85*min(1, (to-from)*5)))
	}
}

// boltFlash 返回此刻闪电有多亮：每隔一阵连闪两下，再慢慢暗下去。
func boltFlash(t float64) float64 {
	at, flash := math.Mod(t, boltPeriod), 0.0
	for _, start := range []float64{1.3, 1.56} {
		if d := at - start; d >= 0 {
			flash = max(flash, math.Exp(-d*5))
		}
	}
	return flash
}

func (c *skyPaint) bolt() {
	if c.mix[partBolt] <= 0.01 {
		return
	}
	flash := boltFlash(c.t) // 不闪时保留淡淡的轮廓，静止画面也认得出是雷雨
	x, y := c.at(20, 14)
	u := c.unit
	yellow := s.RGB(255, 200, 48)
	if flash > boltFaint {
		c.glow(x, y+18*u, 74*u, yellow.Alpha(float32(0.4*flash*c.mix[partBolt])))
	}
	path := &ui.Path{}
	path.MoveTo(x+4*u, y).LineTo(x-13*u, y+29*u).LineTo(x-2*u, y+29*u).LineTo(x-9*u, y+56*u).LineTo(x+15*u, y+21*u).LineTo(x+3*u, y+21*u).LineTo(x+11*u, y).Close()
	path.Join(ui.RoundJoin)
	c.p.FillPath(path, yellow.Alpha(float32((0.3+0.7*flash)*c.mix[partBolt])))
}

// scatter 返回 [0,1) 内固定不变的散布值，让每滴雨、每片雪各有自己的位置和快慢。
func scatter(i, salt int) float32 {
	v := math.Sin(float64(i)*127.1+float64(salt)*311.7) * 43758.5453
	return float32(v - math.Floor(v))
}
