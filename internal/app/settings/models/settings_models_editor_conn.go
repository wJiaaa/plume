// settings_models_editor_conn.go 渲染 LLM API 供应商连接配置卡片（Base URL、API 格式、API Key 与测速）。
package models

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildProviderConnectionCard(providerID string, reduced bool, p theme.Palette, m locales.Messages) {
	prov := setproviders.FindDisplayProvider(a.App, providerID)
	if prov == nil {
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
