package appearancehost

import (
	"slices"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	"plume/internal/core/appearance"
	pluginruntime "plume/internal/plugin/runtime"
)

func sampleValidSkin(id, base string) appearance.ResolvedSkin {
	if base == "dark" {
		return appearance.ResolvedSkin{
			ID:   id,
			Name: "Dark Sample",
			Base: "dark",
			Colors: map[string]string{
				"root":        "#111318",
				"window-tint": "#11223380",
				"shell":       "#171A21",
				"sidebar":     "#13161C",
				"card":        "#1E222B",
				"ink":         "#F3F5F8",
				"ink-muted":   "#A0A8B8",
				"ink-faint":   "#7E8799",
				"accent":      "#4C8DFF",
				"accent-dim":  "#2D5BB8",
				"line":        "#2A303C",
			},
			BackdropFrom: "#13161C",
			BackdropTo:   "#171A21",
		}
	}
	return appearance.ResolvedSkin{
		ID:   id,
		Name: "Light Sample",
		Base: "light",
		Colors: map[string]string{
			"root":       "#FFFFFF",
			"shell":      "#F7F8FA",
			"sidebar":    "#F2F4F7",
			"card":       "#FFFFFF",
			"ink":        "#1A1D24",
			"ink-muted":  "#4F5666",
			"ink-faint":  "#61697A",
			"accent":     "#2563EB",
			"accent-dim": "#1D4ED8",
			"line":       "#D9DEE8",
		},
	}
}

func TestBuildThemeSkinOverrideAndAlpha(t *testing.T) {
	btnR, cardR := float32(8), float32(14)
	sk := sampleValidSkin("dark-alpha", "dark")
	sk.RadiusBtn = &btnR
	sk.RadiusCard = &cardR

	ov := BuildThemeSkinOverride(sk)
	if !ov.Dark || ov.Key != "dark-alpha" {
		t.Fatalf("unexpected override header: %+v", ov)
	}
	if ov.WindowTint.R != 0x11 || ov.WindowTint.G != 0x22 || ov.WindowTint.B != 0x33 || ov.WindowTint.A != 0x80 {
		t.Fatalf("expected translucent WindowTint #11223380, got %+v", ov.WindowTint)
	}
	if !ov.HasRadiusBtn || ov.RadiusBtn != 8 || !ov.HasRadiusCard || ov.RadiusCard != 14 {
		t.Fatalf("expected radius overrides, got btn=%v/%v card=%v/%v", ov.HasRadiusBtn, ov.RadiusBtn, ov.HasRadiusCard, ov.RadiusCard)
	}
	if !ov.HasBackdrop {
		t.Fatal("expected HasBackdrop=true")
	}
}

func TestActiveSkinOverrideCacheAndReconcile(t *testing.T) {
	a := &state.App{DataDir: t.TempDir()}
	var appliedSource mygo.ThemeSource
	a.Host.ApplyThemeSource = func(src mygo.ThemeSource) {
		appliedSource = src
	}
	popoutNotified := 0
	h := &Host{
		NotifyPopoutWindows: func() { popoutNotified++ },
	}
	Init(a, h)

	view, err := a.Appearance.Service.SetRuntimeOverride("com.plumeai.skin-studio", sampleValidSkin("studio-dark", "dark"))
	if err != nil {
		t.Fatalf("ApplyRuntimeOverride failed: %v", err)
	}
	CommitView(a, h, view, true)

	if appliedSource != mygo.ThemeDark {
		t.Fatalf("expected native ThemeDark, got %v", appliedSource)
	}
	ov1 := ActiveSkinOverride(a)
	ov2 := ActiveSkinOverride(a)
	if ov1 == nil || ov1 != ov2 {
		t.Fatalf("expected cached pointer reuse on identical key, got %p vs %p", ov1, ov2)
	}

	// onDemand 空闲退出（Phase=stopped, Status=enabled, DesiredEnabled=true）不得撤销已提交外观。
	ReconcileFromRuntime(a, h, []pluginruntime.PluginEntry{
		{ID: "com.plumeai.skin-studio", Status: "enabled", DesiredEnabled: true, Phase: "stopped"},
	})
	if !a.Appearance.View.Active.HasSkin() {
		t.Fatal("idle onDemand plugin should keep committed appearance")
	}

	// 禁用插件后应回滚覆写。
	ReconcileFromRuntime(a, h, []pluginruntime.PluginEntry{
		{ID: "com.plumeai.skin-studio", Status: "disabled", DesiredEnabled: false, Phase: "stopped"},
	})
	if a.Appearance.View.Active.HasSkin() {
		t.Fatal("disabled plugin should clear appearance override")
	}
	if ActiveSkinOverride(a) != nil {
		t.Fatal("expected nil ActiveSkinOverride after clear")
	}

	// 切换系统主题会先清除覆写再更新主题源。
	view, err = a.Appearance.Service.SetRuntimeOverride("com.plumeai.skin-studio", sampleValidSkin("studio-dark-2", "dark"))
	if err != nil {
		t.Fatalf("ApplyRuntimeOverride 2 failed: %v", err)
	}
	CommitView(a, h, view, true)
	if err := SwitchSystemTheme(a, h, mygo.ThemeLight); err != nil {
		t.Fatalf("SwitchSystemTheme failed: %v", err)
	}
	if a.Appearance.View.Active.HasSkin() {
		t.Fatal("SwitchSystemTheme should clear active override")
	}
	if a.Prefs.Theme() != string(mygo.ThemeLight) || appliedSource != mygo.ThemeLight {
		t.Fatalf("expected ThemeLight, got pref=%q applied=%v", a.Prefs.Theme(), appliedSource)
	}
	if popoutNotified == 0 {
		t.Fatal("expected popout notifications")
	}
}

func BenchmarkAppearanceOverrideCacheHit(b *testing.B) {
	a := &state.App{DataDir: b.TempDir()}
	Init(a, nil)
	view, err := a.Appearance.Service.SetRuntimeOverride("com.plumeai.skin-studio", sampleValidSkin("bench-dark", "dark"))
	if err != nil {
		b.Fatal(err)
	}
	CommitView(a, nil, view, false)
	_ = ActiveSkinOverride(a)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if ov := ActiveSkinOverride(a); ov == nil {
			b.Fatal("expected override")
		}
	}
}

func BenchmarkAppearanceOverrideCacheMiss(b *testing.B) {
	a := &state.App{DataDir: b.TempDir()}
	Init(a, nil)
	view, err := a.Appearance.Service.SetRuntimeOverride("com.plumeai.skin-studio", sampleValidSkin("bench-dark", "dark"))
	if err != nil {
		b.Fatal(err)
	}
	CommitView(a, nil, view, false)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		a.Appearance.OverrideKey = ""
		a.Appearance.OverrideVal = nil
		if ov := ActiveSkinOverride(a); ov == nil {
			b.Fatal("expected override")
		}
	}
}

func TestResolvedDarkTargetFixedAndSystemTheme(t *testing.T) {
	if ResolvedDarkTarget(nil) {
		t.Fatal("nil App 应返回 false")
	}
	a := &state.App{Prefs: prefs.NewStore(prefs.Preferences{Theme: string(mygo.ThemeDark)})}
	if !ResolvedDarkTarget(a) {
		t.Fatal("ThemeDark 应直接返回 true")
	}
	a.Prefs.SetTheme(string(mygo.ThemeLight))
	if ResolvedDarkTarget(a) {
		t.Fatal("ThemeLight 应直接返回 false")
	}

	// 无 UI 上下文时 ThemeSystem 应安全恢复 panic 并返回 false。
	a.Prefs.SetTheme(string(mygo.ThemeSystem))
	if ResolvedDarkTarget(a) {
		t.Fatal("脱离 UI 上下文时 ThemeSystem 应安全返回 false")
	}

	// 在 UI 上下文中，ThemeSystem 跟随原生窗口主题，而显式固定亮/暗不受窗口主题覆盖。
	var gotSysDark, gotFixedLight, gotSysLight, gotFixedDark bool
	ttDark := ui.NewTesterWith(func() {
		a.Prefs.SetTheme(string(mygo.ThemeSystem))
		gotSysDark = ResolvedDarkTarget(a)
		a.Prefs.SetTheme(string(mygo.ThemeLight))
		gotFixedLight = ResolvedDarkTarget(a)
	}, 200, 120, ui.TesterOptions{Dark: true})
	defer ttDark.Close()
	if !gotSysDark || gotFixedLight {
		t.Fatalf("深色窗口下解析异常：system=%v fixedLight=%v", gotSysDark, gotFixedLight)
	}

	ttLight := ui.NewTesterWith(func() {
		a.Prefs.SetTheme(string(mygo.ThemeSystem))
		gotSysLight = ResolvedDarkTarget(a)
		a.Prefs.SetTheme(string(mygo.ThemeDark))
		gotFixedDark = ResolvedDarkTarget(a)
	}, 200, 120, ui.TesterOptions{Dark: false})
	defer ttLight.Close()
	if gotSysLight || !gotFixedDark {
		t.Fatalf("浅色窗口下解析异常：system=%v fixedDark=%v", gotSysLight, gotFixedDark)
	}

	// 验证 Host.ResolvedDarkTarget 绑定到 ResolvedDarkTarget 时不会产生循环递归。
	a.Prefs.SetTheme(string(mygo.ThemeDark))
	h := &Host{ResolvedDarkTarget: func() bool { return ResolvedDarkTarget(a) }}
	if !EffectiveDarkTarget(a, h) {
		t.Fatal("绑定 ResolvedDarkTarget 后 EffectiveDarkTarget 应返回 true 且无循环调用")
	}
}

func TestSetThemeSourceAndSwitchSystemThemeNoCycle(t *testing.T) {
	SetThemeSource(nil, nil, mygo.ThemeDark)

	a := &state.App{DataDir: t.TempDir()}
	var applied []mygo.ThemeSource
	a.Host.ApplyThemeSource = func(src mygo.ThemeSource) {
		applied = append(applied, src)
	}
	popoutCalls := 0
	var h *Host
	h = &Host{
		NotifyPopoutWindows: func() { popoutCalls++ },
	}
	Init(a, h)

	var themeHits int
	var gotTheme string
	tt := ui.NewTester(func() {
		first := true
		ui.Watch(a.Prefs.Theme, func(next, _ string) {
			if first {
				first = false
				return
			}
			themeHits++
			gotTheme = next
		})
	}, 64, 64)
	defer tt.Close()
	tt.Frame()

	SetThemeSource(a, h, mygo.ThemeDark)
	tt.Frame()
	if a.Prefs.Theme() != string(mygo.ThemeDark) {
		t.Fatalf("Prefs.Theme = %q, want %q", a.Prefs.Theme(), mygo.ThemeDark)
	}
	if !slices.Equal(applied, []mygo.ThemeSource{mygo.ThemeDark}) {
		t.Fatalf("ApplyThemeSource calls = %v, want [dark]", applied)
	}
	if popoutCalls != 1 {
		t.Fatalf("NotifyPopoutWindows calls = %d, want 1", popoutCalls)
	}
	if themeHits != 1 || gotTheme != string(mygo.ThemeDark) {
		t.Fatalf("SetThemeSource 应触发 Prefs.Theme 响应式更新，got hits=%d theme=%q", themeHits, gotTheme)
	}

	// Host.SetThemeSource 绑定回 SetThemeSource 时，SwitchSystemTheme 不得递归循环。
	h.SetThemeSource = func(src mygo.ThemeSource) {
		SetThemeSource(a, h, src)
	}
	if err := SwitchSystemTheme(a, h, mygo.ThemeLight); err != nil {
		t.Fatalf("SwitchSystemTheme 失败: %v", err)
	}
	if a.Prefs.Theme() != string(mygo.ThemeLight) {
		t.Fatalf("SwitchSystemTheme 后 Prefs.Theme = %q, want light", a.Prefs.Theme())
	}
	if !slices.Equal(applied, []mygo.ThemeSource{mygo.ThemeDark, mygo.ThemeLight}) {
		t.Fatalf("SwitchSystemTheme 后 ApplyThemeSource calls = %v", applied)
	}
}

func TestSetWindowVibrancyAndFontSmoothingPreference(t *testing.T) {
	SetWindowVibrancy(nil, true)
	SetFontSmoothingPreference(nil, false, "restart")

	a := &state.App{DataDir: t.TempDir(), Prefs: prefs.NewStore(prefs.DefaultPreferences())}
	var vibrancyCalls []bool
	var fontCalls []bool
	a.Host.SetVibrancy = func(on bool) { vibrancyCalls = append(vibrancyCalls, on) }
	a.Host.SetFontSmoothing = func(on bool) { fontCalls = append(fontCalls, on) }

	// 1. SetWindowVibrancy：能力开启时变更写偏好、回调宿主、发信号，重复相同值幂等跳过；无能力时仅落盘意图不调宿主钩子。
	a.SetWindowVibrancySupported(true)
	var vibHits, smoothHits int
	var gotVib, gotSmooth bool
	tt := ui.NewTester(func() {
		firstVib := true
		ui.Watch(a.Prefs.VibrancyEnabled, func(next, _ bool) {
			if firstVib {
				firstVib = false
				return
			}
			vibHits++
			gotVib = next
		})
		firstSmooth := true
		ui.Watch(a.Prefs.FontSmoothingEnabled, func(next, _ bool) {
			if firstSmooth {
				firstSmooth = false
				return
			}
			smoothHits++
			gotSmooth = next
		})
	}, 64, 64)
	defer tt.Close()
	tt.Frame()

	SetWindowVibrancy(a, false)
	tt.Frame()
	if a.Prefs.Vibrancy() == nil || *a.Prefs.Vibrancy() {
		t.Fatalf("Vibrancy 应更新为 false，实际 %v", a.Prefs.Vibrancy())
	}
	if !slices.Equal(vibrancyCalls, []bool{false}) {
		t.Fatalf("SetVibrancy calls = %v, want [false]", vibrancyCalls)
	}
	if vibHits != 1 || gotVib {
		t.Fatalf("SetWindowVibrancy 应触发 Prefs.VibrancyEnabled 响应式更新，got hits=%d val=%v", vibHits, gotVib)
	}
	SetWindowVibrancy(a, false)
	if !slices.Equal(vibrancyCalls, []bool{false}) {
		t.Fatalf("重复设置相同 Vibrancy 不应重复回调：%v", vibrancyCalls)
	}
	a.SetWindowVibrancySupported(false)
	SetWindowVibrancy(a, true)
	if !a.Prefs.VibrancyEnabled() {
		t.Fatal("无材质能力时写入偏好意图仍应更新为 true")
	}
	if !slices.Equal(vibrancyCalls, []bool{false}) {
		t.Fatalf("无材质能力时不应调用 Host.SetVibrancy：%v", vibrancyCalls)
	}

	// 2. SetFontSmoothingPreference：默认关闭时传 false 幂等空操作；切 true 时落盘、回调并入队重启 Toast。
	SetFontSmoothingPreference(a, false, "重启后生效")
	if len(fontCalls) != 0 || len(a.PendingToasts) != 0 {
		t.Fatalf("幂等设置字体平滑不应触发回调或 Toast：calls=%v toasts=%+v", fontCalls, a.PendingToasts)
	}

	SetFontSmoothingPreference(a, true, "重启后生效")
	tt.Frame()
	if a.Prefs.FontSmoothing() == nil || !a.Prefs.FontSmoothingEnabled() {
		t.Fatalf("FontSmoothing 应为 true，实际 %v", a.Prefs.FontSmoothing())
	}
	if !slices.Equal(fontCalls, []bool{true}) {
		t.Fatalf("SetFontSmoothing calls = %v, want [true]", fontCalls)
	}
	if len(a.PendingToasts) != 1 || a.PendingToasts[0].Title != "重启后生效" {
		t.Fatalf("切换字体平滑应推送重启 Toast，实际 %+v", a.PendingToasts)
	}
	if smoothHits != 1 || !gotSmooth {
		t.Fatalf("SetFontSmoothingPreference 应触发 Prefs.FontSmoothingEnabled 响应式更新，got hits=%d val=%v", smoothHits, gotSmooth)
	}

	// 空 toast 文案时不入队空 Toast。
	SetFontSmoothingPreference(a, false, "")
	if !slices.Equal(fontCalls, []bool{true, false}) {
		t.Fatalf("切回 false 后 SetFontSmoothing calls = %v", fontCalls)
	}
	if len(a.PendingToasts) != 1 {
		t.Fatalf("空重启提示不应新增 Toast，实际 %+v", a.PendingToasts)
	}
}
