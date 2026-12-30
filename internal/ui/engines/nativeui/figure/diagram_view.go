// diagram_view.go 渲染架构图与流程图：点模块看说明并点亮上下游，流程图可以沿连线一步步往下走。
package figure

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// DiagramLabels 是架构图与流程图自带控件的文案。
type DiagramLabels struct {
	Hint, Back, Next, Restart string
}

// WithDefaults 用中性英文缺省文案补齐空白项，供脱离宿主语言包的渲染使用。
func (l DiagramLabels) WithDefaults() DiagramLabels {
	return DiagramLabels{
		Hint:    cmp.Or(l.Hint, "Click a block to see what it does and what it connects to"),
		Back:    cmp.Or(l.Back, "Back"),
		Next:    cmp.Or(l.Next, "Next"),
		Restart: cmp.Or(l.Restart, "Start over"),
	}
}

// DiagramSpec 描述图的数据来源；Spot 为停留位置：普通图是选中的模块 id，步骤图是走过的模块 id 逐行相连。
type DiagramSpec struct {
	Key         string
	Diagram     func() Diagram
	Label       func() string
	Labels      DiagramLabels
	Interactive func() bool
	Spot        func() string
	SetSpot     func(string)
	Press       PressFunc
	Arriving    func() bool // 内容是否正在生成
	Unfinished  func() bool // 图还没写完；除时序图外，连线与位置都没定
}

const (
	trailSep      = "\n"
	blockPadX     = float32(14)
	blockPadY     = float32(9)
	blockMinWidth = float32(56)
	blockRadius   = float32(9)
	diskHeight    = float32(5) // 数据类模块顶部椭圆的半高
	pointInset    = float32(10)
	linkWidth     = float32(1.4)
	linkHead      = float32(7)
	loopRadius    = float32(9)
	dimLit        = float32(0.34)
	pendingLit    = float32(0.85)
	sideNote      = float32(250) // 说明放在图右侧所需的最小宽度
	litDuration   = 160 * time.Millisecond
	walkDuration  = 360 * time.Millisecond
	noteMaxHeight = float32(160)
	draftGap      = float32(12)
	draftKey      = "\x03draft"
	linkTextMax   = float32(132) // 连线名称超过它就折行
)

// blockWidths 是逐档收窄的模块最大宽度，窗口变窄时先换行，再改为从上往下。
var blockWidths = []float32{168, 128, 112, 100, 88, 76}

// chart 持有一张图挂载期间的排版与动画，仅在主线程访问。
type chart struct {
	spec  DiagramSpec
	d     Diagram
	pal   ui.Reader[theme.Palette]
	shape func(text string, st s.Attr, width float32) *ui.TextLayout
	fit   *ui.Memo[*fitted]
	draft *fitted // 没写完时的临时排法
	el    ui.Element
	lit   []*ui.Animated // 每个模块的清晰程度
	hot   []*ui.Animated // 每个模块的强调程度
	walk  *ui.Animated   // 步骤图里最新一段连线画出的比例
	hover int
	shown *float32                // 画布此刻的高度
	rise  func() float32          // 成图出现的进度，说明与按钮随它淡入
	flow  *Flow                   // 只有正在生成的图才有
	tall  func(h float32) float32 // 把目标高度换成此刻的高度，生成完时从草稿的高度过渡过来
}

// fitted 是某一宽度下的排版结果。
type fitted struct {
	plan
	texts  []*ui.TextLayout
	scale  float32
	left   float32
	canvas float32   // 画布宽度
	beside bool      // 说明放在图的右侧
	labels []ui.Rect // 各条连线名称的位置，首次绘制时算好
}

// DiagramView 渲染一张架构图或流程图；生成过程中先把写出的模块依次排开，写完后再滑到各自的位置并画出连线。
func DiagramView(spec DiagramSpec) ui.Element {
	root := ui.Column().Key(spec.Key).Style(s.Width(s.Fill), s.Gap(theme.Space12))
	size := root.Size()
	width := ui.NewMemo(func() float32 { return size.Get().Width })
	flow, shown := NewFlow(spec.Arriving), float32(0) // shown 是画布此刻的高度，重建后从它接着变化
	root.Children(func() {
		ui.DynamicOn(func() string {
			open, d := flow != nil && spec.Unfinished != nil && spec.Unfinished(), spec.Diagram()
			if open && !d.Sequence {
				return draftKey
			}
			return strconv.FormatBool(open) + d.fingerprint()
		}, func(key string) {
			c := &chart{spec: spec, pal: theme.Reader(), shape: ui.Current().ShapeText, hover: -1, flow: flow, shown: &shown}
			if key == draftKey {
				c.mountDraft(width.Get)
				return
			}
			if c.d = ui.Untrack(spec.Diagram); len(c.d.Blocks) == 0 {
				return
			}
			from := shown
			rise := Rise(from > 0 && flow != nil && spec.Arriving())
			c.rise = rise
			c.tall = func(h float32) float32 { return theme.Lerp(from, h, rise()) }
			d := c.d
			if d.Sequence {
				c.mountSequence(width.Get)
				return
			}
			c.fit = ui.NewMemo(func() *fitted { return c.fitTo(width.Get()) })
			c.animate()
			ui.Box().Style(s.Width(s.Fill), s.Gap(theme.Space12), s.Dynamic(func() s.Attr {
				if c.fit.Get().beside {
					return s.Of(s.Direction(s.Horizontal), s.Gap(theme.Space32), s.Align(s.Center))
				}
				return s.Direction(s.Vertical)
			})).Children(func() {
				c.mountCanvas()
				c.mountNote(width.Get)
			})
		})
	})
	return root
}

// mountDraft 把已经写出的模块从左到右排开，放不下就换行；先出现的模块不会因为后来的而挪动。
func (c *chart) mountDraft(width func() float32) {
	rows := ui.NewMemo(func() *chart {
		cur := &chart{d: c.spec.Diagram(), shape: c.shape}
		return cur.lineUp(width())
	})
	settled := func() bool { return !c.spec.Arriving() }
	tall := theme.AnimateToOrJump(func() float32 { return rows.Get().draft.h }, ui.Animation{Duration: flowMove, Ease: ui.EaseOut}, settled)
	c.el = ui.Box().Key(c.spec.Key+"-draft").Style(s.Width(s.Fill), s.Height(tall.Get))
	theme.RepaintOn(c.el, c.pal)
	first := true
	ui.Watch(rows.Get, func(*chart, *chart) {
		if first {
			first = false
			return
		}
		c.el.Repaint()
	})
	c.el.Draw(func(p *ui.Painter, r ui.Rect) {
		*c.shown = r.H
		cur, pal := rows.Peek(), c.pal.Peek()
		c.flow.Paint(p, func() {
			p.Transform(ui.Translation(r.X, r.Y), func() {
				for i, box := range c.glide(cur.d.Blocks, cur.draft) {
					look := blockLook{lit: 1, show: c.flow.Grown(cur.d.Blocks[i].ID, 0, 0)}
					paintBlock(p, pal, cur.d.Blocks[i], cur.draft.texts[i], box, look)
				}
			})
		})
	})
}

// lineUp 算出草稿阶段各模块的位置。
func (c *chart) lineUp(width float32) *chart {
	c.draft = &fitted{scale: 1}
	if width <= 0 {
		return c
	}
	sizes, texts := c.blockSizes(blockWidths[0])
	c.draft.texts = texts
	x, y := float32(0), float32(0)
	for _, z := range sizes {
		if x > 0 && x+z.w > width {
			x, y = 0, y+z.h+draftGap
		}
		c.draft.boxes = append(c.draft.boxes, ui.Rect{X: x, Y: y, W: z.w, H: z.h})
		x += z.w + draftGap
		c.draft.h = y + z.h
	}
	return c
}

// glide 返回各模块此刻该画在哪里（排版坐标）；位置改变时从正在显示的地方滑过去。
func (c *chart) glide(blocks []Block, f *fitted) []ui.Rect {
	if c.flow == nil {
		return f.boxes
	}
	out := make([]ui.Rect, len(f.boxes))
	for i, b := range f.boxes {
		// 草稿与成图的排版坐标不同，按画布上的位置移动再换算回来。
		at := [4]float32{f.left + b.X*f.scale, b.Y * f.scale, b.W * f.scale, b.H * f.scale}
		for k, v := range at {
			at[k] = float32(c.flow.Steer(blocks[i].ID, k, float64(v), float64(v)))
		}
		out[i] = ui.Rect{X: (at[0] - f.left) / f.scale, Y: at[1] / f.scale, W: at[2] / f.scale, H: at[3] / f.scale}
	}
	return out
}

func (d Diagram) fingerprint() string {
	var b strings.Builder
	b.WriteString(strconv.FormatBool(d.Down) + strconv.FormatBool(d.Steps) + strconv.FormatBool(d.Sequence))
	for _, n := range d.Blocks {
		b.WriteString("\x00" + strings.Join([]string{n.ID, n.Label, n.Note, n.Group, n.Kind, n.Color}, "\x01"))
	}
	for _, l := range d.Links {
		b.WriteString("\x02" + strconv.Itoa(l.From) + ">" + strconv.Itoa(l.To) + l.Label + "\x01" + l.Note + strconv.FormatBool(l.Dash))
	}
	return b.String()
}

func blockTextStyle() s.Attr {
	return s.Of(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.LineHeight(1.35))
}

func linkTextStyle() s.Attr { return s.Of(s.FontSize(theme.FontCaption), s.LineHeight(1.3)) }

func (c *chart) labelWidth(text string) float32 { return c.linkText(text).Width }

// linkText 排好连线名称；太长时折成长短接近的几行，不把整张图撑宽。
func (c *chart) linkText(text string) *ui.TextLayout {
	st := linkTextStyle()
	lay := c.shape(text, st, 0)
	if lay.Width <= linkTextMax {
		return lay
	}
	return c.evenly(text, st, linkTextMax)
}

// labelSizes 返回各条连线名称连同左右留白的大小；没有名称时宽度为 0。
func (c *chart) labelSizes() []size {
	out := make([]size, len(c.d.Links))
	for i, l := range c.d.Links {
		if l.Label != "" {
			lay := c.linkText(l.Label)
			out[i] = size{w: lay.Width + 8, h: lay.Height}
		}
	}
	return out
}

// longestWord 返回文字中最长一个西文单词的宽度，折行时不能比它更窄，否则单词会从中间断开。
func (c *chart) longestWord(text string, st s.Attr) float32 {
	widest := float32(0)
	for _, word := range strings.FieldsFunc(text, func(r rune) bool { return r >= 0x2E80 || unicode.IsSpace(r) }) {
		widest = max(widest, c.shape(word, st, 0).Width)
	}
	return widest + 1
}

// blockSizes 按文字量出每个模块的大小；同一张图里高度一致，看起来更整齐。
func (c *chart) blockSizes(maxWidth float32) ([]size, []*ui.TextLayout) {
	sizes := make([]size, len(c.d.Blocks))
	texts := make([]*ui.TextLayout, len(c.d.Blocks))
	tall := float32(0)
	for i, b := range c.d.Blocks {
		pad := 2 * blockPadX
		if b.shape() == shapeChoice {
			pad += 2 * pointInset
		}
		lay := c.shape(b.Label, blockTextStyle(), 0)
		if lay.Width > maxWidth-pad {
			lay = c.evenly(b.Label, blockTextStyle(), max(24, maxWidth-pad))
		}
		texts[i] = lay
		sizes[i] = size{w: max(blockMinWidth, lay.Width+pad), h: lay.Height + 2*blockPadY}
		if b.shape() == shapeData {
			sizes[i].h += diskHeight * 2
		}
		tall = max(tall, sizes[i].h)
	}
	for i := range sizes {
		sizes[i].h = tall
	}
	return sizes, texts
}

// evenly 按给定宽度折行，再在行数不变的前提下收窄，让各行长短接近，不把最后一个字单独甩到下一行。
// 框架的 ShapeText 不处理对齐，这里逐行居中；返回的是副本，不改动框架缓存的排版。
func (c *chart) evenly(text string, st s.Attr, box float32) *ui.TextLayout {
	word := c.longestWord(text, st)
	box = max(box, word)
	best := c.shape(text, st, box)
	// 越窄行数只增不减，因此可以折半查找仍不多折一行的最窄宽度。
	low := max(word, box/2)
	for lo, hi := 1, int((box-low)/2); lo <= hi; {
		mid := (lo + hi) / 2
		next := box - 2*float32(mid)
		if lay := c.shape(text, st, next); lay.Height > best.Height || lay.Width > next {
			hi = mid - 1
		} else {
			best, lo = lay, mid+1
		}
	}
	out := *best
	out.Lines = slices.Clone(best.Lines)
	for i := range out.Lines {
		line := &out.Lines[i]
		shift := (out.Width-line.Width)/2 - line.X
		line.X += shift
		line.Glyphs = slices.Clone(line.Glyphs)
		for k := range line.Glyphs {
			line.Glyphs[k].X += shift
		}
	}
	return &out
}

// fitTo 选出放得进给定宽度的排法：优先从左往右，其次从上往下，仍放不下时整体缩小。
func (c *chart) fitTo(width float32) *fitted {
	if width <= 0 {
		return &fitted{scale: 1}
	}
	directions := []bool{false, true}
	if c.d.Down || c.d.banded() {
		directions = []bool{true}
	}
	var last *fitted
	for _, down := range directions {
		for _, maxWidth := range blockWidths {
			sizes, texts := c.blockSizes(maxWidth)
			f := &fitted{plan: c.d.arrange(sizes, down, width, c.labelWidth), texts: texts, scale: 1}
			last = f
			if f.w <= width {
				f.canvas = width
				// 竖长的图占不满宽度，把说明放到右侧，看图时不用上下来回找。
				if down && !c.d.banded() && c.explains() && width-f.w >= sideNote+theme.Space32 {
					f.beside, f.canvas = true, max(f.w, min(width/2, width-sideNote-theme.Space32))
				}
				f.left = (f.canvas - f.w) / 2
				return f
			}
		}
	}
	last.scale, last.canvas = width/last.w, width
	return last
}

// explains 报告这张图是否需要说明区。
func (c *chart) explains() bool {
	return c.d.Steps || slices.ContainsFunc(c.d.Blocks, func(b Block) bool { return b.Note != "" })
}

func (c *chart) trail() []string {
	spot := c.spec.Spot()
	if spot == "" {
		return nil
	}
	return strings.Split(spot, trailSep)
}

// current 返回当前选中的模块下标；步骤图没有走动时停在起点，普通图没有选中时为 -1。
func (c *chart) current() int {
	if c.d.Steps {
		walked := c.walked()
		return walked[len(walked)-1]
	}
	if trail := c.trail(); len(trail) > 0 {
		return c.d.Find(trail[len(trail)-1])
	}
	return -1
}

// walked 返回步骤图里依次走过的模块下标，至少包含起点。
func (c *chart) walked() []int {
	var out []int
	for _, id := range c.trail() {
		if at := c.d.Find(id); at >= 0 {
			out = append(out, at)
		}
	}
	if len(out) == 0 {
		return []int{c.d.Start()}
	}
	return out
}

func (c *chart) blockLit(i int) float32 {
	if c.d.Steps {
		if slices.Contains(c.walked(), i) {
			return 1
		}
		return pendingLit
	}
	at := c.current()
	if at < 0 || at == i || slices.ContainsFunc(c.d.Links, func(l Link) bool {
		return (l.From == at && l.To == i) || (l.To == at && l.From == i)
	}) {
		return 1
	}
	return dimLit
}

func (c *chart) animate() {
	reduced := theme.ReducedOf(c.pal)
	soft := ui.Animation{Duration: litDuration, Ease: ui.EaseOut, NonMotion: true}
	c.lit, c.hot = make([]*ui.Animated, len(c.d.Blocks)), make([]*ui.Animated, len(c.d.Blocks))
	for i := range c.d.Blocks {
		c.lit[i] = theme.AnimateToOrJump(func() float32 { return c.blockLit(i) }, soft, reduced)
		c.hot[i] = theme.AnimateToOrJump(func() float32 {
			if c.current() == i {
				return 1
			}
			return 0
		}, soft, reduced)
	}
	c.walk = ui.NewAnimated(1, ui.Animation{Duration: walkDuration, Ease: ui.EaseInOut})
}

func (c *chart) interactive() bool { return c.spec.Interactive != nil && c.spec.Interactive() }

func (c *chart) setSpot(spot string) {
	if c.spec.SetSpot != nil {
		c.spec.SetSpot(spot)
	}
}

// press 处理点击模块：普通图选中或取消；步骤图沿连线前进，点走过的模块则退回到那里。
func (c *chart) press(i int) {
	if !c.d.Steps {
		if ui.Untrack(c.current) == i {
			c.setSpot("")
			return
		}
		c.setSpot(c.d.Blocks[i].ID)
		return
	}
	trail := ui.Untrack(c.walked)
	if at := slices.Index(trail, i); at >= 0 {
		c.setTrail(trail[:at+1])
		return
	}
	c.advance(i)
}

func (c *chart) setTrail(trail []int) {
	if len(trail) == 1 && trail[0] == c.d.Start() {
		c.setSpot("")
		return
	}
	ids := make([]string, len(trail))
	for i, at := range trail {
		ids[i] = c.d.Blocks[at].ID
	}
	c.setSpot(strings.Join(ids, trailSep))
}

func (c *chart) advance(to int) {
	trail := ui.Untrack(c.walked)
	if !ui.Untrack(theme.ReducedOf(c.pal)) {
		c.walk.Jump(0)
		c.walk.Animate(1, ui.Animation{Duration: walkDuration, Ease: ui.EaseInOut})
	}
	c.setTrail(append(slices.Clone(trail), to))
}

func (c *chart) mountCanvas() {
	c.el = ui.Box().Key(c.spec.Key+"-canvas").Style(s.Width(func() float32 { return c.fit.Get().canvas }), s.NoShrink(true), s.Height(func() float32 {
		f := c.fit.Get()
		return c.tall(f.h * f.scale)
	})).Role(ui.RoleGroup)
	if c.spec.Label != nil {
		c.el.Label(c.spec.Label)
	}
	theme.RepaintOn(c.el, c.pal)
	first := true
	ui.Watch(func() float32 {
		sum := c.walk.Get()
		for i := range c.lit {
			sum += c.lit[i].Get()*float32(i+2) + c.hot[i].Get()*float32(i+3)*0.37
		}
		return sum
	}, func(float32, float32) {
		if first {
			first = false
			return
		}
		c.el.Repaint()
	})
	c.el.Draw(func(p *ui.Painter, r ui.Rect) { c.draw(p, r) })
	c.el.Children(func() {
		for i, b := range c.d.Blocks {
			box := func() ui.Rect {
				f := c.fit.Get()
				if i >= len(f.boxes) {
					return ui.Rect{}
				}
				b := f.boxes[i]
				return ui.Rect{X: f.left + b.X*f.scale, Y: b.Y * f.scale, W: b.W * f.scale, H: b.H * f.scale}
			}
			c.spec.Press(PressArea{
				Key:      c.spec.Key + "-node-" + b.ID,
				Label:    func() string { return b.Label },
				Radius:   blockRadius,
				Disabled: func() bool { return !c.interactive() },
				OnClick:  func() { c.press(i) },
				OnHover: func(in bool) {
					if in {
						c.hover = i
					} else if c.hover == i {
						c.hover = -1
					}
					c.el.Repaint()
				},
				Style: []s.Attr{
					s.Position(s.Absolute),
					s.Left(func() float32 { return box().X }), s.Top(func() float32 { return box().Y }),
					s.Width(func() float32 { return box().W }), s.Height(func() float32 { return box().H }),
				},
			})
		}
	})
}

// mountNote 在图下方或右侧显示当前模块的说明；高度按最长的一条预留，切换模块时下方内容不动。
func (c *chart) mountNote(width func() float32) {
	if !c.explains() {
		return
	}
	noteStyle := s.Of(s.FontSize(theme.FontBody), s.LineHeight(1.6))
	reserve := ui.NewMemo(func() float32 {
		w, tall := width(), float32(0)
		if f := c.fit.Get(); f.beside {
			w -= f.canvas + theme.Space32
		}
		for _, b := range c.d.Blocks {
			if w > 0 && b.Note != "" {
				tall = max(tall, c.shape(b.Note, noteStyle, w).Height)
			}
		}
		return min(noteMaxHeight, tall+theme.Space24)
	})
	at := ui.NewMemo(c.current)
	side := ui.Column().Style(ui.LiveOpacity(c.rise), s.Gap(theme.Space12), s.MinWidth(0), s.Dynamic(func() s.Attr {
		if c.fit.Get().beside {
			return s.Of(s.Grow(1), s.Basis(0))
		}
		return s.Width(s.Fill)
	}))
	side.Children(func() {
		c.note(at.Get, reserve.Get, noteStyle)
		if c.d.Steps {
			c.mountSteps(at.Get)
		}
	})
}

func (c *chart) note(at func() int, reserve func() float32, noteStyle s.Attr) {
	ui.Column().Key(c.spec.Key+"-note").Style(s.Width(s.Fill), s.MinHeight(reserve)).Children(func() {
		settle(c.pal, at, func(i int) {
			if i < 0 {
				ui.Text(c.spec.Labels.Hint).Style(s.FontSize(theme.FontSmall), s.LineHeight(1.6), s.TextColor(s.Palette.TextMuted))
				return
			}
			b := c.d.Blocks[i]
			ui.Text(b.Label).Style(s.FontSize(theme.FontTitle), s.LineHeight(1.4), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Text), s.MinWidth(0))
			if b.Note != "" {
				ui.Text(b.Note).Style(noteStyle, s.TextColor(s.Palette.Text), s.MinWidth(0)).Selectable()
			}
		})
	})
}

// mountSteps 渲染步骤图的前进与后退；遇到分岔时把每条去路列成一个按钮，由用户选走哪边。
func (c *chart) mountSteps(at func() int) {
	locked := func() bool { return !c.interactive() }
	atStart := func() bool { return len(c.walked()) <= 1 }
	ui.Row().Key(c.spec.Key+"-steps").Style(s.Width(s.Fill), s.MinHeight(theme.HeightLG), s.Gap(theme.Space8), s.Align(s.Center), s.Wrap(true)).Children(func() {
		action.IconButton(action.IconSpec{
			Key: c.spec.Key + "-back", Icon: icons.ArrowLeft, Label: func() string { return c.spec.Labels.Back },
			Size: theme.HeightMD, IconSize: 14, Tone: action.IconToneSubtle, StaticIcon: true,
			Disabled: func() bool { return locked() || atStart() },
			OnClick: func() {
				if trail := ui.Untrack(c.walked); len(trail) > 1 {
					c.setTrail(trail[:len(trail)-1])
				}
			},
		})
		ui.DynamicOn(at, func(i int) {
			outs := c.d.Out(i)
			if len(outs) == 0 {
				c.stepButton("-restart", c.spec.Labels.Restart, func() { c.setSpot("") })
				return
			}
			for k, l := range outs {
				link := c.d.Links[l]
				label := c.spec.Labels.Next
				if len(outs) > 1 {
					if label = link.Label; label == "" {
						label = c.d.Blocks[link.To].Label
					}
				}
				c.stepButton("-next-"+strconv.Itoa(k), label, func() { c.advance(link.To) })
			}
		})
	})
}

func (c *chart) stepButton(suffix, label string, click func()) {
	action.Button(action.ButtonSpec{
		Key: c.spec.Key + suffix, Label: func() string { return label }, Tone: action.ToneOutline, Size: action.SizeMD,
		Disabled: func() bool { return !c.interactive() }, OnClick: click,
	})
}
