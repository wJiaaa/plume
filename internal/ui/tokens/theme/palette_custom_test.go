package theme

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestComputeWithColorsAndEpochAndResolverFont(t *testing.T) {
	base := BaseColors{
		LightBg: s.Hex("#F8F4EC"),
		LightFg: s.Hex("#2C2A29"),
		DarkBg:  s.Hex("#121614"),
		DarkFg:  s.Hex("#E6F2EC"),
	}
	pl := ComputeWithColors(false, s.Hex("#3ECF8E"), 0.6, base)
	if !pl.HasCustomColors || pl.Shell != base.LightBg || pl.Ink != base.LightFg || pl.Input != base.LightBg {
		t.Fatalf("浅色自定义色板派生异常：%+v", pl)
	}
	pd := ComputeWithColors(true, s.Hex("#3ECF8E"), 0.6, base)
	if !pd.HasCustomColors || pd.Shell != base.DarkBg || pd.Ink != base.DarkFg {
		t.Fatalf("深色自定义色板派生异常：%+v", pd)
	}

	curBase := ui.NewSignal(BaseColors{})
	var pal *Resolver
	var gotThemeFont string
	var gotThemeBg s.Color
	tester := ui.NewTester(func() {
		c := ui.Current()
		pal = NewResolver(func() Target {
			return Target{
				Dark:     true,
				Accent:   s.Hex("#339cff"),
				Contrast: 0.6,
				Base:     curBase.Get(),
				Reduced:  true,
				UIFont:   "Inter, sans-serif",
			}
		})
		Bind(pal)
		ui.Effect(func() {
			_ = pal.Get()
			th := c.Theme()
			gotThemeFont = th.Font
			gotThemeBg = th.Background
		})
	}, 320, 200)
	tester.Frame()
	ep0 := pal.Peek().Epoch

	curBase.Set(base)
	tester.Frame()
	if got := pal.Peek().Epoch; got <= ep0 {
		t.Fatalf("修改自定义基底色后 Epoch 应递增：before=%d after=%d", ep0, got)
	}
	if gotThemeFont != "Inter, sans-serif" {
		t.Fatalf("Resolver 应同步 ui.Theme.Font，实际=%q", gotThemeFont)
	}
	if gotThemeBg != base.DarkBg {
		t.Fatalf("Resolver 应同步自定义背景色到 ui.Theme.Background：got=%+v want=%+v", gotThemeBg, base.DarkBg)
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
}

func TestParseHexAndUnifiedPresetTokens(t *testing.T) {
	if col, ok := ParseHex(" #339cff "); !ok || col != AccentBlue {
		t.Fatalf("ParseHex(#339cff) 异常: ok=%v col=%+v want=%+v", ok, col, AccentBlue)
	}
	if col, ok := ParseHex("fff"); !ok || col != s.Hex(DefaultLightBgHex) {
		t.Fatalf("ParseHex(fff) 3 位简写解析异常: ok=%v col=%+v", ok, col)
	}
	if _, ok := ParseHex("not-a-color"); ok {
		t.Fatal("非法色串不应解析成功")
	}
	if got := ParseHexOr("xyz", AccentRose); got != AccentRose {
		t.Fatalf("ParseHexOr 非法输入应回退 fallback, got=%+v", got)
	}

	if len(LightAppearancePresets) != 4 || len(DarkAppearancePresets) != 4 {
		t.Fatalf("外观预设组数异常: light=%d dark=%d", len(LightAppearancePresets), len(DarkAppearancePresets))
	}
	for _, pr := range append(append([]AppearancePreset(nil), LightAppearancePresets...), DarkAppearancePresets...) {
		if _, ok := ParseHex(pr.Accent); !ok {
			t.Fatalf("预设 %s Accent Hex 非法: %q", pr.ID, pr.Accent)
		}
		if _, ok := ParseHex(pr.Bg); !ok {
			t.Fatalf("预设 %s Bg Hex 非法: %q", pr.ID, pr.Bg)
		}
		if _, ok := ParseHex(pr.Fg); !ok {
			t.Fatalf("预设 %s Fg Hex 非法: %q", pr.ID, pr.Fg)
		}
		if pr.Preview.A == 0 {
			t.Fatalf("预设 %s Preview 色透明", pr.ID)
		}
	}

	for name, tp := range map[string]TerminalPalette{"light": TerminalLightPalette, "dark": TerminalDarkPalette} {
		if tp.Background.A == 0 || tp.Foreground.A == 0 || tp.Selection.A == 0 {
			t.Fatalf("终端 %s 色板基础色缺失: %+v", name, tp)
		}
		for i, c := range tp.ANSI {
			if c.A == 0 {
				t.Fatalf("终端 %s ANSI[%d] 缺失", name, i)
			}
		}
	}
}

func TestSkinAccentForegroundPreservesReadableOverride(t *testing.T) {
	base := Compute(false, AccentBlue, 0.5)
	for _, tc := range []struct {
		background, preferred s.Color
		keep                  bool
	}{
		{s.RGB(255, 255, 255), s.RGB(20, 30, 40), true},
		{s.RGB(0, 0, 0), s.RGB(230, 240, 250), true},
		{AccentBlue, s.RGB(255, 255, 255), false},
		{AccentBlue, AccentBlue, false},
	} {
		p := ApplySkin(base, SkinOverride{Accent: tc.background, OnAccent: tc.preferred})
		if ratio := ContrastRatio(p.Accent, p.OnAccent); ratio < 4.5 {
			t.Errorf("皮肤对比度 %.3f", ratio)
		}
		if tc.keep && p.OnAccent != tc.preferred {
			t.Errorf("可读皮肤前景应保留 got=%v want=%v", p.OnAccent, tc.preferred)
		}
	}
}

func TestDarkWindowBgLighterThanShell(t *testing.T) {
	for _, contrast := range []float64{0, 0.6, 1.0} {
		dark := Compute(true, AccentBlue, contrast)
		if RelativeLuminance(dark.WindowBg) <= RelativeLuminance(dark.Shell) {
			t.Fatalf("深色默认主题 contrast=%.1f 外圈 WindowBg(%+v) 应略浅于对话主区 Shell(%+v)", contrast, dark.WindowBg, dark.Shell)
		}
		if dark.WindowTint != dark.WindowBg.Alpha(0.76) {
			t.Fatalf("深色默认主题 contrast=%.1f WindowTint=%+v, want %+v", contrast, dark.WindowTint, dark.WindowBg.Alpha(0.76))
		}
		light := Compute(false, AccentBlue, contrast)
		if RelativeLuminance(light.WindowBg) >= RelativeLuminance(light.Shell) {
			t.Fatalf("浅色默认主题 contrast=%.1f 外圈 WindowBg(%+v) 应略深于对话主区 Shell(%+v)", contrast, light.WindowBg, light.Shell)
		}
	}

	defCustom := ComputeWithColors(true, AccentBlue, 0.6, BaseColors{
		DarkBg: s.Hex(DefaultDarkBgHex),
		DarkFg: s.Hex(DefaultDarkFgHex),
	})
	defBuiltIn := Compute(true, AccentBlue, 0.6)
	if defBuiltIn.Ink != s.Hex(DefaultDarkFgHex) || defCustom.Ink != defBuiltIn.Ink {
		t.Fatalf("默认深色前景应与 DefaultDarkFgHex(%s) 一致：builtin=%+v custom=%+v",
			DefaultDarkFgHex, defBuiltIn.Ink, defCustom.Ink)
	}
	if defCustom.WindowBg != defBuiltIn.WindowBg || defCustom.WindowTint != defBuiltIn.WindowTint {
		t.Fatalf("默认深色经 ComputeWithColors 与 Compute 派生的外圈色应一致：custom=(%+v,%+v) builtin=(%+v,%+v)",
			defCustom.WindowBg, defCustom.WindowTint, defBuiltIn.WindowBg, defBuiltIn.WindowTint)
	}

	lightCustom := ComputeWithColors(false, AccentBlue, 0.6, BaseColors{
		LightBg: s.Hex(DefaultLightBgHex),
		LightFg: s.Hex(DefaultLightFgHex),
	})
	lightBuiltIn := Compute(false, AccentBlue, 0.6)
	if lightBuiltIn.Ink != s.Hex(DefaultLightFgHex) || lightCustom.Ink != lightBuiltIn.Ink {
		t.Fatalf("默认浅色前景应与 DefaultLightFgHex(%s) 一致：builtin=%+v custom=%+v",
			DefaultLightFgHex, lightBuiltIn.Ink, lightCustom.Ink)
	}
	if lightCustom.InkMuted != lightBuiltIn.InkMuted || lightCustom.InkFaint != lightBuiltIn.InkFaint || lightCustom.InlineCodeFg != lightBuiltIn.InlineCodeFg {
		t.Fatalf("默认浅色经 ComputeWithColors 与 Compute 派生的文字色阶应一致：custom=(%+v,%+v,%+v) builtin=(%+v,%+v,%+v)",
			lightCustom.InkMuted, lightCustom.InkFaint, lightCustom.InlineCodeFg,
			lightBuiltIn.InkMuted, lightBuiltIn.InkFaint, lightBuiltIn.InlineCodeFg)
	}
	if ratio := ContrastRatio(lightBuiltIn.Shell, lightBuiltIn.InkFaint); ratio < 4.5 {
		t.Fatalf("默认浅色弱化文本 InkFaint(%s) 对比度应达到 WCAG AA 4.5:1，实际 %.2f", ColorToHex(lightBuiltIn.InkFaint), ratio)
	}

	for _, pr := range DarkAppearancePresets {
		bg, ok1 := ParseHex(pr.Bg)
		fg, ok2 := ParseHex(pr.Fg)
		if !ok1 || !ok2 {
			t.Fatalf("深色预设 %s 色值非法", pr.ID)
		}
		p := ComputeWithColors(true, AccentBlue, 0.6, BaseColors{DarkBg: bg, DarkFg: fg})
		if RelativeLuminance(p.WindowBg) <= RelativeLuminance(p.Shell) {
			t.Fatalf("深色预设 %s 外圈 WindowBg(%+v) 应略浅于对话主区 Shell(%+v)", pr.ID, p.WindowBg, p.Shell)
		}
	}
}

func TestComputeWithColorsChartSemanticColorsAndMix(t *testing.T) {
	base := BaseColors{
		LightBg: s.Hex("#F8F4EC"),
		LightFg: s.Hex("#2C2A29"),
		DarkBg:  s.Hex("#121614"),
		DarkFg:  s.Hex("#E6F2EC"),
	}
	accent := s.Hex("#3ECF8E")
	defLight := Compute(false, accent, 0.6)
	defDark := Compute(true, accent, 0.6)
	customLight := ComputeWithColors(false, accent, 0.6, base)
	customDark := ComputeWithColors(true, accent, 0.6, base)

	if customLight.Chart2 != defLight.Chart2 || customLight.Chart3 != defLight.Chart3 || customLight.Chart5 != defLight.Chart5 {
		t.Fatalf("浅色自定义色板应继承默认 Chart2/Chart3/Chart5: got=(%+v,%+v,%+v) want=(%+v,%+v,%+v)",
			customLight.Chart2, customLight.Chart3, customLight.Chart5,
			defLight.Chart2, defLight.Chart3, defLight.Chart5)
	}
	if customDark.Chart2 != defDark.Chart2 || customDark.Chart3 != defDark.Chart3 || customDark.Chart5 != defDark.Chart5 {
		t.Fatalf("深色自定义色板应继承默认 Chart2/Chart3/Chart5: got=(%+v,%+v,%+v) want=(%+v,%+v,%+v)",
			customDark.Chart2, customDark.Chart3, customDark.Chart5,
			defDark.Chart2, defDark.Chart3, defDark.Chart5)
	}
	if customLight.Chart2.A == 0 || customLight.Chart3.A == 0 || customLight.Chart5.A == 0 ||
		customDark.Chart2.A == 0 || customDark.Chart3.A == 0 || customDark.Chart5.A == 0 {
		t.Fatalf("自定义色板 Chart2/Chart3/Chart5 不得退化为零值透明")
	}

	mid := Mix(customLight, customDark, 0.5)
	want2 := customLight.Chart2.MixOklab(customDark.Chart2, 0.5)
	want3 := customLight.Chart3.MixOklab(customDark.Chart3, 0.5)
	want5 := customLight.Chart5.MixOklab(customDark.Chart5, 0.5)
	if mid.Chart2 != want2 || mid.Chart3 != want3 || mid.Chart5 != want5 {
		t.Fatalf("自定义浅深色板 Mix(0.5) 应对 Chart2/Chart3/Chart5 做纯 Oklab 插值: got=(%+v,%+v,%+v) want=(%+v,%+v,%+v)",
			mid.Chart2, mid.Chart3, mid.Chart5, want2, want3, want5)
	}
	if mid.Chart2 == customLight.Chart2 || mid.Chart2 == customDark.Chart2 ||
		mid.Chart3 == customLight.Chart3 || mid.Chart3 == customDark.Chart3 ||
		mid.Chart5 == customLight.Chart5 || mid.Chart5 == customDark.Chart5 {
		t.Fatalf("Mix(0.5) Chart2/Chart3/Chart5 应位于浅深两端之间: mid=(%+v,%+v,%+v)", mid.Chart2, mid.Chart3, mid.Chart5)
	}

	crossMid := Mix(defLight, customDark, 0.5)
	if crossMid.Chart2 != defLight.Chart2.MixOklab(customDark.Chart2, 0.5) ||
		crossMid.Chart3 != defLight.Chart3.MixOklab(customDark.Chart3, 0.5) ||
		crossMid.Chart5 != defLight.Chart5.MixOklab(customDark.Chart5, 0.5) {
		t.Fatalf("默认浅色与自定义深色 Mix(0.5) Chart2/Chart3/Chart5 插值异常: got=(%+v,%+v,%+v)",
			crossMid.Chart2, crossMid.Chart3, crossMid.Chart5)
	}
}

func TestDarkFloatHierarchyAndTooltipParity(t *testing.T) {
	light := Compute(false, AccentBlue, 0.6)
	if got := ColorToHex(light.Float); got != DefaultLightBgHex {
		t.Fatalf("浅色默认主题 Float 应保持 %s，实际=%s", DefaultLightBgHex, got)
	}

	for _, contrast := range []float64{0, 0.6, 1.0} {
		dark := Compute(true, AccentBlue, contrast)
		lShell := RelativeLuminance(dark.Shell)
		lFloat := RelativeLuminance(dark.Float)
		lLineSoft := RelativeLuminance(dark.LineSoft)
		lLine := RelativeLuminance(dark.Line)
		if !(lShell < lFloat && lFloat < lLineSoft && lLineSoft < lLine) {
			t.Fatalf("深色 contrast=%.1f 表面色阶应满足 Shell < Float < LineSoft < Line: shell=%s float=%s lineSoft=%s line=%s",
				contrast, ColorToHex(dark.Shell), ColorToHex(dark.Float), ColorToHex(dark.LineSoft), ColorToHex(dark.Line))
		}
		if ratio := ContrastRatio(dark.InkFaint, dark.Float); ratio < 4.5 {
			t.Fatalf("深色 contrast=%.1f InkFaint 在 Float 上对比度应 >= 4.5:1，实际=%.2f", contrast, ratio)
		}
	}

	defDark := Compute(true, AccentBlue, 0.6)
	if got := ColorToHex(defDark.Float); got != "#202020" {
		t.Fatalf("默认深色 contrast=0.6 Float 应为 #202020，实际=%s", got)
	}
	customDark := ComputeWithColors(true, AccentBlue, 0.6, BaseColors{
		DarkBg: s.Hex(DefaultDarkBgHex),
		DarkFg: s.Hex(DefaultDarkFgHex),
	})
	if customDark.Float != defDark.Float {
		t.Fatalf("ComputeWithColors 默认深色 Float 应与 Compute 一致：custom=%+v builtin=%+v", customDark.Float, defDark.Float)
	}

	for _, pr := range DarkAppearancePresets {
		bg, _ := ParseHex(pr.Bg)
		fg, _ := ParseHex(pr.Fg)
		p := ComputeWithColors(true, AccentBlue, 0.6, BaseColors{DarkBg: bg, DarkFg: fg})
		if !(RelativeLuminance(p.Shell) < RelativeLuminance(p.Float) && RelativeLuminance(p.Float) < RelativeLuminance(p.LineSoft)) {
			t.Fatalf("深色预设 %s 应满足 Shell < Float < LineSoft: shell=%s float=%s lineSoft=%s",
				pr.ID, ColorToHex(p.Shell), ColorToHex(p.Float), ColorToHex(p.LineSoft))
		}
	}

	// Tooltip 深色底色须与收沉后的 Float 保持同步。
	altDark := defDark
	altDark.Float = s.Hex("#313131")
	if tooltipCardStyle(defDark) == tooltipCardStyle(altDark) {
		t.Fatal("深色 Tooltip 样式应随收沉后的 Palette.Float 同步更新")
	}
}
