// place.go 把排好次序与对齐的格子换算成坐标，算出每层的起点、分组外框和横带。
package graph

import "slices"

// frame 是换算坐标用的尺子：每一层从哪里开始、有多厚，以及层内方向整体挪了多少。
type frame struct {
	start, deep []float32
	shift       float32
}

// point 把层内方向与推进方向的位置换成坐标。
func (a *arranger) point(cross, main float32) [2]float32 {
	if a.opt.Down {
		return [2]float32{cross, main}
	}
	return [2]float32{main, cross}
}

func (a *arranger) rect(cross, main, wide, deep float32) Rect {
	if a.opt.Down {
		return Rect{X: cross, Y: main, W: wide, H: deep}
	}
	return Rect{X: main, Y: cross, W: deep, H: wide}
}

// sides 返回矩形在层内方向与推进方向上的起止。
func (a *arranger) sides(r Rect) (low, high, near, far float32) {
	if a.opt.Down {
		return r.X, r.X + r.W, r.Y, r.Y + r.H
	}
	return r.Y, r.Y + r.H, r.X, r.X + r.W
}

func (a *arranger) thick(node int) float32 {
	if a.opt.Down {
		return a.g.Nodes[node].H
	}
	return a.g.Nodes[node].W
}

func (a *arranger) place() Plan {
	low, high := a.borders()
	out := Plan{
		Boxes: make([]Rect, len(a.g.Nodes)), Groups: make([]Rect, len(a.g.Groups)),
		Routes: make([]Route, len(a.g.Links)), labels: make([]Size, len(a.g.Links)), Down: a.opt.Down,
	}
	for i, l := range a.g.Links {
		out.labels[i] = l.Label
	}
	if a.seat != nil {
		out.Pin = a.pinned - low[0]
	}
	lead, tail := a.groupPads()
	f := frame{shift: -low[0], deep: make([]float32, len(a.rows))}
	for i, l := range a.layer {
		f.deep[l] = max(f.deep[l], a.thick(i))
	}
	for range 2 { // 从左往右的图里标题沿推进方向写，框太短时加长后重排一次
		f.start = a.rowStarts(f.deep, lead, tail)
		a.placeBoxes(&out, f)
		if !a.placeGroups(&out, f, low, high, lead, tail) {
			break
		}
	}
	for _, list := range [][]Rect{out.Boxes, out.Groups} {
		for _, b := range list {
			out.W, out.H = max(out.W, b.X+b.W), max(out.H, b.Y+b.H)
		}
	}
	if a.g.Rows != nil {
		a.placeBands(&out, &f)
	}
	a.routeLinks(&out, f)
	return out
}

func (a *arranger) placeBoxes(out *Plan, f frame) {
	for i, r := range a.layer {
		c, deep := a.cells[i], a.thick(i)
		wide := a.wide(i) // 名称和自己连自己的线会多占两侧，不算在节点里
		out.Boxes[i] = a.rect(c.pos-wide/2+f.shift, f.start[r]+(f.deep[r]-deep)/2, wide, deep)
	}
}

// groupPads 返回每个分组在推进方向上的前后留白：前面可能要放标题。
func (a *arranger) groupPads() (lead, tail []float32) {
	lead, tail = make([]float32, len(a.g.Groups)), make([]float32, len(a.g.Groups))
	for g := 1; g < len(a.g.Groups); g++ {
		lead[g], tail[g] = a.g.Groups[g].Pad.Left, a.g.Groups[g].Pad.Right
		if a.opt.Down {
			lead[g], tail[g] = a.g.Groups[g].Pad.Top, a.g.Groups[g].Pad.Bottom
		}
	}
	return lead, tail
}

// rowStarts 返回每一层从哪里开始；有分组在两层之间结束或开始时，留出外框的位置。
func (a *arranger) rowStarts(deep, lead, tail []float32) []float32 {
	before, after := make([]float32, len(a.rows)), make([]float32, len(a.rows))
	for i, n := range a.g.Nodes {
		r, starts, ends := a.layer[i], float32(0), float32(0)
		for g := n.Group; g != 0; g = a.g.Groups[g].Parent {
			if a.first[g] == r {
				starts += lead[g]
			}
			if a.last[g] == r {
				ends += tail[g]
			}
		}
		before[r], after[r] = max(before[r], starts), max(after[r], ends)
	}
	start := make([]float32, len(a.rows))
	at := before[0]
	for r := range a.rows {
		if a.g.Rows != nil {
			at += a.opt.Band.Head
		}
		start[r] = at
		at += deep[r]
		switch {
		case a.g.Rows != nil:
			at += a.opt.Band.Pad + a.opt.Band.Gap
		case r+1 < len(a.rows):
			gap := a.gapAfter(r)
			if room := after[r] + before[r+1]; room > 0 {
				gap = max(gap, room+groupTail+gap-a.opt.LayerGap) // 名称要多占的地方照样留在外框之外
			}
			at += gap
		}
	}
	return start
}

// gapAfter 返回第 r 层之后的间距；横排时名称要横着放进间隔里，因此按最长的名称让位。
func (a *arranger) gapAfter(r int) float32 {
	gap := a.opt.LayerGap
	for i, l := range a.g.Links {
		w := a.ways[i]
		if w.kind != wayChain || l.Label.W <= 0 {
			continue
		}
		_, at := a.span(l.From) // 名称先看离起点最近的一段
		if w.step < 0 {
			at, _ = a.span(l.From)
			at--
		}
		if at != r {
			continue
		}
		if a.opt.Down {
			if a.seat == nil { // 图会长大时不为一个名称把下面全推开，原来的间距也放得下
				gap = max(gap, a.opt.LayerGap+labelRoom)
			}
		} else {
			gap = max(gap, l.Label.W+labelSide+2*a.opt.Stem)
		}
	}
	return gap
}

// placeGroups 定下分组外框，刚好包住里面的节点、过道和里层的分组；有框放不下标题时加长后侧的留白并返回真。
func (a *arranger) placeGroups(out *Plan, f frame, low, high, lead, tail []float32) (short bool) {
	type reach struct {
		near, far float32
		set       bool
	}
	depth := make([]reach, len(a.g.Groups))
	cover := func(g int, near, far float32) {
		if d := &depth[g]; d.set {
			d.near, d.far = min(d.near, near), max(d.far, far)
		} else {
			*d = reach{near, far, true}
		}
	}
	for i, n := range a.g.Nodes {
		_, _, near, far := a.sides(out.Boxes[i])
		cover(n.Group, near, far)
	}
	for g := len(a.g.Groups) - 1; g > 0; g-- {
		d := depth[g]
		if !d.set {
			continue
		}
		d.near, d.far = d.near-lead[g], d.far+tail[g]
		if more := a.g.Groups[g].MinW - (d.far - d.near); more > 0 && !a.opt.Down {
			tail[g] += more
			short = true
		}
		cover(a.g.Groups[g].Parent, d.near, d.far)
		out.Groups[g] = a.rect(low[g]+f.shift, d.near, high[g]-low[g], d.far-d.near)
	}
	return short
}

// placeBands 让横带铺满宽度，并把每层节点在带内居中。
func (a *arranger) placeBands(out *Plan, f *frame) {
	band, inner := a.opt.Band, out.W
	out.W = max(band.Width, inner+2*band.Pad)
	shift := (out.W - inner) / 2
	f.shift += shift
	for i := range out.Boxes {
		out.Boxes[i].X += shift
	}
	for r, deep := range f.deep {
		b := Rect{Y: f.start[r] - band.Head, W: out.W, H: band.Head + deep + band.Pad}
		out.Bands = append(out.Bands, b)
		out.H = max(out.H, b.Y+b.H)
	}
	out.Bands = slices.Clip(out.Bands)
}
