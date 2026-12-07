// page.go 渲染「设置 › 插件」页面总框架：页头、响应式内联错误提示、内置插件分组与外部插件分组。
package plugins

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildPage 渲染「设置 › 插件」统一管理页，按内置插件与外部插件分节展示并响应启停/展开/错误状态变更。
func BuildPage(p theme.Palette, m locales.Messages, st *State, host Host) {
	if st == nil {
		st = &State{Expanded: map[string]bool{}}
	}
	st.ensureSignals()

	ui.Column().Key("plugins-page").Style(s.Width(s.Fill), s.Gap(theme.Space24)).Children(func() {
		ui.Column().Key("plugins-header").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
			ui.Text(m.SettingsPluginsTitle()).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
			ui.Text(m.SettingsPluginsSubtitle()).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted))
		})

		ui.DynamicOn(st.errSig.Get, func(errMsg string) {
			if errMsg == "" {
				return
			}
			feedback.Banner(p, feedback.BannerSpec{
				Key:    "plugins-error",
				Tone:   feedback.BannerDanger,
				Icon:   icons.CircleAlert,
				Detail: errMsg,
			})
		})

		ui.DynamicOn(st.pageRev.Get, func(uint64) {
			var all []stateplugins.PluginOverview
			if host.Catalog != nil {
				all = host.Catalog(m)
			}
			var builtins, externals []stateplugins.PluginOverview
			for _, item := range all {
				if item.Source == stateplugins.SourceExternal {
					externals = append(externals, item)
				} else {
					builtins = append(builtins, item)
				}
			}

			buildPluginGroup(p, "builtin", m.SettingsPluginsSectionBuiltin(), len(builtins), func() {
				if len(builtins) == 0 {
					buildEmptyPluginRow(p, "plugins-empty-builtin", icons.Box, m.SettingsPluginsEmptyBuiltin())
					return
				}
				for idx, item := range builtins {
					buildBuiltinPluginRow(p, m, st, host, item, idx > 0)
				}
			})

			buildPluginGroup(p, "external", m.SettingsPluginsSectionExternal(), len(externals), func() {
				if len(externals) == 0 {
					buildEmptyPluginRow(p, "plugins-empty-external", icons.Shield, m.SettingsPluginsEmptyExternal())
					return
				}
				for idx, item := range externals {
					buildExternalPluginRow(p, m, st, host, item, idx > 0)
				}
			})
		})
	})
}

func buildPluginGroup(p theme.Palette, key, title string, count int, body func()) {
	ui.Column().Key("plugins-grp-"+key).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(0, theme.Space2), s.Gap(theme.Space8)).Children(func() {
			ui.Text(title).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted))
			if count > 0 {
				display.Badge(p, display.BadgeSpec{
					Text: strconv.Itoa(count),
					Tone: display.BadgeNeutral,
				})
			}
		})
		ui.Column().Key("plugins-card-"+key).Style(
			s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card),
			s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
		).Children(body)
	})
}

func buildEmptyPluginRow(p theme.Palette, key string, icon *ui.SVG, text string) {
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Padding(theme.Space16, theme.Space16), s.Gap(theme.Space10), s.Align(s.Center)).Children(func() {
		ui.Box().Style(
			s.Width(28), s.Height(28), s.Radius(p.RBtn), s.Background(p.Elevated),
			s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		).Children(func() {
			ui.Icon(icon).Style(s.Width(14), s.Height(14), s.TextColor(p.InkFaint))
		})
		ui.Text(text).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.5), s.TextColor(p.InkMuted), s.Grow(1), s.MinWidth(0))
	})
}
