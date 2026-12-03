// settings_models_magpie.go 渲染 Magpie 托管网关详情编辑器（含启停写回、断开连接、测速与 Agent 插件目录折叠区）。
package main

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/magpie"
	"plume/internal/ui/action"
	"plume/internal/ui/data"
	"plume/internal/ui/feedback"
	"plume/internal/ui/theme"
)

func (a *app) buildMagpieManagedEditor(c *ui.Context, prov llm.ProviderConfig, p palette, m locales.Messages) {
	agentDir := magpie.AgentDir(a.dataDir)
	st := &a.settingsModels
	reduced := a.reduceMotion(c)

	ui.Scroll(c.Key("provider-editor-magpie")).Grow(1).MinHeight(0).FillWidth().
		TrackScroll(&st.editorScroll).Children(func() {
		ui.Column(c).FillWidth().Padding(theme.Space20, theme.Space24).Gap(theme.Space16).Children(func() {
			ui.Row(c).FillWidth().Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
				buildProviderAvatar(c, prov.Name, 36, !prov.Enabled, p)
				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
					ui.Text(c, prov.Name).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.ink)
					ui.Text(c, m.ProviderSummary(llm.APIFormatLabel(prov.API), len(prov.Models))).
						FontSize(theme.FontCaption).TextColor(p.inkMuted)
				})
				if a.gateway.Connected {
					a.settingsSwitch(c, "magpie-enable", m.ProviderEnable(), a.gateway.IsEnabled(), p, func(on bool) {
						a.toggleMagpieEnabled(on)
					})
				}
				badgeText, tone := m.SettingsModelsDisconnected(), data.BadgeNeutral
				if a.gatewayError != "" {
					badgeText, tone = m.SettingsModelsConfigError(), data.BadgeDanger
				} else if a.gateway.Connected {
					badgeText, tone = m.SettingsModelsConnected(len(a.gateway.Models)), data.BadgeSuccess
				}
				data.Badge(c, p.core, data.BadgeSpec{Text: badgeText, Tone: tone, Dot: true, Outlined: true, FontSize: theme.FontCaption})
			})

			feedback.Banner(c, p.core, feedback.BannerSpec{
				Key:    "magpie-managed-banner",
				Tone:   feedback.BannerInfo,
				Icon:   iconInfo,
				Detail: m.ModelSettingsPluginManaged("Magpie"),
			})

			if a.gatewayError != "" {
				feedback.Banner(c, p.core, feedback.BannerSpec{
					Key:    "magpie-managed-error",
					Tone:   feedback.BannerDanger,
					Icon:   iconTriangleAlert,
					Title:  m.SettingsModelsConfigError(),
					Detail: a.gatewayError,
				})
			}

			if a.gateway.Connected {
				ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					res, tested := st.providerTestResults[prov.ID]
					a.buildProviderTestButton(c, prov.ID, st.testingProviders[prov.ID], tested, res, p, m, nil)
					action.Button(c, p.core, action.ButtonSpec{
						Key:     "magpie-disconnect",
						Label:   m.ProviderMagpieDisconnect(),
						Icon:    iconTrash2,
						Tone:    action.ToneDangerOutline,
						Size:    action.SizeLG,
						OnClick: a.disconnectMagpie,
					})
				})
				if res, tested := st.providerTestResults[prov.ID]; tested && !res.OK {
					feedback.Banner(c, p.core, feedback.BannerSpec{Key: "magpie-test-error", Tone: feedback.BannerDanger, Icon: iconCircleAlert, Detail: res.Message})
				}
			}

			// 折叠式 Agent 插件目录与说明
			setupOpen := !a.gateway.Connected || a.gatewayError != "" || st.setupExpanded
			a.settingsSectionBlock(c, m.SettingsModelsSetupDisclosure(), p, func() {
				ui.Column(c).FillWidth().Children(func() {
					if a.gateway.Connected && a.gatewayError == "" {
						toggle := ui.ButtonBase(c.Key("magpie-setup-toggle")).FillWidth().Padding(theme.Space10, theme.Space16).
							Gap(theme.Space8).AlignItems(ui.Center).Cursor(ui.CursorPointer).
							Label(m.SettingsModelsSetupDisclosure()).Expanded(setupOpen)
						bg := ui.Transparent
						if toggle.Hovered() {
							bg = p.cardHover
						}
						p.hover(toggle.Background(bg)).Children(func() {
							ui.Icon(c, iconFolder).Size(14, 14).TextColor(p.inkFaint).Shrink(0)
							ui.Text(c, agentDir).Font("monospace").FontSize(theme.FontLabel).TextColor(p.inkMuted).SingleLine().Grow(1).MinWidth(0)
							rotatingChevron(c, setupOpen, 12, p.inkFaint, 0, reduced)
						})
						toggle.OnClick(func() { st.setupExpanded = !st.setupExpanded })
					}
					data.CollapsibleBlock(c, "magpie-setup-body", setupOpen, reduced, func() {
						a.settingsRow(c, m.SettingsModelsAgentDirTitle(), agentDir, p, func() {
							ui.Row(c).Gap(theme.Space6).Children(func() {
								a.settingsButton(c, "copy-agent-dir", m.SettingsModelsCopyPath(), p, func() {
									mygo.Clipboard.WriteText(agentDir)
									a.pushToast(ui.Toast{Title: m.SettingsModelsCopiedPathToast(), Type: "success"})
								})
								a.settingsButton(c, "show-agent-dir", m.SettingsRevealInFinder(), p, func() {
									mygo.Shell.ShowItemInFolder(agentDir)
								})
							})
						})
					})
				})
			})

			a.buildProviderModelsSection(c, prov, p, m)
		})
	})
}
