package display

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestDisplayComponentsCardBadgeDiffAndCollapse(t *testing.T) {
	if got := FormatGroupedInt(18085); got != "18,085" {
		t.Fatalf("FormatGroupedInt(18085) = %q, want 18,085", got)
	}
	if got := FormatGroupedInt(-1234567); got != "-1,234,567" {
		t.Fatalf("FormatGroupedInt(-1234567) = %q, want -1,234,567", got)
	}

	p := theme.Compute(false, ui.Hex("#339cff"), 0.5)
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).FillWidth().Padding(16).Gap(12).Children(func() {
			Card(c, p, CardSpec{Key: "demo-card"}, func() {
				Badge(c, p, BadgeSpec{Key: "b-ok", Text: "已完成", Tone: BadgeSuccess, Dot: true})
				DiffStat(c, p, 1280, 42, 12, 4, true, false)
			})
			Collapse(c, "demo-collapse", true, true, func() {
				ui.Text(c, "折叠区内部文本").FontSize(12).TextColor(p.Ink)
			})
			RevealRows(c, "demo-reveal", 2, true, true, func() {
				ui.Text(c, "渐显行内容").FontSize(12).TextColor(p.Ink)
			})
		})
	}, 600, 360)
	tester.Frame()

	for _, want := range []string{"已完成", "+1,280", "−42", "折叠区内部文本", "渐显行内容"} {
		if !tester.HasText(want) {
			t.Fatalf("展示原子组件缺少预期文本 %q，实际=%q", want, tester.Texts())
		}
	}
}
