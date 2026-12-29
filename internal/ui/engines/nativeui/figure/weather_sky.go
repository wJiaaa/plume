// weather_sky.go 绘制会动的天空：日月、云、雨、雪、雾、风与闪电各有强弱，切换天气时平滑过渡。
// 画面没有自己的底色，直接画在正文背景上；滚出可见区域后不再重绘。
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
	skyEase      = 4.5 // 天气之间过渡的快慢，约半秒到位
	restingClock = 1.4 // 减少动态效果时停住的时刻
	rainSlant    = float32(11)
	boltPeriod   = 4.6
	maxRain      = 64
	maxSnow      = 40
)

// skyMix 是画面里各种元素的强弱，0 为没有，1 为最强。
type skyMix struct {
	sun, cloud, dark, rain, snow, fog, wind, bolt, night float64
}

var skyMixes = map[Sky]skyMix{
	SkyClear:    {sun: 1},
	SkyPartly:   {sun: 1, cloud: 0.55},
	SkyCloudy:   {cloud: 1, dark: 0.22},
	SkyDrizzle:  {cloud: 0.9, dark: 0.3, rain: 0.35},
	SkyRain:     {cloud: 1, dark: 0.5, rain: 0.65},
	SkyDownpour: {cloud: 1, dark: 0.8, rain: 1},
	SkyThunder:  {cloud: 1, dark: 1, rain: 0.8, bolt: 1},
	SkySnow:     {cloud: 0.95, dark: 0.12, snow: 1},
	SkyFog:      {cloud: 0.4, dark: 0.1, fog: 1},
	SkyWind:     {sun: 0.8, cloud: 0.4, wind: 1},
}

func (m Moment) mix() skyMix {
	mix := skyMixes[m.Sky]
	if m.night() {
		mix.night = 1
	}
	return mix
}

func (a *skyMix) approach(b skyMix, k float64) (settled bool) {
	settled = true
	for _, it := range []struct {
		cur *float64
		to  float64
	}{
		{&a.sun, b.sun}, {&a.cloud, b.cloud}, {&a.dark, b.dark}, {&a.rain, b.rain}, {&a.snow, b.snow},
		{&a.fog, b.fog}, {&a.wind, b.wind}, {&a.bolt, b.bolt}, {&a.night, b.night},
	} {
		if math.Abs(it.to-*it.cur) < 0.004 {
			*it.cur = it.to
			continue
		}
		*it.cur += (it.to - *it.cur) * k
		settled = false
	}
	return settled
}

// sky 保存画面当前的强弱与时钟，仅在绘制时推进。
type sky struct {
	mix   skyMix
	ready bool
	last  time.Time
	clock float64
}

// step 推进到这一帧；减少动态效果时直接到位并停在固定时刻。
func (k *sky) step(p *ui.Painter, target skyMix, reduced bool) {
	if reduced {
		k.mix, k.ready, k.clock = target, true, restingClock
		return
	}
	now := p.Now()
	dt := 0.0
	if !k.last.IsZero() {
		dt = min(0.1, max(0, now.Sub(k.last).Seconds()))
	}
	k.last = now
	k.clock += dt
	if !k.ready {
		k.mix, k.ready, k.clock = target, true, restingClock
	} else {
		k.mix.approach(target, 1-math.Exp(-dt*skyEase))
	}
	p.AnimationFrameRate(skyFPS)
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
	unit := min(r.W/300, r.H/150)
	c := &skyPaint{p: p, pal: pal, mix: k.mix, t: k.clock, cx: r.X + r.W*0.56, cy: r.Y + r.H*0.42, unit: unit}
	p.Clip(r, 0, func() {
		c.stars()
		c.moon()
		c.sun()
		c.cloud(-78, -20, 0.62, 0.55, 0.9)
		c.bolt()
		c.rain()
		c.snow()
		c.cloud(6, 0, 1.12, 0.3, 0)
		c.cloud(88, 16, 0.7, 0.8, 1.7)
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

func (c *skyPaint) sun() {
	amount := float32(c.mix.sun * max(0, 1-2*c.mix.night)) // 日夜交替时太阳先落尽，月亮再出来
	if amount <= 0.01 {
		return
	}
	x, y := c.at(54, -2+(1-amount)*40)
	r := 25 * c.unit * (0.6 + 0.4*amount)
	warm := s.RGB(255, 176, 46)
	c.glow(x, y, r*(2.34+0.08*c.wave(5, 0)), warm.Alpha(theme.Lerp(0.42, 0.34, c.pal.DarkMix)*amount))
	const rays = 12
	for i := range rays {
		angle := float32(i)*360/rays + float32(math.Mod(c.t*7, 360))
		length := (6.5 + 1.5*c.wave(3.4, float64(i%2)*math.Pi)) * c.unit
		c.p.Transform(ui.Rotation(angle).Around(x, y), func() {
			w := 2.6 * c.unit
			c.p.Fill(ui.Rect{X: x - w/2, Y: y - r - 7*c.unit - length, W: w, H: length}, warm.Alpha(0.75*amount), w/2)
		})
	}
	c.p.FillGradient(ui.Rect{X: x - r, Y: y - r, W: 2 * r, H: 2 * r}, ui.LinearGradient{
		From: s.RGB(255, 208, 84), To: s.RGB(255, 152, 36), Angle: 160,
	}, r)
}

func (c *skyPaint) moon() {
	amount := float32(c.mix.sun * max(0, 2*c.mix.night-1))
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
	amount := float32(c.mix.night * (1 - 0.85*c.mix.cloud*(1-c.mix.sun)))
	if amount <= 0.01 {
		return
	}
	col := c.tone(s.RGB(214, 178, 92), s.RGB(255, 240, 205))
	for i := range 9 {
		x, y := c.at(scatter(i, 1)*300-160, scatter(i, 2)*92-62)
		twinkle := 0.55 + 0.45*c.wave(2.4+float64(scatter(i, 3))*2, float64(i))
		c.disc(x, y, (0.9+scatter(i, 4))*c.unit, col.Alpha(amount*twinkle))
	}
}

// cloud 画一朵云；depth 让各朵云的漂移快慢不同，phase 错开起点。
func (c *skyPaint) cloud(x, y, scale float32, depth, phase float64) {
	amount := float32(c.mix.cloud)
	// 云量少时只留主云，多了再依次出现两侧的云。
	if x != 6 {
		amount = max(0, (amount-0.45)/0.55)
	}
	if amount <= 0.01 {
		return
	}
	size := scale * c.unit * (0.55 + 0.45*amount)
	drift := c.wave(9+6*depth, phase) * 7
	if x == 6 && c.mix.sun > 0.2 {
		x -= float32(c.mix.sun) * 20
		y += float32(c.mix.sun) * 14
	}
	px, py := c.at(x+drift, y)
	path := &ui.Path{}
	for _, part := range [][3]float32{{-34, 8, 17}, {-14, -8, 23}, {14, -13, 27}, {38, 5, 19}, {4, 8, 20}} {
		path.Circle(px+part[0]*size, py+part[1]*size, part[2]*size)
	}
	left, right, top, bottom := px-34*size, px+38*size, py+4*size, py+25*size
	path.MoveTo(left, top).LineTo(right, top).LineTo(right, bottom-1*size).LineTo(left, bottom).Close()
	path.FillRule(ui.NonZero)
	dark := float32(c.mix.dark)
	upper := c.tone(s.RGB(232, 239, 248), s.RGB(148, 161, 182)).Mix(c.tone(s.RGB(158, 172, 194), s.RGB(98, 111, 133)), dark)
	lower := c.tone(s.RGB(190, 206, 228), s.RGB(92, 105, 128)).Mix(c.tone(s.RGB(112, 128, 154), s.RGB(58, 68, 86)), dark)
	if x < 0 && scale < 1 { // 后面的云稍淡，分出远近
		upper, lower = upper.Mix(c.pal.Shell, 0.3), lower.Mix(c.pal.Shell, 0.3)
	}
	c.p.FillPathGradient(path, ui.LinearGradient{From: upper, To: lower, Angle: 180})
}

func (c *skyPaint) rain() {
	if c.mix.rain <= 0.01 {
		return
	}
	col := c.tone(s.RGB(58, 132, 232), s.RGB(122, 180, 255))
	x0, y0 := c.at(0, 0)
	c.p.Transform(ui.Rotation(rainSlant).Around(x0, y0), func() {
		for i := range int(maxRain * c.mix.rain) {
			fall := math.Mod(c.t*(1.15+0.5*float64(scatter(i, 5)))*(0.8+0.4*c.mix.rain)+float64(scatter(i, 6)), 1)
			x, y := c.at(scatter(i, 7)*214-92, 12+float32(fall)*88)
			long := (7 + 7*scatter(i, 8)) * c.unit * float32(0.75+0.35*c.mix.rain)
			fade := float32(min(1, fall*5) * min(1, (1-fall)*3))
			w := 1.5 * c.unit
			c.p.Fill(ui.Rect{X: x, Y: y, W: w, H: long}, col.Alpha(0.72*fade), w/2)
		}
	})
}

func (c *skyPaint) snow() {
	if c.mix.snow <= 0.01 {
		return
	}
	col := c.tone(s.RGB(150, 178, 216), s.RGB(232, 240, 252))
	for i := range int(maxSnow * c.mix.snow) {
		fall := math.Mod(c.t*(0.16+0.12*float64(scatter(i, 5)))+float64(scatter(i, 6)), 1)
		sway := c.wave(3+2*float64(scatter(i, 9)), float64(i)) * 5
		x, y := c.at(scatter(i, 7)*226-104+sway, 14+float32(fall)*92)
		fade := float32(min(1, fall*6) * min(1, (1-fall)*4))
		c.disc(x, y, (1.3+1.5*scatter(i, 8))*c.unit, col.Alpha(0.95*fade))
	}
}

func (c *skyPaint) fog() {
	if c.mix.fog <= 0.01 {
		return
	}
	col := c.tone(s.RGB(158, 172, 192), s.RGB(150, 162, 182))
	for i, y := range []float32{2, 20, 38, 56} {
		width := []float32{190, 236, 206, 160}[i]
		x, py := c.at(c.wave(8+float64(i)*1.7, float64(i)*1.3)*16-width/2+4, y)
		h := 8 * c.unit
		mid := col.Alpha(float32(c.mix.fog) * 0.62)
		c.p.FillGradient(ui.Rect{X: x, Y: py, W: width * c.unit, H: h}, ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
			{Color: col.Alpha(0), At: 0}, {Color: mid, At: 0.3}, {Color: mid, At: 0.7}, {Color: col.Alpha(0), At: 1},
		}}, h/2)
	}
}

func (c *skyPaint) wind() {
	if c.mix.wind <= 0.01 {
		return
	}
	col := c.tone(s.RGB(120, 146, 178), s.RGB(176, 194, 218))
	for i, y := range []float32{30, 46, 62} {
		length := []float32{150, 190, 120}[i]
		x, py := c.at(-96+float32(i)*18, y)
		path := &ui.Path{}
		path.MoveTo(x, py)
		path.CubeTo(x+length*0.3*c.unit, py-9*c.unit, x+length*0.6*c.unit, py+9*c.unit, x+length*c.unit, py)
		if i < 2 { // 末端卷起来
			path.CubeTo(x+(length+16)*c.unit, py-5*c.unit, x+(length+10)*c.unit, py-19*c.unit, x+(length-3)*c.unit, py-13*c.unit)
		}
		head := float32(math.Mod(c.t*0.34+float64(i)*0.27, 1.5))
		from, to := max(0, head-0.5), min(1, head)
		if to <= from {
			continue
		}
		path.Trim(from, to).Cap(ui.RoundCap).Join(ui.RoundJoin)
		c.p.StrokePath(path, 2.4*c.unit, col.Alpha(float32(c.mix.wind)*0.85))
	}
}

func (c *skyPaint) bolt() {
	if c.mix.bolt <= 0.01 {
		return
	}
	at := math.Mod(c.t, boltPeriod)
	// 连闪两下后慢慢暗下去；其余时间保留淡淡的轮廓，静止画面也认得出是雷雨。
	flash := 0.0
	for _, start := range []float64{1.3, 1.56} {
		if d := at - start; d >= 0 {
			flash = max(flash, math.Exp(-d*5))
		}
	}
	x, y := c.at(20, 14)
	u := c.unit
	yellow := s.RGB(255, 200, 48)
	if flash > 0.05 {
		c.glow(x, y+18*u, 74*u, yellow.Alpha(float32(0.4*flash*c.mix.bolt)))
	}
	path := &ui.Path{}
	path.MoveTo(x+4*u, y).LineTo(x-13*u, y+29*u).LineTo(x-2*u, y+29*u).LineTo(x-9*u, y+56*u).LineTo(x+15*u, y+21*u).LineTo(x+3*u, y+21*u).LineTo(x+11*u, y).Close()
	path.Join(ui.RoundJoin)
	c.p.FillPath(path, yellow.Alpha(float32((0.3+0.7*flash)*c.mix.bolt)))
}

// scatter 返回 [0,1) 内固定不变的散布值，让每滴雨、每片雪各有自己的位置和快慢。
func scatter(i, salt int) float32 {
	v := math.Sin(float64(i)*127.1+float64(salt)*311.7) * 43758.5453
	return float32(v - math.Floor(v))
}
