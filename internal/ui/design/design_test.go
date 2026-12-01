package design

import (
	"testing"
	"time"
)

func TestConstantsAndSidebarWidth(t *testing.T) {
	if AppName != "Plume" || AppVersion != "0.1.0" {
		t.Fatalf("品牌常量异常：name=%q version=%q", AppName, AppVersion)
	}
	if len(AccentPresets) != 5 || AccentPresets[0].Name != "Plume 蓝" {
		t.Fatalf("强调色预设下标漂移：%+v", AccentPresets)
	}
	cases := []struct {
		in, want float32
	}{
		{0, SidebarDefaultWidth},
		{-10, SidebarDefaultWidth},
		{180, SidebarMinWidth},
		{300, 300},
		{500, SidebarMaxWidth},
	}
	for _, tc := range cases {
		if got := NormalizeSidebarWidth(tc.in); got != tc.want {
			t.Fatalf("NormalizeSidebarWidth(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestPaletteAndTransitions(t *testing.T) {
	light := PlumePalette(false, AccentPresets[0].Color, 0.6)
	dark := PlumePalette(true, AccentPresets[0].Color, 0.6)
	if light.Dark || !dark.Dark {
		t.Fatalf("深浅色板标志异常：light=%v dark=%v", light.Dark, dark.Dark)
	}
	if light.RBtn != CornerRadius || dark.RCard != CornerRadius*1.5 {
		t.Fatalf("圆角梯度异常：rBtn=%v rCard=%v", light.RBtn, dark.RCard)
	}
	if ReturnGlideDuration != 420*time.Millisecond {
		t.Fatalf("回底滑行时长应为 420ms，实际 %v", ReturnGlideDuration)
	}
	tr := BackToLatestTransition()
	if tr.Enter == nil || tr.Enter.Y != 6 || tr.Enter.Opacity != 0 {
		t.Fatalf("入场过渡异常：%+v", tr.Enter)
	}
	if tr.Exit == nil || tr.Exit.Y != 0 || tr.Exit.Opacity != 0 {
		t.Fatalf("退场过渡异常：%+v", tr.Exit)
	}
}
