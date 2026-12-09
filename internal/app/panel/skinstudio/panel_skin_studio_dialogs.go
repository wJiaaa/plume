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

func (a *view) buildSkinStudioDialogs() {
	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.SkinStudio.SaveDialogOpen
	}, func() {
		a.buildSkinStudioSaveDialog()
	})
	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.SkinStudio.ImportDialogOpen
	}, func() {
		a.buildSkinStudioImportDialog()
	})
	ui.Show(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.SkinStudio.RemoveConfirm != nil
	}, func() {
		a.buildSkinStudioRemoveDialog()
	})
}

func (a *view) buildSkinStudioSaveDialog() {
	c := ui.Current()
	pal := theme.Reader()
	msgsFn := func() locales.Messages { return locales.In(c.Locale()) }
	ink := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	nameSig := ui.NewSignal(a.SkinStudio.SaveName)
	firstName := true
	ui.Watch(func() string {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.SkinStudio.SaveName
	}, func(v, _ string) {
		if firstName {
			firstName = false
			return
		}
		if nameSig.Peek() != v {
			nameSig.Set(v)
		}
	})

	isValid := func(raw string) bool {
		trimmed := strings.TrimSpace(raw)
		return trimmed != "" && utf8.RuneCountInString(trimmed) <= 80 && a.SkinStudio.LoadErr == nil
	}
	saveDisabled := ui.NewMemo(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return !isValid(nameSig.Get())
	})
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

	kit.ModalDialog(kit.ModalDialogSpec{
		BackdropKey: "skin-save-backdrop",
		DialogKey:   "skin-save-dialog",
		Label:       msgsFn().SkinStudioSaveTitle(),
		Width:       420,
		MinWidth:    320,
		EstHeight:   250,
		OnClose:     closeDialog,
		Body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Gap(12)).Children(func() {
				ui.Text(func() string { return msgsFn().SkinStudioSaveTitle() }).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(ink))
				ui.Text(func() string { return msgsFn().SkinStudioSaveDetail() }).Style(s.FontSize(theme.FontControl), s.TextColor(inkMuted))

				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					ui.Text(func() string { return msgsFn().SkinStudioNameLabel() }).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
					inp := ui.TextInputBase(nameSig).
						Placeholder(msgsFn().SkinStudioNamePlaceholder()).
						OnChange(func() { a.SkinStudio.SaveName = nameSig.Peek() }).
						OnSubmit(submit)
					inp.Key("skin-save-name-input").
						Style(
							s.Width(s.Fill), s.Height(theme.HeightForm), s.Padding(0, 10), s.BorderWidth(1),
							s.FontSize(theme.FontControl), s.TextColor(ink), s.CaretColor(ink), s.PlaceholderColor(inkFaint),
							theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
								return s.Of(s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.Line), s.Focused(s.BorderColor(cur.Accent)))
							}),
						).
						Label(func() string { return msgsFn().SkinStudioNameLabel() }).
						Ref(&a.SkinStudio.SaveInputHandle)
					if a.SkinStudio.SaveFocusPending {
						a.SkinStudio.SaveFocusPending = false
						inp.AutoFocus()
					}
					ui.Text(func() string { return msgsFn().SkinStudioNameHint() }).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
				})

				ui.Show(func() bool {
					_ = a.Signals.Watch(kit.DomainOverlays)
					return a.SkinStudio.ActionErr != nil
				}, func() {
					ui.Text(func() string {
						_ = a.Signals.Watch(kit.DomainOverlays)
						return skinStudioErrorText(msgsFn(), a.SkinStudio.ActionErr)
					}).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Danger })))
				})

				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Padding(4, 0, 0, 0)).Children(func() {
					kit.ActionButton(kit.ActionButtonSpec{
						Key: "skin-save-cancel", LabelFunc: func() string { return msgsFn().CommonCancel() },
						Tone: kit.ActionToneSecondary, Size: kit.ActionSizeXL, OnClick: closeDialog,
					})
					kit.ActionButton(kit.ActionButtonSpec{
						Key: "skin-save-submit", LabelFunc: func() string { return msgsFn().SkinStudioSaveButton() },
						Tone: kit.ActionTonePrimary, Size: kit.ActionSizeXL, DisabledFunc: saveDisabled.Get, OnClick: submit,
					})
				})
			})
		},
	})
}

func (a *view) buildSkinStudioImportDialog() {
	c := ui.Current()
	pal := theme.Reader()
	msgsFn := func() locales.Messages { return locales.In(c.Locale()) }
	ink := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	srcSig := ui.NewSignal(a.SkinStudio.ImportSource)
	firstSrc := true
	ui.Watch(func() string {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.SkinStudio.ImportSource
	}, func(v, _ string) {
		if firstSrc {
			firstSrc = false
			return
		}
		if srcSig.Peek() != v {
			srcSig.Set(v)
		}
	})

	type importParseSnap struct {
		skin     *skinstudio.Skin
		parseErr string
		canApply bool
	}
	parseMemo := ui.NewMemo(func() importParseSnap {
		_ = a.Signals.Watch(kit.DomainOverlays)
		src := strings.TrimSpace(srcSig.Get())
		if src == "" {
			return importParseSnap{}
		}
		sk, err := parseSkinStudioJSON(src)
		if err != nil {
			return importParseSnap{parseErr: skinStudioErrorText(msgsFn(), err)}
		}
		return importParseSnap{skin: &sk, canApply: a.SkinStudio.LoadErr == nil}
	})
	importDisabled := ui.NewMemo(func() bool { return !parseMemo.Get().canApply })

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

	kit.ModalDialog(kit.ModalDialogSpec{
		BackdropKey: "skin-import-backdrop",
		DialogKey:   "skin-import-dialog",
		Label:       msgsFn().SkinStudioImportTitle(),
		Width:       520,
		MinWidth:    340,
		EstHeight:   460,
		OnClose:     closeDialog,
		Body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Gap(12)).Children(func() {
				ui.Text(func() string { return msgsFn().SkinStudioImportTitle() }).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(ink))
				ui.Text(func() string { return msgsFn().SkinStudioImportDetail() }).Style(s.FontSize(theme.FontControl), s.LineHeight(1.45), s.TextColor(inkMuted))

				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					ui.Text(func() string { return msgsFn().SkinStudioJsonLabel() }).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
					area := ui.TextAreaBase(srcSig).
						Lines(5, 8).
						Placeholder(msgsFn().SkinStudioJsonPlaceholder()).
						OnChange(func() { a.SkinStudio.ImportSource = srcSig.Peek() })
					area.Key("skin-import-json-input").
						Style(
							s.Width(s.Fill), s.Padding(10, 12), s.BorderWidth(1),
							s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(ink), s.CaretColor(ink), s.PlaceholderColor(inkFaint),
							theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
								return s.Of(s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.Line), s.Focused(s.BorderColor(cur.Accent)))
							}),
						).
						Label(func() string { return msgsFn().SkinStudioJsonLabel() }).
						Ref(&a.SkinStudio.ImportInputHandle)
					if a.SkinStudio.ImportFocusPend {
						a.SkinStudio.ImportFocusPend = false
						area.AutoFocus()
					}
					ui.Text(func() string { return msgsFn().SkinStudioJsonHint() }).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
				})

				ui.Show(func() bool { return parseMemo.Get().parseErr != "" }, func() {
					ui.Text(func() string { return parseMemo.Get().parseErr }).Style(
						s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Danger })),
					)
				})
				ui.Dynamic(func() {
					parsedSkin := parseMemo.Get().skin
					if parsedSkin == nil {
						return
					}
					modeLabel := func() string {
						if parsedSkin.Base == "dark" {
							return msgsFn().SettingsThemeDark()
						}
						return msgsFn().SettingsThemeLight()
					}
					ui.Column().Key("skin-import-preview").Style(
						s.Width(200), s.BorderWidth(1), s.Overflow(s.Clip),
						theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
							return s.Of(s.Radius(cur.RCard), s.BorderColor(cur.Line), s.Background(cur.Card))
						}),
					).Children(func() {
						buildSkinThumb("skin-import-thumb", *parsedSkin, skinStudioThumbHeight)
						ui.Row().Style(
							s.Width(s.Fill), s.MinHeight(skinStudioNameHeight), s.Padding(6, 10),
							s.Align(s.Center), s.Gap(6),
						).Children(func() {
							ui.Text(parsedSkin.Name).Style(s.FontSize(theme.FontControl), s.TextColor(ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							ui.Text(modeLabel).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint), s.SingleLine(true), s.NoShrink(true))
						})
					})
				})
				ui.Show(func() bool {
					_ = a.Signals.Watch(kit.DomainOverlays)
					return a.SkinStudio.ActionErr != nil
				}, func() {
					ui.Text(func() string {
						_ = a.Signals.Watch(kit.DomainOverlays)
						return skinStudioErrorText(msgsFn(), a.SkinStudio.ActionErr)
					}).Style(s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Danger })))
				})

				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Padding(4, 0, 0, 0)).Children(func() {
					kit.ActionButton(kit.ActionButtonSpec{
						Key: "skin-import-cancel", LabelFunc: func() string { return msgsFn().CommonCancel() },
						Tone: kit.ActionToneSecondary, Size: kit.ActionSizeXL, OnClick: closeDialog,
					})
					kit.ActionButton(kit.ActionButtonSpec{
						Key: "skin-import-submit", LabelFunc: func() string { return msgsFn().SkinStudioImportApply() },
						Tone: kit.ActionTonePrimary, Size: kit.ActionSizeXL, DisabledFunc: importDisabled.Get, OnClick: submit,
					})
				})
			})
		},
	})
}

func (a *view) buildSkinStudioRemoveDialog() {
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
	kit.ConfirmDialog(kit.ConfirmDialogSpec{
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
