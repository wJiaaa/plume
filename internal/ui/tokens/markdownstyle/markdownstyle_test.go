// markdownstyle_test.go 验证四套内置预设、0 边界归一化、暖底去冷灰与合成后对比度保护。
package markdownstyle

import (
	"testing"

	s "github.com/egoist/mygo/style"

	"plume/internal/ui/tokens/theme"
)

func TestPresetsAndZeroBoundaries(t *testing.T) {
	for _, id := range AllPresets {
		if !id.Valid() {
			t.Fatalf("预设 %q 应有效", id)
		}
		p := Preset(id)
		if p.Normalized() != p {
			t.Fatalf("预设 %q 应本身处于归一化状态：got=%+v want=%+v", id, p.Normalized(), p)
		}
	}
	if Preset("unknown") != Preset(PresetAiry) {
		t.Fatalf("未知预设应回退至默认 airy")
	}

	// 验证 0 边界值不会被误判为未设置而覆盖。
	zero := Preset(PresetAiry)
	zero.InlineTintPct = 0
	zero.InlinePaddingX = 0
	zero.InlineRadius = 0
	zero.InlineMarginBp = 0
	zero.CodeRadius = 0
	zero.LetterSpacingBp = 0
	norm := zero.Normalized()
	if norm.InlineTintPct != 0 || norm.InlinePaddingX != 0 || norm.InlineRadius != 0 ||
		norm.InlineMarginBp != 0 || norm.CodeRadius != 0 || norm.LetterSpacingBp != 0 {
		t.Fatalf("0 边界值被意外改写：%+v", norm)
	}
	// 验证 Profile 可直接做值比较。
	a := Resolve(norm)
	b := Resolve(norm)
	if a != b {
		t.Fatalf("相同参数的 Profile 应相等")
	}
}

func TestResolveInlineSurfaceNoneAndContrastGuard(t *testing.T) {
	warmPal := theme.Palette{
		Shell:   s.RGB(250, 249, 245), // Clawd 浅色暖米白
		Ink:     s.RGB(43, 42, 40),
		HasSkin: true,
		DarkMix: 0,
	}

	// 1. 无底等宽必须隐藏背景且保证对比度 >= 4.5。
	minProf := Resolve(Preset(PresetMinimal))
	lowFg := s.RGB(210, 208, 204)
	surfNone := ResolveInlineSurface(warmPal, minProf, s.RGB(127, 127, 127), lowFg, true)
	if !surfNone.HideBackground || surfNone.Background.IsSet() {
		t.Fatalf("minimal 无底等宽应跳过背景绘制：%+v", surfNone)
	}
	if ratio := ContrastRatio(CompositeOver(warmPal.Shell, surfNone.Foreground), warmPal.Shell); ratio < 4.5 {
		t.Fatalf("无底等宽字色对比度不足：%.2f", ratio)
	}

	// 2. 暖底上的重冷灰（127,127,127 / 0.14）应被柔化为暖前景同色系且浓度受控。
	airyProf := Resolve(Preset(PresetAiry))
	surfWarm := ResolveInlineSurface(warmPal, airyProf, s.RGBA(127, 127, 127, 0.14), lowFg, true)
	if surfWarm.HideBackground {
		t.Fatalf("airy 应保留极淡底色")
	}
	if surfWarm.Background.R == surfWarm.Background.G && surfWarm.Background.G == surfWarm.Background.B {
		t.Fatalf("暖底上的冷灰应收敛到暖前景同色系，避免脏灰：%+v", surfWarm.Background)
	}
	if float32(surfWarm.Background.A)/255.0 > 0.05 {
		t.Fatalf("airy 默认浅底浓度应受控在 4%% 附近：A=%d", surfWarm.Background.A)
	}
	compBg := CompositeOver(warmPal.Shell, surfWarm.Background)
	if ratio := ContrastRatio(CompositeOver(compBg, surfWarm.Foreground), compBg); ratio < 4.5 {
		t.Fatalf("合成后行内代码对比度不足 4.5：%.2f", ratio)
	}
}

func TestSpacingTierRoundTrip(t *testing.T) {
	p := Preset(PresetAiry)
	for _, tier := range []int{0, 1, 2} {
		ApplySpacingTier(&p, tier)
		if got := SpacingTier(p); got != tier {
			t.Fatalf("SpacingTier tier=%d got=%d params=%+v", tier, got, p)
		}
	}
}

func TestBodyTextColor(t *testing.T) {
	light := theme.Compute(false, theme.AccentBlue, 0.5)
	dark := theme.Compute(true, theme.AccentBlue, 0.5)
	if got, want := BodyTextColor(light), light.Shell.Mix(light.Ink, 0.95); got != want {
		t.Fatalf("浅色正文色应为 95%% 混合：got=%+v want=%+v", got, want)
	}
	if got := theme.ColorToHex(BodyTextColor(light)); got != "#252525" {
		t.Fatalf("默认浅色正文色应为 #252525，got=%s", got)
	}
	if got, want := BodyTextColor(dark), dark.Shell.Mix(dark.Ink, 0.92); got != want {
		t.Fatalf("深色正文色应为 92%% 混合：got=%+v want=%+v", got, want)
	}
	if got := theme.ColorToHex(BodyTextColor(dark)); got != "#E3E3E3" {
		t.Fatalf("默认深色正文色应为 #E3E3E3，got=%s", got)
	}
	mid := theme.Mix(light, dark, 0.5)
	if got, want := BodyTextColor(mid), mid.Shell.Mix(mid.Ink, 0.935); got != want {
		t.Fatalf("明暗中点正文色应按 DarkMix 连续插值：got=%+v want=%+v", got, want)
	}
}

func TestLinkColor(t *testing.T) {
	light := theme.Compute(false, theme.AccentBlue, 0.5)
	dark := theme.Compute(true, theme.AccentBlue, 0.5)
	mid := theme.Mix(light, dark, 0.5)

	lcLight := LinkColor(light)
	lcDark := LinkColor(dark)
	lcMid := LinkColor(mid)

	if lcLight == light.Accent {
		t.Fatalf("浅色正文链接色应收敛为沉稳钢蓝而非直接使用高饱和 Accent：got=%+v", lcLight)
	}
	if lcDark == dark.Accent {
		t.Fatalf("深色正文链接色应向次墨柔化而非直接使用原始 Accent：got=%+v", lcDark)
	}
	if lcMid == lcLight || lcMid == lcDark {
		t.Fatalf("明暗中点链接色应按 DarkMix 连续插值：light=%+v mid=%+v dark=%+v", lcLight, lcMid, lcDark)
	}
	for name, tc := range map[string]theme.Palette{
		"light-blue":   light,
		"dark-blue":    dark,
		"light-amber":  theme.Compute(false, theme.AccentAmber, 0.5),
		"dark-emerald": theme.Compute(true, theme.AccentEmerald, 0.5),
		"light-violet": theme.Compute(false, theme.AccentViolet, 0.5),
	} {
		col := LinkColor(tc)
		if ratio := ContrastRatio(CompositeOver(tc.Shell, col), tc.Shell); ratio < 4.5 {
			t.Fatalf("%s 链接色对比度不足 4.5：ratio=%.2f col=%+v shell=%+v", name, ratio, col, tc.Shell)
		}
	}
}
