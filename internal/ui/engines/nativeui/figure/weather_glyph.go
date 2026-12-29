// weather_glyph.go 绘制逐时与逐日预报里的小天气图标，配色与大画面一致。
package figure

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// paintGlyph 以 (cx, cy) 为中心画一枚边长 size 的图标。
func paintGlyph(p *ui.Painter, pal theme.Palette, sky Sky, night bool, cx, cy, size float32) {
	g := &glyph{p: p, pal: pal, u: size / 24, cx: cx, cy: cy}
	switch sky {
	case SkyClear:
		g.orb(night, 0, 0, 1)
	case SkyPartly:
		g.orb(night, 4.5, -3.5, 0.72)
		g.cloud(-1.5, 2.5, 0.9)
	case SkyCloudy:
		g.cloud(0, 0.5, 1.05)
	case SkyDrizzle:
		g.cloud(0, -2.5, 0.95)
		g.drops(-2.5, 3)
	case SkyRain:
		g.cloud(0, -2.5, 0.95)
		g.drops(-5, 0, 5)
	case SkyDownpour:
		g.cloud(0, -3, 1)
		g.drops(-6, -2, 2, 6)
	case SkyThunder:
		g.cloud(0, -2.5, 0.95)
		g.bolt()
	case SkySnow:
		g.cloud(0, -2.5, 0.95)
		g.flakes(-5, 0, 5)
	case SkyFog:
		g.bars()
	case SkyWind:
		g.gusts()
	}
}

type glyph struct {
	p      *ui.Painter
	pal    theme.Palette
	u      float32
	cx, cy float32
}

func (g *glyph) tone(light, dark s.Color) s.Color { return light.Mix(dark, g.pal.DarkMix) }

func (g *glyph) orb(night bool, x, y, scale float32) {
	px, py, r := g.cx+x*g.u, g.cy+y*g.u, 5.2*g.u*scale
	if night {
		g.p.FillPath(moonPath(px, py, r*1.35), g.tone(s.RGB(224, 176, 62), s.RGB(246, 220, 150)))
		return
	}
	col := s.RGB(255, 171, 38)
	g.p.Fill(ui.Rect{X: px - r, Y: py - r, W: 2 * r, H: 2 * r}, col, r)
	for i := range 8 {
		g.p.Transform(ui.Rotation(float32(i)*45).Around(px, py), func() {
			w, h := 1.5*g.u, 2.4*g.u*scale
			g.p.Fill(ui.Rect{X: px - w/2, Y: py - r - 2*g.u*scale - h, W: w, H: h}, col, w/2)
		})
	}
}

func (g *glyph) cloud(x, y, scale float32) {
	size := g.u * scale
	px, py := g.cx+x*g.u, g.cy+y*g.u
	path := &ui.Path{}
	path.Circle(px-4.6*size, py+1.6*size, 3.6*size)
	path.Circle(px+0.6*size, py-1.6*size, 5*size)
	path.Circle(px+5.4*size, py+1.8*size, 3.4*size)
	path.MoveTo(px-4.6*size, py).LineTo(px+5.4*size, py).LineTo(px+5.4*size, py+5.2*size).LineTo(px-4.6*size, py+5.2*size).Close()
	path.FillRule(ui.NonZero)
	g.p.FillPath(path, g.tone(s.RGB(163, 181, 207), s.RGB(142, 156, 180)))
}

func (g *glyph) water() s.Color { return g.tone(s.RGB(58, 132, 232), s.RGB(122, 180, 255)) }

func (g *glyph) drops(xs ...float32) {
	for i, x := range xs {
		px, py := g.cx+x*g.u, g.cy+(6+float32(i%2)*1.4)*g.u
		g.p.StrokePolyline([][2]float32{{px + 0.7*g.u, py - 1.4*g.u}, {px - 0.7*g.u, py + 2.4*g.u}}, 1.6*g.u, g.water())
	}
}

func (g *glyph) flakes(xs ...float32) {
	r := 1.35 * g.u
	for i, x := range xs {
		px, py := g.cx+x*g.u, g.cy+(6.4+float32(i%2)*2)*g.u
		g.p.Fill(ui.Rect{X: px - r, Y: py - r, W: 2 * r, H: 2 * r}, g.tone(s.RGB(122, 158, 208), s.RGB(226, 236, 250)), r)
	}
}

func (g *glyph) bolt() {
	path := &ui.Path{}
	x, y, u := g.cx, g.cy+2*g.u, g.u
	path.MoveTo(x+1.6*u, y).LineTo(x-3*u, y+5*u).LineTo(x-0.2*u, y+5*u).LineTo(x-1.4*u, y+9.4*u).LineTo(x+3.4*u, y+3.6*u).LineTo(x+0.6*u, y+3.6*u).Close()
	g.p.FillPath(path, s.RGB(255, 186, 38))
}

func (g *glyph) bars() {
	col := g.tone(s.RGB(148, 164, 188), s.RGB(150, 164, 188))
	for i, w := range []float32{12, 17, 13} {
		h := 2 * g.u
		g.p.Fill(ui.Rect{X: g.cx - w*g.u/2 + float32(i-1)*g.u, Y: g.cy + (float32(i-1)*4.6-1)*g.u, W: w * g.u, H: h}, col, h/2)
	}
}

func (g *glyph) gusts() {
	col, u := g.tone(s.RGB(120, 146, 178), s.RGB(170, 188, 214)), g.u
	for i, y := range []float32{-2.6, 2.6} {
		x0, x1, py := g.cx+(-9+float32(i)*3)*u, g.cx+(3+float32(i)*2.5)*u, g.cy+y*u
		path := &ui.Path{}
		path.MoveTo(x0, py).LineTo(x1, py).CubeTo(x1+5*u, py, x1+4.4*u, py-6*u, x1+0.4*u, py-4.4*u)
		path.Cap(ui.RoundCap).Join(ui.RoundJoin)
		g.p.StrokePath(path, 1.8*u, col)
	}
}
