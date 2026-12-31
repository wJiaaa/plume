// weather_view.go 渲染天气：左侧气温与说明、右侧会动的天空，下方可拖动的逐时气温曲线与可点选的逐日预报；
// 换一天、换一个时刻时，文字、曲线、底色和天空都从正在显示的样子平滑过渡。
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

// WithDefaults 用中性英文缺省文案补齐空白项，供脱离宿主语言包的渲染使用。
func (l WeatherLabels) WithDefaults() WeatherLabels {
	for i, def := range []string{"", "Clear", "Partly cloudy", "Cloudy", "Light rain", "Rain", "Heavy rain", "Thunderstorm", "Snow", "Fog", "Windy"} {
		if l.Skies[i] == "" {
			l.Skies[i] = def
		}
	}
	return WeatherLabels{
		Skies:   l.Skies,
		Feels:   cmp.Or(l.Feels, "Feels like {n}"),
		Low:     cmp.Or(l.Low, "Low {n}"),
		Humid:   cmp.Or(l.Humid, "Humidity {n}"),
		Hours:   cmp.Or(l.Hours, "Hourly temperature"),
		NoHours: cmp.Or(l.NoHours, "No hourly forecast for this day"),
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
	blankLine   = "\u00a0"
	heroHeight  = float32(150)
	heroTemp    = float32(60)
	heroWeight  = s.Weight(250) // 字号大，笔画细一些才和旁边的小字协调
	skyShare    = float32(0.6)
	skyMaxWidth = float32(400)
	hoursHeight = float32(126)
	hoursPad    = float32(18)
	hoursTop    = float32(26)
	hoursBottom = float32(48)
	curveSteps  = 72 // 曲线按等距取这么多点来画，换一天时逐点移动
	tickSpacing = float32(46)
	minHours    = 3
	glyphSize   = float32(20)
	maxDays     = 7
)

type weatherView struct {
	spec   WeatherSpec
	pal    ui.Reader[theme.Palette]
	at     *ui.Memo[stop]
	hours  ui.Element
	drag   bool
	scrub  bool // 正按住逐时曲线来回移动，读数直接跟手
	before bool // 最近一次是往回看，换字从上方落下
	flow   *Flow
	ticks  hourTicks

	scene *sky
	skyEl ui.Element

	lastHours []Moment // 最近画过的逐时预报
	lastPlace float64  // 圆点最近停在曲线的哪一处，0 到 1
}

// WeatherView 渲染一地的天气。
func WeatherView(spec WeatherSpec) ui.Element {
	v := &weatherView{spec: spec, pal: theme.Reader()}
	reduced := theme.ReducedOf(v.pal)
	v.flow = NewFlow(func() bool { return !reduced() })
	v.at = ui.NewMemo(func() stop { return spec.Weather().stopAt(spec.Spot()) })
	root := ui.Column().Key(spec.Key).Style(s.Width(s.Fill), s.Gap(theme.Space12))
	root.OnPointerMove(func(_, _ float32) { v.wake() })
	root.Children(func() {
		v.hero()
		ui.Show(func() bool {
			return slices.ContainsFunc(spec.Weather().Days, func(d Day) bool { return len(d.Hours) >= minHours })
		}, v.hourly)
		ui.Show(func() bool { return len(spec.Weather().Days) > 1 }, v.daily)
		// 提醒说的是整段天气，放在最后一直显示；看别的日子时既不用隐去，也不会在中间留出一块空白。
		ui.Show(func() bool { return spec.Weather().Tip != "" }, func() {
			ui.Text(func() string { return spec.Weather().Tip }).Style(s.FontSize(theme.FontBody), s.LineHeight(1.6), s.TextColor(s.Palette.Text), s.MinWidth(0)).Selectable()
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
	if from := ui.Untrack(v.at.Get); from != to {
		v.before = to.order() < from.order()
	}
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
		ui.Column().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0), s.Justify(s.Center)).Children(func() {
			ink := func(cur theme.Palette) s.Color { return cur.Ink }
			muted := func(cur theme.Palette) s.Color { return cur.InkMuted }
			line := func(name string, text func() string, size float32, ink func(theme.Palette) s.Color, font ...s.Attr) {
				ui.Show(func() bool { return text() != "" }, func() {
					Morph(MorphSpec{
						Key: v.spec.Key + "-" + name, Text: text, Size: size, Ink: ink,
						Font:   append([]s.Attr{s.LineHeight(1.5)}, font...),
						Before: func() bool { return v.before }, Still: func() bool { return v.scrub },
					})
				})
			}
			line("where", v.where, theme.FontSmall, muted)
			line("temp", func() string { return v.moment().Temp.Degrees() }, heroTemp, ink, s.LineHeight(1.14), s.FontWeight(heroWeight), s.LetterSpacing(-1))
			line("kind", func() string { return v.skyName(v.moment()) }, theme.FontTitle, ink, s.FontWeight(theme.WeightMedium))
			line("details", func() string {
				if text := v.details(); text != "" || !v.detailed() {
					return text
				}
				return blankLine
			}, theme.FontSmall, muted)
		})
	})
}

// wake 让停住的天空接着动；没停住时只是重新计时。
func (v *weatherView) wake() {
	if v.scene.lull.poke() {
		v.skyEl.Repaint()
	}
}

func (v *weatherView) sky(width func() float32) {
	scene := &sky{}
	now := ui.NewMemo(v.moment)
	el := ui.Box().Key(v.spec.Key+"-sky").Style(
		s.Position(s.Absolute), s.Right(0), s.Top(0), s.Bottom(0), s.Width(width),
	).Role(ui.RoleImage).Label(func() string { return v.skyName(now.Get()) })
	v.scene, v.skyEl = scene, el
	theme.RepaintOn(el, v.pal)
	ui.Watch(now.Get, func(Moment, Moment) { v.wake() })
	shown := el.InView(ui.InViewOptions{})
	ui.Watch(shown.Get, func(in, was bool) {
		if in && !was {
			v.wake()
		}
	})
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
				v.scrub = true
				v.pick(e.X, false)
			}
		case ui.PointerRelease, ui.PointerCancel:
			if v.drag {
				v.drag, v.scrub = false, false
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

// hourTick 是曲线下方的一个钟点；换一天时相同的钟点原样留着，不同的才淡出淡入。
type hourTick struct {
	x     float32
	text  string
	sky   Sky
	night bool
}

// hourTicks 记住正在显示和正在淡出的钟点，以及换过几次日子。
type hourTicks struct {
	day       int
	turn      int
	now, gone []hourTick
}

func (v *weatherView) drawHours(p *ui.Painter, r ui.Rect) {
	v.flow.Paint(p, func() {
		w, at := ui.Untrack(v.spec.Weather), v.at.Peek()
		hours := v.day(w, at).Hours
		known := len(hours) >= minHours
		show := float32(v.flow.Steer("known", 0, share(known), share(known)))
		if !known {
			hours = v.lastHours // 没有逐时预报的日子，让上一条曲线原地淡出
			lay := p.ShapeText(v.spec.Labels.NoHours, s.Of(s.FontSize(theme.FontSmall)), 0)
			p.Text(lay, r.X+(r.W-lay.Width)/2, r.Y+(r.H-lay.Height)/2, v.pal.Peek().InkMuted.Alpha(1-show))
		}
		if show > 0 && hours != nil {
			v.lastHours = hours
			v.drawCurve(p, r, hours, at, show)
		}
	})
}

func share(on bool) float64 {
	if on {
		return 1
	}
	return 0
}

// drawCurve 画气温曲线、钟点和停留的位置；show 为整条曲线的显示程度。
func (v *weatherView) drawCurve(p *ui.Painter, r ui.Rect, hours []Moment, at stop, show float32) {
	pal := v.pal.Peek()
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
		pts[i] = [2]float32{axis.x(i), float32((m.Temp.Value - hours[lo].Temp.Value) / span)}
	}
	line := newSmoothLine(pts)
	heights := make([]float64, curveSteps+1)
	for i := range heights {
		y := float64(line.at(axis.left + axis.width*float32(i)/curveSteps))
		heights[i] = v.flow.Steer("curve", i, y, y)
	}
	yAt := func(x float32) float32 {
		f := max(0, min(curveSteps, (x-axis.left)/axis.width*curveSteps))
		i := min(curveSteps-1, int(f))
		k := float64(f) - float64(i)
		return base - (base-top)*float32(heights[i]*(1-k)+heights[i+1]*k)
	}
	stroke, area := &ui.Path{}, &ui.Path{}
	area.MoveTo(axis.left, base+8)
	for i := range heights {
		x := axis.left + axis.width*float32(i)/curveSteps
		if i == 0 {
			stroke.MoveTo(x, yAt(x))
		} else {
			stroke.LineTo(x, yAt(x))
		}
		area.LineTo(x, yAt(x))
	}
	area.LineTo(axis.left+axis.width, base+8).Close()
	stops := v.heat(0, 1, show)
	glow := slices.Clone(stops)
	for i := range glow {
		glow[i].Color = glow[i].Color.Alpha(theme.Lerp(0.22, 0.28, pal.DarkMix) * (1 - glow[i].At))
	}
	p.FillPathGradient(area, ui.LinearGradient{Stops: glow, Angle: 180})
	p.StrokePathGradient(stroke.Cap(ui.RoundCap).Join(ui.RoundJoin), 2.4, ui.LinearGradient{Stops: stops, Angle: 180})

	v.drawTicks(p, r, hours, at.day, axis, show)
	v.drawFocus(p, r, hours, v.focus(ui.Untrack(v.spec.Weather), at), axis, [2]int{hi, lo}, yAt, base+8, show)
}

// heatStops 是气温由暖到冷经过的颜色；中间经过黄与青，直接从橙混到蓝会发灰。
var heatStops = []s.Color{s.RGB(255, 138, 52), s.RGB(246, 186, 66), s.RGB(92, 190, 196), s.RGB(78, 142, 240)}

// heat 返回 from 到 to 之间的气温颜色，0 最暖、1 最冷；曲线与逐日气温条共用。
func (v *weatherView) heat(from, to, show float32) []ui.GradientStop {
	const steps = 6
	shell := v.pal.Peek().Shell
	out := make([]ui.GradientStop, steps+1)
	for i := range out {
		k := float32(i) / steps
		f := max(0, min(1, from+(to-from)*k)) * float32(len(heatStops)-1)
		n := min(len(heatStops)-2, int(f))
		out[i] = ui.GradientStop{At: k, Color: ReadableOn(heatStops[n].Mix(heatStops[n+1], f-float32(n)), shell, 1.7).Alpha(show)}
	}
	return out
}

func (v *weatherView) drawTicks(p *ui.Painter, r ui.Rect, hours []Moment, day int, axis hourAxis, show float32) {
	stride := max(1, int(math.Ceil(float64(tickSpacing)/float64(axis.width/float32(len(hours)-1)))))
	list := make([]hourTick, 0, len(hours))
	for i := 0; i < len(hours); i += stride {
		list = append(list, hourTick{x: axis.x(i) - r.X, text: clockText(hours[i].Hour.Value), sky: hours[i].Sky, night: hours[i].night()})
	}
	if day != v.ticks.day {
		v.ticks.gone, v.ticks.day, v.ticks.turn = v.ticks.now, day, v.ticks.turn+1
	}
	v.ticks.now = list
	turn := float64(v.ticks.turn)
	k := float32(v.flow.Steer("ticks", 0, turn, turn) - turn + 1)
	draw := func(t hourTick, alpha float32) {
		paintGlyph(p, v.pal.Peek(), glyphSpec{sky: t.sky, night: t.night, cx: r.X + t.x, cy: r.Y + r.H - 27, size: glyphSize, show: alpha * show})
		v.centerText(p, t.text, theme.FontMicro, theme.WeightRegular, r.X+t.x, r.Y+r.H-13, r, v.pal.Peek().InkMuted.Alpha(alpha*show))
	}
	for _, t := range v.ticks.gone {
		if k < 1 && !slices.Contains(list, t) {
			draw(t, 1-smooth(k*2))
		}
	}
	for _, t := range list {
		if k >= 1 || slices.Contains(v.ticks.gone, t) {
			draw(t, 1)
			continue
		}
		draw(t, smooth(k*2-1))
	}
}

// drawFocus 画停留的时刻：圆点沿着曲线滑过去，最高与最低气温在圆点靠近时让开。
func (v *weatherView) drawFocus(p *ui.Painter, r ui.Rect, hours []Moment, focus int, axis hourAxis, ends [2]int, yAt func(float32) float32, floor, show float32) {
	pal := v.pal.Peek()
	on := float32(v.flow.Steer("focus", 0, share(focus >= 0), share(focus >= 0)))
	if focus >= 0 { // 没有停留时刻时，圆点在原处淡出
		v.lastPlace = float64((axis.x(focus) - axis.left) / axis.width)
	}
	x := axis.left + axis.width*float32(v.flow.Steer("place", 0, v.lastPlace, v.lastPlace))
	for _, i := range ends {
		ex := axis.x(i)
		clear := 1 - on*(1-smooth((absf(ex-x)-26)/14))
		v.centerText(p, hours[i].Temp.Degrees(), theme.FontCaption, theme.WeightRegular, ex, yAt(ex)-20, r, pal.InkMuted.Alpha(clear*show))
	}
	if on <= 0 {
		return
	}
	y, seen := yAt(x), on*show
	p.Fill(ui.Rect{X: x - 0.5, Y: y, W: 1, H: floor - y}, pal.Ink.Alpha(0.25*seen), 0)
	knob := func(radius float32, col s.Color) { p.FillPath((&ui.Path{}).Circle(x, y, radius), col.Alpha(seen)) }
	knob(10, pal.Ink.Alpha(0.12))
	knob(6.5, pal.Ink)
	knob(4, pal.Shell)
	if focus >= 0 {
		v.centerText(p, hours[focus].Temp.Degrees(), theme.FontControl, theme.WeightSemibold, x, y-28, r, pal.Ink.Alpha(seen))
	}
}

func (v *weatherView) centerText(p *ui.Painter, text string, size float32, weight s.Weight, x, y float32, within ui.Rect, col s.Color) {
	lay := p.ShapeText(text, s.Of(s.FontSize(size), s.FontWeight(weight), s.FontFeatures("tnum")), 0)
	left := max(within.X, min(within.X+within.W-lay.Width, x-lay.Width/2))
	p.Text(lay, left, max(within.Y, y), col)
}

// smoothLine 用不越过相邻数据点的三次曲线连接各点，避免平滑后出现数据里没有的更高或更低气温。
type smoothLine struct {
	pts   [][2]float32
	slope []float32
}

func newSmoothLine(pts [][2]float32) smoothLine {
	n := len(pts)
	slope := make([]float32, n)
	delta := func(i int) float32 { return (pts[i+1][1] - pts[i][1]) / max(0.001, pts[i+1][0]-pts[i][0]) }
	for i := 1; i < n-1; i++ {
		if a, b := delta(i-1), delta(i); a*b > 0 {
			slope[i] = 2 * a * b / (a + b)
		}
	}
	slope[0], slope[n-1] = delta(0), delta(n-2)
	return smoothLine{pts: pts, slope: slope}
}

// at 返回横坐标 x 处的高度。
func (l smoothLine) at(x float32) float32 {
	i := 0
	for i < len(l.pts)-2 && x > l.pts[i+1][0] {
		i++
	}
	a, b := l.pts[i], l.pts[i+1]
	wide := max(0.001, b[0]-a[0])
	t := max(0, min(1, (x-a[0])/wide))
	t2, t3 := t*t, t*t*t
	return (2*t3-3*t2+1)*a[1] + (t3-2*t2+t)*wide*l.slope[i] + (3*t2-2*t3)*b[1] + (t3-t2)*wide*l.slope[i+1]
}
