// 会话重命名弹窗、删除确认弹窗与相对/绝对时间格式化。
package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"
)

// buildSessionRenameDialog 画对齐旧 Plume SessionMenu.tsx + Dialog.tsx 的 420px 重命名弹窗。
func (a *app) buildSessionRenameDialog(c *ui.Context, p palette) {
	st := a.sessionList.rename
	if st == nil {
		return
	}
	estH := float32(196)
	if st.errText != "" {
		estH = 220
	}
	canSave := !st.saving && strings.TrimSpace(st.draft) != ""

	a.buildModalDialog(c, p, modalDialogSpec{
		backdropKey: "rename-backdrop",
		dialogKey:   "rename-dialog",
		label:       "重命名会话",
		width:       sessionRenameDialogW,
		estHeight:   estH,
		blockClose:  st.saving,
		onClose:     func() { a.sessionList.rename = nil },
		body: func() {
			ui.Column(c).FillWidth().Padding(20, 20, 0, 20).Children(func() {
				ui.Text(c, "重命名会话").FontSize(14).FontWeight(500).TextColor(p.ink)
			})
			ui.Column(c).FillWidth().Padding(16, 20, 0, 20).Gap(6).Children(func() {
				ui.Text(c, "会话标题").FontSize(13).FontWeight(500).TextColor(p.ink)
				field := ui.Row(c.Key("rename-input-box")).FillWidth().Height(34).Padding(0, 12).Radius(p.rBtn).AlignItems(ui.Center)
				borderCol := p.lineFloat
				if st.errText != "" {
					borderCol = p.danger
				} else if st.input.Focused(c) || field.Hovered() {
					borderCol = p.inkFaint.Alpha(0.55)
				}
				p.hoverWith(field.Border(1, borderCol), motion.FieldFocus()).Children(func() {
					prev := st.draft
					in := ui.TextInputBase(c.Key("rename-input"), &st.draft).
						Label("会话标题").Placeholder("输入会话标题").PlaceholderColor(p.inkFaint).
						FontSize(14).TextColor(p.ink).Grow(1).MinWidth(0).
						Disabled(st.saving).Bind(&st.input)
					in.OnTextKey(func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEnter {
							a.submitSessionRename()
							return true
						}
						if k.Mods == 0 && k.Key == ui.KeyEscape && !st.saving {
							a.sessionList.rename = nil
							return true
						}
						return false
					})
					if st.draft != prev && st.errText != "" {
						st.errText = ""
					}
				})
				if st.errText != "" {
					ui.Text(c, st.errText).FontSize(12).TextColor(p.danger)
				}
			})
			ui.Row(c).FillWidth().Padding(20).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				a.dialogActionButton(c, "rename-cancel", "取消", dialogToneSecondary, st.saving, p, func() {
					a.sessionList.rename = nil
				})
				a.dialogActionButton(c, "rename-save", "保存", dialogTonePrimary, !canSave, p, func() {
					a.submitSessionRename()
				})
			})
		},
	})
}

// buildSessionDeleteDialog 画对齐旧 Plume Confirm.tsx + delete-session.tsx 的 400px 删除确认框。
func (a *app) buildSessionDeleteDialog(c *ui.Context, p palette) {
	st := a.sessionList.confirmDelete
	if st == nil {
		return
	}
	sessionID := st.sessionID
	a.buildConfirmDialog(c, p, confirmDialogSpec{
		backdropKey:  "delete-backdrop",
		dialogKey:    "delete-dialog",
		width:        sessionDeleteDialogW,
		estHeight:    168,
		icon:         iconTriangleAlert,
		iconSize:     20,
		iconColor:    p.danger,
		title:        "删除这个会话？",
		detail:       fmt.Sprintf("「%s」的 %d 条消息会被永久删除，拿不回来。", st.title, st.messages),
		detailSize:   14,
		detailLH:     1.55,
		cancelKey:    "delete-cancel",
		confirmKey:   "delete-confirm",
		confirmLabel: "删除",
		confirmTone:  dialogToneDanger,
		onCancel:     func() { a.sessionList.confirmDelete = nil },
		onConfirm: func() {
			a.sessionList.confirmDelete = nil
			a.deleteSession(sessionID)
		},
	})
}

func sessionExactTime(at time.Time) string {
	return at.Local().Format("2006/01/02 15:04")
}

// sessionAge 对齐旧 Plume relative-time.ts 的 shortRelativeTime：分钟/小时/天/个月/年，不带「前」。
func sessionAge(at, now time.Time) string {
	minutes := int(math.Round(now.Sub(at).Minutes()))
	if minutes < 1 {
		return "刚刚"
	}
	if minutes < 60 {
		return fmt.Sprintf("%d 分钟", minutes)
	}
	hours := int(math.Round(float64(minutes) / 60.0))
	if hours < 24 {
		return fmt.Sprintf("%d 小时", hours)
	}
	days := int(math.Round(float64(hours) / 24.0))
	if days < 30 {
		return fmt.Sprintf("%d 天", days)
	}
	months := int(math.Round(float64(days) / 30.0))
	if months < 12 {
		return fmt.Sprintf("%d 个月", months)
	}
	years := int(math.Round(float64(months) / 12.0))
	return fmt.Sprintf("%d 年", years)
}
