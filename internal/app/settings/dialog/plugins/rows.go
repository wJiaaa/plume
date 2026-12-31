// rows.go 渲染内置与外部插件列表行（启停开关、进入详情配置按钮、运行时/来源/权限摘要徽标与外部错误诊断）。
package plugins

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const maxCapabilityBadges = 4

func pluginEntryAttrs(topDivider bool) []s.Attr {
	attrs := []s.Attr{s.Width(s.Fill)}
	if topDivider {
		lineSoft := theme.ColorOf(theme.Reader(), func(cur theme.Palette) s.Color { return cur.LineSoft })
		attrs = append(attrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(lineSoft))
	}
	return attrs
}

func pluginRowAttrs() []s.Attr {
	r := theme.Reader()
	return []s.Attr{
		s.Width(s.Fill), s.Wrap(true), s.Padding(theme.Space12, theme.Space16),
		s.Align(s.Center), s.GapX(theme.Space12), s.GapY(theme.Space8),
		s.Background(s.Transparent),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			hoverBg := cur.CardHover.Alpha(theme.Lerp(0.55, 0.45, cur.DarkMix))
			return s.Of(s.Hover(s.Background(hoverBg)), theme.HoverAttr(cur.Animating))
		}),
	}
}

func buildBuiltinPluginRow(st *State, host Host, item stateplugins.PluginOverview, topDivider bool) {
	buildPluginItemShell(st, host, item, topDivider, "plugin-", s.Center, func() {
		buildBuiltinPluginReason(st, host, item.ID, "")
	}, true)
}

func buildBuiltinPluginReason(st *State, host Host, id, fallbackReason string) {
	c := ui.Current()
	ui.DynamicOn(func() string {
		_ = st.pageRev.Get()
		if cur, ok := findPluginByID(st, host, untrackLocale(c), id); ok {
			return strings.TrimSpace(cur.Reason)
		}
		return fallbackReason
	}, func(reason string) {
		if reason != "" {
			ui.Text(func() string {
				_ = st.pageRev.Get()
				if cur, ok := findPluginByID(st, host, c.Locale(), id); ok {
					return strings.TrimSpace(cur.Reason)
				}
				return reason
			}).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(s.Palette.Danger))
		}
	})
}

func buildPluginDescriptionText(st *State, host Host, item stateplugins.PluginOverview, lineHeight float32) {
	fallbackDesc := strings.TrimSpace(item.Desc)
	if fallbackDesc == "" {
		return
	}
	c := ui.Current()
	id := item.ID
	ui.Text(func() string {
		_ = st.pageRev.Get()
		if found, ok := findPluginByID(st, host, c.Locale(), id); ok {
			return strings.TrimSpace(found.Desc)
		}
		return fallbackDesc
	}).Style(s.FontSize(theme.FontCaption), s.LineHeight(lineHeight), s.TextColor(s.Palette.TextMuted))
}

func buildExternalPluginRow(st *State, host Host, item stateplugins.PluginOverview, topDivider bool) {
	c := ui.Current()
	id := item.ID
	buildPluginItemShell(st, host, item, topDivider, "plugin-ext-", s.Start, func() {
		buildCapabilityBadges(item.ID, item.Capabilities, maxCapabilityBadges)
		ui.DynamicOn(func() pluginDiagKey {
			_ = st.pageRev.Get()
			if cur, ok := findPluginByID(st, host, untrackLocale(c), id); ok {
				return makePluginDiagKey(cur)
			}
			return pluginDiagKey{}
		}, func(dk pluginDiagKey) {
			if !dk.present {
				return
			}
			if cur, ok := findPluginByID(st, host, untrackLocale(c), id); ok {
				buildExternalDiagnosticLine(cur)
			}
		})
		buildPluginEnginesSection(st, host, item, false)
	}, false)
}

func buildPluginItemShell(
	st *State, host Host,
	item stateplugins.PluginOverview, topDivider bool,
	keyPrefix string, infoAlign s.Alignment, extraDetails func(), showAlwaysOn bool,
) {
	c := ui.Current()
	canOpenDetail := pluginCanOpenDetail(item, host)
	id := item.ID

	ui.Column().Key(keyPrefix + "item-" + item.ID).Style(pluginEntryAttrs(topDivider)...).Children(func() {
		ui.Row().Key(keyPrefix + "row-" + item.ID).Style(pluginRowAttrs()...).Children(func() {
			ui.Row().Style(s.Grow(1), s.Basis(220), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Align(infoAlign), s.Gap(theme.Space12)).Children(func() {
				buildPluginLeadingIcon(item)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
					ui.DynamicOn(func() pluginTitleKey {
						_ = st.pageRev.Get()
						cur := item
						if found, ok := findPluginByID(st, host, untrackLocale(c), id); ok {
							cur = found
						}
						return makePluginTitleKey(cur)
					}, func(pluginTitleKey) {
						cur := item
						if found, ok := findPluginByID(st, host, untrackLocale(c), id); ok {
							cur = found
						}
						buildPluginTitleLine(st, host, cur, "plugin-", theme.FontControl, theme.WeightMedium)
					})
					buildPluginDescriptionText(st, host, item, 1.45)
					if extraDetails != nil {
						extraDetails()
					}
				})
			})

			if canOpenDetail || item.CanDisable || showAlwaysOn {
				ui.Row().Key(keyPrefix+"acts-"+item.ID).Style(s.Align(s.Center), s.Gap(theme.Space8), s.NoShrink(true)).Children(func() {
					buildPluginPinChip(st, host, item)
					if canOpenDetail {
						buildPluginConfigButton(st, host, item)
					}
					if item.CanDisable {
						buildPluginToggleSwitch(st, host, item)
					} else if showAlwaysOn {
						display.Badge(display.BadgeSpec{
							Text: locales.SettingsPluginsAlwaysOn,
							Tone: display.BadgeNeutral,
						})
					}
				})
			}
		})
	})
}

func buildPluginPinChip(st *State, host Host, item stateplugins.PluginOverview) {
	if item.Source != stateplugins.SourceExternal || host.SetToolsPinned == nil {
		return
	}
	c := ui.Current()
	id := item.ID
	liveCur := func() stateplugins.PluginOverview {
		_ = st.pageRev.Get()
		if cur, ok := findPluginByID(st, host, untrackLocale(c), id); ok {
			return cur
		}
		return item
	}
	ui.Show(func() bool {
		cur := liveCur()
		return cur.Source == stateplugins.SourceExternal && cur.ToolCount > 0 && cur.DesiredEnabled
	}, func() {
		pinnedFn := func() bool { return liveCur().ToolsPinned }
		action.Chip(action.ChipSpec{
			Key:      "plugin-pin-" + id,
			Label:    locales.ExtConnectorPinned,
			Icon:     icons.Pin,
			Accent:   true,
			Tooltip:  locales.ExtSwitchPinnedDetail,
			Selected: pinnedFn,
			OnClick: func() {
				st.setError("")
				next := !ui.Untrack(pinnedFn)
				if err := host.SetToolsPinned(id, next); err != nil {
					st.setError(locales.SettingsPluginsToggleFailed(err.Error()))
					return
				}
				st.notifyPage()
			},
		})
	})
}

func buildPluginConfigButton(st *State, host Host, item stateplugins.PluginOverview) {
	id := item.ID
	action.Button(action.ButtonSpec{
		Key:          "plugin-cfg-" + id,
		Label:        locales.SettingsPluginsConfigure,
		TrailingIcon: icons.Chevron,
		Tone:         action.ToneOutline,
		Size:         action.SizeSM,
		OnClick: func() {
			st.OpenDetail(id)
			if host.OnOpenDetail != nil {
				host.OnOpenDetail(id)
			}
		},
	})
}

func buildPluginToggleSwitch(st *State, host Host, item stateplugins.PluginOverview) {
	c := ui.Current()
	id := item.ID
	checked := ui.NewSignal(item.DesiredEnabled)
	firstSync := true
	ui.Watch(st.pageRev.Get, func(_, _ uint64) {
		if firstSync {
			firstSync = false
			return
		}
		if cur, ok := findPluginByID(st, host, untrackLocale(c), id); ok {
			on := cur.DesiredEnabled
			if checked.Peek() != on {
				checked.Set(on)
			}
		}
	})
	fallbackName := item.Name
	form.Switch("plugin-toggle-"+id, func() string {
		_ = st.pageRev.Get()
		name := fallbackName
		if cur, ok := findPluginByID(st, host, c.Locale(), id); ok && cur.Name != "" {
			name = cur.Name
		}
		return locales.SettingsPluginsToggleLabel(name)
	}, checked, func(on bool) {
		st.setError("")
		if host.SetEnabled == nil {
			checked.Set(!on)
			return
		}
		if err := host.SetEnabled(id, on); err != nil {
			checked.Set(!on)
			st.setError(locales.SettingsPluginsToggleFailed(err.Error()))
			return
		}
		st.notifyPage()
	})
}

func buildPluginLeadingIcon(item stateplugins.PluginOverview) {
	buildPluginIconBadge(item, 30, 16, 15)
}

func buildPluginIconBadge(item stateplugins.PluginOverview, boxSize, brandSize, iconSize float32) {
	r := theme.Reader()
	ui.Box().Style(
		s.Width(boxSize), s.Height(boxSize), s.BorderWidth(1),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Elevated), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		if item.Source != stateplugins.SourceBuiltin {
			brand := kit.BrandOfModel(item.ID, item.Name)
			if spec, ok := kit.BrandMarks[brand]; ok && spec.SVG != nil {
				// 复用 BuildModelBrandIcon，避免彩色品牌 SVG 被 ui.Icon 统一染成单色灰。
				kit.BuildModelBrandIcon(brand, brandSize)
				return
			}
		}
		icon := item.Icon
		if icon == nil {
			icon = icons.Box
		}
		ui.Icon(icon).Style(s.Width(iconSize), s.Height(iconSize), s.TextColor(s.Palette.TextMuted))
	})
}

type pluginTitleKey struct {
	name           string
	version        string
	status         stateplugins.PluginStatus
	desiredEnabled bool
	phase          string
	source         stateplugins.PluginSource
	category       stateplugins.PluginCategory
	runtime        string
	origin         string
	toolCount      int
	toolsPinned    bool
}

func makePluginTitleKey(item stateplugins.PluginOverview) pluginTitleKey {
	return pluginTitleKey{
		name:           item.Name,
		version:        strings.TrimSpace(item.Version),
		status:         item.Status,
		desiredEnabled: item.DesiredEnabled,
		phase:          strings.ToLower(strings.TrimSpace(item.Phase)),
		source:         item.Source,
		category:       item.Category,
		runtime:        strings.TrimSpace(item.Runtime),
		origin:         strings.TrimSpace(item.Origin),
		toolCount:      item.ToolCount,
		toolsPinned:    item.ToolsPinned,
	}
}

type pluginDiagKey struct {
	present        bool
	status         stateplugins.PluginStatus
	desiredEnabled bool
	phase          string
	reason         string
}

func makePluginDiagKey(item stateplugins.PluginOverview) pluginDiagKey {
	return pluginDiagKey{
		present:        true,
		status:         item.Status,
		desiredEnabled: item.DesiredEnabled,
		phase:          strings.ToLower(strings.TrimSpace(item.Phase)),
		reason:         strings.TrimSpace(item.Reason),
	}
}

func buildPluginTitleLine(st *State, host Host, item stateplugins.PluginOverview, keyPrefix string, titleSize float32, titleWeight s.Weight) {
	c := ui.Current()
	r := theme.Reader()
	id := item.ID
	fallbackName := item.Name
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
		ui.Text(func() string {
			_ = st.pageRev.Get()
			if cur, ok := findPluginByID(st, host, c.Locale(), id); ok && cur.Name != "" {
				return cur.Name
			}
			return fallbackName
		}).Style(s.FontSize(titleSize), s.FontWeight(titleWeight), s.TextColor(s.Palette.Text))
		if ver := strings.TrimSpace(item.Version); ver != "" {
			if !strings.HasPrefix(ver, "v") {
				ver = "v" + ver
			}
			ui.Text(ver).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })))
		}
		statusLabelFn, statusTone := pluginPhaseBadge(item)
		display.Badge(display.BadgeSpec{Text: statusLabelFn, Tone: statusTone, Dot: true})
		if item.Source == stateplugins.SourceBuiltin {
			if catFn := pluginCategoryLabel(item.Category); catFn != nil {
				display.Badge(display.BadgeSpec{Text: catFn, Tone: display.BadgeNeutral})
			}
		} else {
			if rtLabel := externalRuntimeLabel(item.Runtime); rtLabel != "" {
				display.Badge(display.BadgeSpec{
					Key:  keyPrefix + "runtime-" + item.ID,
					Text: func() string { return rtLabel },
					Tone: display.BadgeNeutral,
				})
			}
			if originLabel := externalOriginLabel(item.Origin); originLabel != "" {
				display.Badge(display.BadgeSpec{
					Key:      keyPrefix + "origin-" + item.ID,
					Text:     func() string { return originLabel },
					Tone:     display.BadgeNeutral,
					Outlined: true,
				})
			}
		}
		if item.ToolCount > 0 {
			toolCount := item.ToolCount
			display.Badge(display.BadgeSpec{
				Text: func() string { return locales.SettingsPluginsToolCount(toolCount) },
				Tone: display.BadgeNeutral,
			})
			if item.Source == stateplugins.SourceExternal && item.DesiredEnabled && item.ToolsPinned {
				display.Badge(display.BadgeSpec{
					Key:  keyPrefix + "pinned-badge-" + item.ID,
					Text: locales.ExtConnectorPinned,
					Tone: display.BadgeInfo,
				})
			}
		}
	})
}

func buildCapabilityBadges(pluginID string, caps []string, maxCount int) {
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
	if maxCount > 0 && len(valid) > maxCount {
		shown = valid[:maxCount]
		extra = len(valid) - maxCount
	}
	ui.Row().Key("plugin-caps-"+pluginID).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space4), s.Wrap(true)).Children(func() {
		for idx, capName := range shown {
			display.Badge(display.BadgeSpec{
				Key:      "plugin-cap-" + pluginID + "-" + strconv.Itoa(idx),
				Text:     func() string { return capName },
				Tone:     display.BadgeNeutral,
				Outlined: true,
				FontSize: theme.FontMicro,
			})
		}
		if extra > 0 {
			display.Badge(display.BadgeSpec{
				Key:      "plugin-cap-more-" + pluginID,
				Text:     func() string { return "+" + strconv.Itoa(extra) },
				Tone:     display.BadgeNeutral,
				FontSize: theme.FontMicro,
			})
		}
	})
}

func buildExternalDiagnosticLine(item stateplugins.PluginOverview) {
	reason := strings.TrimSpace(item.Reason)
	if reason == "" {
		return
	}
	code, explanationFn := formatExternalReason(reason)
	if code == "" && explanationFn == nil {
		return
	}
	ui.Row().Key("plugin-diag-"+item.ID).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
		if code != "" {
			display.Badge(display.BadgeSpec{
				Key:  "plugin-reason-code-" + item.ID,
				Text: func() string { return code },
				Tone: externalDiagnosticTone(item, code),
			})
		}
		if explanationFn != nil {
			ui.Text(explanationFn).Style(
				s.FontSize(theme.FontCaption),
				s.LineHeight(1.4),
				s.TextColor(s.Palette.TextMuted),
			)
		}
	})
}

func externalDiagnosticTone(item stateplugins.PluginOverview, code string) display.BadgeTone {
	if code == "quota_exceeded" {
		return display.BadgeWarning
	}
	if strings.EqualFold(strings.TrimSpace(item.Phase), "faulted") || item.Status == stateplugins.StatusUnavailable {
		return display.BadgeDanger
	}
	return display.BadgeWarning
}

func externalRuntimeLabel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return ""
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

func pluginPhaseBadge(item stateplugins.PluginOverview) (func() string, display.BadgeTone) {
	switch strings.ToLower(strings.TrimSpace(item.Phase)) {
	case "ready":
		return locales.SettingsPluginsStatusEnabled, display.BadgeSuccess
	case "starting":
		return locales.ExtStateConnecting, display.BadgeInfo
	case "degraded":
		return locales.SettingsPluginsStatusUnavailable, display.BadgeWarning
	case "faulted":
		return locales.ExtMarketStatusLoadFailed, display.BadgeDanger
	case "stopped":
		if item.DesiredEnabled {
			return locales.ToolStatusStopped, display.BadgeNeutral
		}
		return locales.SettingsPluginsStatusDisabled, display.BadgeNeutral
	default:
		return pluginStatusBadge(item.Status)
	}
}

func pluginStatusBadge(status stateplugins.PluginStatus) (func() string, display.BadgeTone) {
	switch status {
	case stateplugins.StatusEnabled:
		return locales.SettingsPluginsStatusEnabled, display.BadgeSuccess
	case stateplugins.StatusUnavailable:
		return locales.SettingsPluginsStatusUnavailable, display.BadgeDanger
	default:
		return locales.SettingsPluginsStatusDisabled, display.BadgeNeutral
	}
}

func pluginCategoryLabel(cat stateplugins.PluginCategory) func() string {
	switch cat {
	case stateplugins.CategoryWorkspace:
		return locales.SettingsPluginsCategoryWorkspace
	case stateplugins.CategoryCollaboration:
		return locales.SettingsPluginsCategoryCollaboration
	case stateplugins.CategoryWorkflow:
		return locales.SettingsPluginsCategoryWorkflow
	case stateplugins.CategoryAppearance:
		return locales.SettingsPluginsCategoryAppearance
	case stateplugins.CategoryExtension:
		return locales.SettingsPluginsCategoryExtension
	default:
		return nil
	}
}

func formatExternalReason(raw string) (code string, detailFn func() string) {
	trimmed := strings.TrimSpace(raw)
	detail := ""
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

	switch code {
	case "isolation_unavailable":
		return code, locales.SettingsPluginsReasonIsolation
	case "untrusted":
		return code, locales.SettingsPluginsReasonUntrusted
	case "dependency_missing":
		return code, func() string {
			if detail == "" {
				return locales.SettingsPluginsReasonDependencyMissing()
			}
			return locales.SettingsPluginsReasonDependencyMissingDetail(detail)
		}
	case "quota_exceeded":
		return code, func() string {
			if detail == "" {
				return locales.SettingsPluginsReasonQuotaExceeded()
			}
			return locales.SettingsPluginsReasonQuotaExceededDetail(detail)
		}
	default:
		if detail == "" {
			return code, nil
		}
		return code, func() string { return detail }
	}
}
