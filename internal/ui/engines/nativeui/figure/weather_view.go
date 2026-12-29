// weather_view.go 渲染天气：左侧气温与说明、右侧会动的天空，下方可拖动的逐时气温曲线与可点选的逐日预报。
package figure

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// WeatherLabels 是天气内容自带的文案；{n} 为占位符。
type WeatherLabels struct {
	Skies   [SkyWind + 1]string // 按 Sky 取值排列的标准说法
	Feels   string              // 含 {n}
	Low     string              // 含 {n}
	Humid   string              // 含 {n}
	Hours   string              // 逐时曲线的读屏名称
	NoHours string
}

// WithDefaults 用中文缺省文案补齐空白项。
func (l WeatherLabels) WithDefaults() WeatherLabels {
	for i, def := range []string{"", "晴", "多云", "阴", "小雨", "雨", "大雨", "雷雨", "雪", "雾", "大风"} {
		if l.Skies[i] == "" {
			l.Skies[i] = def
		}
	}
	return WeatherLabels{
		Skies: l.Skies, Feels: cmp.Or(l.Feels, "体感 {n}"), Low: cmp.Or(l.Low, "最低 {n}"), Humid: cmp.Or(l.Humid, "湿度 {n}"),
		Hours: cmp.Or(l.Hours, "逐时气温"), NoHours: cmp.Or(l.NoHours, "没有这一天的逐时预报"),
	}
}

// WeatherSpec 描述天气的数据来源；Spot 为停留的日期与时刻。
type WeatherSpec struct {
	Key         string
	Weather     func() Weather
	Labels      WeatherLabels
	Interactive func() bool
	Spot        func() string
	SetSpot     func(spot string, done bool) // done 为假表示仍在拖动
	Press       PressFunc
}

const (
	blankLine    = "\u00a0"
	heroHeight   = float32(150)
	heroTemp     = float32(54)
	skyShare     = float32(0.6)
	skyMaxWidth  = float32(400)
	hoursHeight  = float32(126)
	hoursPad     = float32(18)
	hoursTop     = float32(26)
	hoursBottom  = float32(48)
	tickSpacing  = float32(46)
	minHours     = 3
	glyphSize    = float32(20)
	dayGlyphSize = float32(24)
	stackedDay   = float32(66) // 单日列宽不足时，高低温上下排
	maxDays      = 7
)

type weatherView struct {
	spec  WeatherSpec
	pal   ui.Reader[theme.Palette]
	at    *ui.Memo[stop]
	hours ui.Element
	drag  bool
}

// WeatherView 渲染一地的天气。
func WeatherView(spec WeatherSpec) ui.Element {
	v := &weatherView{spec: spec, pal: theme.Reader()}
	v.at = ui.NewMemo(func() stop { return spec.Weather().stopAt(spec.Spot()) })
	root := ui.Column().Key(spec.Key).Style(s.Width(s.Fill), s.Gap(theme.Space12))
	root.Children(func() {
		v.hero()
		ui.Show(func() bool { return spec.Weather().Tip != "" }, func() {
			ui.Text(func() string { return spec.Weather().Tip }).Style(s.FontSize(theme.FontBody), s.LineHeight(1.6), s.TextColor(s.Palette.Text), s.MinWidth(0), s.Opacity(func() float32 {
				// 这句话说的是当天；看别的日子时隐去但保留位置，下方内容不动。
				if v.at.Get().day == 0 {
					return 1
				}
				return 0
			})).Selectable()
		})
		ui.Show(func() bool {
			return slices.ContainsFunc(spec.Weather().Days, func(d Day) bool { return len(d.Hours) >= minHours })
		}, v.hourly)
		ui.DynamicOn(func() int { return min(maxDays, len(spec.Weather().Days)) }, func(n int) {
			if n > 1 {
				v.daily(n)
			}
		})
	})
	return root
}

func (v *weatherView) moment() Moment { return v.spec.Weather().moment(v.at.Get()) }

func (v *weatherView) skyName(m Moment) string {
	if m.Text != "" {
		return m.Text
	}
	return v.spec.Labels.Skies[m.Sky]
}

func (v *weatherView) interactive() bool { return v.spec.Interactive != nil && v.spec.Interactive() }

func (v *weatherView) moveTo(to stop, done bool) {
	if v.spec.SetSpot != nil {
		v.spec.SetSpot(to.String(), done)
	}
}

// where 返回画面左上角的地点与时刻。
func (v *weatherView) where() string {
	w, at := v.spec.Weather(), v.at.Get()
	parts := make([]string, 0, 3)
	if w.Place != "" {
		parts = append(parts, w.Place)
	}
	if at.day < len(w.Days) && w.Days[at.day].Label != "" {
		parts = append(parts, w.Days[at.day].Label)
	}
	if m := w.moment(at); m.Hour.Set {
		parts = append(parts, clockText(m.Hour.Value))
	}
	return strings.Join(parts, " · ")
}

// details 返回天气说法之后的补充：此刻显示体感与湿度风力，选中整天时显示最低气温。
func (v *weatherView) details() string {
	w, at := v.spec.Weather(), v.at.Get()
	var parts []string
	switch {
	case at.now:
		if w.Feels.Set {
			parts = append(parts, strings.ReplaceAll(v.spec.Labels.Feels, "{n}", w.Feels.Degrees()))
		}
		if w.Humidity != "" {
			parts = append(parts, strings.ReplaceAll(v.spec.Labels.Humid, "{n}", w.Humidity))
		}
		parts = append(parts, w.Facts...)
	case at.hour < 0 && w.Days[at.day].Low.Set:
		parts = append(parts, strings.ReplaceAll(v.spec.Labels.Low, "{n}", w.Days[at.day].Low.Degrees()))
	}
	return strings.Join(parts, "   ")
}

// detailed 报告是否有任一时刻带补充信息；有就始终留出这一行，拖动时上方文字不会上下跳。
func (v *weatherView) detailed() bool {
	w := v.spec.Weather()
	return w.Feels.Set || w.Humidity != "" || len(w.Facts) > 0 || slices.ContainsFunc(w.Days, func(d Day) bool { return d.Low.Set })
}

func (v *weatherView) hero() {
	box := ui.Box().Key(v.spec.Key+"-hero").Style(s.Width(s.Fill), s.Height(heroHeight))
	size := box.Size()
	box.Children(func() {
		v.sky(func() float32 { return min(skyMaxWidth, size.Get().Width*skyShare) })
		ui.Column().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Bottom(0), s.Justify(s.Center), s.MaxWidth(s.Percent(100))).Children(func() {
			line := func(text func() string, size float32, attrs ...s.Attr) {
				ui.Show(func() bool { return text() != "" }, func() {
					ui.Text(text).Style(append([]s.Attr{s.FontSize(size), s.LineHeight(1.5), s.MinWidth(0)}, attrs...)...)
				})
			}
			line(v.where, theme.FontSmall, s.TextColor(s.Palette.TextMuted), s.FontFeatures("tnum"))
			line(func() string { return v.moment().Temp.Degrees() }, heroTemp,
				s.LineHeight(1.16), s.FontWeight(theme.WeightMedium), s.FontFeatures("tnum"), s.TextColor(s.Palette.Text))
			line(func() string { return v.skyName(v.moment()) }, theme.FontTitle, s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
			line(func() string {
				if text := v.details(); text != "" || !v.detailed() {
					return text
				}
				return blankLine
			}, theme.FontSmall, s.TextColor(s.Palette.TextMuted), s.FontFeatures("tnum"))
		})
	})
}

func (v *weatherView) sky(width func() float32) {
	scene := &sky{}
	now := ui.NewMemo(v.moment)
	el := ui.Box().Key(v.spec.Key+"-sky").Style(
		s.Position(s.Absolute), s.Right(0), s.Top(0), s.Bottom(0), s.Width(width),
	).Role(ui.RoleImage).Label(func() string { return v.skyName(now.Get()) })
	theme.RepaintOn(el, v.pal)
	v.repaintOn(el, now.Get)
	still := ui.NewMemo(theme.ReducedOf(v.pal))
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		scene.step(p, now.Peek().mix(), p.ReduceMotion() || still.Peek())
		paintSky(p, v.pal.Peek(), r, scene)
	})
}

// repaintOn 在读取到的时刻变化后重绘元素；跳过挂载时的首次回调。
func (v *weatherView) repaintOn(el ui.Element, read func() Moment) {
	first := true
	ui.Watch(read, func(Moment, Moment) {
		if first {
			first = false
			return
		}
		el.Repaint()
	})
}

// day 返回当前显示的那天。
func (v *weatherView) day(w Weather, at stop) Day {
	if at.day < len(w.Days) {
		return w.Days[at.day]
	}
	return Day{}
}

// focus 返回曲线上应突出的时刻下标；此刻取最接近当前钟点的一个，没有时为 -1。
func (v *weatherView) focus(w Weather, at stop) int {
	if !at.now {
		return at.hour
	}
	d := v.day(w, at)
	if !w.Now.Hour.Set {
		return -1
	}
	best, gap := -1, 1.01
	for i, m := range d.Hours {
		if g := math.Abs(m.Hour.Value - w.Now.Hour.Value); g < gap {
			best, gap = i, g
		}
	}
	return best
}

func (v *weatherView) hourly() {
	el := ui.Box().Key(v.spec.Key+"-hours").Style(s.Width(s.Fill), s.Height(hoursHeight), s.Cursor(theme.ControlCursor())).
		Role(ui.RoleSlider).Label(func() string { return v.spec.Labels.Hours })
	v.hours = el
	theme.RepaintOn(el, v.pal)
	first := true
	type frame struct {
		at  stop
		sum string
	}
	ui.Watch(func() frame {
		w := v.spec.Weather()
		return frame{at: v.at.Get(), sum: hoursKey(w)}
	}, func(frame, frame) {
		if first {
			first = false
			return
		}
		el.Repaint()
	})
	el.Draw(func(p *ui.Painter, r ui.Rect) { v.drawHours(p, r) })
	el.OnPointer(func(e ui.PointerEvent) {
		if !v.interactive() {
			return
		}
		switch e.Kind {
		case ui.PointerPress:
			if e.Button == 0 {
				v.drag = true
				v.pick(e.X, false)
			}
		case ui.PointerMove:
			if v.drag {
				v.pick(e.X, false)
			}
		case ui.PointerRelease, ui.PointerCancel:
			if v.drag {
				v.drag = false
				v.pick(e.X, true)
			}
		}
	})
	el.Focusable().OnKey(func(k ui.KeyEvent) bool {
		step := 0
		switch k.Key {
		case ui.KeyLeft:
			step = -1
		case ui.KeyRight:
			step = 1
		default:
			return false
		}
		w, at := ui.Untrack(v.spec.Weather), ui.Untrack(v.at.Get)
		if n := len(v.day(w, at).Hours); n >= minHours && v.interactive() {
			v.moveTo(stop{day: at.day, hour: max(0, min(n-1, v.focus(w, at)+step))}, true)
		}
		return true
	})
}

func hoursKey(w Weather) string {
	var b strings.Builder
	for _, d := range w.Days {
		for _, m := range d.Hours {
			b.WriteString(strconv.FormatFloat(m.Hour.Value, 'f', 2, 64) + "," + strconv.FormatFloat(m.Temp.Value, 'f', 1, 64) + "," + strconv.Itoa(int(m.Sky)) + ";")
		}
		b.WriteString("|")
	}
	return b.String()
}

// pick 把指针位置换成最接近的已知时刻；两个时刻之间没有数据，因此不取中间值。
func (v *weatherView) pick(x float32, done bool) {
	w, at := ui.Untrack(v.spec.Weather), ui.Untrack(v.at.Get)
	hours := v.day(w, at).Hours
	if len(hours) < minHours {
		return
	}
	axis := newHourAxis(hours, 0, v.hours.Bounds().W)
	best := 0
	for i := range hours {
		if absf(axis.x(i)-x) < absf(axis.x(best)-x) {
			best = i
		}
	}
	v.moveTo(stop{day: at.day, hour: best}, done)
}

type hourAxis struct {
	hours       []Moment
	left, width float32
}

func newHourAxis(hours []Moment, left, width float32) hourAxis {
	return hourAxis{hours: hours, left: left + hoursPad, width: max(1, width-2*hoursPad)}
}

func (a hourAxis) x(i int) float32 {
	from, to := a.hours[0].Hour.Value, a.hours[len(a.hours)-1].Hour.Value
	if to <= from {
		return a.left
	}
	return a.left + a.width*float32((a.hours[i].Hour.Value-from)/(to-from))
}

func (v *weatherView) drawHours(p *ui.Painter, r ui.Rect) {
	w, at, pal := ui.Untrack(v.spec.Weather), v.at.Peek(), v.pal.Peek()
	hours := v.day(w, at).Hours
	if len(hours) < minHours {
		lay := p.ShapeText(v.spec.Labels.NoHours, s.Of(s.FontSize(theme.FontSmall)), 0)
		p.Text(lay, r.X, r.Y+(r.H-lay.Height)/2, pal.InkMuted)
		return
	}
	axis := newHourAxis(hours, r.X, r.W)
	lo, hi := 0, 0
	for i, m := range hours {
		if m.Temp.Value < hours[lo].Temp.Value {
			lo = i
		}
		if m.Temp.Value > hours[hi].Temp.Value {
			hi = i
		}
	}
	top, base := r.Y+hoursTop, r.Y+r.H-hoursBottom
	span := max(3, hours[hi].Temp.Value-hours[lo].Temp.Value)
	pts := make([][2]float32, len(hours))
	for i, m := range hours {
		pts[i] = [2]float32{axis.x(i), base - (base-top)*float32((m.Temp.Value-hours[lo].Temp.Value)/span)}
	}
	warm := ReadableOn(s.RGB(255, 145, 48), pal.Shell, 2.2)
	cool := ReadableOn(s.RGB(76, 146, 240), pal.Shell, 2.2)
	area := smoothPath(pts)
	area.LineTo(pts[len(pts)-1][0], base+8).LineTo(pts[0][0], base+8).Close()
	fade := theme.Lerp(0.2, 0.26, pal.DarkMix)
	p.FillPathGradient(area, ui.LinearGradient{From: warm.Alpha(fade), To: cool.Alpha(0), Angle: 180})
	p.StrokePathGradient(smoothPath(pts).Cap(ui.RoundCap).Join(ui.RoundJoin), 2.4, ui.LinearGradient{From: warm, To: cool, Angle: 180})

	focus := v.focus(w, at)
	stride := max(1, int(math.Ceil(float64(tickSpacing)/float64(axis.width/float32(len(hours)-1)))))
	for i, m := range hours {
		if i%stride != 0 {
			continue
		}
		paintGlyph(p, pal, m.Sky, m.night(), pts[i][0], r.Y+r.H-27, glyphSize)
		v.centerText(p, clockText(m.Hour.Value), theme.FontMicro, theme.WeightRegular, pts[i][0], r.Y+r.H-13, r, pal.InkMuted)
	}
	for _, i := range []int{hi, lo} {
		if focus < 0 || absf(pts[i][0]-pts[focus][0]) > 34 {
			v.centerText(p, hours[i].Temp.Degrees(), theme.FontCaption, theme.WeightRegular, pts[i][0], pts[i][1]-20, r, pal.InkMuted)
		}
	}
	if focus < 0 {
		return
	}
	x, y := pts[focus][0], pts[focus][1]
	p.Fill(ui.Rect{X: x - 0.5, Y: y, W: 1, H: base + 8 - y}, pal.Ink.Alpha(0.25), 0)
	knob := func(radius float32, col s.Color) {
		p.Fill(ui.Rect{X: x - radius, Y: y - radius, W: 2 * radius, H: 2 * radius}, col, radius)
	}
	knob(10, pal.Ink.Alpha(0.12))
	knob(6.5, pal.Ink)
	knob(4, pal.Shell)
	v.centerText(p, hours[focus].Temp.Degrees(), theme.FontControl, theme.WeightSemibold, x, y-28, r, pal.Ink)
}

func (v *weatherView) centerText(p *ui.Painter, text string, size float32, weight s.Weight, x, y float32, within ui.Rect, col s.Color) {
	lay := p.ShapeText(text, s.Of(s.FontSize(size), s.FontWeight(weight), s.FontFeatures("tnum")), 0)
	left := max(within.X, min(within.X+within.W-lay.Width, x-lay.Width/2))
	p.Text(lay, left, max(within.Y, y), col)
}

// smoothPath 用不越过相邻数据点的三次曲线连接各点，避免平滑后出现数据里没有的更高或更低气温。
func smoothPath(pts [][2]float32) *ui.Path {
	n := len(pts)
	slope := make([]float32, n)
	delta := func(i int) float32 { return (pts[i+1][1] - pts[i][1]) / max(0.001, pts[i+1][0]-pts[i][0]) }
	for i := 1; i < n-1; i++ {
		if a, b := delta(i-1), delta(i); a*b > 0 {
			slope[i] = 2 * a * b / (a + b)
		}
	}
	slope[0], slope[n-1] = delta(0), delta(n-2)
	path := &ui.Path{}
	path.MoveTo(pts[0][0], pts[0][1])
	for i := 1; i < n; i++ {
		third := (pts[i][0] - pts[i-1][0]) / 3
		path.CubeTo(pts[i-1][0]+third, pts[i-1][1]+slope[i-1]*third, pts[i][0]-third, pts[i][1]-slope[i]*third, pts[i][0], pts[i][1])
	}
	return path
}

func (v *weatherView) daily(n int) {
	row := ui.Row().Key(v.spec.Key+"-days").Style(s.Width(s.Fill), s.Gap(theme.Space4))
	size := row.Size()
	stacked := ui.NewMemo(func() bool { return size.Get().Width/float32(n) < stackedDay })
	row.Children(func() {
		for i := range n {
			v.dayCell(i, stacked.Get)
		}
	})
}

func (v *weatherView) dayCell(i int, stacked func() bool) {
	day := func() Day { return v.day(v.spec.Weather(), stop{day: i}) }
	chosen := func() bool { return v.at.Get().day == i }
	content := func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
			ui.Text(func() string { return day().Label }).Style(s.FontSize(theme.FontCaption), s.SingleLine(true), s.TextColor(theme.ColorOf(v.pal, func(cur theme.Palette) s.Color {
				if chosen() {
					return cur.Ink
				}
				return cur.InkMuted
			})))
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
				paintGlyph(p, v.pal.Peek(), kind.Peek(), false, r.X+r.W/2, r.Y+r.H/2, r.W)
			})
			ui.Box().Style(s.Align(s.Center), s.Dynamic(func() s.Attr {
				if stacked() {
					return s.Direction(s.Vertical)
				}
				return s.Of(s.Direction(s.Horizontal), s.Gap(theme.Space6))
			})).Children(func() {
				degrees := func(read func() string, attrs ...s.Attr) {
					ui.Text(read).Style(append(attrs, s.FontSize(theme.FontControl), s.FontFeatures("tnum"))...)
				}
				degrees(func() string { return day().High.Degrees() }, s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
				degrees(func() string { return day().Low.Degrees() }, s.TextColor(s.Palette.TextMuted))
			})
		})
	}
	v.spec.Press(PressArea{
		Key:      v.spec.Key + "-day-" + strconv.Itoa(i),
		Label:    func() string { return day().Label },
		Radius:   theme.CornerRadius,
		Disabled: func() bool { return !v.interactive() },
		OnClick: func() {
			if i == 0 && ui.Untrack(v.spec.Weather).Now.Temp.Set {
				v.moveTo(stop{now: true}, true)
				return
			}
			v.moveTo(stop{day: i, hour: -1}, true)
		},
		Style: []s.Attr{
			s.Grow(1), s.Basis(0), s.MinWidth(0), s.Padding(theme.Space8, theme.Space2),
			theme.HoverOf(v.pal),
			theme.StyleOf(v.pal, func(cur theme.Palette) s.Attr {
				if chosen() {
					fill := cur.Ink.Alpha(theme.Lerp(0.055, 0.09, cur.DarkMix))
					return s.Of(s.Background(fill), s.Hover(s.Background(fill)))
				}
				return s.Of(s.Background(cur.Ink.Alpha(0)), s.Hover(s.Background(cur.Ink.Alpha(theme.Lerp(0.03, 0.05, cur.DarkMix)))))
			}),
		},
		Children: content,
	})
}
