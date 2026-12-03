package codetheme

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/form"
	"plume/internal/ui/theme"
)

func TestCatalogAndSyntaxColors(t *testing.T) {
	if len(LightThemes) != 9 || len(DarkThemes) != 10 {
		t.Fatalf("代码主题数量不符：light=%d(want 9) dark=%d(want 10)", len(LightThemes), len(DarkThemes))
	}
	pLight := theme.Compute(false, ui.Hex("#339cff"), 0.6)
	pDark := theme.Compute(true, ui.Hex("#339cff"), 0.6)

	for _, spec := range LightThemes {
		ct := SyntaxColors(pLight, pLight.CodeBg, spec.ID, DefaultDarkID)
		if ct.Added.A != 255 || ct.Deleted.A != 255 {
			t.Fatalf("浅色主题 %s 的 Added/Deleted 必须是不透明基色：added=%+v deleted=%+v", spec.ID, ct.Added, ct.Deleted)
		}
		if !spec.Inherit && ct.Background != ui.Hex(spec.Background) {
			t.Fatalf("非 Inherit 浅色主题 %s 应使用自带底色：got=%+v want=%s", spec.ID, ct.Background, spec.Background)
		}
	}
	for _, spec := range DarkThemes {
		ct := SyntaxColors(pDark, pDark.CodeBg, DefaultLightID, spec.ID)
		if ct.Added.A != 255 || ct.Deleted.A != 255 {
			t.Fatalf("深色主题 %s 的 Added/Deleted 必须是不透明基色：added=%+v deleted=%+v", spec.ID, ct.Added, ct.Deleted)
		}
		if !spec.Inherit && ct.Background != ui.Hex(spec.Background) {
			t.Fatalf("非 Inherit 深色主题 %s 应使用自带底色：got=%+v want=%s", spec.ID, ct.Background, spec.Background)
		}
	}
}

func TestReadableInkWCAGAndInlineResolution(t *testing.T) {
	samples := []string{"#FFFFFF", "#000000", "#F4F4F5", "#242424", "#339CFF", "#E6B800", "#6B21A8", "#10B981"}
	for _, bgHex := range samples {
		fgHex := ReadableInk(bgHex)
		if _, ok := form.CanonicalHex(fgHex); !ok {
			t.Fatalf("ReadableInk(%s) 返回非法色值 %q", bgHex, fgHex)
		}
		ratio, ok := ContrastRatioHex(bgHex, fgHex)
		if !ok || ratio < 4.5 {
			t.Errorf("ReadableInk(%s) -> %s 对比度 %.2f < 4.5", bgHex, fgHex, ratio)
		}
	}

	pDark := theme.Compute(true, ui.Hex("#339cff"), 0.6)
	bg, fg := ResolveInlineColors(pDark, pDark.CodeBg, FindLight("plume-light"), FindDark("dracula"), InlineSpec{
		Mode:    InlineModeCustom,
		DarkBg:  "#112233",
		DarkFg:  "#AABBCC",
		LightBg: DefaultInlineLightBg,
		LightFg: DefaultInlineLightFg,
	})
	if bg != ui.Hex("#112233") || fg != ui.Hex("#AABBCC") {
		t.Fatalf("自定义行内代码颜色解析错误：bg=%+v fg=%+v", bg, fg)
	}
}
