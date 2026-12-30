// chart_nil_test.go 校验 nil Chart 接收者安全返回及 ChartView 在空数据下的键盘交互防护。
package figure

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestNilChartCountAndHeightAreSafe(t *testing.T) {
	var c *Chart
	if got := c.Count(); got != 0 {
		t.Fatalf("(*Chart)(nil).Count() = %d, want 0", got)
	}
	if got := c.CanvasHeight(180); got != 180 {
		t.Fatalf("(*Chart)(nil).CanvasHeight(180) = %v, want 180", got)
	}
	if got := c.ColorIndex(2); got != 2 {
		t.Fatalf("(*Chart)(nil).ColorIndex(2) = %d, want 2", got)
	}
}

func TestChartViewKeyInputHandlesNilData(t *testing.T) {
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.6)
	dataSig := ui.NewSignal[*Chart](nil)
	hover := ui.NewSignal(-1)
	committed := -99

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			el := ChartView(ChartSpec{
				Key:      "nil-chart",
				Height:   160,
				Data:     dataSig.Get,
				Label:    func() string { return "Empty chart" },
				Format:   func(v float64, unit string) string { return "" },
				Selected: func() int { return -1 },
				Hover:    hover,
				Commit:   func(i int) { committed = i },
				Enter:    func(ui.Element) func() float32 { return func() float32 { return 1 } },
			})
			el.AutoFocus()
		})
	}, 320, 200)
	t.Cleanup(tt.Close)
	tt.Frame()

	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyLeft)
	tt.Frame()

	if committed != -99 {
		t.Fatalf("key input on nil chart data must not commit selection, got %d", committed)
	}
	if len(tt.Untracked()) > 0 {
		t.Fatalf("unexpected untracked reads: %v", tt.Untracked())
	}
	if len(tt.StaticEffects()) > 0 {
		t.Fatalf("unexpected static effects: %v", tt.StaticEffects())
	}
}
