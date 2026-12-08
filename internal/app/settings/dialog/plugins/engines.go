// engines.go 渲染外部智能体引擎插件的探测摘要（CLI 状态、已探测模型数、斜杠命令数、最近探测错误）与强制重探按钮。
package plugins

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func buildPluginEnginesSection(p theme.Palette, m locales.Messages, st *State, item stateplugins.PluginOverview, detailMode bool) {
	if len(item.Engines) == 0 {
		return
	}
	if detailMode {
		ui.Column().Key("plugin-detail-engines-"+item.ID).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6), s.Padding(0, theme.Space2)).Children(func() {
				ui.Icon(icons.Terminal).Style(s.Width(13), s.Height(13), s.TextColor(p.InkMuted))
				ui.Text(m.SettingsPluginsEngineTitle()).Style(
					s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted),
				)
			})
			ui.Column().Key("plugin-detail-engines-card-"+item.ID).Style(
				s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card),
				s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
			).Children(func() {
				for idx, eng := range item.Engines {
					buildPluginEngineEntry(p, m, st, item, eng, "plugin-detail-eng-", true, idx > 0)
				}
			})
		})
		return
	}
	bg := p.Elevated.Alpha(theme.Lerp(0.55, 0.45, p.DarkMix))
	ui.Column().Key("plugin-row-engines-"+item.ID).Style(
		s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space8),
		s.Radius(p.RBtn), s.Background(bg), s.BorderWidth(1), s.BorderColor(p.LineSoft),
	).Children(func() {
		for idx, eng := range item.Engines {
			buildPluginEngineEntry(p, m, st, item, eng, "plugin-row-eng-", false, idx > 0)
		}
	})
}

func buildPluginEngineEntry(
	p theme.Palette, m locales.Messages, st *State,
	item stateplugins.PluginOverview, eng stateplugins.PluginEngineOverview,
	keyPrefix string, detailMode, topDivider bool,
) {
	aid := eng.AgentID
	probing := st.isProbing(aid)
	errMsg := strings.TrimSpace(st.probeError(aid))
	if errMsg == "" {
		errMsg = strings.TrimSpace(eng.LastError)
	}
	statusLabel, statusTone := engineStatusBadge(eng.Status, errMsg, m)

	attrs := []s.Attr{s.Width(s.Fill), s.Gap(theme.Space8)}
	if detailMode {
		attrs = append(attrs, s.Padding(theme.Space12, theme.Space16))
	} else if topDivider {
		attrs = append(attrs, s.Padding(theme.Space8, 0, 0, 0))
	}
	if topDivider {
		attrs = append(attrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft))
	}

	ui.Column().Key(keyPrefix + aid).Style(attrs...).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.GapX(theme.Space8), s.GapY(theme.Space6), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
				if detailMode || len(item.Engines) > 1 {
					name := strings.TrimSpace(eng.DisplayName)
					if name == "" {
						name = aid
					}
					ui.Text(name).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
				}
				display.Badge(p, display.BadgeSpec{
					Key:  keyPrefix + "status-" + aid,
					Text: statusLabel,
					Tone: statusTone,
					Dot:  true,
				})
				display.Badge(p, display.BadgeSpec{
					Key:  keyPrefix + "models-" + aid,
					Text: m.SettingsPluginsEngineModelCount(eng.ModelCount),
					Tone: display.BadgeNeutral,
				})
				display.Badge(p, display.BadgeSpec{
					Key:  keyPrefix + "cmds-" + aid,
					Text: m.SettingsPluginsEngineCommandCount(eng.CommandCount),
					Tone: display.BadgeNeutral,
				})
				if eng.FromCache {
					display.Badge(p, display.BadgeSpec{
						Key:      keyPrefix + "cached-" + aid,
						Text:     m.SettingsPluginsEngineCachedBadge(),
						Tone:     display.BadgeNeutral,
						Outlined: true,
					})
				}
			})

			probeLabel := m.SettingsPluginsEngineProbe()
			if probing {
				probeLabel = m.SettingsPluginsEngineProbing()
			}
			refresh := eng.Refresh
			action.Button(p, action.ButtonSpec{
				Key:      keyPrefix + "probe-" + aid,
				Label:    probeLabel,
				Icon:     icons.RefreshCw,
				Tone:     action.ToneOutline,
				Size:     action.SizeSM,
				Disabled: probing || refresh == nil || item.Status != stateplugins.StatusEnabled,
				OnClick: func() {
					if refresh == nil || st.isProbing(aid) {
						return
					}
					st.setProbing(aid, true)
					st.setProbeError(aid, "")
					st.notifyPage()
					refresh(func(err error) {
						st.setProbing(aid, false)
						if err != nil {
							st.setProbeError(aid, err.Error())
						} else {
							st.setProbeError(aid, "")
						}
						st.notifyPage()
					})
				},
			})
		})

		if errMsg != "" {
			feedback.Banner(p, feedback.BannerSpec{
				Key:    keyPrefix + "err-" + aid,
				Tone:   feedback.BannerDanger,
				Icon:   icons.CircleAlert,
				Detail: errMsg,
			})
		}
	})
}

func engineStatusBadge(status, errMsg string, m locales.Messages) (string, display.BadgeTone) {
	if errMsg != "" || strings.EqualFold(strings.TrimSpace(status), "error") {
		return m.SettingsPluginsEngineStatusError(), display.BadgeDanger
	}
	if strings.EqualFold(strings.TrimSpace(status), "ready") {
		return m.SettingsPluginsEngineStatusReady(), display.BadgeSuccess
	}
	return m.SettingsPluginsEngineStatusIdle(), display.BadgeNeutral
}
