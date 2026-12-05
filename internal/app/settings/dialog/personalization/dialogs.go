// dialogs.go 渲染个性化设置页的浮层：语气下拉菜单、640px 预设编辑模态框（含原地放弃确认）以及删除/恢复默认确认弹窗。
package personalization

import (
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/core/agent/prompt"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var allToneChoices = []prompt.Tone{
	prompt.ToneFriendly,
	prompt.ToneProfessional,
	prompt.ToneConcise,
	prompt.ToneCandid,
	prompt.ToneHumorous,
}

// BuildOverlays 挂载个性化设置页当前打开的全部子浮层。
func BuildOverlays(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	if st == nil {
		return
	}
	if st.ToneMenuOpen {
		buildTonePopover(c, p, m, st, host)
	}
	if st.Editor != nil {
		buildPresetEditorDialog(c, p, m, st, host)
	}
	if st.ResetTarget != nil {
		buildResetConfirmDialog(c, p, m, st, host)
	}
	if st.DeleteTarget != nil {
		buildDeleteConfirmDialog(c, p, m, st, host)
	}
}

func buildTonePopover(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	cur := host.Tone
	if cur == "" {
		cur = prompt.ToneFriendly
	}
	overlay.Popover(c, p, overlay.PopoverSpec{
		Key:          "pers-tone-popover",
		AnchorHandle: st.ToneAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignEnd,
		Width:        220,
		MaxHeight:    overlay.PopoverMaxHeight,
		Surface:      overlay.SurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        m.PersonalizationToneTitle(),
		OnClose: func() {
			st.ToneMenuOpen = false
		},
		Body: func(_ ui.Element) {
			for _, tc := range allToneChoices {
				tone := tc
				overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key:      "pers-tone-opt-" + string(tone),
					Title:    toneLabel(tone, m),
					Selected: cur == tone,
					OnClick: func() {
						st.ToneMenuOpen = false
						if host.SelectTone != nil {
							host.SelectTone(tone)
						}
					},
				})
			}
		},
	})
}

func buildPresetEditorDialog(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	ed := st.Editor
	if ed == nil {
		return
	}
	closeKeepingDraft := func() {
		st.StashEditorDraft()
		st.Editor = nil
	}
	submit := func() {
		ed.Error = ""
		if host.SavePreset == nil {
			st.ClearDraft(ed.DraftKey)
			st.Editor = nil
			return
		}
		if _, err := host.SavePreset(prompt.SavePresetInput{
			ID:         ed.EditID,
			Name:       ed.Name,
			Identity:   ed.Identity,
			Guidelines: ed.Guidelines,
		}); err != nil {
			ed.Error = err.Error()
			return
		}
		st.ClearDraft(ed.DraftKey)
		st.Editor = nil
		if host.LoadPresets != nil {
			st.PresetsView = host.LoadPresets()
		}
	}

	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		BackdropKey: "pers-editor-backdrop",
		DialogKey:   "pers-editor-dialog",
		Label:       ed.Title,
		Width:       640,
		OnClose:     closeKeepingDraft,
		Body: func() {
			ui.Column(c).FillWidth().Grow(1).MinHeight(0).Padding(theme.Space20).Gap(theme.Space16).Children(func() {
				ui.Column(c).FillWidth().Shrink(0).Gap(4).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
						ui.Icon(c, icons.Sparkles).Size(16, 16).TextColor(p.InkMuted).Shrink(0)
						ui.Text(c, ed.Title).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
					})
					if ed.Builtin {
						ui.Text(c, m.PromptPresetBuiltinNote()).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
					}
				})

				layout.NativeScroll(c, p, "pers-ed-scroll", nil, layout.NativeScrollOptions{
					TopInset:    4,
					BottomInset: 4,
				}, func() {
					buildPresetEditorFields(c, p, m, ed)
				})

				buildPresetEditorFooter(c, p, m, st, ed, submit)
			})
		},
	})
}

func buildPresetEditorFields(c *ui.Context, p theme.Palette, m locales.Messages, ed *EditorSession) {
	ui.Column(c).FillWidth().Gap(theme.Space16).Children(func() {
		if !ed.Builtin {
			ui.Column(c.Key("pers-ed-name-wrap")).FillWidth().Gap(theme.Space6).Children(func() {
				ui.Text(c, m.PromptPresetNameLabel()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				box := ui.Row(c.Key("pers-ed-name-box")).FillWidth().Height(theme.HeightForm).
					Padding(0, theme.Space10).Radius(p.RBtn).Background(p.Input).AlignItems(ui.Center)
				focused := false
				box.Children(func() {
					in := ui.TextInputBase(c.Key("pers-ed-name-in"), &ed.Name).
						Label(m.PromptPresetNameLabel()).FontSize(theme.FontControl).
						TextColor(p.Ink).Grow(1).MinWidth(0).
						ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
					focused = in.Focused()
					if ed.FocusField {
						ed.FocusField = false
						in.Focus()
					}
					if in.Changed() {
						ed.Error = ""
						ed.ConfirmCancel = false
					}
				})
				p.HoverWith(box.Border(1, editorFieldBorder(p, focused, box.Hovered())), motion.FieldFocus())
			})
		}

		ui.Column(c.Key("pers-ed-id-wrap")).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Text(c, m.PromptPresetIdentityLabel()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			box := ui.Box(c.Key("pers-ed-id-box")).FillWidth().Padding(theme.Space8, theme.Space10).
				Radius(p.RBtn).Background(p.Input)
			focused := false
			box.Children(func() {
				ta := ui.TextAreaBase(c.Key("pers-ed-id-in"), &ed.Identity).
					FillWidth().MinHeight(68).MaxHeight(120).
					Font("monospace").FontSize(theme.FontControl).LineHeight(1.45).
					TextColor(p.Ink).Placeholder(m.PromptPresetIdentityHint()).
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
				layout.ProtectInnerScroll(c, ta)
				focused = ta.Focused()
				if ed.Builtin && ed.FocusField {
					ed.FocusField = false
					ta.Focus()
				}
				if ta.Changed() {
					ed.Error = ""
					ed.ConfirmCancel = false
				}
			})
			p.HoverWith(box.Border(1, editorFieldBorder(p, focused, box.Hovered())), motion.FieldFocus())
		})

		ui.Column(c.Key("pers-ed-guide-wrap")).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Text(c, m.PromptPresetGuidelinesLabel()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			box := ui.Box(c.Key("pers-ed-guide-box")).FillWidth().Padding(theme.Space8, theme.Space10).
				Radius(p.RBtn).Background(p.Input)
			focused := false
			box.Children(func() {
				ta := ui.TextAreaBase(c.Key("pers-ed-guide-in"), &ed.Guidelines).
					FillWidth().MinHeight(180).MaxHeight(260).
					Font("monospace").FontSize(theme.FontControl).LineHeight(1.45).
					TextColor(p.Ink).Placeholder(m.PromptPresetGuidelinesHint()).
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
				layout.ProtectInnerScroll(c, ta)
				focused = ta.Focused()
				if ta.Changed() {
					ed.Error = ""
					ed.ConfirmCancel = false
				}
			})
			p.HoverWith(box.Border(1, editorFieldBorder(p, focused, box.Hovered())), motion.FieldFocus())
		})

		if ed.Error != "" {
			ui.Text(c, ed.Error).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.Danger)
		}
	})
}

func editorFieldBorder(p theme.Palette, focused, hovered bool) ui.Color {
	if focused {
		return p.Accent.Alpha(0.55)
	}
	if hovered {
		return p.InkFaint.Alpha(0.55)
	}
	return p.Line
}

func buildPresetEditorFooter(c *ui.Context, p theme.Palette, m locales.Messages, st *State, ed *EditorSession, submit func()) {
	ui.Row(c.Key("pers-ed-footer")).FillWidth().Shrink(0).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
		if ed.ConfirmCancel {
			ui.Text(c, m.PromptPresetDiscardTitle()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			ui.Spacer(c)
			overlay.DialogActionButton(c, p, "pers-ed-keep", m.PromptPresetKeepEditing(), overlay.DialogToneSecondary, false, func() {
				ed.ConfirmCancel = false
			})
			overlay.DialogActionButton(c, p, "pers-ed-discard", m.PromptPresetDiscard(), overlay.DialogToneDanger, false, func() {
				st.ClearDraft(ed.DraftKey)
				st.Editor = nil
			})
			return
		}
		ui.Spacer(c)
		overlay.DialogActionButton(c, p, "pers-ed-cancel", m.CommonCancel(), overlay.DialogToneSecondary, false, func() {
			if ed.IsDirty() {
				ed.ConfirmCancel = true
				return
			}
			st.ClearDraft(ed.DraftKey)
			st.Editor = nil
		})
		overlay.DialogActionButton(c, p, "pers-ed-save", m.CommonSave(), overlay.DialogTonePrimary, false, submit)
	})
}

func buildResetConfirmDialog(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	target := st.ResetTarget
	if target == nil {
		return
	}
	overlay.ConfirmDialog(c, p, overlay.ConfirmDialogSpec{
		BackdropKey:  "pers-reset-backdrop",
		DialogKey:    "pers-reset-confirm",
		Title:        m.PromptPresetResetTitle(presetDisplayName(*target, m)),
		Detail:       m.PromptPresetResetDetail(),
		CancelKey:    "pers-reset-cancel",
		CancelLabel:  m.CommonCancel(),
		ConfirmKey:   "pers-reset-ok",
		ConfirmLabel: m.PromptPresetReset(),
		ConfirmTone:  overlay.DialogTonePrimary,
		OnCancel:     func() { st.ResetTarget = nil },
		OnConfirm: func() {
			id := target.ID
			st.ResetTarget = nil
			st.PresetsError = ""
			if host.ResetPreset != nil {
				if err := host.ResetPreset(id); err != nil {
					st.PresetsError = m.PromptPresetActionFailed(err.Error())
					return
				}
			}
			st.ClearDraft(id)
			if host.LoadPresets != nil {
				st.PresetsView = host.LoadPresets()
			}
		},
	})
}

func buildDeleteConfirmDialog(c *ui.Context, p theme.Palette, m locales.Messages, st *State, host Host) {
	target := st.DeleteTarget
	if target == nil {
		return
	}
	overlay.ConfirmDialog(c, p, overlay.ConfirmDialogSpec{
		BackdropKey:  "pers-del-backdrop",
		DialogKey:    "pers-del-confirm",
		Title:        m.PromptPresetRemoveTitle(presetDisplayName(*target, m)),
		Detail:       m.PromptPresetRemoveDetail(),
		CancelKey:    "pers-del-cancel",
		CancelLabel:  m.CommonCancel(),
		ConfirmKey:   "pers-del-ok",
		ConfirmLabel: m.PromptPresetRemove(),
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel:     func() { st.DeleteTarget = nil },
		OnConfirm: func() {
			id := target.ID
			st.DeleteTarget = nil
			st.PresetsError = ""
			if host.RemovePreset != nil {
				if err := host.RemovePreset(id); err != nil {
					st.PresetsError = m.PromptPresetActionFailed(err.Error())
					return
				}
			}
			st.ClearDraft(id)
			st.ClearDraft("copy:" + id)
			if host.LoadPresets != nil {
				st.PresetsView = host.LoadPresets()
			}
		},
	})
}
