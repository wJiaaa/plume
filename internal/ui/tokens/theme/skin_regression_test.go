// skin_regression_test.go 覆盖启用皮肤时对比度/强调色响应与 ApplyContextWithFont 全部语义色通道缓存更新回归。
package theme

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestResolveWithSkinRespondsToContrastAndFallbackAccent(t *testing.T) {
	skin := &SkinOverride{
		Key:   "workshop-demo",
		Dark:  false,
		Shell: ui.Hex("#f5f5f5"),
	}
	accent := ui.Hex("#339cff")
	contrast := 1.0
	var got Palette
	tester := ui.NewTester(func(c *ui.Context) {
		got = ResolveWithSkin(c, false, accent, contrast, skin, true)
	}, 400, 300)

	tester.Frame()
	p1 := got

	// 1. 提高对比度后，未由皮肤硬写的衍生前景/边线色必须随 contrast 改变，不得命中旧缓存。
	contrast = 1.6
	tester.Frame()
	p2 := got
	if p2.InkMuted == p1.InkMuted && p2.Line == p1.Line {
		t.Fatalf("启用皮肤后调整对比度应重算色板，却命中旧缓存：p1=%+v p2=%+v", p1, p2)
	}

	// 2. 皮肤未覆写 Accent（Alpha==0）时，调整用户强调色应实时反映到 Accent。
	accent = ui.Hex("#e04f5f")
	tester.Frame()
	p3 := got
	if p3.Accent == p2.Accent {
		t.Fatalf("皮肤未覆写 Accent 时调整用户强调色应生效：p2.Accent=%+v p3.Accent=%+v", p2.Accent, p3.Accent)
	}
}

func TestApplyContextWithFontUpdatesAllCustomChannels(t *testing.T) {
	base := Compute(false, ui.Hex("#339cff"), 1.0)
	base.HasSkin = true
	cur := base
	var applied ui.Theme
	tester := ui.NewTester(func(c *ui.Context) {
		ApplyContextWithFont(c, cur, "Inter")
		applied = *c.Theme()
	}, 400, 300)

	tester.Frame()

	// 仅改变此前缓存键漏检的 5 个通道，验证原生 ui.Theme 必须同步更新。
	cur.CardHover = ui.Hex("#e1e4ea")
	cur.Elevated = ui.Hex("#d5d9e2")
	cur.Line = ui.Hex("#b8beca")
	cur.InkMuted = ui.Hex("#4b5563")
	cur.OnAccent = ui.Hex("#111111")
	tester.Frame()

	if applied.SurfaceHover != cur.CardHover ||
		applied.SurfacePressed != cur.Elevated ||
		applied.Border != cur.Line ||
		applied.TextMuted != cur.InkMuted ||
		applied.AccentText != cur.OnAccent {
		t.Fatalf("ApplyContextWithFont 缓存未检测到次级语义色通道变更：got=%+v want=(%v,%v,%v,%v,%v)",
			applied, cur.CardHover, cur.Elevated, cur.Line, cur.InkMuted, cur.OnAccent)
	}
}
