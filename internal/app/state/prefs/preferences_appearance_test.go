// preferences_appearance_test.go 验证浅/深独立外观字段解析、代码字距范围归一化与 CodeStyle 派生。
package prefs

import (
	"encoding/json"
	"math"
	"testing"

	s "github.com/egoist/mygo/style"

	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/markdownstyle"
)

func TestPreferencesLightDarkIndependentAppearance(t *testing.T) {
	// 设置独立 Light* / Dark* 字段后，两套模式完全隔离互不干扰。
	lc, dc := 0.35, 0.88
	ind := Preferences{
		LightAccentColor: "#1F9D6B",
		DarkAccentColor:  "#3ECF8E",
		LightUIFont:      "SF Pro Text",
		DarkUIFont:       "JetBrains Sans",
		LightContrast:    &lc,
		DarkContrast:     &dc,
	}
	if ind.ResolvedAccentColorFor(false) != s.Hex("#1F9D6B") || ind.ResolvedAccentColorFor(true) != s.Hex("#3ECF8E") {
		t.Fatalf("独立浅/深强调色解析错误：light=%v dark=%v", ind.ResolvedAccentColorFor(false), ind.ResolvedAccentColorFor(true))
	}
	indStore := NewStore(ind)
	if indStore.UiFontStackFor(false) != "SF Pro Text" || indStore.UiFontStackFor(true) != "JetBrains Sans" {
		t.Fatalf("独立浅/深 UI 字体解析错误：light=%q dark=%q", indStore.UiFontStackFor(false), indStore.UiFontStackFor(true))
	}
	if ind.ContrastValueFor(false) != 0.35 || ind.ContrastValueFor(true) != 0.88 {
		t.Fatalf("独立浅/深对比度解析错误：light=%v dark=%v", ind.ContrastValueFor(false), ind.ContrastValueFor(true))
	}
}

func TestPreferencesFineGrainedCodeStyleAndPointerCursor(t *testing.T) {
	def := DefaultPreferences()
	if def.UsePointerCursorEnabled() || def.CodeStyle().InlineCodeBorder || def.CodeStyle().InlineCode.Mode != codetheme.InlineModeApp || def.CodeLetterSpacingValue() != 0 {
		t.Fatalf("默认细项偏好不符：cursor=%v codeStyle=%+v spacing=%v",
			def.UsePointerCursorEnabled(), def.CodeStyle(), def.CodeLetterSpacingValue())
	}

	custom := markdownstyle.Preset(markdownstyle.PresetAiry)
	custom.InlineStyle = markdownstyle.InlineOutline
	custom.InlineColorMode = markdownstyle.ColorCustom
	p := Preferences{
		UsePointerCursor:  BoolPtr(true),
		CodeLetterSpacing: 0.08,
	}
	p.SetMarkdownStyle(MarkdownStylePref{
		Source:      MarkdownCustom,
		Preset:      markdownstyle.PresetAiry,
		Custom:      &custom,
		LocalSource: MarkdownCustom,
	})
	if !p.UsePointerCursorEnabled() {
		t.Fatal("开启指针光标后应返回 true")
	}
	style := p.CodeStyle()
	if !style.InlineCodeBorder || style.InlineCode.Mode != codetheme.InlineModeCustom || math.Abs(float64(style.LetterSpacingEm-0.08)) > 1e-5 {
		t.Fatalf("CodeStyle 应由 MarkdownStyle 派生 InlineCodeBorder/InlineCode.Mode 并透出 CodeLetterSpacing：%+v", style)
	}
	snap := p.CodeAppearanceSnap(false)
	if !snap.InlineBorder || snap.InlineMode != codetheme.InlineModeCustom {
		t.Fatalf("CodeAppearanceSnap 应由 MarkdownStyle 派生 InlineBorder/InlineMode：%+v", snap)
	}

	// 越界与 NaN 应安全夹紧到 [-0.05, 0.20] / 0。
	if v := (Preferences{CodeLetterSpacing: -0.5}).CodeLetterSpacingValue(); v != MinCodeLetterSpacingEm {
		t.Fatalf("下限夹紧失败：got=%v", v)
	}
	if v := (Preferences{CodeLetterSpacing: 0.9}).CodeLetterSpacingValue(); v != MaxCodeLetterSpacingEm {
		t.Fatalf("上限夹紧失败：got=%v", v)
	}
	if v := (Preferences{CodeLetterSpacing: float32(math.NaN())}).CodeLetterSpacingValue(); v != 0 {
		t.Fatalf("NaN 应归零：got=%v", v)
	}
}

func TestPreferencesCustomBaseColorsUseSetStyleColors(t *testing.T) {
	p := Preferences{
		LightBackground: "#F8F9FA",
		LightForeground: "#1A1A1A",
		DarkBackground:  "#121316",
		DarkForeground:  "#EAECEF",
	}
	base := p.CustomBaseColors()
	if !base.HasCustom() {
		t.Fatal("已配置自定义基底色时 HasCustom 应为 true")
	}
	if !base.LightBg.IsSet() || base.LightBg != s.Hex("#F8F9FA") ||
		!base.LightFg.IsSet() || base.LightFg != s.Hex("#1A1A1A") ||
		!base.DarkBg.IsSet() || base.DarkBg != s.Hex("#121316") ||
		!base.DarkFg.IsSet() || base.DarkFg != s.Hex("#EAECEF") {
		t.Fatalf("CustomBaseColors 颜色解析或 IsSet 标记异常：%+v", base)
	}
}

func TestPreferencesColorNormalizationMatchesHistoricalInputs(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{" #aBc ", "#AABBCC"}, {"fFaA09", "#FFAA09"}, {"#12", ""}, {"#ggg", ""}, {"", ""},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			p := Preferences{LightAccentColor: tc.raw, DarkAccentColor: tc.raw, LightBackground: tc.raw, DarkBackground: tc.raw,
				LightForeground: tc.raw, DarkForeground: tc.raw, InlineCodeLightBg: tc.raw, InlineCodeLightFg: tc.raw,
				InlineCodeDarkBg: tc.raw, InlineCodeDarkFg: tc.raw}
			defaults := Preferences{}
			st := NewStore(p)
			defStore := NewStore(defaults)
			got := []string{st.AccentHexFor(false), st.AccentHexFor(true), st.LightBgHex(), st.LightFgHex(), st.DarkBgHex(), st.DarkFgHex(),
				st.ResolvedInlineCodeLightBg(), st.ResolvedInlineCodeLightFg(), st.ResolvedInlineCodeDarkBg(), st.ResolvedInlineCodeDarkFg()}
			fallback := []string{defStore.AccentHexFor(false), defStore.AccentHexFor(true), defStore.LightBgHex(), defStore.LightFgHex(), defStore.DarkBgHex(), defStore.DarkFgHex(),
				defStore.ResolvedInlineCodeLightBg(), defStore.ResolvedInlineCodeLightFg(), defStore.ResolvedInlineCodeDarkBg(), defStore.ResolvedInlineCodeDarkFg()}
			for i, value := range got {
				want := tc.want
				if want == "" {
					want = fallback[i]
				}
				if value != want {
					t.Errorf("字段 %d got=%q want=%q", i, value, want)
				}
			}
		})
	}
}

func TestPreferencesHomePixelFoxDefaultAndLegacyJSON(t *testing.T) {
	if !DefaultPreferences().HomePixelFoxEnabled() {
		t.Fatal("默认偏好应开启首页小狐狸")
	}
	var legacy Preferences
	if err := json.Unmarshal([]byte(`{"theme":"system","wideChat":false}`), &legacy); err != nil {
		t.Fatalf("解析旧偏好 JSON 失败: %v", err)
	}
	if !legacy.HomePixelFoxEnabled() {
		t.Fatal("旧偏好文件缺少 homePixelFox 字段时必须按开启处理")
	}
	off := Preferences{HomePixelFox: BoolPtr(false)}
	raw, err := json.Marshal(off)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	var loaded Preferences
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
	if loaded.HomePixelFoxEnabled() {
		t.Fatal("关闭首页小狐狸后读回必须仍为 false")
	}
}
