// v210_slots_test.go 验证外部插件设置导航双语标题/副标题预编译与底层切片零重分配复用。
package pluginui

import (
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/infra/locales"
)

func TestSettingsNavEntriesBilingualTitleAndSubtitleReuse(t *testing.T) {
	mgr, _, _ := newTestHarness(t)
	slots := []ExternalSlotEntry{
		{
			PluginID:    "com.plumeai.hooks",
			Origin:      "marketplace",
			DisplayName: "Hooks",
			Generation:  "g1",
			Slot: pluginapi.UISlotDecl{
				Kind:             pluginapi.UISlotSettings,
				ID:               "hooks-settings",
				Title:            "钩子",
				Description:      "管理用户自定义脚本钩子",
				Presentation:     pluginapi.PresentationTSX,
				Entry:            "ui/HooksSettings.tsx",
				SettingsNavGroup: pluginapi.SettingsNavAgent,
				Icon:             "webhook",
				Locales: map[string]pluginapi.UISlotText{
					pluginapi.LocaleEn: {
						Title:       "Hooks",
						Description: "Manage custom lifecycle hooks",
					},
				},
			},
		},
	}
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		CatalogFn: func() []ExternalSlotEntry { return slots },
	})

	zh1 := adapter.SettingsNavEntries(locales.In("zh-Hans"))
	zh2 := adapter.SettingsNavEntries(locales.In("zh-Hans"))
	if len(zh1) != 1 || zh1[0].Title != "钩子" || zh1[0].Subtitle != "管理用户自定义脚本钩子" || zh1[0].GroupID != string(pluginapi.SettingsNavAgent) {
		t.Fatalf("unexpected zh SettingsNavEntries: %+v", zh1)
	}
	if &zh1[0] != &zh2[0] {
		t.Fatal("zh SettingsNavEntries must reuse precompiled backing array")
	}

	en1 := adapter.SettingsNavEntries(locales.In("en"))
	en2 := adapter.SettingsNavEntries(locales.In("en"))
	if len(en1) != 1 || en1[0].Title != "Hooks" || en1[0].Subtitle != "Manage custom lifecycle hooks" {
		t.Fatalf("unexpected en SettingsNavEntries: %+v", en1)
	}
	if &en1[0] != &en2[0] {
		t.Fatal("en SettingsNavEntries must reuse precompiled backing array")
	}
}
