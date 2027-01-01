// segmented_bar.go 提供多色胶囊分段条原子组件，用于上下文窗口多来源用量可视化。
package display

import (
	s "github.com/egoist/mygo/style"
)

// BarSegment 描述多色分段条中的单个数据段。
type BarSegment struct {
	Key     string
	Value   float32
	Color   s.Color
	Opacity float32 // 0 表示默认不透明 (1.0)；(0, 1] 用于悬停聚焦时压暗非目标段
}

type laidBarSegment struct {
	key string
	pct float32
	col s.Color
}

type laidBarRect struct {
	key string
	x   float32
	w   float32
	col s.Color
}

// computeLaidBarSegments 计算各非零段占比，对极小段施加 0.8% 可见下限，并在总和超 100% 时按比例二次归一化防溢出。
func computeLaidBarSegments(total float32, segments []BarSegment, fallback s.Color) []laidBarSegment {
	var sum float32
	for _, seg := range segments {
		if seg.Value > 0 {
			sum += seg.Value
		}
	}
	if total < sum {
		total = sum
	}
	if total <= 0 {
		return nil
	}
	laid := make([]laidBarSegment, 0, len(segments))
	var sumPct float32
	for _, seg := range segments {
		if seg.Value <= 0 {
			continue
		}
		pct := (seg.Value / total) * 100
		if pct < 0.8 {
			pct = 0.8
		}
		col := seg.Color
		if !col.IsSet() || col.A == 0 {
			col = fallback
		}
		if seg.Opacity > 0 && seg.Opacity < 1 {
			col = col.Alpha(float32(col.A) / 255 * seg.Opacity)
		}
		laid = append(laid, laidBarSegment{key: seg.Key, pct: pct, col: col})
		sumPct += pct
	}
	if sumPct > 100 {
		scale := 100 / sumPct
		for i := range laid {
			laid[i].pct *= scale
		}
	}
	return laid
}

// layoutBarPixels 将百分比段与可选段间缝隙映射为像素矩形，保证总宽绝不超出容器且相邻段保留清晰间隔。
func layoutBarPixels(width float32, gap float32, laid []laidBarSegment) []laidBarRect {
	if width <= 0 || len(laid) == 0 {
		return nil
	}
	if gap < 0 || len(laid) == 1 {
		gap = 0
	}
	totalGaps := gap * float32(len(laid)-1)
	if totalGaps >= width*0.4 {
		gap = (width * 0.4) / float32(len(laid)-1)
		totalGaps = gap * float32(len(laid)-1)
	}
	avail := width - totalGaps
	if avail <= 0 {
		return nil
	}
	const minSegPx float32 = 4
	widths := make([]float32, len(laid))
	var sumW float32
	for i, seg := range laid {
		w := width * (seg.pct / 100)
		if w < minSegPx {
			w = minSegPx
		}
		widths[i] = w
		sumW += w
	}
	if sumW > avail {
		scale := avail / sumW
		for i := range widths {
			widths[i] *= scale
		}
	}
	rects := make([]laidBarRect, len(laid))
	var x float32
	for i, seg := range laid {
		rects[i] = laidBarRect{key: seg.key, x: x, w: widths[i], col: seg.col}
		x += widths[i] + gap
	}
	return rects
}

// HitTestSegmentedBar 根据分段条局部横坐标 x 返回命中的段 Key；落在右侧未占用空白轨时返回 ("", false)。
func HitTestSegmentedBar(width, gap, total float32, segments []BarSegment, x float32) (string, bool) {
	if width <= 0 || x < 0 || x > width {
		return "", false
	}
	laid := computeLaidBarSegments(total, segments, s.Color{})
	rects := layoutBarPixels(width, gap, laid)
	for i, r := range rects {
		right := r.x + r.w
		if i+1 < len(rects) {
			right += gap * 0.5
		}
		left := r.x
		if i > 0 {
			left -= gap * 0.5
		}
		if x >= left && x <= right {
			return r.key, true
		}
	}
	return "", false
}
