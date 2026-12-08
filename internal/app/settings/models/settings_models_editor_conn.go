// settings_models_editor_conn.go 渲染普通供应商连接配置卡片（Base URL、API 格式、API Key 与测速）及外部插件引擎模型列表。
package models

import (
	"cmp"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildProviderConnectionCard(providerID string, reduced bool, p theme.Palette, m locales.Messages) {
	prov := setproviders.FindDisplayProvider(a.App, providerID)
	if prov == nil {
		return
	}
	if prov.Route == llm.ProviderRoutePluginEngine {
		pluginLabel := cmp.Or(strings.TrimSpace(prov.ManagedBy), prov.Name)
		feedback.Banner(p, feedback.BannerSpec{
			Key:    "provider-plugin-engine-banner-" + prov.ID,
			Tone:   feedback.BannerInfo,
			Icon:   icons.Info,
			Title:  "外部插件执行引擎托管",
			Detail: fmt.Sprintf("该模型组由外部插件（%s）作为执行引擎托管，认证、版本检查与模型刷新请在「扩展 / 插件市场」中打开对应插件的设置页操作。", pluginLabel),
		})
		return
	}
	st := &a.Settings.SettingsModels
	if prov.ReadOnlyConnection {
		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainSettings)
			cur := setproviders.FindDisplayProvider(a.App, providerID)
			if cur == nil {
				return
			}
			testing := st.TestingProviders[cur.ID]
			testRes, hasTestRes := st.ProviderTestResults[cur.ID]
			setproviders.BuildReadOnlyProviderConnectionCard(a.App, a.host.Providers, *cur, testing, hasTestRes, testRes, p, m)
		})
		return
	}

	urlSig := ui.NewSignal(st.DraftBaseURL)
	apiSig := ui.NewSignal(apiFormatIndex(prov.API, 1))
	keySig := ui.NewSignal(st.DraftAPIKey)
	showKeySig := ui.NewSignal(st.ShowAPIKey)
	ui.Watch(func() uint64 { return a.Signals.Watch(kit.DomainSettings) }, func(_, _ uint64) {
		if cur := setproviders.FindDisplayProvider(a.App, providerID); cur != nil {
			if idx := apiFormatIndex(cur.API, 1); apiSig.Peek() != idx {
				apiSig.Set(idx)
			}
		}
		if st.DraftForID == providerID && (!st.UrlH.Valid() || !ui.Untrack(st.UrlH.Focused)) {
			if urlSig.Peek() != st.DraftBaseURL {
				urlSig.Set(st.DraftBaseURL)
			}
		}
		if st.DraftForID == providerID && (!st.KeyH.Valid() || !ui.Untrack(st.KeyH.Focused)) {
			if keySig.Peek() != st.DraftAPIKey {
				keySig.Set(st.DraftAPIKey)
			}
		}
		if showKeySig.Peek() != st.ShowAPIKey {
			showKeySig.Set(st.ShowAPIKey)
		}
	})

	kit.SettingsSectionBlock(m.ProviderConnectionSection(), p, func() {
		kit.BuildProviderFieldRow("Base URL", "", p, func() {
			box, in := form.TextField(p, form.TextFieldSpec{
				BoxKey:      "provider-url-box-" + providerID,
				InputKey:    "provider-url-input-" + providerID,
				Value:       urlSig,
				Label:       "Base URL",
				Placeholder: "https://api.example.com/v1",
				Height:      theme.HeightForm,
				FontSize:    theme.FontControl,
				Ref:         &st.UrlH,
				OnChange: func(v string) {
					st.DraftBaseURL = v
					next := strings.TrimSpace(v)
					if next != "" && llm.IsValidHTTPURL(next) {
						cur := setproviders.FindDisplayProvider(a.App, providerID)
						if cur != nil && next != cur.BaseURL {
							setproviders.UpdateProvider(a.App, a.host.Providers, providerID, func(cfg *llm.ProviderConfig) { cfg.BaseURL = next })
						} else if st.SaveError != "" {
							st.SaveError = ""
							a.Signals.Notify(kit.DomainSettings)
						}
					}
				},
			})
			box.Style(s.When(func() bool {
				t := strings.TrimSpace(urlSig.Get())
				return t != "" && !llm.IsValidHTTPURL(t)
			}, s.BorderColor(p.Danger)))
			in.Style(s.Font("monospace"))
		})

		winSize := ui.Current().Size()
		kit.BuildProviderFieldRow(m.ProviderApiFormat(), "", p, func() {
			ui.DynamicOn(func() bool {
				_, detailW, _ := kit.SettingsModelsLayoutWidths(winSize.Get().Width)
				return detailW < 440
			}, func(compactSeg bool) {
				ui.Row().Style(s.Align(s.Center)).Children(func() {
					anim.PlumeSegmented(p, "provider-api-"+providerID, apiSig, providerAPIFormatLabels, compactSeg, reduced, func(idx int) {
						nextAPI := providerAPIFormats[idx]
						setproviders.UpdateProvider(a.App, a.host.Providers, providerID, func(cfg *llm.ProviderConfig) { cfg.API = nextAPI })
					})
				})
			})
		})

		kit.BuildProviderFieldRow("API Key", "", p, func() {
			commitKey := func() {
				nextKey := strings.TrimSpace(keySig.Peek())
				if nextKey != "" {
					setproviders.UpdateProvider(a.App, a.host.Providers, providerID, func(cfg *llm.ProviderConfig) { cfg.APIKey = nextKey })
					st.DraftAPIKey = ""
					st.ShowAPIKey = false
					keySig.Set("")
					showKeySig.Set(false)
				}
			}
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.GapX(theme.Space8), s.GapY(theme.Space8), s.Align(s.Center)).Children(func() {
				ui.Row().Key("provider-key-field-group-"+providerID).Style(
					s.Grow(1), s.Basis(220), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(theme.Space8), s.Align(s.Center),
				).Children(func() {
					ui.Row().Key("provider-key-wrap-"+providerID).Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						buildPasswordTextField(p, passwordFieldSpec{
							boxKey:   "provider-key-box-" + providerID,
							inputKey: "provider-key-input-" + providerID,
							label:    "API Key",
							placeholder: func() string {
								_ = a.Signals.Watch(kit.DomainSettings)
								cur := setproviders.FindDisplayProvider(a.App, providerID)
								if cur != nil && (cur.HasKey || cur.APIKey != "") {
									return m.ProviderKeySavedPlaceholder()
								}
								return "sk-…"
							},
							value:     keySig,
							showPlain: showKeySig,
							ref:       &st.KeyH,
							onChange:  func(v string) { st.DraftAPIKey = v },
							onSubmit:  commitKey,
							onTextKey: func(k ui.TextKey) bool {
								if k.Mods == 0 && k.Key == ui.KeyEscape {
									st.DraftAPIKey = ""
									st.ShowAPIKey = false
									keySig.Set("")
									showKeySig.Set(false)
									k.SetText("")
									return true
								}
								return false
							},
						})
					})
					ui.Dynamic(func() {
						show := showKeySig.Get()
						empty := keySig.Get() == ""
						eyeLabel := m.ProviderShowKey()
						if show {
							eyeLabel = m.ProviderHideKey()
						}
						action.IconButton(p, action.IconSpec{
							Key:      "provider-key-eye-" + providerID,
							Icon:     icons.Eye,
							Label:    eyeLabel,
							Size:     theme.HeightForm,
							IconSize: 14,
							Tone:     action.IconToneActiveAccent,
							Active:   show,
							Disabled: empty,
							OnClick: func() {
								next := !showKeySig.Peek()
								st.ShowAPIKey = next
								showKeySig.Set(next)
							},
						})
					})
				})

				ui.Dynamic(func() {
					_ = a.Signals.Watch(kit.DomainSettings)
					draftKey := keySig.Get()
					cur := setproviders.FindDisplayProvider(a.App, providerID)
					hasSavedKey := cur != nil && (cur.HasKey || cur.APIKey != "")
					testing := st.TestingProviders[providerID]
					testRes, hasTestRes := st.ProviderTestResults[providerID]
					ui.Row().Key("provider-key-actions-"+providerID).Style(
						s.Wrap(true), s.Gap(theme.Space8), s.Align(s.Center), s.NoShrink(true), s.MaxWidth(s.Percent(100)),
					).Children(func() {
						if strings.TrimSpace(draftKey) != "" {
							action.Button(p, action.ButtonSpec{
								Key: "provider-key-save-" + providerID, Label: m.CommonSave(), Icon: icons.Check,
								Tone: action.TonePrimary, Size: action.SizeLG, OnClick: commitKey,
							})
						} else if hasSavedKey {
							action.IconButton(p, action.IconSpec{
								Key: "provider-key-clear-" + providerID, Icon: icons.Trash2,
								Label: m.ProviderClearKey(), Tooltip: m.ProviderClearKey(),
								Size: theme.HeightForm, IconSize: 14, Tone: action.IconToneDangerHover,
								OnClick: func() { setproviders.ClearProviderAPIKey(a.App, a.host.Providers, providerID) },
							})
						}
						setproviders.BuildProviderTestButton(a.App, a.host.Providers, providerID, testing, hasTestRes, testRes, p, m, func() {
							if strings.TrimSpace(keySig.Peek()) != "" {
								commitKey()
							}
						})
					})
				})
			})
		})

		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainSettings)
			testing := st.TestingProviders[providerID]
			testRes, hasTestRes := st.ProviderTestResults[providerID]
			setproviders.BuildProviderTestFeedback(a.App, providerID, testing, hasTestRes, testRes, p, m)
		})
	})
}

func (a *view) buildPluginEngineModelsSection(prov llm.ProviderConfig, p theme.Palette, m locales.Messages) {
	activeModel, hasActive := a.ActiveModel()
	ui.Column().Key("engine-models-sec-"+prov.ID).Style(s.Width(s.Fill), s.Gap(theme.Space10)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
			ui.Text(m.ProviderModelsTitle()).Style(s.FontSize(theme.FontBody), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
			if len(prov.Models) > 0 {
				ui.Text(fmt.Sprintf("%d", len(prov.Models))).Style(s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(p.InkFaint))
			}
		})
		ui.Column().Key("engine-models-card-"+prov.ID).Style(
			s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
		).Children(func() {
			if len(prov.Models) == 0 {
				ui.Box().Style(s.Width(s.Fill), s.Padding(24, theme.Space16), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(m.ProviderModelsEmpty()).Style(s.FontSize(theme.FontControl), s.TextColor(p.InkFaint))
				})
				return
			}
			for i, mod := range prov.Models {
				fullID := prov.ID + "/" + mod.ModelID
				isDefault := hasActive && activeModel.Id == fullID
				baseBg := s.Transparent
				if isDefault {
					baseBg = p.Accent.Alpha(0.06)
				}
				rowAttrs := []s.Attr{
					s.Width(s.Fill), s.Padding(theme.Space8, theme.Space12), s.Gap(theme.Space8), s.Align(s.Center),
					s.Background(baseBg), s.Hover(s.Background(p.CardHover)), theme.HoverAttr(p.Animating),
				}
				if i > 0 {
					rowAttrs = append(rowAttrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft))
				}
				ui.Row().Key("engrow-" + prov.ID + "-" + mod.ModelID).Style(rowAttrs...).Children(func() {
					btnAttrs := []s.Attr{
						s.Grow(1), s.MinWidth(0), s.Overflow(s.Clip), s.Padding(theme.Space2, 0),
						s.Gap(theme.Space10), s.Align(s.Center), s.Justify(s.Start),
					}
					if prov.Enabled {
						btnAttrs = append(btnAttrs, s.Cursor(s.CursorPointer))
					}
					btn := ui.ButtonBase().Key("engbtn-" + prov.ID + "-" + mod.ModelID).Style(btnAttrs...).
						Label(m.SettingsModelsSelectRowLabel(mod.ModelID)).Tooltip(mod.ModelID).Disabled(!prov.Enabled)
					btn.Children(func() {
						ui.Box().Style(
							s.Width(24), s.Height(24), s.Radius(p.RSM), s.Background(p.Shell),
							s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
						).Children(func() {
							kit.BuildModelBrandIcon(kit.BrandOfModel(mod.ModelID, mod.Name), 13, p)
						})
						ui.Text(mod.ModelID).Style(s.Font("monospace"), s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
						if mod.Name != "" && mod.Name != mod.ModelID {
							ui.Text(mod.Name).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
						}
						if isDefault {
							display.Badge(p, display.BadgeSpec{Text: m.ProviderModelsDefaultBadge(), Tone: display.BadgeInfo, FontSize: theme.FontMicro})
						}
					})
					targetID := fullID
					btn.OnClick(func() { setproviders.SetDefaultModelID(a.App, a.host.Providers, targetID) })
					if winText := kit.FormatWindow(mod.ContextWindow); winText != "" {
						ui.Row().Style(
							s.Width(48), s.Height(20), s.NoShrink(true), s.Radius(p.RXS), s.Background(p.Shell),
							s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Align(s.Center), s.Justify(s.Center),
						).Tooltip(m.SettingsModelsContextSuffix(winText)).Children(func() {
							ui.Text(winText).Style(s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontMicro), s.TextColor(p.InkMuted), s.SingleLine(true))
						})
					}
				})
			}
		})
	})
}
