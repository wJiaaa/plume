// page.go 渲染「设置 › 插件」页面总框架：负责列表页（内置/外部插件分组）与单插件二级配置详情页之间的切换。
package plugins

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildPage 渲染「设置 › 插件」统一管理页；选中插件时渲染完整宽度的二级配置详情页，否则渲染内置与外部插件分组列表。
func BuildPage(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	if st == nil {
		st = &State{}
	}
	var all []stateplugins.PluginOverview
	if host.Catalog != nil {
		all = host.Catalog(m)
	}

	if selectedID := st.SelectedID(); selectedID != "" {
		if item, ok := findPluginByID(all, selectedID); ok && item.HasSettings && host.BuildSettingsBody != nil {
			buildPluginDetailPage(c, p, m, st, host, item)
			return
		}
		st.CloseDetail()
	}

	var builtins, externals []stateplugins.PluginOverview
	for _, item := range all {
		if item.Source == stateplugins.SourceExternal {
			externals = append(externals, item)
		} else {
			builtins = append(builtins, item)
		}
	}

	ui.Column(c.Key("plugins-page")).FillWidth().Gap(theme.Space24).Children(func() {
		ui.Column(c.Key("plugins-header")).FillWidth().Gap(theme.Space4).Children(func() {
			ui.Text(c, m.SettingsPluginsTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			ui.Text(c, m.SettingsPluginsSubtitle()).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
		})

		if st.Error != "" {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "plugins-error",
				Tone:   feedback.BannerDanger,
				Icon:   icons.CircleAlert,
				Detail: st.Error,
			})
		}

		buildPluginGroup(c, p, m, "builtin", m.SettingsPluginsSectionBuiltin(), len(builtins), func() {
			if len(builtins) == 0 {
				buildEmptyPluginRow(c, p, "plugins-empty-builtin", icons.Box, m.SettingsPluginsEmptyBuiltin())
				return
			}
			for idx, item := range builtins {
				buildBuiltinPluginRow(c, p, m, st, host, item, idx > 0)
			}
		})

		buildPluginGroup(c, p, m, "external", m.SettingsPluginsSectionExternal(), len(externals), func() {
			if len(externals) == 0 {
				buildEmptyPluginRow(c, p, "plugins-empty-external", icons.Shield, m.SettingsPluginsEmptyExternal())
				return
			}
			for idx, item := range externals {
				buildExternalPluginRow(c, p, m, st, host, item, idx > 0)
			}
		})
	})
}

func findPluginByID(all []stateplugins.PluginOverview, id string) (stateplugins.PluginOverview, bool) {
	for _, item := range all {
		if item.ID == id {
			return item, true
		}
	}
	return stateplugins.PluginOverview{}, false
}

func buildPluginGroup(c *ui.Context, p theme.Palette, _ locales.Messages, key, title string, count int, body func()) {
	ui.Column(c.Key("plugins-grp-" + key)).FillWidth().Gap(theme.Space8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(0, theme.Space2).Gap(theme.Space8).Children(func() {
			ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.InkMuted)
			if count > 0 {
				display.Badge(c, p, display.BadgeSpec{
					Text: strconv.Itoa(count),
					Tone: display.BadgeNeutral,
				})
			}
		})
		ui.Column(c.Key("plugins-card-"+key)).FillWidth().Radius(p.RCard).Background(p.Card).
			Border(1, p.LineSoft).Clip().Children(body)
	})
}

func buildEmptyPluginRow(c *ui.Context, p theme.Palette, key string, icon *ui.SVG, text string) {
	ui.Row(c.Key(key)).FillWidth().Padding(theme.Space16, theme.Space16).Gap(theme.Space10).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(28, 28).Radius(p.RBtn).Background(p.Elevated).Center().Shrink(0).Children(func() {
			ui.Icon(c, icon).Size(14, 14).TextColor(p.InkFaint)
		})
		ui.Text(c, text).FontSize(theme.FontCaption).LineHeight(1.5).TextColor(p.InkMuted).Grow(1).MinWidth(0)
	})
}
