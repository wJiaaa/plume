// settings_models_dialogs.go 汇总模型设置页的浮层入口，并渲染添加供应商弹窗与删除/导出确认。
package main

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/ui/action"
	"plume/internal/ui/feedback"
	"plume/internal/ui/form"
	"plume/internal/ui/overlay"
	"plume/internal/ui/theme"
)

func (a *app) buildSettingsModelsOverlays(c *ui.Context, p palette) {
	if !a.settingsOpen || a.settingsSection != secModels {
		return
	}
	m := locales.In(c.Locale())
	a.buildSettingsModelsPopovers(c, p, m)
	a.buildProviderAddDialog(c, p, m)
	a.buildModelEditorDialog(c, p, m)
	a.buildFetchModelsDialog(c, p, m)
	a.buildProviderImportDialog(c, p, m)
	a.buildLegacyPlumeImportDialog(c, p, m)
	a.buildSettingsModelsConfirmDialogs(c, p, m)
}

func (a *app) buildProviderAddDialog(c *ui.Context, p palette, m locales.Messages) {
	d := a.settingsModels.addModal
	if d == nil {
		return
	}
	closeModal := func() { a.settingsModels.addModal = nil }
	reduced := a.reduceMotion(c)

	trimmedURL := strings.TrimSpace(d.baseURL)
	badURL := trimmedURL != "" && !llm.IsValidHTTPURL(trimmedURL)
	ready := strings.TrimSpace(d.name) != "" && trimmedURL != "" && !badURL

	submit := func() {
		if !ready {
			return
		}
		if err := a.addProvider(d.name, d.baseURL, d.api, d.apiKey, d.autoFetch); err != nil {
			d.errText = err.Error()
			return
		}
		closeModal()
	}

	overlay.ModalDialog(c, p.core, overlay.ModalDialogSpec{
		DialogKey: "provider-add-dialog",
		Label:     m.ProviderAddTitle(),
		Width:     520,
		EstHeight: 440,
		OnClose:   closeModal,
		Body: func() {
			ui.Column(c).FillWidth().Padding(theme.Space20).Gap(theme.Space16).Children(func() {
				ui.Text(c, m.ProviderAddTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.ink)

				if d.errText != "" {
					feedback.Banner(c, p.core, feedback.BannerSpec{
						Key:    "provider-add-err",
						Tone:   feedback.BannerDanger,
						Icon:   iconCircleAlert,
						Detail: d.errText,
					})
				}

				form.Field(c, p.core, form.FieldSpec{Key: "padd-name-f", Label: m.ProviderAddName(), Required: true}, func() {
					_, in := form.TextField(c, p.core, form.TextFieldSpec{
						BoxKey:      "padd-name-box",
						InputKey:    "padd-name-in",
						Value:       &d.name,
						Label:       m.ProviderAddName(),
						Placeholder: m.ProviderAddNamePlaceholder(),
						Height:      theme.HeightForm,
						AutoFocus:   true,
						Handle:      &d.nameH,
					})
					if in.Submitted() {
						submit()
					}
				})

				form.Field(c, p.core, form.FieldSpec{Key: "padd-api-f", Label: m.ProviderApiFormat(), Hint: m.ProviderApiFormatDetail()}, func() {
					ui.Row(c).AlignItems(ui.Center).Children(func() {
						selected := 1
						for i, f := range providerAPIFormats {
							if f == d.api {
								selected = i
								break
							}
						}
						if plumeSegmented(c, "padd-api-seg", &selected, providerAPIFormatLabels, false, reduced, p) {
							d.api = providerAPIFormats[selected]
						}
					})
				})

				urlErr := ""
				if badURL {
					urlErr = m.ProviderAddUrlInvalid()
				}
				form.Field(c, p.core, form.FieldSpec{Key: "padd-url-f", Label: "Base URL", Required: true, Error: urlErr}, func() {
					_, in := form.TextField(c, p.core, form.TextFieldSpec{
						BoxKey:      "padd-url-box",
						InputKey:    "padd-url-in",
						Value:       &d.baseURL,
						Label:       "Base URL",
						Placeholder: "https://api.example.com/v1",
						Height:      theme.HeightForm,
						Invalid:     badURL,
						Handle:      &d.urlH,
					})
					in.Font("monospace")
					if in.Submitted() {
						submit()
					}
				})

				form.Field(c, p.core, form.FieldSpec{Key: "padd-key-f", Label: "API Key", Hint: m.ProviderAddKeyHint()}, func() {
					ui.Row(c).FillWidth().Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Grow(1).MinWidth(0).Children(func() {
							_, in := form.TextField(c, p.core, form.TextFieldSpec{
								BoxKey:      "padd-key-box",
								InputKey:    "padd-key-in",
								Value:       &d.apiKey,
								Label:       "API Key",
								Placeholder: "sk-…",
								Height:      theme.HeightForm,
								Handle:      &d.keyH,
							})
							in.Font("monospace")
							if !d.showKey {
								in.Password()
							}
							if in.Submitted() {
								submit()
							}
						})
						action.IconButton(c, p.core, action.IconSpec{
							Key:      "padd-key-eye",
							Icon:     iconEye,
							Label:    m.ProviderShowKey(),
							Size:     theme.HeightForm,
							IconSize: 14,
							Tone:     action.IconToneActiveAccent,
							Active:   d.showKey,
							OnClick:  func() { d.showKey = !d.showKey },
						})
					})
				})

				ui.Row(c).FillWidth().Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
						ui.Text(c, m.ProviderAddAutoFetch()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.ink)
						ui.Text(c, m.ProviderAddAutoFetchDetail()).FontSize(theme.FontLabel).TextColor(p.inkFaint)
					})
					a.settingsSwitch(c, "padd-autofetch", m.ProviderAddAutoFetch(), d.autoFetch, p, func(on bool) { d.autoFetch = on })
				})

				ui.Row(c).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					ui.Spacer(c)
					overlay.DialogActionButton(c, p.core, "padd-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, closeModal)
					overlay.DialogActionButton(c, p.core, "padd-submit", m.ModelSettingsAddProvider(), overlay.DialogTonePrimary, !ready, submit)
				})
			})
		},
	})
}

func (a *app) buildSettingsModelsConfirmDialogs(c *ui.Context, p palette, m locales.Messages) {
	st := &a.settingsModels
	if conf := st.deleteProviderConf; conf != nil {
		overlay.ConfirmDialog(c, p.core, overlay.ConfirmDialogSpec{
			DialogKey:    "provider-delete-confirm",
			Icon:         iconTriangleAlert,
			Title:        m.ProviderDeleteConfirm(conf.providerName),
			Detail:       m.ProviderDeleteDetail(conf.modelCount),
			CancelKey:    "pdel-cancel",
			CancelLabel:  m.CommonCancel(),
			ConfirmKey:   "pdel-ok",
			ConfirmLabel: m.CommonDelete(),
			ConfirmTone:  overlay.DialogToneDanger,
			OnCancel:     func() { st.deleteProviderConf = nil },
			OnConfirm: func() {
				id := conf.providerID
				st.deleteProviderConf = nil
				a.deleteProvider(id)
			},
		})
	}
	if conf := st.deleteModelsConf; conf != nil {
		title := m.ProviderModelsDeleteManyConfirm(len(conf.modelIDs))
		if len(conf.modelIDs) == 1 {
			title = m.ProviderModelsDeleteConfirm(conf.modelIDs[0])
		}
		// 删掉的若有当前默认模型，先说清楚之后要另选一个。
		detail := ""
		if active, ok := a.activeModel(); ok {
			for _, id := range conf.modelIDs {
				if active.id != conf.providerID+"/"+id {
					continue
				}
				detail = m.ProviderModelsDeleteManyDefaultDetail()
				if len(conf.modelIDs) == 1 {
					detail = m.ProviderModelsDeleteDefaultDetail()
				}
			}
		}
		overlay.ConfirmDialog(c, p.core, overlay.ConfirmDialogSpec{
			DialogKey:    "models-delete-confirm",
			Icon:         iconTriangleAlert,
			Title:        title,
			Detail:       detail,
			CancelKey:    "mdel-cancel",
			CancelLabel:  m.CommonCancel(),
			ConfirmKey:   "mdel-ok",
			ConfirmLabel: m.CommonDelete(),
			ConfirmTone:  overlay.DialogToneDanger,
			OnCancel:     func() { st.deleteModelsConf = nil },
			OnConfirm: func() {
				pid, ids := conf.providerID, conf.modelIDs
				st.deleteModelsConf = nil
				st.selectingModels = false
				st.selectedModels = nil
				a.deleteProviderModels(pid, ids)
			},
		})
	}
	if st.exportConfirm {
		overlay.ConfirmDialog(c, p.core, overlay.ConfirmDialogSpec{
			DialogKey:    "providers-export-confirm",
			Icon:         iconTriangleAlert,
			IconColor:    p.warning,
			Title:        m.ProviderTransferExportConfirm(),
			Detail:       m.ProviderTransferExportDetail(),
			CancelKey:    "pexp-cancel",
			CancelLabel:  m.CommonCancel(),
			ConfirmKey:   "pexp-ok",
			ConfirmLabel: m.ProviderTransferExportAction(),
			ConfirmTone:  overlay.DialogTonePrimary,
			OnCancel:     func() { st.exportConfirm = false },
			OnConfirm: func() {
				st.exportConfirm = false
				a.exportProvidersFile()
			},
		})
	}
}
