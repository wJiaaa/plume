// preferences_appearance_test.go 验证浅/深独立外观字段的向后兼容回退、代码字距范围归一化与 CodeStyle 派生。
package prefs

import (
	"encoding/json"
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
)

func TestPreferencesLightDarkIndependentAppearanceAndBackwardCompat(t *testing.T) {
	// 1. 仅含旧字段的 preferences.json 必须在加载边界单次升级到浅/深两套单轨字段。
	legacyJSON := []byte(`{"accentColor":"#FF5500","uiFont":"Inter, sans-serif","contrast":0.75}`)
	legacy := DefaultPreferences()
	if err := json.Unmarshal(legacyJSON, &legacy); err != nil {
		t.Fatalf("反序列化旧偏好失败：%v", err)
	}
	if upgraded, err := UpgradeRawPreferences(legacyJSON, &legacy); err != nil || !upgraded {
		t.Fatalf("边界升级旧偏好失败：upgraded=%v err=%v", upgraded, err)
	}
	if legacy.AccentHexFor(false) != "#FF5500" || legacy.AccentHexFor(true) != "#FF5500" {
		t.Fatalf("旧 AccentColor 应同时升级到浅/深模式：light=%q dark=%q", legacy.AccentHexFor(false), legacy.AccentHexFor(true))
	}
	if legacy.UiFontStackFor(false) != "Inter, sans-serif" || legacy.UiFontStackFor(true) != "Inter, sans-serif" {
		t.Fatalf("旧 UIFont 应同时升级到浅/深模式：light=%q dark=%q", legacy.UiFontStackFor(false), legacy.UiFontStackFor(true))
	}
	if legacy.ContrastValueFor(false) != 0.75 || legacy.ContrastValueFor(true) != 0.75 {
		t.Fatalf("旧 Contrast 应同时升级到浅/深模式：light=%v dark=%v", legacy.ContrastValueFor(false), legacy.ContrastValueFor(true))
	}

	// 2. 设置独立 Light* / Dark* 字段后，两套模式完全隔离互不干扰。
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
	if ind.UiFontStackFor(false) != "SF Pro Text" || ind.UiFontStackFor(true) != "JetBrains Sans" {
		t.Fatalf("独立浅/深 UI 字体解析错误：light=%q dark=%q", ind.UiFontStackFor(false), ind.UiFontStackFor(true))
	}
	if ind.ContrastValueFor(false) != 0.35 || ind.ContrastValueFor(true) != 0.88 {
		t.Fatalf("独立浅/深对比度解析错误：light=%v dark=%v", ind.ContrastValueFor(false), ind.ContrastValueFor(true))
	}
}

func TestPreferencesFineGrainedCodeStyleAndPointerCursor(t *testing.T) {
	def := DefaultPreferences()
	if def.UsePointerCursorEnabled() || def.InlineCodeBorderEnabled() || def.CodeLetterSpacingValue() != 0 {
		t.Fatalf("默认细项偏好不符：cursor=%v border=%v spacing=%v",
			def.UsePointerCursorEnabled(), def.InlineCodeBorderEnabled(), def.CodeLetterSpacingValue())
	}

	p := Preferences{
		UsePointerCursor:  BoolPtr(true),
		InlineCodeBorder:  BoolPtr(true),
		CodeLetterSpacing: 0.08,
	}
	if !p.UsePointerCursorEnabled() || !p.InlineCodeBorderEnabled() {
		t.Fatal("开启指针光标与行内代码描边后应返回 true")
	}
	style := p.CodeStyle()
	if !style.InlineCodeBorder || math.Abs(float64(style.LetterSpacingEm-0.08)) > 1e-5 {
		t.Fatalf("CodeStyle 应透出 InlineCodeBorder 与 CodeLetterSpacing：%+v", style)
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
			got := []string{p.AccentHexFor(false), p.AccentHexFor(true), p.LightBgHex(), p.LightFgHex(), p.DarkBgHex(), p.DarkFgHex(),
				p.ResolvedInlineCodeLightBg(), p.ResolvedInlineCodeLightFg(), p.ResolvedInlineCodeDarkBg(), p.ResolvedInlineCodeDarkFg()}
			fallback := []string{defaults.AccentHexFor(false), defaults.AccentHexFor(true), defaults.LightBgHex(), defaults.LightFgHex(), defaults.DarkBgHex(), defaults.DarkFgHex(),
				defaults.ResolvedInlineCodeLightBg(), defaults.ResolvedInlineCodeLightFg(), defaults.ResolvedInlineCodeDarkBg(), defaults.ResolvedInlineCodeDarkFg()}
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
