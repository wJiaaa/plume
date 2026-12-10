package display

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestSegmentedBarAndDividerRowHeadless(t *testing.T) {
	p := theme.Compute(false, style.Color{}, 0.5)
	if p.Chart2.A == 0 || p.Chart3.A == 0 || p.Chart5.A == 0 {
		t.Fatal("theme.Compute 应初始化 Chart2/Chart3/Chart5 语义色")
	}
	mixed := theme.Mix(p, theme.Compute(true, style.Color{}, 0.5), 0.5)
	if mixed.Chart2.A == 0 || mixed.Chart3.A == 0 || mixed.Chart5.A == 0 {
		t.Fatal("theme.Mix 应连续插值 Chart2/Chart3/Chart5")
	}

	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12), style.Gap(10)).Children(func() {
			SegmentedBar(SegmentedBarSpec{
				Key:   "ctx-seg",
				Total: 100,
				Segments: []BarSegment{
					{Key: "sys", Value: 20, Color: p.Accent},
					{Key: "tools", Value: 30, Color: p.Chart2},
					{Key: "msg", Value: 25, Color: p.Chart3},
				},
			})
			DividerRow(DividerRowSpec{
				Key:    "div-cmp",
				Text:   func() string { return "上下文已压缩：20 条整理为 6 条" },
				Detail: "自动压缩完成",
			})
		})
	}, 480, 120)
	if !tester.HasText("上下文已压缩：20 条整理为 6 条") {
		t.Fatalf("DividerRow 文本未渲染：%q", tester.Texts())
	}
	assertCleanReactive(t, tester)
}

func TestSegmentedBarClampedTinySegmentsNeverOverflow100Pct(t *testing.T) {
	p := theme.Compute(false, style.Color{}, 0.5)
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
	tester := ui.NewTester(func() {
		ui.Box().Style(style.Width(200), style.Height(20)).Children(func() {
			SegmentedBar(SegmentedBarSpec{
				Key:      "ctx-overflow-guard",
				Height:   6,
				Gap:      1.5,
				Total:    1000,
				Segments: segs,
			})
		})
	}, 240, 40)
	tester.Frame()
	assertCleanReactive(t, tester)

	rects := layoutBarPixels(200, 1.5, laid)
	if len(rects) != len(laid) {
		t.Fatalf("期望生成 %d 个像素段，got=%d", len(laid), len(rects))
	}
	for i, r := range rects {
		if r.w <= 0 {
			t.Fatalf("第 %d 段宽度应为正数，got=%v", i, r.w)
		}
		if i > 0 && r.x < rects[i-1].x+rects[i-1].w+1.4 {
			t.Fatalf("相邻段间应保持清晰缝隙：prev=%+v cur=%+v", rects[i-1], r)
		}
	}
	last := rects[len(rects)-1]
	if last.x+last.w > 200.01 {
		t.Fatalf("带缝隙分段条总宽不得溢出容器 200px，got=%.2f", last.x+last.w)
	}

	// 验证分段命中测试与透明度压暗。
	hitSegs := []BarSegment{
		{Key: "messages", Value: 600, Color: p.Accent, Opacity: 1},
		{Key: "tools", Value: 200, Color: p.Violet, Opacity: 0.25},
	}
	if key, ok := HitTestSegmentedBar(200, 2, 1000, hitSegs, 50); !ok || key != "messages" {
		t.Fatalf("x=50 应命中 messages，got=%q ok=%v", key, ok)
	}
	if key, ok := HitTestSegmentedBar(200, 2, 1000, hitSegs, 140); !ok || key != "tools" {
		t.Fatalf("x=140 应命中 tools，got=%q ok=%v", key, ok)
	}
	if key, ok := HitTestSegmentedBar(200, 2, 1000, hitSegs, 190); ok || key != "" {
		t.Fatalf("落在未占用尾轨 x=190 不应命中已有段，got=%q ok=%v", key, ok)
	}
	dimmed := computeLaidBarSegments(1000, hitSegs, p.Accent)
	if len(dimmed) != 2 || dimmed[1].col.A >= dimmed[0].col.A {
		t.Fatalf("Opacity=0.25 段应比 Opacity=1 段明显压暗，got=%+v", dimmed)
	}
}
