// open_plugin_settings_v210_test.go 验证 openPluginSettings 命中独立设置分组导航项时直跳 ext-settings:<id> 并重置插件市场瞬态。
package dialog

import (
	"testing"

	stateplugins "plume/internal/app/state/extensions/plugins"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func TestOpenPluginSettingsJumpsToGroupedNavEntryAndResetsTransient(t *testing.T) {
	app := newNarrowSettingsApp(t)
	host := newNarrowSettingsHost()
	host.Plugins = &PluginSlotsHost{
		SettingsNavEntries: func(locales.Messages) []stateplugins.SettingsNavEntry {
			return []stateplugins.SettingsNavEntry{{
				GroupID:   SettingsNavGroups[0].ID,
				SectionID: externalSettingsSectionPrefix + "com.plumeai.hooks",
				PluginID:  "com.plumeai.hooks",
				Title:     "钩子",
				Subtitle:  "管理生命周期钩子",
				Icon:      icons.Webhook,
			}}
		},
	}

	v := &view{app: app, host: host}
	// 先模拟用户处在插件市场详情页。
	app.AgentRuntime.SettingsPluginsActive = true
	v.pluginsState().OpenDetail("com.plumeai.other")

	// 1. 声明了独立分组导航项的插件直跳 ext-settings:<id> 并清空插件市场瞬态。
	v.openPluginSettings("com.plumeai.hooks")
	if !app.Settings.SettingsOpen || app.Settings.SettingsSection != statenav.SettingsSectionID(externalSettingsSectionPrefix+"com.plumeai.hooks") {
		t.Fatalf("expected direct jump to ext-settings:com.plumeai.hooks, got open=%v sec=%q", app.Settings.SettingsOpen, app.Settings.SettingsSection)
	}
	if app.AgentRuntime.SettingsPluginsActive {
		t.Fatal("jumping to grouped external settings must clear SettingsPluginsActive")
	}

	// 2. 未声明独立分组导航项的插件保留原打开 SecPlugins 详情页行为。
	v.openPluginSettings("com.plumeai.unlisted")
	if app.Settings.SettingsSection != statenav.SecPlugins || !app.AgentRuntime.SettingsPluginsActive {
		t.Fatalf("unlisted plugin should open SecPlugins detail: sec=%q active=%v", app.Settings.SettingsSection, app.AgentRuntime.SettingsPluginsActive)
	}
}
