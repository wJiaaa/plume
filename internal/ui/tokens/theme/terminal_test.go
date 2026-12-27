// terminal_test.go 验证共享终端配色在明暗端点、Oklab 中间插值、主界面 Shell/Ink 同步与 JSON 叠加下的一致性。
package theme

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
)

func TestMixTerminalColorsEndpointsAndInterpolation(t *testing.T) {
	light := MixTerminalColors(0)
	if light.Background != TerminalLightPalette.Background || light.Foreground != TerminalLightPalette.Foreground || light.Palette != TerminalLightPalette.ANSI {
		t.Fatalf("darkMix=0 应精确命中浅色端点: got=%+v", light)
	}
	if MixTerminalColors(0.001) != light {
		t.Fatal("极小 darkMix 应复用浅色端点避免抖动")
	}

	dark := MixTerminalColors(1)
	if dark.Background != TerminalDarkPalette.Background || dark.Foreground != TerminalDarkPalette.Foreground || dark.Palette != TerminalDarkPalette.ANSI {
		t.Fatalf("darkMix=1 应精确命中深色端点: got=%+v", dark)
	}
	if MixTerminalColors(0.999) != dark {
		t.Fatal("极大 darkMix 应复用深色端点避免抖动")
	}

	mid := MixTerminalColors(0.5)
	if mid.Background == light.Background || mid.Background == dark.Background {
		t.Fatalf("darkMix=0.5 应对背景执行连续 Oklab 插值: light=%v mid=%v dark=%v", light.Background, mid.Background, dark.Background)
	}
	if mid.Palette[1] == light.Palette[1] || mid.Palette[1] == dark.Palette[1] {
		t.Fatalf("darkMix=0.5 应对 ANSI 16 色槽执行连续 Oklab 插值: light=%v mid=%v dark=%v", light.Palette[1], mid.Palette[1], dark.Palette[1])
	}
}

func TestResolveTerminalColorsFollowsPaletteShellInkAndQuantization(t *testing.T) {
	customShell := s.Hex("#182028")
	customInk := s.Hex("#E8F0F8")
	p := Palette{
		DarkMix: 0.74,
		Shell:   customShell,
		Ink:     customInk,
	}
	got := ResolveTerminalColors(p)
	if got.Background != customShell || got.CursorText != customShell {
		t.Fatalf("Shell 非透明时终端背景与光标底色应同步 Shell: got=%+v", got)
	}
	if got.Foreground != customInk || got.Cursor != customInk {
		t.Fatalf("Ink 非透明时终端前景与光标色应同步 Ink: got=%+v", got)
	}
	wantANSI := MixTerminalColors(QuantizedDarkMix(0.74)).Palette
	if got.Palette != wantANSI {
		t.Fatalf("ANSI 16 色槽应按 QuantizedDarkMix(0.74)=0.75 对齐: got=%+v want=%+v", got.Palette, wantANSI)
	}

	// 零透明 Shell/Ink 时安全回落至标准终端明暗端点。
	fallback := ResolveTerminalColors(Palette{DarkMix: 1})
	if fallback.Background != TerminalDarkPalette.Background || fallback.Foreground != TerminalDarkPalette.Foreground {
		t.Fatalf("空 Shell/Ink 应回落至标准深色终端端点: got=%+v", fallback)
	}
}

func TestApplyTerminalThemeJSONOverlayAndFallbacks(t *testing.T) {
	base := ResolveTerminalColors(Compute(false, AccentBlue, 0.5))
	if got := ApplyTerminalThemeJSON(base, ""); got != base {
		t.Fatal("空 JSON 应保留基线色板")
	}
	if got := ApplyTerminalThemeJSON(base, "{invalid"); got != base {
		t.Fatal("非法 JSON 应保留基线色板")
	}
	if got := ApplyTerminalThemeJSON(base, strings.Repeat(" ", maxTerminalThemeJSONBytes+1)); got != base {
		t.Fatal("仅空白应保留基线色板")
	}
	oversized := `{"background":"` + strings.Repeat("a", maxTerminalThemeJSONBytes) + `"}`
	if got := ApplyTerminalThemeJSON(base, oversized); got != base {
		t.Fatal("超长 JSON 应保留基线色板")
	}

	applied := ApplyTerminalThemeJSON(base, `{"background":"#141729","foreground":"#10c96f","palette":["#1c2138","#ff5c7c"]}`)
	wantBg, _ := ParseHex("#141729")
	wantFg, _ := ParseHex("#10c96f")
	wantRed, _ := ParseHex("#ff5c7c")
	if applied.Background != wantBg || applied.CursorText != wantBg {
		t.Fatalf("仅指定 background 时应同步回退 CursorText: got=%+v", applied)
	}
	if applied.Foreground != wantFg || applied.Cursor != wantFg || applied.Selection != wantFg.Alpha(0.22) {
		t.Fatalf("仅指定 foreground 时应同步回退 Cursor 与 Selection: got=%+v", applied)
	}
	if applied.Palette[1] != wantRed {
		t.Fatalf("palette[1] 应叠加为指定色: got=%+v want=%+v", applied.Palette[1], wantRed)
	}
}
