// diagram_draw.go 绘制架构图与流程图：分组横带、连线与箭头、各种形状的模块。
package figure

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// blockShape 是模块的外形。
type blockShape uint8

const (
	shapeBox blockShape = iota
	shapeChoice
	shapeData
	shapePill
	shapeOutside
)

func (b Block) shape() blockShape {
	switch strings.ToLower(strings.TrimSpace(b.Kind)) {
	case "decision", "choice", "if", "condition":
		return shapeChoice
	case "data", "database", "db", "store", "storage", "cache", "queue":
		return shapeData
	case "start", "end", "terminal", "user", "actor":
		return shapePill
	case "external", "outside", "third-party":
		return shapeOutside
	}
	return shapeBox
}

func (c *chart) draw(p *ui.Painter, r ui.Rect) {
	*c.shown = r.H
	f := c.fit.Peek()
	if len(f.boxes) != len(c.d.Blocks) {
		return
	}
	m := ui.Scaling(f.scale, f.scale).Then(ui.Translation(r.X+f.left, r.Y))
	c.flow.Paint(p, func() {
		p.Transform(m, func() {
			pal := c.pal.Peek()
			for i, b := range f.bands {
				show := c.flow.Cue("\x00band", i, c.pace.layer(i), paceBlock)
				p.Fill(b.rect, pal.Ink.Alpha(theme.Lerp(0.028, 0.045, pal.DarkMix)*show), theme.CornerRadius+2)
				lay := c.shape(b.label, s.Of(s.FontSize(theme.FontCaption)), 0)
				p.Text(lay, b.rect.X+bandPad, b.rect.Y+(bandHead-lay.Height)/2+2, pal.InkMuted.Alpha(show))
			}
			show := make([]float32, len(c.d.Blocks))
			for i, b := range c.d.Blocks {
				show[i] = c.flow.Cue(b.ID, 0, c.pace.layer(c.pace.layers[i]), paceBlock)
			}
			boxes := c.glide(c.d.Blocks, f)
			c.drawLinks(p, pal, f, boxes)
			for i, box := range boxes {
				paintBlock(p, pal, c.d.Blocks[i], f.texts[i], box, blockLook{
					lit: c.lit[i].Peek(), hot: c.hot[i].Peek(), show: show[i], hover: c.hover == i,
				})
			}
		})
	})
}

// linkState 返回连线的强调与清晰程度：选中模块的上下游，或步骤图里走过的线。
func (c *chart) linkState(i int) (hot, lit float32, newest bool) {
	l := c.d.Links[i]
	if c.d.Steps {
		trail := ui.Untrack(c.walked)
		for k := len(trail) - 1; k > 0; k-- {
			if trail[k-1] == l.From && trail[k] == l.To {
				return 1, 1, k == len(trail)-1
			}
		}
		return 0, min(c.lit[l.From].Peek(), 0.7), false
	}
	hot = max(c.hot[l.From].Peek(), c.hot[l.To].Peek())
	return hot, max(hot, min(c.lit[l.From].Peek(), c.lit[l.To].Peek(), c.idleLit())), false
}

// idleLit 在有选中模块时压低无关连线；两端都与选中模块相连、自身却无关的线也要变淡。
func (c *chart) idleLit() float32 {
	most := float32(0)
	for _, h := range c.hot {
		most = max(most, h.Peek())
	}
	return theme.Lerp(1, dimLit, most)
}

// drawLinks 画出全部连线与名称；boxes 是各模块此刻的位置，重新排版时连线两端跟着模块走，不会先到新位置等着。
func (c *chart) drawLinks(p *ui.Painter, pal theme.Palette, f *fitted, boxes []ui.Rect) {
	base := pal.Shell.Mix(pal.Ink, theme.Lerp(0.42, 0.5, pal.DarkMix))
	accent := ReadableOn(pal.Accent, pal.Shell, 3)
	order := make([]int, len(c.d.Links))
	for i := range order {
		order[i] = i
	}
	// 强调的线最后画，不被其他线压住。
	slices.SortStableFunc(order, func(a, b int) int {
		ha, _, _ := c.linkState(a)
		hb, _, _ := c.linkState(b)
		switch {
		case ha < hb:
			return -1
		case ha > hb:
			return 1
		}
		return 0
	})
	grown := make([]float32, len(c.d.Links))
	for i, l := range c.d.Links {
		after, span := c.pace.link(l)
		grown[i] = c.flow.Cue("\x00link", i, after, span)
	}
	routes, shifts := make([]route, len(f.routes)), make([][2]float32, len(f.routes))
	for i, l := range c.d.Links {
		from, to := offCenter(boxes[l.From], f.boxes[l.From]), offCenter(boxes[l.To], f.boxes[l.To])
		routes[i], shifts[i] = f.routes[i].follow(from, to), [2]float32{(from[0] + to[0]) / 2, (from[1] + to[1]) / 2}
	}
	pen := &canvas{p: p, pal: pal}
	for _, i := range order {
		hot, lit, newest := c.linkState(i)
		// 与底色混合而不用透明度，交叠处不会出现深色斑点。
		col := pal.Shell.Mix(base.Mix(accent, hot), lit)
		width := linkWidth + 0.5*hot
		if newest && c.walk.Peek() < 1 {
			f.strokeLink(pen, routes[i], linkWidth, pal.Shell.Mix(base, lit), 1, c.d.Links[i].Dash)
			f.strokeLink(pen, routes[i], width, col, c.walk.Peek(), c.d.Links[i].Dash)
			continue
		}
		f.strokeLink(pen, routes[i], width, col, grown[i], c.d.Links[i].Dash)
	}
	if f.labels == nil {
		f.labels = f.placeLabels(c.labelSizes(), f.left)
	}
	for i, l := range c.d.Links {
		show := 2*grown[i] - 1 // 线画过一半，名称才淡入
		if l.Label == "" || f.labels[i].W <= 0 || show <= 0 {
			continue
		}
		hot, lit, _ := c.linkState(i)
		lay := c.linkText(l.Label)
		spot := f.labels[i]
		spot.X, spot.Y = spot.X+shifts[i][0], spot.Y+shifts[i][1]
		p.Fill(spot, pal.Shell.Alpha(show), 4)
		p.Text(lay, spot.X+4, spot.Y, pal.Shell.Mix(pal.InkMuted.Mix(ReadableOn(pal.Accent, pal.Shell, 4.5), hot), max(lit, 0.45)).Alpha(show))
	}
}

// offCenter 返回 now 的中心离 rest 的中心多远；换算坐标留下的浮点误差不算，到位后与成品逐像素一致。
func offCenter(now, rest ui.Rect) [2]float32 {
	const still = 0.05
	a, b := now.Center(), rest.Center()
	off := [2]float32{a.X - b.X, a.Y - b.Y}
	if absf(off[0]) < still && absf(off[1]) < still {
		return [2]float32{}
	}
	return off
}

// follow 返回两端各自挪开 from 与 to 之后的连线，中间的转折点按先后次序过渡。
func (r route) follow(from, to [2]float32) route {
	if len(r.pts) < 2 || from == to && from == [2]float32{} {
		return r
	}
	pts := make([][2]float32, len(r.pts))
	for i, pt := range r.pts {
		k := float32(i) / float32(len(r.pts)-1)
		pts[i] = [2]float32{pt[0] + theme.Lerp(from[0], to[0], k), pt[1] + theme.Lerp(from[1], to[1], k)}
	}
	r.pts = pts
	return r
}

// strokeLink 画出连线的前 part 部分；画完整条时在末端加箭头。
func (p plan) strokeLink(pen *canvas, rt route, width float32, col s.Color, part float32, dash bool) {
	if len(rt.pts) < 2 {
		return
	}
	last, before := rt.pts[len(rt.pts)-1], rt.pts[len(rt.pts)-2]
	dx, dy := last[0]-before[0], last[1]-before[1]
	if !rt.loop && !rt.flat {
		if p.down {
			dx = 0
		} else {
			dy = 0
		}
	}
	length := max(absf(dx), absf(dy), 0.001)
	ux, uy := dx/length, dy/length
	end := [2]float32{last[0] - ux*linkHead*0.8, last[1] - uy*linkHead*0.8}
	path := &ui.Path{}
	path.MoveTo(rt.pts[0][0], rt.pts[0][1])
	switch {
	case rt.flat:
		path.LineTo(end[0], end[1])
	case rt.loop:
		roundCorner(path, rt.pts[0], rt.pts[1], rt.pts[2])
		roundCorner(path, rt.pts[1], rt.pts[2], end)
		path.LineTo(end[0], end[1])
	default:
		for k := 1; k < len(rt.pts); k++ {
			a, b := rt.pts[k-1], rt.pts[k]
			if k == len(rt.pts)-1 {
				b = end
			}
			c1, c2 := p.controls(a, b)
			path.CubeTo(c1[0], c1[1], c2[0], c2[1], b[0], b[1])
		}
	}
	path.Cap(ui.RoundCap).Join(ui.RoundJoin)
	if dash {
		path.Dash(0, 5, 4)
	}
	if part < 1 {
		if part > 0 {
			pen.p.StrokePath(path.Trim(0, part), width, col)
		}
		return
	}
	pen.p.StrokePath(path, width, col)
	pen.fillTriangle(last[0], last[1], ux, uy, linkHead+width, (linkHead+width)*0.86, col)
}

// roundCorner 从 a 走向 corner 再转向 b，拐角处用圆弧相接。
func roundCorner(path *ui.Path, a, corner, b [2]float32) {
	toward := func(from, to [2]float32) [2]float32 {
		dx, dy := to[0]-from[0], to[1]-from[1]
		length := max(absf(dx), absf(dy))
		if length < 0.001 {
			return from
		}
		k := min(loopRadius, length/2) / length
		return [2]float32{from[0] + dx*k, from[1] + dy*k}
	}
	in, out := toward(corner, a), toward(corner, b)
	path.LineTo(in[0], in[1])
	path.QuadTo(corner[0], corner[1], out[0], out[1])
}

// blockLook 是一个模块此刻的清晰、强调与出场程度，都在 0–1 之间。
type blockLook struct {
	lit, hot, show float32
	hover          bool
}

func paintBlock(p *ui.Painter, pal theme.Palette, b Block, lay *ui.TextLayout, r ui.Rect, look blockLook) {
	lit, hot := look.lit, look.hot
	accent := ReadableOn(pal.Accent, pal.Shell, 3)
	fill := pal.Shell.Mix(pal.Ink, theme.Lerp(0.0, 0.07, pal.DarkMix))
	edge := pal.Shell.Mix(pal.Ink, theme.Lerp(0.22, 0.28, pal.DarkMix))
	if b.Color != "" {
		tint := ReadableOn(namedColor(pal, b.Color), pal.Shell, 3)
		fill, edge = fill.Mix(tint, theme.Lerp(0.09, 0.14, pal.DarkMix)), pal.Shell.Mix(tint, 0.6)
	}
	if look.hover && hot < 1 {
		edge = edge.Mix(pal.Ink, 0.35)
	}
	fill, edge = fill.Mix(accent, 0.12*hot), edge.Mix(accent, hot)
	fill, edge = pal.Shell.Mix(fill, max(lit, 0.6)*look.show), pal.Shell.Mix(edge, lit*look.show)
	paintBlockShape(p, b.shape(), r, fill, edge, 1+0.5*hot)
	y := r.Y + (r.H-lay.Height)/2
	if b.shape() == shapeData {
		y += diskHeight
	}
	x := r.X + (r.W-lay.Width)/2
	p.Text(lay, x, y, pal.Shell.Mix(pal.Ink, max(lit, 0.42)*look.show))
}

func paintBlockShape(p *ui.Painter, shape blockShape, r ui.Rect, fill, edge s.Color, width float32) {
	switch shape {
	case shapePill:
		p.Fill(r, fill, r.H/2)
		p.Border(r, edge, width, r.H/2)
	case shapeOutside:
		p.Fill(r, fill, blockRadius)
		p.StrokeDashed(r, edge, blockRadius, width)
	case shapeChoice:
		path := &ui.Path{}
		mid, in := r.Y+r.H/2, pointInset+2
		path.MoveTo(r.X, mid).LineTo(r.X+in, r.Y).LineTo(r.X+r.W-in, r.Y).LineTo(r.X+r.W, mid).LineTo(r.X+r.W-in, r.Y+r.H).LineTo(r.X+in, r.Y+r.H).Close().Join(ui.RoundJoin)
		p.FillPath(path, fill)
		p.StrokePath(path, width, edge)
	case shapeData:
		paintDisk(p, r, fill, edge, width)
	default:
		p.Fill(r, fill, blockRadius)
		p.Border(r, edge, width, blockRadius)
	}
}

// paintDisk 画数据库常用的圆柱。
func paintDisk(p *ui.Painter, r ui.Rect, fill, edge s.Color, width float32) {
	const k = float32(0.5523) // 用三次曲线近似四分之一椭圆
	x0, x1, mid, rx := r.X+width/2, r.X+r.W-width/2, r.X+r.W/2, r.W/2-width/2
	top, bottom := r.Y+diskHeight+width/2, r.Y+r.H-diskHeight-width/2
	arc := func(path *ui.Path, y, bend float32) {
		path.CubeTo(x1, y+bend*k, mid+rx*k, y+bend, mid, y+bend)
		path.CubeTo(mid-rx*k, y+bend, x0, y+bend*k, x0, y)
	}
	body := &ui.Path{}
	body.MoveTo(x0, top)
	body.CubeTo(x0, top-diskHeight*k, mid-rx*k, top-diskHeight, mid, top-diskHeight)
	body.CubeTo(mid+rx*k, top-diskHeight, x1, top-diskHeight*k, x1, top)
	body.LineTo(x1, bottom)
	arc(body, bottom, diskHeight)
	body.Close()
	p.FillPath(body, fill)
	p.StrokePath(body, width, edge)
	lid := &ui.Path{}
	lid.MoveTo(x1, top)
	arc(lid, top, diskHeight)
	p.StrokePath(lid, width, edge)
}

// PressArea 描述图上一块可点的区域：Style 决定位置与底色，Children 为空时只承接点击与悬停。
type PressArea struct {
	Key      string
	Label    func() string
	Radius   float32
	Disabled func() bool
	Style    []s.Attr
	OnClick  func()
	OnHover  func(in bool)
	Children func()
}

// PressFunc 按 PressArea 建出一个可点控件。
type PressFunc func(PressArea) ui.Element
