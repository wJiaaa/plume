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

func maxChannelDelta(a, b s.Color) int {
	abs := func(x, y uint8) int {
		if x > y {
			return int(x - y)
		}
		return int(y - x)
	}
	return max(abs(a.R, b.R), max(abs(a.G, b.G), abs(a.B, b.B)))
}

func TestLinkColorAndInlineSurfaceSmoothAcrossLightDarkTransition(t *testing.T) {
	lightDefault := theme.Compute(false, theme.AccentBlue, 0.5)
	darkDefault := theme.Compute(true, theme.AccentBlue, 0.5)

	// 复现视频场景：暖底/深炭 Clawd 皮肤 + 陶红强调色在明暗切换中段穿过中灰背景。
	clawdLight := theme.ApplySkin(lightDefault, theme.SkinOverride{
		Key:    "clawd-light",
		Dark:   false,
		Shell:  s.RGB(250, 249, 245),
		Ink:    s.RGB(38, 38, 36),
		Accent: s.RGB(201, 100, 66),
	})
	clawdDark := theme.ApplySkin(darkDefault, theme.SkinOverride{
		Key:      "clawd-dark",
		Dark:     true,
		Shell:    s.RGB(38, 38, 36),
		Ink:      s.RGB(237, 235, 230),
		InkMuted: s.RGB(168, 166, 158),
		Accent:   s.RGB(217, 119, 87),
	})

	pairs := []struct {
		name        string
		light, dark theme.Palette
	}{
		{"default-blue", lightDefault, darkDefault},
		{"clawd-terracotta", clawdLight, clawdDark},
		{"amber", theme.Compute(false, theme.AccentAmber, 0.5), theme.Compute(true, theme.AccentAmber, 0.5)},
		{"emerald", theme.Compute(false, theme.AccentEmerald, 0.5), theme.Compute(true, theme.AccentEmerald, 0.5)},
		{"violet", theme.Compute(false, theme.AccentViolet, 0.5), theme.Compute(true, theme.AccentViolet, 0.5)},
	}
	airyProf := Resolve(Preset(PresetAiry))

	for _, pair := range pairs {
		lcLight := LinkColor(pair.light)
		lcDark := LinkColor(pair.dark)
		if lcLight == pair.light.Accent {
			t.Fatalf("%s 浅色链接色应收敛而非直接使用原始 Accent：got=%+v", pair.name, lcLight)
		}
		if lcDark == pair.dark.Accent {
			t.Fatalf("%s 深色链接色应向次墨柔化而非直接使用原始 Accent：got=%+v", pair.name, lcDark)
		}
		if ratio := ContrastRatio(CompositeOver(pair.light.Shell, lcLight), pair.light.Shell); ratio < 4.5 {
			t.Fatalf("%s 浅色稳态链接对比度不足 4.5：ratio=%.2f col=%+v", pair.name, ratio, lcLight)
		}
		if ratio := ContrastRatio(CompositeOver(pair.dark.Shell, lcDark), pair.dark.Shell); ratio < 4.5 {
			t.Fatalf("%s 深色稳态链接对比度不足 4.5：ratio=%.2f col=%+v", pair.name, ratio, lcDark)
		}

		// 逐帧验证 t=0.00..1.00 过渡期间：链接色与行内代码前景色均连续平滑，无白/黑阶跃闪烁。
		const steps = 20
		var prevLink, prevInline s.Color
		for i := 0; i <= steps; i++ {
			tm := float32(i) / float32(steps)
			cur := theme.Mix(pair.light, pair.dark, tm)
			cur.Animating = i > 0 && i < steps

			curLink := LinkColor(cur)
			curInline := ResolveInlineSurface(cur, airyProf, cur.InlineCodeBg, cur.InlineCodeFg, true).Foreground
			if i > 0 {
				if d := maxChannelDelta(prevLink, curLink); d > 20 {
					t.Fatalf("%s 链接色在 t=%.2f 出现非连续跳变（单步色差=%d）：prev=%+v cur=%+v shell=%+v",
						pair.name, tm, d, prevLink, curLink, cur.Shell)
				}
				if d := maxChannelDelta(prevInline, curInline); d > 24 {
					t.Fatalf("%s 行内代码字色在 t=%.2f 出现非连续跳变（单步色差=%d）：prev=%+v cur=%+v shell=%+v",
						pair.name, tm, d, prevInline, curInline, cur.Shell)
				}
			}
			if cur.Animating {
				if (curLink.R >= 248 && curLink.G >= 248 && curLink.B >= 248) ||
					(curLink.R <= 8 && curLink.G <= 8 && curLink.B <= 8) {
					t.Fatalf("%s 过渡中帧 t=%.2f 链接色闪为极端纯白或纯黑：col=%+v shell=%+v", pair.name, tm, curLink, cur.Shell)
				}
				if (curInline.R >= 248 && curInline.G >= 248 && curInline.B >= 248) ||
					(curInline.R <= 8 && curInline.G <= 8 && curInline.B <= 8) {
					t.Fatalf("%s 过渡中帧 t=%.2f 行内代码字色闪为极端纯白或纯黑：col=%+v shell=%+v", pair.name, tm, curInline, cur.Shell)
				}
			}
			prevLink, prevInline = curLink, curInline
		}
	}
}

func TestResolveTableSurfaceSmoothAcrossLightDarkTransition(t *testing.T) {
	light := theme.Compute(false, theme.AccentBlue, 0.5)
	dark := theme.Compute(true, theme.AccentBlue, 0.5)

	airy := Resolve(Preset(PresetAiry))
	compact := Resolve(Preset(PresetCompact))

	lightSurf := ResolveTableSurface(light, airy)
	darkSurf := ResolveTableSurface(dark, airy)
	if lightSurf.Radius != airy.CodeRadius || darkSurf.Radius != airy.CodeRadius {
		t.Fatalf("表格圆角应与代码块对齐：light=%v dark=%v want=%v", lightSurf.Radius, darkSurf.Radius, airy.CodeRadius)
	}
	if lightSurf.Zebra.IsSet() || darkSurf.Zebra.IsSet() {
		t.Fatal("未开启斑马纹时 Zebra 应为零值")
	}
	if want := light.Card.Mix(light.Ink, 0.02); lightSurf.HeaderBg != want {
		t.Fatalf("浅色表头底色应保持原样式：got=%+v want=%+v", lightSurf.HeaderBg, want)
	}
	if want := dark.Card.Mix(dark.Ink, 0.02); darkSurf.HeaderBg != want {
		t.Fatalf("深色表头底色应保持原样式：got=%+v want=%+v", darkSurf.HeaderBg, want)
	}

	compactDark := ResolveTableSurface(dark, compact)
	if !compactDark.Zebra.IsSet() {
		t.Fatal("开启斑马纹时 Zebra 应生效")
	}

	var prevHead s.Color
	const steps = 20
	for i := 0; i <= steps; i++ {
		tm := float32(i) / float32(steps)
		cur := theme.Mix(light, dark, tm)
		cur.Animating = i > 0 && i < steps
		surf := ResolveTableSurface(cur, airy)
		if i > 0 {
			if d := maxChannelDelta(prevHead, surf.HeaderBg); d > 20 {
				t.Fatalf("表头背景色在 t=%.2f 发生非连续跳变：delta=%d", tm, d)
			}
		}
		prevHead = surf.HeaderBg
	}
}
