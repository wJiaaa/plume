// external_skins_test.go 端到端验证外部静态皮肤从 SkinManifest 转换到 BuildThemeSkinOverride 与 theme.ApplySkin 的 window-tint 语义。
package appearance_test

import (
	"testing"

	"github.com/wJiaaa/plume/pkg/uischema"

	appearancehost "plume/internal/app/shell/hosts/appearance"
	"plume/internal/core/appearance"
	"plume/internal/ui/tokens/theme"
)

func TestExternalSkinManifestWindowTintFallbackAndAlphaPreservation(t *testing.T) {
	// 1. 省略 window-tint（即使显式提供 bgRoot/root）：不得用不透明 root 填充 window-tint，
	// 经 BuildThemeSkinOverride -> theme.ApplySkin 后必须按明暗回退到默认半透明材质叠色（A < 255）。
	smOmitted, err := uischema.DecodeSkinManifest([]byte(`{
		"id": "mist",
		"name": "Mist",
		"light": {"bgRoot": "#F2F5FA", "bgMain": "#FFFFFF", "accent": "#2563EB"},
		"dark": {"root": "#151922", "shell": "#10131A", "accent": "#4B7CF5"}
	}`))
	if err != nil {
		t.Fatalf("decode omitted window-tint manifest: %v", err)
	}
	omittedSkins, err := appearance.ConvertPluginSkinManifest("vendor.mist", smOmitted)
	if err != nil || len(omittedSkins) != 2 {
		t.Fatalf("convert omitted manifest failed: len=%d err=%v", len(omittedSkins), err)
	}
	for _, st := range omittedSkins {
		if raw, exists := st.Skin.Colors["window-tint"]; exists || raw != "" {
			t.Fatalf("base=%s 省略 window-tint 时不应自动写入 colors[window-tint]，got=%q", st.Base, raw)
		}
		ov := appearancehost.BuildThemeSkinOverride(st.Skin)
		if ov.WindowTint.A != 0 {
			t.Fatalf("base=%s 省略 window-tint 时 SkinOverride.WindowTint.A 应为 0，got=%+v", st.Base, ov.WindowTint)
		}
		isDark := st.Base == "dark"
		basePal := theme.Compute(isDark, theme.AccentBlue, 0.5)
		applied := theme.ApplySkin(basePal, ov)
		wantAlpha := float32(0.80)
		if isDark {
			wantAlpha = 0.76
		}
		wantTint := applied.WindowBg.Alpha(wantAlpha)
		if applied.WindowTint != wantTint || applied.WindowTint.A == 255 {
			t.Fatalf("base=%s 省略 window-tint 应回退默认半透明叠色而非 A=255：got=%+v want=%+v",
				st.Base, applied.WindowTint, wantTint)
		}
		if outer := applied.WindowOuterColorFor("darwin", true); outer != wantTint {
			t.Fatalf("base=%s darwin vibrancy 外圈应使用默认半透明叠色：got=%+v want=%+v", st.Base, outer, wantTint)
		}
	}

	// 2. 显式提供半透明 #11223380（同时覆测 window-tint 与 windowTint 两种键名）：
	// 必须完整保留 A == 0x80，通过 ValidateResolvedSkin -> BuildThemeSkinOverride -> theme.ApplySkin 全链路不丢失。
	cases := []struct {
		name     string
		tokenKey string
		hexRaw   string
		wantA    uint8
	}{
		{name: "kebab_window_tint", tokenKey: "window-tint", hexRaw: "#11223380", wantA: 0x80},
		{name: "camel_windowTint", tokenKey: "windowTint", hexRaw: "#11223380", wantA: 0x80},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sm, err := uischema.DecodeSkinManifest([]byte(`{
				"id": "glass",
				"name": "Glass",
				"dark": {"bgRoot": "#15192280", "` + tc.tokenKey + `": "` + tc.hexRaw + `", "accent": "#4B7CF5"}
			}`))
			if err != nil {
				t.Fatalf("decode manifest: %v", err)
			}
			items, err := appearance.ConvertPluginSkinManifest("vendor.glass", sm)
			if err != nil || len(items) != 1 {
				t.Fatalf("convert failed: len=%d err=%v", len(items), err)
			}
			sk := items[0].Skin
			if sk.Colors["window-tint"] != "#11223380" {
				t.Fatalf("window-tint 应规范保留半透明 #11223380，got=%q", sk.Colors["window-tint"])
			}
			// 核心通道 root 仍保持不透明 #RRGGBB。
			if sk.Colors["root"] != "#151922" {
				t.Fatalf("核心通道 root 仍应强制不透明 #151922，got=%q", sk.Colors["root"])
			}
			ov := appearancehost.BuildThemeSkinOverride(sk)
			if ov.WindowTint.R != 0x11 || ov.WindowTint.G != 0x22 || ov.WindowTint.B != 0x33 || ov.WindowTint.A != tc.wantA {
				t.Fatalf("BuildThemeSkinOverride 应保留 RGBA(0x11,0x22,0x33,0x%02X)，got=%+v", tc.wantA, ov.WindowTint)
			}
			applied := theme.ApplySkin(theme.Compute(true, theme.AccentBlue, 0.5), ov)
			if applied.WindowTint.R != 0x11 || applied.WindowTint.G != 0x22 || applied.WindowTint.B != 0x33 || applied.WindowTint.A != tc.wantA {
				t.Fatalf("theme.ApplySkin 应保留显式 window-tint Alpha=0x%02X，got=%+v", tc.wantA, applied.WindowTint)
			}
			if darwinOuter := applied.WindowOuterColorFor("darwin", true); darwinOuter.A != tc.wantA {
				t.Fatalf("darwin vibrancy 外圈应精确保留 Alpha=0x%02X，got=%+v", tc.wantA, darwinOuter)
			}
			winOuter := applied.WindowOuterColorFor("windows", true)
			if winOuter.A == 0 || winOuter.A >= tc.wantA {
				t.Fatalf("windows vibrancy 外圈应按平台比例进一步压低透明：gotA=%d want<(0,%d)", winOuter.A, tc.wantA)
			}
		})
	}
}
