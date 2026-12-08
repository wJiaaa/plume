// settings_models_magpie.go 渲染 Magpie 网关双向编辑器：支持重命名、启停、修改 API 格式/BaseURL/APIKey、
// 测速、断开连接，以及可增删改/拉取刷新的模型列表（均原子写回 credentials.json）。
package models

import (
	"strings"

	s "github.com/egoist/mygo/style"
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

func (a *view) buildMagpieManagedEditor(p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	reduced := a.ReduceMotion()
	scrollSt := kit.EnsureScroll(&st.EditorScroll)
	winSize := ui.Current().Size()

	anim.NativeScroll(p, "provider-editor-magpie", scrollSt, anim.NativeScrollOptions{
		Reduced:     reduced,
		TopInset:    6,
		BottomInset: 6,
	}, func() {
		ui.Column().Style(
			s.Width(s.Fill), s.Gap(theme.Space16),
			s.Dynamic(func() s.Attr {
				_, detailW, _ := kit.SettingsModelsLayoutWidths(winSize.Get().Width)
				padX := theme.Space24
				if detailW < 560 {
					padX = theme.Space16
				}
				return s.Padding(theme.Space20, padX)
			}),
		).Children(func() {
			ui.Dynamic(func() {
				_ = a.Signals.Watch(kit.DomainSettings)
				prov := setproviders.FindDisplayProvider(a.App, setproviders.MagpieVirtualProviderID)
				if prov == nil {
					return
				}
				a.buildMagpieHeading(*prov, p, m)
				if st.SaveError != "" {
					feedback.Banner(p, feedback.BannerSpec{
						Key: "magpie-save-error", Tone: feedback.BannerDanger, Icon: icons.CircleAlert, Detail: st.SaveError,
					})
				}
				feedback.Banner(p, feedback.BannerSpec{
					Key:    "magpie-managed-banner",
					Tone:   feedback.BannerInfo,
					Icon:   icons.Info,
					Detail: "已接入 Magpie 网关：编辑名称、连接、密钥与模型列表将直接写回 magpie/credentials.json，不写入 settings.json 且不参与导入导出。",
				})
				if a.GatewayError != "" {
					feedback.Banner(p, feedback.BannerSpec{
						Key: "magpie-managed-error", Tone: feedback.BannerDanger, Icon: icons.TriangleAlert,
						Title: m.SettingsModelsConfigError(), Detail: a.GatewayError,
					})
				}
			})

			if a.Gateway.Connected {
				a.buildMagpieConnectionCard(reduced, p, m)
			}

			ui.Dynamic(func() {
				_ = a.Signals.Watch(kit.DomainSettings)
				prov := setproviders.FindDisplayProvider(a.App, setproviders.MagpieVirtualProviderID)
				if prov == nil {
					return
				}
				a.buildMagpieModelsSection(*prov, p, m)
			})
		})
	})
}

func (a *view) buildMagpieHeading(prov llm.ProviderConfig, p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	ui.Row().Key("magpie-heading").Style(
		s.Width(s.Fill), s.Wrap(true), s.GapX(theme.Space12), s.GapY(theme.Space8), s.Align(s.Center),
	).Children(func() {
		buildProviderAvatar(prov.Name, 36, !prov.Enabled, p)
		ui.Column().Style(s.Grow(1), s.Basis(160), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(theme.Space2)).Children(func() {
			if st.Renaming && a.Gateway.Connected {
				nameSig := ui.NewSignal(st.DraftName)
				commit := func() {
					st.Renaming = false
					next := strings.TrimSpace(nameSig.Peek())
					st.DraftName = next
					if next != "" && next != prov.Name {
						a.updateMagpieGateway(func(gw *magpie.Gateway) { gw.Name = next })
					} else {
						st.DraftName = prov.Name
						a.Signals.Notify(kit.DomainSettings)
					}
				}
				ti := ui.TextInputBase(nameSig).
					OnChange(func() { st.DraftName = nameSig.Peek() }).
					OnSubmit(commit).
					OnTextKey(func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEscape {
							st.Renaming = false
							st.DraftName = prov.Name
							a.Signals.Notify(kit.DomainSettings)
							return true
						}
						return false
					})
				ti.Key("magpie-rename-input").
					Style(
						s.Width(s.Fill), s.MinWidth(0), s.Padding(theme.Space2, 0),
						s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink),
					).
					Label(m.ProviderRename()).Ref(&st.RenameH).AutoFocus()
			} else if a.Gateway.Connected {
				ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center)).Children(func() {
					nameBtn := ui.ButtonBase().Key("magpie-name-btn").Style(
						s.Radius(p.RSM), s.Padding(2, 6, 2, 0),
						s.Shrink(1), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Overflow(s.Clip),
						s.Justify(s.Start), s.Cursor(s.CursorPointer),
						s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)), theme.HoverAttr(p.Animating),
					).Label(m.ProviderRename()).Tooltip(m.ProviderRename())
					nameBtn.Children(func() {
						ui.Text(prov.Name).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
					})
					nameBtn.OnClick(func() {
						st.DraftName = prov.Name
						st.Renaming = true
						a.Signals.Notify(kit.DomainSettings)
					})
				})
			} else {
				ui.Text(prov.Name).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
			}
			ui.Text(m.ProviderSummary(llm.APIFormatLabel(prov.API), len(prov.Models))).Style(
				s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted), s.SingleLine(true),
			)
		})

		if a.Gateway.Connected {
			enabledSig := ui.NewSignal(a.Gateway.IsEnabled())
			kit.SettingsSwitch("magpie-enable", m.ProviderEnable(), enabledSig, a.ReduceMotion(), p, func(on bool) {
				setproviders.ToggleMagpieEnabled(a.App, a.host.Providers, on)
			})
			action.IconButton(p, action.IconSpec{
				Key: "magpie-rename-icon", Icon: icons.Pencil, Label: m.ProviderRename(),
				Size: theme.HeightMD, IconSize: 14, Tone: action.IconToneGhost,
				OnClick: func() {
					st.DraftName = prov.Name
					st.Renaming = true
					a.Signals.Notify(kit.DomainSettings)
				},
			})
		}
		badgeText, tone := m.SettingsModelsDisconnected(), display.BadgeNeutral
		if a.GatewayError != "" {
			badgeText, tone = m.SettingsModelsConfigError(), display.BadgeDanger
		} else if a.Gateway.Connected {
			badgeText, tone = m.SettingsModelsConnected(len(a.Gateway.Models)), display.BadgeSuccess
		}
		display.Badge(p, display.BadgeSpec{Text: badgeText, Tone: tone, Dot: true, Outlined: true, FontSize: theme.FontCaption})
	})
}

func (a *view) buildMagpieConnectionCard(reduced bool, p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	provID := setproviders.MagpieVirtualProviderID
	initialAPI := llm.APIAnthropicMessages
	if cur := setproviders.FindDisplayProvider(a.App, provID); cur != nil {
		initialAPI = cur.API
	}
	urlSig := ui.NewSignal(st.DraftBaseURL)
	apiSig := ui.NewSignal(apiFormatIndex(initialAPI, 2))
	keySig := ui.NewSignal(st.DraftAPIKey)
	showKeySig := ui.NewSignal(st.ShowAPIKey)

	ui.Watch(func() uint64 { return a.Signals.Watch(kit.DomainSettings) }, func(_, _ uint64) {
		if cur := setproviders.FindDisplayProvider(a.App, provID); cur != nil {
			if idx := apiFormatIndex(cur.API, 2); apiSig.Peek() != idx {
				apiSig.Set(idx)
			}
		}
		if st.DraftForID == provID && (!st.UrlH.Valid() || !ui.Untrack(st.UrlH.Focused)) {
			if urlSig.Peek() != st.DraftBaseURL {
				urlSig.Set(st.DraftBaseURL)
			}
		}
	})

	kit.SettingsSectionBlock(m.ProviderConnectionSection(), p, func() {
		kit.BuildProviderFieldRow("Base URL", "", p, func() {
			box, in := form.TextField(p, form.TextFieldSpec{
				BoxKey:      "magpie-url-box",
				InputKey:    "magpie-url-input",
				Value:       urlSig,
				Label:       "Base URL",
				Placeholder: "http://127.0.0.1:4321",
				Height:      theme.HeightForm,
				FontSize:    theme.FontControl,
				Ref:         &st.UrlH,
				OnChange: func(v string) {
					st.DraftBaseURL = v
					next := strings.TrimSpace(v)
					if next != "" && llm.IsValidHTTPURL(next) {
						if next != a.Gateway.BaseURL {
							a.updateMagpieGateway(func(gw *magpie.Gateway) { gw.BaseURL = next })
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
					anim.PlumeSegmented(p, "magpie-api-format", apiSig, providerAPIFormatLabels, compactSeg, reduced, func(idx int) {
						nextAPI := string(providerAPIFormats[idx])
						a.updateMagpieGateway(func(gw *magpie.Gateway) { gw.API = nextAPI })
					})
				})
			})
		})

		kit.BuildProviderFieldRow("API Key", "", p, func() {
			commitKey := func() {
				nextKey := strings.TrimSpace(keySig.Peek())
				if nextKey != "" {
					a.updateMagpieGateway(func(gw *magpie.Gateway) { gw.APIKey = nextKey })
					st.DraftAPIKey = ""
					st.ShowAPIKey = false
					keySig.Set("")
					showKeySig.Set(false)
				}
			}
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.GapX(theme.Space8), s.GapY(theme.Space8), s.Align(s.Center)).Children(func() {
				ui.Row().Key("magpie-key-field-group").Style(
					s.Grow(1), s.Basis(220), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Gap(theme.Space8), s.Align(s.Center),
				).Children(func() {
					ui.Row().Key("magpie-key-wrap").Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						buildPasswordTextField(p, passwordFieldSpec{
							boxKey:   "magpie-key-box",
							inputKey: "magpie-key-input",
							label:    "API Key",
							placeholder: func() string {
								_ = a.Signals.Watch(kit.DomainSettings)
								if strings.TrimSpace(a.Gateway.APIKey) == "" {
									return "sk-…"
								}
								return m.ProviderKeySavedPlaceholder()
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
							Key: "magpie-key-eye", Icon: icons.Eye, Label: eyeLabel,
							Size: theme.HeightForm, IconSize: 14, Tone: action.IconToneActiveAccent,
							Active: show, Disabled: empty,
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
					testing := st.TestingProviders[provID]
					testRes, hasTestRes := st.ProviderTestResults[provID]
					ui.Row().Key("magpie-key-actions").Style(
						s.Wrap(true), s.Gap(theme.Space8), s.Align(s.Center), s.NoShrink(true), s.MaxWidth(s.Percent(100)),
					).Children(func() {
						if strings.TrimSpace(draftKey) != "" {
							action.Button(p, action.ButtonSpec{
								Key: "magpie-key-save", Label: m.CommonSave(), Icon: icons.Check,
								Tone: action.TonePrimary, Size: action.SizeLG, OnClick: commitKey,
							})
						}
						setproviders.BuildProviderTestButton(a.App, a.host.Providers, provID, testing, hasTestRes, testRes, p, m, func() {
							if strings.TrimSpace(keySig.Peek()) != "" {
								commitKey()
							}
						})
						action.Button(p, action.ButtonSpec{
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
		})

		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainSettings)
			testing := st.TestingProviders[provID]
			testRes, hasTestRes := st.ProviderTestResults[provID]
			setproviders.BuildProviderTestFeedback(a.App, provID, testing, hasTestRes, testRes, p, m)
		})
	})
}

func (a *view) applyMagpieGatewayUpdate(next magpie.Gateway) {
	next.Connected = true
	a.Gateway = next
	a.GatewayError = ""
	a.Settings.SettingsModels.SaveError = ""
	setproviders.RebuildModels(a.App, a.providersHost())
	a.Signals.Notify(kit.DomainSettings)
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
			a.Signals.Notify(kit.DomainSettings)
			return
		}
	}
	if next.BaseURL != prev.BaseURL || next.API != prev.API || next.APIKey != prev.APIKey {
		setproviders.ClearProviderTestResult(a.App, setproviders.MagpieVirtualProviderID)
	}
	a.applyMagpieGatewayUpdate(next)
}
