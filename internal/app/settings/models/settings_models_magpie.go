// settings_models_magpie.go 渲染 Magpie 网关双向编辑器：支持重命名、启停、修改 API 格式/BaseURL/APIKey、
// 测速、断开连接，以及可增删改/拉取刷新的模型列表（均原子写回 credentials.json）。
package models

import (
	"strings"

	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildMagpieManagedEditor(c *ui.Context, prov llm.ProviderConfig, p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	reduced := a.ReduceMotion(c)

	winW, _ := c.Size()
	_, detailW, _ := kit.SettingsModelsLayoutWidths(winW)
	padX := theme.Space24
	if detailW < 560 {
		padX = theme.Space16
	}
	anim.NativeScroll(c, p, "provider-editor-magpie", &st.EditorScroll, anim.NativeScrollOptions{
		Reduced:     reduced,
		TopInset:    6,
		BottomInset: 6,
	}, func() {
		ui.Column(c).FillWidth().Padding(theme.Space20, padX).Gap(theme.Space16).Children(func() {
			a.buildMagpieHeading(c, prov, p, m)

			if st.SaveError != "" {
				feedback.Banner(c, p, feedback.BannerSpec{
					Key:    "magpie-save-error",
					Tone:   feedback.BannerDanger,
					Icon:   icons.CircleAlert,
					Detail: st.SaveError,
				})
			}

			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "magpie-managed-banner",
				Tone:   feedback.BannerInfo,
				Icon:   icons.Info,
				Detail: "已接入 Magpie 网关：编辑名称、连接、密钥与模型列表将直接写回 magpie/credentials.json，不写入 settings.json 且不参与导入导出。",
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
				a.buildMagpieConnectionCard(c, prov, reduced, p, m)
			}

			a.buildMagpieModelsSection(c, prov, p, m)
		})
	})
}

func (a *view) buildMagpieHeading(c *ui.Context, prov llm.ProviderConfig, p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	ui.Row(c.Key("magpie-heading")).FillWidth().Wrap().GapX(theme.Space12).GapY(theme.Space8).AlignItems(ui.Center).Children(func() {
		buildProviderAvatar(c, prov.Name, 36, !prov.Enabled, p)
		ui.Column(c).Grow(1).Basis(160).MinWidth(0).MaxWidthPercent(100).Gap(theme.Space2).Children(func() {
			if st.Renaming && a.Gateway.Connected {
				commit := func() {
					st.Renaming = false
					next := strings.TrimSpace(st.DraftName)
					if next != "" && next != prov.Name {
						a.updateMagpieGateway(func(gw *magpie.Gateway) { gw.Name = next })
					} else {
						st.DraftName = prov.Name
					}
				}
				ui.TextInputBase(c.Key("magpie-rename-input"), &st.DraftName).
					FillWidth().MinWidth(0).Padding(theme.Space2, 0).
					FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink).
					Label(m.ProviderRename()).Bind(&st.RenameH).OnSubmit(commit).
					OnTextKey(func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEscape {
							st.Renaming = false
							st.DraftName = prov.Name
							return true
						}
						return false
					})
			} else if a.Gateway.Connected {
				ui.Row(c).FillWidth().MinWidth(0).AlignItems(ui.Center).Children(func() {
					nameBtn := ui.ButtonBase(c.Key("magpie-name-btn")).Radius(p.RSM).Padding(2, 6, 2, 0).
						Shrink(1).MinWidth(0).MaxWidthPercent(100).Clip().
						Justify(ui.Start).Cursor(ui.CursorPointer).Label(m.ProviderRename()).Tooltip(m.ProviderRename())
					bg := ui.Transparent
					if nameBtn.Hovered() {
						bg = p.CardHover
					}
					p.Hover(nameBtn.Background(bg)).Children(func() {
						ui.Text(c, prov.Name).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
					})
					nameBtn.OnClick(func() {
						st.DraftName = prov.Name
						st.Renaming = true
						st.RenameH.Focus(c)
					})
				})
			} else {
				ui.Text(c, prov.Name).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			}
			ui.Text(c, m.ProviderSummary(llm.APIFormatLabel(prov.API), len(prov.Models))).
				FontSize(theme.FontCaption).TextColor(p.InkMuted).SingleLine()
		})

		if a.Gateway.Connected {
			kit.SettingsSwitch(c, "magpie-enable", m.ProviderEnable(), a.Gateway.IsEnabled(), a.ReduceMotion(c), p, func(on bool) {
				setproviders.ToggleMagpieEnabled(a.App, a.host.Providers, on)
			})
			action.IconButton(c, p, action.IconSpec{
				Key: "magpie-rename-icon", Icon: icons.Pencil, Label: m.ProviderRename(),
				Size: theme.HeightMD, IconSize: 14, Tone: action.IconToneGhost,
				OnClick: func() {
					st.DraftName = prov.Name
					st.Renaming = true
					st.RenameH.Focus(c)
				},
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
}

func (a *view) buildMagpieConnectionCard(c *ui.Context, prov llm.ProviderConfig, reduced bool, p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	testing := st.TestingProviders[prov.ID]
	testRes, hasTestRes := st.ProviderTestResults[prov.ID]

	kit.SettingsSectionBlock(c, m.ProviderConnectionSection(), p, func() {
		kit.BuildProviderFieldRow(c, "Base URL", "", p, func() {
			urlTrim := strings.TrimSpace(st.DraftBaseURL)
			badURL := urlTrim != "" && !llm.IsValidHTTPURL(urlTrim)
			_, in := form.TextField(c, p, form.TextFieldSpec{
				BoxKey:      "magpie-url-box",
				InputKey:    "magpie-url-input",
				Value:       &st.DraftBaseURL,
				Label:       "Base URL",
				Placeholder: "http://127.0.0.1:4321",
				Height:      theme.HeightForm,
				FontSize:    theme.FontControl,
				Invalid:     badURL,
				Handle:      &st.UrlH,
			})
			in.Font("monospace")
			if in.Changed() {
				next := strings.TrimSpace(st.DraftBaseURL)
				if next != "" && llm.IsValidHTTPURL(next) {
					if next != a.Gateway.BaseURL {
						a.updateMagpieGateway(func(gw *magpie.Gateway) { gw.BaseURL = next })
					} else {
						st.SaveError = ""
					}
				}
			}
		})

		kit.BuildProviderFieldRow(c, m.ProviderApiFormat(), "", p, func() {
			winW, _ := c.Size()
			_, detailW, _ := kit.SettingsModelsLayoutWidths(winW)
			compactSeg := detailW < 440
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				selected := 2
				for i, f := range providerAPIFormats {
					if f == prov.API {
						selected = i
						break
					}
				}
				if anim.PlumeSegmented(c, "magpie-api-format", &selected, providerAPIFormatLabels, compactSeg, reduced, p) {
					nextAPI := string(providerAPIFormats[selected])
					a.updateMagpieGateway(func(gw *magpie.Gateway) { gw.API = nextAPI })
				}
			})
		})

		kit.BuildProviderFieldRow(c, "API Key", "", p, func() {
			ui.Row(c).FillWidth().Wrap().GapX(theme.Space8).GapY(theme.Space8).AlignItems(ui.Center).Children(func() {
				placeholder := m.ProviderKeySavedPlaceholder()
				if strings.TrimSpace(a.Gateway.APIKey) == "" {
					placeholder = "sk-…"
				}
				commitKey := func() {
					nextKey := strings.TrimSpace(st.DraftAPIKey)
					if nextKey != "" {
						a.updateMagpieGateway(func(gw *magpie.Gateway) { gw.APIKey = nextKey })
						st.DraftAPIKey = ""
						st.ShowAPIKey = false
					}
				}
				eyeLabel := m.ProviderShowKey()
				if st.ShowAPIKey {
					eyeLabel = m.ProviderHideKey()
				}
				ui.Row(c.Key("magpie-key-field-group")).Grow(1).Basis(220).MinWidth(0).MaxWidthPercent(100).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					ui.Row(c.Key("magpie-key-wrap")).Grow(1).MinWidth(0).Children(func() {
						_, keyIn := form.TextField(c, p, form.TextFieldSpec{
							BoxKey:      "magpie-key-box",
							InputKey:    "magpie-key-input",
							Value:       &st.DraftAPIKey,
							Label:       "API Key",
							Placeholder: placeholder,
							Height:      theme.HeightForm,
							FontSize:    theme.FontControl,
							Handle:      &st.KeyH,
						})
						keyIn.Font("monospace")
						if !st.ShowAPIKey {
							keyIn.Password()
						}
						keyIn.OnTextKey(func(k ui.TextKey) bool {
							if k.Mods == 0 && k.Key == ui.KeyEscape {
								st.DraftAPIKey = ""
								st.ShowAPIKey = false
								k.SetText("")
								return true
							}
							return false
						})
						if keyIn.Submitted() {
							commitKey()
						}
					})
					action.IconButton(c, p, action.IconSpec{
						Key: "magpie-key-eye", Icon: icons.Eye, Label: eyeLabel,
						Size: theme.HeightForm, IconSize: 14, Tone: action.IconToneActiveAccent,
						Active: st.ShowAPIKey, Disabled: st.DraftAPIKey == "",
						OnClick: func() { st.ShowAPIKey = !st.ShowAPIKey },
					})
				})
				ui.Row(c.Key("magpie-key-actions")).Wrap().Gap(theme.Space8).AlignItems(ui.Center).Shrink(0).MaxWidthPercent(100).Children(func() {
					if strings.TrimSpace(st.DraftAPIKey) != "" {
						action.Button(c, p, action.ButtonSpec{
							Key: "magpie-key-save", Label: m.CommonSave(), Icon: icons.Check,
							Tone: action.TonePrimary, Size: action.SizeLG, OnClick: commitKey,
						})
					}
					setproviders.BuildProviderTestButton(a.App, a.host.Providers, c, prov.ID, testing, hasTestRes, testRes, p, m, func() {
						if strings.TrimSpace(st.DraftAPIKey) != "" {
							commitKey()
						}
					})
					action.Button(c, p, action.ButtonSpec{
						Key:     "magpie-disconnect",
						Label:   m.ProviderMagpieDisconnect(),
						Icon:    icons.Trash2,
						Tone:    action.ToneDangerOutline,
						Size:    action.SizeLG,
						OnClick: func() { setproviders.DisconnectMagpie(a.App, a.host.Providers) },
					})
				})
			})
		})
		setproviders.BuildProviderTestFeedback(a.App, c, prov.ID, testing, hasTestRes, testRes, p, m)
	})
}

func (a *view) applyMagpieGatewayUpdate(next magpie.Gateway) {
	next.Connected = true
	a.Gateway = next
	a.GatewayError = ""
	a.Settings.SettingsModels.SaveError = ""
	setproviders.RebuildModels(a.App, a.providersHost())
}

func (a *view) updateMagpieGateway(mutate func(*magpie.Gateway)) {
	if !a.Gateway.Connected {
		return
	}
	prev := a.Gateway
	next := prev
	next.Models = append([]magpie.Model(nil), a.Gateway.Models...)
	if mutate != nil {
		mutate(&next)
	}
	if a.DataDir != "" {
		if err := magpie.Write(a.DataDir, next); err != nil {
			a.Settings.SettingsModels.SaveError = err.Error()
			return
		}
	}
	if next.BaseURL != prev.BaseURL || next.API != prev.API || next.APIKey != prev.APIKey {
		setproviders.ClearProviderTestResult(a.App, setproviders.MagpieVirtualProviderID)
	}
	a.applyMagpieGatewayUpdate(next)
}
