// segmented_bar.go 提供多色胶囊分段条原子组件，用于上下文窗口多来源用量可视化。
package display

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// BarSegment 描述多色分段条中的单个数据段。
type BarSegment struct {
	Key   string
	Value float32
	Color ui.Color
}

// SegmentedBarSpec 定义多色分段条的尺寸、总量与段落列表。
type SegmentedBarSpec struct {
	Key      string
	Height   float32
	Total    float32
	Segments []BarSegment
}

type laidBarSegment struct {
	key string
	pct float32
	col ui.Color
}

// computeLaidBarSegments 计算各非零段占比，对极小段施加 0.8% 可见下限，并在总和超 100% 时按比例二次归一化防溢出。
func computeLaidBarSegments(total float32, segments []BarSegment, fallback ui.Color) []laidBarSegment {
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
		if col.A == 0 {
			col = fallback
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

// SegmentedBar 渲染一条带圆角裁切的多色连续分段进度条（总和超限时自动归一化防溢出）。
func SegmentedBar(c *ui.Context, p theme.Palette, spec SegmentedBarSpec) ui.Element {
	h := spec.Height
	if h <= 0 {
		h = 6
	}
	r := h / 2
	bar := ui.Row(c.Key(spec.Key)).FillWidth().Height(h).Radius(r).Background(p.Ink.Alpha(0.08)).Clip()
	laid := computeLaidBarSegments(spec.Total, spec.Segments, p.Accent)
	if len(laid) == 0 {
		return bar
	}
	bar.Children(func() {
		for _, seg := range laid {
			ui.Box(c.Key(spec.Key + "-" + seg.key)).WidthPercent(seg.pct).Height(h).Shrink(0).Background(seg.col)
		}
	})
	return bar
}
