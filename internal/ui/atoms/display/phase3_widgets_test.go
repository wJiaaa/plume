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
