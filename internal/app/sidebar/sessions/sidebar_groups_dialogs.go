// sidebar_groups_dialogs.go 渲染侧栏逻辑分组的右键操作菜单、新建/重命名模态弹窗与安全删除二次确认框。
package sessions

import (
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// buildGroupMenu 渲染逻辑分组行的右键与「···」弹出操作菜单。
func (a *view) buildGroupMenu() {
	ui.DynamicOn(func() *state.SessionGroupMenuState {
		_ = a.app.Signals.Watch(kit.DomainOverlays)
		_ = a.app.Signals.Watch(kit.DomainSidebar)
		return a.app.SessionList.Groups.Menu
	}, func(menu *state.SessionGroupMenuState) {
		if menu == nil {
			return
		}
		grp, _ := a.app.FindGroup(menu.GroupID)
		if grp == nil {
			a.app.SessionList.Groups.Menu = nil
			return
		}
		gid := grp.ID
		closeMenu := func() {
			a.app.SessionList.Groups.Menu = nil
			a.app.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
		}
		spec := overlay.PopoverSpec{
			Key:       "group-menu-" + gid,
			Placement: overlay.PlacementRight,
			Align:     overlay.AlignStart,
			Width:     overlay.PopoverWidthCompact,
			Role:      ui.RoleMenu,
			Label:     locales.SidebarGroupActions,
			OnClose:   closeMenu,
		}
		if menu.FromPoint {
			spec.FromPoint = true
			spec.Point = menu.Point
			spec.Placement = overlay.PlacementBottom
		} else {
			spec.Anchor = a.app.SessionList.Groups.MenuAnchor
		}
		spec.Body = func(_ ui.Element) {
			SessionMenuItem("gmenu-rename", icons.Pencil, locales.GroupMenuRename(), false, func() {
				a.openGroupRenameDialog(gid)
			})
			overlay.MenuSeparator()
			SessionMenuItem("gmenu-delete", icons.Trash2, locales.GroupMenuDelete(), true, func() {
				a.openGroupDeleteConfirm(gid)
			})
		}
		overlay.Popover(spec)
	})
}

// buildGroupDialog 渲染新建与重命名共用的 400px 逻辑分组名称模态框。
func (a *view) buildGroupDialog() {
	c := ui.Current()
	r := theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	ui.DynamicOn(func() *state.SessionGroupDialogState {
		_ = a.app.Signals.Watch(kit.DomainOverlays)
		return a.app.SessionList.Groups.Dialog
	}, func(st *state.SessionGroupDialogState) {
		if st == nil {
			return
		}
		isRename := st.GroupID != ""
		draftSig := ui.NewSignal(st.Draft)
		titleFn := locales.GroupCreateTitle
		submitLabelFn := locales.GroupCreateSubmit
		if isRename {
			titleFn = locales.GroupRenameTitle
			submitLabelFn = locales.CommonSave
		}
		var attachTitle string
		if !isRename && st.AttachSessionID != "" {
			if sum, ok := a.app.FindSession(st.AttachSessionID); ok {
				attachTitle = strings.TrimSpace(sum.Title)
				if attachTitle == "" {
					attachTitle = ui.Untrack(locales.TrayNewSessionFallback)
				}
			}
		}
		estH := float32(204)
		if attachTitle != "" {
			estH = 236
		}
		closeDialog := func() {
			a.app.SessionList.Groups.Dialog = nil
			a.app.Signals.Notify(kit.DomainOverlays)
		}

		kit.ModalDialog(kit.ModalDialogSpec{
			BackdropKey: "group-dialog-backdrop",
			DialogKey:   "group-dialog",
			Label:       titleFn,
			Width:       400,
			EstHeight:   estH,
			OnClose:     closeDialog,
			Body: func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(20, 20, 0, 20), s.Gap(6)).Children(func() {
					ui.Text(titleFn).Style(s.FontSize(14), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
					if attachTitle != "" {
						ui.Text(func() string { return locales.In(c.Locale()).GroupCreateAttachDesc(attachTitle) }).
							Style(s.FontSize(12.5), s.LineHeight(1.5), s.TextColor(inkMuted))
					}
				})
				ui.Column().Style(s.Width(s.Fill), s.Padding(16, 20, 0, 20)).Children(func() {
					form.Field(form.FieldSpec{
						Key:   "group-name-field",
						Label: locales.GroupNameFieldLabel(),
						Gap:   6,
					}, func() {
						ui.Row().Key("group-name-input-box").Style(
							s.Width(s.Fill), s.Height(theme.HeightLG), s.Padding(0, theme.Space12), s.Gap(theme.Space6),
							s.BorderWidth(1), s.Align(s.Center),
							theme.StyleOf(r, func(cur theme.Palette) s.Attr {
								return s.Of(
									s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.Line),
									theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
									s.Hover(s.BorderColor(cur.InkFaint.Alpha(0.55))),
									s.FocusWithin(s.BorderColor(cur.InkFaint.Alpha(0.55))),
								)
							}),
						).Children(func() {
							ti := ui.TextInputBase(draftSig).Placeholder(locales.GroupNamePlaceholder).
								OnChange(func() { st.Draft = draftSig.Peek() }).
								OnSubmit(func() { a.submitGroupDialog() }).
								OnTextKey(func(k ui.TextKey) bool {
									if k.Mods == 0 && k.Key == ui.KeyEnter {
										a.submitGroupDialog()
										return true
									}
									if k.Mods == 0 && k.Key == ui.KeyEscape {
										closeDialog()
										return true
									}
									return false
								})
							if isRename {
								ti.SetTextSelection(0, utf8.RuneCountInString(st.Draft))
							}
							ti.Key("group-name-input").Label(locales.GroupNameFieldLabel).
								Style(s.PlaceholderColor(inkFaint), s.FontSize(theme.FontTitle), s.TextColor(ink), s.Grow(1), s.MinWidth(0)).
								ContextMenu(theme.EditContextMenu).
								Ref(&st.Input).AutoFocus()
						})
					})
				})
				ui.Row().Style(s.Width(s.Fill), s.Padding(20), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Spacer()
					action.Button(action.ButtonSpec{
						Key:     "group-dialog-cancel",
						Label:   locales.CommonCancel,
						Tone:    action.ToneSecondary,
						Size:    action.SizeXL,
						OnClick: closeDialog,
					})
					action.Button(action.ButtonSpec{
						Key:   "group-dialog-submit",
						Label: submitLabelFn,
						Tone:  action.TonePrimary,
						Size:  action.SizeXL,
						Disabled: func() bool {
							return strings.TrimSpace(draftSig.Get()) == ""
						},
						OnClick: a.submitGroupDialog,
					})
				})
			},
		})
	})
}

// buildGroupDeleteDialog 渲染安全删除逻辑分组的二次确认弹窗。
func (a *view) buildGroupDeleteDialog() {
	c := ui.Current()
	type deleteDialogKey struct {
		st     *state.SessionGroupDeleteState
		locale string
	}
	ui.DynamicOn(func() deleteDialogKey {
		_ = a.app.Signals.Watch(kit.DomainOverlays)
		if a.app.SessionList.Groups.DeleteConfirm == nil {
			return deleteDialogKey{}
		}
		return deleteDialogKey{st: a.app.SessionList.Groups.DeleteConfirm, locale: c.Locale()}
	}, func(k deleteDialogKey) {
		st := k.st
		if st == nil {
			return
		}
		m := locales.In(k.locale)
		gid := st.GroupID
		detail := m.GroupDeleteDialogDetailEmpty()
		if st.SessionCount > 0 {
			detail = m.GroupDeleteDialogDetailWithSessions(st.SessionCount)
		}
		closeDialog := func() {
			a.app.SessionList.Groups.DeleteConfirm = nil
			a.app.Signals.Notify(kit.DomainOverlays)
		}
		kit.ConfirmDialog(kit.ConfirmDialogSpec{
			BackdropKey:  "gdelete-backdrop",
			DialogKey:    "gdelete-dialog",
			Label:        m.GroupDeleteDialogLabel(),
			Width:        400,
			EstHeight:    184,
			Title:        m.GroupDeleteDialogTitle(st.Name),
			Detail:       detail,
			CancelKey:    "gdelete-cancel",
			ConfirmKey:   "gdelete-confirm",
			ConfirmLabel: m.GroupMenuDelete(),
			ConfirmTone:  kit.DialogToneDanger,
			OnCancel:     closeDialog,
			OnConfirm: func() {
				closeDialog()
				a.deleteGroup(gid)
			},
		})
	})
}
