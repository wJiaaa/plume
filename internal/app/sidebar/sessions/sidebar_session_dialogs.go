// sidebar_session_dialogs.go 渲染会话重命名、删除确认弹窗及多语言相对时间格式化。
package sessions

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildSessionRenameDialog 画对齐旧 Plume SessionMenu.tsx + Dialog.tsx 的 420px 重命名弹窗。
func (a *view) buildSessionRenameDialog() {
	c := ui.Current()
	r := theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	ui.DynamicOn(func() *state.SessionRenameState {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainSidebar)
		return a.SessionList.Rename
	}, func(st *state.SessionRenameState) {
		if st == nil {
			return
		}
		m := locales.In(c.Locale())
		draftSig := ui.NewSignal(st.Draft)
		savingFn := func() bool {
			_ = a.Signals.Watch(kit.DomainOverlays)
			return st.Saving
		}
		errFn := func() string {
			_ = a.Signals.Watch(kit.DomainOverlays)
			return st.ErrText
		}
		closeDialog := func() {
			if st.Saving {
				return
			}
			a.SessionList.Rename = nil
			a.ClearConfirmTarget()
			a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
		}

		kit.ModalDialog(kit.ModalDialogSpec{
			BackdropKey:    "rename-backdrop",
			DialogKey:      "rename-dialog",
			Label:          m.SessionRenameTitle(),
			Width:          SessionRenameDialogW,
			EstHeight:      204,
			BlockCloseFunc: func() bool { return st.Saving },
			OnClose:        closeDialog,
			Body: func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(20, 20, 0, 20)).Children(func() {
					ui.Text(func() string { return locales.In(c.Locale()).SessionRenameTitle() }).
						Style(s.FontSize(14), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
				})
				ui.Column().Style(s.Width(s.Fill), s.Padding(16, 20, 0, 20)).Children(func() {
					form.Field(form.FieldSpec{
						Key:       "rename-field",
						Label:     m.SessionRenameFieldLabel(),
						ErrorFunc: errFn,
						Gap:       6,
					}, func() {
						ui.Row().Key("rename-input-box").Style(
							s.Width(s.Fill), s.Height(theme.HeightLG), s.Padding(0, theme.Space12), s.Gap(theme.Space6),
							s.BorderWidth(1), s.Align(s.Center),
							theme.StyleOf(r, func(cur theme.Palette) s.Attr {
								saving := savingFn()
								hasErr := errFn() != ""
								border := cur.Line
								if hasErr {
									border = cur.Danger
								}
								attrs := []s.Attr{
									s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(border),
									theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
								}
								if saving {
									attrs = append(attrs, s.Opacity(0.50))
								} else if !hasErr {
									attrs = append(attrs,
										s.Hover(s.BorderColor(cur.InkFaint.Alpha(0.55))),
										s.FocusWithin(s.BorderColor(cur.InkFaint.Alpha(0.55))),
									)
								}
								return s.Of(attrs...)
							}),
						).Children(func() {
							ti := ui.TextInputBase(draftSig).Placeholder(m.SessionRenamePlaceholder()).
								OnChange(func() {
									st.Draft = draftSig.Peek()
									if st.ErrText != "" {
										st.ErrText = ""
										a.Signals.Notify(kit.DomainOverlays)
									}
								}).
								OnSubmit(func() { a.submitSessionRename() }).
								OnTextKey(func(k ui.TextKey) bool {
									if k.Mods == 0 && k.Key == ui.KeyEnter {
										a.submitSessionRename()
										return true
									}
									if k.Mods == 0 && k.Key == ui.KeyEscape && !st.Saving {
										closeDialog()
										return true
									}
									return false
								})
							ti.SetTextSelection(0, utf8.RuneCountInString(st.Draft))
							ti.Key("rename-input").Label(func() string { return locales.In(c.Locale()).SessionRenameFieldLabel() }).
								Style(s.PlaceholderColor(inkFaint), s.FontSize(theme.FontTitle), s.TextColor(ink), s.Grow(1), s.MinWidth(0)).
								Disabled(savingFn).ContextMenu(func(menu *ui.Menu) { menu.EditItems() }).
								Ref(&st.Input).AutoFocus()
						})
					})
				})
				ui.Row().Style(s.Width(s.Fill), s.Padding(20), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Spacer()
					kit.ActionButton(kit.ActionButtonSpec{
						Key:          "rename-cancel",
						LabelFunc:    func() string { return locales.In(c.Locale()).CommonCancel() },
						Tone:         kit.ActionToneSecondary,
						Size:         kit.ActionSizeXL,
						DisabledFunc: savingFn,
						OnClick:      closeDialog,
					})
					kit.ActionButton(kit.ActionButtonSpec{
						Key:       "rename-save",
						LabelFunc: func() string { return locales.In(c.Locale()).CommonSave() },
						Tone:      kit.ActionTonePrimary,
						Size:      kit.ActionSizeXL,
						DisabledFunc: func() bool {
							return savingFn() || strings.TrimSpace(draftSig.Get()) == ""
						},
						OnClick: func() { a.submitSessionRename() },
					})
				})
			},
		})
	})
}

// buildSessionDeleteDialog 画对齐旧 Plume Confirm.tsx + delete-session.tsx 的删除确认框；
// 当存在分叉/派生后续会话时提供「连后续会话一起删 (N)」第二确认按钮。
func (a *view) buildSessionDeleteDialog() {
	c := ui.Current()
	r := theme.Reader()
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	danger := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })

	ui.DynamicOn(func() *state.SessionDeleteState {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainSidebar)
		return a.SessionList.ConfirmDelete
	}, func(st *state.SessionDeleteState) {
		if st == nil {
			return
		}
		m := locales.In(c.Locale())
		sessionID := st.SessionID
		descendants := append([]string(nil), st.Descendants...)
		closeDialog := func() {
			a.SessionList.ConfirmDelete = nil
			a.ClearConfirmTarget()
			a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
		}
		if len(descendants) == 0 && !st.HasWorktree && !st.HasChatWorkspace {
			kit.ConfirmDialog(kit.ConfirmDialogSpec{
				BackdropKey:  "delete-backdrop",
				DialogKey:    "delete-dialog",
				Width:        SessionDeleteDialogW,
				EstHeight:    168,
				Icon:         icons.TriangleAlert,
				IconSize:     20,
				IconColor:    r.Peek().Danger,
				Title:        m.SessionDeleteTitle(),
				Detail:       m.SessionDeleteDetail(st.Title, st.Messages),
				DetailSize:   14,
				DetailLH:     1.55,
				CancelKey:    "delete-cancel",
				ConfirmKey:   "delete-confirm",
				ConfirmLabel: m.CommonDelete(),
				ConfirmTone:  kit.DialogToneDanger,
				OnCancel:     closeDialog,
				OnConfirm: func() {
					closeDialog()
					a.deleteSession(sessionID)
				},
			})
			return
		}
		estH := float32(214)
		if st.HasWorktree || st.HasChatWorkspace {
			estH = 290
		}
		kit.ModalDialog(kit.ModalDialogSpec{
			BackdropKey: "delete-backdrop",
			DialogKey:   "delete-dialog",
			Label:       m.SessionDeleteTitle(),
			Width:       440,
			MinWidth:    320,
			EstHeight:   estH,
			OnClose:     closeDialog,
			Body: func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(20, 20, 12, 20), s.Gap(8)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
						ui.Icon(icons.TriangleAlert).Style(s.Width(20), s.Height(20), s.TextColor(danger), s.NoShrink(true))
						ui.Text(func() string { return locales.In(c.Locale()).SessionDeleteTitle() }).
							Style(s.FontSize(15), s.FontWeight(theme.WeightSemibold), s.TextColor(ink))
					})
					ui.Text(func() string { return locales.In(c.Locale()).SessionDeleteDetail(st.Title, st.Messages) }).
						Style(s.FontSize(13.5), s.LineHeight(1.55), s.TextColor(inkMuted))
					if len(descendants) > 0 {
						ui.Text(func() string { return locales.In(c.Locale()).SessionDeleteNested(len(descendants)) }).
							Style(s.FontSize(13.5), s.LineHeight(1.55), s.TextColor(inkMuted))
					}
					if st.HasWorktree {
						buildDeleteWorktreeWarningBox(st, r, c)
					}
					if st.HasChatWorkspace {
						a.buildDeleteChatWorkspaceBox(st, r, c)
					}
				})
				ui.Row().Style(s.Width(s.Fill), s.Padding(12, 20, 20, 20), s.Gap(8), s.Align(s.Center)).Children(func() {
					kit.DialogActionButton("delete-cancel", m.CommonCancel(), kit.DialogToneSecondary, false, closeDialog)
					ui.Spacer()
					if len(descendants) == 0 {
						kit.DialogActionButton("delete-confirm", m.CommonDelete(), kit.DialogToneDanger, false, func() {
							removeWS := st.DeleteChatWorkspace
							closeDialog()
							a.deleteSessionWithOptions(sessionID, removeWS)
						})
						return
					}
					kit.DialogActionButton("delete-confirm", m.SessionDeleteOnlyThis(), kit.DialogToneSecondary, false, func() {
						removeWS := st.DeleteChatWorkspace
						closeDialog()
						a.deleteSessionWithOptions(sessionID, removeWS)
					})
					kit.DialogActionButton("delete-with-children", m.SessionDeleteWithNested(len(descendants)+1), kit.DialogToneDanger, false, func() {
						removeWS := st.DeleteChatWorkspace
						closeDialog()
						for _, cid := range descendants {
							a.deleteSessionWithOptions(cid, removeWS)
						}
						a.deleteSessionWithOptions(sessionID, removeWS)
					})
				})
			},
		})
	})
}

func (a *view) buildDeleteChatWorkspaceBox(st *state.SessionDeleteState, r ui.Reader[theme.Palette], c *ui.Context) {
	wsPath := st.ChatWorkspacePath
	removeSig := ui.NewSignal(st.DeleteChatWorkspace)
	reduced := a.ReduceMotion() || r.Peek().Reduced
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Column().Key("delete-chat-ws-box").Style(
		s.Width(s.Fill), s.Padding(10, 12), s.Gap(8), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Icon(icons.FolderOpen).Style(s.Width(13), s.Height(13), s.TextColor(inkMuted), s.NoShrink(true))
			ui.Text(fmt.Sprintf("临时工作区包含 %d 个文件", st.ChatWorkspaceFileCount)).Style(
				s.FontSize(12.5), s.FontWeight(theme.WeightMedium), s.TextColor(ink), s.Grow(1), s.MinWidth(0),
			)
			kit.MiniActionButton("delete-chat-ws-reveal", icons.ExternalLink, locales.In(c.Locale()).SettingsRevealInFinder(), func() {
				mygo.Shell.ShowItemInFolder(wsPath)
			})
		})
		ui.Text(wsPath).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(inkFaint), s.SingleLine(true))
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("同时删除临时工作区文件（默认保留）").Style(s.FontSize(12), s.TextColor(inkMuted), s.Grow(1), s.MinWidth(0))
			kit.SettingsSwitch("delete-chat-ws-toggle", "同时删除临时工作区文件", removeSig, reduced, func(on bool) {
				st.DeleteChatWorkspace = on
			})
		})
	})
}

func buildDeleteWorktreeWarningBox(st *state.SessionDeleteState, r ui.Reader[theme.Palette], c *ui.Context) {
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	danger := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })
	warning := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })
	ui.Column().Key("delete-wt-warn").Style(
		s.Width(s.Fill), s.Padding(10, 12), s.Gap(5), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RBtn),
				s.Background(cur.Danger.Alpha(theme.Lerp(0.06, 0.12, cur.DarkMix))),
				s.BorderColor(cur.Danger.Alpha(0.35)),
			)
		}),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Icon(icons.GitFork).Style(s.Width(13), s.Height(13), s.TextColor(danger), s.NoShrink(true))
			ui.Text(func() string { return locales.In(c.Locale()).WtDeleteWarnTitle(st.WorktreeBranch) }).
				Style(s.FontSize(12.5), s.FontWeight(theme.WeightMedium), s.TextColor(danger), s.Grow(1), s.MinWidth(0))
		})
		if len(st.WorktreeUncommitted) > 0 {
			ui.Text(func() string { return locales.In(c.Locale()).WtDeleteWarnUncommitted(len(st.WorktreeUncommitted)) }).
				Style(s.FontSize(12), s.TextColor(ink))
			limit := min(5, len(st.WorktreeUncommitted))
			for i := 0; i < limit; i++ {
				ui.Text("· "+st.WorktreeUncommitted[i]).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(inkMuted), s.SingleLine(true))
			}
			if extra := len(st.WorktreeUncommitted) - limit; extra > 0 {
				ui.Text(func() string { return locales.In(c.Locale()).WtDeleteWarnMore(extra) }).
					Style(s.FontSize(11.5), s.TextColor(inkFaint))
			}
		}
		if st.WorktreeUnmerged > 0 {
			ui.Text(func() string {
				return locales.In(c.Locale()).WtDeleteWarnUnmerged(st.WorktreeBranch, st.WorktreeUnmerged)
			}).
				Style(s.FontSize(12), s.LineHeight(1.4), s.TextColor(warning))
		}
	})
}

func SessionExactTime(at time.Time) string {
	return at.Local().Format("2006/01/02 15:04")
}
