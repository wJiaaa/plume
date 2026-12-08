// settings_models_dialogs.go 汇总模型设置页的浮层入口，并渲染添加供应商弹窗与删除/导出确认。
package models

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setcatalog "plume/internal/app/settings/catalog"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildSettingsModelsOverlays(p theme.Palette) {
	c := ui.Current()
	active := ui.NewMemo(func() bool {
		_ = a.Signals.Watch(kit.DomainSettings)
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Settings.SettingsOpen && a.Settings.SettingsSection == state.SecModels
	})
	ui.DynamicOn(active.Get, func(on bool) {
		if !on {
			return
		}
		m := locales.In(c.Locale())
		a.buildSettingsModelsPopovers(p, m)
		a.buildProviderAddDialog(p, m)
		a.buildModelEditorDialog(p, m)
		setcatalog.BuildFetchModelsDialog(a.App, a.host.catalogHost(), p, m)
		setcatalog.BuildProviderImportDialog(a.App, a.host.catalogHost(), p, m)
		setproviders.BuildLegacyPlumeImportDialog(a.App, a.host.Providers, p, m)
		a.buildSettingsModelsConfirmDialogs(p, m)
	})
}

func (a *view) buildProviderAddDialog(p theme.Palette, m locales.Messages) {
	ui.DynamicOn(func() *state.ProviderAddModalState {
		_ = a.Signals.Watch(kit.DomainSettings)
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Settings.SettingsModels.AddModal
	}, func(d *state.ProviderAddModalState) {
		if d == nil {
			return
		}
		a.buildProviderAddDialogBody(d, p, m)
	})
}

func (a *view) buildProviderAddDialogBody(d *state.ProviderAddModalState, p theme.Palette, m locales.Messages) {
	closeModal := func() {
		a.Settings.SettingsModels.AddModal = nil
		a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
	}
	reduced := a.ReduceMotion()
	nameSig := ui.NewSignal(d.Name)
	urlSig := ui.NewSignal(d.BaseURL)
	keySig := ui.NewSignal(d.ApiKey)
	showKeySig := ui.NewSignal(d.ShowKey)
	apiSig := ui.NewSignal(apiFormatIndex(d.Api, 1))
	autoFetchSig := ui.NewSignal(d.AutoFetch)
	errSig := ui.NewSignal(d.ErrText)

	ui.Watch(func() uint64 { return a.Signals.Watch(kit.DomainSettings) }, func(_, _ uint64) {
		if nameSig.Peek() != d.Name {
			nameSig.Set(d.Name)
		}
		if urlSig.Peek() != d.BaseURL {
			urlSig.Set(d.BaseURL)
		}
		if keySig.Peek() != d.ApiKey {
			keySig.Set(d.ApiKey)
		}
		if showKeySig.Peek() != d.ShowKey {
			showKeySig.Set(d.ShowKey)
		}
		if idx := apiFormatIndex(d.Api, 1); apiSig.Peek() != idx {
			apiSig.Set(idx)
		}
		if autoFetchSig.Peek() != d.AutoFetch {
			autoFetchSig.Set(d.AutoFetch)
		}
		if errSig.Peek() != d.ErrText {
			errSig.Set(d.ErrText)
		}
	})

	badURLMemo := ui.NewMemo(func() bool {
		t := strings.TrimSpace(urlSig.Get())
		return t != "" && !llm.IsValidHTTPURL(t)
	})
	readyMemo := ui.NewMemo(func() bool {
		return strings.TrimSpace(nameSig.Get()) != "" && strings.TrimSpace(urlSig.Get()) != "" && !badURLMemo.Get()
	})

	submit := func() {
		name := nameSig.Peek()
		baseURL := urlSig.Peek()
		trimmedURL := strings.TrimSpace(baseURL)
		if strings.TrimSpace(name) == "" || trimmedURL == "" || !llm.IsValidHTTPURL(trimmedURL) {
			return
		}
		if err := setproviders.AddProvider(a.App, a.host.Providers, name, baseURL, d.Api, keySig.Peek(), d.AutoFetch); err != nil {
			d.ErrText = err.Error()
			errSig.Set(d.ErrText)
			return
		}
		closeModal()
	}

	winSize := ui.Current().Size()
	overlay.ModalDialog(p, overlay.ModalDialogSpec{
		DialogKey: "provider-add-dialog",
		Label:     m.ProviderAddTitle(),
		Width:     520,
		EstHeight: 440,
		OnClose:   closeModal,
		Body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space20), s.Gap(theme.Space16)).Children(func() {
				ui.Text(m.ProviderAddTitle()).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))

				ui.DynamicOn(errSig.Get, func(errMsg string) {
					if errMsg == "" {
						return
					}
					feedback.Banner(p, feedback.BannerSpec{
						Key: "provider-add-err", Tone: feedback.BannerDanger, Icon: icons.CircleAlert, Detail: errMsg,
					})
				})

				form.Field(p, form.FieldSpec{Key: "padd-name-f", Label: m.ProviderAddName(), Required: true}, func() {
					form.TextField(p, form.TextFieldSpec{
						BoxKey:      "padd-name-box",
						InputKey:    "padd-name-in",
						Value:       nameSig,
						Label:       m.ProviderAddName(),
						Placeholder: m.ProviderAddNamePlaceholder(),
						Height:      theme.HeightForm,
						AutoFocus:   true,
						Ref:         &d.NameH,
						OnChange:    func(v string) { d.Name = v },
						OnSubmit:    submit,
					})
				})

				form.Field(p, form.FieldSpec{Key: "padd-api-f", Label: m.ProviderApiFormat()}, func() {
					ui.DynamicOn(func() bool {
						w := winSize.Get().Width
						return w > 0 && w < 460
					}, func(compactSeg bool) {
						ui.Row().Style(s.Align(s.Center)).Children(func() {
							anim.PlumeSegmented(p, "padd-api-seg", apiSig, providerAPIFormatLabels, compactSeg, reduced, func(idx int) {
								d.Api = providerAPIFormats[idx]
							})
						})
					})
				})

				form.Field(p, form.FieldSpec{
					Key:      "padd-url-f",
					Label:    "Base URL",
					Required: true,
					ErrorFunc: func() string {
						if badURLMemo.Get() {
							return m.ProviderAddUrlInvalid()
						}
						return ""
					},
				}, func() {
					box, in := form.TextField(p, form.TextFieldSpec{
						BoxKey:      "padd-url-box",
						InputKey:    "padd-url-in",
						Value:       urlSig,
						Label:       "Base URL",
						Placeholder: "https://api.example.com/v1",
						Height:      theme.HeightForm,
						Ref:         &d.UrlH,
						OnChange:    func(v string) { d.BaseURL = v },
						OnSubmit:    submit,
					})
					box.Style(s.When(badURLMemo.Get, s.BorderColor(p.Danger)))
					in.Style(s.Font("monospace"))
				})

				form.Field(p, form.FieldSpec{Key: "padd-key-f", Label: "API Key", Hint: m.ProviderAddKeyHint()}, func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
						ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
							buildPasswordTextField(p, passwordFieldSpec{
								boxKey:      "padd-key-box",
								inputKey:    "padd-key-in",
								label:       "API Key",
								placeholder: func() string { return "sk-…" },
								value:       keySig,
								showPlain:   showKeySig,
								ref:         &d.KeyH,
								onChange:    func(v string) { d.ApiKey = v },
								onSubmit:    submit,
							})
						})
						ui.DynamicOn(showKeySig.Get, func(show bool) {
							action.IconButton(p, action.IconSpec{
								Key: "padd-key-eye", Icon: icons.Eye, Label: m.ProviderShowKey(),
								Size: theme.HeightForm, IconSize: 14, Tone: action.IconToneActiveAccent, Active: show,
								OnClick: func() {
									next := !showKeySig.Peek()
									d.ShowKey = next
									showKeySig.Set(next)
								},
							})
						})
					})
				})

				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space12), s.Align(s.Center)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
						ui.Text(m.ProviderAddAutoFetch()).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
						ui.Text(m.ProviderAddAutoFetchDetail()).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint))
					})
					kit.SettingsSwitch("padd-autofetch", m.ProviderAddAutoFetch(), autoFetchSig, reduced, p, func(on bool) {
						d.AutoFetch = on
					})
				})

				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
					ui.Spacer()
					overlay.DialogActionButton(p, "padd-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, closeModal)
					ui.DynamicOn(readyMemo.Get, func(ready bool) {
						overlay.DialogActionButton(p, "padd-submit", m.ModelSettingsAddProvider(), overlay.DialogTonePrimary, !ready, submit)
					})
				})
			})
		},
	})
}

func (a *view) buildSettingsModelsConfirmDialogs(p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainSettings)
		_ = a.Signals.Watch(kit.DomainOverlays)
		if conf := st.DeleteProviderConf; conf != nil {
			overlay.ConfirmDialog(p, overlay.ConfirmDialogSpec{
				DialogKey:    "provider-delete-confirm",
				Icon:         icons.TriangleAlert,
				Title:        m.ProviderDeleteConfirm(conf.ProviderName),
				Detail:       m.ProviderDeleteDetail(conf.ModelCount),
				CancelKey:    "pdel-cancel",
				CancelLabel:  m.CommonCancel(),
				ConfirmKey:   "pdel-ok",
				ConfirmLabel: m.CommonDelete(),
				ConfirmTone:  overlay.DialogToneDanger,
				OnCancel: func() {
					st.DeleteProviderConf = nil
					a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
				},
				OnConfirm: func() {
					id := conf.ProviderID
					st.DeleteProviderConf = nil
					setproviders.DeleteProvider(a.App, a.host.Providers, id)
					a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
				},
			})
		}
		if conf := st.DeleteModelsConf; conf != nil {
			title := m.ProviderModelsDeleteManyConfirm(len(conf.ModelIDs))
			if len(conf.ModelIDs) == 1 {
				title = m.ProviderModelsDeleteConfirm(conf.ModelIDs[0])
			}
			// 删掉的若有当前默认模型，先说清楚之后要另选一个。
			detail := ""
			if active, ok := a.ActiveModel(); ok {
				for _, id := range conf.ModelIDs {
					if active.Id != conf.ProviderID+"/"+id {
						continue
					}
					detail = m.ProviderModelsDeleteManyDefaultDetail()
					if len(conf.ModelIDs) == 1 {
						detail = m.ProviderModelsDeleteDefaultDetail()
					}
				}
			}
			overlay.ConfirmDialog(p, overlay.ConfirmDialogSpec{
				DialogKey:    "models-delete-confirm",
				Icon:         icons.TriangleAlert,
				Title:        title,
				Detail:       detail,
				CancelKey:    "mdel-cancel",
				CancelLabel:  m.CommonCancel(),
				ConfirmKey:   "mdel-ok",
				ConfirmLabel: m.CommonDelete(),
				ConfirmTone:  overlay.DialogToneDanger,
				OnCancel: func() {
					st.DeleteModelsConf = nil
					a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
				},
				OnConfirm: func() {
					pid, ids := conf.ProviderID, conf.ModelIDs
					st.DeleteModelsConf = nil
					st.SelectingModels = false
					st.SelectedModels = nil
					if pid == setproviders.MagpieVirtualProviderID {
						a.deleteMagpieModels(ids)
					} else {
						setproviders.DeleteProviderModels(a.App, a.host.Providers, pid, ids)
					}
					a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
				},
			})
		}
		if st.ExportConfirm {
			overlay.ConfirmDialog(p, overlay.ConfirmDialogSpec{
				DialogKey:    "providers-export-confirm",
				Icon:         icons.TriangleAlert,
				IconColor:    p.Warning,
				Title:        m.ProviderTransferExportConfirm(),
				Detail:       m.ProviderTransferExportDetail(),
				CancelKey:    "pexp-cancel",
				CancelLabel:  m.CommonCancel(),
				ConfirmKey:   "pexp-ok",
				ConfirmLabel: m.ProviderTransferExportAction(),
				ConfirmTone:  overlay.DialogTonePrimary,
				OnCancel: func() {
					st.ExportConfirm = false
					a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
				},
				OnConfirm: func() {
					st.ExportConfirm = false
					a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
					setproviders.ExportProvidersFile(a.App)
				},
			})
		}
	})
}
