// panel_skin_studio_dialogs.go 渲染换肤工坊的「保存当前外观」「导入新作品」和「删除确认」模态弹窗。
package skinstudio

import (
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/skinstudio"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func (a *view) hasSkinStudioChildDialog() bool {
	return a.SkinStudio.SaveDialogOpen || a.SkinStudio.ImportDialogOpen || a.SkinStudio.RemoveConfirm != nil
}

func (a *view) hasSkinStudioDialog() bool {
	return a.SkinStudio.DialogOpen || a.hasSkinStudioChildDialog()
}

func (a *view) buildSkinStudioDialogs(c *ui.Context, p theme.Palette) {
	if a.SkinStudio.SaveDialogOpen {
		a.buildSkinStudioSaveDialog(c, p)
	}
	if a.SkinStudio.ImportDialogOpen {
		a.buildSkinStudioImportDialog(c, p)
	}
	if a.SkinStudio.RemoveConfirm != nil {
		a.buildSkinStudioRemoveDialog(c, p)
	}
}

func (a *view) buildSkinStudioSaveDialog(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	trimmed := strings.TrimSpace(a.SkinStudio.SaveName)
	valid := trimmed != "" && utf8.RuneCountInString(trimmed) <= 80 && a.SkinStudio.LoadErr == nil
	closeDialog := func() {
		a.SkinStudio.SaveDialogOpen = false
		a.SkinStudio.ActionErr = nil
	}
	submit := func() {
		if valid {
			a.saveCurrentSkinStudio(trimmed)
		}
	}

	kit.ModalDialog(c, p, kit.ModalDialogSpec{
		BackdropKey: "skin-save-backdrop",
		DialogKey:   "skin-save-dialog",
		Label:       m.SkinStudioSaveTitle(),
		Width:       420,
		MinWidth:    320,
		EstHeight:   250,
		OnClose:     closeDialog,
		Body: func() {
			ui.Column(c).FillWidth().Padding(20).Gap(12).Children(func() {
				ui.Text(c, m.SkinStudioSaveTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				ui.Text(c, m.SkinStudioSaveDetail()).FontSize(theme.FontControl).TextColor(p.InkMuted)

				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, m.SkinStudioNameLabel()).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.Ink)
					inp := ui.TextInputBase(c.Key("skin-save-name-input"), &a.SkinStudio.SaveName).
						FillWidth().Height(theme.HeightForm).Padding(0, 10).Radius(p.RBtn).
						Background(p.Input).Border(1, p.Line).
						FontSize(theme.FontControl).TextColor(p.Ink).CaretColor(p.Ink).
						Placeholder(m.SkinStudioNamePlaceholder()).PlaceholderColor(p.InkFaint).
						Label(m.SkinStudioNameLabel()).Bind(&a.SkinStudio.SaveInputHandle)
					if inp.Focused() {
						inp.Border(1, p.Accent)
					}
					if a.SkinStudio.SaveFocusPending {
						a.SkinStudio.SaveInputHandle.Focus(c)
						a.SkinStudio.SaveFocusPending = false
					}
					inp.OnSubmit(submit)
					ui.Text(c, m.SkinStudioNameHint()).FontSize(theme.FontCaption).TextColor(p.InkFaint)
				})

				if a.SkinStudio.ActionErr != nil {
					ui.Text(c, skinStudioErrorText(m, a.SkinStudio.ActionErr)).FontSize(theme.FontCaption).TextColor(p.Danger)
				}

				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Padding(4, 0, 0, 0).Children(func() {
					kit.DialogActionButton(c, "skin-save-cancel", m.CommonCancel(), kit.DialogToneSecondary, false, p, closeDialog)
					kit.DialogActionButton(c, "skin-save-submit", m.SkinStudioSaveButton(), kit.DialogTonePrimary, !valid, p, submit)
				})
			})
		},
	})
}

func (a *view) buildSkinStudioImportDialog(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	src := strings.TrimSpace(a.SkinStudio.ImportSource)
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
	canImport := parsedSkin != nil && a.SkinStudio.LoadErr == nil
	closeDialog := func() {
		a.SkinStudio.ImportDialogOpen = false
		a.SkinStudio.ImportSource = ""
		a.SkinStudio.ActionErr = nil
	}
	submit := func() {
		if canImport {
			a.importSkinStudioJSON(src)
		}
	}

	kit.ModalDialog(c, p, kit.ModalDialogSpec{
		BackdropKey: "skin-import-backdrop",
		DialogKey:   "skin-import-dialog",
		Label:       m.SkinStudioImportTitle(),
		Width:       520,
		MinWidth:    340,
		EstHeight:   460,
		OnClose:     closeDialog,
		Body: func() {
			ui.Column(c).FillWidth().Padding(20).Gap(12).Children(func() {
				ui.Text(c, m.SkinStudioImportTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				ui.Text(c, m.SkinStudioImportDetail()).FontSize(theme.FontControl).LineHeight(1.45).TextColor(p.InkMuted)

				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, m.SkinStudioJsonLabel()).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.Ink)
					area := ui.TextAreaBase(c.Key("skin-import-json-input"), &a.SkinStudio.ImportSource).
						FillWidth().Padding(10, 12).Radius(p.RBtn).Lines(5, 8).
						Background(p.Input).Border(1, p.Line).
						FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.Ink).CaretColor(p.Ink).
						Placeholder(m.SkinStudioJsonPlaceholder()).PlaceholderColor(p.InkFaint).
						Label(m.SkinStudioJsonLabel()).Bind(&a.SkinStudio.ImportInputHandle)
					if area.Focused() {
						area.Border(1, p.Accent)
					}
					if a.SkinStudio.ImportFocusPend {
						a.SkinStudio.ImportInputHandle.Focus(c)
						a.SkinStudio.ImportFocusPend = false
					}
					ui.Text(c, m.SkinStudioJsonHint()).FontSize(theme.FontCaption).TextColor(p.InkFaint)
				})

				if parseErr != "" {
					ui.Text(c, parseErr).FontSize(theme.FontCaption).TextColor(p.Danger)
				}
				if parsedSkin != nil {
					modeLabel := m.SettingsThemeLight()
					if parsedSkin.Base == "dark" {
						modeLabel = m.SettingsThemeDark()
					}
					ui.Column(c.Key("skin-import-preview")).Width(200).
						Radius(p.RCard).Border(1, p.Line).Background(p.Card).Clip().Children(func() {
						buildSkinThumb(c, "skin-import-thumb", *parsedSkin, skinStudioThumbHeight)
						ui.Row(c).FillWidth().MinHeight(skinStudioNameHeight).Padding(6, 10).AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, parsedSkin.Name).FontSize(theme.FontControl).
								TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
							ui.Text(c, modeLabel).FontSize(theme.FontCaption).TextColor(p.InkFaint).SingleLine().Shrink(0)
						})
					})
				}
				if a.SkinStudio.ActionErr != nil {
					ui.Text(c, skinStudioErrorText(m, a.SkinStudio.ActionErr)).FontSize(theme.FontCaption).TextColor(p.Danger)
				}

				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Padding(4, 0, 0, 0).Children(func() {
					kit.DialogActionButton(c, "skin-import-cancel", m.CommonCancel(), kit.DialogToneSecondary, false, p, closeDialog)
					kit.DialogActionButton(c, "skin-import-submit", m.SkinStudioImportApply(), kit.DialogTonePrimary, !canImport, p, submit)
				})
			})
		},
	})
}

func (a *view) buildSkinStudioRemoveDialog(c *ui.Context, p theme.Palette) {
	target := a.SkinStudio.RemoveConfirm
	if target == nil {
		return
	}
	m := locales.In(c.Locale())
	name := SkinStudioDisplayName(m, *target)
	detail := m.SkinStudioRemoveDetail()
	if cur, ok := a.activeStudioSkin(); ok && cur.ID == target.ID {
		detail = m.SkinStudioRemoveActiveDetail()
	}
	id := target.ID
	kit.ConfirmDialog(c, p, kit.ConfirmDialogSpec{
		BackdropKey:  "skin-remove-backdrop",
		DialogKey:    "skin-remove-dialog",
		Label:        m.SkinStudioRemoveTitle(name),
		Width:        380,
		MinWidth:     300,
		EstHeight:    190,
		Title:        m.SkinStudioRemoveTitle(name),
		Detail:       detail,
		CancelKey:    "skin-remove-cancel",
		ConfirmKey:   "skin-remove-confirm",
		ConfirmLabel: m.SkinStudioRemove(),
		ConfirmTone:  kit.DialogToneDanger,
		OnCancel:     func() { a.SkinStudio.RemoveConfirm = nil },
		OnConfirm:    func() { a.removeSkinStudioID(id) },
	})
}
