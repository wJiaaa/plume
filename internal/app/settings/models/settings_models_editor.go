// settings_models_editor.go 渲染右侧供应商编辑器（标题重命名/启停/删除、常规与只读连接配置表单及测速）。
package models

import (
	"cmp"
	"fmt"
	"plume/internal/app/state/kit"
	"strings"

	"github.com/egoist/mygo/ui"

	setcatalog "plume/internal/app/settings/catalog"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildProviderEditor(c *ui.Context, prov llm.ProviderConfig, p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	reduced := a.ReduceMotion(c)

	winW, _ := c.Size()
	_, detailW, _ := kit.SettingsModelsLayoutWidths(winW)
	padX := theme.Space24
	if detailW < 560 {
		padX = theme.Space16
	}
	anim.NativeScroll(c, p, "provider-editor-scroll-"+prov.ID, &st.EditorScroll, anim.NativeScrollOptions{
		Reduced:     reduced,
		TopInset:    6,
		BottomInset: 6,
	}, func() {
		ui.Column(c.Key("provider-editor-"+prov.ID)).FillWidth().Padding(theme.Space20, padX).Gap(theme.Space20).Children(func() {
			a.buildProviderHeading(c, prov, p, m)

			if st.SaveError != "" {
				feedback.Banner(c, p, feedback.BannerSpec{
					Key:    "provider-save-error",
					Tone:   feedback.BannerDanger,
					Icon:   icons.CircleAlert,
					Detail: st.SaveError,
				})
			}

			body := ui.Column(c).FillWidth().Gap(theme.Space20)
			if !prov.Enabled {
				body.Opacity(0.62)
			}
			body.Children(func() {
				a.buildProviderConnectionCard(c, prov, reduced, p, m)
				if prov.Route == llm.ProviderRoutePluginEngine {
					a.buildPluginEngineModelsSection(c, prov, p, m)
				} else {
					setcatalog.BuildProviderModelsSection(a.App, a.host.catalogHost(), c, prov, p, m)
				}
			})
		})
	})
}

func (a *view) buildProviderHeading(c *ui.Context, prov llm.ProviderConfig, p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	isEngine := prov.Route == llm.ProviderRoutePluginEngine
	ui.Row(c.Key("provider-heading-" + prov.ID)).FillWidth().Wrap().GapX(theme.Space12).GapY(theme.Space8).AlignItems(ui.Center).Children(func() {
		buildProviderAvatar(c, prov.Name, 36, !prov.Enabled, p)

		ui.Column(c).Grow(1).Basis(160).MinWidth(0).MaxWidthPercent(100).Gap(theme.Space2).Children(func() {
			if !isEngine && st.Renaming {
				commit := func() {
					st.Renaming = false
					next := strings.TrimSpace(st.DraftName)
					if next != "" && next != prov.Name {
						setproviders.UpdateProvider(a.App, a.host.Providers, prov.ID, func(cfg *llm.ProviderConfig) { cfg.Name = next })
					} else {
						st.DraftName = prov.Name
					}
				}
				ui.TextInputBase(c.Key("provider-rename-input-"+prov.ID), &st.DraftName).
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
			} else if isEngine {
				ui.Text(c, prov.Name).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
			} else {
				ui.Row(c).FillWidth().MinWidth(0).AlignItems(ui.Center).Children(func() {
					nameBtn := ui.ButtonBase(c.Key("provider-name-btn-"+prov.ID)).Radius(p.RSM).Padding(2, 6, 2, 0).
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
			}
			summaryLabel := llm.APIFormatLabel(prov.API)
			if isEngine {
				summaryLabel = "插件引擎"
			}
			ui.Text(c, m.ProviderSummary(summaryLabel, len(prov.Models))).
				FontSize(theme.FontCaption).TextColor(p.InkMuted).SingleLine()
		})

		if isEngine {
			badgeTone := display.BadgeInfo
			if !prov.Enabled {
				badgeTone = display.BadgeNeutral
			}
			display.Badge(c, p, display.BadgeSpec{Text: m.ModelSettingsPluginTag(), Tone: badgeTone, Outlined: true, FontSize: theme.FontCaption})
			return
		}

		kit.SettingsSwitch(c, "provider-enable-"+prov.ID, m.ProviderEnable(), prov.Enabled, a.ReduceMotion(c), p, func(on bool) {
			setproviders.UpdateProvider(a.App, a.host.Providers, prov.ID, func(cfg *llm.ProviderConfig) { cfg.Enabled = on })
		})

		ui.Row(c).Shrink(0).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			action.IconButton(c, p, action.IconSpec{
				Key:      "provider-rename-icon-" + prov.ID,
				Icon:     icons.Pencil,
				Label:    m.ProviderRename(),
				Size:     theme.HeightMD,
				IconSize: 14,
				Tone:     action.IconToneGhost,
				OnClick: func() {
					st.DraftName = prov.Name
					st.Renaming = true
					st.RenameH.Focus(c)
				},
			})
			action.IconButton(c, p, action.IconSpec{
				Key:      "provider-delete-icon-" + prov.ID,
				Icon:     icons.Trash2,
				Label:    m.ProviderDelete(),
				Size:     theme.HeightMD,
				IconSize: 14,
				Tone:     action.IconToneDangerHover,
				Disabled: prov.Route == llm.ProviderRouteChatGPTPlan && setproviders.ChatGPTBusy(a.App),
				OnClick: func() {
					st.DeleteProviderConf = &state.ProviderDeleteConfirmState{
						ProviderID:   prov.ID,
						ProviderName: prov.Name,
						ModelCount:   len(prov.Models),
					}
				},
			})
		})
	})
}

func (a *view) buildProviderConnectionCard(c *ui.Context, prov llm.ProviderConfig, reduced bool, p theme.Palette, m locales.Messages) {
	if prov.Route == llm.ProviderRoutePluginEngine {
		pluginLabel := cmp.Or(strings.TrimSpace(prov.ManagedBy), prov.Name)
		feedback.Banner(c, p, feedback.BannerSpec{
			Key:    "provider-plugin-engine-banner-" + prov.ID,
			Tone:   feedback.BannerInfo,
			Icon:   icons.Info,
			Title:  "外部插件执行引擎托管",
			Detail: fmt.Sprintf("该模型组由外部插件（%s）作为执行引擎托管，认证、版本检查与模型刷新请在「扩展 / 插件市场」中打开对应插件的设置页操作。", pluginLabel),
		})
		return
	}
	st := &a.Settings.SettingsModels
	testing := st.TestingProviders[prov.ID]
	testRes, hasTestRes := st.ProviderTestResults[prov.ID]

	if prov.ReadOnlyConnection {
		setproviders.BuildReadOnlyProviderConnectionCard(a.App, a.host.Providers, c, prov, testing, hasTestRes, testRes, p, m)
		return
	}

	kit.SettingsSectionBlock(c, m.ProviderConnectionSection(), p, func() {
		// Base URL
		kit.BuildProviderFieldRow(c, "Base URL", "", p, func() {
			urlTrim := strings.TrimSpace(st.DraftBaseURL)
			badURL := urlTrim != "" && !llm.IsValidHTTPURL(urlTrim)
			_, in := form.TextField(c, p, form.TextFieldSpec{
				BoxKey:      "provider-url-box-" + prov.ID,
				InputKey:    "provider-url-input-" + prov.ID,
				Value:       &st.DraftBaseURL,
				Label:       "Base URL",
				Placeholder: "https://api.example.com/v1",
				Height:      theme.HeightForm,
				FontSize:    theme.FontControl,
				Invalid:     badURL,
				Handle:      &st.UrlH,
			})
			in.Font("monospace")
			if in.Changed() {
				// 必须在 form.TextField 写回本帧输入后重新读取并校验，避免使用构建前的过期局部变量丢字或丢改动。
				next := strings.TrimSpace(st.DraftBaseURL)
				if next != "" && llm.IsValidHTTPURL(next) {
					if next != prov.BaseURL {
						setproviders.UpdateProvider(a.App, a.host.Providers, prov.ID, func(cfg *llm.ProviderConfig) { cfg.BaseURL = next })
					} else {
						st.SaveError = ""
					}
				}
			}
		})

		// API Format
		kit.BuildProviderFieldRow(c, m.ProviderApiFormat(), "", p, func() {
			winW, _ := c.Size()
			_, detailW, _ := kit.SettingsModelsLayoutWidths(winW)
			compactSeg := detailW < 440
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				selected := 1
				for i, f := range providerAPIFormats {
					if f == prov.API {
						selected = i
						break
					}
				}
				if anim.PlumeSegmented(c, "provider-api-"+prov.ID, &selected, providerAPIFormatLabels, compactSeg, reduced, p) {
					nextAPI := providerAPIFormats[selected]
					setproviders.UpdateProvider(a.App, a.host.Providers, prov.ID, func(cfg *llm.ProviderConfig) { cfg.API = nextAPI })
				}
			})
		})

		// API Key + Test button
		kit.BuildProviderFieldRow(c, "API Key", "", p, func() {
			ui.Row(c).FillWidth().Wrap().GapX(theme.Space8).GapY(theme.Space8).AlignItems(ui.Center).Children(func() {
				placeholder := "sk-…"
				hasSavedKey := prov.HasKey || prov.APIKey != ""
				if hasSavedKey {
					placeholder = m.ProviderKeySavedPlaceholder()
				}
				commitKey := func() {
					nextKey := strings.TrimSpace(st.DraftAPIKey)
					if nextKey != "" {
						setproviders.UpdateProvider(a.App, a.host.Providers, prov.ID, func(cfg *llm.ProviderConfig) { cfg.APIKey = nextKey })
						st.DraftAPIKey = ""
						st.ShowAPIKey = false
					}
				}
				eyeLabel := m.ProviderShowKey()
				if st.ShowAPIKey {
					eyeLabel = m.ProviderHideKey()
				}
				ui.Row(c.Key("provider-key-field-group-" + prov.ID)).Grow(1).Basis(220).MinWidth(0).MaxWidthPercent(100).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					box := ui.Row(c.Key("provider-key-wrap-" + prov.ID)).Grow(1).MinWidth(0)
					box.Children(func() {
						_, keyIn := form.TextField(c, p, form.TextFieldSpec{
							BoxKey:      "provider-key-box-" + prov.ID,
							InputKey:    "provider-key-input-" + prov.ID,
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
						Key:      "provider-key-eye-" + prov.ID,
						Icon:     icons.Eye,
						Label:    eyeLabel,
						Size:     theme.HeightForm,
						IconSize: 14,
						Tone:     action.IconToneActiveAccent,
						Active:   st.ShowAPIKey,
						Disabled: st.DraftAPIKey == "",
						OnClick:  func() { st.ShowAPIKey = !st.ShowAPIKey },
					})
				})

				ui.Row(c.Key("provider-key-actions-" + prov.ID)).Wrap().Gap(theme.Space8).AlignItems(ui.Center).Shrink(0).MaxWidthPercent(100).Children(func() {
					if strings.TrimSpace(st.DraftAPIKey) != "" {
						action.Button(c, p, action.ButtonSpec{
							Key:     "provider-key-save-" + prov.ID,
							Label:   m.CommonSave(),
							Icon:    icons.Check,
							Tone:    action.TonePrimary,
							Size:    action.SizeLG,
							OnClick: commitKey,
						})
					} else if hasSavedKey {
						action.IconButton(c, p, action.IconSpec{
							Key:      "provider-key-clear-" + prov.ID,
							Icon:     icons.Trash2,
							Label:    m.ProviderClearKey(),
							Tooltip:  m.ProviderClearKey(),
							Size:     theme.HeightForm,
							IconSize: 14,
							Tone:     action.IconToneDangerHover,
							OnClick:  func() { setproviders.ClearProviderAPIKey(a.App, a.host.Providers, prov.ID) },
						})
					}
					setproviders.BuildProviderTestButton(a.App, a.host.Providers, c, prov.ID, testing, hasTestRes, testRes, p, m, func() {
						if strings.TrimSpace(st.DraftAPIKey) != "" {
							commitKey()
						}
					})
				})
			})
		})
		setproviders.BuildProviderTestFeedback(a.App, c, prov.ID, testing, hasTestRes, testRes, p, m)
	})
}

func (a *view) buildPluginEngineModelsSection(c *ui.Context, prov llm.ProviderConfig, p theme.Palette, m locales.Messages) {
	activeModel, hasActive := a.ActiveModel()
	ui.Column(c.Key("engine-models-sec-" + prov.ID)).FillWidth().Gap(theme.Space10).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			ui.Text(c, m.ProviderModelsTitle()).FontSize(theme.FontBody).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			if len(prov.Models) > 0 {
				ui.Text(c, fmt.Sprintf("%d", len(prov.Models))).FontSize(theme.FontCaption).FontFeatures("tnum").TextColor(p.InkFaint)
			}
		})
		ui.Column(c.Key("engine-models-card-"+prov.ID)).FillWidth().Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Clip().Children(func() {
			if len(prov.Models) == 0 {
				ui.Box(c).FillWidth().Padding(24, theme.Space16).Center().Children(func() {
					ui.Text(c, m.ProviderModelsEmpty()).FontSize(theme.FontControl).TextColor(p.InkFaint)
				})
				return
			}
			for i, mod := range prov.Models {
				fullID := prov.ID + "/" + mod.ModelID
				isDefault := hasActive && activeModel.Id == fullID
				row := ui.Row(c.Key("engrow-"+prov.ID+"-"+mod.ModelID)).FillWidth().Padding(theme.Space8, theme.Space12).Gap(theme.Space8).AlignItems(ui.Center)
				if i > 0 {
					row.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
				}
				bg := ui.Transparent
				if row.Hovered() {
					bg = p.CardHover
				} else if isDefault {
					bg = p.Accent.Alpha(0.06)
				}
				p.Hover(row.Background(bg)).Children(func() {
					btn := ui.ButtonBase(c.Key("engbtn-"+prov.ID+"-"+mod.ModelID)).Grow(1).MinWidth(0).Clip().Padding(theme.Space2, 0).
						Gap(theme.Space10).AlignItems(ui.Center).Justify(ui.Start).Label(m.SettingsModelsSelectRowLabel(mod.ModelID)).Tooltip(mod.ModelID).Disabled(!prov.Enabled)
					if prov.Enabled {
						btn.Cursor(ui.CursorPointer)
					}
					btn.Children(func() {
						ui.Box(c).Size(24, 24).Radius(p.RSM).Background(p.Shell).Border(1, p.LineSoft).Center().Shrink(0).Children(func() {
							kit.BuildModelBrandIcon(c, kit.BrandOfModel(mod.ModelID, mod.Name), 13, p)
						})
						ui.Text(c, mod.ModelID).Font("monospace").FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
						if mod.Name != "" && mod.Name != mod.ModelID {
							ui.Text(c, mod.Name).FontSize(theme.FontCaption).TextColor(p.InkMuted).SingleLine().Shrink(1).MinWidth(0)
						}
						if isDefault {
							display.Badge(c, p, display.BadgeSpec{Text: m.ProviderModelsDefaultBadge(), Tone: display.BadgeInfo, FontSize: theme.FontMicro})
						}
					})
					btn.OnClick(func() { setproviders.SetDefaultModelID(a.App, a.host.Providers, fullID) })
					if winText := kit.FormatWindow(mod.ContextWindow); winText != "" {
						ui.Row(c).Width(48).Height(20).Shrink(0).Radius(p.RXS).Background(p.Shell).Border(1, p.LineSoft).Center().Tooltip(m.SettingsModelsContextSuffix(winText)).Children(func() {
							ui.Text(c, winText).Font("monospace").FontFeatures("tnum").FontSize(theme.FontMicro).TextColor(p.InkMuted).SingleLine()
						})
					}
				})
			}
		})
	})
}
