// sidebar_session_dialogs.go 渲染会话重命名、删除确认弹窗及多语言相对时间格式化。
package main

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/form"
	"plume/internal/ui/theme"
)

// buildSessionRenameDialog 画对齐旧 Plume SessionMenu.tsx + Dialog.tsx 的 420px 重命名弹窗。
func (a *app) buildSessionRenameDialog(c *ui.Context, p palette) {
	st := a.sessionList.rename
	if st == nil {
		return
	}
	m := locales.In(c.Locale())
	estH := float32(196)
	if st.errText != "" {
		estH = 220
	}
	canSave := !st.saving && strings.TrimSpace(st.draft) != ""

	a.buildModalDialog(c, p, modalDialogSpec{
		backdropKey: "rename-backdrop",
		dialogKey:   "rename-dialog",
		label:       m.SessionRenameTitle(),
		width:       sessionRenameDialogW,
		estHeight:   estH,
		blockClose:  st.saving,
		onClose:     func() { a.sessionList.rename = nil },
		body: func() {
			ui.Column(c).FillWidth().Padding(20, 20, 0, 20).Children(func() {
				ui.Text(c, m.SessionRenameTitle()).FontSize(14).FontWeight(500).TextColor(p.ink)
			})
			ui.Column(c).FillWidth().Padding(16, 20, 0, 20).Children(func() {
				form.Field(c, p.core, form.FieldSpec{
					Key:   "rename-field",
					Label: m.SessionRenameFieldLabel(),
					Error: st.errText,
					Gap:   6,
				}, func() {
					prev := st.draft
					form.TextField(c, p.core, form.TextFieldSpec{
						BoxKey:      "rename-input-box",
						InputKey:    "rename-input",
						Value:       &st.draft,
						Label:       m.SessionRenameFieldLabel(),
						Placeholder: m.SessionRenamePlaceholder(),
						Height:      theme.HeightLG,
						FontSize:    theme.FontTitle,
						PadX:        theme.Space12,
						Invalid:     st.errText != "",
						Disabled:    st.saving,
						Handle:      &st.input,
						OnTextKey: func(k ui.TextKey) bool {
							if k.Mods == 0 && k.Key == ui.KeyEnter {
								a.submitSessionRename()
								return true
							}
							if k.Mods == 0 && k.Key == ui.KeyEscape && !st.saving {
								a.sessionList.rename = nil
								return true
							}
							return false
						},
					})
					if st.draft != prev && st.errText != "" {
						st.errText = ""
					}
				})
			})
			ui.Row(c).FillWidth().Padding(20).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				a.dialogActionButton(c, "rename-cancel", m.CommonCancel(), dialogToneSecondary, st.saving, p, func() {
					a.sessionList.rename = nil
				})
				a.dialogActionButton(c, "rename-save", m.CommonSave(), dialogTonePrimary, !canSave, p, func() {
					a.submitSessionRename()
				})
			})
		},
	})
}

// buildSessionDeleteDialog 画对齐旧 Plume Confirm.tsx + delete-session.tsx 的删除确认框；
// 当存在分叉/派生后续会话时提供「连后续会话一起删 (N)」第二确认按钮。
func (a *app) buildSessionDeleteDialog(c *ui.Context, p palette) {
	st := a.sessionList.confirmDelete
	if st == nil {
		return
	}
	m := locales.In(c.Locale())
	sessionID := st.sessionID
	descendants := append([]string(nil), st.descendants...)
	if len(descendants) == 0 {
		a.buildConfirmDialog(c, p, confirmDialogSpec{
			backdropKey:  "delete-backdrop",
			dialogKey:    "delete-dialog",
			width:        sessionDeleteDialogW,
			estHeight:    168,
			icon:         iconTriangleAlert,
			iconSize:     20,
			iconColor:    p.danger,
			title:        m.SessionDeleteTitle(),
			detail:       m.SessionDeleteDetail(st.title, st.messages),
			detailSize:   14,
			detailLH:     1.55,
			cancelKey:    "delete-cancel",
			confirmKey:   "delete-confirm",
			confirmLabel: m.CommonDelete(),
			confirmTone:  dialogToneDanger,
			onCancel:     func() { a.sessionList.confirmDelete = nil },
			onConfirm: func() {
				a.sessionList.confirmDelete = nil
				a.deleteSession(sessionID)
			},
		})
		return
	}
	a.buildModalDialog(c, p, modalDialogSpec{
		backdropKey: "delete-backdrop",
		dialogKey:   "delete-dialog",
		label:       m.SessionDeleteTitle(),
		width:       440,
		minWidth:    320,
		estHeight:   214,
		onClose:     func() { a.sessionList.confirmDelete = nil },
		body: func() {
			ui.Column(c).FillWidth().Padding(20, 20, 12, 20).Gap(8).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Icon(c, iconTriangleAlert).Size(20, 20).TextColor(p.danger).Shrink(0)
					ui.Text(c, m.SessionDeleteTitle()).FontSize(15).FontWeight(600).TextColor(p.ink)
				})
				ui.Text(c, m.SessionDeleteDetail(st.title, st.messages)).FontSize(13.5).LineHeight(1.55).TextColor(p.inkMuted)
				ui.Text(c, m.SessionDeleteNested(len(descendants))).FontSize(13.5).LineHeight(1.55).TextColor(p.inkMuted)
			})
			ui.Row(c).FillWidth().Padding(12, 20, 20, 20).Gap(8).AlignItems(ui.Center).Children(func() {
				a.dialogActionButton(c, "delete-cancel", m.CommonCancel(), dialogToneSecondary, false, p, func() {
					a.sessionList.confirmDelete = nil
				})
				ui.Spacer(c)
				a.dialogActionButton(c, "delete-confirm", m.SessionDeleteOnlyThis(), dialogToneSecondary, false, p, func() {
					a.sessionList.confirmDelete = nil
					a.deleteSession(sessionID)
				})
				a.dialogActionButton(c, "delete-with-children", m.SessionDeleteWithNested(len(descendants)+1), dialogToneDanger, false, p, func() {
					a.sessionList.confirmDelete = nil
					for _, cid := range descendants {
						a.deleteSession(cid)
					}
					a.deleteSession(sessionID)
				})
			})
		},
	})
}

func sessionExactTime(at time.Time) string {
	return at.Local().Format("2006/01/02 15:04")
}

// sessionAge 对齐旧 Plume relative-time.ts 的 shortRelativeTime：分钟/小时/天/个月/年，不带「前」。
func sessionAge(at, now time.Time) string {
	return sessionAgeFor(locales.In(i18n.Locale()), at, now)
}

func sessionAgeFor(m locales.Messages, at, now time.Time) string {
	minutes := int(math.Round(now.Sub(at).Minutes()))
	if minutes < 1 {
		return m.RelativeTimeJustNow()
	}
	if minutes < 60 {
		return m.RelativeTimeMinutes(minutes)
	}
	hours := int(math.Round(float64(minutes) / 60.0))
	if hours < 24 {
		return m.RelativeTimeHours(hours)
	}
	days := int(math.Round(float64(hours) / 24.0))
	if days < 30 {
		return m.RelativeTimeDays(days)
	}
	months := int(math.Round(float64(days) / 30.0))
	if months < 12 {
		return m.RelativeTimeMonths(months)
	}
	years := int(math.Round(float64(months) / 12.0))
	return m.RelativeTimeYears(years)
}
