// view.go 把画面装进可交互元素：时间轴播放、拖动点写回变量、曲线读数与键盘操作；静止时不产生帧循环。
package figure

import (
	"math"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// 画布高度范围与默认值。
const (
	DefaultHeight float32 = 240
	MinHeight     float32 = 120
	MaxHeight     float32 = 420
)

const (
	hitRadius      = 22
	rangeSamples   = 12
	minGrowWidth   = float32(280)
	keyRangeParts  = 60.0
	keyAngleStep   = 5.0
	timelineHeight = theme.HeightMD
	crowdedLabels  = 5
	crowdedHeight  = float32(180)
	axisEdgeRatio  = 0.04
	tickGutterX    = float32(26)
	tickGutterY    = float32(16)
	narrowCanvas   = float32(360) // 按此宽度折算画布留白，侧栏与窄窗的宽度都在它附近
)

// Program 是一张图在当前变量取值下的完整描述；Scene 可在任意时刻求值且不读取响应式状态。
type Program struct {
	Scene    func(t float64) Scene
	Duration float64
	Loop     bool
}

// Labels 是画图工具自带控件的文案。
type Labels struct {
	Play, Pause, Replay, Timeline string
}

// Spec 描述画图元素的数据来源与交互回调。
type Spec struct {
	Key         string
	Program     func() *Program // 响应式读取；变量或源码变化时返回新指针
	Height      float32
	Width       float32 // >0 时固定宽度，否则占满剩余空间
	InRow       bool    // 与其他内容并排，空间不足时换行
	Label       func() string
	Labels      Labels
	Interactive func() bool
	InitialTime float64
	OnTime      func(t float64)
	OnDrag      func(values map[string]float64, done bool)
}

// stage 持有一张图挂载期间的画面、映射与交互状态，仅在主线程访问。
type stage struct {
	spec    Spec
	pal     ui.Reader[theme.Palette]
	el      ui.Element
	prog    *Program
	scene   Scene
	x, y    Range
	time    *ui.Signal[float64]
	playing *ui.Signal[bool]
	playGen int
	drag    int
	hot     *ui.Signal[int]
	shape   *ui.Signal[float32] // 画布高与宽之比；0 表示固定高度
	probeX  float32
	probing bool
}

// View 渲染一张图；带时长的图在画布下方附带播放按钮与可拖动时间轴。
func View(spec Spec) ui.Element {
	if spec.Height <= 0 {
		spec.Height = DefaultHeight
	}
	spec.Height = max(MinHeight, min(MaxHeight, spec.Height))
	st := &stage{
		spec: spec, pal: theme.Reader(), drag: -1,
		time: ui.NewSignal(max(0, spec.InitialTime)), playing: ui.NewSignal(false), hot: ui.NewSignal(-1),
	}
	st.load(ui.Untrack(spec.Program))
	st.shape = ui.NewSignal(st.heightRatio())

	box := ui.Column().Key(spec.Key).Style(s.Gap(theme.Space4), s.MinWidth(0))
	switch {
	case spec.Width > 0:
		// 换行后独占一行时居中；同一行还有可伸展的图时没有余量，不受影响。
		box.Style(s.Width(spec.Width), s.MaxWidth(s.Percent(100)), s.NoShrink(true), s.MarginX(s.AutoMargin))
	case spec.InRow:
		box.Style(s.Grow(1), s.Basis(minGrowWidth))
	default:
		box.Style(s.Width(s.Fill))
	}
	box.Children(func() {
		st.mountCanvas()
		ui.DynamicOn(func() float64 {
			if prog := spec.Program(); prog != nil {
				return prog.Duration
			}
			return 0
		}, func(dur float64) {
			if dur > 0 {
				st.mountTimeline(dur)
			}
		})
	})
	return box
}

// load 切换到新的画面描述，并以整个时间段推导稳定范围，避免播放中镜头跳动。
func (st *stage) load(prog *Program) {
	st.prog = prog
	if prog == nil || prog.Scene == nil {
		st.scene = Scene{}
		return
	}
	st.x, st.y, _ = FitRanges(SampleFrames(prog))
	st.refresh()
}

// heightRatio 返回等比例图形的高宽比，让画布变窄时高度一起收，不在上下留空。
// 只看声明的范围：物体移出范围时镜头会放大，若跟着改高度，下方的滑杆会在拖动中移位。
func (st *stage) heightRatio() float32 {
	sc := st.scene
	if !sc.Equal || sc.Axes || !sc.X.Set || !sc.Y.Set || sc.X.span() < rangeEpsilon || sc.Y.span() < rangeEpsilon {
		return 0
	}
	ratio := float32(sc.Y.span() / sc.X.span())
	return ratio + max(0, 2*canvasPad*(1-ratio)/narrowCanvas)
}

// minHeight 让名称多的图在窄窗里留出放字的地方。
func (st *stage) minHeight() float32 {
	named := 0
	for _, sh := range st.scene.Shapes {
		if sh.Label != "" {
			named++
		}
	}
	if named >= crowdedLabels {
		return min(crowdedHeight, st.spec.Height)
	}
	return MinHeight
}

// SampleFrames 在整个时间段内等距取样画面；静态图只取首帧。
func SampleFrames(prog *Program) []Scene {
	if prog == nil || prog.Scene == nil {
		return nil
	}
	if prog.Duration <= 0 {
		return []Scene{prog.Scene(0)}
	}
	frames := make([]Scene, 0, rangeSamples+1)
	for i := 0; i <= rangeSamples; i++ {
		frames = append(frames, prog.Scene(prog.Duration*float64(i)/rangeSamples))
	}
	return frames
}

func (st *stage) refresh() {
	if st.prog != nil && st.prog.Scene != nil {
		st.scene = st.prog.Scene(min(st.time.Peek(), max(0, st.prog.Duration)))
	}
	if st.el.Valid() {
		st.el.Repaint()
	}
}

func (st *stage) mapper(left, top, width, height float32) Mapper {
	area := st.area(ui.Rect{X: left, Y: top, W: width, H: height})
	return NewMapper(st.x, st.y, area.X, area.Y, area.W, area.H, st.scene.Equal)
}

// area 返回坐标系内区；坐标轴贴着左边或底边时额外让出刻度文字的位置，避免文字压住曲线。
func (st *stage) area(r ui.Rect) ui.Rect {
	padL, padB := canvasPad, canvasPad
	if st.scene.Axes && !st.scene.Equal {
		if st.x.Min >= -st.x.span()*axisEdgeRatio {
			padL += tickGutterX
		}
		if st.y.Min >= -st.y.span()*axisEdgeRatio {
			padB += tickGutterY
		}
	}
	return ui.Rect{X: r.X + padL, Y: r.Y + canvasPad, W: max(1, r.W-padL-canvasPad), H: max(1, r.H-canvasPad-padB)}
}

func (st *stage) interactive() bool { return st.spec.Interactive != nil && st.spec.Interactive() }

func (st *stage) mountCanvas() {
	st.el = ui.Box().Key(st.spec.Key + "-canvas").Style(s.Width(s.Fill)).Role(ui.RoleImage)
	if st.spec.Label != nil {
		st.el.Label(st.spec.Label)
	}
	st.el.Style(s.Dynamic(func() s.Attr {
		if ratio := st.shape.Get(); ratio > 0 {
			return s.Of(s.AspectRatio(1/ratio), s.MinHeight(st.minHeight()), s.MaxHeight(st.spec.Height))
		}
		return s.Height(st.spec.Height)
	}))
	theme.RepaintOn(st.el, st.pal)
	first := true
	ui.Watch(st.spec.Program, func(next, _ *Program) {
		if first {
			first = false
			return
		}
		st.load(next)
		st.shape.Set(st.heightRatio())
	})
	firstTime := true
	ui.Watch(st.time.Get, func(float64, float64) {
		if firstTime {
			firstTime = false
			return
		}
		if st.spec.OnTime != nil {
			st.spec.OnTime(st.time.Peek())
		}
		st.refresh()
	})
	st.el.Draw(func(painter *ui.Painter, rect ui.Rect) {
		m := st.mapper(rect.X, rect.Y, rect.W, rect.H)
		c := &canvas{
			p: painter, pal: st.pal.Peek(), m: m, clip: rect,
			area:      st.area(rect),
			time:      st.time.Peek(),
			playing:   st.playing.Peek(),
			reduced:   painter.ReduceMotion() || st.pal.Peek().Reduced,
			activeIdx: st.hot.Peek(),
		}
		c.drawScene(st.scene)
		if st.probing && st.drag < 0 {
			c.drawProbe(st.scene, rect.X+st.probeX)
		}
	})
	st.bindPointer()
}

func (st *stage) localMapper() (Mapper, bool) {
	b := st.el.Bounds()
	return st.mapper(0, 0, b.W, b.H), b.W > 0 && b.H > 0
}

func (st *stage) hitHandle(x, y float32) int {
	m, ok := st.localMapper()
	if !ok {
		return -1
	}
	best, bestDist := -1, float64(hitRadius)
	for i, sh := range st.scene.Shapes {
		if sh.Kind != KindPoint || !sh.Drag.Active() || len(sh.Points) == 0 {
			continue
		}
		px, py := m.At(sh.Points[0])
		if d := math.Hypot(float64(px-x), float64(py-y)); d <= bestDist {
			best, bestDist = i, d
		}
	}
	return best
}

func (st *stage) hasProbe() bool {
	if !st.scene.Axes {
		return false
	}
	for _, sh := range st.scene.Shapes {
		if sh.Kind == KindCurve && sh.Fn != nil {
			return true
		}
	}
	return false
}

func (st *stage) setHot(idx int) {
	if st.hot.Peek() != idx {
		st.hot.Set(idx)
		st.el.Repaint()
	}
}

func (st *stage) setProbe(on bool, x float32) {
	if st.probing == on && (!on || st.probeX == x) {
		return
	}
	st.probing, st.probeX = on, x
	st.el.Repaint()
}

func (st *stage) bindPointer() {
	grab := theme.ControlCursor()
	st.el.Style(s.Cursor(func() s.CursorShape {
		if st.hot.Get() >= 0 {
			return grab()
		}
		return s.CursorDefault
	}))
	st.el.OnPointer(func(e ui.PointerEvent) {
		if !st.interactive() {
			return
		}
		switch e.Kind {
		case ui.PointerPress:
			if e.Button != 0 {
				return
			}
			st.drag = st.hitHandle(e.X, e.Y)
			st.setHot(st.drag)
		case ui.PointerMove:
			if st.drag >= 0 {
				st.dragTo(e.X, e.Y, false)
				return
			}
			hot := st.hitHandle(e.X, e.Y)
			st.setHot(hot)
			st.setProbe(hot < 0 && e.Pointer != ui.PointerTouch && st.hasProbe(), e.X)
		case ui.PointerRelease, ui.PointerCancel:
			if st.drag >= 0 {
				if e.Kind == ui.PointerRelease {
					st.dragTo(e.X, e.Y, true)
				}
				st.drag = -1
			}
		}
	}).OnHover(func(in bool) {
		if !in && st.drag < 0 {
			st.setHot(-1)
			st.setProbe(false, 0)
		}
	})
	st.el.OnKey(st.handleKey)
	hasHandle := false
	for _, sh := range st.scene.Shapes {
		hasHandle = hasHandle || sh.Drag.Active()
	}
	if hasHandle {
		st.el.Focusable()
	}
}

func (st *stage) dragTo(x, y float32, done bool) {
	m, ok := st.localMapper()
	if !ok || st.drag >= len(st.scene.Shapes) || st.spec.OnDrag == nil {
		return
	}
	target := m.Value(x, y)
	target.X = max(m.x.Min, min(m.x.Max, target.X))
	target.Y = max(m.y.Min, min(m.y.Max, target.Y))
	st.spec.OnDrag(DragValues(st.scene.Shapes[st.drag].Drag, target), done)
}

// handleKey 让方向键移动首个可拖动点，与鼠标拖动写回同一组变量。
func (st *stage) handleKey(k ui.KeyEvent) bool {
	if !st.interactive() || st.spec.OnDrag == nil {
		return false
	}
	dir := Vec{}
	switch k.Key {
	case ui.KeyLeft:
		dir.X = -1
	case ui.KeyRight:
		dir.X = 1
	case ui.KeyUp:
		dir.Y = 1
	case ui.KeyDown:
		dir.Y = -1
	default:
		return false
	}
	for _, sh := range st.scene.Shapes {
		if sh.Kind != KindPoint || !sh.Drag.Active() || len(sh.Points) == 0 {
			continue
		}
		at := sh.Points[0]
		if sh.Drag.Angle != "" {
			sin, cos := math.Sincos((dir.Y - dir.X) * keyAngleStep * math.Pi / 180)
			dx, dy := at.X-sh.Drag.Center.X, at.Y-sh.Drag.Center.Y
			at = Vec{X: sh.Drag.Center.X + dx*cos - dy*sin, Y: sh.Drag.Center.Y + dx*sin + dy*cos}
		} else {
			at.X += dir.X * st.x.span() / keyRangeParts
			at.Y += dir.Y * st.y.span() / keyRangeParts
		}
		st.spec.OnDrag(DragValues(sh.Drag, at), true)
		return true
	}
	return false
}

// drawProbe 在指针处画出竖向参考线，并标出各曲线在该处的坐标读数。
func (c *canvas) drawProbe(sc Scene, px float32) {
	if px < c.area.X || px > c.area.X+c.area.W {
		return
	}
	at := c.m.Value(px, c.area.Y).X
	c.strokeRun([]Vec{{at, c.m.y.Min}, {at, c.m.y.Max}}, 1, c.pal.InkFaint, true)
	for _, sh := range sc.Shapes {
		if sh.Kind != KindCurve || sh.Fn == nil || (sh.Domain.Set && (at < sh.Domain.Min || at > sh.Domain.Max)) {
			continue
		}
		v := Vec{at, sh.Fn(at)}
		if !v.finite() || v.Y < c.m.y.Min || v.Y > c.m.y.Max {
			continue
		}
		c.drawPoint(Shape{Kind: KindPoint, Points: []Vec{v}, Color: sh.Color, Label: "(" + readout(v.X) + ", " + readout(v.Y) + ")"}, -1)
	}
	c.flushLabels()
}

func readout(v float64) string {
	text := strconv.FormatFloat(v, 'f', 2, 64)
	if text == "-0.00" {
		text = "0.00"
	}
	return minusText(text)
}

func (st *stage) togglePlay() {
	if st.playing.Peek() {
		st.stop()
		return
	}
	if st.prog == nil || st.prog.Duration <= 0 {
		return
	}
	if st.time.Peek() >= st.prog.Duration-1e-6 {
		st.time.Set(0)
	}
	st.playing.Set(true)
	st.playGen++
	gen := st.playGen
	clock := st.time.Peek()
	ui.OnFrame(func(f ui.Frame) bool {
		if gen != st.playGen || !st.playing.Peek() || st.prog == nil {
			return false
		}
		// 播放中拖动时间轴即交还给用户，停在用户选定的时刻。
		if math.Abs(st.time.Peek()-clock) > 1e-9 {
			st.stop()
			return false
		}
		clock += max(0, f.Delta.Seconds())
		if clock >= st.prog.Duration {
			if !st.prog.Loop {
				st.time.Set(st.prog.Duration)
				st.stop()
				return false
			}
			clock = math.Mod(clock, st.prog.Duration)
		}
		st.time.Set(clock)
		return true
	})
}

func (st *stage) stop() {
	st.playGen++
	st.playing.Set(false)
	st.el.Repaint()
}

func (st *stage) mountTimeline(dur float64) {
	atEnd := func() bool { return st.time.Get() >= dur-1e-6 }
	icon := ui.NewMemo(func() int {
		switch {
		case st.playing.Get():
			return 1
		case atEnd():
			return 2
		}
		return 0
	})
	disabled := func() bool { return !st.interactive() }
	ui.Row().Style(s.Width(s.Fill), s.Height(timelineHeight), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
		ui.DynamicOn(icon.Get, func(kind int) {
			svg, label := icons.Play, st.spec.Labels.Play
			switch kind {
			case 1:
				svg, label = icons.Pause, st.spec.Labels.Pause
			case 2:
				svg, label = icons.RotateCcw, st.spec.Labels.Replay
			}
			action.IconButton(action.IconSpec{
				Key: st.spec.Key + "-play", Icon: svg, Label: func() string { return label },
				Size: theme.HeightMD, IconSize: 14, Tone: action.IconToneSubtle, StaticIcon: true,
				Disabled: disabled, OnClick: st.togglePlay,
			})
		})
		track := ui.SliderBase(st.time, 0, dur).Key(st.spec.Key+"-time").
			Style(s.Grow(1), s.MinWidth(0), s.Height(theme.HeightSM), s.Cursor(theme.ControlCursor())).
			Label(func() string { return st.spec.Labels.Timeline }).Disabled(disabled)
		theme.RepaintOn(track, st.pal)
		first := true
		ui.Watch(st.time.Get, func(float64, float64) {
			if first {
				first = false
				return
			}
			track.Repaint()
		})
		track.Draw(func(p *ui.Painter, r ui.Rect) {
			pal := st.pal.Peek()
			const knob = float32(5)
			w := max(1, r.W-2*knob)
			at := w * float32(max(0, min(1, st.time.Peek()/dur)))
			cy := r.Y + r.H/2
			p.Fill(ui.Rect{X: r.X + knob, Y: cy - 1.5, W: w, H: 3}, pal.Line, 1.5)
			p.Fill(ui.Rect{X: r.X + knob, Y: cy - 1.5, W: at, H: 3}, pal.InkMuted, 1.5)
			p.Fill(ui.Rect{X: r.X + at, Y: cy - knob, W: 2 * knob, H: 2 * knob}, pal.InkMuted, knob)
		})
		ui.Text(func() string {
			return strconv.FormatFloat(st.time.Get(), 'f', 1, 64) + " s"
		}).Style(s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(s.Palette.TextMuted), s.MinWidth(32), s.NoShrink(true))
	})
}
