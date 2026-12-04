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

// SegmentedBar 渲染一条带圆角裁切的多色连续分段进度条（总和超限时自动归一化防溢出）。
func SegmentedBar(c *ui.Context, p theme.Palette, spec SegmentedBarSpec) ui.Element {
	h := spec.Height
	if h <= 0 {
		h = 6
	}
	r := h / 2
	total := spec.Total
	var sum float32
	for _, seg := range spec.Segments {
		if seg.Value > 0 {
			sum += seg.Value
		}
	}
	if total < sum {
		total = sum
	}
	bar := ui.Row(c.Key(spec.Key)).FillWidth().Height(h).Radius(r).Background(p.Ink.Alpha(0.08)).Clip()
	if total <= 0 {
		return bar
	}
	bar.Children(func() {
		for _, seg := range spec.Segments {
			if seg.Value <= 0 {
				continue
			}
			pct := (seg.Value / total) * 100
			if pct < 0.8 {
				pct = 0.8
			}
			col := seg.Color
			if col.A == 0 {
				col = p.Accent
			}
			ui.Box(c.Key(spec.Key + "-" + seg.Key)).WidthPercent(pct).Height(h).Background(col)
		}
	})
	return bar
}
