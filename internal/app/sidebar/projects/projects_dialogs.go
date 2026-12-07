// projects_dialogs.go 渲染项目目录管理、移除项目、新建多目录项目弹窗及路径缩短辅助。
package projects

import (
	"fmt"
	"path/filepath"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildProjectFoldersDialog 画管理项目多源目录弹窗：设为主目录、移除额外目录、添加源目录。
func (a *view) buildProjectFoldersDialog(p theme.Palette) {
	ui.DynamicOn(func() string {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Workspace.ProjectFoldersModal
	}, func(modalID string) {
		if modalID == "" {
			return
		}
		proj, _ := a.FindProject(modalID)
		if proj == nil {
			a.Workspace.ProjectFoldersModal = ""
			return
		}
		m := locales.In(ui.Current().Locale())
		projID := proj.ID
		nameSig := ui.NewSignal(a.Workspace.ProjectEditName)
		closeDialog := func() {
			a.Workspace.ProjectFoldersModal = ""
			a.Workspace.ProjectEditName = ""
			a.Signals.Notify(kit.DomainOverlays)
		}

		kit.ModalDialog(p, kit.ModalDialogSpec{
			BackdropKey: "pfolders-backdrop",
			DialogKey:   "pfolders-dialog",
			Label:       m.ProjectFoldersModalLabel(),
			Width:       480,
			MinWidth:    320,
			EstHeight:   min(float32(420), float32(180+len(proj.Folders)*46)),
			OnClose:     closeDialog,
			Body: func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(20, 20, 12, 20), s.Gap(8)).Children(func() {
					ui.Text(func() string {
						_ = a.Signals.Watch(kit.DomainSidebar)
						if cur, _ := a.FindProject(projID); cur != nil {
							return m.ProjectFoldersModalTitle(cur.Name)
						}
						return m.ProjectFoldersModalTitle(proj.Name)
					}).Style(s.FontSize(14), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
					ui.Text(m.ProjectFoldersModalDesc()).Style(s.FontSize(12.5), s.LineHeight(1.5), s.TextColor(p.InkMuted))
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
						box, _ := form.TextField(p, form.TextFieldSpec{
							InputKey:    "pedit-name-in",
							Value:       nameSig,
							Ref:         &a.Workspace.ProjectEditInput,
							Label:       m.ProjectEditNameLabel(),
							Placeholder: m.ProjectEditNameLabel(),
							Height:      30,
							FontSize:    13,
							OnChange:    func(v string) { a.Workspace.ProjectEditName = v },
							OnTextKey: func(k ui.TextKey) bool {
								if k.Mods == 0 && k.Key == ui.KeyEnter {
									a.renameProject(projID, a.Workspace.ProjectEditName)
									return true
								}
								return false
							},
						})
						box.Style(s.Grow(1), s.MinWidth(0))
						kit.DialogActionButton("pedit-save-name", m.ProjectEditSave(), kit.DialogToneSecondary, false, p, func() {
							a.renameProject(projID, a.Workspace.ProjectEditName)
						})
					})
				})
				anim.NativeScroll(p, "pfolders-scroll", nil, anim.NativeScrollOptions{
					MaxHeight:   240,
					Reduced:     a.ReduceMotion(),
					TopInset:    4,
					BottomInset: 4,
				}, func() {
					ui.Dynamic(func() {
						_ = a.Signals.Watch(kit.DomainSidebar)
						cur, _ := a.FindProject(projID)
						if cur == nil {
							return
						}
						primary := cur.Path
						folders := append([]string(nil), cur.Folders...)
						ui.Column().Style(s.Width(s.Fill), s.Padding(0, 20), s.Gap(6)).Children(func() {
							for i, dir := range folders {
								d := dir
								isPrimary := filepath.Clean(d) == filepath.Clean(primary)
								ui.Row().Key(fmt.Sprintf("pfolder-row-%d", i)).Style(
									s.Width(s.Fill), s.Padding(8, 10), s.Gap(8),
									s.Radius(p.RBtn), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Align(s.Center),
								).Children(func() {
									ui.Icon(icons.FolderOpen).Style(s.Width(14), s.Height(14), s.TextColor(p.InkMuted), s.NoShrink(true))
									ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
										ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
											ui.Text(filepath.Base(d)).Style(s.FontSize(13), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink), s.SingleLine(true))
											if isPrimary {
												ui.Text(m.ProjectFoldersPrimaryBadge()).Style(
													s.FontSize(11), s.FontWeight(theme.WeightMedium), s.TextColor(p.Accent),
													s.Padding(1, 5), s.Radius(p.RXS), s.Background(p.AccentDim), s.SingleLine(true),
												)
											}
										})
										ui.Text(kit.ShortenHomePath(d)).Style(s.FontSize(11.5), s.TextColor(p.InkFaint), s.SingleLine(true))
									})
									if !isPrimary {
										kit.ActionButton(p, kit.ActionButtonSpec{
											Key:     fmt.Sprintf("pfolder-pri-%d", i),
											Label:   m.ProjectFoldersSetPrimary(),
											Tone:    kit.ActionToneGhost,
											Size:    kit.ActionSizeSM,
											OnClick: func() { a.setPrimaryFolder(projID, d) },
										})
									}
									if len(folders) > 1 {
										kit.IconButton(p, kit.IconButtonSpec{
											Key:      fmt.Sprintf("pfolder-rm-%d", i),
											Icon:     icons.Close,
											Label:    m.ProjectFoldersRemoveLabel(filepath.Base(d)),
											Tooltip:  m.ProjectFoldersRemoveTooltip(),
											Size:     24,
											IconSize: 12,
											Radius:   p.RSM,
											Tone:     kit.IconToneDangerHover,
											OnClick:  func() { a.removeFolderFromProject(projID, d) },
										})
									}
								})
							}
						})
					})
				})
				ui.Row().Style(s.Width(s.Fill), s.Padding(16, 20, 20, 20), s.Gap(8), s.Align(s.Center)).Children(func() {
					kit.DialogActionButton("pfolders-add", m.ProjectMenuAddFolder(), kit.DialogToneSecondary, false, p, func() {
						a.addFolderToProjectFromDialog(projID)
					})
					ui.Spacer()
					kit.DialogActionButton("pfolders-done", m.CommonDone(), kit.DialogTonePrimary, false, p, func() {
						a.renameProject(projID, a.Workspace.ProjectEditName)
						closeDialog()
					})
				})
			},
		})
	})
}

// buildProjectRemoveDialog 画移除项目确认框（仅从 Plume 列表移除，不删本地磁盘文件）。
func (a *view) buildProjectRemoveDialog(p theme.Palette) {
	ui.DynamicOn(func() *state.ProjectRemoveState {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Workspace.ProjectRemoveConfirm
	}, func(st *state.ProjectRemoveState) {
		if st == nil {
			return
		}
		m := locales.In(ui.Current().Locale())
		pid := st.ProjectID
		closeDialog := func() {
			a.Workspace.ProjectRemoveConfirm = nil
			a.Signals.Notify(kit.DomainOverlays)
		}
		kit.ConfirmDialog(p, kit.ConfirmDialogSpec{
			BackdropKey:  "premove-backdrop",
			DialogKey:    "premove-dialog",
			Label:        m.ProjectRemoveDialogLabel(),
			Width:        400,
			EstHeight:    176,
			Title:        m.ProjectRemoveDialogTitle(st.Name),
			Detail:       m.ProjectRemoveDialogDetail(),
			CancelKey:    "premove-cancel",
			ConfirmKey:   "premove-confirm",
			ConfirmLabel: m.CommonRemove(),
			ConfirmTone:  kit.DialogToneDanger,
			OnCancel:     closeDialog,
			OnConfirm: func() {
				closeDialog()
				a.removeProject(pid)
			},
		})
	})
}

// buildProjectCreateDialog 画对齐旧 Plume ProjectDialog.tsx（新建模式）的 520px 对话框：
// 名称字段、「源文件夹」卡片（每行文件夹名，悬停给完整路径；第一个是主文件夹，其余悬停出「设为主文件夹」），底部取消与创建。
func (a *view) buildProjectCreateDialog(p theme.Palette) {
	ui.DynamicOn(func() *state.ProjectCreateState {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Workspace.ProjectCreate
	}, func(st *state.ProjectCreateState) {
		if st == nil {
			return
		}
		c := ui.Current()
		m := locales.In(c.Locale())
		winH := c.Size().Peek().Height
		reduced := a.ReduceMotion() || p.Reduced
		nameSig := ui.NewSignal(st.Name)
		closeDialog := func() {
			a.Workspace.ProjectCreate = nil
			a.Signals.Notify(kit.DomainOverlays)
		}

		kit.ModalDialog(p, kit.ModalDialogSpec{
			BackdropKey: "pcreate-backdrop",
			DialogKey:   "pcreate-dialog",
			Label:       m.ProjectCreateTitle(),
			Width:       520,
			EstHeight:   float32(300 + len(st.Folders)*44),
			OnClose:     closeDialog,
			Body: func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(20, 20, 0, 20)).Children(func() {
					ui.Text(m.ProjectCreateTitle()).Style(s.FontSize(14), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
				})
				anim.NativeScroll(p, "pcreate-scroll", nil, anim.NativeScrollOptions{
					MaxHeight:   min(float32(420), max(float32(220), winH*0.5)),
					Reduced:     reduced,
					TopInset:    4,
					BottomInset: 4,
				}, func() {
					ui.Column().Style(s.Width(s.Fill), s.Padding(16, 20, 4, 20)).Children(func() {
						form.TextField(p, form.TextFieldSpec{
							BoxKey:      "pcreate-name-field",
							InputKey:    "pcreate-name",
							Value:       nameSig,
							Ref:         &st.NameInput,
							PrefixIcon:  icons.Folder,
							Label:       m.ProjectCreateNamePlaceholder(),
							Placeholder: m.ProjectCreateNamePlaceholder(),
							Height:      34,
							FontSize:    14,
							PadX:        16,
							CardBg:      true,
							AutoFocus:   true,
							OnChange:    func(v string) { st.Name = v },
							// 名称往往是按「创建」前最后碰的东西，回车直接创建。
							OnTextKey: func(k ui.TextKey) bool {
								if k.Mods == 0 && k.Key == ui.KeyEnter {
									a.submitProjectCreate()
									return true
								}
								if k.Mods == 0 && k.Key == ui.KeyEscape {
									closeDialog()
									return true
								}
								return false
							},
						})

						ui.Dynamic(func() {
							_ = a.Signals.Watch(kit.DomainOverlays)
							ui.Row().Style(s.Width(s.Fill), s.Padding(20, 0, 8, 0), s.Align(s.Center)).Children(func() {
								ui.Text(m.ProjectCreateSourceFolders()).Style(s.FontSize(14), s.TextColor(p.Ink), s.SingleLine(true))
								ui.Spacer()
								if len(st.Folders) > 0 {
									ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
										ui.Icon(icons.Monitor).Style(s.Width(13), s.Height(13), s.TextColor(p.InkFaint), s.NoShrink(true))
										ui.Text(m.ProjectCreateThisComputer()).Style(s.FontSize(13), s.TextColor(p.InkFaint), s.SingleLine(true))
									})
								}
							})

							ui.Column().Key("pcreate-folders").Style(
								s.Width(s.Fill), s.Radius(16), s.Background(p.Card), s.Overflow(s.Clip),
							).Children(func() {
								if len(st.Folders) == 0 {
									ui.Column().Style(s.Width(s.Fill), s.Padding(28, 16), s.Gap(12), s.Align(s.Center)).Children(func() {
										ui.Text(m.ProjectCreateAddFolderTitle()).Style(s.FontSize(14), s.TextColor(p.InkMuted), s.SingleLine(true))
										kit.ActionButton(p, kit.ActionButtonSpec{
											Key:      "pcreate-add-first",
											Label:    m.CommonAdd(),
											Icon:     icons.FolderPlus,
											IconSize: 14,
											Tone:     kit.ActionToneSecondary,
											Size:     kit.ActionSizeXL,
											OnClick:  a.pickProjectCreateFolder,
										})
									})
									return
								}
								for index, folder := range st.Folders {
									a.buildProjectCreateFolderRow(p, st, index, folder, reduced)
								}
								addRow := ui.ButtonBase().Key("pcreate-add-folder").Style(
									s.Width(s.Fill), s.Height(44), s.Padding(0, 16), s.Cursor(s.CursorPointer),
									s.Background(s.Transparent), s.TextColor(p.InkMuted),
									s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)),
									theme.HoverAttr(p.Animating),
								).Label(m.ProjectCreateAddFolderButton())
								addRow.Children(func() {
									ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
										ui.Icon(icons.FolderPlus).Style(s.Width(15), s.Height(15), s.NoShrink(true))
										ui.Text(m.ProjectCreateAddFolderButton()).Style(s.FontSize(14), s.SingleLine(true))
									})
								})
								addRow.OnClick(a.pickProjectCreateFolder)
							})
						})
					})
				})
				ui.Dynamic(func() {
					_ = a.Signals.Watch(kit.DomainOverlays)
					ui.Row().Style(s.Width(s.Fill), s.Padding(20), s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Spacer()
						kit.DialogActionButton("pcreate-cancel", m.CommonCancel(), kit.DialogToneSecondary, false, p, closeDialog)
						kit.DialogActionButton("pcreate-submit", m.ProjectCreateTitle(), kit.DialogTonePrimary, len(st.Folders) == 0, p, a.submitProjectCreate)
					})
				})
			},
		})
	})
}

// buildProjectCreateFolderRow 画源文件夹卡片里的一行：行上只写文件夹名，完整路径放悬停提示里，
// 一行绝对路径要读过一长串前缀才看到不同的那一段。「设为主文件夹」只在悬停时显出，但一直占位，露出来时行不挪。
func (a *view) buildProjectCreateFolderRow(p theme.Palette, st *state.ProjectCreateState, index int, folder string, reduced bool) {
	m := locales.In(ui.Current().Locale())
	name := filepath.Base(folder)
	rowHovered := ui.NewSignal(false)
	row := ui.Row().Key("pcreate-folder-"+folder).Style(
		s.Width(s.Fill), s.Height(44), s.Padding(0, 16), s.Gap(10), s.Align(s.Center),
	).Tooltip(folder)
	row.OnHover(func(in bool) { rowHovered.Set(in) })
	row.Children(func() {
		ui.Icon(icons.Folder).Style(s.Width(15), s.Height(15), s.TextColor(p.InkMuted), s.NoShrink(true))
		ui.Text(name).Style(s.FontSize(14), s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		if index == 0 {
			ui.Text(m.ProjectCreatePrimaryBadge()).Style(
				s.FontSize(12), s.TextColor(p.InkFaint), s.SingleLine(true), s.Padding(0, 6), s.NoShrink(true),
			).Tooltip(m.ProjectCreatePrimaryTooltip())
		} else {
			alpha := anim.AnimateToOrJump(func() float32 {
				if rowHovered.Get() {
					return 1
				}
				return 0
			}, anim.HoverFadeAnimation(), func() bool { return reduced })
			reveal := ui.Box().Key("pcreate-make-main-wrap-"+folder).Style(
				s.NoShrink(true), ui.LiveOpacity(alpha),
			).IgnoreInput(func() bool { return !rowHovered.Get() })
			reveal.Children(func() {
				kit.ActionButton(p, kit.ActionButtonSpec{
					Key:     "pcreate-make-main-" + folder,
					Label:   m.ProjectCreateSetPrimary(),
					Tooltip: m.ProjectCreateSetPrimaryTooltip(name),
					Tone:    kit.ActionToneGhost,
					Size:    kit.ActionSizeXS,
					OnClick: func() {
						rest := slices.DeleteFunc(slices.Clone(st.Folders), func(entry string) bool { return entry == folder })
						st.Folders = append([]string{folder}, rest...)
						a.Signals.Notify(kit.DomainOverlays)
					},
				})
			})
		}
		kit.SidebarSmallIconButton("pcreate-remove-"+folder, m.ProjectCreateRemoveFolderLabel(name), m.ProjectCreateRemoveFolderTooltip(), icons.Close, false, p, func() {
			st.Folders = slices.DeleteFunc(slices.Clone(st.Folders), func(entry string) bool { return entry == folder })
			a.Signals.Notify(kit.DomainOverlays)
		}, nil)
	})
}
