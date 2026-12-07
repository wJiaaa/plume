// skin_regression_test.go 覆盖启用皮肤时对比度/强调色响应与 ApplyContextWithFont 全部语义色通道缓存更新回归。
package theme

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestResolveWithSkinRespondsToContrastAndFallbackAccent(t *testing.T) {
	skin := &SkinOverride{
		Key:   "workshop-demo",
		Dark:  false,
		Shell: s.Hex("#f5f5f5"),
	}
	accent := ui.NewSignal(s.Hex("#339cff"))
	contrast := ui.NewSignal(1.0)
	var pal *Resolver
	tester := ui.NewTester(func() {
		pal = NewResolver(func() Target {
			return Target{
				Dark:     false,
				Accent:   accent.Get(),
				Contrast: contrast.Get(),
				Skin:     skin,
				Reduced:  true,
			}
		})
	}, 400, 300)

	tester.Frame()
	p1 := pal.Peek()

	// 1. 提高对比度后，未由皮肤硬写的衍生前景/边线色必须随 contrast 改变，不得命中旧缓存。
	contrast.Set(1.6)
	tester.Frame()
	p2 := pal.Peek()
	if p2.InkMuted == p1.InkMuted && p2.Line == p1.Line {
		t.Fatalf("启用皮肤后调整对比度应重算色板，却命中旧缓存：p1=%+v p2=%+v", p1, p2)
	}

	// 2. 皮肤未覆写 Accent（Alpha==0）时，调整用户强调色应实时反映到 Accent。
	accent.Set(s.Hex("#e04f5f"))
	tester.Frame()
	p3 := pal.Peek()
	if p3.Accent == p2.Accent {
		t.Fatalf("皮肤未覆写 Accent 时调整用户强调色应生效：p2.Accent=%+v p3.Accent=%+v", p2.Accent, p3.Accent)
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
}

func TestApplyContextWithFontUpdatesAllCustomChannels(t *testing.T) {
	base := Compute(false, s.Hex("#339cff"), 1.0)
	base.HasSkin = true
	cur := ui.NewSignal(base)
	var applied ui.Theme
	tester := ui.NewTester(func() {
		c := ui.Current()
		var syncer contextThemeSyncer
		ui.Effect(func() {
			p := cur.Get()
			ui.Untrack(func() struct{} {
				syncer.apply(c, p, "Inter")
				applied = *c.Theme()
				return struct{}{}
			})
		})
	}, 400, 300)

	tester.Frame()

	// 仅改变此前缓存键漏检的 5 个通道，验证原生 ui.Theme 必须同步更新。
	next := base
	next.CardHover = s.Hex("#e1e4ea")
	next.Elevated = s.Hex("#d5d9e2")
	next.Line = s.Hex("#b8beca")
	next.InkMuted = s.Hex("#4b5563")
	next.OnAccent = s.Hex("#111111")
	cur.Set(next)
	tester.Frame()

	if applied.SurfaceHover != next.CardHover ||
		applied.SurfacePressed != next.Elevated ||
		applied.Border != next.Line ||
		applied.TextMuted != next.InkMuted ||
		applied.AccentText != next.OnAccent {
		t.Fatalf("ApplyContextWithFont 缓存未检测到次级语义色通道变更：got=%+v want=(%v,%v,%v,%v,%v)",
			applied, next.CardHover, next.Elevated, next.Line, next.InkMuted, next.OnAccent)
	}
}
