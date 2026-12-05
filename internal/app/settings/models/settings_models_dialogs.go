// settings_models_dialogs.go 汇总模型设置页的浮层入口，并渲染添加供应商弹窗与删除/导出确认。
package models

import (
	"strings"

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

func (a *view) buildSettingsModelsOverlays(c *ui.Context, p theme.Palette) {
	if !a.Settings.SettingsOpen || a.Settings.SettingsSection != state.SecModels {
		return
	}
	m := locales.In(c.Locale())
	a.buildSettingsModelsPopovers(c, p, m)
	a.buildProviderAddDialog(c, p, m)
	a.buildModelEditorDialog(c, p, m)
	setcatalog.BuildFetchModelsDialog(a.App, a.host.catalogHost(), c, p, m)
	setcatalog.BuildProviderImportDialog(a.App, a.host.catalogHost(), c, p, m)
	setproviders.BuildLegacyPlumeImportDialog(a.App, a.host.Providers, c, p, m)
	a.buildSettingsModelsConfirmDialogs(c, p, m)
}

func (a *view) buildProviderAddDialog(c *ui.Context, p theme.Palette, m locales.Messages) {
	d := a.Settings.SettingsModels.AddModal
	if d == nil {
		return
	}
	closeModal := func() { a.Settings.SettingsModels.AddModal = nil }
	reduced := a.ReduceMotion(c)

	trimmedURL := strings.TrimSpace(d.BaseURL)
	badURL := trimmedURL != "" && !llm.IsValidHTTPURL(trimmedURL)
	ready := strings.TrimSpace(d.Name) != "" && trimmedURL != "" && !badURL

	submit := func() {
		if !ready {
			return
		}
		if err := setproviders.AddProvider(a.App, a.host.Providers, d.Name, d.BaseURL, d.Api, d.ApiKey, d.AutoFetch); err != nil {
			d.ErrText = err.Error()
			return
		}
		closeModal()
	}

	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		DialogKey: "provider-add-dialog",
		Label:     m.ProviderAddTitle(),
		Width:     520,
		EstHeight: 440,
		OnClose:   closeModal,
		Body: func() {
			ui.Column(c).FillWidth().Padding(theme.Space20).Gap(theme.Space16).Children(func() {
				ui.Text(c, m.ProviderAddTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)

				if d.ErrText != "" {
					feedback.Banner(c, p, feedback.BannerSpec{
						Key:    "provider-add-err",
						Tone:   feedback.BannerDanger,
						Icon:   icons.CircleAlert,
						Detail: d.ErrText,
					})
				}

				form.Field(c, p, form.FieldSpec{Key: "padd-name-f", Label: m.ProviderAddName(), Required: true}, func() {
					_, in := form.TextField(c, p, form.TextFieldSpec{
						BoxKey:      "padd-name-box",
						InputKey:    "padd-name-in",
						Value:       &d.Name,
						Label:       m.ProviderAddName(),
						Placeholder: m.ProviderAddNamePlaceholder(),
						Height:      theme.HeightForm,
						AutoFocus:   true,
						Handle:      &d.NameH,
					})
					if in.Submitted() {
						submit()
					}
				})

				form.Field(c, p, form.FieldSpec{Key: "padd-api-f", Label: m.ProviderApiFormat()}, func() {
					winW, _ := c.Size()
					compactSeg := winW > 0 && winW < 460
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						selected := 1
						for i, f := range providerAPIFormats {
							if f == d.Api {
								selected = i
								break
							}
						}
						if anim.PlumeSegmented(c, "padd-api-seg", &selected, providerAPIFormatLabels, compactSeg, reduced, p) {
							d.Api = providerAPIFormats[selected]
						}
					})
				})

				urlErr := ""
				if badURL {
					urlErr = m.ProviderAddUrlInvalid()
				}
				form.Field(c, p, form.FieldSpec{Key: "padd-url-f", Label: "Base URL", Required: true, Error: urlErr}, func() {
					_, in := form.TextField(c, p, form.TextFieldSpec{
						BoxKey:      "padd-url-box",
						InputKey:    "padd-url-in",
						Value:       &d.BaseURL,
						Label:       "Base URL",
						Placeholder: "https://api.example.com/v1",
						Height:      theme.HeightForm,
						Invalid:     badURL,
						Handle:      &d.UrlH,
					})
					in.Font("monospace")
					if in.Submitted() {
						submit()
					}
				})

				form.Field(c, p, form.FieldSpec{Key: "padd-key-f", Label: "API Key", Hint: m.ProviderAddKeyHint()}, func() {
					ui.Row(c).FillWidth().Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Grow(1).MinWidth(0).Children(func() {
							_, in := form.TextField(c, p, form.TextFieldSpec{
								BoxKey:      "padd-key-box",
								InputKey:    "padd-key-in",
								Value:       &d.ApiKey,
								Label:       "API Key",
								Placeholder: "sk-…",
								Height:      theme.HeightForm,
								Handle:      &d.KeyH,
							})
							in.Font("monospace")
							if !d.ShowKey {
								in.Password()
							}
							if in.Submitted() {
								submit()
							}
						})
						action.IconButton(c, p, action.IconSpec{
							Key:      "padd-key-eye",
							Icon:     icons.Eye,
							Label:    m.ProviderShowKey(),
							Size:     theme.HeightForm,
							IconSize: 14,
							Tone:     action.IconToneActiveAccent,
							Active:   d.ShowKey,
							OnClick:  func() { d.ShowKey = !d.ShowKey },
						})
					})
				})

				ui.Row(c).FillWidth().Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
						ui.Text(c, m.ProviderAddAutoFetch()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
						ui.Text(c, m.ProviderAddAutoFetchDetail()).FontSize(theme.FontLabel).TextColor(p.InkFaint)
					})
					kit.SettingsSwitch(c, "padd-autofetch", m.ProviderAddAutoFetch(), d.AutoFetch, a.ReduceMotion(c), p, func(on bool) { d.AutoFetch = on })
				})

				ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					ui.Spacer(c)
					overlay.DialogActionButton(c, p, "padd-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, closeModal)
					overlay.DialogActionButton(c, p, "padd-submit", m.ModelSettingsAddProvider(), overlay.DialogTonePrimary, !ready, submit)
				})
			})
		},
	})
}

func (a *view) buildSettingsModelsConfirmDialogs(c *ui.Context, p theme.Palette, m locales.Messages) {
	st := &a.Settings.SettingsModels
	if conf := st.DeleteProviderConf; conf != nil {
		overlay.ConfirmDialog(c, p, overlay.ConfirmDialogSpec{
			DialogKey:    "provider-delete-confirm",
			Icon:         icons.TriangleAlert,
			Title:        m.ProviderDeleteConfirm(conf.ProviderName),
			Detail:       m.ProviderDeleteDetail(conf.ModelCount),
			CancelKey:    "pdel-cancel",
			CancelLabel:  m.CommonCancel(),
			ConfirmKey:   "pdel-ok",
			ConfirmLabel: m.CommonDelete(),
			ConfirmTone:  overlay.DialogToneDanger,
			OnCancel:     func() { st.DeleteProviderConf = nil },
			OnConfirm: func() {
				id := conf.ProviderID
				st.DeleteProviderConf = nil
				setproviders.DeleteProvider(a.App, a.host.Providers, id)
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
		overlay.ConfirmDialog(c, p, overlay.ConfirmDialogSpec{
			DialogKey:    "models-delete-confirm",
			Icon:         icons.TriangleAlert,
			Title:        title,
			Detail:       detail,
			CancelKey:    "mdel-cancel",
			CancelLabel:  m.CommonCancel(),
			ConfirmKey:   "mdel-ok",
			ConfirmLabel: m.CommonDelete(),
			ConfirmTone:  overlay.DialogToneDanger,
			OnCancel:     func() { st.DeleteModelsConf = nil },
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
			},
		})
	}
	if st.ExportConfirm {
		overlay.ConfirmDialog(c, p, overlay.ConfirmDialogSpec{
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
			OnCancel:     func() { st.ExportConfirm = false },
			OnConfirm: func() {
				st.ExportConfirm = false
				setproviders.ExportProvidersFile(a.App)
			},
		})
	}
}
