// weather_days.go 渲染逐日预报：小天气图标、按整周高低定位的气温条，以及在各天之间滑动的选中底色。
package figure

import (
	"math"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

const (
	dayGlyphSize = float32(26)
	dayGap       = theme.Space4
	dayMaxWidth  = float32(168) // 只有两三天时不把一格拉得很宽
	heatTrack    = float32(38)  // 气温条能上下移动的高度
	heatWidth    = float32(5)
	heatShortest = float32(7)
	heatText     = float32(20) // 气温条上下两行数字各占的高度
	heatGap      = float32(3)
)

// daySlide 是换一天时底色与气温条移动的快慢。
var daySlide = ui.Animation{Duration: 300 * time.Millisecond, Ease: ui.EaseOut}

// daily 画逐日预报；选中的底色在各天之间滑动。
func (v *weatherView) daily() {
	count := ui.NewMemo(func() int { return min(maxDays, len(v.spec.Weather().Days)) })
	reduced := theme.ReducedOf(v.pal)
	chosen := theme.AnimateToOrJump(func() float32 { return float32(v.at.Get().day) }, daySlide, reduced)
	row := ui.Row().Key(v.spec.Key+"-days").Style(s.Width(s.Fill), s.Gap(dayGap))
	size := row.Size()
	cell := func() float32 { return min(dayMaxWidth, (size.Get().Width+dayGap)/float32(max(1, count.Get()))-dayGap) }
	row.Children(func() {
		ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Width(func() float32 { return max(0, cell()) }), s.Radius(theme.CornerRadius),
			ui.LivePose(func() s.Transform { return s.Transform{X: chosen.Get() * (cell() + dayGap)} }),
			theme.StyleOf(v.pal, func(cur theme.Palette) s.Attr {
				return s.Background(cur.Ink.Alpha(theme.Lerp(0.055, 0.09, cur.DarkMix)))
			}))
		for i := range maxDays {
			ui.Show(func() bool { return i < count.Get() }, func() { v.dayCell(i) })
		}
	})
}

// weekSpan 返回各天气温的最低与最高，逐日气温条都按它定位，高低才能互相比较。
func weekSpan(days []Day) (lo, hi float64, ok bool) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, d := range days[:min(maxDays, len(days))] {
		for _, t := range []Reading{d.High, d.Low} {
			if t.Set {
				lo, hi = min(lo, t.Value), max(hi, t.Value)
			}
		}
	}
	return lo, hi, lo <= hi
}

// band 画一天的气温条：上端是最高、下端是最低，数字紧跟着两端。
func (v *weatherView) band(day func() Day) {
	reduced := theme.ReducedOf(v.pal)
	at := func(pick func(Day) (Reading, Reading)) *ui.Animated {
		return theme.AnimateToOrJump(func() float32 {
			lo, hi, ok := weekSpan(v.spec.Weather().Days)
			t, other := pick(day())
			if !t.Set {
				t = other
			}
			if !ok || !t.Set || hi <= lo {
				return 0.5
			}
			return float32((hi - t.Value) / (hi - lo))
		}, daySlide, reduced)
	}
	high := at(func(d Day) (Reading, Reading) { return d.High, d.Low })
	low := at(func(d Day) (Reading, Reading) { return d.Low, d.High })
	run := heatTrack - heatShortest
	box := ui.Box().Style(s.Width(s.Fill), s.Height(heatTrack+2*(heatText+heatGap)))
	theme.RepaintOn(box, v.pal)
	ui.Watch(func() [2]float32 { return [2]float32{high.Get(), low.Get()} }, func(now, was [2]float32) {
		if now != was {
			box.Repaint()
		}
	})
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		if d := ui.Untrack(day); !d.High.Set && !d.Low.Set {
			return
		}
		from, to := high.Peek(), low.Peek()
		bar := ui.Rect{X: r.X + (r.W-heatWidth)/2, Y: r.Y + heatText + heatGap + from*run, W: heatWidth, H: heatShortest + (to-from)*run}
		p.FillGradient(bar, ui.LinearGradient{Stops: v.heat(from, to, 1), Angle: 180}, heatWidth/2)
	})
	box.Children(func() {
		number := func(read func() string, y func() float32, attrs ...s.Attr) {
			ui.Text(read).Style(append(attrs, s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(y), s.TextAlign(s.Center), s.LineHeight(heatText/theme.FontControl),
				s.FontSize(theme.FontControl), s.FontFeatures("tnum"))...)
		}
		number(
			func() string { return day().High.Degrees() },
			func() float32 { return high.Get() * run },
			s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
		)
		number(
			func() string { return day().Low.Degrees() },
			func() float32 { return heatText + 2*heatGap + heatShortest + low.Get()*run },
			s.TextColor(s.Palette.TextMuted),
		)
	})
}

func (v *weatherView) dayCell(i int) {
	day := func() Day { return v.day(v.spec.Weather(), stop{day: i}) }
	chosen := func() bool { return v.at.Get().day == i }
	label := func(cur theme.Palette) s.Color {
		if chosen() {
			return cur.Ink
		}
		return cur.InkMuted
	}
	content := func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Text(func() string { return day().Label }).Style(
				s.FontSize(theme.FontCaption), s.SingleLine(true), theme.HoverOf(v.pal), s.TextColor(theme.ColorOf(v.pal, label)),
			)
			v.dayGlyph(day)
			v.band(day)
		})
	}
	v.spec.Press(PressArea{
		Key:      v.spec.Key + "-day-" + strconv.Itoa(i),
		Label:    func() string { return day().Label },
		Radius:   theme.CornerRadius,
		Disabled: func() bool { return !v.interactive() },
		OnClick: func() {
			if i == 0 && ui.Untrack(v.spec.Weather).Now.Temp.Set {
				v.moveTo(stop{now: true, hour: -1}, true)
				return
			}
			v.moveTo(stop{day: i, hour: -1}, true)
		},
		Style: []s.Attr{
			s.Grow(1), s.Basis(0), s.MinWidth(0), s.MaxWidth(dayMaxWidth), s.Padding(theme.Space10, theme.Space2, theme.Space8, theme.Space2),
			theme.HoverOf(v.pal),
			theme.StyleOf(v.pal, func(cur theme.Palette) s.Attr {
				rest := cur.Ink.Alpha(0)
				if chosen() { // 底色由下面滑动的那块画
					return s.Of(s.Background(rest), s.Hover(s.Background(rest)))
				}
				return s.Of(s.Background(rest), s.Hover(s.Background(cur.Ink.Alpha(theme.Lerp(0.03, 0.05, cur.DarkMix)))))
			}),
		},
		Children: content,
	})
}

func (v *weatherView) dayGlyph(day func() Day) {
	icon := ui.Box().Style(s.Width(dayGlyphSize), s.Height(dayGlyphSize))
	theme.RepaintOn(icon, v.pal)
	kind := ui.NewMemo(func() Sky { return day().Sky })
	first := true
	ui.Watch(kind.Get, func(Sky, Sky) {
		if first {
			first = false
			return
		}
		icon.Repaint()
	})
	icon.Draw(func(p *ui.Painter, r ui.Rect) {
		paintGlyph(p, v.pal.Peek(), glyphSpec{sky: kind.Peek(), cx: r.X + r.W/2, cy: r.Y + r.H/2, size: r.W, show: 1})
	})
}

// glyphSpec 描述一枚以 (cx, cy) 为中心、边长 size 的图标；show 为显示程度。
type glyphSpec struct {
	sky                Sky
	night              bool
	cx, cy, size, show float32
}

func paintGlyph(p *ui.Painter, pal theme.Palette, spec glyphSpec) {
	if spec.show <= 0 {
		return
	}
	g := &glyph{p: p, pal: pal, u: spec.size / 24, cx: spec.cx, cy: spec.cy, show: spec.show}
	night := spec.night
	switch spec.sky {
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
	show   float32
}

func (g *glyph) tone(light, dark s.Color) s.Color {
	return light.Mix(dark, g.pal.DarkMix).Alpha(g.show)
}

func (g *glyph) orb(night bool, x, y, scale float32) {
	px, py, r := g.cx+x*g.u, g.cy+y*g.u, 5.2*g.u*scale
	if night {
		g.p.FillPath(moonPath(px, py, r*1.35), g.tone(s.RGB(224, 176, 62), s.RGB(246, 220, 150)))
		return
	}
	col := s.RGB(255, 171, 38).Alpha(g.show)
	g.p.Fill(ui.Rect{X: px - r, Y: py - r, W: 2 * r, H: 2 * r}, col, r)
	for i := range 8 {
		g.p.Transform(ui.Rotation(float32(i)*45).Around(px, py), func() {
			w, h := 1.5*g.u, 2.4*g.u*scale
			g.p.Fill(ui.Rect{X: px - w/2, Y: py - r - 2*g.u*scale - h, W: w, H: h}, col, w/2)
		})
	}
}

func (g *glyph) cloud(x, y, scale float32) {
	path := cloudPath(g.u * scale * 0.19) // 与大画面同一个云形
	g.p.Transform(ui.Translation(g.cx+x*g.u, g.cy+(y+0.6)*g.u), func() {
		g.p.FillPathGradient(path, ui.LinearGradient{
			From: g.tone(s.RGB(204, 221, 245), s.RGB(233, 241, 253)), To: g.tone(s.RGB(128, 161, 211), s.RGB(139, 163, 206)), Angle: 180,
		})
	})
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
	g.p.FillPath(path, s.RGB(255, 186, 38).Alpha(g.show))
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
