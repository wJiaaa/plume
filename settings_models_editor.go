// settings_models_editor.go 渲染右侧供应商编辑器（标题重命名/启停/删除、连接配置表单与测速）以及 Magpie 托管视图。
package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/magpie"
	"plume/internal/ui/action"
	"plume/internal/ui/data"
	"plume/internal/ui/feedback"
	"plume/internal/ui/form"
	"plume/internal/ui/theme"
)

func (a *app) buildProviderEditor(c *ui.Context, prov llm.ProviderConfig, p palette, m locales.Messages) {
	st := &a.settingsModels
	reduced := a.reduceMotion(c)

	ui.Scroll(c.Key("provider-editor-scroll-" + prov.ID)).Grow(1).MinHeight(0).FillWidth().
		TrackScroll(&st.editorScroll).Children(func() {
		ui.Column(c.Key("provider-editor-"+prov.ID)).FillWidth().Padding(theme.Space20, theme.Space24).Gap(theme.Space20).Children(func() {
			a.buildProviderHeading(c, prov, p, m)

			if st.saveError != "" {
				feedback.Banner(c, p.core, feedback.BannerSpec{
					Key:    "provider-save-error",
					Tone:   feedback.BannerDanger,
					Icon:   iconCircleAlert,
					Detail: st.saveError,
				})
			}

			body := ui.Column(c).FillWidth().Gap(theme.Space20)
			if !prov.Enabled {
				body.Opacity(0.62)
			}
			body.Children(func() {
				a.buildProviderConnectionCard(c, prov, reduced, p, m)
				a.buildProviderModelsSection(c, prov, p, m)
			})
		})
	})
}

func (a *app) buildProviderHeading(c *ui.Context, prov llm.ProviderConfig, p palette, m locales.Messages) {
	st := &a.settingsModels
	ui.Row(c.Key("provider-heading-" + prov.ID)).FillWidth().Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
		buildProviderAvatar(c, prov.Name, 36, !prov.Enabled, p)

		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			if st.renaming {
				commit := func() {
					st.renaming = false
					next := strings.TrimSpace(st.draftName)
					if next != "" && next != prov.Name {
						a.updateProvider(prov.ID, func(cfg *llm.ProviderConfig) { cfg.Name = next })
					} else {
						st.draftName = prov.Name
					}
				}
				_, in := form.TextField(c, p.core, form.TextFieldSpec{
					BoxKey:    "provider-rename-box",
					InputKey:  "provider-rename-input",
					Value:     &st.draftName,
					Label:     m.ProviderRename(),
					Height:    theme.HeightMD,
					FontSize:  theme.FontTitle,
					AutoFocus: true,
					Handle:    &st.renameH,
					OnTextKey: func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEnter {
							commit()
							return true
						}
						if k.Mods == 0 && k.Key == ui.KeyEscape {
							st.renaming = false
							st.draftName = prov.Name
							return true
						}
						return false
					},
				})
				if in.Submitted() {
					commit()
				}
			} else {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					nameBtn := ui.ButtonBase(c.Key("provider-name-btn-"+prov.ID)).Radius(p.rSM).Padding(2, 6, 2, 0).
						Justify(ui.Start).Cursor(ui.CursorPointer).Label(m.ProviderRename()).Tooltip(m.ProviderRename())
					bg := ui.Transparent
					if nameBtn.Hovered() {
						bg = p.cardHover
					}
					p.hover(nameBtn.Background(bg)).Children(func() {
						ui.Text(c, prov.Name).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.ink).SingleLine()
					})
					nameBtn.OnClick(func() {
						st.draftName = prov.Name
						st.renaming = true
						st.renameH.Focus(c)
					})
				})
			}
			ui.Text(c, m.ProviderSummary(llm.APIFormatLabel(prov.API), len(prov.Models))).
				FontSize(theme.FontCaption).TextColor(p.inkMuted).SingleLine()
		})

		a.settingsSwitch(c, "provider-enable-"+prov.ID, m.ProviderEnable(), prov.Enabled, p, func(on bool) {
			a.updateProvider(prov.ID, func(cfg *llm.ProviderConfig) { cfg.Enabled = on })
		})

		ui.Row(c).Shrink(0).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			action.IconButton(c, p.core, action.IconSpec{
				Key:      "provider-rename-icon-" + prov.ID,
				Icon:     iconPencil,
				Label:    m.ProviderRename(),
				Size:     theme.HeightMD,
				IconSize: 14,
				Tone:     action.IconToneGhost,
				OnClick: func() {
					st.draftName = prov.Name
					st.renaming = true
					st.renameH.Focus(c)
				},
			})
			action.IconButton(c, p.core, action.IconSpec{
				Key:      "provider-delete-icon-" + prov.ID,
				Icon:     iconTrash2,
				Label:    m.ProviderDelete(),
				Size:     theme.HeightMD,
				IconSize: 14,
				Tone:     action.IconToneDangerHover,
				OnClick: func() {
					st.deleteProviderConf = &providerDeleteConfirmState{
						providerID:   prov.ID,
						providerName: prov.Name,
						modelCount:   len(prov.Models),
					}
				},
			})
		})
	})
}

func (a *app) buildProviderConnectionCard(c *ui.Context, prov llm.ProviderConfig, reduced bool, p palette, m locales.Messages) {
	st := &a.settingsModels
	testing := st.testingProviders[prov.ID]
	testRes, hasTestRes := st.providerTestResults[prov.ID]

	a.settingsSectionBlock(c, m.ProviderConnectionSection(), p, func() {
		// Base URL
		buildProviderFieldRow(c, "Base URL", "", p, func() {
			urlTrim := strings.TrimSpace(st.draftBaseURL)
			badURL := urlTrim != "" && !llm.IsValidHTTPURL(urlTrim)
			_, in := form.TextField(c, p.core, form.TextFieldSpec{
				BoxKey:      "provider-url-box-" + prov.ID,
				InputKey:    "provider-url-input-" + prov.ID,
				Value:       &st.draftBaseURL,
				Label:       "Base URL",
				Placeholder: "https://api.example.com/v1",
				Height:      theme.HeightForm,
				FontSize:    theme.FontControl,
				Invalid:     badURL,
				Handle:      &st.urlH,
			})
			in.Font("monospace")
			if in.Changed() && strings.TrimSpace(st.draftBaseURL) != prov.BaseURL {
				next := strings.TrimSpace(st.draftBaseURL)
				a.updateProvider(prov.ID, func(cfg *llm.ProviderConfig) { cfg.BaseURL = next })
			}
		})

		// API Format
		buildProviderFieldRow(c, m.ProviderApiFormat(), m.ProviderApiFormatDetail(), p, func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				selected := 1
				for i, f := range providerAPIFormats {
					if f == prov.API {
						selected = i
						break
					}
				}
				if plumeSegmented(c, "provider-api-"+prov.ID, &selected, providerAPIFormatLabels, false, reduced, p) {
					nextAPI := providerAPIFormats[selected]
					a.updateProvider(prov.ID, func(cfg *llm.ProviderConfig) { cfg.API = nextAPI })
				}
			})
		})

		// API Key + Test button
		errNote := ""
		if hasTestRes && !testRes.OK && !testing {
			errNote = testRes.Message
		}
		buildProviderFieldRow(c, "API Key", errNote, p, func() {
			ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				placeholder := "sk-…"
				if prov.APIKey != "" {
					placeholder = m.ProviderKeySavedPlaceholder()
				}
				box := ui.Row(c.Key("provider-key-wrap-" + prov.ID)).Grow(1).MinWidth(0)
				box.Children(func() {
					_, keyIn := form.TextField(c, p.core, form.TextFieldSpec{
						BoxKey:      "provider-key-box-" + prov.ID,
						InputKey:    "provider-key-input-" + prov.ID,
						Value:       &st.draftAPIKey,
						Label:       "API Key",
						Placeholder: placeholder,
						Height:      theme.HeightForm,
						FontSize:    theme.FontControl,
						Handle:      &st.keyH,
					})
					keyIn.Font("monospace")
					if !st.showAPIKey {
						keyIn.Password()
					}
					if keyIn.Changed() {
						nextKey := strings.TrimSpace(st.draftAPIKey)
						if nextKey != "" {
							a.updateProvider(prov.ID, func(cfg *llm.ProviderConfig) { cfg.APIKey = nextKey })
						}
					}
				})

				eyeLabel := m.ProviderShowKey()
				if st.showAPIKey {
					eyeLabel = m.ProviderHideKey()
				}
				action.IconButton(c, p.core, action.IconSpec{
					Key:      "provider-key-eye-" + prov.ID,
					Icon:     iconEye,
					Label:    eyeLabel,
					Size:     theme.HeightForm,
					IconSize: 14,
					Tone:     action.IconToneActiveAccent,
					Active:   st.showAPIKey,
					OnClick:  func() { st.showAPIKey = !st.showAPIKey },
				})

				a.buildProviderTestButton(c, prov.ID, testing, hasTestRes, testRes, p, m)
			})
		})
	})
}

func buildProviderFieldRow(c *ui.Context, label, note string, p palette, control func()) {
	ui.Column(c).FillWidth().Padding(theme.Space12, theme.Space16).Gap(theme.Space6).Children(func() {
		ui.Row(c).FillWidth().Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, label).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
				TextColor(p.ink).Width(84).Shrink(0)
			ui.Box(c).Grow(1).MinWidth(0).Children(control)
		})
		if note != "" {
			noteColor := p.inkFaint
			if label == "API Key" {
				noteColor = p.danger
			}
			ui.Text(c, note).FontSize(theme.FontLabel).LineHeight(1.4).TextColor(noteColor).Padding(0, 0, 0, 96)
		}
	})
}

func (a *app) buildProviderTestButton(
	c *ui.Context,
	providerID string,
	testing, hasRes bool,
	res llm.ProviderTestResult,
	p palette,
	m locales.Messages,
) {
	key := "provider-test-btn-" + providerID
	switch {
	case testing:
		action.Button(c, p.core, action.ButtonSpec{Key: key, Label: m.ProviderTesting(), Icon: iconRefreshCw, Tone: action.ToneOutline, Size: action.SizeLG, Disabled: true})
	case hasRes && !res.OK:
		action.Button(c, p.core, action.ButtonSpec{Key: key, Label: m.ProviderTestFailed(), Icon: iconCircleAlert, Tone: action.ToneDangerOutline, Size: action.SizeLG, OnClick: func() { a.runProviderTest(providerID, "") }})
	case hasRes && res.OK:
		lbl, tip := m.ProviderTestPassed(), res.Message
		if res.LatencyMs > 0 {
			lbl = fmt.Sprintf("%dms", res.LatencyMs)
			tip = fmt.Sprintf("%s · %d ms", res.Message, res.LatencyMs)
		}
		btn := ui.ButtonBase(c.Key(key)).Height(theme.HeightForm).Padding(0, theme.Space12).Radius(p.rBtn).
			Gap(theme.Space6).Center().Cursor(ui.CursorPointer).Label(m.ProviderTest()).Tooltip(tip)
		bg := p.ok.Alpha(0.10)
		if btn.Pressed() {
			bg = p.ok.Alpha(0.20)
		} else if btn.Hovered() {
			bg = p.ok.Alpha(0.15)
		}
		p.hover(btn.Background(bg).Border(1, p.ok.Alpha(0.35))).Children(func() {
			ui.Icon(c, iconCheck).Size(13, 13).TextColor(p.ok).Shrink(0)
			ui.Text(c, lbl).Font("monospace").FontFeatures("tnum").FontSize(theme.FontCaption).
				FontWeight(theme.WeightMedium).TextColor(p.ok).SingleLine()
		})
		btn.OnClick(func() { a.runProviderTest(providerID, "") })
	default:
		action.Button(c, p.core, action.ButtonSpec{Key: key, Label: m.ProviderTest(), Icon: iconZap, Tone: action.ToneOutline, Size: action.SizeLG, OnClick: func() { a.runProviderTest(providerID, "") }})
	}
}

func (a *app) buildMagpieManagedEditor(c *ui.Context, prov llm.ProviderConfig, p palette, m locales.Messages) {
	agentDir := magpie.AgentDir(a.dataDir)
	st := &a.settingsModels
	reduced := a.reduceMotion(c)

	ui.Scroll(c.Key("provider-editor-magpie")).Grow(1).MinHeight(0).FillWidth().
		TrackScroll(&st.editorScroll).Children(func() {
		ui.Column(c).FillWidth().Padding(theme.Space20, theme.Space24).Gap(theme.Space16).Children(func() {
			ui.Row(c).FillWidth().Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
				buildProviderAvatar(c, "Magpie", 36, !prov.Enabled, p)
				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
					ui.Text(c, "Magpie").FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.ink)
					ui.Text(c, m.ProviderSummary(llm.APIFormatLabel(prov.API), len(prov.Models))).
						FontSize(theme.FontCaption).TextColor(p.inkMuted)
				})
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
				res, tested := st.providerTestResults[prov.ID]
				a.buildProviderTestButton(c, prov.ID, st.testingProviders[prov.ID], tested, res, p, m)
				if tested && !res.OK {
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
