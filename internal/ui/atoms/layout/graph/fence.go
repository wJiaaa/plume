// fence.go 让分组的外框只圈住自己的成员：把「谁必须在谁后面、至少隔多远」记成一张没有回路的图，再据此排开位置。
package graph

import (
	"math"
	"slices"
)

// fence 要求 to 至少排在 from 之后 gap 处。
type fence struct {
	to  int
	gap float32
}

// fences 的点是全部格子，后面接着每个分组外框的两条边；order 是从前到后的次序。
type fences struct {
	after, before [][]fence
	order         []int
}

// lowSide、highSide 返回分组外框两条边在 fences 里的编号。
func (a *arranger) lowSide(g int) int  { return len(a.cells) + 2*g }
func (a *arranger) highSide(g int) int { return len(a.cells) + 2*g + 1 }

// buildFences 沿每一层走一遍，进出分组时经过它外框的两条边。
// 每个分组在它跨过的每一层都有格子，并排的分组在各层的先后又一致，所以拼起来不会有回路。
func (a *arranger) buildFences() {
	n := len(a.cells) + 2*len(a.g.Groups)
	a.fences = fences{after: make([][]fence, n), before: make([][]fence, n)}
	join := func(from, to int, gap float32) {
		a.fences.after[from] = append(a.fences.after[from], fence{to, gap})
		a.fences.before[to] = append(a.fences.before[to], fence{from, gap})
	}
	for _, row := range a.rows {
		inside := 0
		for i, c := range row {
			cur := a.cells[c]
			top := a.common(inside, cur.group)
			from, reach := -1, float32(0)
			if i > 0 {
				from, reach = row[i-1], a.cells[row[i-1]].high
			}
			for ; inside != top; inside = a.g.Groups[inside].Parent {
				join(from, a.highSide(inside), reach+a.far[inside])
				from, reach = a.highSide(inside), 0
			}
			var enter []int
			for g := cur.group; g != top; g = a.g.Groups[g].Parent {
				enter = append(enter, g)
			}
			gap := a.air()
			if len(enter) == 0 && from == row[max(0, i-1)] {
				gap = a.beside(from, c)
			}
			for _, g := range slices.Backward(enter) {
				if from >= 0 {
					join(from, a.lowSide(g), reach+gap)
				}
				from, reach, gap = a.lowSide(g), 0, a.near[g]
				inside = g
			}
			if from >= 0 {
				join(from, c, reach+gap+cur.low)
			}
		}
		for from, reach := row[len(row)-1], a.cells[row[len(row)-1]].high; inside != 0; inside = a.g.Groups[inside].Parent {
			join(from, a.highSide(inside), reach+a.far[inside])
			from, reach = a.highSide(inside), 0
		}
	}
	waiting := make([]int, n)
	for i, list := range a.fences.before {
		if waiting[i] = len(list); waiting[i] == 0 {
			a.fences.order = append(a.fences.order, i)
		}
	}
	for k := 0; k < len(a.fences.order); k++ {
		for _, f := range a.fences.after[a.fences.order[k]] {
			if waiting[f.to]--; waiting[f.to] == 0 {
				a.fences.order = append(a.fences.order, f.to)
			}
		}
	}
}

// fenceIn 把越界的格子推回去：先全部往后推一遍，再全部往前推一遍，取两者正中。
// 两遍各自都满足全部间距，它们的平均也满足，而本来就合适的格子不会动。
func (a *arranger) fenceIn() {
	if !a.grouped() {
		return
	}
	n := len(a.fences.after)
	back, ahead := make([]float64, n), make([]float64, n)
	for i := range n {
		back[i], ahead[i] = math.Inf(-1), math.Inf(1)
		if i < len(a.cells) {
			back[i], ahead[i] = float64(a.cells[i].pos), float64(a.cells[i].pos)
		}
	}
	for _, i := range a.fences.order {
		for _, f := range a.fences.after[i] {
			back[f.to] = max(back[f.to], back[i]+float64(f.gap))
		}
	}
	for _, i := range slices.Backward(a.fences.order) {
		for _, f := range a.fences.after[i] {
			ahead[i] = min(ahead[i], ahead[f.to]-float64(f.gap))
		}
	}
	for i := range a.cells {
		a.cells[i].pos = float32((back[i] + ahead[i]) / 2)
	}
}

// borders 返回每个分组外框此刻的两条边，刚好包住里面的格子和里层的分组；第一项是整张图。
func (a *arranger) borders() (low, high []float32) {
	low, high = make([]float32, len(a.g.Groups)), make([]float32, len(a.g.Groups))
	for g := range low {
		low[g], high[g] = float32(math.Inf(1)), float32(math.Inf(-1))
	}
	for _, c := range a.cells {
		low[c.group], high[c.group] = min(low[c.group], c.pos-c.low), max(high[c.group], c.pos+c.high)
	}
	for g := len(low) - 1; g > 0; g-- { // 里层的分组排在外层后面，倒着算才能先有里层
		if a.first[g] > a.last[g] {
			continue
		}
		low[g], high[g] = low[g]-a.near[g], high[g]+a.far[g]
		parent := a.g.Groups[g].Parent
		low[parent], high[parent] = min(low[parent], low[g]), max(high[parent], high[g])
	}
	return low, high
}

// slack 用来问一格还能挪多远；它记住某一刻各分组外框的两条边，以及外框再往外能让到哪里，格子动过就要重新取。
type slack struct {
	a          *arranger
	low, high  []float32
	back, fore map[int]float32
}

func (a *arranger) slack() slack {
	s := slack{a: a, back: map[int]float32{}, fore: map[int]float32{}}
	if a.grouped() {
		s.low, s.high = a.borders()
	}
	return s
}

// room 返回别的格子都不动时，一格能挪动的范围。自己所在的分组跟着它变宽，到碰到外面的东西为止。
func (s slack) room(c int) (lo, hi float32) { return s.least(c), s.most(c) }

func (s slack) least(i int) float32 {
	if at, ok := s.back[i]; ok {
		return at
	}
	lo := float32(math.Inf(-1))
	for _, f := range s.a.fences.before[i] {
		at := float32(0)
		switch side := f.to - len(s.a.cells); {
		case side < 0:
			at = s.a.cells[f.to].pos
		case side%2 == 1:
			at = s.high[side/2]
		default:
			at = s.least(f.to)
		}
		lo = max(lo, at+f.gap)
	}
	if i >= len(s.a.cells) {
		s.back[i] = lo
	}
	return lo
}

func (s slack) most(i int) float32 {
	if at, ok := s.fore[i]; ok {
		return at
	}
	hi := float32(math.Inf(1))
	for _, f := range s.a.fences.after[i] {
		at := float32(0)
		switch side := f.to - len(s.a.cells); {
		case side < 0:
			at = s.a.cells[f.to].pos
		case side%2 == 0:
			at = s.low[side/2]
		default:
			at = s.most(f.to)
		}
		hi = min(hi, at-f.gap)
	}
	if i >= len(s.a.cells) {
		s.fore[i] = hi
	}
	return hi
}
