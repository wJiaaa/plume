// settings_models_magpie.go 渲染 Magpie 托管网关详情编辑器（含启停写回、断开连接、测速与 Agent 插件目录折叠区）。
package models

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state/kit"

	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"

	setcatalog "plume/internal/app/settings/catalog"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state/anim"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildMagpieManagedEditor(c *ui.Context, prov llm.ProviderConfig, p theme.Palette, m locales.Messages) {
	agentDir := magpie.AgentDir(a.DataDir)
	st := &a.SettingsModels
	reduced := a.ReduceMotion(c)

	anim.NativeScroll(c, p, "provider-editor-magpie", &st.EditorScroll, anim.NativeScrollOptions{
		Reduced:     reduced,
		TopInset:    6,
		BottomInset: 6,
	}, func() {
		ui.Column(c).FillWidth().Padding(theme.Space20, theme.Space24).Gap(theme.Space16).Children(func() {
			ui.Row(c).FillWidth().Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
				buildProviderAvatar(c, prov.Name, 36, !prov.Enabled, p)
				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
					ui.Text(c, prov.Name).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
					ui.Text(c, m.ProviderSummary(llm.APIFormatLabel(prov.API), len(prov.Models))).
						FontSize(theme.FontCaption).TextColor(p.InkMuted)
				})
				if a.Gateway.Connected {
					kit.SettingsSwitch(c, "magpie-enable", m.ProviderEnable(), a.Gateway.IsEnabled(), a.ReduceMotion(c), p, func(on bool) {
						setproviders.ToggleMagpieEnabled(a.App, on)
					})
				}
				badgeText, tone := m.SettingsModelsDisconnected(), display.BadgeNeutral
				if a.GatewayError != "" {
					badgeText, tone = m.SettingsModelsConfigError(), display.BadgeDanger
				} else if a.Gateway.Connected {
					badgeText, tone = m.SettingsModelsConnected(len(a.Gateway.Models)), display.BadgeSuccess
				}
				display.Badge(c, p, display.BadgeSpec{Text: badgeText, Tone: tone, Dot: true, Outlined: true, FontSize: theme.FontCaption})
			})

			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "magpie-managed-banner",
				Tone:   feedback.BannerInfo,
				Icon:   icons.Info,
				Detail: m.ModelSettingsPluginManaged("Magpie"),
			})

			if a.GatewayError != "" {
				feedback.Banner(c, p, feedback.BannerSpec{
					Key:    "magpie-managed-error",
					Tone:   feedback.BannerDanger,
					Icon:   icons.TriangleAlert,
					Title:  m.SettingsModelsConfigError(),
					Detail: a.GatewayError,
				})
			}

			if a.Gateway.Connected {
				ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					res, tested := st.ProviderTestResults[prov.ID]
					setproviders.BuildProviderTestButton(a.App, c, prov.ID, st.TestingProviders[prov.ID], tested, res, p, m, nil)
					action.Button(c, p, action.ButtonSpec{
						Key:     "magpie-disconnect",
						Label:   m.ProviderMagpieDisconnect(),
						Icon:    icons.Trash2,
						Tone:    action.ToneDangerOutline,
						Size:    action.SizeLG,
						OnClick: func() { setproviders.DisconnectMagpie(a.App) },
					})
				})
				if res, tested := st.ProviderTestResults[prov.ID]; tested && !res.OK {
					feedback.Banner(c, p, feedback.BannerSpec{Key: "magpie-test-error", Tone: feedback.BannerDanger, Icon: icons.CircleAlert, Detail: res.Message})
				}
			}

			// 折叠式 Agent 插件目录与说明
			setupOpen := !a.Gateway.Connected || a.GatewayError != "" || st.SetupExpanded
			kit.SettingsSectionBlock(c, m.SettingsModelsSetupDisclosure(), p, func() {
				ui.Column(c).FillWidth().Radius(p.RCard).Clip().Children(func() {
					if a.Gateway.Connected && a.GatewayError == "" {
						toggle := ui.ButtonBase(c.Key("magpie-setup-toggle")).FillWidth().Padding(theme.Space10, theme.Space16).
							Gap(theme.Space8).AlignItems(ui.Center).Cursor(ui.CursorPointer).
							Label(m.SettingsModelsSetupDisclosure()).Expanded(setupOpen)
						arrowCol := anim.ChevronHoverColor(p, toggle, "magpie-chev-col", toggle.Hovered(), p.InkFaint, p.InkMuted)
						toggle.Children(func() {
							ui.Icon(c, icons.Folder).Size(14, 14).TextColor(p.InkFaint).Shrink(0)
							ui.Text(c, agentDir).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0)
							anim.RotatingChevron(c, setupOpen, 12, arrowCol, 0, reduced)
						})
						toggle.OnClick(func() { st.SetupExpanded = !st.SetupExpanded })
					}
					anim.PlumeCollapse(c, "magpie-setup-body", setupOpen, reduced, func() {
						kit.SettingsRow(c, m.SettingsModelsAgentDirTitle(), agentDir, p, func() {
							ui.Row(c).Gap(theme.Space6).Children(func() {
								kit.SettingsButton(c, "copy-agent-dir", m.SettingsModelsCopyPath(), p, func() {
									mygo.Clipboard.WriteText(agentDir)
									a.PushToast(ui.Toast{Title: m.SettingsModelsCopiedPathToast(), Type: "success"})
								})
								kit.SettingsButton(c, "show-agent-dir", m.SettingsRevealInFinder(), p, func() {
									mygo.Shell.ShowItemInFolder(agentDir)
								})
							})
						})
					})
				})
			})
			setcatalog.BuildProviderModelsSection(a.App, c, prov, p, m)
		})
	})
}
