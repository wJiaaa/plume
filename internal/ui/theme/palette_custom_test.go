package theme

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestComputeWithColorsAndEpochAndApplyContextFont(t *testing.T) {
	base := BaseColors{
		LightBg: ui.Hex("#F8F4EC"),
		LightFg: ui.Hex("#2C2A29"),
		DarkBg:  ui.Hex("#121614"),
		DarkFg:  ui.Hex("#E6F2EC"),
	}
	pl := ComputeWithColors(false, ui.Hex("#3ECF8E"), 0.6, base)
	if !pl.HasCustomColors || pl.Shell != base.LightBg || pl.Ink != base.LightFg || pl.Input != base.LightBg {
		t.Fatalf("浅色自定义色板派生异常：%+v", pl)
	}
	pd := ComputeWithColors(true, ui.Hex("#3ECF8E"), 0.6, base)
	if !pd.HasCustomColors || pd.Shell != base.DarkBg || pd.Ink != base.DarkFg {
		t.Fatalf("深色自定义色板派生异常：%+v", pd)
	}

	// 验证自定义 4 色在 reduced=true 下修改后 Epoch 递增，且 ApplyContextWithFont 同步 ui.Theme.Font 与颜色。
	curBase := BaseColors{}
	var lastEpoch uint64
	var gotThemeFont string
	var gotThemeBg ui.Color
	tester := ui.NewTester(func(c *ui.Context) {
		p := ResolveWithSkinAndColors(c, true, ui.Hex("#339cff"), 0.6, curBase, nil, true)
		ApplyContextWithFont(c, p, "Inter, sans-serif")
		lastEpoch = p.Epoch
		gotThemeFont = c.Theme().Font
		gotThemeBg = c.Theme().Background
	}, 320, 200)
	tester.Frame()
	ep0 := lastEpoch

	curBase = base
	tester.Frame()
	if lastEpoch <= ep0 {
		t.Fatalf("修改自定义基底色后 Epoch 应递增：before=%d after=%d", ep0, lastEpoch)
	}
	if gotThemeFont != "Inter, sans-serif" {
		t.Fatalf("ApplyContextWithFont 应同步 ui.Theme.Font，实际=%q", gotThemeFont)
	}
	if gotThemeBg != base.DarkBg {
		t.Fatalf("ApplyContextWithFont 应同步自定义背景色到 ui.Theme.Background：got=%+v want=%+v", gotThemeBg, base.DarkBg)
	}
}
