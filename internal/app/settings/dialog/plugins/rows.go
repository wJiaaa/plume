// rows.go 渲染内置与外部插件交互行（启停开关、内联设置区、运行时/来源/权限摘要徽标与外部错误诊断）。
package plugins

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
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

func pluginEntryAttrs(p theme.Palette, topDivider bool) []s.Attr {
	attrs := []s.Attr{s.Width(s.Fill)}
	if topDivider {
		attrs = append(attrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft))
	}
	return attrs
}

func pluginRowAttrs(p theme.Palette) []s.Attr {
	hoverBg := p.CardHover.Alpha(theme.Lerp(0.55, 0.45, p.DarkMix))
	return []s.Attr{
		s.Width(s.Fill), s.Wrap(true), s.Padding(theme.Space12, theme.Space16),
		s.Align(s.Center), s.GapX(theme.Space12), s.GapY(theme.Space8),
		s.Background(s.Transparent),
		s.Hover(s.Background(hoverBg)),
		theme.HoverAttr(p.Animating),
	}
}

func buildBuiltinPluginRow(p theme.Palette, m locales.Messages, st *State, host Host, item stateplugins.PluginOverview, topDivider bool) {
	buildPluginItemShell(p, m, st, host, item, topDivider, "plugin-", s.Center, func() {
		if reason := strings.TrimSpace(item.Reason); reason != "" {
			ui.Text(reason).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(p.Danger))
		}
	}, true)
}

func buildExternalPluginRow(p theme.Palette, m locales.Messages, st *State, host Host, item stateplugins.PluginOverview, topDivider bool) {
	buildPluginItemShell(p, m, st, host, item, topDivider, "plugin-ext-", s.Start, func() {
		buildCapabilityBadges(p, item.ID, item.Capabilities)
		buildExternalDiagnosticLine(p, m, item)
	}, false)
}

func buildPluginItemShell(
	p theme.Palette, m locales.Messages, st *State, host Host,
	item stateplugins.PluginOverview, topDivider bool,
	keyPrefix string, infoAlign s.Alignment, extraDetails func(), showAlwaysOn bool,
) {
	hasSettings := item.HasSettings && host.BuildSettingsBody != nil
	var expSig *ui.Signal[bool]
	if hasSettings {
		expSig = st.expandedSignal(item.ID)
	}

	ui.Column().Key(keyPrefix + "item-" + item.ID).Style(pluginEntryAttrs(p, topDivider)...).Children(func() {
		ui.Row().Key(keyPrefix + "row-" + item.ID).Style(pluginRowAttrs(p)...).Children(func() {
			ui.Row().Style(s.Grow(1), s.Basis(220), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Align(infoAlign), s.Gap(theme.Space12)).Children(func() {
				buildPluginLeadingIcon(p, item.Icon)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
					buildPluginTitleLine(p, m, item)
					if desc := strings.TrimSpace(item.Desc); desc != "" {
						ui.Text(desc).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted))
					}
					if extraDetails != nil {
						extraDetails()
					}
				})
			})

			if hasSettings || item.CanDisable || showAlwaysOn {
				ui.Row().Key(keyPrefix+"acts-"+item.ID).Style(s.Align(s.Center), s.Gap(theme.Space8), s.NoShrink(true)).Children(func() {
					if hasSettings {
						ui.DynamicOn(expSig.Get, func(expanded bool) {
							buildPluginConfigButton(p, m, st, item, expanded)
						})
					}
					if item.CanDisable {
						buildPluginToggleSwitch(p, m, st, host, item)
					} else if showAlwaysOn {
						display.Badge(p, display.BadgeSpec{
							Text: m.SettingsPluginsAlwaysOn(),
							Tone: display.BadgeNeutral,
						})
					}
				})
			}
		})

		if hasSettings {
			ui.Show(expSig, func() {
				buildPluginSettingsBody(p, m, host, item)
			})
		}
	})
}

func buildPluginConfigButton(p theme.Palette, m locales.Messages, st *State, item stateplugins.PluginOverview, expanded bool) {
	cfgLabel := m.SettingsPluginsConfigure()
	cfgIcon := icons.ChevronDown
	cfgTone := action.ToneOutline
	if expanded {
		cfgLabel = m.SettingsPluginsHideConfig()
		cfgIcon = icons.ChevronUp
		cfgTone = action.ToneSecondary
	}
	id := item.ID
	action.Button(p, action.ButtonSpec{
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

func buildPluginToggleSwitch(p theme.Palette, m locales.Messages, st *State, host Host, item stateplugins.PluginOverview) {
	id := item.ID
	checked := ui.NewSignal(item.Status == stateplugins.StatusEnabled)
	reduced := host.Reduced || p.Reduced
	form.Switch(p, "plugin-toggle-"+id, m.SettingsPluginsToggleLabel(item.Name), checked, reduced, func(on bool) {
		st.setError("")
		if host.SetEnabled == nil {
			checked.Set(!on)
			return
		}
		if err := host.SetEnabled(id, on); err != nil {
			checked.Set(!on)
			st.setError(m.SettingsPluginsToggleFailed(err.Error()))
			return
		}
		st.notifyPage()
	})
}

func buildPluginSettingsBody(p theme.Palette, m locales.Messages, host Host, item stateplugins.PluginOverview) {
	bodyBg := p.Elevated.Alpha(theme.Lerp(0.50, 0.36, p.DarkMix))
	ui.Column().Key("plugin-settings-"+item.ID).Style(
		s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space10),
		s.Background(bodyBg), s.BorderColor(p.LineSoft), s.BorderWidth(1, 0, 0, 0),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Icon(icons.Sliders).Style(s.Width(13), s.Height(13), s.TextColor(p.InkMuted))
			ui.Text(m.SettingsPluginsConfigTitle()).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted))
		})
		host.BuildSettingsBody(item.ID, p, m)
	})
}

func buildPluginLeadingIcon(p theme.Palette, icon *ui.SVG) {
	if icon == nil {
		icon = icons.Box
	}
	ui.Box().Style(
		s.Width(30), s.Height(30), s.Radius(p.RBtn), s.Background(p.Elevated),
		s.BorderWidth(1), s.BorderColor(p.LineSoft),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Icon(icon).Style(s.Width(15), s.Height(15), s.TextColor(p.InkMuted))
	})
}

func buildPluginTitleLine(p theme.Palette, m locales.Messages, item stateplugins.PluginOverview) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
		ui.Text(item.Name).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
		if ver := strings.TrimSpace(item.Version); ver != "" {
			if !strings.HasPrefix(ver, "v") {
				ver = "v" + ver
			}
			ui.Text(ver).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint))
		}
		statusLabel, statusTone := pluginStatusBadge(item.Status, m)
		display.Badge(p, display.BadgeSpec{Text: statusLabel, Tone: statusTone, Dot: true})
		if item.Source == stateplugins.SourceBuiltin {
			if cat := pluginCategoryLabel(item.Category, m); cat != "" {
				display.Badge(p, display.BadgeSpec{Text: cat, Tone: display.BadgeNeutral})
			}
		} else {
			if rtLabel := externalRuntimeLabel(item.Runtime); rtLabel != "" {
				display.Badge(p, display.BadgeSpec{Key: "plugin-runtime-" + item.ID, Text: rtLabel, Tone: display.BadgeNeutral})
			}
			if originLabel := externalOriginLabel(item.Origin); originLabel != "" {
				display.Badge(p, display.BadgeSpec{Key: "plugin-origin-" + item.ID, Text: originLabel, Tone: display.BadgeNeutral, Outlined: true})
			}
		}
		if item.ToolCount > 0 {
			display.Badge(p, display.BadgeSpec{Text: m.SettingsPluginsToolCount(item.ToolCount), Tone: display.BadgeNeutral})
		}
	})
}

func buildCapabilityBadges(p theme.Palette, pluginID string, caps []string) {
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
	ui.Row().Key("plugin-caps-"+pluginID).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space4), s.Wrap(true)).Children(func() {
		for idx, capName := range shown {
			display.Badge(p, display.BadgeSpec{
				Key:      "plugin-cap-" + pluginID + "-" + strconv.Itoa(idx),
				Text:     capName,
				Tone:     display.BadgeNeutral,
				Outlined: true,
				FontSize: theme.FontMicro,
			})
		}
		if extra > 0 {
			display.Badge(p, display.BadgeSpec{
				Key:      "plugin-cap-more-" + pluginID,
				Text:     "+" + strconv.Itoa(extra),
				Tone:     display.BadgeNeutral,
				FontSize: theme.FontMicro,
			})
		}
	})
}

func buildExternalDiagnosticLine(p theme.Palette, m locales.Messages, item stateplugins.PluginOverview) {
	reason := strings.TrimSpace(item.Reason)
	if reason == "" && !item.LocalTrustPending {
		return
	}
	code, explanation := formatExternalReason(reason, item.LocalTrustPending, m)
	if code == "" && explanation == "" {
		return
	}
	ui.Row().Key("plugin-diag-"+item.ID).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
		if code != "" {
			display.Badge(p, display.BadgeSpec{
				Key:  "plugin-reason-code-" + item.ID,
				Text: code,
				Tone: externalDiagnosticTone(item, code),
			})
		}
		if explanation != "" {
			ui.Text(explanation).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(p.InkMuted))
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
