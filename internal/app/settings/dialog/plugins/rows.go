// rows.go 渲染内置插件交互行（启停开关与内联原生配置区）与外部插件只读行（状态与原因码徽标）。
package plugins

import (
	"strings"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func buildBuiltinPluginRow(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host, item stateplugins.PluginOverview, topDivider bool) {
	expanded := item.HasSettings && st.IsExpanded(item.ID)
	entry := ui.Column(c.Key("plugin-item-" + item.ID)).FillWidth()
	if topDivider {
		entry.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	entry.Children(func() {
		row := ui.Row(c.Key("plugin-row-"+item.ID)).FillWidth().Wrap().Padding(theme.Space12, theme.Space16).
			AlignItems(ui.Center).GapX(theme.Space12).GapY(theme.Space8)
		bg := ui.Transparent
		if row.Hovered() {
			bg = p.CardHover.Alpha(theme.Lerp(0.55, 0.45, p.DarkMix))
		}
		p.Hover(row.Background(bg))

		row.Children(func() {
			ui.Row(c).Grow(1).Basis(220).MinWidth(0).MaxWidthPercent(100).AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
				buildPluginLeadingIcon(c, p, item.Icon)
				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
					buildPluginTitleLine(c, p, m, item)
					if desc := strings.TrimSpace(item.Desc); desc != "" {
						ui.Text(c, desc).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
					}
					if reason := strings.TrimSpace(item.Reason); reason != "" {
						ui.Text(c, reason).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.Danger)
					}
				})
			})

			ui.Row(c.Key("plugin-acts-" + item.ID)).AlignItems(ui.Center).Gap(theme.Space8).Shrink(0).Children(func() {
				if item.HasSettings && host.BuildSettingsBody != nil {
					cfgLabel := m.SettingsPluginsConfigure()
					cfgIcon := icons.ChevronDown
					cfgTone := action.ToneOutline
					if expanded {
						cfgLabel = m.SettingsPluginsHideConfig()
						cfgIcon = icons.ChevronUp
						cfgTone = action.ToneSecondary
					}
					id := item.ID
					action.Button(c, p, action.ButtonSpec{
						Key:   "plugin-cfg-" + id,
						Label: cfgLabel,
						Icon:  cfgIcon,
						Tone:  cfgTone,
						Size:  action.SizeSM,
						OnClick: func() {
							st.ToggleExpanded(id)
						},
					})
				}
				if item.CanDisable {
					id := item.ID
					form.Switch(c, p, "plugin-toggle-"+id, m.SettingsPluginsToggleLabel(item.Name), item.Status == stateplugins.StatusEnabled, host.Reduced, func(on bool) {
						st.Error = ""
						if host.SetEnabled == nil {
							return
						}
						if err := host.SetEnabled(id, on); err != nil {
							st.Error = m.SettingsPluginsToggleFailed(err.Error())
						}
					})
				} else {
					display.Badge(c, p, display.BadgeSpec{
						Text: m.SettingsPluginsAlwaysOn(),
						Tone: display.BadgeNeutral,
					})
				}
			})
		})

		if expanded && host.BuildSettingsBody != nil {
			bodyBg := p.Elevated.Alpha(theme.Lerp(0.50, 0.36, p.DarkMix))
			ui.Column(c.Key("plugin-settings-"+item.ID)).FillWidth().
				Padding(theme.Space12, theme.Space16).Gap(theme.Space10).
				Background(bodyBg).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					ui.Icon(c, icons.Sliders).Size(13, 13).TextColor(p.InkMuted)
					ui.Text(c, m.SettingsPluginsConfigTitle()).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(p.InkMuted)
				})
				host.BuildSettingsBody(item.ID, c, p, m)
			})
		}
	})
}

func buildExternalPluginRow(c *ui.Context, p theme.Palette, m locales.Messages, item stateplugins.PluginOverview, topDivider bool) {
	row := ui.Row(c.Key("plugin-ext-row-"+item.ID)).FillWidth().Padding(theme.Space12, theme.Space16).
		AlignItems(ui.Start).Gap(theme.Space12)
	if topDivider {
		row.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	bg := ui.Transparent
	if row.Hovered() {
		bg = p.CardHover.Alpha(theme.Lerp(0.45, 0.35, p.DarkMix))
	}
	p.Hover(row.Background(bg))

	row.Children(func() {
		buildPluginLeadingIcon(c, p, item.Icon)
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
			buildPluginTitleLine(c, p, m, item)
			if desc := strings.TrimSpace(item.Desc); desc != "" {
				ui.Text(c, desc).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
			}
			if reason := strings.TrimSpace(item.Reason); reason != "" {
				code, explanation := formatExternalReason(reason, m)
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Wrap().Children(func() {
					if code != "" {
						tone := display.BadgeWarning
						if item.Status == stateplugins.StatusUnavailable {
							tone = display.BadgeDanger
						}
						display.Badge(c, p, display.BadgeSpec{
							Key:  "plugin-reason-code-" + item.ID,
							Text: code,
							Tone: tone,
						})
					}
					if explanation != "" {
						ui.Text(c, explanation).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkMuted)
					}
				})
			}
		})
		display.Badge(c, p, display.BadgeSpec{
			Text: m.SettingsPluginsReadOnly(),
			Tone: display.BadgeNeutral,
		})
	})
}

func buildPluginLeadingIcon(c *ui.Context, p theme.Palette, icon *ui.SVG) {
	if icon == nil {
		icon = icons.Box
	}
	ui.Box(c).Size(30, 30).Radius(p.RBtn).Background(p.Elevated).Border(1, p.LineSoft).
		Center().Shrink(0).Children(func() {
		ui.Icon(c, icon).Size(15, 15).TextColor(p.InkMuted)
	})
}

func buildPluginTitleLine(c *ui.Context, p theme.Palette, m locales.Messages, item stateplugins.PluginOverview) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Wrap().Children(func() {
		ui.Text(c, item.Name).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
		if ver := strings.TrimSpace(item.Version); ver != "" {
			if !strings.HasPrefix(ver, "v") {
				ver = "v" + ver
			}
			ui.Text(c, ver).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkFaint)
		}
		statusLabel, statusTone := pluginStatusBadge(item.Status, m)
		display.Badge(c, p, display.BadgeSpec{
			Text: statusLabel,
			Tone: statusTone,
			Dot:  true,
		})
		if cat := pluginCategoryLabel(item.Category, m); cat != "" && item.Source == stateplugins.SourceBuiltin {
			display.Badge(c, p, display.BadgeSpec{
				Text: cat,
				Tone: display.BadgeNeutral,
			})
		}
		if item.ToolCount > 0 {
			display.Badge(c, p, display.BadgeSpec{
				Text: m.SettingsPluginsToolCount(item.ToolCount),
				Tone: display.BadgeNeutral,
			})
		}
	})
}

func pluginStatusBadge(status stateplugins.PluginStatus, m locales.Messages) (string, display.BadgeTone) {
	switch status {
	case stateplugins.StatusEnabled:
		return m.SettingsPluginsStatusEnabled(), display.BadgeSuccess
	case stateplugins.StatusUnavailable:
		return m.SettingsPluginsStatusUnavailable(), display.BadgeDanger
	default:
		return m.SettingsPluginsStatusDisabled(), display.BadgeNeutral
	}
}

func pluginCategoryLabel(cat stateplugins.PluginCategory, m locales.Messages) string {
	switch cat {
	case stateplugins.CategoryWorkspace:
		return m.SettingsPluginsCategoryWorkspace()
	case stateplugins.CategoryCollaboration:
		return m.SettingsPluginsCategoryCollaboration()
	case stateplugins.CategoryWorkflow:
		return m.SettingsPluginsCategoryWorkflow()
	case stateplugins.CategoryAppearance:
		return m.SettingsPluginsCategoryAppearance()
	case stateplugins.CategoryExtension:
		return m.SettingsPluginsCategoryExtension()
	default:
		return ""
	}
}

func formatExternalReason(raw string, m locales.Messages) (code, detail string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ""
	}
	head, rest, hasColon := strings.Cut(trimmed, ":")
	candidate := strings.TrimSpace(head)
	if !hasColon && !strings.ContainsAny(trimmed, " \t") {
		code = trimmed
	} else if hasColon && candidate != "" && !strings.ContainsAny(candidate, " \t") {
		code = candidate
		detail = strings.TrimSpace(rest)
	} else {
		detail = trimmed
	}

	switch code {
	case "isolation_unavailable":
		return code, m.SettingsPluginsReasonIsolation()
	case "untrusted":
		return code, m.SettingsPluginsReasonUntrusted()
	default:
		return code, detail
	}
}
