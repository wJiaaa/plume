package codetheme

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/syntax"

	"plume/internal/ui/tokens/theme"
)

func TestCatalogAndSyntaxColors(t *testing.T) {
	if len(LightThemes) != 9 || len(DarkThemes) != 10 {
		t.Fatalf("代码主题数量不符：light=%d(want 9) dark=%d(want 10)", len(LightThemes), len(DarkThemes))
	}
	pLight := theme.Compute(false, s.Hex("#339cff"), 0.6)
	pDark := theme.Compute(true, s.Hex("#339cff"), 0.6)

	for _, spec := range LightThemes {
		ct := SyntaxColors(pLight, pLight.CodeBg, spec.ID, DefaultDarkID)
		if ct.Added.A != 255 || ct.Deleted.A != 255 {
			t.Fatalf("浅色主题 %s 的 Added/Deleted 必须是不透明基色：added=%+v deleted=%+v", spec.ID, ct.Added, ct.Deleted)
		}
		if !spec.Inherit && ct.Background != s.Hex(spec.Background) {
			t.Fatalf("非 Inherit 浅色主题 %s 应使用自带底色：got=%+v want=%s", spec.ID, ct.Background, spec.Background)
		}
	}
	for _, spec := range DarkThemes {
		ct := SyntaxColors(pDark, pDark.CodeBg, DefaultLightID, spec.ID)
		if ct.Added.A != 255 || ct.Deleted.A != 255 {
			t.Fatalf("深色主题 %s 的 Added/Deleted 必须是不透明基色：added=%+v deleted=%+v", spec.ID, ct.Added, ct.Deleted)
		}
		if !spec.Inherit && ct.Background != s.Hex(spec.Background) {
			t.Fatalf("非 Inherit 深色主题 %s 应使用自带底色：got=%+v want=%s", spec.ID, ct.Background, spec.Background)
		}
	}
}

func TestReadableInkWCAGAndInlineResolution(t *testing.T) {
	samples := []string{"#FFFFFF", "#000000", "#F4F4F5", "#242424", "#339CFF", "#E6B800", "#6B21A8", "#10B981"}
	for _, bgHex := range samples {
		fgHex := ReadableInk(bgHex)
		if _, ok := theme.CanonicalHex(fgHex); !ok {
			t.Fatalf("ReadableInk(%s) 返回非法色值 %q", bgHex, fgHex)
		}
		ratio, ok := ContrastRatioHex(bgHex, fgHex)
		if !ok || ratio < 4.5 {
			t.Errorf("ReadableInk(%s) -> %s 对比度 %.2f < 4.5", bgHex, fgHex, ratio)
		}
	}

	pDark := theme.Compute(true, s.Hex("#339cff"), 0.6)
	bg, fg := ResolveInlineColors(pDark, pDark.CodeBg, FindLight("plume-light"), FindDark("dracula"), InlineSpec{
		Mode:    InlineModeCustom,
		DarkBg:  "#112233",
		DarkFg:  "#AABBCC",
		LightBg: DefaultInlineLightBg,
		LightFg: DefaultInlineLightFg,
	})
	if bg != s.Hex("#112233") || fg != s.Hex("#AABBCC") {
		t.Fatalf("自定义行内代码颜色解析错误：bg=%+v fg=%+v", bg, fg)
	}
	if !bg.IsSet() || !fg.IsSet() {
		t.Fatalf("行内代码颜色必须带 1.0 IsSet() 标记：bg=%+v fg=%+v", bg, fg)
	}
}

func TestMyGo1EditorAndSyntaxCompatibility(t *testing.T) {
	pLight := theme.Compute(false, s.Hex("#339cff"), 0.6)
	pDark := theme.Compute(true, s.Hex("#339cff"), 0.6)
	pMid := theme.Mix(pLight, pDark, 0.5)

	ct := SyntaxColors(pMid, s.Color{}, "github-light", "github-dark")
	for name, col := range map[string]s.Color{
		"Background": ct.Background,
		"Text":       ct.Text,
		"Added":      ct.Added,
		"Deleted":    ct.Deleted,
		"Keyword":    ct.Tokens[syntax.TokenKeyword].Color,
		"String":     ct.Tokens[syntax.TokenString].Color,
		"Comment":    ct.Tokens[syntax.TokenComment].Color,
		"Function":   ct.Tokens[syntax.TokenFunction].Color,
	} {
		if !col.IsSet() || col.A == 0 {
			t.Fatalf("%s 必须为已设置非透明 1.0 style.Color: %+v", name, col)
		}
	}
	if !ct.Tokens[syntax.TokenHeading].Bold || !ct.Tokens[syntax.TokenStrong].Bold || !ct.Tokens[syntax.TokenEmphasis].Italic {
		t.Fatalf("Markdown 语法修饰样式缺失: heading=%+v strong=%+v emphasis=%+v",
			ct.Tokens[syntax.TokenHeading], ct.Tokens[syntax.TokenStrong], ct.Tokens[syntax.TokenEmphasis])
	}

	// 验证与 ui/syntax 分词器及 ui/editor.State 完整协作。
	lang := syntax.LanguageNamed("go")
	if lang == nil || lang.Tokenizer == nil {
		t.Fatal("syntax.LanguageNamed(\"go\") 不可用")
	}
	toks, _ := lang.Tokenizer.Tokenize(`func main() { return "ok" }`, 0, nil)
	if len(toks) == 0 {
		t.Fatal("Go 分词器未产出 token")
	}
	for _, tok := range toks {
		c := ct.TokenColor(tok.Kind)
		if !c.IsSet() || c.A == 0 {
			t.Fatalf("token %v 着色异常: %+v", tok.Kind, c)
		}
	}

	single := SingleModeTheme(FindDark("dracula"))
	if !single.Background.IsSet() || !single.Text.IsSet() || !single.Tokens[syntax.TokenKeyword].Color.IsSet() {
		t.Fatalf("SingleModeTheme 颜色缺少 IsSet 标记: %+v", single)
	}
	buf := editor.NewBuffer("package main\nfunc main() { return }\n")
	buf.SetLanguage(lang)
	edState := &editor.State{
		Buffer:   buf,
		Theme:    ct,
		ReadOnly: true,
	}
	tester := ui.NewTester(func() {
		editor.View(edState).Style(s.Width(s.Fill), s.Height(s.Fill))
	}, 320, 120)
	tester.Frame()
	if len(tester.Untracked()) > 0 || len(tester.OwnedWrites()) > 0 {
		t.Fatalf("editor.View 渲染存在响应式违规: untracked=%v ownedWrites=%v", tester.Untracked(), tester.OwnedWrites())
	}
}
