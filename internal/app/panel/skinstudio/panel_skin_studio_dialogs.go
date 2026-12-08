// panel_skin_studio_dialogs.go 渲染换肤工坊的「保存当前外观」「导入新作品」和「删除确认」模态弹窗。
package skinstudio

import (
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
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

func (a *view) buildSkinStudioDialogs(p theme.Palette) {
	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.SkinStudio.SaveDialogOpen
	}, func() {
		a.buildSkinStudioSaveDialog(p)
	})
	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.SkinStudio.ImportDialogOpen
	}, func() {
		a.buildSkinStudioImportDialog(p)
	})
	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.SkinStudio.RemoveConfirm != nil
	}, func() {
		a.buildSkinStudioRemoveDialog(p)
	})
}

func (a *view) buildSkinStudioSaveDialog(p theme.Palette) {
	c := ui.Current()
	m := locales.In(c.Locale())
	nameSig := ui.NewSignal(a.SkinStudio.SaveName)
	ui.Watch(func() string {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.SkinStudio.SaveName
	}, func(v, _ string) {
		if nameSig.Peek() != v {
			nameSig.Set(v)
		}
	})

	isValid := func(raw string) bool {
		trimmed := strings.TrimSpace(raw)
		return trimmed != "" && utf8.RuneCountInString(trimmed) <= 80 && a.SkinStudio.LoadErr == nil
	}
	closeDialog := func() {
		a.SkinStudio.SaveDialogOpen = false
		a.SkinStudio.ActionErr = nil
		a.Signals.Notify(kit.DomainOverlays)
	}
	submit := func() {
		trimmed := strings.TrimSpace(nameSig.Peek())
		a.SkinStudio.SaveName = nameSig.Peek()
		if isValid(trimmed) {
			a.saveCurrentSkinStudio(trimmed)
		}
	}

	kit.ModalDialog(p, kit.ModalDialogSpec{
		BackdropKey: "skin-save-backdrop",
		DialogKey:   "skin-save-dialog",
		Label:       m.SkinStudioSaveTitle(),
		Width:       420,
		MinWidth:    320,
		EstHeight:   250,
		OnClose:     closeDialog,
		Body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Gap(12)).Children(func() {
				ui.Text(m.SkinStudioSaveTitle()).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
				ui.Text(m.SkinStudioSaveDetail()).Style(s.FontSize(theme.FontControl), s.TextColor(p.InkMuted))

				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					ui.Text(m.SkinStudioNameLabel()).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
					inp := ui.TextInputBase(nameSig).
						Placeholder(m.SkinStudioNamePlaceholder()).
						OnChange(func() {
							a.SkinStudio.SaveName = nameSig.Peek()
						}).
						OnSubmit(submit)
					inp.Key("skin-save-name-input").
						Style(
							s.Width(s.Fill), s.Height(theme.HeightForm), s.Padding(0, 10), s.Radius(p.RBtn),
							s.Background(p.Input), s.BorderWidth(1), s.BorderColor(p.Line),
							s.Focused(s.BorderColor(p.Accent)),
							s.FontSize(theme.FontControl), s.TextColor(p.Ink), s.CaretColor(p.Ink),
							s.PlaceholderColor(p.InkFaint),
						).
						Label(m.SkinStudioNameLabel()).Ref(&a.SkinStudio.SaveInputHandle)
					if a.SkinStudio.SaveFocusPending {
						a.SkinStudio.SaveFocusPending = false
						c.Post(func() {
							if a.SkinStudio.SaveInputHandle.Valid() {
								a.SkinStudio.SaveInputHandle.Focus()
							}
						})
					}
					ui.Text(m.SkinStudioNameHint()).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint))
				})

				ui.Dynamic(func() {
					_ = a.Signals.Watch(kit.DomainOverlays)
					if a.SkinStudio.ActionErr != nil {
						ui.Text(skinStudioErrorText(m, a.SkinStudio.ActionErr)).Style(
							s.FontSize(theme.FontCaption), s.TextColor(p.Danger),
						)
					}
					valid := isValid(nameSig.Get())
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Padding(4, 0, 0, 0)).Children(func() {
						kit.DialogActionButton("skin-save-cancel", m.CommonCancel(), kit.DialogToneSecondary, false, p, closeDialog)
						kit.DialogActionButton("skin-save-submit", m.SkinStudioSaveButton(), kit.DialogTonePrimary, !valid, p, submit)
					})
				})
			})
		},
	})
}

func (a *view) buildSkinStudioImportDialog(p theme.Palette) {
	c := ui.Current()
	m := locales.In(c.Locale())
	srcSig := ui.NewSignal(a.SkinStudio.ImportSource)
	ui.Watch(func() string {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.SkinStudio.ImportSource
	}, func(v, _ string) {
		if srcSig.Peek() != v {
			srcSig.Set(v)
		}
	})

	closeDialog := func() {
		a.SkinStudio.ImportDialogOpen = false
		a.SkinStudio.ImportSource = ""
		a.SkinStudio.ActionErr = nil
		a.Signals.Notify(kit.DomainOverlays)
	}
	submit := func() {
		raw := strings.TrimSpace(srcSig.Peek())
		a.SkinStudio.ImportSource = srcSig.Peek()
		if raw == "" || a.SkinStudio.LoadErr != nil {
			return
		}
		if _, err := parseSkinStudioJSON(raw); err == nil {
			a.importSkinStudioJSON(raw)
		}
	}

	kit.ModalDialog(p, kit.ModalDialogSpec{
		BackdropKey: "skin-import-backdrop",
		DialogKey:   "skin-import-dialog",
		Label:       m.SkinStudioImportTitle(),
		Width:       520,
		MinWidth:    340,
		EstHeight:   460,
		OnClose:     closeDialog,
		Body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Gap(12)).Children(func() {
				ui.Text(m.SkinStudioImportTitle()).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
				ui.Text(m.SkinStudioImportDetail()).Style(s.FontSize(theme.FontControl), s.LineHeight(1.45), s.TextColor(p.InkMuted))

				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					ui.Text(m.SkinStudioJsonLabel()).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
					area := ui.TextAreaBase(srcSig).
						Lines(5, 8).
						Placeholder(m.SkinStudioJsonPlaceholder()).
						OnChange(func() {
							a.SkinStudio.ImportSource = srcSig.Peek()
						})
					area.Key("skin-import-json-input").
						Style(
							s.Width(s.Fill), s.Padding(10, 12), s.Radius(p.RBtn),
							s.Background(p.Input), s.BorderWidth(1), s.BorderColor(p.Line),
							s.Focused(s.BorderColor(p.Accent)),
							s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.Ink), s.CaretColor(p.Ink),
							s.PlaceholderColor(p.InkFaint),
						).
						Label(m.SkinStudioJsonLabel()).Ref(&a.SkinStudio.ImportInputHandle)
					if a.SkinStudio.ImportFocusPend {
						a.SkinStudio.ImportFocusPend = false
						c.Post(func() {
							if a.SkinStudio.ImportInputHandle.Valid() {
								a.SkinStudio.ImportInputHandle.Focus()
							}
						})
					}
					ui.Text(m.SkinStudioJsonHint()).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint))
				})

				ui.Dynamic(func() {
					_ = a.Signals.Watch(kit.DomainOverlays)
					src := strings.TrimSpace(srcSig.Get())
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

					if parseErr != "" {
						ui.Text(parseErr).Style(s.FontSize(theme.FontCaption), s.TextColor(p.Danger))
					}
					if parsedSkin != nil {
						modeLabel := m.SettingsThemeLight()
						if parsedSkin.Base == "dark" {
							modeLabel = m.SettingsThemeDark()
						}
						ui.Column().Key("skin-import-preview").Style(
							s.Width(200), s.Radius(p.RCard), s.BorderWidth(1), s.BorderColor(p.Line),
							s.Background(p.Card), s.Overflow(s.Clip),
						).Children(func() {
							buildSkinThumb("skin-import-thumb", *parsedSkin, skinStudioThumbHeight)
							ui.Row().Style(
								s.Width(s.Fill), s.MinHeight(skinStudioNameHeight), s.Padding(6, 10),
								s.Align(s.Center), s.Gap(6),
							).Children(func() {
								ui.Text(parsedSkin.Name).Style(s.FontSize(theme.FontControl), s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
								ui.Text(modeLabel).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true))
							})
						})
					}
					if a.SkinStudio.ActionErr != nil {
						ui.Text(skinStudioErrorText(m, a.SkinStudio.ActionErr)).Style(s.FontSize(theme.FontCaption), s.TextColor(p.Danger))
					}

					ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Padding(4, 0, 0, 0)).Children(func() {
						kit.DialogActionButton("skin-import-cancel", m.CommonCancel(), kit.DialogToneSecondary, false, p, closeDialog)
						kit.DialogActionButton("skin-import-submit", m.SkinStudioImportApply(), kit.DialogTonePrimary, !canImport, p, submit)
					})
				})
			})
		},
	})
}

func (a *view) buildSkinStudioRemoveDialog(p theme.Palette) {
	target := a.SkinStudio.RemoveConfirm
	if target == nil {
		return
	}
	m := locales.In(ui.Current().Locale())
	name := SkinStudioDisplayName(m, *target)
	detail := m.SkinStudioRemoveDetail()
	if cur, ok := a.activeStudioSkin(); ok && cur.ID == target.ID {
		detail = m.SkinStudioRemoveActiveDetail()
	}
	id := target.ID
	kit.ConfirmDialog(p, kit.ConfirmDialogSpec{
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
		OnCancel: func() {
			a.SkinStudio.RemoveConfirm = nil
			a.Signals.Notify(kit.DomainOverlays)
		},
		OnConfirm: func() { a.removeSkinStudioID(id) },
	})
}
