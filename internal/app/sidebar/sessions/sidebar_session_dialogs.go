// sidebar_session_dialogs.go 渲染会话重命名、删除确认弹窗及多语言相对时间格式化。
package sessions

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildSessionRenameDialog 画对齐旧 Plume SessionMenu.tsx + Dialog.tsx 的 420px 重命名弹窗。
func (a *view) buildSessionRenameDialog(c *ui.Context, p theme.Palette) {
	st := a.SessionList.Rename
	if st == nil {
		return
	}
	m := locales.In(c.Locale())
	estH := float32(196)
	if st.ErrText != "" {
		estH = 220
	}
	canSave := !st.Saving && strings.TrimSpace(st.Draft) != ""

	kit.ModalDialog(c, p, kit.ModalDialogSpec{
		BackdropKey: "rename-backdrop",
		DialogKey:   "rename-dialog",
		Label:       m.SessionRenameTitle(),
		Width:       SessionRenameDialogW,
		EstHeight:   estH,
		BlockClose:  st.Saving,
		OnClose: func() {
			a.SessionList.Rename = nil
			a.ClearConfirmTarget()
		},
		Body: func() {
			ui.Column(c).FillWidth().Padding(20, 20, 0, 20).Children(func() {
				ui.Text(c, m.SessionRenameTitle()).FontSize(14).FontWeight(500).TextColor(p.Ink)
			})
			ui.Column(c).FillWidth().Padding(16, 20, 0, 20).Children(func() {
				form.Field(c, p, form.FieldSpec{
					Key:   "rename-field",
					Label: m.SessionRenameFieldLabel(),
					Error: st.ErrText,
					Gap:   6,
				}, func() {
					prev := st.Draft
					form.TextField(c, p, form.TextFieldSpec{
						BoxKey:      "rename-input-box",
						InputKey:    "rename-input",
						Value:       &st.Draft,
						Label:       m.SessionRenameFieldLabel(),
						Placeholder: m.SessionRenamePlaceholder(),
						Height:      theme.HeightLG,
						FontSize:    theme.FontTitle,
						PadX:        theme.Space12,
						Invalid:     st.ErrText != "",
						Disabled:    st.Saving,
						Handle:      &st.Input,
						OnTextKey: func(k ui.TextKey) bool {
							if k.Mods == 0 && k.Key == ui.KeyEnter {
								a.submitSessionRename()
								return true
							}
							if k.Mods == 0 && k.Key == ui.KeyEscape && !st.Saving {
								a.SessionList.Rename = nil
								a.ClearConfirmTarget()
								return true
							}
							return false
						},
					})
					if st.Draft != prev && st.ErrText != "" {
						st.ErrText = ""
					}
				})
			})
			ui.Row(c).FillWidth().Padding(20).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				kit.DialogActionButton(c, "rename-cancel", m.CommonCancel(), kit.DialogToneSecondary, st.Saving, p, func() {
					a.SessionList.Rename = nil
					a.ClearConfirmTarget()
				})
				kit.DialogActionButton(c, "rename-save", m.CommonSave(), kit.DialogTonePrimary, !canSave, p, func() {
					a.submitSessionRename()
				})
			})
		},
	})
}

// buildSessionDeleteDialog 画对齐旧 Plume Confirm.tsx + delete-session.tsx 的删除确认框；
// 当存在分叉/派生后续会话时提供「连后续会话一起删 (N)」第二确认按钮。
func (a *view) buildSessionDeleteDialog(c *ui.Context, p theme.Palette) {
	st := a.SessionList.ConfirmDelete
	if st == nil {
		return
	}
	m := locales.In(c.Locale())
	sessionID := st.SessionID
	descendants := append([]string(nil), st.Descendants...)
	if len(descendants) == 0 {
		kit.ConfirmDialog(c, p, kit.ConfirmDialogSpec{
			BackdropKey:  "delete-backdrop",
			DialogKey:    "delete-dialog",
			Width:        SessionDeleteDialogW,
			EstHeight:    168,
			Icon:         icons.TriangleAlert,
			IconSize:     20,
			IconColor:    p.Danger,
			Title:        m.SessionDeleteTitle(),
			Detail:       m.SessionDeleteDetail(st.Title, st.Messages),
			DetailSize:   14,
			DetailLH:     1.55,
			CancelKey:    "delete-cancel",
			ConfirmKey:   "delete-confirm",
			ConfirmLabel: m.CommonDelete(),
			ConfirmTone:  kit.DialogToneDanger,
			OnCancel: func() {
				a.SessionList.ConfirmDelete = nil
				a.ClearConfirmTarget()
			},
			OnConfirm: func() {
				a.SessionList.ConfirmDelete = nil
				a.ClearConfirmTarget()
				a.deleteSession(sessionID)
			},
		})
		return
	}
	kit.ModalDialog(c, p, kit.ModalDialogSpec{
		BackdropKey: "delete-backdrop",
		DialogKey:   "delete-dialog",
		Label:       m.SessionDeleteTitle(),
		Width:       440,
		MinWidth:    320,
		EstHeight:   214,
		OnClose: func() {
			a.SessionList.ConfirmDelete = nil
			a.ClearConfirmTarget()
		},
		Body: func() {
			ui.Column(c).FillWidth().Padding(20, 20, 12, 20).Gap(8).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Icon(c, icons.TriangleAlert).Size(20, 20).TextColor(p.Danger).Shrink(0)
					ui.Text(c, m.SessionDeleteTitle()).FontSize(15).FontWeight(600).TextColor(p.Ink)
				})
				ui.Text(c, m.SessionDeleteDetail(st.Title, st.Messages)).FontSize(13.5).LineHeight(1.55).TextColor(p.InkMuted)
				ui.Text(c, m.SessionDeleteNested(len(descendants))).FontSize(13.5).LineHeight(1.55).TextColor(p.InkMuted)
			})
			ui.Row(c).FillWidth().Padding(12, 20, 20, 20).Gap(8).AlignItems(ui.Center).Children(func() {
				kit.DialogActionButton(c, "delete-cancel", m.CommonCancel(), kit.DialogToneSecondary, false, p, func() {
					a.SessionList.ConfirmDelete = nil
					a.ClearConfirmTarget()
				})
				ui.Spacer(c)
				kit.DialogActionButton(c, "delete-confirm", m.SessionDeleteOnlyThis(), kit.DialogToneSecondary, false, p, func() {
					a.SessionList.ConfirmDelete = nil
					a.ClearConfirmTarget()
					a.deleteSession(sessionID)
				})
				kit.DialogActionButton(c, "delete-with-children", m.SessionDeleteWithNested(len(descendants)+1), kit.DialogToneDanger, false, p, func() {
					a.SessionList.ConfirmDelete = nil
					a.ClearConfirmTarget()
					for _, cid := range descendants {
						a.deleteSession(cid)
					}
					a.deleteSession(sessionID)
				})
			})
		},
	})
}

func SessionExactTime(at time.Time) string {
	return at.Local().Format("2006/01/02 15:04")
}
