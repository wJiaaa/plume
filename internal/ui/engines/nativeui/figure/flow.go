// flow.go 管画面怎么动起来、怎么停下来：边生成边到达的图依次画出来，坐标、位置和数值变化时平滑移过去，写完的图没有 Flow、直接是成品；
// 播放中的图在这里推进时刻，一直在动的画面没人理时慢慢停住，指针移上来、回到眼前或换了内容再接着动。
package figure

import (
	"maps"
	"math"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	scales "github.com/egoist/mygo/ui/chart"

	"plume/internal/ui/atoms/layout/graph"
)

const (
	flowMove    = 320 * time.Millisecond // 移到新位置的时间
	flowDraw    = 460 * time.Millisecond // 画出一个图形的时间
	flowStagger = 80 * time.Millisecond  // 同时到达的图形依次开始，相隔这么久
	flowQueue   = 720 * time.Millisecond // 一次到达很多图形时，最多排这么久，其余一起开始
)

// 坐标系里各图形的记录名：画出进度，以及名称的横纵位置。
const (
	shapeBorn = "shape"
	labelX    = "label-x"
	labelY    = "label-y"
)

type flowKey struct {
	name string
	i    int
}

type drift struct {
	from, to, now float64
	start         time.Time
}

// Flow 记住一张图正在显示的位置与各图形画到哪里，跨重建保留；只在绘制时推进，离开可见区域就不再出帧。
// 空指针表示不需要过渡，所有取值直接是最终结果。
type Flow struct {
	live   func() bool // 内容是否还在到达；不在时新目标直接到位，拖动滑杆不会拖泥带水
	drifts map[flowKey]*drift
	born   map[flowKey]time.Time
	last   time.Time // 最近一个排队图形的开始时间
	begin  time.Time // 图自己排定先后时，从这一刻算起
	now    time.Time
	moving bool
}

// NewFlow 为正在生成的图建立过渡记录；内容已写完时返回空指针。
func NewFlow(live func() bool) *Flow {
	if live == nil || !ui.Untrack(live) {
		return nil
	}
	return &Flow{live: live, drifts: map[flowKey]*drift{}, born: map[flowKey]time.Time{}}
}

// arriving 报告内容是否还在到达。
func (f *Flow) arriving() bool { return f != nil && ui.Untrack(f.live) }

// Paint 包住一次绘制：先记下这一帧的时间，画完后若还有东西在动就请求下一帧。
func (f *Flow) Paint(p *ui.Painter, draw func()) {
	if f == nil {
		draw()
		return
	}
	f.now, f.moving = p.Now(), false
	draw()
	if f.moving {
		p.AnimationFrame()
	}
}

// Steer 返回名为 name 的第 i 个数此刻该显示多少；目标变了就从正在显示的值移过去，第一次出现时从 born 出发。
func (f *Flow) Steer(name string, i int, to, born float64) float64 {
	if f == nil || math.IsNaN(to) {
		return to
	}
	key := flowKey{name, i}
	d, known := f.drifts[key]
	if !known {
		d = &drift{from: born, to: to, now: born, start: f.now}
		if !ui.Untrack(f.live) || math.IsNaN(born) {
			d.from, d.now = to, to
		}
		f.drifts[key] = d
	}
	if d.to != to {
		d.from, d.to, d.start = d.now, to, f.now
		if !ui.Untrack(f.live) {
			d.from = to
		}
	}
	k := flowEase(f.now.Sub(d.start), flowMove)
	if d.from == to || k >= 1 {
		d.now = to
		return to
	}
	f.moving = true
	d.now = d.from + (to-d.from)*k
	return d.now
}

// Grown 返回名为 name 的第 i 个图形画出了多少（0–1）；同时到达的依次开始，wait 是第一个开始前另等的时间。
func (f *Flow) Grown(name string, i int, wait time.Duration) float32 {
	if f == nil {
		return 1
	}
	key := flowKey{name, i}
	start, known := f.born[key]
	if !known {
		start = f.now.Add(-flowDraw)
		if ui.Untrack(f.live) {
			start = f.now.Add(wait)
			if next := f.last.Add(flowStagger); next.After(start) {
				start = next
				if limit := f.now.Add(wait + flowQueue); start.After(limit) {
					start = limit
				}
			}
			f.last = start
		}
		f.born[key] = start
	}
	k := flowEase(f.now.Sub(start), flowDraw)
	f.moving = f.moving || k < 1
	return float32(k)
}

// Cue 与 Grown 相同，但出现的先后由图自己排定：从首次调用算起，过 after 开始、历时 span 画完。已经画出的图形不再重画。
func (f *Flow) Cue(name string, i int, after, span time.Duration) float32 {
	if f == nil {
		return 1
	}
	if f.begin.IsZero() {
		f.begin = f.now
	}
	key := flowKey{name, i}
	start, known := f.born[key]
	if !known {
		if start = f.begin.Add(after); !ui.Untrack(f.live) {
			start = f.now.Add(-span)
		}
		f.born[key] = start
	}
	k := flowEase(f.now.Sub(start), span)
	f.moving = f.moving || k < 1
	return float32(k)
}

// follow 在画面换了一稿时把记录对到同一个图形上：中间补一条或删一条，其余图形不会被当成新的重画，名称也不会从别的图形那里滑过来。
func (f *Flow) follow(was, now []Shape) {
	if f == nil {
		return
	}
	// 接在末尾新来的图形不用动：它们本来就没有记录。
	pairs := slices.DeleteFunc(matchShapes(was, now), func(p [2]int) bool { return p[0] == p[1] || (p[0] < 0 && p[1] >= len(was)) })
	if len(pairs) == 0 {
		return
	}
	born, drifts := maps.Clone(f.born), maps.Clone(f.drifts)
	for _, pair := range pairs {
		carry(f.born, born, flowKey{shapeBorn, pair[1]}, flowKey{shapeBorn, pair[0]})
		for _, name := range []string{labelX, labelY} {
			carry(f.drifts, drifts, flowKey{name, pair[1] + 1}, flowKey{name, pair[0] + 1})
		}
	}
}

// carry 把旧记录里的一项放到新位置；旧记录里没有就清掉新位置上属于别人的那一项。
func carry[V any](into, old map[flowKey]V, to, from flowKey) {
	if v, known := old[from]; known {
		into[to] = v
	} else {
		delete(into, to)
	}
}

// matchShapes 为每个新图形找到上一稿里的同一个，返回（旧序号，新序号）；先找类别、名称和颜色都相同的，再按类别补齐，找不到的旧序号为 -1。
func matchShapes(was, now []Shape) [][2]int {
	used, pairs := make([]bool, len(was)), make([][2]int, len(now))
	for i := range pairs {
		pairs[i] = [2]int{-1, i}
	}
	for _, same := range []func(a, b Shape) bool{
		func(a, b Shape) bool { return a.Kind == b.Kind && a.Label == b.Label && a.Color == b.Color },
		func(a, b Shape) bool { return a.Kind == b.Kind },
	} {
		for i, sh := range now {
			if pairs[i][0] >= 0 {
				continue
			}
			if j := indexUnused(was, used, func(old Shape) bool { return same(old, sh) }); j >= 0 {
				pairs[i][0], used[j] = j, true
			}
		}
	}
	return pairs
}

func indexUnused(list []Shape, used []bool, match func(Shape) bool) int {
	for j, sh := range list {
		if !used[j] && match(sh) {
			return j
		}
	}
	return -1
}

// Present 把第一次绘制时已有的 n 个图形记为早已画好，由调用方自己的出场动画负责；此后新到的才逐个画出。
func (f *Flow) Present(name string, n int) {
	if f == nil {
		return
	}
	if _, known := f.born[flowKey{name, -1}]; known {
		return
	}
	for i := -1; i < n; i++ {
		f.born[flowKey{name, i}] = f.now.Add(-flowDraw)
	}
}

// Trace 返回折线各点此刻的横纵位置；新到的点从上一个点的位置长出来，原有的点滑到新位置。
func (f *Flow) Trace(xs []float32, rows [][]float32) ([]float32, [][]float32) {
	if f == nil {
		return xs, rows
	}
	first := len(f.drifts) == 0
	slide := func(row int, vals []float32) []float32 {
		out := make([]float32, len(vals))
		for i, v := range vals {
			born := v
			if i > 0 && !first {
				born = out[i-1]
			}
			out[i] = float32(f.Steer("trace", row<<16|i, float64(v), float64(born)))
		}
		return out
	}
	lines := make([][]float32, len(rows))
	for r, vals := range rows {
		lines[r] = slide(r+1, vals)
	}
	return slide(0, xs), lines
}

// Sectors 返回饼图各扇区此刻的起止角度；新的一块从末尾展开，原有的让出位置。
func (f *Flow) Sectors(list []scales.Slice) []scales.Slice {
	if f == nil {
		return list
	}
	first := len(f.drifts) == 0
	out := slices.Clone(list)
	for i := range out {
		from, to := 2*math.Pi, 2*math.Pi
		if first {
			from, to = out[i].Start, out[i].End
		}
		out[i].Start, out[i].End = f.Steer("sector", 2*i, out[i].Start, from), f.Steer("sector", 2*i+1, out[i].End, to)
	}
	return out
}

func flowEase(elapsed, span time.Duration) float64 {
	u := max(0, min(1, elapsed.Seconds()/span.Seconds()))
	return 1 - math.Pow(1-u, 3)
}

// Clock 返回一个从挂载起计时的响应式时钟，走到 until 停下；play 为假时一直停在 until，按它算的进度都已走完。
func Clock(play bool, until time.Duration) func() time.Duration {
	if !play {
		return func() time.Duration { return until }
	}
	at := ui.NewSignal(time.Duration(0))
	var elapsed time.Duration
	loop := ui.OnFrame(func(fr ui.Frame) bool {
		elapsed = min(until, elapsed+max(0, fr.Delta))
		at.Set(elapsed)
		return elapsed < until
	})
	ui.OnCleanup(loop.Stop)
	return at.Get
}

// faded 把颜色按显示程度混向底色；不用透明度，交叠处不会出现深色斑点。
func faded(bg, c s.Color, show float32) s.Color {
	if show >= 1 {
		return c
	}
	return bg.Mix(c, max(0, show))
}

// 刚写完的架构图与流程图从起点开始一层层画：模块直接出现在最终位置，连线随即画到下一层。
const (
	paceBeat  = 170 * time.Millisecond  // 相邻两层先后相隔
	paceLimit = 1200 * time.Millisecond // 层数很多时压缩间隔，整张图不超过这么久
	paceBlock = 260 * time.Millisecond  // 一个模块淡入的时间
	paceLead  = 90 * time.Millisecond   // 模块开始出现后，过这么久才从它画出连线
)

// pace 是一张图各部分出现的先后；layers 为各模块所在的层。
type pace struct {
	beat   time.Duration
	last   int
	layers []int
}

// newPace 按连线分出的层排定先后；分层与模块大小和窗口宽度无关，挂载时就能定下。
func newPace(d Diagram) pace {
	p := pace{beat: paceBeat, layers: graph.Layers(d.graph(nil, nil))}
	for _, layer := range p.layers {
		p.last = max(p.last, layer)
	}
	if p.last > 0 {
		p.beat = min(p.beat, paceLimit/time.Duration(p.last))
	}
	return p
}

// layer 返回第 n 层开始出现的时刻。
func (p pace) layer(n int) time.Duration { return time.Duration(n) * p.beat }

// link 返回一条连线何时开始画、画多久；跨的层越多画得越久，线到时下一个模块正好出现。
func (p pace) link(l Link) (after, span time.Duration) {
	from, to := p.layers[l.From], p.layers[l.To]
	return p.layer(from) + paceLead, time.Duration(max(1, to-from, from-to))*p.beat + paceLead
}

// unrolled 返回画布长到了几成；比模块出现得稍快一点，既装得下已画出的部分，下方也不会先空出一大截。
func unrolled(elapsed, span time.Duration) float32 {
	u := max(0, min(1, float32(elapsed)/float32(span)))
	return u * (2 - u)
}

// total 返回最后一层画完的时刻。
func (p pace) total() time.Duration { return p.layer(p.last) + paceBlock }

const (
	lullAfter = 20 * time.Second // 没人理多久后开始放慢
	lullFade  = 2.0              // 从正常速度慢到停住用的秒数
	lullWake  = 0.5              // 从停住恢复到正常速度用的秒数
	lullCreep = 0.4              // 停在这一刻不好看时，用这个速度先走过去
	lullStir  = 0.01             // 刚叫醒时的起步速度；不为 0 才不会被接连的指针移动反复叫醒
	loopBeat  = time.Second / 30 // 循环播放的画面每秒最多 30 帧
)

// lull 记着多久没人理这个画面，仅在主线程使用；零值表示刚出现、正常在动。
// 要停是因为窗口连续 2 秒没有新帧才会归还显存，画面一直小动就永远等不到。
type lull struct {
	since time.Time
	poked bool
	pace  float64
}

// poke 记下一次互动：指针移动、滚回眼前、换了内容；返回画面是不是刚被它从停住中叫醒，要由调用方重新开始画。
// 指针搁着不动不算互动，否则鼠标停在上面就永远停不下来。
func (l *lull) poke() (woke bool) {
	l.poked = true
	if woke = l.resting(); woke {
		l.pace = lullStir
	}
	return woke
}

// advance 推进 dt 秒并返回画面时钟此刻走多快：1 为正常，0 为已停住、不用再画。
// calm 为假表示停在这一刻不好看，会慢慢走过去再停。
func (l *lull) advance(now time.Time, dt float64, calm bool) float64 {
	if l.since.IsZero() {
		l.since, l.pace = now, 1
	}
	if l.poked {
		l.since, l.poked = now, false
	}
	switch {
	case now.Sub(l.since) < lullAfter:
		l.pace = min(1, l.pace+dt/lullWake)
	case calm:
		l.pace = max(0, l.pace-dt/lullFade)
	default:
		l.pace = max(lullCreep, l.pace-dt/lullFade)
	}
	return l.pace * l.pace * (3 - 2*l.pace)
}

// resting 报告画面是否已经停住。
func (l *lull) resting() bool { return !l.since.IsZero() && l.pace == 0 }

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
	st.lull = lull{}
	st.run()
}

func (st *stage) stopTimers() {
	if st.playLoop != nil {
		st.playLoop.Stop()
		st.playLoop = nil
	}
	if st.cancelBeat != nil {
		st.cancelBeat()
		st.cancelBeat = nil
	}
}

// run 推进播放；画布滚出可见区域时停下，回来后从停下的时刻继续。
// 只放一遍的画面按屏幕刷新率走；循环的画面可能一直放下去，每秒最多 30 帧，没人理一阵后慢慢停住。
func (st *stage) run() {
	st.stopTimers()
	st.playGen++
	gen := st.playGen
	loop := st.prog != nil && st.prog.Loop
	step := st.playStep(gen, loop)
	if !loop {
		st.playLoop = ui.OnFrame(func(f ui.Frame) bool { return step(f.Delta.Seconds()) })
		return
	}
	c := ui.Current()
	last := c.Now()
	var beat func()
	beat = func() {
		st.cancelBeat = nil
		if gen != st.playGen || !st.el.Valid() {
			return
		}
		now := c.Now()
		dt := now.Sub(last).Seconds()
		last = now
		if speed := st.lull.advance(now, dt, true); speed > 0 && step(dt*speed) && gen == st.playGen {
			st.cancelBeat = c.After(loopBeat, beat)
		}
	}
	st.cancelBeat = c.After(loopBeat, beat)
}

// playStep 返回把播放推进 dt 秒的函数；不该再往下放时返回 false。
func (st *stage) playStep(gen int, loop bool) func(dt float64) bool {
	clock := st.time.Peek()
	return func(dt float64) bool {
		if !st.el.Valid() || st.prog == nil || st.prog.Duration <= 0 {
			st.stop()
			return false
		}
		if gen != st.playGen || !st.playing.Peek() || st.inView == nil || !st.inView.Peek() {
			return false
		}
		// 播放中拖动时间轴即交还给用户，停在用户选定的时刻。
		if math.Abs(st.time.Peek()-clock) > 1e-9 {
			st.stop()
			return false
		}
		if st.prog.Loop != loop {
			st.run()
			return false
		}
		clock += max(0, dt)
		if clock >= st.prog.Duration {
			if !loop {
				st.time.Set(st.prog.Duration)
				st.stop()
				return false
			}
			clock = math.Mod(clock, st.prog.Duration)
		}
		st.time.Set(clock)
		return true
	}
}

// wake 记下一次互动；循环画面停住了就接着播。
func (st *stage) wake() {
	if st.lull.poke() && st.playing.Peek() {
		st.run()
	}
}

func (st *stage) stop() {
	st.stopTimers()
	st.playGen++
	st.playing.Set(false)
	if st.el.Valid() {
		st.el.Repaint()
	}
}
