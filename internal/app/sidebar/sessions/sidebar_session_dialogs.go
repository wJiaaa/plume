// sidebar_session_dialogs.go 渲染会话重命名、删除确认弹窗及多语言相对时间格式化。
package sessions

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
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
	if len(descendants) == 0 && !st.HasWorktree && !st.HasChatWorkspace {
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
	estH := float32(214)
	if st.HasWorktree || st.HasChatWorkspace {
		estH = 290
	}
	kit.ModalDialog(c, p, kit.ModalDialogSpec{
		BackdropKey: "delete-backdrop",
		DialogKey:   "delete-dialog",
		Label:       m.SessionDeleteTitle(),
		Width:       440,
		MinWidth:    320,
		EstHeight:   estH,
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
				if len(descendants) > 0 {
					ui.Text(c, m.SessionDeleteNested(len(descendants))).FontSize(13.5).LineHeight(1.55).TextColor(p.InkMuted)
				}
				if st.HasWorktree {
					buildDeleteWorktreeWarningBox(c, st, p, m)
				}
				if st.HasChatWorkspace {
					a.buildDeleteChatWorkspaceBox(c, st, p, m)
				}
			})
			ui.Row(c).FillWidth().Padding(12, 20, 20, 20).Gap(8).AlignItems(ui.Center).Children(func() {
				kit.DialogActionButton(c, "delete-cancel", m.CommonCancel(), kit.DialogToneSecondary, false, p, func() {
					a.SessionList.ConfirmDelete = nil
					a.ClearConfirmTarget()
				})
				ui.Spacer(c)
				removeWS := st.DeleteChatWorkspace
				if len(descendants) == 0 {
					kit.DialogActionButton(c, "delete-confirm", m.CommonDelete(), kit.DialogToneDanger, false, p, func() {
						a.SessionList.ConfirmDelete = nil
						a.ClearConfirmTarget()
						a.deleteSessionWithOptions(sessionID, removeWS)
					})
					return
				}
				kit.DialogActionButton(c, "delete-confirm", m.SessionDeleteOnlyThis(), kit.DialogToneSecondary, false, p, func() {
					a.SessionList.ConfirmDelete = nil
					a.ClearConfirmTarget()
					a.deleteSessionWithOptions(sessionID, removeWS)
				})
				kit.DialogActionButton(c, "delete-with-children", m.SessionDeleteWithNested(len(descendants)+1), kit.DialogToneDanger, false, p, func() {
					a.SessionList.ConfirmDelete = nil
					a.ClearConfirmTarget()
					for _, cid := range descendants {
						a.deleteSessionWithOptions(cid, removeWS)
					}
					a.deleteSessionWithOptions(sessionID, removeWS)
				})
			})
		},
	})
}

func (a *view) buildDeleteChatWorkspaceBox(c *ui.Context, st *state.SessionDeleteState, p theme.Palette, m locales.Messages) {
	wsPath := st.ChatWorkspacePath
	ui.Column(c.Key("delete-chat-ws-box")).FillWidth().Padding(10, 12).Gap(8).Radius(p.RBtn).
		Background(p.Card).Border(1, p.LineSoft).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Icon(c, icons.FolderOpen).Size(13, 13).TextColor(p.InkMuted).Shrink(0)
			ui.Text(c, fmt.Sprintf("临时工作区包含 %d 个文件", st.ChatWorkspaceFileCount)).
				FontSize(12.5).FontWeight(500).TextColor(p.Ink).Grow(1).MinWidth(0)
			kit.MiniActionButton(c, "delete-chat-ws-reveal", icons.ExternalLink, m.SettingsRevealInFinder(), p, func() {
				mygo.Shell.ShowItemInFolder(wsPath)
			})
		})
		ui.Text(c, wsPath).Font("monospace").FontSize(11).TextColor(p.InkFaint).SingleLine()
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "同时删除临时工作区文件（默认保留）").FontSize(12).TextColor(p.InkMuted).Grow(1).MinWidth(0)
			kit.SettingsSwitch(c, "delete-chat-ws-toggle", "同时删除临时工作区文件", st.DeleteChatWorkspace, a.ReduceMotion(c), p, func(on bool) {
				st.DeleteChatWorkspace = on
			})
		})
	})
}

func buildDeleteWorktreeWarningBox(c *ui.Context, st *state.SessionDeleteState, p theme.Palette, m locales.Messages) {
	warnBg := p.Danger.Alpha(theme.Lerp(0.06, 0.12, p.DarkMix))
	ui.Column(c.Key("delete-wt-warn")).FillWidth().Padding(10, 12).Gap(5).Radius(p.RBtn).
		Background(warnBg).Border(1, p.Danger.Alpha(0.35)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Icon(c, icons.GitFork).Size(13, 13).TextColor(p.Danger).Shrink(0)
			ui.Text(c, m.WtDeleteWarnTitle(st.WorktreeBranch)).FontSize(12.5).FontWeight(500).TextColor(p.Danger).Grow(1).MinWidth(0)
		})
		if len(st.WorktreeUncommitted) > 0 {
			ui.Text(c, m.WtDeleteWarnUncommitted(len(st.WorktreeUncommitted))).FontSize(12).TextColor(p.Ink)
			limit := min(5, len(st.WorktreeUncommitted))
			for i := 0; i < limit; i++ {
				ui.Text(c, "· "+st.WorktreeUncommitted[i]).Font("monospace").FontSize(11.5).TextColor(p.InkMuted).SingleLine()
			}
			if extra := len(st.WorktreeUncommitted) - limit; extra > 0 {
				ui.Text(c, m.WtDeleteWarnMore(extra)).FontSize(11.5).TextColor(p.InkFaint)
			}
		}
		if st.WorktreeUnmerged > 0 {
			ui.Text(c, m.WtDeleteWarnUnmerged(st.WorktreeBranch, st.WorktreeUnmerged)).FontSize(12).LineHeight(1.4).TextColor(p.Warning)
		}
	})
}

func SessionExactTime(at time.Time) string {
	return at.Local().Format("2006/01/02 15:04")
}
