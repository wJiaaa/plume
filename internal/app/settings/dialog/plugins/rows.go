// rows.go 渲染内置与外部插件交互行（启停开关、内联设置区、运行时/来源/权限摘要徽标与外部错误诊断）。
package plugins

import (
	"strconv"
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

const maxCapabilityBadges = 4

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
					buildPluginConfigButton(c, p, m, st, item, expanded)
				}
				if item.CanDisable {
					buildPluginToggleSwitch(c, p, m, st, host, item)
				} else {
					display.Badge(c, p, display.BadgeSpec{
						Text: m.SettingsPluginsAlwaysOn(),
						Tone: display.BadgeNeutral,
					})
				}
			})
		})

		if expanded && host.BuildSettingsBody != nil {
			buildPluginSettingsBody(c, p, m, host, item)
		}
	})
}

func buildExternalPluginRow(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host, item stateplugins.PluginOverview, topDivider bool) {
	expanded := item.HasSettings && st.IsExpanded(item.ID)
	entry := ui.Column(c.Key("plugin-ext-item-" + item.ID)).FillWidth()
	if topDivider {
		entry.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	entry.Children(func() {
		row := ui.Row(c.Key("plugin-ext-row-"+item.ID)).FillWidth().Wrap().Padding(theme.Space12, theme.Space16).
			AlignItems(ui.Center).GapX(theme.Space12).GapY(theme.Space8)
		bg := ui.Transparent
		if row.Hovered() {
			bg = p.CardHover.Alpha(theme.Lerp(0.55, 0.45, p.DarkMix))
		}
		p.Hover(row.Background(bg))

		row.Children(func() {
			ui.Row(c).Grow(1).Basis(220).MinWidth(0).MaxWidthPercent(100).AlignItems(ui.Start).Gap(theme.Space12).Children(func() {
				buildPluginLeadingIcon(c, p, item.Icon)
				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
					buildPluginTitleLine(c, p, m, item)
					if desc := strings.TrimSpace(item.Desc); desc != "" {
						ui.Text(c, desc).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
					}
					buildCapabilityBadges(c, p, item.ID, item.Capabilities)
					buildExternalDiagnosticLine(c, p, m, item)
				})
			})

			hasSettings := item.HasSettings && host.BuildSettingsBody != nil
			if hasSettings || item.CanDisable {
				ui.Row(c.Key("plugin-ext-acts-" + item.ID)).AlignItems(ui.Center).Gap(theme.Space8).Shrink(0).Children(func() {
					if hasSettings {
						buildPluginConfigButton(c, p, m, st, item, expanded)
					}
					if item.CanDisable {
						buildPluginToggleSwitch(c, p, m, st, host, item)
					}
				})
			}
		})

		if expanded && host.BuildSettingsBody != nil {
			buildPluginSettingsBody(c, p, m, host, item)
		}
	})
}

func buildPluginConfigButton(c *ui.Context, p theme.Palette, m locales.Messages, st *State, item stateplugins.PluginOverview, expanded bool) {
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

func buildPluginToggleSwitch(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host, item stateplugins.PluginOverview) {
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
}

func buildPluginSettingsBody(c *ui.Context, p theme.Palette, m locales.Messages, host Host, item stateplugins.PluginOverview) {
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
		display.Badge(c, p, display.BadgeSpec{Text: statusLabel, Tone: statusTone, Dot: true})
		if item.Source == stateplugins.SourceBuiltin {
			if cat := pluginCategoryLabel(item.Category, m); cat != "" {
				display.Badge(c, p, display.BadgeSpec{Text: cat, Tone: display.BadgeNeutral})
			}
		} else {
			if rtLabel := externalRuntimeLabel(item.Runtime); rtLabel != "" {
				display.Badge(c, p, display.BadgeSpec{Key: "plugin-runtime-" + item.ID, Text: rtLabel, Tone: display.BadgeNeutral})
			}
			if originLabel := externalOriginLabel(item.Origin); originLabel != "" {
				display.Badge(c, p, display.BadgeSpec{Key: "plugin-origin-" + item.ID, Text: originLabel, Tone: display.BadgeNeutral, Outlined: true})
			}
		}
		if item.ToolCount > 0 {
			display.Badge(c, p, display.BadgeSpec{Text: m.SettingsPluginsToolCount(item.ToolCount), Tone: display.BadgeNeutral})
		}
	})
}

func buildCapabilityBadges(c *ui.Context, p theme.Palette, pluginID string, caps []string) {
	valid := make([]string, 0, len(caps))
	for _, raw := range caps {
		if capName := strings.TrimSpace(raw); capName != "" {
			valid = append(valid, capName)
		}
	}
	if len(valid) == 0 {
		return
	}
	shown := valid
	extra := 0
	if len(valid) > maxCapabilityBadges {
		shown = valid[:maxCapabilityBadges]
		extra = len(valid) - maxCapabilityBadges
	}
	ui.Row(c.Key("plugin-caps-" + pluginID)).FillWidth().AlignItems(ui.Center).Gap(theme.Space4).Wrap().Children(func() {
		for idx, capName := range shown {
			display.Badge(c, p, display.BadgeSpec{
				Key:      "plugin-cap-" + pluginID + "-" + strconv.Itoa(idx),
				Text:     capName,
				Tone:     display.BadgeNeutral,
				Outlined: true,
				FontSize: theme.FontMicro,
			})
		}
		if extra > 0 {
			display.Badge(c, p, display.BadgeSpec{
				Key:      "plugin-cap-more-" + pluginID,
				Text:     "+" + strconv.Itoa(extra),
				Tone:     display.BadgeNeutral,
				FontSize: theme.FontMicro,
			})
		}
	})
}

func buildExternalDiagnosticLine(c *ui.Context, p theme.Palette, m locales.Messages, item stateplugins.PluginOverview) {
	reason := strings.TrimSpace(item.Reason)
	if reason == "" && !item.LocalTrustPending {
		return
	}
	code, explanation := formatExternalReason(reason, item.LocalTrustPending, m)
	if code == "" && explanation == "" {
		return
	}
	ui.Row(c.Key("plugin-diag-" + item.ID)).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Wrap().Children(func() {
		if code != "" {
			display.Badge(c, p, display.BadgeSpec{
				Key:  "plugin-reason-code-" + item.ID,
				Text: code,
				Tone: externalDiagnosticTone(item, code),
			})
		}
		if explanation != "" {
			ui.Text(c, explanation).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkMuted)
		}
	})
}

func externalDiagnosticTone(item stateplugins.PluginOverview, code string) display.BadgeTone {
	switch code {
	case "local_approval_required", "local_digest_changed", "quota_exceeded":
		return display.BadgeWarning
	}
	if item.Status == stateplugins.StatusUnavailable && !item.LocalTrustPending {
		return display.BadgeDanger
	}
	return display.BadgeWarning
}

func externalRuntimeLabel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return ""
	case "node":
		return "Node"
	case "native-bin":
		return "Native"
	default:
		return strings.TrimSpace(raw)
	}
}

func externalOriginLabel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return ""
	case "local", "env", "market":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return strings.TrimSpace(raw)
	}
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

func formatExternalReason(raw string, localTrustPending bool, m locales.Messages) (code, detail string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed != "" {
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
	}
	if code == "" && localTrustPending {
		code = "local_approval_required"
	}

	en := m.SettingsPluginsStatusEnabled() == "Enabled"
	switch code {
	case "isolation_unavailable":
		return code, m.SettingsPluginsReasonIsolation()
	case "untrusted":
		return code, m.SettingsPluginsReasonUntrusted()
	case "dependency_missing":
		return code, formatKnownReason(en,
			"Missing required dependency service or plugin. Install and enable it first.",
			"缺少必需的依赖服务或关联插件，请先安装并启用对应依赖。", detail)
	case "quota_exceeded":
		return code, formatKnownReason(en,
			"Plugin exceeded runtime quota or resident limit. Retry later or disable unused plugins.",
			"插件超出运行配额或常驻实例上限，请稍后重试或停用空闲插件。", detail)
	case "local_approval_required":
		return code, formatKnownReason(en,
			"Local or development plugin requires permission and fingerprint approval before enabling.",
			"本地或开发插件需先通过权限与指纹审阅后才能启用。", detail)
	case "local_digest_changed":
		return code, formatKnownReason(en,
			"Local plugin files changed since last approval and require re-approval.",
			"检测到本地插件文件指纹已变更，已挂起等待重新审阅确认。", detail)
	default:
		return code, detail
	}
}

func formatKnownReason(en bool, enBase, zhBase, detail string) string {
	base := zhBase
	if en {
		base = enBase
	}
	if detail == "" {
		return base
	}
	if en {
		return base + " (" + detail + ")"
	}
	return base + "（" + detail + "）"
}
