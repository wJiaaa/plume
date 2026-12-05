// settings_appearance_wave2_test.go 无头验证外观页浅/深独立主题预设、行内代码描边、代码字距、
// 指针光标开关以及整页「恢复默认」将 FontSmoothing 置为 false 并通知宿主。
package appearance

import (
	"slices"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/skinstudio"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func newAppearanceTestApp(darkTarget *bool) (*state.App, *[]bool) {
	var fontSmoothCalls []bool
	a := &state.App{
		Prefs: state.DefaultPreferences(),
	}
	a.SetFontSmoothing = func(on bool) {
		fontSmoothCalls = append(fontSmoothCalls, on)
	}
	a.Bus.ActiveStudioSkin = func() (skinstudio.StudioSkin, bool) { return skinstudio.StudioSkin{}, false }
	a.Bus.ActiveSkinOverride = func() *theme.SkinOverride { return nil }
	a.Bus.ApplySkinStudioID = func(*string) bool { return false }
	a.Bus.ResolvedDarkTarget = func(*ui.Context) bool { return *darkTarget }
	a.Bus.SetThemeSource = func(src mygo.ThemeSource) { a.Prefs.Theme = string(src) }
	a.Bus.NotifyPopoutWindows = func() {}
	a.Bus.SetFontSmoothingPreference = func(on bool, _ string) {
		a.Prefs.FontSmoothing = state.BoolPtr(on)
		a.SetFontSmoothing(on)
	}
	a.Bus.SetWindowVibrancy = func(on bool) {
		a.Prefs.Vibrancy = state.BoolPtr(on)
	}
	return a, &fontSmoothCalls
}

func TestAppearanceIndependentPresetsControlsAndResetFontSmoothingFalse(t *testing.T) {
	darkMode := false
	a, fontSmoothCalls := newAppearanceTestApp(&darkMode)
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	m := locales.In("zh-Hans")

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Scroll(c.Key("test-app-scroll")).Fill().Children(func() {
			ui.Column(c).FillWidth().Padding(16).Gap(16).Children(func() {
				BuildAppearancePage(a, c, p, m)
			})
		})
	}, 960, 2200)
	tester.Frame()

	// 1. 浅色模式下点选 Sage 预设，仅更新 Light*，绝不污染 Dark*。
	if err := tester.Click("Sage"); err != nil {
		t.Fatalf("浅色模式点击 Sage 预设失败：%v", err)
	}
	tester.Frame()
	if a.Prefs.LightAccentColor != "#1F9D6B" || a.Prefs.LightBackground != "#F4F9F6" || a.Prefs.DarkAccentColor != "" || a.Prefs.DarkBackground != "" {
		t.Fatalf("浅色预设不应写入 Dark*：light=(%q,%q) dark=(%q,%q)",
			a.Prefs.LightAccentColor, a.Prefs.LightBackground, a.Prefs.DarkAccentColor, a.Prefs.DarkBackground)
	}

	// 2. 切到深色模式并点选 Moss 预设，仅更新 Dark*，保留浅色 Sage 配置。
	darkMode = true
	tester.Frame()
	if err := tester.Click("Moss"); err != nil {
		t.Fatalf("深色模式点击 Moss 预设失败：%v", err)
	}
	tester.Frame()
	if a.Prefs.DarkAccentColor != "#3ECF8E" || a.Prefs.DarkBackground != "#121614" || a.Prefs.LightAccentColor != "#1F9D6B" {
		t.Fatalf("深色预设应独立更新 Dark* 且保留 Light*：light=%q dark=(%q,%q)",
			a.Prefs.LightAccentColor, a.Prefs.DarkAccentColor, a.Prefs.DarkBackground)
	}

	// 3. 验证「行内代码描边」「代码字距」「使用指针光标」控件渲染并生效。
	clickSwitch := func(name string) {
		t.Helper()
		for _, info := range tester.AccessAll() {
			if info.Role == ui.RoleSwitch && info.Name == name {
				tester.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
				return
			}
		}
		t.Fatalf("找不到 RoleSwitch %q", name)
	}
	clickSwitch("行内代码描边")
	clickSwitch("使用指针光标")
	tester.Frame()
	if !a.Prefs.InlineCodeBorderEnabled() || !a.Prefs.CodeStyle().InlineCodeBorder {
		t.Fatal("开启行内代码描边后 Prefs 与 CodeStyle 应同步为 true")
	}
	if !a.Prefs.UsePointerCursorEnabled() {
		t.Fatal("开启使用指针光标后应返回 true")
	}
	if _, ok := tester.Find("代码字距"); !ok {
		t.Fatalf("外观页应渲染「代码字距」设置项，texts=%v", tester.Texts())
	}
	if err := tester.Click("会话末尾"); err != nil {
		t.Fatalf("点击待办清单位置「会话末尾」失败：%v", err)
	}
	tester.Frame()
	if !a.Prefs.TodoInTranscript() || a.Prefs.TodoPosition != "transcript" {
		t.Fatalf("切到会话末尾后 TodoPosition 应为 transcript，实际=%q", a.Prefs.TodoPosition)
	}

	// 4. 点击整页底部的「恢复默认」（页面上方代码区也有同名按钮，故选取最底部按钮），
	// 验证所有独立外观项复位（含背景图与磨砂）、先清空背景偏好再调 ApplySkinStudioID(nil) 清缓存，
	// 且 FontSmoothing 恢复为 false 并调用 SetFontSmoothing(false)。
	resetAppliedSkinNil := false
	bgClearedBeforeSkinClear := false
	a.Bus.ApplySkinStudioID = func(id *string) bool {
		if id == nil {
			resetAppliedSkinNil = true
			bgClearedBeforeSkinClear = a.Prefs.ChatBackground == nil && !a.Prefs.GrainEnabled()
		}
		return false
	}
	a.Prefs.CodeLetterSpacing = 0.06
	a.Prefs.FontSmoothing = state.BoolPtr(true)
	a.Prefs.Grain = "grain"
	a.Prefs.ChatBackground = &state.ChatBackgroundPrefs{
		File:      "chat-123.png",
		Fit:       "tile",
		Strength:  0.38,
		Effect:    "dither",
		OnNewChat: state.BoolPtr(true),
		InChat:    state.BoolPtr(true),
	}
	tester.Frame()
	var resetRect ui.Rect
	foundReset := false
	for _, info := range tester.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == "恢复默认" {
			if !foundReset || info.Bounds.Y > resetRect.Y {
				resetRect = info.Bounds
				foundReset = true
			}
		}
	}
	if !foundReset {
		t.Fatal("找不到整页底部「恢复默认」按钮")
	}
	tester.ClickAt(resetRect.X+resetRect.W/2, resetRect.Y+resetRect.H/2)
	tester.Frame()
	if a.Prefs.LightAccentColor != "" || a.Prefs.DarkAccentColor != "" || a.Prefs.CodeLetterSpacing != 0 || a.Prefs.InlineCodeBorderEnabled() || a.Prefs.UsePointerCursorEnabled() {
		t.Fatalf("恢复默认后新增外观偏好未清空：%+v", a.Prefs)
	}
	if a.Prefs.GrainEnabled() || a.Prefs.ChatBackground != nil {
		t.Fatalf("恢复默认后应同步清空磨砂与首页背景：grain=%v bg=%+v", a.Prefs.GrainEnabled(), a.Prefs.ChatBackground)
	}
	if !resetAppliedSkinNil || !bgClearedBeforeSkinClear {
		t.Fatalf("恢复默认应先清空背景偏好再经 ApplySkinStudioID(nil) 触发 ClearBackdropCache：called=%v clearedBefore=%v", resetAppliedSkinNil, bgClearedBeforeSkinClear)
	}
	if a.Prefs.FontSmoothing == nil || *a.Prefs.FontSmoothing != false || a.Prefs.FontSmoothingEnabled() {
		t.Fatalf("恢复默认后 FontSmoothing 应对齐 Electron 置为 false：got=%v", a.Prefs.FontSmoothing)
	}
	if !slices.Equal(*fontSmoothCalls, []bool{false}) {
		t.Fatalf("恢复默认应调用 SetFontSmoothing(false)，实际回调=%v", *fontSmoothCalls)
	}
}
