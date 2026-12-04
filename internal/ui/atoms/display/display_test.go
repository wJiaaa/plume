package display

import (
	"math"
	"testing"
	"time"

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
				MarkNumber(c, p, 7)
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

	for _, want := range []string{"已完成", "7", "+1,280", "−42", "折叠区内部文本", "渐显行内容"} {
		if !tester.HasText(want) {
			t.Fatalf("展示原子组件缺少预期文本 %q，实际=%q", want, tester.Texts())
		}
	}
}

func TestCollapsibleBlockSmoothHeightInterruptAndInertOnClose(t *testing.T) {
	p := theme.Compute(false, ui.Hex("#339cff"), 0.5)
	open := false
	clicks := 0

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).FillWidth().Padding(16).Children(func() {
			ui.Text(c, "标题行").FontSize(13).TextColor(p.Ink).Height(28)
			CollapsibleBlock(c, "blk", open, false, func() {
				btn := ui.ButtonBase(c.Key("blk-btn")).FillWidth().Height(80).Label("内部按钮")
				btn.OnClick(func() { clicks++ })
			})
			ui.Text(c, "下方兄弟行").FontSize(13).TextColor(p.Ink).Height(28)
		})
	}, 400, 300)
	tester.Frame()

	sibClosed, ok := tester.Find("下方兄弟行")
	if !ok {
		t.Fatal("找不到下方兄弟行")
	}

	// 展开：首帧不动、60ms 处于平滑中段、320ms 完全展开。
	open = true
	tester.Frame()
	sibT0, _ := tester.Find("下方兄弟行")
	if math.Abs(float64(sibT0.Y-sibClosed.Y)) > 0.5 {
		t.Fatalf("展开首帧兄弟行不应瞬跳：closed=%.1f t0=%.1f", sibClosed.Y, sibT0.Y)
	}
	tester.Advance(60 * time.Millisecond)
	tester.Frame()
	sibT60, _ := tester.Find("下方兄弟行")
	if !(sibT60.Y > sibClosed.Y+20 && sibT60.Y < sibClosed.Y+75) {
		t.Fatalf("展开 60ms 兄弟行应在中间高度：closed=%.1f t60=%.1f", sibClosed.Y, sibT60.Y)
	}

	// 展开途中打断收起：从当前高度平滑回落，且收起途中内部按钮不响应点击。
	open = false
	tester.Frame()
	sibRev0, _ := tester.Find("下方兄弟行")
	if math.Abs(float64(sibRev0.Y-sibT60.Y)) > 1 {
		t.Fatalf("中途打断收起首帧应衔接当前高度而非跳变：before=%.1f rev0=%.1f", sibT60.Y, sibRev0.Y)
	}
	tester.Advance(40 * time.Millisecond)
	tester.Frame()
	sibRev40, _ := tester.Find("下方兄弟行")
	if !(sibRev40.Y < sibRev0.Y-4 && sibRev40.Y > sibClosed.Y+2) {
		t.Fatalf("中途打断收起 40ms 应平滑回落：rev0=%.1f rev40=%.1f closed=%.1f", sibRev0.Y, sibRev40.Y, sibClosed.Y)
	}
	_ = tester.Click("内部按钮")
	tester.Frame()
	if clicks != 0 {
		t.Fatalf("收起途中内部按钮不应接收点击，clicks=%d", clicks)
	}

	tester.Advance(320 * time.Millisecond)
	tester.Frame()
	sibFinal, _ := tester.Find("下方兄弟行")
	if math.Abs(float64(sibFinal.Y-sibClosed.Y)) > 0.5 {
		t.Fatalf("收起落定后兄弟行应回到初始位置：got=%.1f want=%.1f", sibFinal.Y, sibClosed.Y)
	}
	if tester.HasText("内部按钮") {
		t.Fatal("彻底收起后内部内容应卸载")
	}
}
