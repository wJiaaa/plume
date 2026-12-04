package display

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestSegmentedBarAndDividerRowHeadless(t *testing.T) {
	p := theme.Compute(false, ui.Color{}, 0.5)
	if p.Chart2.A == 0 || p.Chart3.A == 0 || p.Chart5.A == 0 {
		t.Fatal("theme.Compute 应初始化 Chart2/Chart3/Chart5 语义色")
	}
	mixed := theme.Mix(p, theme.Compute(true, ui.Color{}, 0.5), 0.5)
	if mixed.Chart2.A == 0 || mixed.Chart3.A == 0 || mixed.Chart5.A == 0 {
		t.Fatal("theme.Mix 应连续插值 Chart2/Chart3/Chart5")
	}

	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Padding(12).Gap(10).Children(func() {
			SegmentedBar(c, p, SegmentedBarSpec{
				Key:   "ctx-seg",
				Total: 100,
				Segments: []BarSegment{
					{Key: "sys", Value: 20, Color: p.Accent},
					{Key: "tools", Value: 30, Color: p.Chart2},
					{Key: "msg", Value: 25, Color: p.Chart3},
				},
			})
			DividerRow(c, p, DividerRowSpec{
				Key:    "div-cmp",
				Text:   "上下文已压缩：20 条整理为 6 条",
				Detail: "自动压缩完成",
			})
		})
	}, 480, 120)
	if !tester.HasText("上下文已压缩：20 条整理为 6 条") {
		t.Fatalf("DividerRow 文本未渲染：%q", tester.Texts())
	}
}

func TestSegmentedBarClampedTinySegmentsNeverOverflow100Pct(t *testing.T) {
	p := theme.Compute(false, ui.Color{}, 0.5)
	// 1 个 99.5% 大段 + 5 个极小 0.05% 段（钳位 0.8% 后原始和 103.5% > 100%，需经二次归一化不溢出容器）。
	segs := []BarSegment{
		{Key: "big", Value: 995, Color: p.Accent},
		{Key: "t1", Value: 0.5, Color: p.Violet},
		{Key: "t2", Value: 0.5, Color: p.Chart2},
		{Key: "t3", Value: 0.5, Color: p.Chart3},
		{Key: "t4", Value: 0.5, Color: p.Chart5},
		{Key: "t5", Value: 0.5, Color: p.InkMuted},
	}
	laid := computeLaidBarSegments(1000, segs, p.Accent)
	if len(laid) != len(segs) {
		t.Fatalf("期望保留全部 %d 个非零段，got=%d", len(segs), len(laid))
	}
	var sumPct float32
	for _, s := range laid {
		if s.pct <= 0 {
			t.Fatalf("极小段 %q 归一化后仍应保持正宽度，got=%v", s.key, s.pct)
		}
		sumPct += s.pct
	}
	if sumPct > 100.001 {
		t.Fatalf("钳位后的多极小段经二次归一化后总宽不得超过 100%%，got=%v", sumPct)
	}
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Width(200).Height(20).Children(func() {
			SegmentedBar(c, p, SegmentedBarSpec{
				Key:      "ctx-overflow-guard",
				Height:   6,
				Total:    1000,
				Segments: segs,
			})
		})
	}, 240, 40)
	tester.Frame()
}
