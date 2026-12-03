package layout

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestLayoutComponentsRenderAndInteract(t *testing.T) {
	p := theme.Compute(false, ui.Hex("#339cff"), 0.5)
	toggled := false
	prefW := float32(260)
	var st EdgeResizerState
	scrollSt := ui.ScrollState{MaxY: 200, Y: 40}

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Box(c.Key("host")).Fill().Children(func() {
			SplitPaneToggle(c, p, "split-btn", "切换侧栏", "展开或收起", true, false, true, func() {
				toggled = true
			})
			EdgeResizer(c, &st, EdgeResizerSpec{
				Key:          "edge-resizer",
				Label:        "调整宽度",
				Enabled:      true,
				CurWidth:     prefW,
				MinWidth:     200,
				MaxWidth:     400,
				DefaultWidth: 248,
				PrefWidth:    &prefW,
				LeftX:        func(w float32) float32 { return w },
			})
			VerticalScrollThumb(c, p, "vthumb", &scrollSt, 300, true, true)
		})
	}, 600, 400)
	tester.Frame()

	if err := tester.Click("切换侧栏"); err != nil {
		t.Fatalf("点击分栏开关按钮失败：%v", err)
	}
	if !toggled {
		t.Fatal("点击分栏开关按钮未触发 onClick")
	}

	if sb := ScrollbarStyle(p); sb.ThumbWidth != 4 || sb.TrackWidth != 8 {
		t.Fatalf("标准滚动条尺寸异常：%+v", sb)
	}
	if sb := SubtleScrollbarStyle(p, 0); sb.TrackWidth != 8 {
		t.Fatalf("轻滚动条默认轨道宽度异常：%+v", sb)
	}
	if g := EdgeFadeGradient(p.Shell, 180); len(g.Stops) != 8 {
		t.Fatalf("边缘渐隐梯度段数应为 8，实际 %d", len(g.Stops))
	}
	if m := VerticalFadeMask(0.1, 0.1); len(m.Stops) != 10 {
		t.Fatalf("双向羽化遮罩停靠点数应为 10，实际 %d", len(m.Stops))
	}
	if g := EdgeFadeGradient(p.Shell, 90); g.Angle != 90 || len(g.Stops) != 8 {
		t.Fatalf("水平渐隐梯度异常：angle=%v stops=%d", g.Angle, len(g.Stops))
	}
}
