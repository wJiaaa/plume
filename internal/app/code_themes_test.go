package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/ui/codetheme"
	"plume/internal/ui/form"
)

func TestCodeThemesCatalogAndLegacyMigration(t *testing.T) {
	if len(codetheme.LightThemes) != 9 || len(codetheme.DarkThemes) != 10 {
		t.Fatalf("代码主题数量不符：light=%d(want 9) dark=%d(want 10)", len(codetheme.LightThemes), len(codetheme.DarkThemes))
	}
	pLight := plumePalette(false, ui.Hex("#339cff"), 0.6)
	pDark := plumePalette(true, ui.Hex("#339cff"), 0.6)

	for _, spec := range codetheme.LightThemes {
		ct := codetheme.SyntaxColors(pLight.core, pLight.codeBg, spec.ID, codetheme.DefaultDarkID)
		if ct.Added.A != 255 || ct.Deleted.A != 255 {
			t.Fatalf("浅色主题 %s 的 Added/Deleted 必须是不透明基色：added=%+v deleted=%+v", spec.ID, ct.Added, ct.Deleted)
		}
		if !spec.Inherit && ct.Background != ui.Hex(spec.Background) {
			t.Fatalf("非 Inherit 浅色主题 %s 应使用自带底色：got=%+v want=%s", spec.ID, ct.Background, spec.Background)
		}
	}
	for _, spec := range codetheme.DarkThemes {
		ct := codetheme.SyntaxColors(pDark.core, pDark.codeBg, codetheme.DefaultLightID, spec.ID)
		if ct.Added.A != 255 || ct.Deleted.A != 255 {
			t.Fatalf("深色主题 %s 的 Added/Deleted 必须是不透明基色：added=%+v deleted=%+v", spec.ID, ct.Added, ct.Deleted)
		}
		if !spec.Inherit && ct.Background != ui.Hex(spec.Background) {
			t.Fatalf("非 Inherit 深色主题 %s 应使用自带底色：got=%+v want=%s", spec.ID, ct.Background, spec.Background)
		}
	}

	legacyCases := []struct {
		legacy    string
		wantLight string
		wantDark  string
	}{
		{"default", "plume-light", "plume-dark"},
		{"github", "github-light", "github-dark"},
		{"one", "one-light", "one-dark-pro"},
		{"catppuccin", "catppuccin-latte", "catppuccin-mocha"},
		{"tokyo", "plume-light", "plume-dark"},
	}
	for _, tc := range legacyCases {
		pr := preferences{CodeTheme: tc.legacy}
		if got := pr.codeLightThemeID(); got != tc.wantLight {
			t.Errorf("旧值 %q 浅色映射 got=%q want=%q", tc.legacy, got, tc.wantLight)
		}
		if got := pr.codeDarkThemeID(); got != tc.wantDark {
			t.Errorf("旧值 %q 深色映射 got=%q want=%q", tc.legacy, got, tc.wantDark)
		}
	}
}

func TestReadableInkWCAGAndInlineCodeModes(t *testing.T) {
	samples := []string{"#FFFFFF", "#000000", "#F4F4F5", "#242424", "#339CFF", "#E6B800", "#6B21A8", "#10B981"}
	for _, bgHex := range samples {
		fgHex := codetheme.ReadableInk(bgHex)
		if _, ok := form.CanonicalHex(fgHex); !ok {
			t.Fatalf("ReadableInk(%s) 返回非法色值 %q", bgHex, fgHex)
		}
		ratio, ok := codetheme.ContrastRatioHex(bgHex, fgHex)
		if !ok || ratio < 4.5 {
			t.Errorf("ReadableInk(%s) -> %s 对比度 %.2f < 4.5", bgHex, fgHex, ratio)
		}
	}

	pDark := plumePalette(true, ui.Hex("#339cff"), 0.6)
	pr := preferences{
		InlineCodeMode:   codetheme.InlineModeCustom,
		InlineCodeDarkBg: "#112233",
		InlineCodeDarkFg: "#AABBCC",
	}
	bg, fg := codetheme.ResolveInlineColors(pDark.core, pDark.codeBg, codetheme.FindLight("plume-light"), codetheme.FindDark("dracula"), pr.inlineCodeSpec())
	if bg != ui.Hex("#112233") || fg != ui.Hex("#AABBCC") {
		t.Fatalf("自定义行内代码颜色解析错误：bg=%+v fg=%+v", bg, fg)
	}
}

func TestPreferencesBatch1BoundsAndDiffIndicators(t *testing.T) {
	pr := preferences{FontSize: 11, CodeFontSize: 20, CodeLineHeight: 1.85, DiffMarkers: "symbols"}
	if pr.fontSizeValue() != 11 {
		t.Fatalf("UI 字号 11px 应生效，实际=%v", pr.fontSizeValue())
	}
	if pr.codeFontSizeValue() != 20 {
		t.Fatalf("代码字号 20px 应生效，实际=%v", pr.codeFontSizeValue())
	}
	if pr.codeLineHeightValue() != 1.85 {
		t.Fatalf("代码行高 1.85 应生效，实际=%v", pr.codeLineHeightValue())
	}
	if pr.diffIndicators() != editor.DiffClassic {
		t.Fatalf("symbols 模式应映射到 DiffClassic，实际=%v", pr.diffIndicators())
	}
	pr.DiffMarkers = "color"
	if pr.diffIndicators() != editor.DiffBars {
		t.Fatalf("color 模式应映射到 DiffBars，实际=%v", pr.diffIndicators())
	}
}

func TestSettingsBatch1HeadlessRenderAndPreferredEditorReveal(t *testing.T) {
	h := newHarness(t)
	h.app.settingsOpen = true
	h.app.settingsSection = secAppearance
	h.app.prefs.InlineCodeMode = codetheme.InlineModeCustom
	h.app.prefs.DiffMarkers = "symbols"
	h.app.prefs.CodeLightTheme = "solarized-light"
	h.app.prefs.CodeDarkTheme = "dracula"
	h.settle()

	for _, want := range []string{"代码外观", "Solarized Light", "Dracula", "差异标记", "代码行高", "浅色预览", "深色预览"} {
		if !h.tester.HasText(want) {
			t.Fatalf("外观页缺少预期文案 %q", want)
		}
	}

	// 切换到常规页验证默认权限、平台与未安装外部编辑器/reveal 目标保留。
	h.app.settingsSection = secGeneral
	h.app.prefs.PreferredEditor = preferredEditorReveal
	if _, ok := h.app.preferredEditor(); ok {
		t.Fatal("PreferredEditor=reveal 时 preferredEditor 不应回退到已安装编辑器")
	}
	h.settle()
	for _, want := range []string{"默认权限", "始终开启", "平台"} {
		if !h.tester.HasText(want) {
			t.Fatalf("常规页缺少预期文案 %q", want)
		}
	}

	h.app.prefs.PreferredEditor = "cursor-missing-custom"
	h.settle()
	if !h.tester.HasText("cursor-missing-custom（未安装）") {
		t.Fatalf("未安装的外部编辑器应保留展示，实际未找到预期文案")
	}
}
