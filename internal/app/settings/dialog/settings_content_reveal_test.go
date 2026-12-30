// settings_content_reveal_test.go 验证设置页切换方向推导与外置 HTML WebView 设置页的精确识别守卫。
package dialog

import (
	"testing"

	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
)

func TestSettingsSectionSwitchDirAndWebViewGuard(t *testing.T) {
	if got := settingsSectionSwitchDir(statenav.SecGeneral, statenav.SecGeneral); got != 0 {
		t.Fatalf("同页切换方向应为 0，实际=%d", got)
	}
	if got := settingsSectionSwitchDir(statenav.SecGeneral, statenav.SecAppearance); got != 1 {
		t.Fatalf("向下切设置页应返回 +1，实际=%d", got)
	}
	if got := settingsSectionSwitchDir(statenav.SecStorage, statenav.SecGeneral); got != -1 {
		t.Fatalf("向上切设置页应返回 -1，实际=%d", got)
	}
	if got := settingsSectionSwitchDir(statenav.SecGeneral, statenav.SettingsSectionID("ext-settings:demo")); got != 1 {
		t.Fatalf("切入外部插件设置页应返回 +1，实际=%d", got)
	}
	if got := settingsSectionSwitchDir(statenav.SettingsSectionID("ext-settings:demo"), statenav.SecGeneral); got != -1 {
		t.Fatalf("从外部插件设置页切回顶部应返回 -1，实际=%d", got)
	}

	v := newView(&state.App{}, &Host{Deps: Deps{
		Plugins: &PluginSlotsHost{
			IsHTMLSettings: func(pluginID string) bool {
				return pluginID == "com.example.html-settings"
			},
		},
	}})
	if !v.isHTMLWebViewSettingsSection(statenav.SettingsSectionID("ext-settings:com.example.html-settings")) {
		t.Fatalf("外置 HTML 设置页应识别为 WKWebView 页面以防 OpHole 闪烁")
	}
	if v.isHTMLWebViewSettingsSection(statenav.SettingsSectionID("ext-settings:com.plumeai.hooks")) {
		t.Fatalf("外置 TSX/声明式设置页不应误判为 WKWebView 页，应保留切页滑入动效")
	}
	for _, sec := range []statenav.SettingsSectionID{statenav.SecUsage, statenav.SecGeneral, statenav.SecAppearance, statenav.SecModels, statenav.SecPlugins, statenav.SecStorage} {
		if v.isHTMLWebViewSettingsSection(sec) {
			t.Fatalf("原生 MyGo 设置页 %q 不应被误判为 WKWebView 页", sec)
		}
	}
}
