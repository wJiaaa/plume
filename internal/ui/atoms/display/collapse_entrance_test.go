// collapse_entrance_test.go 验证 RevealRows 从 0 行新增首行以及 RevealEntrance 首帧高度双级弹簧缓释。
package display

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestRevealRowsStartsSmoothlyFromZeroRows(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	rowCount := ui.NewSignal(0)
	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
			RevealRows("zero-start", rowCount, true, false, func() {
				ui.Show(func() bool { return rowCount.Get() > 0 }, func() {
					ui.Box().Style(s.Width(s.Fill), s.Height(40), s.Background(p.Card))
				})
			})
			ui.Text("SENTINEL_ZERO").Style(s.FontSize(12), s.TextColor(p.Ink), s.Height(20))
		})
	}, 400, 260)
	tt.Frame()
	base, ok := tt.Find("SENTINEL_ZERO")
	if !ok {
		t.Fatal("未找到 SENTINEL_ZERO")
	}

	rowCount.Set(1)
	tt.Frame()
	f0, _ := tt.Find("SENTINEL_ZERO")
	if delta0 := f0.Y - base.Y; delta0 > 12 {
		t.Fatalf("从 0 行新增首行时首帧不应硬撑满高 40px：delta0=%.1f", delta0)
	}
	tt.Advance(80 * time.Millisecond)
	mid, _ := tt.Find("SENTINEL_ZERO")
	tt.Advance(360 * time.Millisecond)
	final, _ := tt.Find("SENTINEL_ZERO")
	if final.Y-base.Y < 38 || !(mid.Y > base.Y+4 && mid.Y < final.Y-2) {
		t.Fatalf("首行应经弹簧平滑长到 40px：base=%.1f f0=%.1f mid=%.1f final=%.1f", base.Y, f0.Y, mid.Y, final.Y)
	}
	assertCleanReactive(t, tt)
}

func TestRevealEntranceSmoothHeightAndHistoryInstant(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)

	// 1. 实时插入（live=true, reduced=false）：首帧 0 高起步，平滑展开至 36px，不留常驻定时器。
	showLive := ui.NewSignal(false)
	ttLive := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
			ui.Text("TOP_LINE").Style(s.FontSize(12), s.TextColor(p.Ink), s.Height(20))
			ui.Show(showLive.Get, func() {
				RevealEntrance("live-enter", true, false, func() {
					ui.Box().Style(s.Width(s.Fill), s.Height(36), s.Background(p.Card))
				})
			})
			ui.Text("BOT_LINE").Style(s.FontSize(12), s.TextColor(p.Ink), s.Height(20))
		})
	}, 400, 260)
	ttLive.Frame()
	baseBot, _ := ttLive.Find("BOT_LINE")

	showLive.Set(true)
	ttLive.Frame()
	f0Bot, _ := ttLive.Find("BOT_LINE")
	if delta0 := f0Bot.Y - baseBot.Y; math.Abs(float64(delta0)) > 0.5 {
		t.Fatalf("实时插入首帧应 0px 净增量而非硬撑 36px：base=%.1f f0=%.1f", baseBot.Y, f0Bot.Y)
	}
	ttLive.Advance(80 * time.Millisecond)
	midBot, _ := ttLive.Find("BOT_LINE")
	ttLive.Advance(420 * time.Millisecond)
	finBot, _ := ttLive.Find("BOT_LINE")
	if math.Abs(float64((finBot.Y-baseBot.Y)-36)) > 1.0 {
		t.Fatalf("实时插入落定高度应为 36px，实际=%.1f", finBot.Y-baseBot.Y)
	}
	if !(midBot.Y > baseBot.Y+4 && midBot.Y < finBot.Y-4) {
		t.Fatalf("实时插入 80ms 应位于平滑过渡中段：base=%.1f mid=%.1f fin=%.1f", baseBot.Y, midBot.Y, finBot.Y)
	}
	assertCleanReactive(t, ttLive)

	// 2. 历史加载（live=false）或减弱动效（reduced=true）：首帧即满高 36px。
	for _, tc := range []struct {
		name          string
		live, reduced bool
	}{
		{"history", false, false},
		{"reduced", true, true},
	} {
		ttInst := ui.NewTester(func() {
			ui.Current().Root().Style(s.Background(p.Shell))
			ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
				RevealEntrance("inst-"+tc.name, tc.live, tc.reduced, func() {
					ui.Box().Style(s.Width(s.Fill), s.Height(36), s.Background(p.Card))
				})
				ui.Text("INST_BOT").Style(s.FontSize(12), s.TextColor(p.Ink), s.Height(20))
			})
		}, 400, 200)
		ttInst.Frame()
		b0, _ := ttInst.Find("INST_BOT")
		if b0.Y < 47 { // 12 padding + 36 height = 48
			t.Fatalf("%s 首帧应直接满高 36px，实际 y=%.1f", tc.name, b0.Y)
		}
		assertCleanReactive(t, ttInst)
	}
}
