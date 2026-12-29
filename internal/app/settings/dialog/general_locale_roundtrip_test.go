// general_locale_roundtrip_test.go 验证常规偏好与请求重试子页在中文→英文→中文热切换时零重建原位更新并保留重试面板展开态。
package dialog

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestGeneralAndRetryLocaleRoundTrip(t *testing.T) {
	app := newNarrowSettingsApp(t)
	host := newNarrowSettingsHost()
	host.UIState().SetRetryOpenKind(llm.FailureNetwork)
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		pal := theme.Compute(false, theme.AccentBlue, 0.5)
		pal.Reduced = true
		theme.Bind(theme.StaticReader(pal))
		ui.ScrollView().Key("general-locale-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(24)).Children(func() {
				newView(app, host).buildGeneralPage()
			})
		})
	}, 920, 2200)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()

	zhWanted := []string{
		zh.SettingsNavGeneral(),
		zh.SettingsLanguageGroup(),
		zh.SettingsGeneralBehaviorGroup(),
		zh.SettingsAutoTitleTitle(),
		zh.SettingsThinkingEffortTitle(),
		zh.SettingsGeneralPermissionsGroup(),
		zh.SettingsPermissionAsk(),
		zh.SettingsGeneralRetryGroup(),
		zh.SettingsRetryNetworkTitle(),
		zh.SettingsRetryUpstreamTitle(),
		zh.SettingsRetryTimes(),
		zh.SettingsRetrySpacing(),
		zh.SettingsRetryTimesUnit(),
		zh.SettingsRetrySecUnit(),
	}
	enWanted := []string{
		en.SettingsNavGeneral(),
		en.SettingsLanguageGroup(),
		en.SettingsGeneralBehaviorGroup(),
		en.SettingsAutoTitleTitle(),
		en.SettingsThinkingEffortTitle(),
		en.SettingsGeneralPermissionsGroup(),
		en.SettingsPermissionAsk(),
		en.SettingsGeneralRetryGroup(),
		en.SettingsRetryNetworkTitle(),
		en.SettingsRetryUpstreamTitle(),
		en.SettingsRetryTimes(),
		en.SettingsRetrySpacing(),
		en.SettingsRetryTimesUnit(),
		en.SettingsRetrySecUnit(),
	}
	for _, want := range zhWanted {
		if !tt.HasText(want) {
			t.Fatalf("初始中文态常规/重试页缺少词条 %q，texts=%v", want, tt.Texts())
		}
	}

	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切换英文触发常规/重试页根视图重建：rootBuilds=%d", rootBuilds)
	}
	if host.UIState().RetryOpenKind != llm.FailureNetwork {
		t.Fatalf("切换英文后请求重试折叠面板展开态丢失：got=%q", host.UIState().RetryOpenKind)
	}
	for _, want := range enWanted {
		if !tt.HasText(want) {
			t.Fatalf("切换英文后未原位更新词条 %q，texts=%v", want, tt.Texts())
		}
	}
	for _, stale := range zhWanted {
		if tt.HasText(stale) {
			t.Fatalf("切换英文后残留中文词条 %q", stale)
		}
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切回中文触发常规/重试页根视图重建：rootBuilds=%d", rootBuilds)
	}
	if host.UIState().RetryOpenKind != llm.FailureNetwork {
		t.Fatalf("切回中文后请求重试折叠面板展开态丢失：got=%q", host.UIState().RetryOpenKind)
	}
	for _, want := range zhWanted {
		if !tt.HasText(want) {
			t.Fatalf("切回中文后未恢复词条 %q", want)
		}
	}

	assertCleanDialogInternalSignals(t, tt)
}
