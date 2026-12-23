// effort_footer_test.go 验证共享内联 4 格信号柱与浮层底部 25×3 点阵分档滑杆的量化点击、刻度直选与零脏信号契约。
package overlay

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestBuildEffortFooterAndInlineBars(t *testing.T) {
	if got := EffortInlineBarLitCount(0, 5, true); got != 0 {
		t.Fatalf("EffortInlineBarLitCount(off) = %d, want 0", got)
	}
	if got := EffortInlineBarLitCount(0, 5, false); got != 1 {
		t.Fatalf("EffortInlineBarLitCount(first non-off) = %d, want 1", got)
	}
	if got := EffortInlineBarLitCount(4, 5, false); got != 4 {
		t.Fatalf("EffortInlineBarLitCount(max) = %d, want 4", got)
	}

	curSig := ui.NewSignal(2)
	var pickedID string
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	palSig := ui.NewSignal(p)

	stops := []EffortStop{
		{ID: "low", Label: func() string { return "低" }},
		{ID: "medium", Label: func() string { return "中" }},
		{ID: "high", Label: func() string { return "高" }},
		{ID: "xhigh", Label: func() string { return "超高" }},
		{ID: "max", Label: func() string { return "最高" }},
	}

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		pal := theme.Reader()
		ui.Column().Style(s.Width(380), s.Padding(12), s.Gap(8)).Children(func() {
			InlineEffortBars(
				pal,
				func() int { return EffortInlineBarLitCount(curSig.Get(), len(stops), false) },
				func() bool { return curSig.Get() == len(stops)-1 },
			)
			BuildEffortFooter(EffortFooterSpec{
				Key:          "shared-effort",
				Title:        func() string { return "推理强度" },
				SliderLabel:  func() string { return "调整推理强度" },
				Stops:        stops,
				CurrentIndex: curSig.Get,
				Reduced:      func() bool { return true },
				OnSelect: func(idx int, id string) {
					pickedID = id
					curSig.Set(idx)
				},
			})
		})
	}, 420, 220)
	defer tt.Close()

	tt.Frame()
	if err := tt.Click("最高"); err != nil {
		t.Fatalf("直点刻度「最高」失败：%v", err)
	}
	tt.Frame()
	if pickedID != "max" || curSig.Peek() != 4 {
		t.Fatalf("直点「最高」后应切至 max(4)，got id=%q idx=%d", pickedID, curSig.Peek())
	}

	sliderRect, ok := tt.Find("调整推理强度")
	if !ok {
		t.Fatalf("未找到推理强度滑杆，texts=%q", tt.Texts())
	}
	targetX := sliderRect.X + effortSliderInsetX + 0.24*(sliderRect.W-effortSliderInsetX*2)
	tt.ClickAt(ui.Point{X: targetX, Y: sliderRect.Y + sliderRect.H/2})
	tt.Frame()
	if pickedID != "medium" || curSig.Peek() != 1 {
		t.Fatalf("点击轨道 0.24 处应量化落定 medium(1)，got id=%q idx=%d", pickedID, curSig.Peek())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if s := tt.StaticEffects(); len(s) > 0 {
		t.Fatalf("unexpected static effects: %v", s)
	}
}
