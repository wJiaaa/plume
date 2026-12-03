// panel_skin_studio_dialogs.go 渲染换肤工坊的「保存当前外观」「导入新作品」和「删除确认」模态弹窗。
package main

import (
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/skinstudio"
	"plume/internal/ui/theme"
)

func (a *app) buildSkinStudioDialogs(c *ui.Context, p palette) {
	if a.skinStudio.saveDialogOpen {
		a.buildSkinStudioSaveDialog(c, p)
	}
	if a.skinStudio.importDialogOpen {
		a.buildSkinStudioImportDialog(c, p)
	}
	if a.skinStudio.removeConfirm != nil {
		a.buildSkinStudioRemoveDialog(c, p)
	}
}

func (a *app) buildSkinStudioSaveDialog(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	trimmed := strings.TrimSpace(a.skinStudio.saveName)
	valid := trimmed != "" && utf8.RuneCountInString(trimmed) <= 80 && a.skinStudio.loadErr == nil
	closeDialog := func() {
		a.skinStudio.saveDialogOpen = false
		a.skinStudio.actionErr = nil
	}
	submit := func() {
		if valid {
			a.saveCurrentSkinStudio(trimmed)
		}
	}

	a.buildModalDialog(c, p, modalDialogSpec{
		backdropKey: "skin-save-backdrop",
		dialogKey:   "skin-save-dialog",
		label:       m.SkinStudioSaveTitle(),
		width:       420,
		minWidth:    320,
		estHeight:   250,
		onClose:     closeDialog,
		body: func() {
			ui.Column(c).FillWidth().Padding(20).Gap(12).Children(func() {
				ui.Text(c, m.SkinStudioSaveTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.ink)
				ui.Text(c, m.SkinStudioSaveDetail()).FontSize(theme.FontControl).TextColor(p.inkMuted)

				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, m.SkinStudioNameLabel()).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.ink)
					inp := ui.TextInputBase(c.Key("skin-save-name-input"), &a.skinStudio.saveName).
						FillWidth().Height(theme.HeightForm).Padding(0, 10).Radius(p.rBtn).
						Background(p.input).Border(1, p.line).
						FontSize(theme.FontControl).TextColor(p.ink).CaretColor(p.ink).
						Placeholder(m.SkinStudioNamePlaceholder()).PlaceholderColor(p.inkFaint).
						Label(m.SkinStudioNameLabel()).Bind(&a.skinStudio.saveInputHandle)
					if inp.Focused() {
						inp.Border(1, p.accent)
					}
					if a.skinStudio.saveFocusPending {
						a.skinStudio.saveInputHandle.Focus(c)
						a.skinStudio.saveFocusPending = false
					}
					inp.OnSubmit(submit)
					ui.Text(c, m.SkinStudioNameHint()).FontSize(theme.FontCaption).TextColor(p.inkFaint)
				})

				if a.skinStudio.actionErr != nil {
					ui.Text(c, skinStudioErrorText(m, a.skinStudio.actionErr)).FontSize(theme.FontCaption).TextColor(p.danger)
				}

				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Padding(4, 0, 0, 0).Children(func() {
					a.dialogActionButton(c, "skin-save-cancel", m.CommonCancel(), dialogToneSecondary, false, p, closeDialog)
					a.dialogActionButton(c, "skin-save-submit", m.SkinStudioSaveButton(), dialogTonePrimary, !valid, p, submit)
				})
			})
		},
	})
}

func (a *app) buildSkinStudioImportDialog(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	src := strings.TrimSpace(a.skinStudio.importSource)
	var (
		parsedSkin *skinstudio.Skin
		parseErr   string
	)
	if src != "" {
		sk, err := parseSkinStudioJSON(src)
		if err != nil {
			parseErr = skinStudioErrorText(m, err)
		} else {
			parsedSkin = &sk
		}
	}
	canImport := parsedSkin != nil && a.skinStudio.loadErr == nil
	closeDialog := func() {
		a.skinStudio.importDialogOpen = false
		a.skinStudio.importSource = ""
		a.skinStudio.actionErr = nil
	}
	submit := func() {
		if canImport {
			a.importSkinStudioJSON(src)
		}
	}

	a.buildModalDialog(c, p, modalDialogSpec{
		backdropKey: "skin-import-backdrop",
		dialogKey:   "skin-import-dialog",
		label:       m.SkinStudioImportTitle(),
		width:       520,
		minWidth:    340,
		estHeight:   460,
		onClose:     closeDialog,
		body: func() {
			ui.Column(c).FillWidth().Padding(20).Gap(12).Children(func() {
				ui.Text(c, m.SkinStudioImportTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.ink)
				ui.Text(c, m.SkinStudioImportDetail()).FontSize(theme.FontControl).LineHeight(1.45).TextColor(p.inkMuted)

				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, m.SkinStudioJsonLabel()).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.ink)
					area := ui.TextAreaBase(c.Key("skin-import-json-input"), &a.skinStudio.importSource).
						FillWidth().Padding(10, 12).Radius(p.rBtn).Lines(5, 8).
						Background(p.input).Border(1, p.line).
						FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.ink).CaretColor(p.ink).
						Placeholder(m.SkinStudioJsonPlaceholder()).PlaceholderColor(p.inkFaint).
						Label(m.SkinStudioJsonLabel()).Bind(&a.skinStudio.importInputHandle)
					if area.Focused() {
						area.Border(1, p.accent)
					}
					if a.skinStudio.importFocusPend {
						a.skinStudio.importInputHandle.Focus(c)
						a.skinStudio.importFocusPend = false
					}
					ui.Text(c, m.SkinStudioJsonHint()).FontSize(theme.FontCaption).TextColor(p.inkFaint)
				})

				if parseErr != "" {
					ui.Text(c, parseErr).FontSize(theme.FontCaption).TextColor(p.danger)
				}
				if parsedSkin != nil {
					modeLabel := m.SettingsThemeLight()
					if parsedSkin.Base == "dark" {
						modeLabel = m.SettingsThemeDark()
					}
					ui.Column(c.Key("skin-import-preview")).Width(200).
						Radius(p.rCard).Border(1, p.line).Background(p.card).Clip().Children(func() {
						buildSkinThumb(c, "skin-import-thumb", *parsedSkin, skinStudioThumbHeight)
						ui.Row(c).FillWidth().MinHeight(skinStudioNameHeight).Padding(6, 10).AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, parsedSkin.Name).FontSize(theme.FontControl).
								TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
							ui.Text(c, modeLabel).FontSize(theme.FontCaption).TextColor(p.inkFaint).SingleLine().Shrink(0)
						})
					})
				}
				if a.skinStudio.actionErr != nil {
					ui.Text(c, skinStudioErrorText(m, a.skinStudio.actionErr)).FontSize(theme.FontCaption).TextColor(p.danger)
				}

				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Padding(4, 0, 0, 0).Children(func() {
					a.dialogActionButton(c, "skin-import-cancel", m.CommonCancel(), dialogToneSecondary, false, p, closeDialog)
					a.dialogActionButton(c, "skin-import-submit", m.SkinStudioImportApply(), dialogTonePrimary, !canImport, p, submit)
				})
			})
		},
	})
}

func (a *app) buildSkinStudioRemoveDialog(c *ui.Context, p palette) {
	target := a.skinStudio.removeConfirm
	if target == nil {
		return
	}
	m := locales.In(c.Locale())
	name := skinStudioDisplayName(m, *target)
	detail := m.SkinStudioRemoveDetail()
	if cur, ok := a.activeStudioSkin(); ok && cur.ID == target.ID {
		detail = m.SkinStudioRemoveActiveDetail()
	}
	id := target.ID
	a.buildConfirmDialog(c, p, confirmDialogSpec{
		backdropKey:  "skin-remove-backdrop",
		dialogKey:    "skin-remove-dialog",
		label:        m.SkinStudioRemoveTitle(name),
		width:        380,
		minWidth:     300,
		estHeight:    190,
		title:        m.SkinStudioRemoveTitle(name),
		detail:       detail,
		cancelKey:    "skin-remove-cancel",
		confirmKey:   "skin-remove-confirm",
		confirmLabel: m.SkinStudioRemove(),
		confirmTone:  dialogToneDanger,
		onCancel:     func() { a.skinStudio.removeConfirm = nil },
		onConfirm:    func() { a.removeSkinStudioID(id) },
	})
}
