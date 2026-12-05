// projects_dialogs.go 渲染项目目录管理、移除项目、新建多目录项目弹窗及路径缩短辅助。
package projects

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/egoist/mygo"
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
func (a *view) buildProjectFoldersDialog(c *ui.Context, p theme.Palette) {
	if a.Workspace.ProjectFoldersModal == "" {
		return
	}
	proj, _ := a.FindProject(a.Workspace.ProjectFoldersModal)
	if proj == nil {
		a.Workspace.ProjectFoldersModal = ""
		return
	}
	m := locales.In(c.Locale())
	projID := proj.ID
	projName := proj.Name
	primary := proj.Path
	folders := append([]string(nil), proj.Folders...)

	kit.ModalDialog(c, p, kit.ModalDialogSpec{
		BackdropKey: "pfolders-backdrop",
		DialogKey:   "pfolders-dialog",
		Label:       m.ProjectFoldersModalLabel(),
		Width:       480,
		MinWidth:    320,
		EstHeight:   min(float32(420), float32(180+len(folders)*46)),
		OnClose: func() {
			a.Workspace.ProjectFoldersModal = ""
			a.Workspace.ProjectEditName = ""
		},
		Body: func() {
			ui.Column(c).FillWidth().Padding(20, 20, 12, 20).Gap(8).Children(func() {
				ui.Text(c, m.ProjectFoldersModalTitle(projName)).FontSize(14).FontWeight(500).TextColor(p.Ink)
				ui.Text(c, m.ProjectFoldersModalDesc()).
					FontSize(12.5).LineHeight(1.5).TextColor(p.InkMuted)
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					box, _ := form.TextField(c, p, form.TextFieldSpec{
						InputKey:    "pedit-name-in",
						Value:       &a.Workspace.ProjectEditName,
						Handle:      &a.Workspace.ProjectEditInput,
						Label:       m.ProjectEditNameLabel(),
						Placeholder: m.ProjectEditNameLabel(),
						Height:      30,
						FontSize:    13,
						OnTextKey: func(k ui.TextKey) bool {
							if k.Mods == 0 && k.Key == ui.KeyEnter {
								a.renameProject(projID, a.Workspace.ProjectEditName)
								return true
							}
							return false
						},
					})
					box.Grow(1).MinWidth(0)
					kit.DialogActionButton(c, "pedit-save-name", m.ProjectEditSave(), kit.DialogToneSecondary, false, p, func() {
						a.renameProject(projID, a.Workspace.ProjectEditName)
					})
				})
			})
			anim.NativeScroll(c, p, "pfolders-scroll", nil, anim.NativeScrollOptions{
				MaxHeight:   240,
				Reduced:     a.ReduceMotion(c),
				TopInset:    4,
				BottomInset: 4,
			}, func() {
				ui.Column(c).FillWidth().Padding(0, 20).Gap(6).Children(func() {
					for i, dir := range folders {
						d := dir
						isPrimary := filepath.Clean(d) == filepath.Clean(primary)
						ui.Row(c.Key(fmt.Sprintf("pfolder-row-%d", i))).FillWidth().Padding(8, 10).Gap(8).
							Radius(p.RBtn).Background(p.Card).Border(1, p.LineSoft).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, icons.FolderOpen).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
									ui.Text(c, filepath.Base(d)).FontSize(13).FontWeight(500).TextColor(p.Ink).SingleLine()
									if isPrimary {
										ui.Text(c, m.ProjectFoldersPrimaryBadge()).FontSize(11).FontWeight(500).TextColor(p.Accent).
											Padding(1, 5).Radius(p.RXS).Background(p.AccentDim).SingleLine()
									}
								})
								ui.Text(c, kit.ShortenHomePath(d)).FontSize(11.5).TextColor(p.InkFaint).SingleLine()
							})
							if !isPrimary {
								kit.ActionButton(c, p, kit.ActionButtonSpec{
									Key:     fmt.Sprintf("pfolder-pri-%d", i),
									Label:   m.ProjectFoldersSetPrimary(),
									Tone:    kit.ActionToneGhost,
									Size:    kit.ActionSizeSM,
									OnClick: func() { a.setPrimaryFolder(projID, d) },
								})
							}
							if len(folders) > 1 {
								kit.IconButton(c, p, kit.IconButtonSpec{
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
			ui.Row(c).FillWidth().Padding(16, 20, 20, 20).Gap(8).AlignItems(ui.Center).Children(func() {
				kit.DialogActionButton(c, "pfolders-add", m.ProjectMenuAddFolder(), kit.DialogToneSecondary, false, p, func() {
					a.addFolderToProjectFromDialog(projID)
				})
				ui.Spacer(c)
				kit.DialogActionButton(c, "pfolders-done", m.CommonDone(), kit.DialogTonePrimary, false, p, func() {
					a.renameProject(projID, a.Workspace.ProjectEditName)
					a.Workspace.ProjectFoldersModal = ""
					a.Workspace.ProjectEditName = ""
				})
			})
		},
	})
}

// buildProjectRemoveDialog 画移除项目确认框（仅从 Plume 列表移除，不删本地磁盘文件）。
func (a *view) buildProjectRemoveDialog(c *ui.Context, p theme.Palette) {
	st := a.Workspace.ProjectRemoveConfirm
	if st == nil {
		return
	}
	m := locales.In(c.Locale())
	pid := st.ProjectID
	kit.ConfirmDialog(c, p, kit.ConfirmDialogSpec{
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
		OnCancel:     func() { a.Workspace.ProjectRemoveConfirm = nil },
		OnConfirm: func() {
			a.Workspace.ProjectRemoveConfirm = nil
			a.removeProject(pid)
		},
	})
}

// openProjectCreateDialog 打开「创建项目」对话框（对齐旧 Plume ProjectList.tsx 的 setCreating(true)）。
func (a *view) openProjectCreateDialog() {
	a.CloseTransientPopovers()
	state := &state.ProjectCreateState{}
	a.Workspace.ProjectCreate = state
	state.NameInput.Focus()
}

// pickProjectCreateFolder 调系统目录选择框，把选中的目录追加进草稿（已在列表里的不重复加）。
func (a *view) pickProjectCreateFolder() {
	dlg := a.Host.OpenDirDialog
	if dlg == nil {
		return
	}
	state := a.Workspace.ProjectCreate
	update := a.RT.Dispatch
	go func() {
		paths, err := dlg(mygo.OpenDialogOptions{
			Title:     locales.ProjectCreateAddFolderTitle(),
			Directory: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		picked := filepath.Clean(paths[0])
		update(func() {
			// 选择框开着时对话框可能已经关了或换了一份草稿。
			if a.Workspace.ProjectCreate != state || slices.Contains(state.Folders, picked) {
				return
			}
			state.Folders = append(state.Folders, picked)
		})
	}()
}

func (a *view) submitProjectCreate() {
	state := a.Workspace.ProjectCreate
	if state == nil || len(state.Folders) == 0 {
		return
	}
	if a.createProject(state.Name, state.Folders) != nil {
		a.Workspace.ProjectCreate = nil
	}
}

// buildProjectCreateDialog 画对齐旧 Plume ProjectDialog.tsx（新建模式）的 520px 对话框：
// 名称字段、「源文件夹」卡片（每行文件夹名，悬停给完整路径；第一个是主文件夹，其余悬停出「设为主文件夹」），底部取消与创建。
func (a *view) buildProjectCreateDialog(c *ui.Context, p theme.Palette) {
	state := a.Workspace.ProjectCreate
	if state == nil {
		return
	}
	m := locales.In(c.Locale())
	_, winH := c.Size()
	reduced := a.ReduceMotion(c)
	closeDialog := func() { a.Workspace.ProjectCreate = nil }

	kit.ModalDialog(c, p, kit.ModalDialogSpec{
		BackdropKey: "pcreate-backdrop",
		DialogKey:   "pcreate-dialog",
		Label:       m.ProjectCreateTitle(),
		Width:       520,
		EstHeight:   float32(300 + len(state.Folders)*44),
		OnClose:     closeDialog,
		Body: func() {
			ui.Column(c).FillWidth().Padding(20, 20, 0, 20).Children(func() {
				ui.Text(c, m.ProjectCreateTitle()).FontSize(14).FontWeight(500).TextColor(p.Ink)
			})
			anim.NativeScroll(c, p, "pcreate-scroll", nil, anim.NativeScrollOptions{
				MaxHeight:   min(float32(420), winH*0.5),
				Reduced:     a.ReduceMotion(c),
				TopInset:    4,
				BottomInset: 4,
			}, func() {
				ui.Column(c).FillWidth().Padding(16, 20, 4, 20).Children(func() {
					form.TextField(c, p, form.TextFieldSpec{
						BoxKey:      "pcreate-name-field",
						InputKey:    "pcreate-name",
						Value:       &state.Name,
						Handle:      &state.NameInput,
						PrefixIcon:  icons.Folder,
						Label:       m.ProjectCreateNamePlaceholder(),
						Placeholder: m.ProjectCreateNamePlaceholder(),
						Height:      34,
						FontSize:    14,
						PadX:        16,
						CardBg:      true,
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

					ui.Row(c).FillWidth().Padding(20, 0, 8, 0).AlignItems(ui.Center).Children(func() {
						ui.Text(c, m.ProjectCreateSourceFolders()).FontSize(14).TextColor(p.Ink).SingleLine()
						ui.Spacer(c)
						if len(state.Folders) > 0 {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, icons.Monitor).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
								ui.Text(c, m.ProjectCreateThisComputer()).FontSize(13).TextColor(p.InkFaint).SingleLine()
							})
						}
					})

					ui.Column(c.Key("pcreate-folders")).FillWidth().Radius(16).Background(p.Card).Clip().Children(func() {
						if len(state.Folders) == 0 {
							ui.Column(c).FillWidth().Padding(28, 16).Gap(12).AlignItems(ui.Center).Children(func() {
								ui.Text(c, m.ProjectCreateAddFolderTitle()).FontSize(14).TextColor(p.InkMuted).SingleLine()
								kit.ActionButton(c, p, kit.ActionButtonSpec{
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
						for index, folder := range state.Folders {
							a.buildProjectCreateFolderRow(c, p, state, index, folder, reduced)
						}
						addRow := ui.ButtonBase(c.Key("pcreate-add-folder")).FillWidth().Height(44).Padding(0, 16).
							Cursor(ui.CursorPointer).Label(m.ProjectCreateAddFolderButton())
						addForeground := p.InkMuted
						addBackground := ui.Transparent
						if addRow.Hovered() {
							addForeground = p.Ink
							addBackground = p.CardHover
						}
						p.Hover(addRow.Background(addBackground)).Children(func() {
							ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, icons.FolderPlus).Size(15, 15).TextColor(addForeground).Shrink(0)
								ui.Text(c, m.ProjectCreateAddFolderButton()).FontSize(14).TextColor(addForeground).SingleLine()
							})
						})
						addRow.OnClick(a.pickProjectCreateFolder)
					})
				})
			})
			ui.Row(c).FillWidth().Padding(20).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				kit.DialogActionButton(c, "pcreate-cancel", m.CommonCancel(), kit.DialogToneSecondary, false, p, closeDialog)
				kit.DialogActionButton(c, "pcreate-submit", m.ProjectCreateTitle(), kit.DialogTonePrimary, len(state.Folders) == 0, p, a.submitProjectCreate)
			})
		},
	})
}

// buildProjectCreateFolderRow 画源文件夹卡片里的一行：行上只写文件夹名，完整路径放悬停提示里，
// 一行绝对路径要读过一长串前缀才看到不同的那一段。「设为主文件夹」只在悬停时显出，但一直占位，露出来时行不挪。
func (a *view) buildProjectCreateFolderRow(c *ui.Context, p theme.Palette, state *state.ProjectCreateState, index int, folder string, reduced bool) {
	m := locales.In(c.Locale())
	name := filepath.Base(folder)
	row := ui.Row(c.Key("pcreate-folder-"+folder)).FillWidth().Height(44).Padding(0, 16).Gap(10).
		AlignItems(ui.Center).Tooltip(folder)
	hovered := row.Hovered()
	row.Children(func() {
		ui.Icon(c, icons.Folder).Size(15, 15).TextColor(p.InkMuted).Shrink(0)
		ui.Text(c, name).FontSize(14).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
		if index == 0 {
			ui.Text(c, m.ProjectCreatePrimaryBadge()).FontSize(12).TextColor(p.InkFaint).SingleLine().Padding(0, 6).Shrink(0).
				Tooltip(m.ProjectCreatePrimaryTooltip())
		} else {
			reveal := ui.Box(c.Key("pcreate-make-main-wrap-" + folder)).Shrink(0)
			revealTarget := float32(0)
			if hovered {
				revealTarget = 1
			}
			alpha := anim.AnimateToOrJump(reveal, "op", revealTarget, anim.HoverFadeAnimation(), reduced)
			reveal.Opacity(alpha).IgnoreInput(!hovered).Children(func() {
				kit.ActionButton(c, p, kit.ActionButtonSpec{
					Key:     "pcreate-make-main-" + folder,
					Label:   m.ProjectCreateSetPrimary(),
					Tooltip: m.ProjectCreateSetPrimaryTooltip(name),
					Tone:    kit.ActionToneGhost,
					Size:    kit.ActionSizeXS,
					OnClick: func() {
						rest := slices.DeleteFunc(slices.Clone(state.Folders), func(entry string) bool { return entry == folder })
						state.Folders = append([]string{folder}, rest...)
					},
				})
			})
		}
		kit.SidebarSmallIconButton(c, "pcreate-remove-"+folder, m.ProjectCreateRemoveFolderLabel(name), m.ProjectCreateRemoveFolderTooltip(), icons.Close, false, p, func() {
			state.Folders = slices.DeleteFunc(slices.Clone(state.Folders), func(entry string) bool { return entry == folder })
		}, nil)
	})
}
