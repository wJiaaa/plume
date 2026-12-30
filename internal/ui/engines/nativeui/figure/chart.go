// chart.go 定义柱状（并排、堆叠、横向、配折线的双轴）、散点与雷达图的数据，并负责挂载、悬停与选中。
package figure

import (
	"math"
	"slices"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// ChartKind 是画布图表的种类。
type ChartKind string

// 画布图表的全部种类。
const (
	ChartBars    ChartKind = "bar"
	ChartScatter ChartKind = "scatter"
	ChartRadar   ChartKind = "radar"
)

// Series 是一组数值；缺失的数据点为 NaN。Line 为真时在柱状图上画成折线，使用右侧刻度。
type Series struct {
	Name   string
	Values []float64
	Line   bool
}

// Dot 是散点图上的一个点；Group 为所属分组的下标。
type Dot struct {
	X, Y  float64
	Group int
	Name  string
}

// Chart 是一张图表的数据。
type Chart struct {
	Kind           ChartKind
	Labels         []string
	Series         []Series
	Stacked, Flat  bool // 堆叠；横向
	Unit, LineUnit string
	Max            float64   // 雷达图满分；0 表示按数据取整
	Lead           []float64 // 堆叠时每一条从哪里开始画，例如排期图的开始时间
	Marked         []int     // 要突出的柱子下标，例如正在比较的两个数
	Dots           []Dot
	XName, YName   string
}

// ChartSpec 描述如何挂载一张图表。
type ChartSpec struct {
	Key      string
	Height   float32
	Data     func() *Chart
	Label    func() string
	Format   func(v float64, unit string) string
	Selected func() int      // 已点选的下标，未点选为 -1
	Hover    *ui.Signal[int] // 悬停下标，与外部读数共用
	Commit   func(int)       // 点选；-1 为取消
	Enter    func(ui.Element) func() float32
	Flow     *Flow // 数据正在逐条到达时才有，跨重建沿用同一份
}

const (
	flatRowHeight  = float32(30)
	flatBarHeight  = float32(16)
	flatThinHeight = float32(11)
	longLabelWidth = float32(600) // 分类名称总宽超过它时改用横向柱，名称才放得下
	lineColor      = 3            // 双轴折线从暖色起，与柱子的冷色拉开
)

// UseFlat 报告分类名称是否过长、应改为横向排列；日期与序号类名称可以隔几个标一个，不必改。
func (c *Chart) UseFlat() bool {
	if c.Flat || c.Kind != ChartBars {
		return c.Flat
	}
	total, digits := float32(0), 0
	for _, l := range c.Labels {
		total += labelSpan(l) + 14
		if len(l) > 0 && unicode.IsDigit([]rune(l)[0]) {
			digits++
		}
	}
	hasLine := slices.ContainsFunc(c.Series, func(se Series) bool { return se.Line })
	return !hasLine && len(c.Labels) <= 16 && digits*2 < len(c.Labels) && total > longLabelWidth
}

func labelSpan(text string) float32 {
	w := float32(0)
	for _, r := range text {
		if r < 0x2E80 {
			w += 6.2
		} else {
			w += 11
		}
	}
	return w
}

// CanvasHeight 返回画布高度：横向柱随行数增高，其余用指定高度。
func (c *Chart) CanvasHeight(height float32) float32 {
	if c == nil {
		return height
	}
	if c.Kind == ChartRadar {
		return max(height, 250)
	}
	if !c.Flat {
		return height
	}
	return float32(len(c.Labels))*c.rowHeight() + 4
}

func (c *Chart) rowHeight() float32 {
	if n := len(c.Series); n > 1 && !c.Stacked {
		return float32(n)*(flatThinHeight+2) + 14
	}
	return flatRowHeight
}

// Scattered 报告是否为散点图：每个点自带悬停数值，标题旁不再列读数。
func (c *Chart) Scattered() bool { return c != nil && c.Kind == ChartScatter }

// LegendMark 返回第 i 组图例色块的色板序号与高度，折线用细条表示。
func (c *Chart) LegendMark(i int) (color int, high float32) {
	if c == nil {
		return i, 8
	}
	if i < len(c.Series) && c.Series[i].Line {
		return c.ColorIndex(i), 3
	}
	return c.ColorIndex(i), 8
}

// ColorIndex 返回第 i 组数据在图表色板中的序号，图例与图形共用。
func (c *Chart) ColorIndex(i int) int {
	if c == nil || i >= len(c.Series) || !c.Series[i].Line {
		return i
	}
	lines := 0
	for _, se := range c.Series[:i] {
		if se.Line {
			lines++
		}
	}
	return lineColor + lines*2
}

// Count 返回可悬停的项数。
func (c *Chart) Count() int {
	if c == nil {
		return 0
	}
	if c.Kind == ChartScatter {
		return len(c.Dots)
	}
	return len(c.Labels)
}

// chartStage 持有挂载期间的数据与最近一次排版，仅在主线程访问。
type chartStage struct {
	spec   ChartSpec
	pal    ui.Reader[theme.Palette]
	el     ui.Element
	data   *Chart
	spots  []ui.Rect // 各项的感应区，相对画布左上角
	active int       // 当前悬停或点选的下标
	hover  bool
}

// ChartView 挂载一张画布图表。
func ChartView(spec ChartSpec) ui.Element {
	st := &chartStage{spec: spec, pal: theme.Reader(), data: ui.Untrack(spec.Data)}
	st.sync(spec.Hover.Peek(), ui.Untrack(spec.Selected))
	st.el = ui.Box().Key(spec.Key).Style(s.Width(s.Fill), s.Height(st.data.CanvasHeight(spec.Height))).Role(ui.RoleImage).Label(spec.Label)
	theme.RepaintOn(st.el, st.pal)
	first := true
	ui.Watch(spec.Data, func(next, _ *Chart) {
		if first {
			first = false
			return
		}
		st.data = next
		st.el.Repaint()
	})
	firstActive := true
	ui.Watch(func() [2]int { return [2]int{spec.Hover.Get(), spec.Selected()} }, func(cur, _ [2]int) {
		if firstActive {
			firstActive = false
			return
		}
		st.sync(cur[0], cur[1])
		st.el.Repaint()
	})
	enter := spec.Enter(st.el)
	st.el.Draw(func(p *ui.Painter, rect ui.Rect) {
		if st.data == nil || rect.W <= 0 {
			return
		}
		d := &chartDraw{
			p: p, pal: st.pal.Peek(), c: st.data, rect: rect, prog: enter(), active: st.active, hover: st.hover, format: spec.Format, flow: spec.Flow,
		}
		d.colors = theme.ChartColors(d.pal)
		d.flow.Paint(p, func() {
			d.flow.Present("item", d.c.Count())
			d.draw()
		})
		st.spots = st.spots[:0]
		for _, r := range d.spots {
			st.spots = append(st.spots, ui.Rect{X: r.X - rect.X, Y: r.Y - rect.Y, W: r.W, H: r.H})
		}
	})
	st.bind()
	return st.el
}

func (st *chartStage) sync(hover, selected int) {
	st.active, st.hover = hover, hover >= 0
	if hover < 0 {
		st.active = selected
	}
}

// hit 返回指针所在的项；散点取最近的一个，雷达取方向最近的一条轴。
func (st *chartStage) hit(x, y float32) int {
	best, bestDist := -1, float32(math.MaxFloat32)
	for i, r := range st.spots {
		inside := x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H
		if !inside {
			continue
		}
		dx, dy := x-r.X-r.W/2, y-r.Y-r.H/2
		if dist := dx*dx + dy*dy; dist < bestDist {
			best, bestDist = i, dist
		}
	}
	return best
}

func (st *chartStage) bind() {
	hover := st.spec.Hover
	set := func(i int) {
		if hover.Peek() != i {
			hover.Set(i)
		}
	}
	toggle := func(i int) {
		set(-1)
		if ui.Untrack(st.spec.Selected) == i {
			i = -1
		}
		st.spec.Commit(i)
	}
	st.el.Focusable().OnPointer(func(e ui.PointerEvent) {
		i := st.hit(e.X, e.Y)
		touch := e.Pointer == ui.PointerTouch
		switch {
		case e.Kind == ui.PointerMove && !touch:
			set(i)
		case i < 0:
		case e.Kind == ui.PointerPress && !touch && e.Button == 0, e.Kind == ui.PointerRelease && touch:
			toggle(i)
		}
	}).OnHover(func(in bool) {
		if !in {
			set(-1)
		}
	}).OnKey(func(k ui.KeyEvent) bool {
		if st.data == nil {
			return false
		}
		n := st.data.Count()
		if n == 0 {
			return false
		}
		cur := ui.Untrack(st.spec.Selected)
		if cur < 0 {
			cur = n - 1
		}
		switch k.Key {
		case ui.KeyLeft, ui.KeyUp:
			cur = max(0, cur-1)
		case ui.KeyRight, ui.KeyDown:
			cur = min(n-1, cur+1)
		case ui.KeyHome:
			cur = 0
		case ui.KeyEnd:
			cur = n - 1
		default:
			return false
		}
		set(-1)
		st.spec.Commit(cur)
		return true
	})
}
